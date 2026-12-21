package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/business-lens/business-lens/internal/connectors"
	"github.com/business-lens/business-lens/internal/logging"
	"github.com/business-lens/business-lens/internal/rbac"
	"github.com/business-lens/business-lens/internal/store"
)

// Phase 6: conversational exploration & saved analyses endpoints
// (docs/implementation_plan.md Phase 6; spec §3.B, §3.H subset, §7.6). All read
// and write the tenant's own analytical history, gated by data.query.

// --- Conversations -------------------------------------------------------

func (s *Server) handleListConversations(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	convos, err := s.store.ListConversations(r.Context(),
		caller.Session.OrganizationID, caller.User.ID, parseLimit(r, 50))
	if err != nil {
		s.internalError(w, r, "list conversations", err)
		return
	}
	if convos == nil {
		convos = []store.Conversation{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"conversations": convos})
}

func (s *Server) handleGetConversation(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	convo, turns, err := s.store.ConversationByID(r.Context(),
		caller.Session.OrganizationID, caller.User.ID, r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no conversation with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "get conversation", err)
		return
	}
	if turns == nil {
		turns = []store.ConversationTurn{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"conversation": convo, "turns": turns})
}

// --- Saved analyses ------------------------------------------------------

func (s *Server) handleListSavedAnalyses(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	analyses, err := s.store.ListSavedAnalyses(r.Context(),
		caller.Session.OrganizationID, caller.User.ID)
	if err != nil {
		s.internalError(w, r, "list saved analyses", err)
		return
	}
	if analyses == nil {
		analyses = []store.SavedAnalysis{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"analyses": analyses})
}

func (s *Server) handleGetSavedAnalysis(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	analysis, err := s.store.SavedAnalysisByID(r.Context(),
		caller.Session.OrganizationID, caller.User.ID, r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no saved analysis with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "get saved analysis", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"analysis": analysis})
}

type saveAnalysisRequest struct {
	Name     string          `json:"name"`
	SourceID string          `json:"source_id"`
	Question string          `json:"question"`
	Result   json.RawMessage `json:"result"`
}

func (s *Server) handleSaveAnalysis(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	var req saveAnalysisRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "name is required")
		return
	}
	if len(req.Result) == 0 || string(req.Result) == "null" {
		writeError(w, http.StatusBadRequest, "invalid_request", "result is required")
		return
	}
	analysis, err := s.store.SaveAnalysis(r.Context(), store.SaveAnalysisInput{
		OrgID:         caller.Session.OrganizationID,
		ActorUserID:   caller.User.ID,
		Name:          req.Name,
		SourceID:      strings.TrimSpace(req.SourceID),
		Question:      strings.TrimSpace(req.Question),
		Result:        req.Result,
		CorrelationID: logging.CorrelationID(r.Context()),
	})
	if err != nil {
		s.internalError(w, r, "save analysis", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"analysis": analysis})
}

func (s *Server) handleDeleteSavedAnalysis(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	err := s.store.DeleteSavedAnalysis(r.Context(),
		caller.Session.OrganizationID, caller.User.ID, r.PathValue("id"),
		logging.CorrelationID(r.Context()))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no saved analysis with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "delete saved analysis", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// --- Suggested questions -------------------------------------------------

// handleAnalystSuggestions returns starter questions grounded in the tenant's
// governed metrics and the selected source's discovered schema (spec §3.B).
// Suggestions are deterministic (no model call) so they are stable and free.
func (s *Server) handleAnalystSuggestions(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	orgID, userID := caller.Session.OrganizationID, caller.User.ID

	var datasets []store.Dataset
	if sourceID := strings.TrimSpace(r.URL.Query().Get("source_id")); sourceID != "" {
		if detail, err := s.store.DataSourceByID(r.Context(), orgID, userID, sourceID); err == nil {
			datasets = detail.Datasets
		}
	}
	metrics, err := s.store.ListMetrics(r.Context(), orgID, userID)
	if err != nil {
		s.logger.WarnContext(r.Context(), "suggestions: list metrics failed", "error", err)
	}
	role := rbac.RoleViewer
	if caller.Membership != nil {
		role = caller.Membership.Role
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"suggestions": buildSuggestions(datasets, metrics, role),
	})
}

// buildSuggestions composes up to six grounded starter questions: governed
// metrics first (the one approved meaning), then schema-derived prompts.
func buildSuggestions(datasets []store.Dataset, metrics []store.Metric, role rbac.Role) []string {
	var out []string
	seen := map[string]bool{}
	add := func(q string) {
		q = strings.TrimSpace(q)
		if q == "" || seen[strings.ToLower(q)] {
			return
		}
		seen[strings.ToLower(q)] = true
		out = append(out, q)
	}

	// Governed metrics: prefer the approved definitions (spec §10).
	published := 0
	for _, m := range metrics {
		if m.Status != "published" {
			continue
		}
		var def struct {
			Aggregation string `json:"aggregation"`
			TimeColumn  string `json:"time_column"`
		}
		_ = json.Unmarshal(m.Definition, &def)
		name := strings.ToLower(m.DisplayName)
		if def.Aggregation == "ratio" || def.Aggregation == "avg" {
			add(fmt.Sprintf("What is our %s?", name))
		} else {
			add(fmt.Sprintf("What is the total %s?", name))
		}
		if def.TimeColumn != "" {
			add(fmt.Sprintf("How has %s changed over time?", name))
		}
		if published++; published >= 2 {
			break
		}
	}

	// Schema-derived prompts from the first couple of datasets.
	for i, ds := range datasets {
		if i >= 2 || len(out) >= 6 {
			break
		}
		label := ds.DisplayName
		if label == "" {
			label = ds.TableName
		}
		textCol, numCol := pickDimensionAndMeasure(ds.Columns)
		switch {
		case textCol != "" && numCol != "":
			add(fmt.Sprintf("Show %s by %s", humanizeCol(numCol), humanizeCol(textCol)))
		case numCol != "":
			add(fmt.Sprintf("What is the total %s?", humanizeCol(numCol)))
		}
		add(fmt.Sprintf("How many records are in %s?", label))
	}

	if len(out) == 0 {
		// No catalog yet — offer safe, generic starters.
		add("How many rows are in each table?")
		add("What is the total by category?")
		add("Show the top 10 by value")
	}

	// Viewers get a tighter, more approachable set; analysts/admins see the fuller
	// list of starters (spec §3.B: suggestions reflect the user's role).
	limit := 6
	if role == rbac.RoleViewer {
		limit = 4
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// pickDimensionAndMeasure chooses a representative categorical column and a
// numeric column from a dataset's schema for a "measure by dimension" prompt.
func pickDimensionAndMeasure(cols []store.DatasetColumn) (dimension, measure string) {
	for _, c := range cols {
		switch c.DataType {
		case connectors.TypeText:
			if dimension == "" && !c.IsPrimaryKey {
				dimension = c.Name
			}
		case connectors.TypeInteger, connectors.TypeNumber:
			if measure == "" && !c.IsPrimaryKey {
				measure = c.Name
			}
		}
	}
	return dimension, measure
}

// humanizeCol turns a column identifier into a readable phrase ("order_amount"
// → "order amount").
func humanizeCol(name string) string {
	return strings.ReplaceAll(strings.ReplaceAll(name, "_", " "), ".", " ")
}
