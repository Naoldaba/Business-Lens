package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/business-lens/business-lens/internal/connectors"
	"github.com/business-lens/business-lens/internal/logging"
	"github.com/business-lens/business-lens/internal/semantic"
	"github.com/business-lens/business-lens/internal/sqlgate"
	"github.com/business-lens/business-lens/internal/store"
	aiv1 "github.com/business-lens/business-lens/proto/gen/go/businesslens/v1"
)

// analystRowLimit bounds every analyst result set.
const analystRowLimit = 500

type analystRequest struct {
	SourceID      string `json:"source_id"`
	Question      string `json:"question"`
	PriorQuestion string `json:"prior_question"`
	PriorSQL      string `json:"prior_sql"`
	// SQLOverride lets a technical user edit the generated SQL and re-run it;
	// it still passes the safety gate and is audited (SQL transparency, spec §4).
	SQLOverride string `json:"sql_override"`
	// ConversationID threads this question into a persistent conversation
	// (Phase 6). Empty starts a new conversation. When set, the last turn's
	// question and governed SQL are carried forward as prior context so a
	// follow-up inherits what came before.
	ConversationID string `json:"conversation_id"`
}

// handleAnalystQuery is the Phase 4 pipeline: ground the question in the source
// schema + governed metrics, ask the AI service to generate SQL (or a
// clarification), gate the SQL for safety, execute it read-only, and return an
// evidence-first answer. Business rows are produced here (Go plane) and never
// sent to the AI service.
func (s *Server) handleAnalystQuery(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	orgID, userID := caller.Session.OrganizationID, caller.User.ID

	var req analystRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	req.SourceID = strings.TrimSpace(req.SourceID)
	req.Question = strings.TrimSpace(req.Question)
	req.ConversationID = strings.TrimSpace(req.ConversationID)
	if req.SourceID == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "source_id is required")
		return
	}
	if req.Question == "" && req.SQLOverride == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "question is required")
		return
	}

	detail, err := s.store.DataSourceByID(r.Context(), orgID, userID, req.SourceID)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no data source with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "load source", err)
		return
	}
	if len(detail.Datasets) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{
			"status":        "clarification",
			"question":      req.Question,
			"clarification": "This source has no discovered tables yet. Sync or re-import it, then ask again.",
		})
		return
	}

	// Carry prior analytical context from the conversation's last turn so a
	// follow-up reuses the established question and governed SQL (Phase 6). An
	// explicit prior_* on the request wins; a SQL override re-runs verbatim.
	if req.ConversationID != "" && req.SQLOverride == "" && req.PriorQuestion == "" && req.PriorSQL == "" {
		if last, err := s.store.LatestTurn(r.Context(), orgID, userID, req.ConversationID); err == nil {
			req.PriorQuestion, req.PriorSQL = priorContextFromTurn(last)
		}
	}

	isFile := detail.Source.Kind == "file"

	// Build the alias map (file CTE names) and the allow-list for the gate.
	aliases, allowed := buildDatasetRefs(detail.Datasets, isFile)

	// --- Decide the SQL: edit-and-rerun override, or AI generation ----------
	var plan analystPlan
	if strings.TrimSpace(req.SQLOverride) != "" {
		plan = analystPlan{
			SQL:         req.SQLOverride,
			Title:       "Edited query",
			Explanation: "Ran the SQL you edited, after re-checking it for safety.",
			ChartType:   "table",
			Provider:    "user-edited",
		}
	} else {
		genReq := s.buildGenerateRequest(r.Context(), orgID, userID, req, detail, aliases)
		resp, err := s.ai.GenerateQuery(r.Context(), genReq)
		if err != nil {
			s.logger.ErrorContext(r.Context(), "ai generate query failed", "error", err)
			writeError(w, http.StatusBadGateway, "ai_unavailable",
				"the AI service could not generate a query: "+err.Error())
			return
		}
		if resp.GetNeedsClarification() {
			_ = s.store.RecordAudit(r.Context(), orgID, userID, "analyst.clarification", "data_source",
				req.SourceID, logging.CorrelationID(r.Context()),
				map[string]any{"question": req.Question})
			s.finishTurn(w, r, orgID, userID, req, http.StatusOK, map[string]any{
				"status":         "clarification",
				"question":       req.Question,
				"clarification":  resp.GetClarification(),
				"options":        clarificationOptions(resp.GetOptions()),
				"provider":       resp.GetProvider(),
				"prompt_version": resp.GetPromptVersion(),
			})
			return
		}
		plan = analystPlan{
			SQL:         resp.GetSql(),
			Title:       resp.GetTitle(),
			Explanation: resp.GetExplanation(),
			Assumptions: resp.GetAssumptions(),
			MetricsUsed: resp.GetMetricsUsed(),
			ChartType:   resp.GetChartType(),
			Provider:    resp.GetProvider(),
			PromptVer:   resp.GetPromptVersion(),
		}
	}

	// --- Safety gate --------------------------------------------------------
	checked, err := sqlgate.Check(plan.SQL, sqlgate.Options{
		MaxRows:              analystRowLimit,
		AllowedTables:        allowed,
		RequireAllowedTables: true,
	})
	var rej *sqlgate.Rejection
	if errors.As(err, &rej) {
		_ = s.store.RecordAudit(r.Context(), orgID, userID, "analyst.sql_blocked", "data_source",
			req.SourceID, logging.CorrelationID(r.Context()),
			map[string]any{"reason": rej.Reason, "provider": plan.Provider})
		s.finishTurn(w, r, orgID, userID, req, http.StatusUnprocessableEntity, map[string]any{
			"status":         "blocked",
			"question":       req.Question,
			"sql":            plan.SQL,
			"blocked_reason": rej.Reason,
			"explanation":    "The generated SQL was blocked by the read-only safety gate and was not run.",
			"provider":       plan.Provider,
		})
		return
	}
	if err != nil {
		s.internalError(w, r, "sql gate", err)
		return
	}

	// --- Execute read-only --------------------------------------------------
	cols, rows, truncated, elapsed, execErr := s.executeAnalystQuery(
		r.Context(), orgID, userID, detail, isFile, aliases, checked)
	if execErr != nil {
		// Execution failure is reported honestly, with the SQL, so the user can
		// correct it — we never fabricate a result (spec §10).
		_ = s.store.RecordAudit(r.Context(), orgID, userID, "analyst.query_error", "data_source",
			req.SourceID, logging.CorrelationID(r.Context()),
			map[string]any{"error": execErr.Error()})
		s.finishTurn(w, r, orgID, userID, req, http.StatusOK, map[string]any{
			"status":      "error",
			"question":    req.Question,
			"sql":         checked.SQL,
			"error":       execErr.Error(),
			"explanation": "The query was read-only and safe, but the data source returned an error.",
			"provider":    plan.Provider,
		})
		return
	}

	outRows := sanitizeRows(cols, rows)
	// Phase 5 evidence: the source tables/fields this answer actually read and the
	// governed metrics it resolved, so every claim traces to its data (spec §4).
	evidence := s.buildEvidence(r.Context(), orgID, userID, aliases, checked, plan, len(outRows), truncated)
	_ = s.store.RecordAudit(r.Context(), orgID, userID, "analyst.query", "data_source",
		req.SourceID, logging.CorrelationID(r.Context()), map[string]any{
			"question": req.Question, "rows": len(outRows), "elapsed_ms": elapsed,
			"metrics_used": plan.MetricsUsed, "provider": plan.Provider,
		})

	s.finishTurn(w, r, orgID, userID, req, http.StatusOK, map[string]any{
		"status":         "answer",
		"question":       req.Question,
		"title":          plan.Title,
		"explanation":    plan.Explanation,
		"assumptions":    orEmptyStrings(plan.Assumptions),
		"metrics_used":   orEmptyStrings(plan.MetricsUsed),
		"chart_type":     plan.ChartType,
		"sql":            checked.SQL,
		"columns":        cols,
		"rows":           outRows,
		"row_count":      len(outRows),
		"truncated":      truncated,
		"elapsed_ms":     elapsed,
		"evidence":       evidence,
		"provider":       plan.Provider,
		"prompt_version": plan.PromptVer,
	})
}

