package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/business-lens/business-lens/internal/id"
)

// Phase 6: conversational exploration & saved analyses
// (docs/implementation_plan.md Phase 6; spec §3.B, §3.H subset, §7.6).
//
// A conversation is a persistent thread of turns against one data source. Each
// turn stores the question and the full evidence-first answer envelope, so a
// follow-up can inherit prior context (the previous question + governed SQL) and
// a conversation reopens exactly as it was. A saved analysis is a named snapshot
// of one answer, revisitable with its SQL, result, and evidence intact.

// --- Domain types -------------------------------------------------------

// Conversation is a persistent analytical thread, newest activity first.
type Conversation struct {
	ID         string    `json:"id"`
	SourceID   string    `json:"source_id,omitempty"`
	SourceName string    `json:"source_name,omitempty"`
	Title      string    `json:"title"`
	TurnCount  int       `json:"turn_count"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// ConversationTurn is one question/answer exchange in a conversation. Result is
// the full answer envelope the analyst returned (status, sql, columns, a bounded
// row sample, metrics_used, assumptions, chart_type, evidence).
type ConversationTurn struct {
	ID        string          `json:"id"`
	Seq       int             `json:"seq"`
	Question  string          `json:"question"`
	Result    json.RawMessage `json:"result"`
	CreatedAt time.Time       `json:"created_at"`
}

// SavedAnalysis is a named, reopenable snapshot of one answer.
type SavedAnalysis struct {
	ID            string          `json:"id"`
	SourceID      string          `json:"source_id,omitempty"`
	SourceName    string          `json:"source_name,omitempty"`
	Name          string          `json:"name"`
	Question      string          `json:"question"`
	Result        json.RawMessage `json:"result,omitempty"`
	CreatedByName string          `json:"created_by_name,omitempty"`
	CreatedAt     time.Time       `json:"created_at"`
	UpdatedAt     time.Time       `json:"updated_at"`
}

// --- Conversations -------------------------------------------------------

// CreateConversation starts a new conversation thread for a data source.
func (s *Store) CreateConversation(ctx context.Context, orgID, actorUserID, sourceID, title string) (Conversation, error) {
	convID := id.NewUUID()
	var c Conversation
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx,
			`INSERT INTO conversations (id, organization_id, source_id, title, created_by)
			 VALUES ($1::uuid, $2::uuid, $3, $4, $5::uuid)
			 RETURNING id::text, coalesce(source_id::text,''), title, created_at, updated_at`,
			convID, orgID, nullableUUID(sourceID), title, actorUserID,
		).Scan(&c.ID, &c.SourceID, &c.Title, &c.CreatedAt, &c.UpdatedAt)
	})
	if err != nil {
		return Conversation{}, fmt.Errorf("store: create conversation: %w", err)
	}
	return c, nil
}

// AppendTurn records a question/answer turn, advancing the conversation's turn
// sequence and bumping its updated_at. When the conversation has no title yet,
// the first question becomes the title (trimmed by the caller).
func (s *Store) AppendTurn(ctx context.Context, orgID, actorUserID, conversationID, question string, result []byte, title string) (ConversationTurn, error) {
	var turn ConversationTurn
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		var seq int
		if err := tx.QueryRow(ctx,
			`SELECT coalesce(max(seq), 0) + 1 FROM conversation_turns WHERE conversation_id = $1::uuid`,
			conversationID).Scan(&seq); err != nil {
			return fmt.Errorf("store: next turn seq: %w", err)
		}
		if len(result) == 0 {
			result = []byte("{}")
		}
		err := tx.QueryRow(ctx,
			`INSERT INTO conversation_turns
			   (id, organization_id, conversation_id, seq, question, result)
			 VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, $6::jsonb)
			 RETURNING id::text, seq, question, result, created_at`,
			id.NewUUID(), orgID, conversationID, seq, question, string(result),
		).Scan(&turn.ID, &turn.Seq, &turn.Question, &turn.Result, &turn.CreatedAt)
		if err != nil {
			return fmt.Errorf("store: insert turn: %w", err)
		}
		// Advance updated_at; set the title from the first question if still empty.
		if _, err := tx.Exec(ctx,
			`UPDATE conversations
			    SET updated_at = now(),
			        title = CASE WHEN title = '' THEN $2 ELSE title END
			  WHERE id = $1::uuid`,
			conversationID, title); err != nil {
			return fmt.Errorf("store: touch conversation: %w", err)
		}
		return nil
	})
	if err != nil {
		return ConversationTurn{}, err
	}
	return turn, nil
}

// LatestTurn returns a conversation's most recent turn, used to carry prior
// analytical context into a follow-up. Returns ErrNotFound when the conversation
// has no turns yet (a fresh thread).
func (s *Store) LatestTurn(ctx context.Context, orgID, actorUserID, conversationID string) (ConversationTurn, error) {
	var turn ConversationTurn
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		err := tx.QueryRow(ctx,
			`SELECT id::text, seq, question, result, created_at
			   FROM conversation_turns
			  WHERE conversation_id = $1::uuid
			  ORDER BY seq DESC
			  LIMIT 1`, conversationID).
			Scan(&turn.ID, &turn.Seq, &turn.Question, &turn.Result, &turn.CreatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	if err != nil {
		return ConversationTurn{}, err
	}
	return turn, nil
}

// ListConversations returns the tenant's conversations, most recent activity
// first, with their turn counts.
func (s *Store) ListConversations(ctx context.Context, orgID, actorUserID string, limit int) ([]Conversation, error) {
	if limit <= 0 {
		limit = 50
	}
	var out []Conversation
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx,
			`SELECT c.id::text, coalesce(c.source_id::text,''), coalesce(ds.name,''),
			        c.title, c.created_at, c.updated_at,
			        (SELECT count(*) FROM conversation_turns t WHERE t.conversation_id = c.id)
			 FROM conversations c
			 LEFT JOIN data_sources ds ON ds.id = c.source_id
			 ORDER BY c.updated_at DESC
			 LIMIT $1`, limit)
		if err != nil {
			return fmt.Errorf("store: list conversations: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var c Conversation
			if err := rows.Scan(&c.ID, &c.SourceID, &c.SourceName, &c.Title,
				&c.CreatedAt, &c.UpdatedAt, &c.TurnCount); err != nil {
				return fmt.Errorf("store: scan conversation: %w", err)
			}
			out = append(out, c)
		}
		return rows.Err()
	})
	return out, err
}

// ConversationByID returns a conversation with its turns in order.
func (s *Store) ConversationByID(ctx context.Context, orgID, actorUserID, conversationID string) (Conversation, []ConversationTurn, error) {
	var c Conversation
	var turns []ConversationTurn
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		err := tx.QueryRow(ctx,
			`SELECT c.id::text, coalesce(c.source_id::text,''), coalesce(ds.name,''),
			        c.title, c.created_at, c.updated_at
			 FROM conversations c
			 LEFT JOIN data_sources ds ON ds.id = c.source_id
			 WHERE c.id = $1::uuid`, conversationID).
			Scan(&c.ID, &c.SourceID, &c.SourceName, &c.Title, &c.CreatedAt, &c.UpdatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("store: conversation by id: %w", err)
		}
		rows, err := tx.Query(ctx,
			`SELECT id::text, seq, question, result, created_at
			 FROM conversation_turns
			 WHERE conversation_id = $1::uuid
			 ORDER BY seq ASC`, conversationID)
		if err != nil {
			return fmt.Errorf("store: conversation turns: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var t ConversationTurn
			if err := rows.Scan(&t.ID, &t.Seq, &t.Question, &t.Result, &t.CreatedAt); err != nil {
				return fmt.Errorf("store: scan turn: %w", err)
			}
			turns = append(turns, t)
		}
		c.TurnCount = len(turns)
		return rows.Err()
	})
	if err != nil {
		return Conversation{}, nil, err
	}
	return c, turns, nil
}

// --- Saved analyses ------------------------------------------------------

// SaveAnalysisInput is a named snapshot of one answer.
type SaveAnalysisInput struct {
	OrgID         string
	ActorUserID   string
	Name          string
	SourceID      string
	Question      string
	Result        []byte
	CorrelationID string
}

// SaveAnalysis stores a named answer snapshot and audits it.
func (s *Store) SaveAnalysis(ctx context.Context, in SaveAnalysisInput) (SavedAnalysis, error) {
	savedID := id.NewUUID()
	var a SavedAnalysis
	result := in.Result
	if len(result) == 0 {
		result = []byte("{}")
	}
	err := s.tx(ctx, orgScope(in.OrgID, in.ActorUserID), func(ctx context.Context, tx pgx.Tx) error {
		err := tx.QueryRow(ctx,
			`INSERT INTO saved_analyses
			   (id, organization_id, source_id, name, question, result, created_by)
			 VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6::jsonb, $7::uuid)
			 RETURNING id::text, coalesce(source_id::text,''), name, question, created_at, updated_at`,
			savedID, in.OrgID, nullableUUID(in.SourceID), in.Name, in.Question, string(result), in.ActorUserID,
		).Scan(&a.ID, &a.SourceID, &a.Name, &a.Question, &a.CreatedAt, &a.UpdatedAt)
		if err != nil {
			return fmt.Errorf("store: save analysis: %w", err)
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: in.OrgID, ActorUserID: in.ActorUserID, Action: "analysis.saved",
			ResourceType: "saved_analysis", ResourceID: savedID, CorrelationID: in.CorrelationID,
			Metadata: map[string]any{"name": in.Name},
		})
	})
	if err != nil {
		return SavedAnalysis{}, err
	}
	return a, nil
}

// ListSavedAnalyses returns the tenant's saved analyses, newest first, without
// their (potentially large) result blobs.
func (s *Store) ListSavedAnalyses(ctx context.Context, orgID, actorUserID string) ([]SavedAnalysis, error) {
	var out []SavedAnalysis
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx,
			`SELECT a.id::text, coalesce(a.source_id::text,''), coalesce(ds.name,''),
			        a.name, a.question, coalesce(u.name, u.email, ''), a.created_at, a.updated_at
			 FROM saved_analyses a
			 LEFT JOIN data_sources ds ON ds.id = a.source_id
			 LEFT JOIN users u ON u.id = a.created_by
			 ORDER BY a.created_at DESC`)
		if err != nil {
			return fmt.Errorf("store: list saved analyses: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var a SavedAnalysis
			if err := rows.Scan(&a.ID, &a.SourceID, &a.SourceName, &a.Name, &a.Question,
				&a.CreatedByName, &a.CreatedAt, &a.UpdatedAt); err != nil {
				return fmt.Errorf("store: scan saved analysis: %w", err)
			}
			out = append(out, a)
		}
		return rows.Err()
	})
	return out, err
}

// SavedAnalysisByID returns one saved analysis with its full result snapshot.
func (s *Store) SavedAnalysisByID(ctx context.Context, orgID, actorUserID, analysisID string) (SavedAnalysis, error) {
	var a SavedAnalysis
	err := s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		err := tx.QueryRow(ctx,
			`SELECT a.id::text, coalesce(a.source_id::text,''), coalesce(ds.name,''),
			        a.name, a.question, a.result, coalesce(u.name, u.email, ''),
			        a.created_at, a.updated_at
			 FROM saved_analyses a
			 LEFT JOIN data_sources ds ON ds.id = a.source_id
			 LEFT JOIN users u ON u.id = a.created_by
			 WHERE a.id = $1::uuid`, analysisID).
			Scan(&a.ID, &a.SourceID, &a.SourceName, &a.Name, &a.Question, &a.Result,
				&a.CreatedByName, &a.CreatedAt, &a.UpdatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	if err != nil {
		return SavedAnalysis{}, err
	}
	return a, nil
}

// DeleteSavedAnalysis removes a saved analysis and audits it.
func (s *Store) DeleteSavedAnalysis(ctx context.Context, orgID, actorUserID, analysisID, correlationID string) error {
	return s.tx(ctx, orgScope(orgID, actorUserID), func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM saved_analyses WHERE id = $1::uuid`, analysisID)
		if err != nil {
			return fmt.Errorf("store: delete saved analysis: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return insertAudit(ctx, tx, auditRecord{
			OrgID: orgID, ActorUserID: actorUserID, Action: "analysis.deleted",
			ResourceType: "saved_analysis", ResourceID: analysisID, CorrelationID: correlationID,
		})
	})
}
