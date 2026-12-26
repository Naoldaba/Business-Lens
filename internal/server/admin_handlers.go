package server

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/business-lens/business-lens/internal/auth"
	"github.com/business-lens/business-lens/internal/logging"
	"github.com/business-lens/business-lens/internal/objectstore"
	"github.com/business-lens/business-lens/internal/rbac"
	"github.com/business-lens/business-lens/internal/store"
)

// --- Organization settings ----------------------------------------------

// orgSettingsDTO is the full tenant-settings payload for the Organization page:
// identity, branding, org-wide defaults, and a members-by-role summary.
type orgSettingsDTO struct {
	ID                   string         `json:"id"`
	Name                 string         `json:"name"`
	Slug                 string         `json:"slug"`
	AccentColor          string         `json:"accent_color"`
	Timezone             string         `json:"timezone"`
	FiscalYearStartMonth int            `json:"fiscal_year_start_month"`
	Currency             string         `json:"currency"`
	LogoURL              string         `json:"logo_url"`
	AlertWebhookURL      string         `json:"alert_webhook_url"`
	RoleCounts           map[string]int `json:"role_counts"`
}

func (s *Server) orgSettingsDTO(r *http.Request, org store.Organization, caller *store.SessionContext) orgSettingsDTO {
	counts, err := s.store.MemberRoleCounts(r.Context(), org.ID, caller.User.ID)
	if err != nil {
		s.logger.WarnContext(r.Context(), "org role counts failed", "error", err)
		counts = map[string]int{}
	}
	return orgSettingsDTO{
		ID: org.ID, Name: org.Name, Slug: org.Slug,
		AccentColor: org.AccentColor, Timezone: org.Timezone,
		FiscalYearStartMonth: org.FiscalYearStartMonth, Currency: org.Currency,
		LogoURL: orgLogoURL(org), AlertWebhookURL: org.AlertWebhookURL, RoleCounts: counts,
	}
}

func (s *Server) handleGetOrg(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	org, err := s.store.OrganizationByID(r.Context(), caller.Session.OrganizationID, caller.User.ID)
	if err != nil {
		s.internalError(w, r, "get org", err)
		return
	}
	writeJSON(w, http.StatusOK, s.orgSettingsDTO(r, org, caller))
}

type updateOrgRequest struct {
	Name                 *string `json:"name"`
	AccentColor          *string `json:"accent_color"`
	Timezone             *string `json:"timezone"`
	FiscalYearStartMonth *int    `json:"fiscal_year_start_month"`
	Currency             *string `json:"currency"`
	AlertWebhookURL      *string `json:"alert_webhook_url"`
}

