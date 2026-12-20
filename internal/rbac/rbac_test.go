package rbac

import "testing"

func TestRoleValid(t *testing.T) {
	for _, r := range Roles() {
		if !r.Valid() {
			t.Errorf("role %q should be valid", r)
		}
	}
	if Role("superuser").Valid() {
		t.Error("unknown role reported valid")
	}
}

func TestCanMatrix(t *testing.T) {
	cases := []struct {
		role Role
		perm Permission
		want bool
	}{
		{RoleAdmin, PermOrgManage, true},
		{RoleAdmin, PermMembersManage, true},
		{RoleAdmin, PermAuditRead, true},
		{RoleAnalyst, PermOrgManage, false},
		{RoleAnalyst, PermMembersManage, false},
		{RoleAnalyst, PermMembersRead, true},
		{RoleAnalyst, PermAuditRead, false},
		{RoleAnalyst, PermDataQuery, true},
		{RoleViewer, PermMembersRead, false},
		{RoleViewer, PermOrgManage, false},
		{RoleViewer, PermDataQuery, true},
		{RoleViewer, PermOrgRead, true},
	}
	for _, c := range cases {
		if got := Can(c.role, c.perm); got != c.want {
			t.Errorf("Can(%s, %s) = %v, want %v", c.role, c.perm, got, c.want)
		}
	}
}

func TestDecideABACSelfMembershipRead(t *testing.T) {
	// A viewer cannot list the org's members...
	if Decide(Request{Role: RoleViewer, Permission: PermMembersRead, SubjectUserID: "u1"}) {
		t.Error("viewer should not read arbitrary memberships")
	}
	// ...but may read their own membership record.
	if !Decide(Request{
		Role:                RoleViewer,
		Permission:          PermMembersRead,
		SubjectUserID:       "u1",
		ResourceOwnerUserID: "u1",
	}) {
		t.Error("viewer should be able to read their own membership")
	}
	// A viewer still cannot read someone else's membership.
	if Decide(Request{
		Role:                RoleViewer,
		Permission:          PermMembersRead,
		SubjectUserID:       "u1",
		ResourceOwnerUserID: "u2",
	}) {
		t.Error("viewer should not read another user's membership")
	}
}

func TestDecideNeverGrantsManageViaAttributes(t *testing.T) {
	// The self rule applies only to reads, never to management.
	if Decide(Request{
		Role:                RoleViewer,
		Permission:          PermMembersManage,
		SubjectUserID:       "u1",
		ResourceOwnerUserID: "u1",
	}) {
		t.Error("attribute rule must not grant members.manage")
	}
}

func TestPermissionsForRole(t *testing.T) {
	admin := Permissions(RoleAdmin)
	if len(admin) != len(allPermissions) {
		t.Errorf("admin should hold all %d permissions, got %d", len(allPermissions), len(admin))
	}
	viewer := Permissions(RoleViewer)
	for _, p := range viewer {
		if p == PermMembersManage || p == PermOrgManage || p == PermAuditRead {
			t.Errorf("viewer unexpectedly holds %s", p)
		}
	}
}
