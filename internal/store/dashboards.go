package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/business-lens/business-lens/internal/id"
)

// Phase 7: dashboards (create & share)
// (docs/implementation_plan.md Phase 7; spec §3.C, §7.7).
//
// A dashboard is an ordered set of tiles that each reference a governed object —
// a saved analysis snapshot or a metric resolved through the semantic layer — so
// a board never hand-writes a metric's formula. Visibility is tenant-scoped:
// 'org' boards are shared with every member, 'private' boards stay with their
// creator. Row-Level Security (00006) enforces both.

// --- Domain types -------------------------------------------------------

// Dashboard is a shareable board of tiles.
type Dashboard struct {
	ID            string          `json:"id"`
	Name          string          `json:"name"`
	Description   string          `json:"description"`
	Visibility    string          `json:"visibility"` // private | org
	Filters       json.RawMessage `json:"filters,omitempty"`
	TileCount     int             `json:"tile_count"`
	CreatedByName string          `json:"created_by_name,omitempty"`
	CreatedAt     time.Time       `json:"created_at"`
	UpdatedAt     time.Time       `json:"updated_at"`
}

// DashboardTile is one cell of a board. A metric tile (kpi|chart|table) resolves
// MetricID live; an analysis tile renders the AnalysisID snapshot; a summary tile
// pins the latest weekly summary. Config carries governed resolution hints
// (time_grain, group_by, chart_type, format) — never SQL.
type DashboardTile struct {
	ID         string          `json:"id"`
	Seq        int             `json:"seq"`
	TileType   string          `json:"tile_type"`
	Title      string          `json:"title"`
	Subtitle   string          `json:"subtitle"`
	Width      string          `json:"width"`
	MetricID   string          `json:"metric_id,omitempty"`
	MetricKey  string          `json:"metric_key,omitempty"`
	AnalysisID string          `json:"analysis_id,omitempty"`
	Config     json.RawMessage `json:"config,omitempty"`
	CreatedAt  time.Time       `json:"created_at"`
}

// --- Dashboards ----------------------------------------------------------

// CreateDashboardInput creates an empty board.
type CreateDashboardInput struct {
	OrgID         string
	ActorUserID   string
	Name          string
	Description   string
	Visibility    string
	Filters       []byte
	CorrelationID string
}

func (s *Store) CreateDashboard(ctx context.Context, in CreateDashboardInput) (Dashboard, error) {
	dashID := id.NewUUID()
	if in.Visibility != "org" {
		in.Visibility = "private"
	}
	filters := in.Filters
	if len(filters) == 0 {
		filters = []byte("{}")
	}
	var d Dashboard
	err := s.tx(ctx, orgScope(in.OrgID, in.ActorUserID), func(ctx context.Context, tx pgx.Tx) error {
		err := tx.QueryRow(ctx,
			`INSERT INTO dashboards (id, organization_id, name, description, visibility, filters, created_by)
			 VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6::jsonb, $7::uuid)
			 RETURNING id::text, name, description, visibility, filters, created_at, updated_at`,
			dashID, in.OrgID, in.Name, in.Description, in.Visibility, string(filters), in.ActorUserID,
		).Scan(&d.ID, &d.Name, &d.Description, &d.Visibility, &d.Filters, &d.CreatedAt, &d.UpdatedAt)
		if err != nil {
			return fmt.Errorf("store: create dashboard: %w", err)
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: in.OrgID, ActorUserID: in.ActorUserID, Action: "dashboard.created",
			ResourceType: "dashboard", ResourceID: dashID, CorrelationID: in.CorrelationID,
			Metadata: map[string]any{"name": in.Name, "visibility": in.Visibility},
		})
	})
	if err != nil {
		return Dashboard{}, err
	}
	return d, nil
}

// UpdateDashboardInput edits board metadata. Nil fields are left unchanged.
type UpdateDashboardInput struct {
	OrgID         string
	ActorUserID   string
	DashboardID   string
	Name          *string
	Description   *string
	Visibility    *string
	Filters       []byte
	CorrelationID string
}