// hexColorRe matches a #rrggbb (or #rgb) accent color.
var hexColorRe = regexp.MustCompile(`^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)

func (s *Server) handleUpdateOrg(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	var req updateOrgRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	// Start from current values so omitted fields are unchanged.
	current, err := s.store.OrganizationByID(r.Context(), caller.Session.OrganizationID, caller.User.ID)
	if err != nil {
		s.internalError(w, r, "load org", err)
		return
	}
	in := store.UpdateOrgSettingsInput{
		Name:                 strings.TrimSpace(orElseStr(req.Name, current.Name)),
		AccentColor:          strings.TrimSpace(orElseStr(req.AccentColor, current.AccentColor)),
		Timezone:             strings.TrimSpace(orElseStr(req.Timezone, current.Timezone)),
		FiscalYearStartMonth: orElseInt(req.FiscalYearStartMonth, current.FiscalYearStartMonth),
		Currency:             strings.ToUpper(strings.TrimSpace(orElseStr(req.Currency, current.Currency))),
		AlertWebhookURL:      strings.TrimSpace(orElseStr(req.AlertWebhookURL, current.AlertWebhookURL)),
	}
	if in.AlertWebhookURL != "" {
		if u, err := url.Parse(in.AlertWebhookURL); err != nil || u.Scheme != "https" || u.Host == "" {
			writeError(w, http.StatusBadRequest, "invalid_request", "alert_webhook_url must be an https URL")
			return
		}
	}
	if in.Name == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "name is required")
		return
	}
	if in.AccentColor != "" && !hexColorRe.MatchString(in.AccentColor) {
		writeError(w, http.StatusBadRequest, "invalid_request", "accent_color must be a hex color like #ff8a4c")
		return
	}
	if in.FiscalYearStartMonth < 1 || in.FiscalYearStartMonth > 12 {
		writeError(w, http.StatusBadRequest, "invalid_request", "fiscal_year_start_month must be 1–12")
		return
	}
	if in.Currency != "" && len(in.Currency) != 3 {
		writeError(w, http.StatusBadRequest, "invalid_request", "currency must be a 3-letter ISO code (e.g. USD)")
		return
	}
	org, err := s.store.UpdateOrganization(r.Context(), caller.Session.OrganizationID,
		caller.User.ID, in, logging.CorrelationID(r.Context()))
	if err != nil {
		s.internalError(w, r, "update org", err)
		return
	}
	writeJSON(w, http.StatusOK, s.orgSettingsDTO(r, org, caller))
}

// --- Organization logo (POST/GET/DELETE /v1/orgs/current/logo) -----------

func (s *Server) handleUploadOrgLogo(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())

	r.Body = http.MaxBytesReader(w, r.Body, maxAvatarBytes+512)
	if err := r.ParseMultipartForm(maxAvatarBytes + 512); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_upload", "could not read upload (max 4 MiB)")
		return
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_upload", "a file field is required")
		return
	}
	defer file.Close()

	data, err := io.ReadAll(file)
	if err != nil {
		s.internalError(w, r, "read logo", err)
		return
	}
	if len(data) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_upload", "the file is empty")
		return
	}
	if len(data) > maxAvatarBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "image must be 4 MiB or smaller")
		return
	}
	contentType := http.DetectContentType(data)
	ext, ok := allowedAvatarTypes[contentType]
	if !ok {
		writeError(w, http.StatusUnsupportedMediaType, "unsupported_type", "logo must be a JPG, PNG, or WebP image")
		return
	}

	orgID := caller.Session.OrganizationID
	meta := s.auditMeta(r, caller)
	key := ""
	if s.objects.Enabled() {
		key = "org-logos/" + orgID + "." + ext
		if err := s.objects.Put(r.Context(), objectstore.PutInput{
			Key: key, Body: bytes.NewReader(data), ContentType: contentType,
		}); err != nil {
			s.internalError(w, r, "store logo", err)
			return
		}
		data = nil
	}
	if err := s.store.SetOrgLogo(r.Context(), orgID, caller.User.ID, meta, key, data, contentType); err != nil {
		s.internalError(w, r, "save logo", err)
		return
	}
	org, err := s.store.OrganizationByID(r.Context(), orgID, caller.User.ID)
	if err != nil {
		s.internalError(w, r, "load org", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "logo updated", "logo_url": orgLogoURL(org)})
}

func (s *Server) handleGetOrgLogo(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	orgID := caller.Session.OrganizationID
	org, err := s.store.OrganizationByID(r.Context(), orgID, caller.User.ID)
	if err != nil {
		s.internalError(w, r, "load org", err)
		return
	}
	if !org.HasLogo() {
		writeError(w, http.StatusNotFound, "not_found", "no logo set")
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=60")
	if org.LogoKey != "" && s.objects.Enabled() {
		obj, err := s.objects.Get(r.Context(), org.LogoKey)
		if err != nil {
			s.internalError(w, r, "read logo object", err)
			return
		}
		defer obj.Body.Close()
		ct := obj.ContentType
		if ct == "" {
			ct = org.LogoContentType
		}
		w.Header().Set("Content-Type", ct)
		_, _ = io.Copy(w, obj.Body)
		return
	}
	data, contentType, err := s.store.OrgLogoBlob(r.Context(), orgID, caller.User.ID)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no logo set")
		return
	}
	if err != nil {
		s.internalError(w, r, "read logo", err)
		return
	}
	if contentType == "" {
		contentType = http.DetectContentType(data)
	}
	w.Header().Set("Content-Type", contentType)
	_, _ = w.Write(data)
}

func (s *Server) handleDeleteOrgLogo(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	oldKey, err := s.store.ClearOrgLogo(r.Context(), caller.Session.OrganizationID, caller.User.ID, s.auditMeta(r, caller))
	if err != nil {
		s.internalError(w, r, "clear logo", err)
		return
	}
	if oldKey != "" && s.objects.Enabled() {
		if derr := s.objects.Delete(r.Context(), oldKey); derr != nil {
			s.logger.Warn("org logo object delete failed", "key", oldKey, "error", derr)
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "logo removed"})
}

// orgLogoURL returns the API-relative URL to load the org logo, or "" when none.
func orgLogoURL(o store.Organization) string {
	if !o.HasLogo() {
		return ""
	}
	var v int64
	if o.LogoUpdatedAt != nil {
		v = o.LogoUpdatedAt.Unix()
	}
	return "/v1/orgs/current/logo?v=" + strconv.FormatInt(v, 10)
}

func orElseInt(p *int, def int) int {
	if p == nil {
		return def
	}
	return *p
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
