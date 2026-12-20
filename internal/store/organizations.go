package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/business-lens/business-lens/internal/rbac"
)

// OrgMembership pairs an organization with the caller's role in it.
type OrgMembership struct {
	Organization Organization `json:"organization"`
	Role         rbac.Role    `json:"role"`
}

// OrganizationsForUser lists the organizations a user belongs to, with their
// role in each. Scoped to the user so the RLS "own rows" branch applies to the
// membership join.
func (s *Store) OrganizationsForUser(ctx context.Context, userID string) ([]OrgMembership, error) {
	var out []OrgMembership
	err := s.tx(ctx, scope{userID: userID}, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx,
			`SELECT o.id::text, o.name, o.slug, o.created_at, o.updated_at, m.role
			 FROM memberships m
			 JOIN organizations o ON o.id = m.organization_id
			 WHERE m.user_id = $1::uuid
			 ORDER BY o.created_at`,
			userID,
		)
		if err != nil {
			return fmt.Errorf("store: orgs for user: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var om OrgMembership
			var role string
			if err := rows.Scan(&om.Organization.ID, &om.Organization.Name, &om.Organization.Slug,
				&om.Organization.CreatedAt, &om.Organization.UpdatedAt, &role); err != nil {
				return fmt.Errorf("store: scan org membership: %w", err)
			}
			om.Role = rbac.Role(role)
			out = append(out, om)
		}
		return rows.Err()
	})
	return out, err
}

// OrganizationByID returns an organization, scoped so only a member (acting in
// that org) can read it.
func (s *Store) OrganizationByID(ctx context.Context, orgID, actorUserID string) (Organization, error) {
	var o Organization
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx,
			`SELECT id::text, name, slug, created_at, updated_at
			 FROM organizations WHERE id = $1::uuid`,
			orgID,
		).Scan(&o.ID, &o.Name, &o.Slug, &o.CreatedAt, &o.UpdatedAt)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Organization{}, ErrNotFound
	}
	if err != nil {
		return Organization{}, fmt.Errorf("store: org by id: %w", err)
	}
	return o, nil
}

// UpdateOrganization renames an organization and audits the change.
func (s *Store) UpdateOrganization(ctx context.Context, orgID, actorUserID, name, correlationID string) (Organization, error) {
	var o Organization
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		err := tx.QueryRow(ctx,
			`UPDATE organizations SET name = $2, updated_at = now()
			 WHERE id = $1::uuid
			 RETURNING id::text, name, slug, created_at, updated_at`,
			orgID, name,
		).Scan(&o.ID, &o.Name, &o.Slug, &o.CreatedAt, &o.UpdatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("store: update org: %w", err)
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: actorUserID, Action: "org.updated",
			ResourceType: "organization", ResourceID: orgID, CorrelationID: correlationID,
			Metadata: map[string]any{"name": name},
		})
	})
	if err != nil {
		return Organization{}, err
	}
	return o, nil
}
