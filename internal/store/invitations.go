package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/business-lens/business-lens/internal/email"
	"github.com/business-lens/business-lens/internal/id"
	"github.com/business-lens/business-lens/internal/rbac"
)

// CreateInvitationInput describes a new invitation. The caller supplies the
// token's hash (never the plaintext, which it returns to the inviter once).
type CreateInvitationInput struct {
	OrgID         string
	ActorUserID   string
	Email         string
	Role          rbac.Role
	TokenHash     string
	TTL           time.Duration
	CorrelationID string
	// InviteLink is the fully-built accept URL the email links to. The store
	// never sees the plaintext token; the caller builds the link from it.
	InviteLink string
}

// CreateInvitation records a pending invitation and audits it.
func (s *Store) CreateInvitation(ctx context.Context, in CreateInvitationInput) (Invitation, error) {
	if !in.Role.Valid() {
		return Invitation{}, fmt.Errorf("store: invalid role %q", in.Role)
	}
	invID := id.NewUUID()
	now := time.Now().UTC()
	expires := now.Add(in.TTL)

	err := s.tx(ctx, orgScope(in.OrgID, in.ActorUserID), func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx,
			`INSERT INTO invitations
			   (id, organization_id, email, role, token_hash, invited_by, expires_at)
			 VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6::uuid, $7)`,
			invID, in.OrgID, in.Email, string(in.Role), in.TokenHash, in.ActorUserID, expires,
		); err != nil {
			return fmt.Errorf("store: insert invitation: %w", err)
		}
		// Enqueue the invitation email in the SAME transaction (transactional
		// outbox): it is sent iff the invitation row commits. Skipped when the
		// caller did not supply a link (e.g. older callers / tests).
		if in.InviteLink != "" {
			var orgName string
			if err := tx.QueryRow(ctx,
				`SELECT name FROM organizations WHERE id=$1::uuid`, in.OrgID,
			).Scan(&orgName); err != nil {
				return fmt.Errorf("store: invitation org name: %w", err)
			}
			if err := enqueueEmail(ctx, tx, in.OrgID, email.TemplateInvitation, in.Email, email.Payload{
				Email: in.Email, OrgName: orgName, Role: string(in.Role),
				Link: in.InviteLink, ExpiresText: expiresText(in.TTL),
			}); err != nil {
				return err
			}
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: in.OrgID, ActorUserID: in.ActorUserID, Action: "invitation.created",
			ResourceType: "invitation", ResourceID: invID, CorrelationID: in.CorrelationID,
			Metadata: map[string]any{"email": in.Email, "role": string(in.Role)},
		})
	})
	if err != nil {
		return Invitation{}, err
	}
	return Invitation{
		ID: invID, OrganizationID: in.OrgID, Email: in.Email, Role: in.Role,
		Status: "pending", InvitedBy: in.ActorUserID, CreatedAt: now, ExpiresAt: expires,
	}, nil
}

// ListInvitations returns an organization's invitations, newest first.
func (s *Store) ListInvitations(ctx context.Context, orgID, actorUserID string) ([]Invitation, error) {
	var out []Invitation
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx,
			`SELECT id::text, organization_id::text, email, role, status,
			        coalesce(invited_by::text,''), created_at, expires_at, accepted_at
			 FROM invitations WHERE organization_id = $1::uuid
			 ORDER BY created_at DESC`,
			orgID,
		)
		if err != nil {
			return fmt.Errorf("store: list invitations: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var inv Invitation
			var role string
			if err := rows.Scan(&inv.ID, &inv.OrganizationID, &inv.Email, &role,
				&inv.Status, &inv.InvitedBy, &inv.CreatedAt, &inv.ExpiresAt, &inv.AcceptedAt); err != nil {
				return fmt.Errorf("store: scan invitation: %w", err)
			}
			inv.Role = rbac.Role(role)
			out = append(out, inv)
		}
		return rows.Err()
	})
	return out, err
}

// RevokeInvitation marks a pending invitation revoked and audits it.
func (s *Store) RevokeInvitation(ctx context.Context, orgID, actorUserID, invitationID, correlationID string) error {
	return s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx,
			`UPDATE invitations SET status = 'revoked'
			 WHERE id = $1::uuid AND organization_id = $2::uuid AND status = 'pending'`,
			invitationID, orgID,
		)
		if err != nil {
			return fmt.Errorf("store: revoke invitation: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: actorUserID, Action: "invitation.revoked",
			ResourceType: "invitation", ResourceID: invitationID, CorrelationID: correlationID,
		})
	})
}

