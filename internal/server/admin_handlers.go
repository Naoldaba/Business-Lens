package server

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/business-lens/business-lens/internal/auth"
	"github.com/business-lens/business-lens/internal/logging"
	"github.com/business-lens/business-lens/internal/rbac"
	"github.com/business-lens/business-lens/internal/store"
)

// --- Organization settings ----------------------------------------------

func (s *Server) handleGetOrg(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	org, err := s.store.OrganizationByID(r.Context(), caller.Session.OrganizationID, caller.User.ID)
	if err != nil {
		s.internalError(w, r, "get org", err)
		return
	}
	writeJSON(w, http.StatusOK, orgDTO{ID: org.ID, Name: org.Name, Slug: org.Slug})
}

type updateOrgRequest struct {
	Name string `json:"name"`
}

func (s *Server) handleUpdateOrg(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	var req updateOrgRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "name is required")
		return
	}
	org, err := s.store.UpdateOrganization(r.Context(), caller.Session.OrganizationID,
		caller.User.ID, req.Name, logging.CorrelationID(r.Context()))
	if err != nil {
		s.internalError(w, r, "update org", err)
		return
	}
	writeJSON(w, http.StatusOK, orgDTO{ID: org.ID, Name: org.Name, Slug: org.Slug})
}

// --- Members -------------------------------------------------------------

type memberDTO struct {
	UserID string    `json:"user_id"`
	Email  string    `json:"email"`
	Name   string    `json:"name"`
	Role   rbac.Role `json:"role"`
}

func (s *Server) handleListMembers(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	members, err := s.store.ListMembers(r.Context(), caller.Session.OrganizationID, caller.User.ID)
	if err != nil {
		s.internalError(w, r, "list members", err)
		return
	}
	out := make([]memberDTO, 0, len(members))
	for _, m := range members {
		out = append(out, memberDTO{UserID: m.UserID, Email: m.Email, Name: m.Name, Role: m.Role})
	}
	writeJSON(w, http.StatusOK, map[string]any{"members": out})
}

type updateRoleRequest struct {
	Role string `json:"role"`
}

func (s *Server) handleUpdateMemberRole(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	targetUserID := r.PathValue("userID")
	var req updateRoleRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	role := rbac.Role(req.Role)
	if !role.Valid() {
		writeError(w, http.StatusBadRequest, "invalid_role", "role must be admin, analyst, or viewer")
		return
	}
	m, err := s.store.UpdateMemberRole(r.Context(), caller.Session.OrganizationID,
		caller.User.ID, targetUserID, role, logging.CorrelationID(r.Context()))
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "that user is not a member of this organization")
		return
	case errors.Is(err, store.ErrLastAdmin):
		writeError(w, http.StatusConflict, "last_admin", "an organization must keep at least one admin")
		return
	case err != nil:
		s.internalError(w, r, "update role", err)
		return
	}
	writeJSON(w, http.StatusOK, memberDTO{UserID: m.UserID, Role: m.Role})
}

func (s *Server) handleRemoveMember(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	targetUserID := r.PathValue("userID")
	err := s.store.RemoveMember(r.Context(), caller.Session.OrganizationID,
		caller.User.ID, targetUserID, logging.CorrelationID(r.Context()))
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "that user is not a member of this organization")
		return
	case errors.Is(err, store.ErrLastAdmin):
		writeError(w, http.StatusConflict, "last_admin", "an organization must keep at least one admin")
		return
	case err != nil:
		s.internalError(w, r, "remove member", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "removed"})
}

// --- Invitations ---------------------------------------------------------

type invitationDTO struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	Role      rbac.Role `json:"role"`
	Status    string    `json:"status"`
	CreatedAt string    `json:"created_at"`
	ExpiresAt string    `json:"expires_at"`
}

func toInvitationDTO(inv store.Invitation) invitationDTO {
	return invitationDTO{
		ID: inv.ID, Email: inv.Email, Role: inv.Role, Status: inv.Status,
		CreatedAt: inv.CreatedAt.Format("2006-01-02T15:04:05Z07:00"),
		ExpiresAt: inv.ExpiresAt.Format("2006-01-02T15:04:05Z07:00"),
	}
}

func (s *Server) handleListInvitations(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	invs, err := s.store.ListInvitations(r.Context(), caller.Session.OrganizationID, caller.User.ID)
	if err != nil {
		s.internalError(w, r, "list invitations", err)
		return
	}
	out := make([]invitationDTO, 0, len(invs))
	for _, inv := range invs {
		out = append(out, toInvitationDTO(inv))
	}
	writeJSON(w, http.StatusOK, map[string]any{"invitations": out})
}

type createInvitationRequest struct {
	Email string `json:"email"`
	Role  string `json:"role"`
}

func (s *Server) handleCreateInvitation(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	var req createInvitationRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Email = strings.TrimSpace(req.Email)
	if !emailRe.MatchString(req.Email) {
		writeError(w, http.StatusBadRequest, "invalid_email", "a valid email is required")
		return
	}
	role := rbac.Role(req.Role)
	if !role.Valid() {
		writeError(w, http.StatusBadRequest, "invalid_role", "role must be admin, analyst, or viewer")
		return
	}

	token, tokenHash, err := auth.NewSessionToken()
	if err != nil {
		s.internalError(w, r, "generate invite token", err)
		return
	}
	inv, err := s.store.CreateInvitation(r.Context(), store.CreateInvitationInput{
		OrgID:         caller.Session.OrganizationID,
		ActorUserID:   caller.User.ID,
		Email:         req.Email,
		Role:          role,
		TokenHash:     tokenHash,
		TTL:           s.cfg.InvitationTTL,
		CorrelationID: logging.CorrelationID(r.Context()),
		// Enqueue the invitation email transactionally with the invite row.
		InviteLink: s.authLink("/invite", token),
	})
	if err != nil {
		s.internalError(w, r, "create invitation", err)
		return
	}

	// The invitation email is enqueued transactionally (Phase 15). The plaintext
	// token is still returned once so the inviter can also share the link
	// directly (e.g. when email delivery is not configured).
	resp := map[string]any{
		"invitation": toInvitationDTO(inv),
		"token":      token,
	}
	writeJSON(w, http.StatusCreated, resp)
}

func (s *Server) handleRevokeInvitation(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	invID := r.PathValue("id")
	err := s.store.RevokeInvitation(r.Context(), caller.Session.OrganizationID,
		caller.User.ID, invID, logging.CorrelationID(r.Context()))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no pending invitation with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "revoke invitation", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "revoked"})
}

// --- Audit ---------------------------------------------------------------

func (s *Server) handleListAudit(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	limit := 100
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			limit = n
		}
	}
	entries, err := s.store.ListAudit(r.Context(), caller.Session.OrganizationID, caller.User.ID, limit)
	if err != nil {
		s.internalError(w, r, "list audit", err)
		return
	}
	if entries == nil {
		entries = []store.AuditEntry{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}
