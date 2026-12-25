package store_test

import (
	"errors"
	"testing"
	"time"

	"github.com/business-lens/business-lens/internal/auth"
	"github.com/business-lens/business-lens/internal/email"
	"github.com/business-lens/business-lens/internal/rbac"
	"github.com/business-lens/business-lens/internal/store"
	"github.com/business-lens/business-lens/internal/testdb"
)

// claimOne drains the outbox and asserts exactly one email of the wanted
// template is queued, returning it.
func claimOne(t *testing.T, st *store.Store, wantTemplate string) store.ClaimedEmail {
	t.Helper()
	claimed, err := st.ClaimDueEmails(ctx(), 20)
	if err != nil {
		t.Fatalf("ClaimDueEmails: %v", err)
	}
	var hits []store.ClaimedEmail
	for _, c := range claimed {
		if c.Template == wantTemplate {
			hits = append(hits, c)
		}
	}
	if len(hits) != 1 {
		t.Fatalf("claimed %d %q emails, want 1 (total claimed %d)", len(hits), wantTemplate, len(claimed))
	}
	return hits[0]
}

func TestInvitationEnqueuesEmail(t *testing.T) {
	st, cleanup := testdb.Setup(t)
	defer cleanup()

	res, _ := signup(t, st, "Acme", "admin@acme.test")
	token, hash, _ := auth.NewSessionToken()
	_, err := st.CreateInvitation(ctx(), store.CreateInvitationInput{
		OrgID:       res.Membership.OrganizationID,
		ActorUserID: res.User.ID,
		Email:       "invitee@acme.test",
		Role:        rbac.RoleAnalyst,
		TokenHash:   hash,
		TTL:         7 * 24 * time.Hour,
		InviteLink:  "https://app.test/invite?token=" + token,
	})
	if err != nil {
		t.Fatalf("CreateInvitation: %v", err)
	}

	got := claimOne(t, st, email.TemplateInvitation)
	if got.To != "invitee@acme.test" {
		t.Fatalf("to = %q", got.To)
	}
	if got.Payload.OrgName != "Acme" || got.Payload.Role != string(rbac.RoleAnalyst) {
		t.Fatalf("payload = %+v", got.Payload)
	}
	if got.Payload.Link == "" {
		t.Fatalf("missing link in payload")
	}
	// The queued email must render.
	if _, err := email.Render(got.Template, got.Payload); err != nil {
		t.Fatalf("render: %v", err)
	}
}

func TestPasswordResetFlow(t *testing.T) {
	st, cleanup := testdb.Setup(t)
	defer cleanup()

	signup(t, st, "Acme", "user@acme.test")

	// Unknown email: enumeration-safe ErrNotFound, nothing queued.
	if err := st.CreatePasswordReset(ctx(), "nobody@acme.test", "h", "l", time.Hour, ""); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unknown email err = %v, want ErrNotFound", err)
	}

	token, hash, _ := auth.NewSessionToken()
	if err := st.CreatePasswordReset(ctx(), "user@acme.test", hash,
		"https://app.test/reset-password?token="+token, time.Hour, ""); err != nil {
		t.Fatalf("CreatePasswordReset: %v", err)
	}
	got := claimOne(t, st, email.TemplatePasswordReset)
	if got.To != "user@acme.test" || got.Payload.Link == "" {
		t.Fatalf("reset email = %+v", got)
	}

	newHash, _ := auth.HashPassword("brandnew1234")
	if err := st.ConsumePasswordReset(ctx(), hash, newHash, ""); err != nil {
		t.Fatalf("ConsumePasswordReset: %v", err)
	}
	// Single-use: a second consume must fail.
	if err := st.ConsumePasswordReset(ctx(), hash, newHash, ""); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("reuse err = %v, want ErrNotFound", err)
	}

	// The new password must now authenticate.
	u, err := st.UserByEmail(ctx(), "user@acme.test")
	if err != nil {
		t.Fatalf("UserByEmail: %v", err)
	}
	if ok, _ := auth.VerifyPassword(u.PasswordHash, "brandnew1234"); !ok {
		t.Fatalf("new password does not verify")
	}
}

