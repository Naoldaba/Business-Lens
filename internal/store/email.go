package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/business-lens/business-lens/internal/email"
	"github.com/business-lens/business-lens/internal/id"
)

// This file implements the transactional outbox (docs/implementation_plan.md
// Phase 15). enqueueEmail runs INSIDE an existing store transaction so the email
// row commits atomically with the domain write that causes it; the drainer
// methods (ClaimDueEmails / MarkEmailSent / MarkEmailFailed) run the background
// loop in internal/server/scheduler.go. email_outbox and auth_tokens carry no
// RLS (see 00015), so every method here runs under the bypass scope — they are
// backend-only auth infrastructure, never a tenant read surface.

// enqueueEmail appends one email to the outbox within tx. orgID may be "".
func enqueueEmail(ctx context.Context, tx pgx.Tx, orgID, template, to string, p email.Payload) error {
	payloadJSON, err := json.Marshal(p)
	if err != nil {
		return fmt.Errorf("store: marshal email payload: %w", err)
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO email_outbox (id, organization_id, to_email, template, subject, payload)
		 VALUES ($1::uuid, NULLIF($2,'')::uuid, $3, $4, $5, $6::jsonb)`,
		id.NewUUID(), orgID, to, template, email.Subject(template, p), string(payloadJSON),
	); err != nil {
		return fmt.Errorf("store: enqueue email: %w", err)
	}
	return nil
}

// ClaimedEmail is one leased outbox row ready to render and send.
type ClaimedEmail struct {
	ID       string
	Template string
	To       string
	Payload  email.Payload
	Attempts int
}

// ClaimDueEmails atomically leases up to limit pending, due emails: it bumps
// their attempt count and pushes next_attempt_at into the future (a lease) so a
// second drainer tick never picks the same row while this one sends over the
// network. FOR UPDATE SKIP LOCKED makes concurrent drainers safe.
func (s *Store) ClaimDueEmails(ctx context.Context, limit int) ([]ClaimedEmail, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	var out []ClaimedEmail
	err := s.tx(ctx, scope{bypass: true}, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx,
			`UPDATE email_outbox
			    SET attempts = attempts + 1,
			        next_attempt_at = now() + interval '5 minutes'
			  WHERE id IN (
			        SELECT id FROM email_outbox
			         WHERE status = 'pending' AND next_attempt_at <= now()
			         ORDER BY next_attempt_at
			         LIMIT $1
			         FOR UPDATE SKIP LOCKED)
			 RETURNING id::text, template, to_email, payload, attempts`,
			limit,
		)
		if err != nil {
			return fmt.Errorf("store: claim emails: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var c ClaimedEmail
			var payloadJSON []byte
			if err := rows.Scan(&c.ID, &c.Template, &c.To, &payloadJSON, &c.Attempts); err != nil {
				return fmt.Errorf("store: scan claimed email: %w", err)
			}
			if len(payloadJSON) > 0 {
				_ = json.Unmarshal(payloadJSON, &c.Payload)
			}
			out = append(out, c)
		}
		return rows.Err()
	})
	return out, err
}

// MarkEmailSent records a successful delivery.
func (s *Store) MarkEmailSent(ctx context.Context, outboxID string) error {
	return s.tx(ctx, scope{bypass: true}, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx,
			`UPDATE email_outbox SET status='sent', sent_at=now(), last_error='' WHERE id=$1::uuid`,
			outboxID)
		return err
	})
}

// MarkEmailFailed records a delivery failure. nextAttemptAt schedules a retry;
// nil marks the row permanently failed (retries exhausted).
func (s *Store) MarkEmailFailed(ctx context.Context, outboxID, errMsg string, nextAttemptAt *time.Time) error {
	return s.tx(ctx, scope{bypass: true}, func(ctx context.Context, tx pgx.Tx) error {
		if nextAttemptAt == nil {
			_, err := tx.Exec(ctx,
				`UPDATE email_outbox SET status='failed', last_error=$2 WHERE id=$1::uuid`,
				outboxID, truncErr(errMsg))
			return err
		}
		_, err := tx.Exec(ctx,
			`UPDATE email_outbox SET last_error=$2, next_attempt_at=$3 WHERE id=$1::uuid`,
			outboxID, truncErr(errMsg), *nextAttemptAt)
		return err
	})
}

func truncErr(s string) string {
	if len(s) > 500 {
		return s[:500]
	}
	return s
}

// --- Password reset -------------------------------------------------------

// CreatePasswordReset issues a single-use reset token for the account with the
// given email and enqueues the reset email, atomically. The caller supplies the
// token's hash (never the plaintext) and the fully-built reset link. It returns
// ErrNotFound when no account matches — the handler swallows that so the flow is
// enumeration-safe.
func (s *Store) CreatePasswordReset(ctx context.Context, emailAddr, tokenHash, link string, ttl time.Duration, correlationID string) error {
	expires := time.Now().UTC().Add(ttl)
	return s.tx(ctx, scope{bypass: true}, func(ctx context.Context, tx pgx.Tx) error {
		var userID, name string
		err := tx.QueryRow(ctx,
			`SELECT id::text, name FROM users WHERE lower(email)=lower($1)`, emailAddr,
		).Scan(&userID, &name)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("store: reset user lookup: %w", err)
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO auth_tokens (id, user_id, purpose, token_hash, email, expires_at)
			 VALUES ($1::uuid, $2::uuid, 'password_reset', $3, $4, $5)`,
			id.NewUUID(), userID, tokenHash, emailAddr, expires,
		); err != nil {
			return fmt.Errorf("store: insert reset token: %w", err)
		}
		if err := enqueueEmail(ctx, tx, "", email.TemplatePasswordReset, emailAddr, email.Payload{
			Name: name, Email: emailAddr, Link: link, ExpiresText: expiresText(ttl),
		}); err != nil {
			return err
		}
		return insertAudit(ctx, tx, auditRecord{
			ActorUserID: userID, Action: "auth.password_reset_requested",
			ResourceType: "user", ResourceID: userID, CorrelationID: correlationID,
		})
	})
}