// InvitationByTokenHash resolves an invitation by its token hash. This is a
// pre-auth, secret-keyed lookup, so it runs with RLS bypass (the 256-bit token
// is the authorization).
func (s *Store) InvitationByTokenHash(ctx context.Context, tokenHash string) (Invitation, error) {
	var inv Invitation
	var role string
	err := s.tx(ctx, scope{bypass: true}, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx,
			`SELECT id::text, organization_id::text, email, role, status,
			        coalesce(invited_by::text,''), created_at, expires_at, accepted_at
			 FROM invitations WHERE token_hash = $1`,
			tokenHash,
		).Scan(&inv.ID, &inv.OrganizationID, &inv.Email, &role, &inv.Status,
			&inv.InvitedBy, &inv.CreatedAt, &inv.ExpiresAt, &inv.AcceptedAt)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Invitation{}, ErrNotFound
	}
	if err != nil {
		return Invitation{}, fmt.Errorf("store: invitation by token: %w", err)
	}
	inv.Role = rbac.Role(role)
	return inv, nil
}

// AcceptInvitationInput completes an accepted invitation atomically. If UserID
// is empty, a new user is created from NewUserPasswordHash and Name.
type AcceptInvitationInput struct {
	InvitationID        string
	OrgID               string
	Role                rbac.Role
	Email               string
	UserID              string // existing user, or "" to create one
	NewUserPasswordHash string // required when UserID == ""
	Name                string
	SessionTokenHash    string
	SessionTTL          time.Duration
	UserAgent           string
	IP                  string
	CorrelationID       string
}

// AcceptInvitationResult is the outcome of accepting an invitation.
type AcceptInvitationResult struct {
	User       User
	Membership Membership
	Session    Session
}

// AcceptInvitation creates the membership (and the user, if new), marks the
// invitation accepted, opens a session, and audits — all in one transaction
// scoped to the invitation's organization.
func (s *Store) AcceptInvitation(ctx context.Context, in AcceptInvitationInput) (AcceptInvitationResult, error) {
	userID := in.UserID
	creatingUser := userID == ""
	if creatingUser {
		userID = id.NewUUID()
	}
	membershipID := id.NewUUID()
	sessionID := id.NewUUID()
	now := time.Now().UTC()
	expires := now.Add(in.SessionTTL)

	var res AcceptInvitationResult
	err := s.tx(ctx, orgScope(in.OrgID, userID), func(ctx context.Context, tx pgx.Tx) error {
		if creatingUser {
			if _, err := tx.Exec(ctx,
				`INSERT INTO users (id, email, password_hash, name) VALUES ($1::uuid, $2, $3, $4)`,
				userID, in.Email, in.NewUserPasswordHash, in.Name,
			); err != nil {
				if isUniqueViolation(err) {
					return fmt.Errorf("%w: email already registered", ErrConflict)
				}
				return fmt.Errorf("store: insert user: %w", err)
			}
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO memberships (id, organization_id, user_id, role)
			 VALUES ($1::uuid, $2::uuid, $3::uuid, $4)`,
			membershipID, in.OrgID, userID, string(in.Role),
		); err != nil {
			if isUniqueViolation(err) {
				return fmt.Errorf("%w: already a member of this organization", ErrConflict)
			}
			return fmt.Errorf("store: insert membership: %w", err)
		}
		if _, err := tx.Exec(ctx,
			`UPDATE invitations SET status = 'accepted', accepted_at = now()
			 WHERE id = $1::uuid AND status = 'pending'`,
			in.InvitationID,
		); err != nil {
			return fmt.Errorf("store: mark invitation accepted: %w", err)
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO sessions (id, user_id, organization_id, token_hash, expires_at, user_agent, ip)
			 VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, $6, $7)`,
			sessionID, userID, in.OrgID, in.SessionTokenHash, expires, in.UserAgent, in.IP,
		); err != nil {
			return fmt.Errorf("store: insert session: %w", err)
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: in.OrgID, ActorUserID: userID, Action: "invitation.accepted",
			ResourceType: "invitation", ResourceID: in.InvitationID, CorrelationID: in.CorrelationID,
			Metadata: map[string]any{"role": string(in.Role)},
		})
	})
	if err != nil {
		return AcceptInvitationResult{}, err
	}

	res.User = User{ID: userID, Email: in.Email, Name: in.Name, CreatedAt: now, UpdatedAt: now}
	res.Membership = Membership{ID: membershipID, OrganizationID: in.OrgID, UserID: userID, Role: in.Role, CreatedAt: now, UpdatedAt: now}
	res.Session = Session{ID: sessionID, UserID: userID, OrganizationID: in.OrgID, ExpiresAt: expires}
	return res, nil
}