func TestEmailVerificationFlow(t *testing.T) {
	st, cleanup := testdb.Setup(t)
	defer cleanup()

	res, _ := signup(t, st, "Acme", "verify@acme.test")

	token, hash, _ := auth.NewSessionToken()
	if err := st.CreateEmailVerification(ctx(), res.User.ID, "verify@acme.test", "Test User",
		hash, "https://app.test/verify-email?token="+token, 48*time.Hour, ""); err != nil {
		t.Fatalf("CreateEmailVerification: %v", err)
	}
	got := claimOne(t, st, email.TemplateVerification)
	if got.To != "verify@acme.test" {
		t.Fatalf("verify email to = %q", got.To)
	}

	if err := st.ConsumeEmailVerification(ctx(), hash, ""); err != nil {
		t.Fatalf("ConsumeEmailVerification: %v", err)
	}
	if err := st.ConsumeEmailVerification(ctx(), hash, ""); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("reuse err = %v, want ErrNotFound", err)
	}
}

func TestOutboxClaimLeaseAndMark(t *testing.T) {
	st, cleanup := testdb.Setup(t)
	defer cleanup()

	res, _ := signup(t, st, "Acme", "lease@acme.test")
	token, hash, _ := auth.NewSessionToken()
	if _, err := st.CreateInvitation(ctx(), store.CreateInvitationInput{
		OrgID: res.Membership.OrganizationID, ActorUserID: res.User.ID,
		Email: "x@acme.test", Role: rbac.RoleViewer, TokenHash: hash,
		TTL: time.Hour, InviteLink: "https://app.test/invite?token=" + token,
	}); err != nil {
		t.Fatalf("CreateInvitation: %v", err)
	}

	first := claimOne(t, st, email.TemplateInvitation)
	// A second immediate claim must return nothing: the row is leased.
	again, err := st.ClaimDueEmails(ctx(), 20)
	if err != nil {
		t.Fatalf("second claim: %v", err)
	}
	if len(again) != 0 {
		t.Fatalf("second claim returned %d rows, want 0 (lease not held)", len(again))
	}

	// Marking sent removes it from future claims permanently.
	if err := st.MarkEmailSent(ctx(), first.ID); err != nil {
		t.Fatalf("MarkEmailSent: %v", err)
	}

	// A failure scheduled for the past becomes claimable again.
	res2, _ := signup(t, st, "Beta", "beta@acme.test")
	tk2, h2, _ := auth.NewSessionToken()
	if _, err := st.CreateInvitation(ctx(), store.CreateInvitationInput{
		OrgID: res2.Membership.OrganizationID, ActorUserID: res2.User.ID,
		Email: "y@acme.test", Role: rbac.RoleViewer, TokenHash: h2,
		TTL: time.Hour, InviteLink: "https://app.test/invite?token=" + tk2,
	}); err != nil {
		t.Fatalf("CreateInvitation 2: %v", err)
	}
	c2 := claimOne(t, st, email.TemplateInvitation)
	past := time.Now().Add(-time.Minute)
	if err := st.MarkEmailFailed(ctx(), c2.ID, "boom", &past); err != nil {
		t.Fatalf("MarkEmailFailed: %v", err)
	}
	retry := claimOne(t, st, email.TemplateInvitation)
	if retry.ID != c2.ID {
		t.Fatalf("retry claimed %s, want %s", retry.ID, c2.ID)
	}
	if retry.Attempts != 2 {
		t.Fatalf("attempts = %d, want 2", retry.Attempts)
	}
	// Permanent failure (nil next) removes it from claims.
	if err := st.MarkEmailFailed(ctx(), retry.ID, "dead", nil); err != nil {
		t.Fatalf("MarkEmailFailed permanent: %v", err)
	}
	final, err := st.ClaimDueEmails(ctx(), 20)
	if err != nil {
		t.Fatalf("final claim: %v", err)
	}
	if len(final) != 0 {
		t.Fatalf("final claim returned %d, want 0", len(final))
	}
}