// finishTurn persists the outcome as a turn in the request's conversation (Phase
// 6) — creating the conversation when this is the first question — then writes
// the response. Persistence is best-effort: a storage hiccup never fails the
// user's answer, it just means the turn is not threaded.
func (s *Server) finishTurn(w http.ResponseWriter, r *http.Request, orgID, userID string,
	req analystRequest, status int, resp map[string]any) {

	if convID, seq := s.persistTurn(r.Context(), orgID, userID, req, resp); convID != "" {
		resp["conversation_id"] = convID
		if seq > 0 {
			resp["turn"] = seq
		}
	}
	writeJSON(w, status, resp)
}

func (s *Server) persistTurn(ctx context.Context, orgID, userID string,
	req analystRequest, resp map[string]any) (string, int) {

	blob, err := json.Marshal(resp)
	if err != nil {
		s.logger.WarnContext(ctx, "analyst: marshal turn failed", "error", err)
		return "", 0
	}
	title := conversationTitle(req.Question)
	convID := req.ConversationID
	if convID == "" {
		c, err := s.store.CreateConversation(ctx, orgID, userID, req.SourceID, title)
		if err != nil {
			s.logger.WarnContext(ctx, "analyst: create conversation failed", "error", err)
			return "", 0
		}
		convID = c.ID
	}
	turn, err := s.store.AppendTurn(ctx, orgID, userID, convID, req.Question, blob, title)
	if err != nil {
		s.logger.WarnContext(ctx, "analyst: append turn failed", "error", err)
		return convID, 0
	}
	return convID, turn.Seq
}

