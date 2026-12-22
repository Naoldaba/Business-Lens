// Package rbac defines Business Lens roles and the permissions each role
// grants, and decides access requests. It is the single source of truth for
// authorization in the Go plane (docs/implementation_plan.md Phase 1; spec
// §4). Permissions are defined in code (not the database) so the matrix is
// versioned and reviewable; the database stores only which role a membership
// holds.
//
// The model is role-based (RBAC) with an attribute hook (ABAC): Decide takes a
// Request carrying subject and resource attributes, so attribute rules — such
// as "a member may always read their own membership" — layer on top of the
// role matrix without changing call sites.
package rbac

// Role is a membership role within an organization.
type Role string

const (
	RoleAdmin   Role = "admin"
	RoleAnalyst Role = "analyst"
	RoleViewer  Role = "viewer"
)

// Valid reports whether r is a known role.
func (r Role) Valid() bool {
	switch r {
	case RoleAdmin, RoleAnalyst, RoleViewer:
		return true
	default:
		return false
	}
}

// Roles lists every role, most privileged first.
func Roles() []Role { return []Role{RoleAdmin, RoleAnalyst, RoleViewer} }

// Permission is a named capability checked before a privileged action.
type Permission string

const (
	// Organization settings.
	PermOrgRead   Permission = "org.read"
	PermOrgManage Permission = "org.manage"

	// Membership administration.
	PermMembersRead   Permission = "members.read"
	PermMembersManage Permission = "members.manage"

	// Audit log.
	PermAuditRead Permission = "audit.read"

	// Data sources (Phase 2): connecting/importing sources and browsing the
	// discovered catalog.
	PermSourcesRead   Permission = "sources.read"
	PermSourcesManage Permission = "sources.manage"

	// Data access (used from Phase 2 onward; defined here so the matrix is
	// complete and roles are meaningful immediately).
	PermDataQuery     Permission = "data.query"
	PermMetricsRead   Permission = "metrics.read"
	PermMetricsManage Permission = "metrics.manage"

	// Dashboards (Phase 7): viewing shared boards and building/sharing them.
	PermDashboardsRead   Permission = "dashboards.read"
	PermDashboardsManage Permission = "dashboards.manage"

	// Alerts & summaries (Phase 8): the alerts inbox and KPI subscriptions, and
	// the AI weekly business summary.
	PermAlertsRead   Permission = "alerts.read"
	PermAlertsManage Permission = "alerts.manage"

	// Automated insights (Phase 9): viewing detected signals, and triaging them
	// / managing governed targets and anomaly subscriptions.
	PermInsightsRead   Permission = "insights.read"
	PermInsightsManage Permission = "insights.manage"

	// Reports Center (Phase 10): viewing generated reports, and authoring report
	// definitions / running them.
	PermReportsRead   Permission = "reports.read"
	PermReportsManage Permission = "reports.manage"
)

// grants maps each role to the permissions it holds. Higher roles are not
// implicitly supersets; every grant is listed explicitly so the matrix is easy
// to audit.
var grants = map[Role]map[Permission]bool{
	RoleAdmin: {
		PermOrgRead:          true,
		PermOrgManage:        true,
		PermMembersRead:      true,
		PermMembersManage:    true,
		PermAuditRead:        true,
		PermSourcesRead:      true,
		PermSourcesManage:    true,
		PermDataQuery:        true,
		PermMetricsRead:      true,
		PermMetricsManage:    true,
		PermDashboardsRead:   true,
		PermDashboardsManage: true,
		PermAlertsRead:       true,
		PermAlertsManage:     true,
		PermInsightsRead:     true,
		PermInsightsManage:   true,
		PermReportsRead:      true,
		PermReportsManage:    true,
	},
	RoleAnalyst: {
		PermOrgRead:     true,
		PermMembersRead: true,
		PermSourcesRead: true,
		// Analysts connect sources and import files to analyze; read-only
		// enforcement and audit make this safe (spec §4).
		PermSourcesManage: true,
		PermDataQuery:     true,
		PermMetricsRead:   true,
		// Analysts propose metric definitions; governance (publishing) is
		// admin-gated in the semantic layer (Phase 3).
		PermMetricsManage: true,
		// Analysts build dashboards and subscribe to KPI alerts for the org.
		PermDashboardsRead:   true,
		PermDashboardsManage: true,
		PermAlertsRead:       true,
		PermAlertsManage:     true,
		// Analysts triage insights, set governed targets, and author reports.
		PermInsightsRead:   true,
		PermInsightsManage: true,
		PermReportsRead:    true,
		PermReportsManage:  true,
	},
	RoleViewer: {
		PermOrgRead:     true,
		PermSourcesRead: true,
		PermDataQuery:   true,
		PermMetricsRead: true,
		// Viewers consume shared dashboards and the alerts inbox, but do not
		// build boards or change subscriptions.
		PermDashboardsRead: true,
		PermAlertsRead:     true,
		// Viewers see detected insights and generated reports, read-only.
		PermInsightsRead: true,
		PermReportsRead:  true,
	},
}

// Can reports whether role holds permission by the role matrix alone, ignoring
// attribute rules. Prefer Decide for request-time checks.
func Can(role Role, perm Permission) bool {
	return grants[role][perm]
}

// Permissions returns the sorted-by-definition set of permissions a role holds.
// Useful for exposing a role's capabilities to the UI.
func Permissions(role Role) []Permission {
	var out []Permission
	for _, p := range allPermissions {
		if grants[role][p] {
			out = append(out, p)
		}
	}
	return out
}

var allPermissions = []Permission{
	PermOrgRead, PermOrgManage,
	PermMembersRead, PermMembersManage,
	PermAuditRead,
	PermSourcesRead, PermSourcesManage,
	PermDataQuery, PermMetricsRead, PermMetricsManage,
	PermDashboardsRead, PermDashboardsManage,
	PermAlertsRead, PermAlertsManage,
	PermInsightsRead, PermInsightsManage,
	PermReportsRead, PermReportsManage,
}

// Request is an access-control question: may the subject perform Permission on
// the resource? Attribute fields enable ABAC rules on top of the role matrix.
type Request struct {
	Role       Role
	Permission Permission

	// SubjectUserID is the authenticated user making the request.
	SubjectUserID string
	// ResourceOwnerUserID, when set, is the user a resource belongs to (e.g.
	// the target of a membership read). Empty when not applicable.
	ResourceOwnerUserID string
}

// Decide evaluates an access request: the role matrix first, then attribute
// rules that can grant (but never silently broaden beyond an explicit rule)
// access the matrix alone would deny.
func Decide(req Request) bool {
	if Can(req.Role, req.Permission) {
		return true
	}

	// ABAC rule: a member may always read their own membership record, even
	// without the members.read permission. This lets a viewer see their own
	// role without being able to list the whole org.
	if req.Permission == PermMembersRead &&
		req.SubjectUserID != "" &&
		req.SubjectUserID == req.ResourceOwnerUserID {
		return true
	}

	return false
}
