package server

import (
	"encoding/json"
	"net/http"
	"regexp"
	"sort"
	"strings"

	"github.com/business-lens/business-lens/internal/logging"
	"github.com/business-lens/business-lens/internal/semantic"
	"github.com/business-lens/business-lens/internal/store"
)

// Phase 10 (dashboards advanced): generate a dashboard from a natural-language
// prompt or a built-in template (docs/implementation_plan.md Phase 10; spec §3.C).
// Generation is deterministic and governed: it only ever assembles tiles over the
// org's PUBLISHED metrics — it never invents a metric or hand-writes SQL (spec
// §10). The result is an ordinary editable board the user can refine.

// dashboardTemplate is a built-in starting point: a title plus the keywords used
// to pick relevant governed metrics from the org's catalog.
type dashboardTemplate struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Keywords    []string `json:"keywords"`
}

var dashboardTemplates = []dashboardTemplate{
	{ID: "executive", Name: "Executive Overview",
		Description: "Headline KPIs and trends across revenue, margin, growth, and customers.",
		Keywords:    []string{"revenue", "margin", "growth", "profit", "order", "customer", "churn", "retention", "sales"}},
	{ID: "revenue", Name: "Revenue & Growth",
		Description: "Sales, bookings, and growth metrics over time.",
		Keywords:    []string{"revenue", "sales", "order", "bookings", "arr", "mrr", "growth", "aov", "conversion"}},
	{ID: "operations", Name: "Operations",
		Description: "Throughput, SLAs, fulfillment, and reliability.",
		Keywords:    []string{"sla", "fulfillment", "latency", "throughput", "error", "uptime", "ticket", "time", "return"}},
	{ID: "finance", Name: "Finance",
		Description: "Cost, margin, cash, and budget performance.",
		Keywords:    []string{"cost", "margin", "cash", "expense", "budget", "profit", "spend"}},
}

func (s *Server) handleDashboardTemplates(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"templates": dashboardTemplates})
}

type generateDashboardRequest struct {
	Name     string `json:"name"`
	SourceID string `json:"source_id"`
	Prompt   string `json:"prompt"`
	Template string `json:"template"`
}

func (s *Server) handleGenerateDashboard(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	orgID, userID := caller.Session.OrganizationID, caller.User.ID

	var req generateDashboardRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Prompt = strings.TrimSpace(req.Prompt)
	req.SourceID = strings.TrimSpace(req.SourceID)

	metrics, err := s.store.ListMetrics(r.Context(), orgID, userID)
	if err != nil {
		s.internalError(w, r, "list metrics", err)
		return
	}
	published := make([]store.Metric, 0, len(metrics))
	for _, m := range metrics {
		if m.Status != "published" || m.DatasetID == "" {
			continue
		}
		if req.SourceID != "" && m.SourceID != req.SourceID {
			continue
		}
		published = append(published, m)
	}
	if len(published) == 0 {
		writeError(w, http.StatusUnprocessableEntity, "no_metrics",
			"There are no published metrics to build a dashboard from. Publish a metric first.")
		return
	}

	selected, name := selectDashboardMetrics(published, req)
	if name == "" {
		name = strings.TrimSpace(req.Name)
	}
	if name == "" {
		name = "Generated dashboard"
	}

	board, err := s.store.CreateDashboard(r.Context(), store.CreateDashboardInput{
		OrgID: orgID, ActorUserID: userID, Name: name,
		Description: dashboardGenDescription(req), Visibility: "private",
		CorrelationID: logging.CorrelationID(r.Context()),
	})
	if err != nil {
		s.internalError(w, r, "create dashboard", err)
		return
	}

	// A summary banner first, then a KPI per selected metric, then trend charts for
	// the time-aware ones — the shape of the Figma dashboards board.
	_, _ = s.store.AddTile(r.Context(), store.AddTileInput{
		OrgID: orgID, ActorUserID: userID, DashboardID: board.ID,
		TileType: "summary", Title: "AI Weekly Summary", Width: "full",
		CorrelationID: logging.CorrelationID(r.Context()),
	})

	tileCount := 0
	var timeAware []store.Metric
	for _, m := range selected {
		if tileCount >= 6 {
			break
		}
		_, err := s.store.AddTile(r.Context(), store.AddTileInput{
			OrgID: orgID, ActorUserID: userID, DashboardID: board.ID,
			TileType: "kpi", Title: m.DisplayName, Width: "third", MetricID: m.ID,
			CorrelationID: logging.CorrelationID(r.Context()),
		})
		if err == nil {
			tileCount++
		}
		if metricHasTimeColumn(m) {
			timeAware = append(timeAware, m)
		}
	}

	charts := 0
	for _, m := range timeAware {
		if charts >= 2 {
			break
		}
		cfg, _ := json.Marshal(map[string]any{"chart_type": "line", "time_grain": "month"})
		_, err := s.store.AddTile(r.Context(), store.AddTileInput{
			OrgID: orgID, ActorUserID: userID, DashboardID: board.ID,
			TileType: "chart", Title: m.DisplayName + " over time", Width: "half",
			MetricID: m.ID, Config: cfg,
			CorrelationID: logging.CorrelationID(r.Context()),
		})
		if err == nil {
			charts++
		}
	}

	writeJSON(w, http.StatusCreated, map[string]any{"dashboard": board})
}

