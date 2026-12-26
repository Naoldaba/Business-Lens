// Package store is the Go backend's PostgreSQL access layer for Phase 1
// tenancy, auth, RBAC, and audit data.
//
// Tenant scoping is authoritative here: every tenant-owned query runs inside a
// transaction that first calls set_config() to publish the active organization
// and user to the Row-Level Security policies (see
// infra/migrations/00002_tenancy_auth_rbac_audit.sql). The application also
// passes organization_id explicitly in WHERE clauses, so isolation holds even
// if a query is written against a table without RLS.
package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/business-lens/business-lens/internal/rbac"
)

// ErrNotFound is returned when a lookup matches no row.
var ErrNotFound = errors.New("store: not found")

// ErrConflict is returned for a uniqueness violation (duplicate email, slug,
// or membership).
var ErrConflict = errors.New("store: conflict")

// Store owns the connection pool to the application database.
type Store struct {
	pool *pgxpool.Pool
}

// New opens a connection pool to the database at dsn and verifies it.
func New(ctx context.Context, dsn string) (*Store, error) {
	if dsn == "" {
		return nil, errors.New("store: empty DATABASE_URL")
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("store: open pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("store: ping: %w", err)
	}
	return &Store{pool: pool}, nil
}

// Close releases the connection pool.
func (s *Store) Close() {
	if s.pool != nil {
		s.pool.Close()
	}
}

// Ping checks database connectivity (used by readiness probes).
func (s *Store) Ping(ctx context.Context) error {
	return s.pool.Ping(ctx)
}

// scope describes the tenant context a transaction runs under. It is published
// to RLS via set_config at the start of every transaction.
type scope struct {
	orgID  string // active organization id, or "" when none (pre-auth)
	userID string // authenticated user id, or ""
	bypass bool   // only for secret-keyed pre-auth lookups (invite accept)
}

// orgScope scopes a transaction to an organization acting as a user.
func orgScope(orgID, userID string) scope { return scope{orgID: orgID, userID: userID} }

// tx runs fn inside a transaction whose RLS GUCs are set from sc. It commits on
// success and rolls back on error or panic.
func (s *Store) tx(ctx context.Context, sc scope, fn func(ctx context.Context, tx pgx.Tx) error) (err error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("store: begin tx: %w", err)
	}
	defer func() {
		if p := recover(); p != nil {
			_ = tx.Rollback(ctx)
			panic(p)
		}
		if err != nil {
			_ = tx.Rollback(ctx)
		}
	}()

	bypass := ""
	if sc.bypass {
		bypass = "on"
	}
	if _, err = tx.Exec(ctx,
		`SELECT set_config('app.current_org', $1, true),
		        set_config('app.current_user', $2, true),
		        set_config('app.bypass_rls', $3, true)`,
		sc.orgID, sc.userID, bypass,
	); err != nil {
		return fmt.Errorf("store: set scope: %w", err)
	}

	if err = fn(ctx, tx); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("store: commit: %w", err)
	}
	return nil
}

// --- Domain types -------------------------------------------------------

// Organization is a tenant.
type Organization struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Slug      string    `json:"slug"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	// Settings (00016): branding + org-wide defaults.
	AccentColor          string     `json:"-"`
	Timezone             string     `json:"-"`
	FiscalYearStartMonth int        `json:"-"`
	Currency             string     `json:"-"`
	LogoKey              string     `json:"-"`
	LogoContentType      string     `json:"-"`
	LogoUpdatedAt        *time.Time `json:"-"`
	// AlertWebhookURL (00017): optional org-wide Slack/Teams incoming webhook that
	// receives alert-breach notifications (Phase 17).
	AlertWebhookURL string `json:"-"`
}

// HasLogo reports whether the organization has a logo stored (object store or DB).
func (o Organization) HasLogo() bool { return o.LogoKey != "" || o.LogoContentType != "" }

// User is a global identity that may belong to several organizations.
type User struct {
	ID                string     `json:"id"`
	Email             string     `json:"email"`
	Name              string     `json:"name"`
	JobTitle          string     `json:"job_title"`
	Timezone          string     `json:"timezone"`
	PasswordHash      string     `json:"-"`
	AvatarKey         string     `json:"-"` // object-store key, when stored there
	AvatarContentType string     `json:"-"`
	AvatarUpdatedAt   *time.Time `json:"-"`
	PasswordChangedAt time.Time  `json:"password_changed_at"`
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
}

// HasAvatar reports whether the user has an avatar stored (object store or DB).
func (u User) HasAvatar() bool { return u.AvatarKey != "" || u.AvatarContentType != "" }

// Membership ties a user to an organization with a role.
type Membership struct {
	ID             string    `json:"id"`
	OrganizationID string    `json:"organization_id"`
	UserID         string    `json:"user_id"`
	Role           rbac.Role `json:"role"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// Member is a membership joined with its user, for admin listings.
type Member struct {
	UserID    string    `json:"user_id"`
	Email     string    `json:"email"`
	Name      string    `json:"name"`
	Role      rbac.Role `json:"role"`
	CreatedAt time.Time `json:"created_at"`
}

// Invitation is a pending offer to join an organization in a role.
type Invitation struct {
	ID             string     `json:"id"`
	OrganizationID string     `json:"organization_id"`
	Email          string     `json:"email"`
	Role           rbac.Role  `json:"role"`
	Status         string     `json:"status"`
	InvitedBy      string     `json:"invited_by,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	ExpiresAt      time.Time  `json:"expires_at"`
	AcceptedAt     *time.Time `json:"accepted_at,omitempty"`
}

// Session is an opaque, revocable login session.
type Session struct {
	ID             string
	UserID         string
	OrganizationID string // "" if the user has no active org yet
	ExpiresAt      time.Time
	RevokedAt      *time.Time
}
