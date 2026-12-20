package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/business-lens/business-lens/internal/id"
	"github.com/business-lens/business-lens/internal/rbac"
)

// isUniqueViolation reports whether err is a Postgres unique-constraint error.
func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// SignupInput carries everything needed to bootstrap a new organization and
// its first (admin) user atomically. Hashes and TTLs are computed by the
// caller; the store generates ids.
type SignupInput struct {
	OrgName          string
	OrgSlug          string
	Email            string
	Name             string
	PasswordHash     string
	SessionTokenHash string
	SessionTTL       time.Duration
	UserAgent        string
	IP               string
	CorrelationID    string
}

// SignupResult is the outcome of a successful signup.
type SignupResult struct {
	User         User
	Organization Organization
	Membership   Membership
	Session      Session
}

// Signup creates an organization, its first user (as admin), a session, and
// the audit entries, all in one transaction. The user is the tenant's first
// admin.
func (s *Store) Signup(ctx context.Context, in SignupInput) (SignupResult, error) {
	orgID := id.NewUUID()
	userID := id.NewUUID()
	membershipID := id.NewUUID()
	sessionID := id.NewUUID()
	now := time.Now().UTC()
	expires := now.Add(in.SessionTTL)

	var res SignupResult
	// Scope the transaction to the new org and user so RLS write checks pass.
	err := s.tx(ctx, orgScope(orgID, userID), func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx,
			`INSERT INTO organizations (id, name, slug) VALUES ($1::uuid, $2, $3)`,
			orgID, in.OrgName, in.OrgSlug,
		); err != nil {
			if isUniqueViolation(err) {
				return fmt.Errorf("%w: organization slug already taken", ErrConflict)
			}
			return fmt.Errorf("store: insert org: %w", err)
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO users (id, email, password_hash, name) VALUES ($1::uuid, $2, $3, $4)`,
			userID, in.Email, in.PasswordHash, in.Name,
		); err != nil {
			if isUniqueViolation(err) {
				return fmt.Errorf("%w: email already registered", ErrConflict)
			}
			return fmt.Errorf("store: insert user: %w", err)
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO memberships (id, organization_id, user_id, role)
			 VALUES ($1::uuid, $2::uuid, $3::uuid, $4)`,
			membershipID, orgID, userID, string(rbac.RoleAdmin),
		); err != nil {
			return fmt.Errorf("store: insert membership: %w", err)
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO sessions (id, user_id, organization_id, token_hash, expires_at, user_agent, ip)
			 VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, $6, $7)`,
			sessionID, userID, orgID, in.SessionTokenHash, expires, in.UserAgent, in.IP,
		); err != nil {
			return fmt.Errorf("store: insert session: %w", err)
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: userID, Action: "auth.signup",
			ResourceType: "organization", ResourceID: orgID,
			CorrelationID: in.CorrelationID, IP: in.IP, UserAgent: in.UserAgent,
			Metadata: map[string]any{"email": in.Email},
		})
	})
	if err != nil {
		return SignupResult{}, err
	}

	res.Organization = Organization{ID: orgID, Name: in.OrgName, Slug: in.OrgSlug, CreatedAt: now, UpdatedAt: now}
	res.User = User{ID: userID, Email: in.Email, Name: in.Name, CreatedAt: now, UpdatedAt: now}
	res.Membership = Membership{ID: membershipID, OrganizationID: orgID, UserID: userID, Role: rbac.RoleAdmin, CreatedAt: now, UpdatedAt: now}
	res.Session = Session{ID: sessionID, UserID: userID, OrganizationID: orgID, ExpiresAt: expires}
	return res, nil
}

// UserByEmail returns the user with the given email (case-insensitive), or
// ErrNotFound. The users table carries no RLS (identities are global).
func (s *Store) UserByEmail(ctx context.Context, email string) (User, error) {
	var u User
	err := s.pool.QueryRow(ctx,
		`SELECT id::text, email, name, password_hash, created_at, updated_at
		 FROM users WHERE lower(email) = lower($1)`,
		email,
	).Scan(&u.ID, &u.Email, &u.Name, &u.PasswordHash, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("store: user by email: %w", err)
	}
	return u, nil
}

// MembershipsForUser returns every membership for a user, across organizations.
// It runs scoped to the user so the RLS "own rows" branch applies.
func (s *Store) MembershipsForUser(ctx context.Context, userID string) ([]Membership, error) {
	var out []Membership
	err := s.tx(ctx, scope{userID: userID}, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx,
			`SELECT m.id::text, m.organization_id::text, m.user_id::text, m.role,
			        m.created_at, m.updated_at
			 FROM memberships m
			 WHERE m.user_id = $1::uuid
			 ORDER BY m.created_at`,
			userID,
		)
		if err != nil {
			return fmt.Errorf("store: memberships for user: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var m Membership
			var role string
			if err := rows.Scan(&m.ID, &m.OrganizationID, &m.UserID, &role, &m.CreatedAt, &m.UpdatedAt); err != nil {
				return fmt.Errorf("store: scan membership: %w", err)
			}
			m.Role = rbac.Role(role)
			out = append(out, m)
		}
		return rows.Err()
	})
	return out, err
}

// LoginInput records a successful password check so the store can open a
// session and audit it.
type LoginInput struct {
	UserID           string
	OrgID            string // active org, "" if the user belongs to none
	SessionTokenHash string
	SessionTTL       time.Duration
	UserAgent        string
	IP               string
	CorrelationID    string
}

// Login opens a session for an already-authenticated user and audits it.
func (s *Store) Login(ctx context.Context, in LoginInput) (Session, error) {
	sessionID := id.NewUUID()
	expires := time.Now().UTC().Add(in.SessionTTL)

	err := s.tx(ctx, orgScope(in.OrgID, in.UserID), func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx,
			`INSERT INTO sessions (id, user_id, organization_id, token_hash, expires_at, user_agent, ip)
			 VALUES ($1::uuid, $2::uuid, NULLIF($3,'')::uuid, $4, $5, $6, $7)`,
			sessionID, in.UserID, in.OrgID, in.SessionTokenHash, expires, in.UserAgent, in.IP,
		); err != nil {
			return fmt.Errorf("store: insert session: %w", err)
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: in.OrgID, ActorUserID: in.UserID, Action: "auth.login",
			ResourceType: "session", ResourceID: sessionID,
			CorrelationID: in.CorrelationID, IP: in.IP, UserAgent: in.UserAgent,
		})
	})
	if err != nil {
		return Session{}, err
	}
	return Session{ID: sessionID, UserID: in.UserID, OrganizationID: in.OrgID, ExpiresAt: expires}, nil
}

// SessionContext is everything a request handler needs about the caller: the
// session, the user, and their membership in the session's active org (nil if
// the session has no active org or the user is no longer a member — so a
// removed member loses access on their very next request).
type SessionContext struct {
	Session    Session
	User       User
	Membership *Membership
}

// SessionByToken resolves a session token hash to the full caller context.
// Expired or revoked sessions resolve to ErrNotFound.
func (s *Store) SessionByToken(ctx context.Context, tokenHash string) (SessionContext, error) {
	var sc SessionContext

	// Sessions and users carry no RLS; read them directly.
	var orgID *string
	err := s.pool.QueryRow(ctx,
		`SELECT s.id::text, s.user_id::text, s.organization_id::text, s.expires_at,
		        u.email, u.name, u.created_at, u.updated_at
		 FROM sessions s
		 JOIN users u ON u.id = s.user_id
		 WHERE s.token_hash = $1
		   AND s.revoked_at IS NULL
		   AND s.expires_at > now()`,
		tokenHash,
	).Scan(&sc.Session.ID, &sc.Session.UserID, &orgID, &sc.Session.ExpiresAt,
		&sc.User.Email, &sc.User.Name, &sc.User.CreatedAt, &sc.User.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return SessionContext{}, ErrNotFound
	}
	if err != nil {
		return SessionContext{}, fmt.Errorf("store: session by token: %w", err)
	}
	sc.User.ID = sc.Session.UserID
	if orgID != nil {
		sc.Session.OrganizationID = *orgID
	}

	// Best-effort last-used bump; failure here must not fail the request.
	_, _ = s.pool.Exec(ctx, `UPDATE sessions SET last_used_at = now() WHERE token_hash = $1`, tokenHash)

	// Load the membership (and thus role) for the active org, if any.
	if sc.Session.OrganizationID != "" {
		m, err := s.membershipFor(ctx, sc.Session.OrganizationID, sc.Session.UserID)
		switch {
		case err == nil:
			sc.Membership = &m
		case errors.Is(err, ErrNotFound):
			// User was removed from the org; leave Membership nil.
		default:
			return SessionContext{}, err
		}
	}
	return sc, nil
}

// membershipFor returns the user's membership in an organization scoped to that
// org (RLS-checked).
func (s *Store) membershipFor(ctx context.Context, orgID, userID string) (Membership, error) {
	var m Membership
	var role string
	err := s.tx(ctx, orgScope(orgID, userID), func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx,
			`SELECT id::text, organization_id::text, user_id::text, role, created_at, updated_at
			 FROM memberships WHERE organization_id = $1::uuid AND user_id = $2::uuid`,
			orgID, userID,
		).Scan(&m.ID, &m.OrganizationID, &m.UserID, &role, &m.CreatedAt, &m.UpdatedAt)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Membership{}, ErrNotFound
	}
	if err != nil {
		return Membership{}, fmt.Errorf("store: membership lookup: %w", err)
	}
	m.Role = rbac.Role(role)
	return m, nil
}

// RevokeSession marks a session revoked and audits the logout.
func (s *Store) RevokeSession(ctx context.Context, tokenHash, actorUserID, orgID, correlationID string) error {
	return s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx,
			`UPDATE sessions SET revoked_at = now()
			 WHERE token_hash = $1 AND revoked_at IS NULL`,
			tokenHash,
		)
		if err != nil {
			return fmt.Errorf("store: revoke session: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return nil // already gone; nothing to audit
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: actorUserID, Action: "auth.logout",
			ResourceType: "session", CorrelationID: correlationID,
		})
	})
}

// SwitchSessionOrg points a session at a different organization the user
// belongs to. It verifies membership before switching.
func (s *Store) SwitchSessionOrg(ctx context.Context, sessionID, userID, newOrgID, correlationID string) (Membership, error) {
	m, err := s.membershipFor(ctx, newOrgID, userID)
	if err != nil {
		return Membership{}, err // ErrNotFound => not a member
	}
	err = s.tx(ctx, orgScope(newOrgID, userID), func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx,
			`UPDATE sessions SET organization_id = $1::uuid WHERE id = $2::uuid AND user_id = $3::uuid`,
			newOrgID, sessionID, userID,
		); err != nil {
			return fmt.Errorf("store: switch session org: %w", err)
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: newOrgID, ActorUserID: userID, Action: "session.switch_org",
			ResourceType: "organization", ResourceID: newOrgID, CorrelationID: correlationID,
		})
	})
	if err != nil {
		return Membership{}, err
	}
	return m, nil
}
