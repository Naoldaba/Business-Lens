package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/business-lens/business-lens/internal/connectors"
	"github.com/business-lens/business-lens/internal/governance"
	"github.com/business-lens/business-lens/internal/logging"
	"github.com/business-lens/business-lens/internal/store"
)

// Phase 14: Expanded Connectivity & Hardening handlers (docs/implementation_plan.md
// Phase 14; spec §3.A full, §4 full, §9). The connector catalog, scheduled-sync
// configuration and history, the org governance policy, and column sensitivity
// classification.

// --- Object storage status -----------------------------------------------

// handleStorageStatus reports the configured object-storage provider and whether
// it is enabled. The layer is provider-agnostic (S3-compatible: AWS S3, MinIO,
// R2, GCS, B2); an unset endpoint/bucket yields a disabled store and the app runs
// without one. Read-only; useful for admin/health visibility.
func (s *Server) handleStorageStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"provider": s.objects.Provider(),
		"enabled":  s.objects.Enabled(),
	})
}

// --- Connector catalog ---------------------------------------------------

// handleListConnectors returns the supported connector types, annotated with
// which are approved by the org's governance policy (spec §4 admin controls).
func (s *Server) handleListConnectors(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	gov, _ := s.store.GetGovernance(r.Context(), caller.Session.OrganizationID, caller.User.ID)
	approved := map[string]bool{}
	for _, k := range gov.ApprovedSourceKinds {
		approved[k] = true
	}
	type entry struct {
		connectors.ConnectorType
		Approved bool `json:"approved"`
	}
	out := make([]entry, 0, len(connectors.Catalog))
	for _, c := range connectors.Catalog {
		out = append(out, entry{ConnectorType: c, Approved: approved[c.Kind]})
	}
	writeJSON(w, http.StatusOK, map[string]any{"connectors": out})
}

// --- LLM model catalog ---------------------------------------------------

// handleAvailableModels returns the LLM models selectable for the governance
// "approved models" allow-list, grouped by provider and limited to providers
// actually configured in .env (an API key is present). This replaces free-text
// entry so an admin can only approve models reachable through a configured
// provider (spec §9, provider-agnostic). Read-only.
func (s *Server) handleAvailableModels(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.cfg.LLMCatalog())
}

// --- Governance policy ---------------------------------------------------

func (s *Server) handleGetGovernance(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	gov, err := s.store.GetGovernance(r.Context(), caller.Session.OrganizationID, caller.User.ID)
	if err != nil {
		s.internalError(w, r, "get governance", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"governance": gov})
}

type governanceRequest struct {
	RetentionDays       int      `json:"retention_days"`
	MaskingEnabled      bool     `json:"masking_enabled"`
	ExportEnabled       bool     `json:"export_enabled"`
	ApprovedSourceKinds []string `json:"approved_source_kinds"`
	ApprovedModels      []string `json:"approved_models"`
}

func (s *Server) handleUpdateGovernance(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	var req governanceRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.RetentionDays < 0 {
		writeError(w, http.StatusBadRequest, "invalid_request", "retention_days must be 0 or more")
		return
	}
	// Validate approved source kinds against the known connector catalog.
	known := map[string]bool{}
	for _, c := range connectors.Catalog {
		known[c.Kind] = true
	}
	for _, k := range req.ApprovedSourceKinds {
		if !known[k] {
			writeError(w, http.StatusBadRequest, "invalid_request", "unknown source kind: "+k)
			return
		}
	}
	gov, err := s.store.UpsertGovernance(r.Context(), store.UpsertGovernanceInput{
		OrgID: caller.Session.OrganizationID, ActorUserID: caller.User.ID,
		RetentionDays: req.RetentionDays, MaskingEnabled: req.MaskingEnabled, ExportEnabled: req.ExportEnabled,
		ApprovedSourceKinds: req.ApprovedSourceKinds, ApprovedModels: req.ApprovedModels,
		CorrelationID: logging.CorrelationID(r.Context()),
	})
	if err != nil {
		s.internalError(w, r, "update governance", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"governance": gov})
}

// --- Column sensitivity --------------------------------------------------

func (s *Server) handleListSensitiveColumns(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	cols, err := s.store.ListSensitiveColumns(r.Context(), caller.Session.OrganizationID, caller.User.ID)
	if err != nil {
		s.internalError(w, r, "list sensitive columns", err)
		return
	}
	if cols == nil {
		cols = []store.SensitiveColumn{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"columns": cols})
}

type sensitivityRequest struct {
	Sensitivity string `json:"sensitivity"`
	Masking     string `json:"masking"`
}

var validSensitivity = map[string]bool{"none": true, "pii": true, "sensitive": true, "restricted": true}
var validMasking = map[string]bool{"none": true, "mask": true, "hash": true, "redact": true}

func (s *Server) handleSetColumnSensitivity(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	var req sensitivityRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if !validSensitivity[req.Sensitivity] {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid sensitivity")
		return
	}
	if req.Masking == "" {
		req.Masking = string(governance.DefaultMasking(governance.Sensitivity(req.Sensitivity)))
	}
	if !validMasking[req.Masking] {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid masking")
		return
	}
	err := s.store.SetColumnSensitivity(r.Context(), caller.Session.OrganizationID, caller.User.ID,
		r.PathValue("id"), r.PathValue("column"), req.Sensitivity, req.Masking,
		logging.CorrelationID(r.Context()))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no such column in that dataset")
		return
	}
	if err != nil {
		s.internalError(w, r, "set column sensitivity", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "updated"})
}

// --- Scheduled syncs -----------------------------------------------------

