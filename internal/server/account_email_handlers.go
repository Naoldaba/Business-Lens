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

// Account-lifecycle email flows (docs/implementation_plan.md Phase 15): password
// reset and email confirmation. Each issues a single-use secret token, stores
// only its hash, and enqueues the email transactionally (internal/store/email.go).

const (
	passwordResetTTL = 1 * time.Hour
	verificationTTL  = 48 * time.Hour
)

// authLink builds a public web link carrying a plaintext token, e.g.
// https://app.example.com/reset-password?token=...
func (s *Server) authLink(path, token string) string {
	return s.cfg.AppBaseURL + path + "?token=" + token
}

type forgotPasswordRequest struct {
	Email string `json:"email"`
}

// handleForgotPassword starts a password reset. It always responds 200 with the
// same body whether or not the email is registered, so it cannot be used to
// enumerate accounts.
func (s *Server) handleForgotPassword(w http.ResponseWriter, r *http.Request) {
	var req forgotPasswordRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Email = strings.TrimSpace(req.Email)
	ok := map[string]string{"status": "ok"}
	if !emailRe.MatchString(req.Email) {
		// Don't reveal validation either; a malformed email simply matches nothing.
		writeJSON(w, http.StatusOK, ok)
		return
	}
	token, tokenHash, err := auth.NewSessionToken()
	if err != nil {
		s.internalError(w, r, "generate reset token", err)
		return
	}
	link := s.authLink("/reset-password", token)
	err = s.store.CreatePasswordReset(r.Context(), req.Email, tokenHash, link,
		passwordResetTTL, logging.CorrelationID(r.Context()))
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.internalError(w, r, "create password reset", err)
		return
	}
	writeJSON(w, http.StatusOK, ok)
}

type resetPasswordRequest struct {
	Token    string `json:"token"`
	Password string `json:"password"`
}

// handleResetPassword completes a reset: it validates the token, sets the new
// password, and revokes the user's other sessions. Public (token is the auth).
func (s *Server) handleResetPassword(w http.ResponseWriter, r *http.Request) {
	var req resetPasswordRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Token) == "" {
		writeError(w, http.StatusBadRequest, "invalid_token", "a reset token is required")
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeError(w, http.StatusBadRequest, "weak_password", err.Error())
		return
	}
	err = s.store.ConsumePasswordReset(r.Context(), auth.HashToken(req.Token), hash,
		logging.CorrelationID(r.Context()))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusBadRequest, "invalid_token", "this reset link is invalid or has expired")
		return
	}
	if err != nil {
		s.internalError(w, r, "reset password", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

type verifyEmailRequest struct {
	Token string `json:"token"`
}

// handleVerifyEmail confirms an email address from its verification token.
// Public (token is the auth).
func (s *Server) handleVerifyEmail(w http.ResponseWriter, r *http.Request) {
	var req verifyEmailRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Token) == "" {
		writeError(w, http.StatusBadRequest, "invalid_token", "a verification token is required")
		return
	}
	err := s.store.ConsumeEmailVerification(r.Context(), auth.HashToken(req.Token),
		logging.CorrelationID(r.Context()))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusBadRequest, "invalid_token", "this confirmation link is invalid or has expired")
		return
	}
	if err != nil {
		s.internalError(w, r, "verify email", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleResendVerification re-sends the confirmation email to the signed-in
// user's address.
func (s *Server) handleResendVerification(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	if err := s.sendVerificationEmail(r, caller.User.ID, caller.User.Email, caller.User.Name); err != nil {
		s.internalError(w, r, "resend verification", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// sendVerificationEmail issues a fresh verification token and enqueues the
// confirmation email. Shared by signup and resend.
func (s *Server) sendVerificationEmail(r *http.Request, userID, emailAddr, name string) error {
	token, tokenHash, err := auth.NewSessionToken()
	if err != nil {
		return err
	}
	link := s.authLink("/verify-email", token)
	return s.store.CreateEmailVerification(r.Context(), userID, emailAddr, name, tokenHash, link,
		verificationTTL, logging.CorrelationID(r.Context()))
}
