package store_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/business-lens/business-lens/internal/auth"
	"github.com/business-lens/business-lens/internal/rbac"
	"github.com/business-lens/business-lens/internal/store"
	"github.com/business-lens/business-lens/internal/testdb"
)

func ctx() context.Context { return context.Background() }

// signup is a test helper that creates an org + admin and returns the result
// plus the plaintext session token.
func signup(t *testing.T, st *store.Store, orgName, email string) (store.SignupResult, string) {
	t.Helper()
	token, hash, err := auth.NewSessionToken()
	if err != nil {
		t.Fatalf("token: %v", err)
	}
	ph, err := auth.HashPassword("password1234")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	res, err := st.Signup(ctx(), store.SignupInput{
		OrgName:          orgName,
		OrgSlug:          orgName + "-" + email,
		Email:            email,
		Name:             "Test User",
		PasswordHash:     ph,
		SessionTokenHash: hash,
		SessionTTL:       time.Hour,
	})
	if err != nil {
		t.Fatalf("signup: %v", err)
	}
	return res, token
}

func TestSignupAndSessionResolve(t *testing.T) {
	st, cleanup := testdb.Setup(t)
	defer cleanup()

	res, token := signup(t, st, "Acme", "admin@acme.test")
	if res.Membership.Role != rbac.RoleAdmin {
		t.Fatalf("first user role = %q, want admin", res.Membership.Role)
	}

	sc, err := st.SessionByToken(ctx(), auth.HashToken(token))
	if err != nil {
		t.Fatalf("SessionByToken: %v", err)
	}
	if sc.User.Email != "admin@acme.test" {
		t.Errorf("session user email = %q", sc.User.Email)
	}
	if sc.Membership == nil || sc.Membership.Role != rbac.RoleAdmin {
		t.Errorf("session membership not admin: %+v", sc.Membership)
	}
	if sc.Session.OrganizationID != res.Organization.ID {
		t.Errorf("session org = %q, want %q", sc.Session.OrganizationID, res.Organization.ID)
	}
}

func TestSignupConflict(t *testing.T) {
	st, cleanup := testdb.Setup(t)
	defer cleanup()

	signup(t, st, "Acme", "dup@acme.test")
	token, hash, _ := auth.NewSessionToken()
	ph, _ := auth.HashPassword("password1234")
	_, err := st.Signup(ctx(), store.SignupInput{
		OrgName: "Other", OrgSlug: "other-dup", Email: "dup@acme.test",
		PasswordHash: ph, SessionTokenHash: hash, SessionTTL: time.Hour,
	})
	_ = token
	if !errors.Is(err, store.ErrConflict) {
		t.Fatalf("duplicate email: got %v, want ErrConflict", err)
	}
}

// TestTenantIsolation proves one tenant cannot read another's members or audit,
// enforced at the query layer and by RLS.
func TestTenantIsolation(t *testing.T) {
	st, cleanup := testdb.Setup(t)
	defer cleanup()

	a, _ := signup(t, st, "Acme", "admin@acme.test")
	b, _ := signup(t, st, "Beta", "admin@beta.test")

	// Acme's admin lists Acme members: exactly one (themselves).
	aMembers, err := st.ListMembers(ctx(), a.Organization.ID, a.User.ID)
	if err != nil {
		t.Fatalf("list acme members: %v", err)
	}
	if len(aMembers) != 1 || aMembers[0].Email != "admin@acme.test" {
		t.Fatalf("acme members = %+v, want only admin@acme.test", aMembers)
	}

	// Acme's admin must not see Beta's members even if they pass Beta's org id:
	// RLS requires acting-user membership in that org, so the result is empty.
	leak, err := st.ListMembers(ctx(), b.Organization.ID, a.User.ID)
	if err != nil {
		t.Fatalf("cross-tenant list: %v", err)
	}
	if len(leak) != 0 {
		t.Fatalf("cross-tenant member leak: %+v", leak)
	}

	// Audit is likewise isolated: Acme's admin cannot read Beta's audit log.
	bAudit, err := st.ListAudit(ctx(), b.Organization.ID, a.User.ID, 100)
	if err != nil {
		t.Fatalf("cross-tenant audit: %v", err)
	}
	if len(bAudit) != 0 {
		t.Fatalf("cross-tenant audit leak: %+v", bAudit)
	}
}

func TestAuditWrittenForSignupAndUpdate(t *testing.T) {
	st, cleanup := testdb.Setup(t)
	defer cleanup()

	a, _ := signup(t, st, "Acme", "admin@acme.test")
	if _, err := st.UpdateOrganization(ctx(), a.Organization.ID, a.User.ID,
		store.UpdateOrgSettingsInput{Name: "Acme Inc", FiscalYearStartMonth: 1}, "corr-1"); err != nil {
		t.Fatalf("update org: %v", err)
	}

	entries, err := st.ListAudit(ctx(), a.Organization.ID, a.User.ID, 100)
	if err != nil {
		t.Fatalf("list audit: %v", err)
	}
	actions := map[string]bool{}
	for _, e := range entries {
		actions[e.Action] = true
	}
	for _, want := range []string{"auth.signup", "org.updated"} {
		if !actions[want] {
			t.Errorf("missing audit action %q; got %v", want, actions)
		}
	}
}