// conversationTitle derives a short thread title from the first question.
func conversationTitle(question string) string {
	q := strings.TrimSpace(question)
	if q == "" {
		return "Analysis"
	}
	const max = 70
	if len(q) > max {
		return strings.TrimSpace(q[:max]) + "…"
	}
	return q
}

// priorContextFromTurn extracts the question and governed SQL from a stored turn
// so a follow-up can build on it. A clarification turn has no SQL; that is fine —
// the prior question alone still grounds the next one.
func priorContextFromTurn(turn store.ConversationTurn) (question, sql string) {
	var stored struct {
		Question string `json:"question"`
		SQL      string `json:"sql"`
	}
	if err := json.Unmarshal(turn.Result, &stored); err != nil {
		return turn.Question, ""
	}
	if stored.Question == "" {
		stored.Question = turn.Question
	}
	return stored.Question, stored.SQL
}

// --- Phase 5 evidence ----------------------------------------------------

// analystEvidence links an answer to its data: the source tables/fields it read,
// the governed metrics it resolved, and the size of the row sample shown.
type analystEvidence struct {
	SourceTables []evidenceTable  `json:"source_tables"`
	Metrics      []evidenceMetric `json:"metrics"`
	RowSample    int              `json:"row_sample"`
	Truncated    bool             `json:"truncated"`
}

type evidenceTable struct {
	Table   string   `json:"table"`
	Dataset string   `json:"dataset"`
	Columns []string `json:"columns"`
}

type evidenceMetric struct {
	Key         string `json:"key"`
	DisplayName string `json:"display_name,omitempty"`
}

// buildEvidence maps the SQL gate's referenced tables back to cataloged datasets
// (their display name + columns) and resolves the used metric keys to their
// governed display names. Nothing is invented: a table or metric that does not
// resolve is simply omitted.
func (s *Server) buildEvidence(ctx context.Context, orgID, userID string,
	aliases map[string]datasetAlias, checked sqlgate.Checked, plan analystPlan,
	rowSample int, truncated bool) analystEvidence {

	ev := analystEvidence{SourceTables: []evidenceTable{}, Metrics: []evidenceMetric{}, RowSample: rowSample, Truncated: truncated}

	// Index datasets by the normalized names the gate reports (bare and qualified).
	byName := map[string]store.Dataset{}
	for _, a := range aliases {
		ds := a.Dataset
		byName[strings.ToLower(ds.TableName)] = ds
		if ds.SchemaName != "" {
			byName[strings.ToLower(ds.SchemaName+"."+ds.TableName)] = ds
		}
		byName[strings.ToLower(a.Ref)] = ds
	}
	seen := map[string]bool{}
	for _, t := range checked.Tables {
		low := strings.ToLower(t)
		bare := low
		if i := strings.LastIndexByte(low, '.'); i >= 0 {
			bare = low[i+1:]
		}
		ds, ok := byName[low]
		if !ok {
			ds, ok = byName[bare]
		}
		if !ok || seen[ds.ID] {
			continue
		}
		seen[ds.ID] = true
		cols := make([]string, 0, len(ds.Columns))
		for _, c := range ds.Columns {
			cols = append(cols, c.Name)
		}
		label := ds.DisplayName
		if label == "" {
			label = ds.TableName
		}
		ev.SourceTables = append(ev.SourceTables, evidenceTable{
			Table: qualifiedDatasetName(ds), Dataset: label, Columns: cols,
		})
	}

	// Resolve used metric keys to their governed display names.
	if len(plan.MetricsUsed) > 0 {
		nameByKey := map[string]string{}
		if metrics, err := s.store.ListMetrics(ctx, orgID, userID); err == nil {
			for _, m := range metrics {
				nameByKey[m.MetricKey] = m.DisplayName
			}
		}
		for _, k := range plan.MetricsUsed {
			ev.Metrics = append(ev.Metrics, evidenceMetric{Key: k, DisplayName: nameByKey[k]})
		}
	}
	return ev
}