// ConsumePasswordReset validates a reset token, sets the new password, revokes
// the user's other sessions, and marks the token used — all atomically. Returns
// ErrNotFound for an unknown, expired, or already-used token.
func (s *Store) ConsumePasswordReset(ctx context.Context, tokenHash, newPasswordHash, correlationID string) error {
	return s.tx(ctx, scope{bypass: true}, func(ctx context.Context, tx pgx.Tx) error {
		var tokenID, userID string
		err := tx.QueryRow(ctx,
			`SELECT id::text, user_id::text FROM auth_tokens
			  WHERE token_hash=$1 AND purpose='password_reset'
			    AND used_at IS NULL AND expires_at > now()
			  FOR UPDATE`,
			tokenHash,
		).Scan(&tokenID, &userID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("store: reset token lookup: %w", err)
		}
		if _, err := tx.Exec(ctx, `UPDATE auth_tokens SET used_at=now() WHERE id=$1::uuid`, tokenID); err != nil {
			return fmt.Errorf("store: mark reset token used: %w", err)
		}
		if _, err := tx.Exec(ctx,
			`UPDATE users SET password_hash=$2, password_changed_at=now() WHERE id=$1::uuid`,
			userID, newPasswordHash,
		); err != nil {
			return fmt.Errorf("store: update password: %w", err)
		}
		// Revoke every live session so a stolen token cannot keep an old session.
		if _, err := tx.Exec(ctx,
			`UPDATE sessions SET revoked_at=now() WHERE user_id=$1::uuid AND revoked_at IS NULL`,
			userID,
		); err != nil {
			return fmt.Errorf("store: revoke sessions: %w", err)
		}
		return insertAudit(ctx, tx, auditRecord{
			ActorUserID: userID, Action: "auth.password_reset_completed",
			ResourceType: "user", ResourceID: userID, CorrelationID: correlationID,
		})
	})
}

// --- Email verification ---------------------------------------------------

// CreateEmailVerification issues a verification token for a user and enqueues
// the confirmation email, atomically. The caller supplies the token hash and
// the built link.
func (s *Store) CreateEmailVerification(ctx context.Context, userID, emailAddr, name, tokenHash, link string, ttl time.Duration, correlationID string) error {
	expires := time.Now().UTC().Add(ttl)
	return s.tx(ctx, scope{bypass: true}, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx,
			`INSERT INTO auth_tokens (id, user_id, purpose, token_hash, email, expires_at)
			 VALUES ($1::uuid, $2::uuid, 'email_verification', $3, $4, $5)`,
			id.NewUUID(), userID, tokenHash, emailAddr, expires,
		); err != nil {
			return fmt.Errorf("store: insert verification token: %w", err)
		}
		if err := enqueueEmail(ctx, tx, "", email.TemplateVerification, emailAddr, email.Payload{
			Name: name, Email: emailAddr, Link: link, ExpiresText: expiresText(ttl),
		}); err != nil {
			return err
		}
		return insertAudit(ctx, tx, auditRecord{
			ActorUserID: userID, Action: "auth.verification_sent",
			ResourceType: "user", ResourceID: userID, CorrelationID: correlationID,
		})
	})
}

// ConsumeEmailVerification validates a verification token and stamps the user's
// email_verified_at. Returns ErrNotFound for an unknown/expired/used token.
func (s *Store) ConsumeEmailVerification(ctx context.Context, tokenHash, correlationID string) error {
	return s.tx(ctx, scope{bypass: true}, func(ctx context.Context, tx pgx.Tx) error {
		var tokenID, userID string
		err := tx.QueryRow(ctx,
			`SELECT id::text, user_id::text FROM auth_tokens
			  WHERE token_hash=$1 AND purpose='email_verification'
			    AND used_at IS NULL AND expires_at > now()
			  FOR UPDATE`,
			tokenHash,
		).Scan(&tokenID, &userID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("store: verification token lookup: %w", err)
		}
		if _, err := tx.Exec(ctx, `UPDATE auth_tokens SET used_at=now() WHERE id=$1::uuid`, tokenID); err != nil {
			return fmt.Errorf("store: mark verification token used: %w", err)
		}
		if _, err := tx.Exec(ctx,
			`UPDATE users SET email_verified_at=now() WHERE id=$1::uuid AND email_verified_at IS NULL`,
			userID,
		); err != nil {
			return fmt.Errorf("store: mark email verified: %w", err)
		}
		return insertAudit(ctx, tx, auditRecord{
			ActorUserID: userID, Action: "auth.email_verified",
			ResourceType: "user", ResourceID: userID, CorrelationID: correlationID,
		})
	})
}

// expiresText renders a token lifetime as the human note shown in the email.
func expiresText(ttl time.Duration) string {
	hours := int(ttl.Hours())
	switch {
	case hours >= 48 && hours%24 == 0:
		return fmt.Sprintf("This link expires in %d days.", hours/24)
	case hours >= 24:
		return "This link expires in 1 day."
	case hours >= 2:
		return fmt.Sprintf("This link expires in %d hours.", hours)
	case hours == 1:
		return "This link expires in 1 hour."
	default:
		return fmt.Sprintf("This link expires in %d minutes.", int(ttl.Minutes()))
	}
}
