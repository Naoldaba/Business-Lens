package store_test

import (
	"testing"

	"github.com/business-lens/business-lens/internal/store"
	"github.com/business-lens/business-lens/internal/testdb"
)

func TestOrgSettingsAndLogo(t *testing.T) {
	st, cleanup := testdb.Setup(t)
	defer cleanup()

	a, _ := signup(t, st, "Acme", "admin@acme.test")
	orgID, uid := a.Organization.ID, a.User.ID

	// Update settings.
	got, err := st.UpdateOrganization(ctx(), orgID, uid, store.UpdateOrgSettingsInput{
		Name: "Acme Inc", AccentColor: "#3ddc84", Timezone: "UTC",
		FiscalYearStartMonth: 4, Currency: "USD",
	}, "corr-1")
	if err != nil {
		t.Fatalf("UpdateOrganization: %v", err)
	}
	if got.Name != "Acme Inc" || got.AccentColor != "#3ddc84" || got.FiscalYearStartMonth != 4 || got.Currency != "USD" {
		t.Fatalf("settings not persisted: %+v", got)
	}

	// Read back.
	reloaded, err := st.OrganizationByID(ctx(), orgID, uid)
	if err != nil {
		t.Fatalf("OrganizationByID: %v", err)
	}
	if reloaded.Timezone != "UTC" || reloaded.FiscalYearStartMonth != 4 {
		t.Fatalf("reloaded settings wrong: %+v", reloaded)
	}
	if reloaded.HasLogo() {
		t.Fatalf("new org should have no logo")
	}

	// Logo blob round-trip (no object store in tests => DB blob).
	meta := store.AuditMeta{OrgID: orgID}
	png := []byte{0x89, 0x50, 0x4e, 0x47, 1, 2, 3}
	if err := st.SetOrgLogo(ctx(), orgID, uid, meta, "", png, "image/png"); err != nil {
		t.Fatalf("SetOrgLogo: %v", err)
	}
	data, ct, err := st.OrgLogoBlob(ctx(), orgID, uid)
	if err != nil {
		t.Fatalf("OrgLogoBlob: %v", err)
	}
	if ct != "image/png" || len(data) != len(png) {
		t.Fatalf("logo blob mismatch: ct=%q len=%d", ct, len(data))
	}
	withLogo, _ := st.OrganizationByID(ctx(), orgID, uid)
	if !withLogo.HasLogo() {
		t.Fatalf("org should have a logo after SetOrgLogo")
	}

	// Clear.
	if _, err := st.ClearOrgLogo(ctx(), orgID, uid, meta); err != nil {
		t.Fatalf("ClearOrgLogo: %v", err)
	}
	if _, _, err := st.OrgLogoBlob(ctx(), orgID, uid); err != store.ErrNotFound {
		t.Fatalf("logo blob after clear err = %v, want ErrNotFound", err)
	}

	// Role counts: the signup admin is the only member.
	counts, err := st.MemberRoleCounts(ctx(), orgID, uid)
	if err != nil {
		t.Fatalf("MemberRoleCounts: %v", err)
	}
	if counts["admin"] != 1 {
		t.Fatalf("admin count = %d, want 1 (counts=%v)", counts["admin"], counts)
	}
}
