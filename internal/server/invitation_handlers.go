package server

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/business-lens/business-lens/internal/auth"
	"github.com/business-lens/business-lens/internal/logging"
	"github.com/business-lens/business-lens/internal/store"
)

// loadValidInvitation resolves a plaintext token to a still-valid, pending
// invitation. It returns a user-facing reason string when the invitation
// cannot be used.
func (s *Server) loadValidInvitation(r *http.Request, token string) (store.Invitation, string) {
	inv, err := s.store.InvitationByTokenHash(r.Context(), auth.HashToken(token))
	if errors.Is(err, store.ErrNotFound) {
		return store.Invitation{}, "invitation not found"
	}
	if err != nil {
		s.logger.ErrorContext(r.Context(), "invitation lookup failed", "error", err)
		return store.Invitation{}, "invitation lookup failed"
	}
	if inv.Status != "pending" {
		return store.Invitation{}, "this invitation is no longer " + "pending (status: " + inv.Status + ")"
	}
	if time.Now().After(inv.ExpiresAt) {
		return store.Invitation{}, "this invitation has expired"
	}
	return inv, ""
}

// handlePreviewInvitation lets the accept page show who/what an invitation is
// for before the recipient commits. Public (token is the authorization).
func (s *Server) handlePreviewInvitation(w http.ResponseWriter, r *http.Request) {
	inv, reason := s.loadValidInvitation(r, r.PathValue("token"))
	if reason != "" {
		writeError(w, http.StatusNotFound, "invalid_invitation", reason)
		return
	}
	// Does an account already exist for the invited email? The accept form uses
	// this to decide whether to ask for a new password.
	_, err := s.store.UserByEmail(r.Context(), inv.Email)
	accountExists := err == nil

	writeJSON(w, http.StatusOK, map[string]any{
		"email":          inv.Email,
		"role":           inv.Role,
		"account_exists": accountExists,
	})
}

type acceptInvitationRequest struct {
	Token    string `json:"token"`
	Name     string `json:"name"`
	Password string `json:"password"`
}

// handleAcceptInvitation accepts an invitation: it creates the account if the
// invited email is new, adds the membership, and signs the user in. Public,
// authorized by the secret token.
func (s *Server) handleAcceptInvitation(w http.ResponseWriter, r *http.Request) {
	var req acceptInvitationRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	inv, reason := s.loadValidInvitation(r, req.Token)
	if reason != "" {
		writeError(w, http.StatusBadRequest, "invalid_invitation", reason)
		return
	}

	existing, err := s.store.UserByEmail(r.Context(), inv.Email)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.internalError(w, r, "accept lookup", err)
		return
	}

	in := store.AcceptInvitationInput{
		InvitationID:  inv.ID,
		OrgID:         inv.OrganizationID,
		Role:          inv.Role,
		Email:         inv.Email,
		UserAgent:     r.UserAgent(),
		IP:            clientIP(r),
		CorrelationID: logging.CorrelationID(r.Context()),
		SessionTTL:    s.cfg.SessionTTL,
	}

	if errors.Is(err, store.ErrNotFound) {
		// New account: a password is required.
		hash, herr := auth.HashPassword(req.Password)
		if herr != nil {
			writeError(w, http.StatusBadRequest, "weak_password", herr.Error())
			return
		}
		in.NewUserPasswordHash = hash
		in.Name = strings.TrimSpace(req.Name)
	} else {
		// Existing account: join under the invited email's existing identity.
		in.UserID = existing.ID
		in.Name = existing.Name
	}

	token, tokenHash, err := auth.NewSessionToken()
	if err != nil {
		s.internalError(w, r, "generate token", err)
		return
	}
	in.SessionTokenHash = tokenHash

	res, err := s.store.AcceptInvitation(r.Context(), in)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "conflict", err.Error())
		return
	}
	if err != nil {
		s.internalError(w, r, "accept invitation", err)
		return
	}

	s.setSessionCookie(w, token)
	caller := &store.SessionContext{Session: res.Session, User: res.User, Membership: &res.Membership}
	me, err := s.buildMe(r.Context(), caller)
	if err != nil {
		s.internalError(w, r, "build me", err)
		return
	}
	writeJSON(w, http.StatusOK, me)
}