func (s *Store) UpdateDashboard(ctx context.Context, in UpdateDashboardInput) (Dashboard, error) {
	err := s.tx(ctx, orgScope(in.OrgID, in.ActorUserID), func(ctx context.Context, tx pgx.Tx) error {
		sets := []string{"updated_at = now()"}
		args := []any{in.DashboardID}
		add := func(expr string, val any) {
			args = append(args, val)
			sets = append(sets, fmt.Sprintf("%s = $%d", expr, len(args)))
		}
		if in.Name != nil {
			add("name", *in.Name)
		}
		if in.Description != nil {
			add("description", *in.Description)
		}
		if in.Visibility != nil {
			add("visibility", *in.Visibility)
		}
		if in.Filters != nil {
			args = append(args, string(in.Filters))
			sets = append(sets, fmt.Sprintf("filters = $%d::jsonb", len(args)))
		}
		q := fmt.Sprintf(`UPDATE dashboards SET %s WHERE id = $1::uuid`, strings.Join(sets, ", "))
		tag, err := tx.Exec(ctx, q, args...)
		if err != nil {
			return fmt.Errorf("store: update dashboard: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: in.OrgID, ActorUserID: in.ActorUserID, Action: "dashboard.updated",
			ResourceType: "dashboard", ResourceID: in.DashboardID, CorrelationID: in.CorrelationID,
		})
	})
	if err != nil {
		return Dashboard{}, err
	}
	d, _, err := s.DashboardByID(ctx, in.OrgID, in.ActorUserID, in.DashboardID)
	return d, err
}

