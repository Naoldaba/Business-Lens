package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/business-lens/business-lens/internal/rbac"
)

// ErrLastAdmin is returned when an operation would leave an organization with
// no admin.
var ErrLastAdmin = errors.New("store: organization must keep at least one admin")

// ListMembers returns all members of an organization with their user details.
func (s *Store) ListMembers(ctx context.Context, orgID, actorUserID string) ([]Member, error) {
	var out []Member
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx,
			`SELECT u.id::text, u.email, u.name, m.role, m.created_at
			 FROM memberships m
			 JOIN users u ON u.id = m.user_id
			 WHERE m.organization_id = $1::uuid
			 ORDER BY m.created_at`,
			orgID,
		)
		if err != nil {
			return fmt.Errorf("store: list members: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var mem Member
			var role string
			if err := rows.Scan(&mem.UserID, &mem.Email, &mem.Name, &role, &mem.CreatedAt); err != nil {
				return fmt.Errorf("store: scan member: %w", err)
			}
			mem.Role = rbac.Role(role)
			out = append(out, mem)
		}
		return rows.Err()
	})
	return out, err
}

// countAdmins returns how many admins the org has, within the caller's tx.
func countAdmins(ctx context.Context, tx pgx.Tx, orgID string) (int, error) {
	var n int
	err := tx.QueryRow(ctx,
		`SELECT count(*) FROM memberships WHERE organization_id = $1::uuid AND role = 'admin'`,
		orgID,
	).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("store: count admins: %w", err)
	}
	return n, nil
}

// UpdateMemberRole changes a member's role. It refuses to demote the last
// admin. The change takes effect on the target's next request because roles
// are re-read from the database per request.
func (s *Store) UpdateMemberRole(ctx context.Context, orgID, actorUserID, targetUserID string, newRole rbac.Role, correlationID string) (Membership, error) {
	if !newRole.Valid() {
		return Membership{}, fmt.Errorf("store: invalid role %q", newRole)
	}
	var m Membership
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		var currentRole string
		err := tx.QueryRow(ctx,
			`SELECT role FROM memberships WHERE organization_id = $1::uuid AND user_id = $2::uuid`,
			orgID, targetUserID,
		).Scan(&currentRole)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("store: load target membership: %w", err)
		}

		// Guard the last admin: demoting the only admin is refused.
		if rbac.Role(currentRole) == rbac.RoleAdmin && newRole != rbac.RoleAdmin {
			admins, err := countAdmins(ctx, tx, orgID)
			if err != nil {
				return err
			}
			if admins <= 1 {
				return ErrLastAdmin
			}
		}

		err = tx.QueryRow(ctx,
			`UPDATE memberships SET role = $3, updated_at = now()
			 WHERE organization_id = $1::uuid AND user_id = $2::uuid
			 RETURNING id::text, organization_id::text, user_id::text, role, created_at, updated_at`,
			orgID, targetUserID, string(newRole),
		).Scan(&m.ID, &m.OrganizationID, &m.UserID, &currentRole, &m.CreatedAt, &m.UpdatedAt)
		if err != nil {
			return fmt.Errorf("store: update role: %w", err)
		}
		m.Role = rbac.Role(currentRole)

		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: actorUserID, Action: "member.role_changed",
			ResourceType: "membership", ResourceID: targetUserID, CorrelationID: correlationID,
			Metadata: map[string]any{"new_role": string(newRole)},
		})
	})
	if err != nil {
		return Membership{}, err
	}
	return m, nil
}

// RemoveMember removes a user from an organization. It refuses to remove the
// last admin and revokes the member's sessions for that org.
func (s *Store) RemoveMember(ctx context.Context, orgID, actorUserID, targetUserID, correlationID string) error {
	return s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		var role string
		err := tx.QueryRow(ctx,
			`SELECT role FROM memberships WHERE organization_id = $1::uuid AND user_id = $2::uuid`,
			orgID, targetUserID,
		).Scan(&role)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("store: load membership: %w", err)
		}

		if rbac.Role(role) == rbac.RoleAdmin {
			admins, err := countAdmins(ctx, tx, orgID)
			if err != nil {
				return err
			}
			if admins <= 1 {
				return ErrLastAdmin
			}
		}

		if _, err := tx.Exec(ctx,
			`DELETE FROM memberships WHERE organization_id = $1::uuid AND user_id = $2::uuid`,
			orgID, targetUserID,
		); err != nil {
			return fmt.Errorf("store: delete membership: %w", err)
		}

		// Revoke any sessions the removed user holds that point at this org,
		// so they cannot keep acting in it. (sessions carries no RLS.)
		if _, err := tx.Exec(ctx,
			`UPDATE sessions SET revoked_at = now()
			 WHERE user_id = $1::uuid AND organization_id = $2::uuid AND revoked_at IS NULL`,
			targetUserID, orgID,
		); err != nil {
			return fmt.Errorf("store: revoke member sessions: %w", err)
		}

		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: actorUserID, Action: "member.removed",
			ResourceType: "membership", ResourceID: targetUserID, CorrelationID: correlationID,
		})
	})
}