// qualifiedDatasetName renders a dataset's table reference for display.
func qualifiedDatasetName(ds store.Dataset) string {
	if ds.SchemaName != "" {
		return ds.SchemaName + "." + ds.TableName
	}
	return ds.TableName
}

// analystPlan is the normalized SQL plan from the AI service or a user edit.
type analystPlan struct {
	SQL         string
	Title       string
	Explanation string
	Assumptions []string
	MetricsUsed []string
	ChartType   string
	Provider    string
	PromptVer   string
}

// datasetAlias ties a dataset to the table reference used in generated SQL.
type datasetAlias struct {
	Dataset store.Dataset
	Ref     string // the FROM reference the SQL uses
}

// buildDatasetRefs assigns each dataset the reference generated SQL should use
// and the allow-list of names the gate accepts. For a database source the
// reference is the quoted schema.table; for a file source it is a safe alias the
// executor materializes as a CTE.
func buildDatasetRefs(datasets []store.Dataset, isFile bool) (map[string]datasetAlias, []string) {
	aliases := make(map[string]datasetAlias, len(datasets))
	var allowed []string
	used := map[string]bool{}
	for _, ds := range datasets {
		if isFile {
			alias := safeAlias(ds.TableName, len(aliases), used)
			used[alias] = true
			aliases[alias] = datasetAlias{Dataset: ds, Ref: alias}
			allowed = append(allowed, alias)
		} else {
			schema := ds.SchemaName
			if schema == "" {
				schema = "public"
			}
			ref := quoteIdent(schema) + "." + quoteIdent(ds.TableName)
			aliases[ref] = datasetAlias{Dataset: ds, Ref: ref}
			allowed = append(allowed,
				strings.ToLower(schema+"."+ds.TableName),
				strings.ToLower(ds.TableName))
		}
	}
	return aliases, allowed
}

// safeAlias turns a file dataset's name into a SQL-safe identifier, ensuring
// uniqueness within the source.
func safeAlias(name string, ordinal int, used map[string]bool) string {
	var b strings.Builder
	for _, c := range strings.ToLower(name) {
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' {
			b.WriteRune(c)
		} else {
			b.WriteRune('_')
		}
	}
	alias := strings.Trim(b.String(), "_")
	if alias == "" || (alias[0] >= '0' && alias[0] <= '9') {
		alias = "ds_" + alias
	}
	if used[alias] {
		alias = fmt.Sprintf("%s_%d", alias, ordinal)
	}
	return alias
}

// buildGenerateRequest assembles the gRPC grounding context from the source
// catalog and the tenant's published metrics (compiled to their governed SQL).
func (s *Server) buildGenerateRequest(ctx context.Context, orgID, userID string, req analystRequest,
	detail store.DataSourceDetail, aliases map[string]datasetAlias) *aiv1.GenerateQueryRequest {

	refByDatasetID := map[string]string{}
	var datasets []*aiv1.DatasetContext
	for ref, a := range aliases {
		refByDatasetID[a.Dataset.ID] = ref
		var cols []*aiv1.ColumnContext
		for _, c := range a.Dataset.Columns {
			cols = append(cols, &aiv1.ColumnContext{
				Name:         c.Name,
				DataType:     c.DataType,
				IsPrimaryKey: c.IsPrimaryKey,
				SampleValues: c.SampleValues,
			})
		}
		qualified := a.Dataset.TableName
		if a.Dataset.SchemaName != "" {
			qualified = a.Dataset.SchemaName + "." + a.Dataset.TableName
		}
		var rowCount int64
		if a.Dataset.RowCount != nil {
			rowCount = *a.Dataset.RowCount
		}
		datasets = append(datasets, &aiv1.DatasetContext{
			Id:            a.Dataset.ID,
			Name:          ref,
			QualifiedName: qualified,
			Kind:          a.Dataset.Kind,
			RowCount:      rowCount,
			Columns:       cols,
		})
	}

	var rels []*aiv1.RelationshipContext
	for _, rel := range detail.Relationships {
		from, ok1 := refByDatasetID[rel.FromDataset]
		to, ok2 := refByDatasetID[rel.ToDataset]
		if ok1 && ok2 {
			rels = append(rels, &aiv1.RelationshipContext{
				FromTable: from, FromColumn: rel.FromColumn,
				ToTable: to, ToColumn: rel.ToColumn,
			})
		}
	}

	metrics := s.metricContexts(ctx, orgID, userID, refByDatasetID)

	return &aiv1.GenerateQueryRequest{
		Question:      req.Question,
		Dialect:       "postgres",
		Datasets:      datasets,
		Relationships: rels,
		Metrics:       metrics,
		RowLimit:      analystRowLimit,
		PriorQuestion: req.PriorQuestion,
		PriorSql:      req.PriorSQL,
	}
}

