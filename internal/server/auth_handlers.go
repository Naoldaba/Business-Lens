package server

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/business-lens/business-lens/internal/auth"
	"github.com/business-lens/business-lens/internal/id"
	"github.com/business-lens/business-lens/internal/logging"
	"github.com/business-lens/business-lens/internal/rbac"
	"github.com/business-lens/business-lens/internal/store"
)

var (
	emailRe = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)
	slugRe  = regexp.MustCompile(`[^a-z0-9]+`)
)

// --- Response shapes -----------------------------------------------------

type userDTO struct {
	ID                string    `json:"id"`
	Email             string    `json:"email"`
	Name              string    `json:"name"`
	JobTitle          string    `json:"job_title"`
	Timezone          string    `json:"timezone"`
	AvatarURL         string    `json:"avatar_url"`
	PasswordChangedAt time.Time `json:"password_changed_at"`
}

type orgDTO struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
	// Branding, populated for the active organization so the sidebar can show it.
	AccentColor string `json:"accent_color,omitempty"`
	LogoURL     string `json:"logo_url,omitempty"`
}

type meResponse struct {
	User          userDTO            `json:"user"`
	ActiveOrg     *orgDTO            `json:"active_organization"`
	Role          rbac.Role          `json:"role,omitempty"`
	Permissions   []rbac.Permission  `json:"permissions"`
	Organizations []orgMembershipDTO `json:"organizations"`
}

type orgMembershipDTO struct {
	Organization orgDTO    `json:"organization"`
	Role         rbac.Role `json:"role"`
}

// buildMe assembles the /v1/me payload for a caller.
func (s *Server) buildMe(ctx context.Context, caller *store.SessionContext) (meResponse, error) {
	// The session context carries only the core identity; load the full profile
	// (job title, timezone, avatar, password age) for the /me payload.
	user := caller.User
	if full, err := s.store.UserByID(ctx, caller.User.ID); err == nil {
		user = full
	} else if !errors.Is(err, store.ErrNotFound) {
		return meResponse{}, err
	}
	resp := meResponse{
		User: userDTO{
			ID: user.ID, Email: user.Email, Name: user.Name,
			JobTitle: user.JobTitle, Timezone: user.Timezone,
			AvatarURL:         userAvatarURL(user),
			PasswordChangedAt: user.PasswordChangedAt,
		},
		Permissions: []rbac.Permission{},
	}
	if caller.Membership != nil {
		resp.Role = caller.Membership.Role
		resp.Permissions = rbac.Permissions(caller.Membership.Role)
	}
	if caller.Session.OrganizationID != "" {
		org, err := s.store.OrganizationByID(ctx, caller.Session.OrganizationID, caller.User.ID)
		if err == nil {
			resp.ActiveOrg = &orgDTO{
				ID: org.ID, Name: org.Name, Slug: org.Slug,
				AccentColor: org.AccentColor, LogoURL: orgLogoURL(org),
			}
		} else if !errors.Is(err, store.ErrNotFound) {
			return meResponse{}, err
		}
	}
	orgs, err := s.store.OrganizationsForUser(ctx, caller.User.ID)
	if err != nil {
		return meResponse{}, err
	}
	for _, om := range orgs {
		resp.Organizations = append(resp.Organizations, orgMembershipDTO{
			Organization: orgDTO{ID: om.Organization.ID, Name: om.Organization.Name, Slug: om.Organization.Slug},
			Role:         om.Role,
		})
	}
	return resp, nil
}

// --- Signup --------------------------------------------------------------

type signupRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	Name     string `json:"name"`
	OrgName  string `json:"organization_name"`
}

func (s *Server) handleSignup(w http.ResponseWriter, r *http.Request) {
	var req signupRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Email = strings.TrimSpace(req.Email)
	req.OrgName = strings.TrimSpace(req.OrgName)
	req.Name = strings.TrimSpace(req.Name)

	if !emailRe.MatchString(req.Email) {
		writeError(w, http.StatusBadRequest, "invalid_email", "a valid email is required")
		return
	}
	if req.OrgName == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "organization_name is required")
		return
	}

	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeError(w, http.StatusBadRequest, "weak_password", err.Error())
		return
	}
	token, tokenHash, err := auth.NewSessionToken()
	if err != nil {
		s.internalError(w, r, "generate token", err)
		return
	}

	res, err := s.store.Signup(r.Context(), store.SignupInput{
		OrgName:          req.OrgName,
		OrgSlug:          s.uniqueSlug(req.OrgName),
		Email:            req.Email,
		Name:             req.Name,
		PasswordHash:     hash,
		SessionTokenHash: tokenHash,
		SessionTTL:       s.cfg.SessionTTL,
		UserAgent:        r.UserAgent(),
		IP:               clientIP(r),
		CorrelationID:    logging.CorrelationID(r.Context()),
	})
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeError(w, http.StatusConflict, "conflict", err.Error())
			return
		}
		s.internalError(w, r, "signup", err)
		return
	}

	// Send the email-confirmation (Phase 15). Best-effort: a failure here must not
	// fail signup — the user is created and can request a resend.
	if err := s.sendVerificationEmail(r, res.User.ID, req.Email, req.Name); err != nil {
		s.logger.ErrorContext(r.Context(), "signup: enqueue verification email failed", "error", err)
	}

	s.setSessionCookie(w, token)
	caller := &store.SessionContext{Session: res.Session, User: res.User, Membership: &res.Membership}
	me, err := s.buildMe(r.Context(), caller)
	if err != nil {
		s.internalError(w, r, "build me", err)
		return
	}
	writeJSON(w, http.StatusCreated, me)
}

