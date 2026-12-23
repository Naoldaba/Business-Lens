package server

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/business-lens/business-lens/internal/auth"
	"github.com/business-lens/business-lens/internal/logging"
	"github.com/business-lens/business-lens/internal/objectstore"
	"github.com/business-lens/business-lens/internal/store"
)

// Profile management (docs/figma/profile.png): a signed-in user manages their
// own personal details, avatar, and password. These act on the caller's own
// identity, so they need authentication but no special permission.

const (
	maxAvatarBytes    = 4 << 20 // 4 MiB — matches the design's stated cap.
	minNewPasswordLen = 12      // the design asks for at least 12 characters.
)

// allowedAvatarTypes maps accepted image content types to a file extension.
var allowedAvatarTypes = map[string]string{
	"image/jpeg": "jpg",
	"image/png":  "png",
	"image/webp": "webp",
}

func (s *Server) auditMeta(r *http.Request, caller *store.SessionContext) store.AuditMeta {
	return store.AuditMeta{
		OrgID:         caller.Session.OrganizationID,
		IP:            clientIP(r),
		UserAgent:     r.UserAgent(),
		CorrelationID: logging.CorrelationID(r.Context()),
	}
}

// --- Update profile (PATCH /v1/me) ---------------------------------------

type updateProfileRequest struct {
	Name     *string `json:"name"`
	JobTitle *string `json:"job_title"`
	Timezone *string `json:"timezone"`
	Email    *string `json:"email"`
}

func (s *Server) handleUpdateProfile(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	var req updateProfileRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	// Start from the current values so omitted fields are left unchanged.
	current, err := s.store.UserByID(r.Context(), caller.User.ID)
	if err != nil {
		s.internalError(w, r, "load user", err)
		return
	}
	in := store.UpdateProfileInput{
		Name:     orElseStr(req.Name, current.Name),
		JobTitle: orElseStr(req.JobTitle, current.JobTitle),
		Timezone: orElseStr(req.Timezone, current.Timezone),
		Email:    strings.TrimSpace(orElseStr(req.Email, current.Email)),
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "name is required")
		return
	}
	if !emailRe.MatchString(in.Email) {
		writeError(w, http.StatusBadRequest, "invalid_request", "a valid email is required")
		return
	}

	updated, err := s.store.UpdateProfile(r.Context(), caller.User.ID, s.auditMeta(r, caller), in)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "email_taken", "that email is already registered")
		return
	}
	if err != nil {
		s.internalError(w, r, "update profile", err)
		return
	}
	// Reflect the change in the caller so buildMe returns fresh values.
	caller.User = updated
	me, err := s.buildMe(r.Context(), caller)
	if err != nil {
		s.internalError(w, r, "build me", err)
		return
	}
	writeJSON(w, http.StatusOK, me)
}

// --- Change password (POST /v1/me/password) ------------------------------

type changePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	var req changePasswordRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.CurrentPassword == "" || req.NewPassword == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "current_password and new_password are required")
		return
	}
	if len([]rune(req.NewPassword)) < minNewPasswordLen {
		writeError(w, http.StatusBadRequest, "weak_password", "new password must be at least 12 characters")
		return
	}
	if req.NewPassword == req.CurrentPassword {
		writeError(w, http.StatusBadRequest, "invalid_request", "new password must differ from the current one")
		return
	}

	user, err := s.store.UserByID(r.Context(), caller.User.ID)
	if err != nil {
		s.internalError(w, r, "load user", err)
		return
	}
	ok, err := auth.VerifyPassword(user.PasswordHash, req.CurrentPassword)
	if err != nil {
		s.internalError(w, r, "verify password", err)
		return
	}
	if !ok {
		writeError(w, http.StatusBadRequest, "wrong_password", "current password is incorrect")
		return
	}
	hash, err := auth.HashPassword(req.NewPassword)
	if errors.Is(err, auth.ErrPasswordTooShort) || errors.Is(err, auth.ErrPasswordTooLong) {
		writeError(w, http.StatusBadRequest, "weak_password", err.Error())
		return
	}
	if err != nil {
		s.internalError(w, r, "hash password", err)
		return
	}
	if err := s.store.UpdatePassword(r.Context(), caller.User.ID, s.auditMeta(r, caller), hash); err != nil {
		s.internalError(w, r, "update password", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "password updated"})
}