func TestRoleChangeReflectedInSession(t *testing.T) {
	st, cleanup := testdb.Setup(t)
	defer cleanup()

	admin, _ := signup(t, st, "Acme", "admin@acme.test")

	// Invite and accept a viewer.
	viewerToken := inviteAndAccept(t, st, admin, "viewer@acme.test", rbac.RoleViewer)

	sc, err := st.SessionByToken(ctx(), auth.HashToken(viewerToken))
	if err != nil {
		t.Fatalf("viewer session: %v", err)
	}
	if sc.Membership.Role != rbac.RoleViewer {
		t.Fatalf("role = %q, want viewer", sc.Membership.Role)
	}

	// Admin promotes the viewer to analyst.
	if _, err := st.UpdateMemberRole(ctx(), admin.Organization.ID, admin.User.ID,
		sc.User.ID, rbac.RoleAnalyst, "corr"); err != nil {
		t.Fatalf("update role: %v", err)
	}

	// The same session now resolves to the new role (re-read from the DB).
	sc2, err := st.SessionByToken(ctx(), auth.HashToken(viewerToken))
	if err != nil {
		t.Fatalf("viewer session after change: %v", err)
	}
	if sc2.Membership.Role != rbac.RoleAnalyst {
		t.Fatalf("role after change = %q, want analyst", sc2.Membership.Role)
	}
}

func TestLastAdminGuard(t *testing.T) {
	st, cleanup := testdb.Setup(t)
	defer cleanup()

	admin, _ := signup(t, st, "Acme", "admin@acme.test")

	// Demoting the only admin is refused.
	_, err := st.UpdateMemberRole(ctx(), admin.Organization.ID, admin.User.ID,
		admin.User.ID, rbac.RoleViewer, "corr")
	if !errors.Is(err, store.ErrLastAdmin) {
		t.Fatalf("demote last admin: got %v, want ErrLastAdmin", err)
	}
	// Removing the only admin is refused.
	err = st.RemoveMember(ctx(), admin.Organization.ID, admin.User.ID, admin.User.ID, "corr")
	if !errors.Is(err, store.ErrLastAdmin) {
		t.Fatalf("remove last admin: got %v, want ErrLastAdmin", err)
	}
}

func TestRemovedMemberLosesAccess(t *testing.T) {
	st, cleanup := testdb.Setup(t)
	defer cleanup()

	admin, _ := signup(t, st, "Acme", "admin@acme.test")
	viewerToken := inviteAndAccept(t, st, admin, "viewer@acme.test", rbac.RoleViewer)
	sc, _ := st.SessionByToken(ctx(), auth.HashToken(viewerToken))

	if err := st.RemoveMember(ctx(), admin.Organization.ID, admin.User.ID, sc.User.ID, "corr"); err != nil {
		t.Fatalf("remove member: %v", err)
	}

	// The removed member's session is revoked, so it no longer resolves.
	if _, err := st.SessionByToken(ctx(), auth.HashToken(viewerToken)); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("removed member session: got %v, want ErrNotFound", err)
	}
}

func TestInvitationExpiryAndRevoke(t *testing.T) {
	st, cleanup := testdb.Setup(t)
	defer cleanup()

	admin, _ := signup(t, st, "Acme", "admin@acme.test")
	tok, hash, _ := auth.NewSessionToken()
	inv, err := st.CreateInvitation(ctx(), store.CreateInvitationInput{
		OrgID: admin.Organization.ID, ActorUserID: admin.User.ID,
		Email: "pending@acme.test", Role: rbac.RoleAnalyst, TokenHash: hash, TTL: time.Hour,
	})
	if err != nil {
		t.Fatalf("create invitation: %v", err)
	}
	got, err := st.InvitationByTokenHash(ctx(), auth.HashToken(tok))
	if err != nil || got.ID != inv.ID {
		t.Fatalf("lookup invitation: %v / %q", err, got.ID)
	}
	if err := st.RevokeInvitation(ctx(), admin.Organization.ID, admin.User.ID, inv.ID, "corr"); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	// Revoking a second time reports not found.
	if err := st.RevokeInvitation(ctx(), admin.Organization.ID, admin.User.ID, inv.ID, "corr"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("double revoke: got %v, want ErrNotFound", err)
	}
}

// TestAuditAppendOnly verifies the database rejects updates and deletes of the
// audit log regardless of the application layer.
func TestAuditAppendOnly(t *testing.T) {
	st, cleanup := testdb.Setup(t)
	defer cleanup()
	signup(t, st, "Acme", "admin@acme.test")

	dsn := os.Getenv("TEST_DATABASE_URL")
	conn, err := pgx.Connect(ctx(), dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer conn.Close(ctx())

	if _, err := conn.Exec(ctx(), `UPDATE audit_log SET action = 'tampered'`); err == nil {
		t.Error("UPDATE on audit_log should be rejected")
	}
	if _, err := conn.Exec(ctx(), `DELETE FROM audit_log`); err == nil {
		t.Error("DELETE on audit_log should be rejected")
	}
}

// inviteAndAccept invites a brand-new user and accepts, returning the new
// user's session token.
func inviteAndAccept(t *testing.T, st *store.Store, admin store.SignupResult, email string, role rbac.Role) string {
	t.Helper()
	_, inviteHash, _ := auth.NewSessionToken()
	inv, err := st.CreateInvitation(ctx(), store.CreateInvitationInput{
		OrgID: admin.Organization.ID, ActorUserID: admin.User.ID,
		Email: email, Role: role, TokenHash: inviteHash, TTL: time.Hour,
	})
	if err != nil {
		t.Fatalf("create invitation: %v", err)
	}
	sessTok, sessHash, _ := auth.NewSessionToken()
	ph, _ := auth.HashPassword("password1234")
	if _, err := st.AcceptInvitation(ctx(), store.AcceptInvitationInput{
		InvitationID: inv.ID, OrgID: admin.Organization.ID, Role: role, Email: email,
		NewUserPasswordHash: ph, Name: "Invited", SessionTokenHash: sessHash, SessionTTL: time.Hour,
	}); err != nil {
		t.Fatalf("accept invitation: %v", err)
	}
	return sessTok
}
