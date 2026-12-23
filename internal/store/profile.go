package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// UserByID returns the full user identity (profile + avatar metadata), or
// ErrNotFound. The users table carries no RLS (identities are global), so this
// reads directly from the pool.
func (s *Store) UserByID(ctx context.Context, userID string) (User, error) {
	var u User
	err := s.pool.QueryRow(ctx,
		`SELECT id::text, email, name, job_title, timezone, password_hash,
		        avatar_key, avatar_content_type, avatar_updated_at,
		        password_changed_at, created_at, updated_at
		 FROM users WHERE id = $1::uuid`,
		userID,
	).Scan(&u.ID, &u.Email, &u.Name, &u.JobTitle, &u.Timezone, &u.PasswordHash,
		&u.AvatarKey, &u.AvatarContentType, &u.AvatarUpdatedAt,
		&u.PasswordChangedAt, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("store: user by id: %w", err)
	}
	return u, nil
}

// AuditMeta carries the request context recorded on an audit entry.
type AuditMeta struct {
	OrgID         string
	IP            string
	UserAgent     string
	CorrelationID string
}

// UpdateProfileInput is a full replacement of the editable profile fields.
type UpdateProfileInput struct {
	Name     string
	JobTitle string
	Timezone string
	Email    string
}

// UpdateProfile updates a user's own editable profile fields and writes an audit
// entry scoped to the active organization. A duplicate email returns ErrConflict.
func (s *Store) UpdateProfile(ctx context.Context, userID string, meta AuditMeta, in UpdateProfileInput) (User, error) {
	var u User
	err := s.tx(ctx, orgScope(meta.OrgID, userID), func(ctx context.Context, tx pgx.Tx) error {
		err := tx.QueryRow(ctx,
			`UPDATE users
			 SET name = $2, job_title = $3, timezone = $4, email = $5, updated_at = now()
			 WHERE id = $1::uuid
			 RETURNING id::text, email, name, job_title, timezone, password_hash,
			           avatar_key, avatar_content_type, avatar_updated_at,
			           password_changed_at, created_at, updated_at`,
			userID, in.Name, in.JobTitle, in.Timezone, in.Email,
		).Scan(&u.ID, &u.Email, &u.Name, &u.JobTitle, &u.Timezone, &u.PasswordHash,
			&u.AvatarKey, &u.AvatarContentType, &u.AvatarUpdatedAt,
			&u.PasswordChangedAt, &u.CreatedAt, &u.UpdatedAt)
		if isUniqueViolation(err) {
			return fmt.Errorf("%w: email already registered", ErrConflict)
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("store: update profile: %w", err)
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: meta.OrgID, ActorUserID: userID, Action: "profile.update",
			ResourceType: "user", ResourceID: userID,
			CorrelationID: meta.CorrelationID, IP: meta.IP, UserAgent: meta.UserAgent,
		})
	})
	if err != nil {
		return User{}, err
	}
	return u, nil
}

// UpdatePassword sets a new password hash and stamps password_changed_at, with an
// audit entry. The caller verifies the current password first.
func (s *Store) UpdatePassword(ctx context.Context, userID string, meta AuditMeta, newHash string) error {
	return s.tx(ctx, orgScope(meta.OrgID, userID), func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx,
			`UPDATE users SET password_hash = $2, password_changed_at = now(), updated_at = now()
			 WHERE id = $1::uuid`,
			userID, newHash,
		)
		if err != nil {
			return fmt.Errorf("store: update password: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: meta.OrgID, ActorUserID: userID, Action: "profile.password_change",
			ResourceType: "user", ResourceID: userID,
			CorrelationID: meta.CorrelationID, IP: meta.IP, UserAgent: meta.UserAgent,
		})
	})
}

// SetAvatar stores an avatar. Exactly one of key (object store) or data (DB
// fallback) is populated; the other is cleared. Writes an audit entry.
func (s *Store) SetAvatar(ctx context.Context, userID string, meta AuditMeta, key string, data []byte, contentType string) error {
	return s.tx(ctx, orgScope(meta.OrgID, userID), func(ctx context.Context, tx pgx.Tx) error {
		var blob []byte
		if key == "" {
			blob = data
		}
		tag, err := tx.Exec(ctx,
			`UPDATE users
			 SET avatar_key = $2, avatar_data = $3, avatar_content_type = $4,
			     avatar_updated_at = now(), updated_at = now()
			 WHERE id = $1::uuid`,
			userID, key, blob, contentType,
		)
		if err != nil {
			return fmt.Errorf("store: set avatar: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: meta.OrgID, ActorUserID: userID, Action: "profile.avatar_update",
			ResourceType: "user", ResourceID: userID,
			CorrelationID: meta.CorrelationID, IP: meta.IP, UserAgent: meta.UserAgent,
		})
	})
}

// ClearAvatar removes a user's avatar and returns the previous object-store key
// (empty when none), so the caller can delete the object. Writes an audit entry.
func (s *Store) ClearAvatar(ctx context.Context, userID string, meta AuditMeta) (string, error) {
	var oldKey string
	err := s.tx(ctx, orgScope(meta.OrgID, userID), func(ctx context.Context, tx pgx.Tx) error {
		// Capture the current object-store key before clearing it, so the caller
		// can delete the object.
		if err := tx.QueryRow(ctx,
			`SELECT avatar_key FROM users WHERE id = $1::uuid`, userID,
		).Scan(&oldKey); errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return fmt.Errorf("store: clear avatar (read): %w", err)
		}
		if _, err := tx.Exec(ctx,
			`UPDATE users
			 SET avatar_key = '', avatar_data = NULL, avatar_content_type = '',
			     avatar_updated_at = NULL, updated_at = now()
			 WHERE id = $1::uuid`,
			userID,
		); err != nil {
			return fmt.Errorf("store: clear avatar: %w", err)
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: meta.OrgID, ActorUserID: userID, Action: "profile.avatar_remove",
			ResourceType: "user", ResourceID: userID,
			CorrelationID: meta.CorrelationID, IP: meta.IP, UserAgent: meta.UserAgent,
		})
	})
	return oldKey, err
}

// AvatarBlob returns a DB-stored avatar's bytes and content type. Returns
// ErrNotFound when the user has no DB-stored avatar (e.g. it lives in the object
// store, or none is set).
func (s *Store) AvatarBlob(ctx context.Context, userID string) ([]byte, string, time.Time, error) {
	var (
		data        []byte
		contentType string
		updatedAt   *time.Time
	)
	err := s.pool.QueryRow(ctx,
		`SELECT avatar_data, avatar_content_type, avatar_updated_at
		 FROM users WHERE id = $1::uuid`,
		userID,
	).Scan(&data, &contentType, &updatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", time.Time{}, ErrNotFound
	}
	if err != nil {
		return nil, "", time.Time{}, fmt.Errorf("store: avatar blob: %w", err)
	}
	if len(data) == 0 {
		return nil, "", time.Time{}, ErrNotFound
	}
	ts := time.Time{}
	if updatedAt != nil {
		ts = *updatedAt
	}
	return data, contentType, ts, nil
}
