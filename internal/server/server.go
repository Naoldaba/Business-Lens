// Package server wires the Go backend's HTTP API: authentication, the admin
// area (members, roles, org settings), and the audit log. It composes
// authentication, tenant scoping, and RBAC as middleware so every privileged
// route enforces them uniformly (docs/implementation_plan.md Phase 1).
package server

import (
	"log/slog"
	"net/http"

	"github.com/business-lens/business-lens/internal/aiclient"
	"github.com/business-lens/business-lens/internal/config"
	"github.com/business-lens/business-lens/internal/email"
	"github.com/business-lens/business-lens/internal/objectstore"
	"github.com/business-lens/business-lens/internal/rbac"
	"github.com/business-lens/business-lens/internal/secrets"
	"github.com/business-lens/business-lens/internal/store"
)

// sessionCookieName is the cookie carrying the opaque session token. It matches
// the name the web app reads (apps/web/lib/auth.ts).
const sessionCookieName = "bl_session"

// Server holds the dependencies shared by all handlers.
type Server struct {
	store   *store.Store
	logger  *slog.Logger
	cfg     config.Config
	cipher  *secrets.Cipher
	ai      aiclient.Generator
	objects objectstore.Store
	email   email.Sender
}

// New builds a Server. A failure to construct the credential cipher is logged
// and leaves cipher nil; source-credential handlers then return a clear error
// rather than operating without encryption. ai is the gRPC client for the Python
// AI service (Phase 4 NL→SQL); it may be nil in tests that do not exercise the
// analyst.
func New(st *store.Store, logger *slog.Logger, cfg config.Config, ai aiclient.Generator) *Server {
	cipher, err := secrets.NewCipher(cfg.DataEncryptionKey)
	if err != nil {
		logger.Error("credential encryption disabled: invalid DATA_ENCRYPTION_KEY", "error", err)
	}
	// Object storage is provider-agnostic (S3-compatible) and optional: an unset
	// endpoint/bucket yields a disabled store, so the app runs without one.
	objects, err := objectstore.New(objectstore.Config{
		Endpoint: cfg.S3Endpoint, Region: cfg.S3Region, AccessKey: cfg.S3AccessKey,
		SecretKey: cfg.S3SecretKey, Bucket: cfg.S3Bucket, PathStyle: cfg.S3PathStyle,
	})
	if err != nil {
		logger.Error("object storage disabled: invalid S3 configuration", "error", err)
		objects, _ = objectstore.New(objectstore.Config{})
	}
	logger.Info("object storage", "provider", objects.Provider(), "enabled", objects.Enabled())
	// Transactional email sender (Phase 15): SMTP when configured, else a log
	// sender so the stack runs without email infrastructure in dev.
	sender := email.NewSender(email.SMTPConfig{
		Host: cfg.SMTPHost, Port: cfg.SMTPPort, Username: cfg.SMTPUsername,
		Password: cfg.SMTPPassword, From: cfg.SMTPFrom,
	}, logger)
	return &Server{store: st, logger: logger, cfg: cfg, cipher: cipher, ai: ai, objects: objects, email: sender}
}

