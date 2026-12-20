// Package server wires the Go backend's HTTP API: authentication, the admin
// area (members, roles, org settings), and the audit log. It composes
// authentication, tenant scoping, and RBAC as middleware so every privileged
// route enforces them uniformly (docs/implementation_plan.md Phase 1).
package server

import (
	"log/slog"
	"net/http"

	"github.com/business-lens/business-lens/internal/config"
	"github.com/business-lens/business-lens/internal/rbac"
	"github.com/business-lens/business-lens/internal/store"
)

// sessionCookieName is the cookie carrying the opaque session token. It matches
// the name the web app reads (apps/web/lib/auth.ts).
const sessionCookieName = "bl_session"

// Server holds the dependencies shared by all handlers.
type Server struct {
	store  *store.Store
	logger *slog.Logger
	cfg    config.Config
}

// New builds a Server.
func New(st *store.Store, logger *slog.Logger, cfg config.Config) *Server {
	return &Server{store: st, logger: logger, cfg: cfg}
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

	// --- Authenticated (any role) ---
	mux.HandleFunc("POST /v1/auth/logout", s.requireAuth(s.handleLogout))
	mux.HandleFunc("GET /v1/me", s.requireAuth(s.handleMe))
	mux.HandleFunc("POST /v1/auth/switch-org", s.requireAuth(s.handleSwitchOrg))
	mux.HandleFunc("GET /v1/roles", s.requireAuth(s.handleListRoles))

	// --- Organization settings ---
	mux.HandleFunc("GET /v1/orgs/current", s.requirePermission(rbac.PermOrgRead, s.handleGetOrg))
	mux.HandleFunc("PATCH /v1/orgs/current", s.requirePermission(rbac.PermOrgManage, s.handleUpdateOrg))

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

	// authenticate runs on every request to populate the caller context; it
	// never blocks (requireAuth / requirePermission do the gating).
	return s.authenticate(mux)
}