func (s *Server) handleListSourceSyncs(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	syncs, err := s.store.ListSourceSyncs(r.Context(), caller.Session.OrganizationID, caller.User.ID,
		r.PathValue("id"), parseLimit(r, 50))
	if err != nil {
		s.internalError(w, r, "list source syncs", err)
		return
	}
	if syncs == nil {
		syncs = []store.SourceSync{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"syncs": syncs})
}

type syncScheduleRequest struct {
	Cadence string `json:"cadence"`
	Mode    string `json:"mode"`
}

func (s *Server) handleUpdateSyncSchedule(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	orgID, userID := caller.Session.OrganizationID, caller.User.ID
	var req syncScheduleRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Cadence == "" {
		req.Cadence = "manual"
	}
	if req.Cadence != "manual" && !validCadences[req.Cadence] {
		writeError(w, http.StatusBadRequest, "invalid_request", "cadence must be manual, hourly, daily, or weekly")
		return
	}
	if req.Mode == "" {
		req.Mode = "full"
	}
	if req.Mode != "full" && req.Mode != "incremental" {
		writeError(w, http.StatusBadRequest, "invalid_request", "mode must be full or incremental")
		return
	}

	// Only sources with an implemented connector can be scheduled; declare it
	// honestly rather than scheduling a sync that cannot run (spec §10).
	detail, err := s.store.DataSourceByID(r.Context(), orgID, userID, r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no data source with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "load source", err)
		return
	}
	if req.Cadence != "manual" && detail.Source.Kind != "postgres" {
		writeError(w, http.StatusBadRequest, "unsupported",
			"only database sources can be synced on a schedule; file imports are one-time")
		return
	}

	var next *time.Time
	if req.Cadence != "manual" {
		now := time.Now().UTC()
		next = &now
	}
	if err := s.store.UpdateSyncSchedule(r.Context(), orgID, userID, r.PathValue("id"),
		req.Cadence, req.Mode, next, logging.CorrelationID(r.Context())); err != nil {
		s.internalError(w, r, "update sync schedule", err)
		return
	}
	out, err := s.store.DataSourceByID(r.Context(), orgID, userID, r.PathValue("id"))
	if err != nil {
		s.internalError(w, r, "reload source", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// runScheduledSourceSync re-syncs one due source (currently Postgres: reconnect,
// re-introspect, re-profile) and records the run in source_syncs. It mirrors the
// manual sync path but is driven by the scheduler under the source creator's scope.
func (s *Server) runScheduledSourceSync(ctx context.Context, d store.DueSourceSync) error {
	// Load the source to read its cadence (DueSourceSync does not carry it) and to
	// rebuild the connector from stored credentials.
	detail, err := s.store.DataSourceByID(ctx, d.OrgID, d.ActorUserID, d.ID)
	if err != nil {
		return err
	}
	next := nextSyncRun(syncCadenceOf(detail.Source), time.Now().UTC())
	syncID, err := s.store.StartSourceSync(ctx, d.OrgID, d.ActorUserID, d.ID, "scheduled", d.SyncMode)
	if err != nil {
		return err
	}

	fail := func(msg string) error {
		_ = s.store.SetSourceStatus(ctx, d.OrgID, d.ActorUserID, d.ID, "error", msg, "")
		return s.store.FinishSourceSync(ctx, d.OrgID, d.ActorUserID, syncID, d.ID, "failed", 0, 0, msg, next, true, "")
	}

	if detail.Source.Kind != "postgres" || !connectors.IsImplemented(detail.Source.Kind) {
		return fail("connector not implemented for scheduled sync")
	}
	if s.cipher == nil {
		return fail("credential encryption is not configured")
	}
	password, err := s.decryptPGCredentials(ctx, d.OrgID, d.ActorUserID, d.ID)
	if err != nil {
		return fail("could not load credentials: " + err.Error())
	}
	conn, err := connectors.NewPostgres(ctx, connectors.PostgresConfig{
		Host: detail.Source.Host, Port: detail.Source.Port, Database: detail.Source.Database,
		Username: detail.Source.DBUsername, Password: password, SSLMode: detail.Source.SSLMode,
	}, connectors.DefaultLimits)
	if err == nil {
		err = conn.TestConnection(ctx)
	}
	if err != nil {
		return fail("could not connect: " + err.Error())
	}
	defer conn.Close()

	disc, err := s.discoverPostgres(ctx, conn)
	if err != nil {
		return fail("schema discovery failed: " + err.Error())
	}
	if err := s.store.SaveDiscoveredSchema(ctx, d.OrgID, d.ActorUserID, d.ID, disc, ""); err != nil {
		return fail("save schema failed: " + err.Error())
	}

	var rowCount int64
	for _, ds := range disc.Datasets {
		if ds.RowCount != nil {
			rowCount += *ds.RowCount
		}
	}
	next = nextSyncRun(syncCadenceOf(detail.Source), time.Now().UTC())
	msg := "Scheduled sync completed."
	return s.store.FinishSourceSync(ctx, d.OrgID, d.ActorUserID, syncID, d.ID, "completed",
		len(disc.Datasets), rowCount, msg, next, true, "")
}

// syncCadenceOf reads a source's configured sync cadence off the DataSource.
func syncCadenceOf(src store.DataSource) string {
	if src.SyncCadence == "" {
		return "daily"
	}
	return src.SyncCadence
}

// nextSyncRun schedules the next scheduled sync after the current cadence period.
func nextSyncRun(cadence string, now time.Time) *time.Time {
	var t time.Time
	switch cadence {
	case "hourly":
		t = now.Add(time.Hour)
	case "weekly":
		t = now.Add(7 * 24 * time.Hour)
	default: // daily
		t = now.Add(24 * time.Hour)
	}
	return &t
}