func dashboardGenDescription(req generateDashboardRequest) string {
	if req.Prompt != "" {
		return "Generated from: " + req.Prompt
	}
	for _, t := range dashboardTemplates {
		if t.ID == req.Template {
			return t.Description
		}
	}
	return "Generated from your governed metrics."
}

// selectDashboardMetrics ranks published metrics against the prompt or template and
// returns the chosen metrics (most relevant first) plus a derived board name. With
// neither a prompt nor a matching template it returns the catalog as-is.
func selectDashboardMetrics(metrics []store.Metric, req generateDashboardRequest) ([]store.Metric, string) {
	var keywords []string
	name := strings.TrimSpace(req.Name)

	if req.Template != "" {
		for _, t := range dashboardTemplates {
			if t.ID == req.Template {
				keywords = t.Keywords
				if name == "" {
					name = t.Name
				}
			}
		}
	}
	if req.Prompt != "" {
		keywords = append(keywords, genTokens(req.Prompt)...)
	}
	if len(keywords) == 0 {
		return capMetrics(metrics, 6), name
	}

	type scored struct {
		m store.Metric
		s int
	}
	var ranked []scored
	for _, m := range metrics {
		ranked = append(ranked, scored{m: m, s: scoreMetric(m, keywords)})
	}
	sort.SliceStable(ranked, func(i, j int) bool { return ranked[i].s > ranked[j].s })

	out := make([]store.Metric, 0, len(ranked))
	for _, r := range ranked {
		if r.s > 0 {
			out = append(out, r.m)
		}
	}
	if len(out) == 0 {
		// No keyword matched — fall back to the catalog rather than an empty board.
		return capMetrics(metrics, 6), name
	}
	return capMetrics(out, 6), name
}

func capMetrics(m []store.Metric, n int) []store.Metric {
	if len(m) > n {
		return m[:n]
	}
	return m
}

var genTokenRe = regexp.MustCompile(`[a-z0-9]+`)

func genTokens(text string) []string {
	return genTokenRe.FindAllString(strings.ToLower(text), -1)
}

// scoreMetric counts keyword hits against a metric's key, name, synonyms, and
// description.
func scoreMetric(m store.Metric, keywords []string) int {
	hay := strings.ToLower(strings.Join([]string{
		m.MetricKey, m.DisplayName, m.Description, strings.Join(m.Synonyms, " "),
	}, " "))
	score := 0
	for _, k := range keywords {
		if len(k) < 2 {
			continue
		}
		if strings.Contains(hay, k) {
			score += 2
		} else if strings.HasSuffix(k, "s") && strings.Contains(hay, strings.TrimSuffix(k, "s")) {
			score++
		}
	}
	return score
}

// metricHasTimeColumn reports whether a metric can be rendered as a time series.
func metricHasTimeColumn(m store.Metric) bool {
	var def semantic.Definition
	if json.Unmarshal(m.Definition, &def) != nil {
		return false
	}
	return def.TimeColumn != ""
}
