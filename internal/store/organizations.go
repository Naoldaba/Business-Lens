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
			`SELECT id::text, name, slug, created_at, updated_at,
			        accent_color, timezone, fiscal_year_start_month, currency,
			        logo_key, logo_content_type, logo_updated_at, alert_webhook_url
			 FROM organizations WHERE id = $1::uuid`,
			orgID,
		).Scan(&o.ID, &o.Name, &o.Slug, &o.CreatedAt, &o.UpdatedAt,
			&o.AccentColor, &o.Timezone, &o.FiscalYearStartMonth, &o.Currency,
			&o.LogoKey, &o.LogoContentType, &o.LogoUpdatedAt, &o.AlertWebhookURL)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Organization{}, ErrNotFound
	}
	if err != nil {
		return Organization{}, fmt.Errorf("store: org by id: %w", err)
	}
	return o, nil
}

// UpdateOrgSettingsInput is the editable organization settings: the name plus
// the branding and org-wide defaults (00016). Logo is handled separately.
type UpdateOrgSettingsInput struct {
	Name                 string
	AccentColor          string
	Timezone             string
	FiscalYearStartMonth int
	Currency             string
	AlertWebhookURL      string
}

// UpdateOrganization updates an organization's name, branding, and defaults, and
// audits the change.
func (s *Store) UpdateOrganization(ctx context.Context, orgID, actorUserID string, in UpdateOrgSettingsInput, correlationID string) (Organization, error) {
	var o Organization
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		err := tx.QueryRow(ctx,
			`UPDATE organizations
			    SET name = $2, accent_color = $3, timezone = $4,
			        fiscal_year_start_month = $5, currency = $6, alert_webhook_url = $7,
			        updated_at = now()
			  WHERE id = $1::uuid
			 RETURNING id::text, name, slug, created_at, updated_at,
			        accent_color, timezone, fiscal_year_start_month, currency,
			        logo_key, logo_content_type, logo_updated_at, alert_webhook_url`,
			orgID, in.Name, in.AccentColor, in.Timezone, in.FiscalYearStartMonth, in.Currency,
			in.AlertWebhookURL,
		).Scan(&o.ID, &o.Name, &o.Slug, &o.CreatedAt, &o.UpdatedAt,
			&o.AccentColor, &o.Timezone, &o.FiscalYearStartMonth, &o.Currency,
			&o.LogoKey, &o.LogoContentType, &o.LogoUpdatedAt, &o.AlertWebhookURL)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("store: update org: %w", err)
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: actorUserID, Action: "org.updated",
			ResourceType: "organization", ResourceID: orgID, CorrelationID: correlationID,
			Metadata: map[string]any{"name": in.Name},
		})
	})
	if err != nil {
		return Organization{}, err
	}
	return o, nil
}

// SetOrgLogo stores an organization's logo (object-store key, or DB blob when
// key is empty) and audits it.
func (s *Store) SetOrgLogo(ctx context.Context, orgID, actorUserID string, meta AuditMeta, key string, data []byte, contentType string) error {
	return s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		var blob []byte
		if key == "" {
			blob = data
		}
		tag, err := tx.Exec(ctx,
			`UPDATE organizations
			    SET logo_key = $2, logo_data = $3, logo_content_type = $4,
			        logo_updated_at = now(), updated_at = now()
			  WHERE id = $1::uuid`,
			orgID, key, blob, contentType,
		)
		if err != nil {
			return fmt.Errorf("store: set org logo: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: actorUserID, Action: "org.logo_update",
			ResourceType: "organization", ResourceID: orgID,
			CorrelationID: meta.CorrelationID, IP: meta.IP, UserAgent: meta.UserAgent,
		})
	})
}

// ClearOrgLogo removes an organization's logo and returns the previous
// object-store key (empty when none), so the caller can delete the object.
func (s *Store) ClearOrgLogo(ctx context.Context, orgID, actorUserID string, meta AuditMeta) (string, error) {
	var oldKey string
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		if err := tx.QueryRow(ctx,
			`SELECT logo_key FROM organizations WHERE id = $1::uuid`, orgID,
		).Scan(&oldKey); errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return fmt.Errorf("store: clear org logo (read): %w", err)
		}
		if _, err := tx.Exec(ctx,
			`UPDATE organizations
			    SET logo_key = '', logo_data = NULL, logo_content_type = '',
			        logo_updated_at = NULL, updated_at = now()
			  WHERE id = $1::uuid`,
			orgID,
		); err != nil {
			return fmt.Errorf("store: clear org logo: %w", err)
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: actorUserID, Action: "org.logo_remove",
			ResourceType: "organization", ResourceID: orgID,
			CorrelationID: meta.CorrelationID, IP: meta.IP, UserAgent: meta.UserAgent,
		})
	})
	return oldKey, err
}

// OrgLogoBlob returns a DB-stored logo's bytes and content type, or ErrNotFound
// when the logo lives in the object store or none is set.
func (s *Store) OrgLogoBlob(ctx context.Context, orgID, actorUserID string) ([]byte, string, error) {
	var (
		data        []byte
		contentType string
	)
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx,
			`SELECT logo_data, logo_content_type FROM organizations WHERE id = $1::uuid`,
			orgID,
		).Scan(&data, &contentType)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", ErrNotFound
	}
	if err != nil {
		return nil, "", fmt.Errorf("store: org logo blob: %w", err)
	}
	if len(data) == 0 {
		return nil, "", ErrNotFound
	}
	return data, contentType, nil
}

// MemberRoleCounts returns the number of members per role in an organization.
func (s *Store) MemberRoleCounts(ctx context.Context, orgID, actorUserID string) (map[string]int, error) {
	out := map[string]int{}
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx,
			`SELECT role, count(*) FROM memberships
			  WHERE organization_id = $1::uuid GROUP BY role`,
			orgID,
		)
		if err != nil {
			return fmt.Errorf("store: member role counts: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var role string
			var n int
			if err := rows.Scan(&role, &n); err != nil {
				return fmt.Errorf("store: scan role count: %w", err)
			}
			out[role] = n
		}
		return rows.Err()
	})
	return out, err
}
