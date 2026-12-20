package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/business-lens/business-lens/internal/rbac"
	"github.com/business-lens/business-lens/internal/store"
)

// ctxKey is the unexported type for this package's context keys.
type ctxKey struct{}

// callerFromContext returns the authenticated caller, or nil if the request is
// unauthenticated.
func callerFromContext(ctx context.Context) *store.SessionContext {
	sc, _ := ctx.Value(ctxKey{}).(*store.SessionContext)
	return sc
}

// authenticate reads the session cookie, resolves it to a caller context, and
// stores it on the request context. It does not reject unauthenticated
// requests — the public routes rely on that — it only populates context.
func (s *Server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(sessionCookieName)
		if err != nil || cookie.Value == "" {
			next.ServeHTTP(w, r)
			return
		}
		sc, err := s.resolveSession(r.Context(), cookie.Value)
		if err != nil {
			if !errors.Is(err, store.ErrNotFound) {
				s.logger.ErrorContext(r.Context(), "session lookup failed", "error", err)
			}
			// Clear a stale/invalid cookie so the browser stops sending it.
			s.clearSessionCookie(w)
			next.ServeHTTP(w, r)
			return
		}
		ctx := context.WithValue(r.Context(), ctxKey{}, sc)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// requireAuth rejects unauthenticated requests with 401.
func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if callerFromContext(r.Context()) == nil {
			writeError(w, http.StatusUnauthorized, "unauthenticated", "sign in to continue")
			return
		}
		next(w, r)
	}
}

// requirePermission rejects callers who are not authenticated (401), have no
// active-org membership (403), or whose role lacks the permission (403). The
// role is read fresh from the database on every request (see
// store.SessionByToken), so role changes take effect immediately.
func (s *Server) requirePermission(perm rbac.Permission, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		caller := callerFromContext(r.Context())
		if caller == nil {
			writeError(w, http.StatusUnauthorized, "unauthenticated", "sign in to continue")
			return
		}
		if caller.Membership == nil {
			writeError(w, http.StatusForbidden, "no_active_org",
				"you do not have an active organization membership")
			return
		}
		if !rbac.Decide(rbac.Request{
			Role:          caller.Membership.Role,
			Permission:    perm,
			SubjectUserID: caller.User.ID,
		}) {
			writeError(w, http.StatusForbidden, "forbidden",
				"your role does not permit this action")
			return
		}
		next(w, r)
	}
}