// Routes returns the HTTP handler for the API, with authentication applied to
// every request and per-route RBAC on privileged endpoints.
func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()

	// --- Public (pre-auth) ---
	mux.HandleFunc("POST /v1/auth/signup", s.handleSignup)
	mux.HandleFunc("POST /v1/auth/login", s.handleLogin)
	mux.HandleFunc("GET /v1/invitations/{token}", s.handlePreviewInvitation)
	mux.HandleFunc("POST /v1/auth/accept-invitation", s.handleAcceptInvitation)
	// Account-lifecycle email flows (Phase 15). All public: the secret token is
	// the authorization, exactly like invitation acceptance.
	mux.HandleFunc("POST /v1/auth/forgot-password", s.handleForgotPassword)
	mux.HandleFunc("POST /v1/auth/reset-password", s.handleResetPassword)
	mux.HandleFunc("POST /v1/auth/verify-email", s.handleVerifyEmail)

	// --- Authenticated (any role) ---
	mux.HandleFunc("POST /v1/auth/logout", s.requireAuth(s.handleLogout))
	mux.HandleFunc("GET /v1/me", s.requireAuth(s.handleMe))
	mux.HandleFunc("POST /v1/auth/switch-org", s.requireAuth(s.handleSwitchOrg))
	mux.HandleFunc("GET /v1/roles", s.requireAuth(s.handleListRoles))
	mux.HandleFunc("POST /v1/auth/resend-verification", s.requireAuth(s.handleResendVerification))

	// --- Profile management (own account) ---
	mux.HandleFunc("PATCH /v1/me", s.requireAuth(s.handleUpdateProfile))
	mux.HandleFunc("POST /v1/me/password", s.requireAuth(s.handleChangePassword))
	mux.HandleFunc("POST /v1/me/avatar", s.requireAuth(s.handleUploadAvatar))
	mux.HandleFunc("GET /v1/me/avatar", s.requireAuth(s.handleGetAvatar))
	mux.HandleFunc("DELETE /v1/me/avatar", s.requireAuth(s.handleDeleteAvatar))

	// --- Organization settings ---
	mux.HandleFunc("GET /v1/orgs/current", s.requirePermission(rbac.PermOrgRead, s.handleGetOrg))
	mux.HandleFunc("PATCH /v1/orgs/current", s.requirePermission(rbac.PermOrgManage, s.handleUpdateOrg))
	mux.HandleFunc("GET /v1/orgs/current/logo", s.requirePermission(rbac.PermOrgRead, s.handleGetOrgLogo))
	mux.HandleFunc("POST /v1/orgs/current/logo", s.requirePermission(rbac.PermOrgManage, s.handleUploadOrgLogo))
	mux.HandleFunc("DELETE /v1/orgs/current/logo", s.requirePermission(rbac.PermOrgManage, s.handleDeleteOrgLogo))

	// --- Members ---
	mux.HandleFunc("GET /v1/members", s.requirePermission(rbac.PermMembersRead, s.handleListMembers))
	mux.HandleFunc("PATCH /v1/members/{userID}", s.requirePermission(rbac.PermMembersManage, s.handleUpdateMemberRole))
	mux.HandleFunc("DELETE /v1/members/{userID}", s.requirePermission(rbac.PermMembersManage, s.handleRemoveMember))

	// --- Invitations ---
	mux.HandleFunc("GET /v1/invitations", s.requirePermission(rbac.PermMembersManage, s.handleListInvitations))
	mux.HandleFunc("POST /v1/invitations", s.requirePermission(rbac.PermMembersManage, s.handleCreateInvitation))
	mux.HandleFunc("DELETE /v1/invitations/{id}", s.requirePermission(rbac.PermMembersManage, s.handleRevokeInvitation))

	// --- Audit ---
	mux.HandleFunc("GET /v1/audit", s.requirePermission(rbac.PermAuditRead, s.handleListAudit))

	// --- Data sources (Phase 2) ---
	mux.HandleFunc("GET /v1/sources", s.requirePermission(rbac.PermSourcesRead, s.handleListSources))
	mux.HandleFunc("GET /v1/sources/{id}", s.requirePermission(rbac.PermSourcesRead, s.handleGetSource))
	mux.HandleFunc("GET /v1/datasets/{id}/sample", s.requirePermission(rbac.PermSourcesRead, s.handleDatasetSample))
	mux.HandleFunc("POST /v1/sources/postgres", s.requirePermission(rbac.PermSourcesManage, s.handleCreatePostgresSource))
	mux.HandleFunc("POST /v1/sources/files", s.requirePermission(rbac.PermSourcesManage, s.handleImportFile))
	mux.HandleFunc("POST /v1/sources/{id}/sync", s.requirePermission(rbac.PermSourcesManage, s.handleSyncSource))
	mux.HandleFunc("DELETE /v1/sources/{id}", s.requirePermission(rbac.PermSourcesManage, s.handleDeleteSource))

	// --- Semantic layer / governed metrics (Phase 3) ---
	mux.HandleFunc("GET /v1/metrics", s.requirePermission(rbac.PermMetricsRead, s.handleListMetrics))
	mux.HandleFunc("GET /v1/metrics/{id}", s.requirePermission(rbac.PermMetricsRead, s.handleGetMetric))
	mux.HandleFunc("POST /v1/metrics", s.requirePermission(rbac.PermMetricsManage, s.handleCreateMetric))
	mux.HandleFunc("PATCH /v1/metrics/{id}", s.requirePermission(rbac.PermMetricsManage, s.handleUpdateMetric))
	mux.HandleFunc("POST /v1/metrics/{id}/status", s.requirePermission(rbac.PermMetricsManage, s.handleSetMetricStatus))
	mux.HandleFunc("POST /v1/metrics/{id}/revert", s.requirePermission(rbac.PermMetricsManage, s.handleRevertMetric))
	mux.HandleFunc("DELETE /v1/metrics/{id}", s.requirePermission(rbac.PermMetricsManage, s.handleDeleteMetric))
	mux.HandleFunc("GET /v1/dimensions", s.requirePermission(rbac.PermMetricsRead, s.handleListDimensions))
	mux.HandleFunc("POST /v1/dimensions", s.requirePermission(rbac.PermMetricsManage, s.handleCreateDimension))
	mux.HandleFunc("GET /v1/glossary", s.requirePermission(rbac.PermMetricsRead, s.handleListGlossary))
	mux.HandleFunc("POST /v1/glossary", s.requirePermission(rbac.PermMetricsManage, s.handleCreateGlossaryTerm))
	mux.HandleFunc("GET /v1/semantic/resolve", s.requirePermission(rbac.PermMetricsRead, s.handleResolveTerm))

	// --- AI Data Analyst: NL→SQL (Phase 4) ---
	mux.HandleFunc("POST /v1/analyst/query", s.requirePermission(rbac.PermDataQuery, s.handleAnalystQuery))
	mux.HandleFunc("GET /v1/analyst/suggestions", s.requirePermission(rbac.PermDataQuery, s.handleAnalystSuggestions))

	// --- Conversations & saved analyses (Phase 6) ---
	mux.HandleFunc("GET /v1/conversations", s.requirePermission(rbac.PermDataQuery, s.handleListConversations))
	mux.HandleFunc("GET /v1/conversations/{id}", s.requirePermission(rbac.PermDataQuery, s.handleGetConversation))
	mux.HandleFunc("GET /v1/analyses", s.requirePermission(rbac.PermDataQuery, s.handleListSavedAnalyses))
	mux.HandleFunc("POST /v1/analyses", s.requirePermission(rbac.PermDataQuery, s.handleSaveAnalysis))
	mux.HandleFunc("GET /v1/analyses/{id}", s.requirePermission(rbac.PermDataQuery, s.handleGetSavedAnalysis))
	mux.HandleFunc("DELETE /v1/analyses/{id}", s.requirePermission(rbac.PermDataQuery, s.handleDeleteSavedAnalysis))

	// --- Dashboards (Phase 7) ---
	mux.HandleFunc("GET /v1/dashboards", s.requirePermission(rbac.PermDashboardsRead, s.handleListDashboards))
	// Dashboards advanced (Phase 10): generation from a prompt or template.
	mux.HandleFunc("GET /v1/dashboards/templates", s.requirePermission(rbac.PermDashboardsRead, s.handleDashboardTemplates))
	mux.HandleFunc("POST /v1/dashboards/generate", s.requirePermission(rbac.PermDashboardsManage, s.handleGenerateDashboard))
	mux.HandleFunc("GET /v1/dashboards/{id}", s.requirePermission(rbac.PermDashboardsRead, s.handleGetDashboard))
	mux.HandleFunc("POST /v1/dashboards", s.requirePermission(rbac.PermDashboardsManage, s.handleCreateDashboard))
	mux.HandleFunc("PATCH /v1/dashboards/{id}", s.requirePermission(rbac.PermDashboardsManage, s.handleUpdateDashboard))
	mux.HandleFunc("DELETE /v1/dashboards/{id}", s.requirePermission(rbac.PermDashboardsManage, s.handleDeleteDashboard))
	mux.HandleFunc("POST /v1/dashboards/{id}/duplicate", s.requirePermission(rbac.PermDashboardsManage, s.handleDuplicateDashboard))
	mux.HandleFunc("POST /v1/dashboards/{id}/tiles", s.requirePermission(rbac.PermDashboardsManage, s.handleAddTile))
	mux.HandleFunc("POST /v1/dashboards/{id}/tiles/reorder", s.requirePermission(rbac.PermDashboardsManage, s.handleReorderTiles))
	mux.HandleFunc("PATCH /v1/dashboards/{id}/tiles/{tileID}", s.requirePermission(rbac.PermDashboardsManage, s.handleUpdateTile))
	mux.HandleFunc("DELETE /v1/dashboards/{id}/tiles/{tileID}", s.requirePermission(rbac.PermDashboardsManage, s.handleDeleteTile))

	// --- KPI alerts & AI weekly summaries (Phase 8) ---
	mux.HandleFunc("GET /v1/alerts", s.requirePermission(rbac.PermAlertsRead, s.handleListAlerts))
	mux.HandleFunc("POST /v1/alerts", s.requirePermission(rbac.PermAlertsManage, s.handleCreateAlert))
	mux.HandleFunc("PATCH /v1/alerts/{id}", s.requirePermission(rbac.PermAlertsManage, s.handleUpdateAlert))
	mux.HandleFunc("DELETE /v1/alerts/{id}", s.requirePermission(rbac.PermAlertsManage, s.handleDeleteAlert))
	mux.HandleFunc("POST /v1/alerts/{id}/run", s.requirePermission(rbac.PermAlertsManage, s.handleRunAlert))
	mux.HandleFunc("GET /v1/alerts/events", s.requirePermission(rbac.PermAlertsRead, s.handleListAlertEvents))
	mux.HandleFunc("POST /v1/alerts/events/{id}/acknowledge", s.requirePermission(rbac.PermAlertsRead, s.handleAcknowledgeEvent))
	mux.HandleFunc("GET /v1/summaries/weekly", s.requirePermission(rbac.PermAlertsRead, s.handleGetWeeklySummary))
	mux.HandleFunc("POST /v1/summaries/weekly", s.requirePermission(rbac.PermAlertsManage, s.handleGenerateWeeklySummary))

	// --- Automated insights & anomaly detection (Phase 9) ---
	mux.HandleFunc("GET /v1/insights", s.requirePermission(rbac.PermInsightsRead, s.handleListInsights))
	mux.HandleFunc("POST /v1/insights/scan", s.requirePermission(rbac.PermInsightsManage, s.handleScanInsights))
	mux.HandleFunc("POST /v1/insights/{id}/status", s.requirePermission(rbac.PermInsightsManage, s.handleSetInsightStatus))
	mux.HandleFunc("GET /v1/targets", s.requirePermission(rbac.PermInsightsRead, s.handleListTargets))
	mux.HandleFunc("PUT /v1/metrics/{id}/target", s.requirePermission(rbac.PermInsightsManage, s.handleSetTarget))
	mux.HandleFunc("DELETE /v1/metrics/{id}/target", s.requirePermission(rbac.PermInsightsManage, s.handleDeleteTarget))

	// --- Reports Center (Phase 10) ---
	mux.HandleFunc("GET /v1/reports", s.requirePermission(rbac.PermReportsRead, s.handleListReports))
	mux.HandleFunc("GET /v1/reports/templates", s.requirePermission(rbac.PermReportsRead, s.handleReportTemplates))
	mux.HandleFunc("GET /v1/reports/runs", s.requirePermission(rbac.PermReportsRead, s.handleListReportRuns))
	mux.HandleFunc("GET /v1/reports/runs/{id}", s.requirePermission(rbac.PermReportsRead, s.handleGetReportRun))
	mux.HandleFunc("POST /v1/reports", s.requirePermission(rbac.PermReportsManage, s.handleCreateReport))
	mux.HandleFunc("PATCH /v1/reports/{id}", s.requirePermission(rbac.PermReportsManage, s.handleUpdateReport))
	mux.HandleFunc("DELETE /v1/reports/{id}", s.requirePermission(rbac.PermReportsManage, s.handleDeleteReport))
	mux.HandleFunc("POST /v1/reports/{id}/run", s.requirePermission(rbac.PermReportsManage, s.handleRunReport))

	// --- Forecasting & what-if (Phase 11) ---
	mux.HandleFunc("GET /v1/forecasts", s.requirePermission(rbac.PermForecastsRead, s.handleListForecasts))
	mux.HandleFunc("POST /v1/forecasts/preview", s.requirePermission(rbac.PermForecastsRead, s.handlePreviewForecast))
	mux.HandleFunc("GET /v1/forecasts/{id}", s.requirePermission(rbac.PermForecastsRead, s.handleGetForecast))
	mux.HandleFunc("POST /v1/forecasts", s.requirePermission(rbac.PermForecastsManage, s.handleCreateForecast))
	mux.HandleFunc("PATCH /v1/forecasts/{id}", s.requirePermission(rbac.PermForecastsManage, s.handleUpdateForecast))
	mux.HandleFunc("DELETE /v1/forecasts/{id}", s.requirePermission(rbac.PermForecastsManage, s.handleDeleteForecast))
	mux.HandleFunc("POST /v1/forecasts/{id}/run", s.requirePermission(rbac.PermForecastsManage, s.handleRunForecast))

	// --- Proactive AI agents (Phase 12) ---
	mux.HandleFunc("GET /v1/agents", s.requirePermission(rbac.PermAgentsRead, s.handleListAgents))
	mux.HandleFunc("GET /v1/agents/templates", s.requirePermission(rbac.PermAgentsRead, s.handleAgentTemplates))
	mux.HandleFunc("GET /v1/agents/runs", s.requirePermission(rbac.PermAgentsRead, s.handleListAgentRuns))
	mux.HandleFunc("GET /v1/agents/runs/{id}", s.requirePermission(rbac.PermAgentsRead, s.handleGetAgentRun))
	mux.HandleFunc("GET /v1/agents/approvals", s.requirePermission(rbac.PermAgentsRead, s.handleListApprovals))
	mux.HandleFunc("POST /v1/agents/approvals/{id}/decision", s.requirePermission(rbac.PermAgentsApprove, s.handleDecideApproval))
	mux.HandleFunc("GET /v1/agents/{id}", s.requirePermission(rbac.PermAgentsRead, s.handleGetAgent))
	mux.HandleFunc("POST /v1/agents", s.requirePermission(rbac.PermAgentsManage, s.handleCreateAgent))
	mux.HandleFunc("PATCH /v1/agents/{id}", s.requirePermission(rbac.PermAgentsManage, s.handleUpdateAgent))
	mux.HandleFunc("DELETE /v1/agents/{id}", s.requirePermission(rbac.PermAgentsManage, s.handleDeleteAgent))
	mux.HandleFunc("POST /v1/agents/{id}/run", s.requirePermission(rbac.PermAgentsManage, s.handleRunAgent))

	// --- Controlled business actions (Phase 13) ---
	mux.HandleFunc("GET /v1/actions", s.requirePermission(rbac.PermActionsRead, s.handleListActions))
	mux.HandleFunc("POST /v1/actions", s.requirePermission(rbac.PermActionsManage, s.handleCreateAction))
	mux.HandleFunc("POST /v1/actions/{id}/decision", s.requirePermission(rbac.PermActionsApprove, s.handleDecideAction))
	mux.HandleFunc("POST /v1/actions/{id}/rollback", s.requirePermission(rbac.PermActionsApprove, s.handleRollbackAction))
	mux.HandleFunc("GET /v1/action-destinations", s.requirePermission(rbac.PermActionsRead, s.handleListDestinations))
	mux.HandleFunc("POST /v1/action-destinations", s.requirePermission(rbac.PermActionsManage, s.handleCreateDestination))
	mux.HandleFunc("DELETE /v1/action-destinations/{id}", s.requirePermission(rbac.PermActionsManage, s.handleDeleteDestination))
	mux.HandleFunc("GET /v1/tasks", s.requirePermission(rbac.PermActionsRead, s.handleListTasks))
	mux.HandleFunc("POST /v1/tasks", s.requirePermission(rbac.PermActionsManage, s.handleCreateTask))
	mux.HandleFunc("POST /v1/tasks/{id}/status", s.requirePermission(rbac.PermActionsManage, s.handleSetTaskStatus))
	mux.HandleFunc("GET /v1/workflows", s.requirePermission(rbac.PermActionsRead, s.handleListWorkflows))
	mux.HandleFunc("POST /v1/workflows", s.requirePermission(rbac.PermActionsManage, s.handleCreateWorkflow))
	mux.HandleFunc("PATCH /v1/workflows/{id}", s.requirePermission(rbac.PermActionsManage, s.handleUpdateWorkflow))
	mux.HandleFunc("DELETE /v1/workflows/{id}", s.requirePermission(rbac.PermActionsManage, s.handleDeleteWorkflow))
	mux.HandleFunc("POST /v1/workflows/{id}/run", s.requirePermission(rbac.PermActionsManage, s.handleRunWorkflow))

	// --- Expanded connectivity & governance (Phase 14) ---
	mux.HandleFunc("GET /v1/connectors", s.requirePermission(rbac.PermSourcesRead, s.handleListConnectors))
	mux.HandleFunc("GET /v1/sources/{id}/syncs", s.requirePermission(rbac.PermSourcesRead, s.handleListSourceSyncs))
	mux.HandleFunc("PATCH /v1/sources/{id}/sync-schedule", s.requirePermission(rbac.PermSourcesManage, s.handleUpdateSyncSchedule))
	mux.HandleFunc("GET /v1/storage/status", s.requirePermission(rbac.PermGovernanceRead, s.handleStorageStatus))
	mux.HandleFunc("GET /v1/governance/models", s.requirePermission(rbac.PermGovernanceRead, s.handleAvailableModels))
	mux.HandleFunc("GET /v1/governance", s.requirePermission(rbac.PermGovernanceRead, s.handleGetGovernance))
	mux.HandleFunc("PUT /v1/governance", s.requirePermission(rbac.PermGovernanceManage, s.handleUpdateGovernance))
	mux.HandleFunc("GET /v1/governance/sensitive-columns", s.requirePermission(rbac.PermGovernanceRead, s.handleListSensitiveColumns))
	mux.HandleFunc("POST /v1/datasets/{id}/columns/{column}/sensitivity", s.requirePermission(rbac.PermGovernanceManage, s.handleSetColumnSensitivity))

	// authenticate runs on every request to populate the caller context; it
	// never blocks (requireAuth / requirePermission do the gating).
	return s.authenticate(mux)
}