// --- Login ---------------------------------------------------------------

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Email = strings.TrimSpace(req.Email)

	// Resolve the user. To resist account enumeration and timing attacks, we
	// return the same error whether the email is unknown or the password wrong.
	user, err := s.store.UserByEmail(r.Context(), req.Email)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.internalError(w, r, "login lookup", err)
		return
	}
	invalid := func() {
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "email or password is incorrect")
	}
	if errors.Is(err, store.ErrNotFound) {
		// Perform a dummy verify to equalize timing, then fail.
		_, _ = auth.VerifyPassword("$2a$10$0000000000000000000000000000000000000000000000000000", req.Password)
		invalid()
		return
	}
	ok, err := auth.VerifyPassword(user.PasswordHash, req.Password)
	if err != nil {
		s.internalError(w, r, "verify password", err)
		return
	}
	if !ok {
		invalid()
		return
	}

	// Choose the user's first organization as the active one, if any.
	orgs, err := s.store.OrganizationsForUser(r.Context(), user.ID)
	if err != nil {
		s.internalError(w, r, "login orgs", err)
		return
	}
	activeOrg := ""
	var activeMembership *store.Membership
	if len(orgs) > 0 {
		activeOrg = orgs[0].Organization.ID
		activeMembership = &store.Membership{OrganizationID: activeOrg, UserID: user.ID, Role: orgs[0].Role}
	}

	token, tokenHash, err := auth.NewSessionToken()
	if err != nil {
		s.internalError(w, r, "generate token", err)
		return
	}
	session, err := s.store.Login(r.Context(), store.LoginInput{
		UserID:           user.ID,
		OrgID:            activeOrg,
		SessionTokenHash: tokenHash,
		SessionTTL:       s.cfg.SessionTTL,
		UserAgent:        r.UserAgent(),
		IP:               clientIP(r),
		CorrelationID:    logging.CorrelationID(r.Context()),
	})
	if err != nil {
		s.internalError(w, r, "login", err)
		return
	}

	s.setSessionCookie(w, token)
	caller := &store.SessionContext{Session: session, User: user, Membership: activeMembership}
	me, err := s.buildMe(r.Context(), caller)
	if err != nil {
		s.internalError(w, r, "build me", err)
		return
	}
	writeJSON(w, http.StatusOK, me)
}

// --- Logout --------------------------------------------------------------

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	if cookie, err := r.Cookie(sessionCookieName); err == nil && cookie.Value != "" {
		if err := s.store.RevokeSession(r.Context(), auth.HashToken(cookie.Value),
			caller.User.ID, caller.Session.OrganizationID, logging.CorrelationID(r.Context())); err != nil {
			s.internalError(w, r, "logout", err)
			return
		}
	}
	s.clearSessionCookie(w)
	writeJSON(w, http.StatusOK, map[string]string{"status": "signed out"})
}

// --- Me ------------------------------------------------------------------

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	me, err := s.buildMe(r.Context(), caller)
	if err != nil {
		s.internalError(w, r, "build me", err)
		return
	}
	writeJSON(w, http.StatusOK, me)
}

// --- Switch organization -------------------------------------------------

type switchOrgRequest struct {
	OrganizationID string `json:"organization_id"`
}

func (s *Server) handleSwitchOrg(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	var req switchOrgRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.OrganizationID == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "organization_id is required")
		return
	}
	membership, err := s.store.SwitchSessionOrg(r.Context(), caller.Session.ID, caller.User.ID,
		req.OrganizationID, logging.CorrelationID(r.Context()))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusForbidden, "forbidden", "you are not a member of that organization")
		return
	}
	if err != nil {
		s.internalError(w, r, "switch org", err)
		return
	}
	caller.Session.OrganizationID = req.OrganizationID
	caller.Membership = &membership
	me, err := s.buildMe(r.Context(), caller)
	if err != nil {
		s.internalError(w, r, "build me", err)
		return
	}
	writeJSON(w, http.StatusOK, me)
}

// --- List roles (reference) ---------------------------------------------

type roleDTO struct {
	Role        rbac.Role         `json:"role"`
	Permissions []rbac.Permission `json:"permissions"`
}

func (s *Server) handleListRoles(w http.ResponseWriter, r *http.Request) {
	out := make([]roleDTO, 0, len(rbac.Roles()))
	for _, role := range rbac.Roles() {
		out = append(out, roleDTO{Role: role, Permissions: rbac.Permissions(role)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"roles": out})
}

// uniqueSlug derives a URL-safe slug from a name and appends a short random
// suffix so concurrent orgs with the same name do not collide.
func (s *Server) uniqueSlug(name string) string {
	base := slugRe.ReplaceAllString(strings.ToLower(strings.TrimSpace(name)), "-")
	base = strings.Trim(base, "-")
	if base == "" {
		base = "org"
	}
	if len(base) > 40 {
		base = base[:40]
	}
	return base + "-" + id.NewUUID()[:8]
}

func (s *Server) internalError(w http.ResponseWriter, r *http.Request, op string, err error) {
	s.logger.ErrorContext(r.Context(), "request failed", "op", op, "error", err)
	writeError(w, http.StatusInternalServerError, "internal_error", "something went wrong")
}