// --- Avatar (POST/GET/DELETE /v1/me/avatar) ------------------------------

func (s *Server) handleUploadAvatar(w http.ResponseWriter, r *http.Request) {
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
		s.internalError(w, r, "read avatar", err)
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
	// Sniff the real content type from the bytes rather than trusting the client.
	contentType := http.DetectContentType(data)
	ext, ok := allowedAvatarTypes[contentType]
	if !ok {
		writeError(w, http.StatusUnsupportedMediaType, "unsupported_type", "avatar must be a JPG, PNG, or WebP image")
		return
	}

	meta := s.auditMeta(r, caller)
	// Prefer the object store when configured; otherwise fall back to the DB so
	// the feature works with no infrastructure in dev.
	key := ""
	if s.objects.Enabled() {
		key = "avatars/" + caller.User.ID + "." + ext
		if err := s.objects.Put(r.Context(), objectstore.PutInput{
			Key: key, Body: bytes.NewReader(data), ContentType: contentType,
		}); err != nil {
			s.internalError(w, r, "store avatar", err)
			return
		}
		data = nil // not stored in the DB when the object store holds it
	}
	if err := s.store.SetAvatar(r.Context(), caller.User.ID, meta, key, data, contentType); err != nil {
		s.internalError(w, r, "save avatar", err)
		return
	}
	// Reload to return the canonical, version-stamped URL.
	updated, err := s.store.UserByID(r.Context(), caller.User.ID)
	if err != nil {
		s.internalError(w, r, "load user", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":     "avatar updated",
		"avatar_url": userAvatarURL(updated),
	})
}

func (s *Server) handleGetAvatar(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	user, err := s.store.UserByID(r.Context(), caller.User.ID)
	if err != nil {
		s.internalError(w, r, "load user", err)
		return
	}
	if !user.HasAvatar() {
		writeError(w, http.StatusNotFound, "not_found", "no avatar set")
		return
	}

	// Private, per-user image: let the browser cache briefly but revalidate.
	w.Header().Set("Cache-Control", "private, max-age=60")

	if user.AvatarKey != "" && s.objects.Enabled() {
		obj, err := s.objects.Get(r.Context(), user.AvatarKey)
		if err != nil {
			s.internalError(w, r, "read avatar object", err)
			return
		}
		defer obj.Body.Close()
		if obj.ContentType != "" {
			w.Header().Set("Content-Type", obj.ContentType)
		} else {
			w.Header().Set("Content-Type", user.AvatarContentType)
		}
		_, _ = io.Copy(w, obj.Body)
		return
	}

	data, contentType, _, err := s.store.AvatarBlob(r.Context(), caller.User.ID)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no avatar set")
		return
	}
	if err != nil {
		s.internalError(w, r, "read avatar", err)
		return
	}
	if contentType == "" {
		contentType = http.DetectContentType(data)
	}
	w.Header().Set("Content-Type", contentType)
	_, _ = w.Write(data)
}

func (s *Server) handleDeleteAvatar(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	oldKey, err := s.store.ClearAvatar(r.Context(), caller.User.ID, s.auditMeta(r, caller))
	if err != nil {
		s.internalError(w, r, "clear avatar", err)
		return
	}
	// Best-effort cleanup of the stored object; the DB row is already cleared.
	if oldKey != "" && s.objects.Enabled() {
		if derr := s.objects.Delete(r.Context(), oldKey); derr != nil {
			s.logger.Warn("avatar object delete failed", "key", oldKey, "error", derr)
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "avatar removed"})
}

// userAvatarURL returns the API-relative URL the client loads the avatar from,
// or "" when none is set. The version query (from avatar_updated_at) busts the
// browser cache only when the image actually changes.
func userAvatarURL(u store.User) string {
	if !u.HasAvatar() {
		return ""
	}
	var v int64
	if u.AvatarUpdatedAt != nil {
		v = u.AvatarUpdatedAt.Unix()
	}
	return "/v1/me/avatar?v=" + strconv.FormatInt(v, 10)
}

func orElseStr(p *string, def string) string {
	if p == nil {
		return def
	}
	return *p
}