func (s *Store) DeleteDashboard(ctx context.Context, orgID, actorUserID, dashboardID, correlationID string) error {
	return s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM dashboards WHERE id = $1::uuid`, dashboardID)
		if err != nil {
			return fmt.Errorf("store: delete dashboard: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: actorUserID, Action: "dashboard.deleted",
			ResourceType: "dashboard", ResourceID: dashboardID, CorrelationID: correlationID,
		})
	})
}

// ListDashboards returns boards the caller can see (own drafts + org-shared),
// most recently updated first, with their tile counts.
func (s *Store) ListDashboards(ctx context.Context, orgID, actorUserID string) ([]Dashboard, error) {
	var out []Dashboard
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx,
			`SELECT d.id::text, d.name, d.description, d.visibility,
			        coalesce(u.name, u.email, ''), d.created_at, d.updated_at,
			        (SELECT count(*) FROM dashboard_tiles t WHERE t.dashboard_id = d.id)
			 FROM dashboards d
			 LEFT JOIN users u ON u.id = d.created_by
			 ORDER BY d.updated_at DESC`)
		if err != nil {
			return fmt.Errorf("store: list dashboards: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var d Dashboard
			if err := rows.Scan(&d.ID, &d.Name, &d.Description, &d.Visibility,
				&d.CreatedByName, &d.CreatedAt, &d.UpdatedAt, &d.TileCount); err != nil {
				return fmt.Errorf("store: scan dashboard: %w", err)
			}
			out = append(out, d)
		}
		return rows.Err()
	})
	return out, err
}

// DashboardByID returns a board with its tiles in reading order.
func (s *Store) DashboardByID(ctx context.Context, orgID, actorUserID, dashboardID string) (Dashboard, []DashboardTile, error) {
	var d Dashboard
	var tiles []DashboardTile
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		err := tx.QueryRow(ctx,
			`SELECT d.id::text, d.name, d.description, d.visibility, d.filters,
			        coalesce(u.name, u.email, ''), d.created_at, d.updated_at
			 FROM dashboards d
			 LEFT JOIN users u ON u.id = d.created_by
			 WHERE d.id = $1::uuid`, dashboardID).
			Scan(&d.ID, &d.Name, &d.Description, &d.Visibility, &d.Filters,
				&d.CreatedByName, &d.CreatedAt, &d.UpdatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("store: dashboard by id: %w", err)
		}
		rows, err := tx.Query(ctx,
			`SELECT t.id::text, t.seq, t.tile_type, t.title, t.subtitle, t.width,
			        coalesce(t.metric_id::text,''), coalesce(m.metric_key,''),
			        coalesce(t.analysis_id::text,''), t.config, t.created_at
			 FROM dashboard_tiles t
			 LEFT JOIN metrics m ON m.id = t.metric_id
			 WHERE t.dashboard_id = $1::uuid
			 ORDER BY t.seq ASC`, dashboardID)
		if err != nil {
			return fmt.Errorf("store: dashboard tiles: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var t DashboardTile
			if err := rows.Scan(&t.ID, &t.Seq, &t.TileType, &t.Title, &t.Subtitle, &t.Width,
				&t.MetricID, &t.MetricKey, &t.AnalysisID, &t.Config, &t.CreatedAt); err != nil {
				return fmt.Errorf("store: scan tile: %w", err)
			}
			tiles = append(tiles, t)
		}
		d.TileCount = len(tiles)
		return rows.Err()
	})
	if err != nil {
		return Dashboard{}, nil, err
	}
	return d, tiles, nil
}

// DuplicateDashboard copies a board and its tiles into a new private draft owned
// by the actor.
func (s *Store) DuplicateDashboard(ctx context.Context, orgID, actorUserID, dashboardID, correlationID string) (Dashboard, error) {
	src, tiles, err := s.DashboardByID(ctx, orgID, actorUserID, dashboardID)
	if err != nil {
		return Dashboard{}, err
	}
	newID := id.NewUUID()
	var d Dashboard
	err = s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		filters := src.Filters
		if len(filters) == 0 {
			filters = []byte("{}")
		}
		err := tx.QueryRow(ctx,
			`INSERT INTO dashboards (id, organization_id, name, description, visibility, filters, created_by)
			 VALUES ($1::uuid, $2::uuid, $3, $4, 'private', $5::jsonb, $6::uuid)
			 RETURNING id::text, name, description, visibility, filters, created_at, updated_at`,
			newID, orgID, src.Name+" (copy)", src.Description, string(filters), actorUserID,
		).Scan(&d.ID, &d.Name, &d.Description, &d.Visibility, &d.Filters, &d.CreatedAt, &d.UpdatedAt)
		if err != nil {
			return fmt.Errorf("store: duplicate dashboard: %w", err)
		}
		for _, t := range tiles {
			cfg := t.Config
			if len(cfg) == 0 {
				cfg = []byte("{}")
			}
			if _, err := tx.Exec(ctx,
				`INSERT INTO dashboard_tiles
				   (id, organization_id, dashboard_id, seq, tile_type, title, subtitle, width,
				    metric_id, analysis_id, config)
				 VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, $6, $7, $8, $9, $10, $11::jsonb)`,
				id.NewUUID(), orgID, newID, t.Seq, t.TileType, t.Title, t.Subtitle, t.Width,
				nullableUUID(t.MetricID), nullableUUID(t.AnalysisID), string(cfg)); err != nil {
				return fmt.Errorf("store: copy tile: %w", err)
			}
		}
		d.TileCount = len(tiles)
		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: actorUserID, Action: "dashboard.duplicated",
			ResourceType: "dashboard", ResourceID: newID, CorrelationID: correlationID,
			Metadata: map[string]any{"from": dashboardID},
		})
	})
	if err != nil {
		return Dashboard{}, err
	}
	return d, nil
}

// --- Tiles ---------------------------------------------------------------

// AddTileInput appends a tile to a board.
type AddTileInput struct {
	OrgID         string
	ActorUserID   string
	DashboardID   string
	TileType      string
	Title         string
	Subtitle      string
	Width         string
	MetricID      string
	AnalysisID    string
	Config        []byte
	CorrelationID string
}

func (s *Store) AddTile(ctx context.Context, in AddTileInput) (DashboardTile, error) {
	tileID := id.NewUUID()
	if in.Width == "" {
		in.Width = "third"
	}
	cfg := in.Config
	if len(cfg) == 0 {
		cfg = []byte("{}")
	}
	var t DashboardTile
	err := s.tx(ctx, orgScope(in.OrgID, in.ActorUserID), func(ctx context.Context, tx pgx.Tx) error {
		// The board must exist and be editable by the caller (RLS). Fail clearly
		// rather than orphaning a tile.
		var exists bool
		if err := tx.QueryRow(ctx,
			`SELECT true FROM dashboards WHERE id = $1::uuid`, in.DashboardID).Scan(&exists); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return fmt.Errorf("store: check dashboard: %w", err)
		}
		var seq int
		if err := tx.QueryRow(ctx,
			`SELECT coalesce(max(seq), 0) + 1 FROM dashboard_tiles WHERE dashboard_id = $1::uuid`,
			in.DashboardID).Scan(&seq); err != nil {
			return fmt.Errorf("store: next tile seq: %w", err)
		}
		err := tx.QueryRow(ctx,
			`INSERT INTO dashboard_tiles
			   (id, organization_id, dashboard_id, seq, tile_type, title, subtitle, width,
			    metric_id, analysis_id, config)
			 VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, $6, $7, $8, $9, $10, $11::jsonb)
			 RETURNING id::text, seq, tile_type, title, subtitle, width,
			           coalesce(metric_id::text,''), coalesce(analysis_id::text,''), config, created_at`,
			tileID, in.OrgID, in.DashboardID, seq, in.TileType, in.Title, in.Subtitle, in.Width,
			nullableUUID(in.MetricID), nullableUUID(in.AnalysisID), string(cfg),
		).Scan(&t.ID, &t.Seq, &t.TileType, &t.Title, &t.Subtitle, &t.Width,
			&t.MetricID, &t.AnalysisID, &t.Config, &t.CreatedAt)
		if err != nil {
			return fmt.Errorf("store: insert tile: %w", err)
		}
		if _, err := tx.Exec(ctx,
			`UPDATE dashboards SET updated_at = now() WHERE id = $1::uuid`, in.DashboardID); err != nil {
			return fmt.Errorf("store: touch dashboard: %w", err)
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: in.OrgID, ActorUserID: in.ActorUserID, Action: "dashboard.tile_added",
			ResourceType: "dashboard", ResourceID: in.DashboardID, CorrelationID: in.CorrelationID,
			Metadata: map[string]any{"tile_type": in.TileType},
		})
	})
	if err != nil {
		return DashboardTile{}, err
	}
	return t, nil
}

// UpdateTileInput edits a tile's presentation. Nil fields are left unchanged.
type UpdateTileInput struct {
	OrgID         string
	ActorUserID   string
	DashboardID   string
	TileID        string
	Title         *string
	Subtitle      *string
	Width         *string
	Config        []byte
	CorrelationID string
}

func (s *Store) UpdateTile(ctx context.Context, in UpdateTileInput) error {
	return s.tx(ctx, orgScope(in.OrgID, in.ActorUserID), func(ctx context.Context, tx pgx.Tx) error {
		sets := []string{}
		args := []any{in.TileID, in.DashboardID}
		add := func(expr string, val any) {
			args = append(args, val)
			sets = append(sets, fmt.Sprintf("%s = $%d", expr, len(args)))
		}
		if in.Title != nil {
			add("title", *in.Title)
		}
		if in.Subtitle != nil {
			add("subtitle", *in.Subtitle)
		}
		if in.Width != nil {
			add("width", *in.Width)
		}
		if in.Config != nil {
			args = append(args, string(in.Config))
			sets = append(sets, fmt.Sprintf("config = $%d::jsonb", len(args)))
		}
		if len(sets) == 0 {
			return nil
		}
		q := fmt.Sprintf(`UPDATE dashboard_tiles SET %s WHERE id = $1::uuid AND dashboard_id = $2::uuid`,
			strings.Join(sets, ", "))
		tag, err := tx.Exec(ctx, q, args...)
		if err != nil {
			return fmt.Errorf("store: update tile: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		if _, err := tx.Exec(ctx,
			`UPDATE dashboards SET updated_at = now() WHERE id = $1::uuid`, in.DashboardID); err != nil {
			return fmt.Errorf("store: touch dashboard: %w", err)
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: in.OrgID, ActorUserID: in.ActorUserID, Action: "dashboard.tile_updated",
			ResourceType: "dashboard", ResourceID: in.DashboardID, CorrelationID: in.CorrelationID,
		})
	})
}

func (s *Store) DeleteTile(ctx context.Context, orgID, actorUserID, dashboardID, tileID, correlationID string) error {
	return s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx,
			`DELETE FROM dashboard_tiles WHERE id = $1::uuid AND dashboard_id = $2::uuid`,
			tileID, dashboardID)
		if err != nil {
			return fmt.Errorf("store: delete tile: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		if _, err := tx.Exec(ctx,
			`UPDATE dashboards SET updated_at = now() WHERE id = $1::uuid`, dashboardID); err != nil {
			return fmt.Errorf("store: touch dashboard: %w", err)
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: actorUserID, Action: "dashboard.tile_removed",
			ResourceType: "dashboard", ResourceID: dashboardID, CorrelationID: correlationID,
		})
	})
}

// ReorderTiles sets tile positions to the given id order. Ids not belonging to
// the board are ignored. Done in two passes (offset then final) so the
// (dashboard_id, seq) unique constraint never collides mid-update.
func (s *Store) ReorderTiles(ctx context.Context, orgID, actorUserID, dashboardID string, orderedIDs []string, correlationID string) error {
	return s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		const offset = 100000
		for i, tid := range orderedIDs {
			if _, err := tx.Exec(ctx,
				`UPDATE dashboard_tiles SET seq = $1 WHERE id = $2::uuid AND dashboard_id = $3::uuid`,
				offset+i, tid, dashboardID); err != nil {
				return fmt.Errorf("store: reorder offset: %w", err)
			}
		}
		for i, tid := range orderedIDs {
			if _, err := tx.Exec(ctx,
				`UPDATE dashboard_tiles SET seq = $1 WHERE id = $2::uuid AND dashboard_id = $3::uuid`,
				i+1, tid, dashboardID); err != nil {
				return fmt.Errorf("store: reorder final: %w", err)
			}
		}
		if _, err := tx.Exec(ctx,
			`UPDATE dashboards SET updated_at = now() WHERE id = $1::uuid`, dashboardID); err != nil {
			return fmt.Errorf("store: touch dashboard: %w", err)
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: actorUserID, Action: "dashboard.tiles_reordered",
			ResourceType: "dashboard", ResourceID: dashboardID, CorrelationID: correlationID,
		})
	})
}