// metricContexts loads published metrics and compiles each to its governed SQL
// so the model prefers the one approved definition (spec §10). A metric that
// does not resolve (e.g. its dataset was removed) is skipped, not guessed.
func (s *Server) metricContexts(ctx context.Context, orgID, userID string, refByDatasetID map[string]string) []*aiv1.MetricContext {
	metrics, err := s.store.ListMetrics(ctx, orgID, userID)
	if err != nil {
		s.logger.WarnContext(ctx, "analyst: list metrics failed", "error", err)
		return nil
	}
	var out []*aiv1.MetricContext
	for _, m := range metrics {
		if m.Status != "published" || m.DatasetID == "" {
			continue
		}
		mc := &aiv1.MetricContext{
			Key:         m.MetricKey,
			DisplayName: m.DisplayName,
			Description: m.Description,
			Synonyms:    m.Synonyms,
			Dataset:     refByDatasetID[m.DatasetID],
		}
		if res, err := s.store.MetricResolutionByID(ctx, orgID, userID, m.ID); err == nil {
			var def semantic.Definition
			if json.Unmarshal(res.Metric.Definition, &def) == nil {
				src := semantic.Source{Ref: sourceRef(res), Columns: res.Columns}
				reqc := semantic.Request{}
				if def.TimeColumn != "" {
					reqc.TimeGrain = "month"
				}
				if compiled, err := semantic.Compile(def, src, reqc); err == nil {
					mc.CompiledSql = compiled.SQL
				}
			}
		}
		out = append(out, mc)
	}
	return out
}

// executeAnalystQuery runs the gated SQL against the right engine: the external
// read-only connector for a database source, or the app database (with the file
// materialized as a CTE) for an imported file.
func (s *Server) executeAnalystQuery(ctx context.Context, orgID, userID string,
	detail store.DataSourceDetail, isFile bool, aliases map[string]datasetAlias,
	checked sqlgate.Checked) ([]string, [][]any, bool, int64, error) {

	if isFile {
		return s.executeFileQuery(ctx, orgID, userID, aliases, checked)
	}
	return s.executePostgresQuery(ctx, orgID, userID, detail, checked)
}

func (s *Server) executePostgresQuery(ctx context.Context, orgID, userID string,
	detail store.DataSourceDetail, checked sqlgate.Checked) ([]string, [][]any, bool, int64, error) {

	if s.cipher == nil {
		return nil, nil, false, 0, errors.New("credential encryption is not configured")
	}
	password, err := s.decryptPGCredentials(ctx, orgID, userID, detail.Source.ID)
	if err != nil {
		return nil, nil, false, 0, fmt.Errorf("could not load credentials: %w", err)
	}
	conn, err := connectors.NewPostgres(ctx, connectors.PostgresConfig{
		Host: detail.Source.Host, Port: detail.Source.Port, Database: detail.Source.Database,
		Username: detail.Source.DBUsername, Password: password, SSLMode: detail.Source.SSLMode,
	}, connectors.Limits{MaxRows: analystRowLimit})
	if err != nil {
		return nil, nil, false, 0, fmt.Errorf("could not connect: %w", err)
	}
	defer conn.Close()

	res, err := conn.RunQuery(ctx, checked.SQL, nil, connectors.Limits{MaxRows: analystRowLimit})
	if err != nil {
		return nil, nil, false, 0, err
	}
	return res.Columns, res.Rows, res.Truncated, res.Elapsed, nil
}

