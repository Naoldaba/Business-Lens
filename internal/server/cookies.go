package server

import (
	"context"
	"net/http"
	"time"

	"github.com/business-lens/business-lens/internal/auth"
	"github.com/business-lens/business-lens/internal/store"
)

// resolveSession turns a plaintext session token into the caller context.
func (s *Server) resolveSession(ctx context.Context, token string) (*store.SessionContext, error) {
	sc, err := s.store.SessionByToken(ctx, auth.HashToken(token))
	if err != nil {
		return nil, err
	}
	return &sc, nil
}

// setSessionCookie writes the session cookie with the given plaintext token.
func (s *Server) setSessionCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.cfg.IsProduction(),
		SameSite: http.SameSiteLaxMode,
		Expires:  time.Now().Add(s.cfg.SessionTTL),
		MaxAge:   int(s.cfg.SessionTTL.Seconds()),
	})
}

// clearSessionCookie expires the session cookie.
func (s *Server) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   s.cfg.IsProduction(),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

// clientIP returns a best-effort client IP for audit records.
func clientIP(r *http.Request) string {
	if fwd := r.Header.Get("X-Forwarded-For"); fwd != "" {
		// First value is the original client.
		for i := 0; i < len(fwd); i++ {
			if fwd[i] == ',' {
				return fwd[:i]
			}
		}
		return fwd
	}
	return r.RemoteAddr
}