func (s *Server) executeFileQuery(ctx context.Context, orgID, userID string,
	aliases map[string]datasetAlias, checked sqlgate.Checked) ([]string, [][]any, bool, int64, error) {

	// Materialize each referenced file dataset as a CTE over dataset_rows. If the
	// gate reported no table (unusual), materialize all datasets so any alias the
	// SQL uses resolves.
	refs := checked.Tables
	if len(refs) == 0 {
		for ref := range aliases {
			refs = append(refs, ref)
		}
	}
	var ctes []string
	var args []any
	seen := map[string]bool{}
	for _, ref := range refs {
		a, ok := aliases[strings.ToLower(ref)]
		if !ok {
			a, ok = aliases[ref]
		}
		if !ok || seen[a.Ref] {
			continue
		}
		seen[a.Ref] = true
		args = append(args, a.Dataset.ID)
		ctes = append(ctes, fileCTE(a.Ref, a.Dataset.Columns, len(args)))
	}
	if len(ctes) == 0 {
		return nil, nil, false, 0, errors.New("no file dataset to materialize for this query")
	}

	combined := combineFileQuery(checked.SQL, ctes)
	return s.store.RunReadQuery(ctx, orgID, userID, combined, args, analystRowLimit)
}

// fileCTE builds a CTE that projects the typed columns of an imported file out
// of dataset_rows for a given dataset, bound by parameter $argN.
func fileCTE(alias string, cols []store.DatasetColumn, argN int) string {
	var proj []string
	for _, c := range cols {
		expr := fmt.Sprintf("(data->>'%s')", strings.ReplaceAll(c.Name, "'", "''"))
		switch c.DataType {
		case connectors.TypeInteger:
			expr = fmt.Sprintf("NULLIF(%s,'')::bigint", expr)
		case connectors.TypeNumber:
			expr = fmt.Sprintf("NULLIF(%s,'')::numeric", expr)
		case connectors.TypeBoolean:
			expr = fmt.Sprintf("NULLIF(%s,'')::boolean", expr)
		case connectors.TypeDate:
			expr = fmt.Sprintf("NULLIF(%s,'')::date", expr)
		case connectors.TypeTimestamp:
			expr = fmt.Sprintf("NULLIF(%s,'')::timestamptz", expr)
		}
		proj = append(proj, fmt.Sprintf("%s AS %s", expr, quoteIdent(c.Name)))
	}
	return fmt.Sprintf("%s AS (SELECT %s FROM public.dataset_rows WHERE dataset_id = $%d::uuid)",
		alias, strings.Join(proj, ", "), argN)
}

// combineFileQuery prepends the file CTEs to the gated SQL, splicing into an
// existing WITH clause when the generated SQL already starts with one.
func combineFileQuery(sql string, ctes []string) string {
	prelude := "WITH " + strings.Join(ctes, ",\n")
	trimmed := strings.TrimLeft(sql, " \t\n\r")
	if len(trimmed) >= 4 && strings.EqualFold(trimmed[:4], "with") {
		return prelude + ",\n" + trimmed[4:]
	}
	return prelude + "\n" + sql
}

// --- small helpers -------------------------------------------------------

func clarificationOptions(opts []*aiv1.ClarificationOption) []map[string]string {
	out := make([]map[string]string, 0, len(opts))
	for _, o := range opts {
		out = append(out, map[string]string{"label": o.GetLabel(), "value": o.GetValue()})
	}
	return out
}

func orEmptyStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// sanitizeRows converts connector/driver row values into JSON-safe objects keyed
// by column name. Values that do not marshal directly are rendered as strings,
// so one odd column type never fails the whole response.
func sanitizeRows(cols []string, rows [][]any) []map[string]any {
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		obj := make(map[string]any, len(cols))
		for i, c := range cols {
			if i < len(row) {
				obj[c] = valueToJSON(row[i])
			}
		}
		out = append(out, obj)
	}
	return out
}

func valueToJSON(v any) any {
	switch t := v.(type) {
	case nil, bool, string, float32, float64,
		int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return t
	case []byte:
		return string(t)
	default:
		// Round-trip through JSON so types like numerics/timestamps render
		// natively when they support it, falling back to a string otherwise.
		if b, err := json.Marshal(t); err == nil {
			var native any
			if json.Unmarshal(b, &native) == nil {
				return native
			}
		}
		return fmt.Sprint(t)
	}
}
