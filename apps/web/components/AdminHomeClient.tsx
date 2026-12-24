"use client";

import { useMemo, useState } from "react";
import Link from "next/link";
import Icon, { type IconName } from "@/components/Icon";
import type { Me } from "@/lib/api";

// Permission catalog grouped the way the Figma admin home presents it. Each group
// belongs to one filter category (gov / data / ai). Only the permissions a user
// actually holds are rendered, so the page is role-accurate.
type Cat = "gov" | "data" | "ai";

interface Group {
  key: string;
  title: string;
  icon: IconName;
  cat: Cat;
  perms: string[];
}

const GROUPS: Group[] = [
  {
    key: "gov",
    title: "Organization & Governance",
    icon: "org",
    cat: "gov",
    perms: ["org.read", "org.manage", "members.read", "members.manage", "audit.read", "governance.read", "governance.manage"],
  },
  {
    key: "data",
    title: "Data Sources & Metrics",
    icon: "data",
    cat: "data",
    perms: ["sources.read", "sources.manage", "data.query", "metrics.read", "metrics.manage"],
  },
  {
    key: "dash",
    title: "Dashboards, Reports & Alerts",
    icon: "dashboard",
    cat: "data",
    perms: ["dashboards.read", "dashboards.manage", "alerts.read", "alerts.manage", "reports.read", "reports.manage"],
  },
  {
    key: "ai",
    title: "AI Intelligence, Agents & Actions",
    icon: "agent",
    cat: "ai",
    perms: [
      "insights.read", "insights.manage", "forecasts.read", "forecasts.manage",
      "agents.read", "agents.manage", "agents.approve",
      "actions.read", "actions.manage", "actions.approve",
    ],
  },
];

const TABS: { key: "all" | Cat; label: string }[] = [
  { key: "all", label: "All" },
  { key: "gov", label: "Governance" },
  { key: "data", label: "Data & BI" },
  { key: "ai", label: "AI & Actions" },
];

function permKind(p: string): "read" | "manage" | "approve" {
  if (p.endsWith(".manage")) return "manage";
  if (p.endsWith(".approve")) return "approve";
  return "read";
}

export default function AdminHomeClient({ me }: { me: Me }) {
  const [tab, setTab] = useState<"all" | Cat>("all");
  const [filter, setFilter] = useState("");

  const granted = useMemo(() => new Set(me.permissions), [me.permissions]);

  // Granted permissions per group, used for counts and rendering.
  const grantedByGroup = useMemo(
    () => GROUPS.map((g) => ({ ...g, held: g.perms.filter((p) => granted.has(p)) })),
    [granted],
  );

  const totalGranted = grantedByGroup.reduce((n, g) => n + g.held.length, 0);
  const catCount = (c: "all" | Cat) =>
    grantedByGroup.filter((g) => c === "all" || g.cat === c).reduce((n, g) => n + g.held.length, 0);

  const needle = filter.trim().toLowerCase();
  const visibleGroups = grantedByGroup
    .filter((g) => tab === "all" || g.cat === tab)
    .map((g) => ({ ...g, held: needle ? g.held.filter((p) => p.includes(needle)) : g.held }))
    .filter((g) => g.held.length > 0);

  const roleScope = me.role === "admin" ? "Full scope" : `${totalGranted} scopes`;

  return (
    <div className="admin-home">
      {/* --- Welcome hero --- */}
      <div className="card admin-hero">
        <div className="admin-hero-body">
          <div className="hero-eyebrow">
            <span className="badge badge-green">
              <span className="dot" /> Governance
            </span>
            <span className="mono muted">Tenant ID: {me.active_organization?.slug ?? "—"}</span>
          </div>
          <h1 className="admin-welcome">
            Welcome{me.user.name ? `, ${me.user.name}` : ""}
          </h1>
          <p className="muted admin-welcome-sub">
            Manage your organization, members, and roles, and review the
            append-only audit log of every query, export, and privileged action.
          </p>
        </div>
        <Link href="/admin/members" className="btn btn-primary admin-invite">
          <Icon name="members" /> Invite member
        </Link>
      </div>

      {/* --- KPI tiles --- */}
      <div className="kpi-row">
        <div className="kpi">
          <div className="kpi-top">
            <span className="kpi-label">Organization</span>
            <span className="badge">{me.active_organization?.slug ?? "—"}</span>
          </div>
          <div className="kpi-value" style={{ fontSize: 22 }}>
            {me.active_organization?.name ?? "—"}
          </div>
          <div className="kpi-sub">Your active tenant</div>
        </div>

        <div className="kpi">
          <div className="kpi-top">
            <span className="kpi-label">Your role</span>
            <span className="badge badge-amber">{roleScope}</span>
          </div>
          <div className="kpi-value" style={{ textTransform: "capitalize" }}>
            {me.role ?? "—"}
          </div>
          <div className="kpi-sub">{totalGranted} permissions granted</div>
        </div>

        <div className="kpi">
          <div className="kpi-top">
            <span className="kpi-label">Data access</span>
            <span className="badge badge-green">
              <span className="dot" /> read-only
            </span>
          </div>
          <div className="kpi-value" style={{ fontSize: 22 }}>
            Enforced
          </div>
          <div className="kpi-sub">Writes require explicit approval</div>
        </div>
      </div>

      {/* --- Permissions --- */}
      <div className="card perm-card">
        <div className="perm-head">
          <div className="perm-head-title">
            <h2 className="card-title">Your permissions</h2>
            <span className="badge">{totalGranted}</span>
          </div>
          <div className="perm-controls">
            <div className="perm-tabs">
              {TABS.map((t) => (
                <button
                  key={t.key}
                  type="button"
                  className={`perm-tab${tab === t.key ? " active" : ""}`}
                  onClick={() => setTab(t.key)}
                >
                  {t.label} ({catCount(t.key)})
                </button>
              ))}
            </div>
            <input
              className="input perm-filter"
              placeholder="Filter scopes…"
              value={filter}
              onChange={(e) => setFilter(e.target.value)}
              aria-label="Filter scopes"
            />
          </div>
        </div>

        {visibleGroups.length === 0 ? (
          <p className="muted">No matching scopes.</p>
        ) : (
          <div className="perm-groups">
            {visibleGroups.map((g) => (
              <div key={g.key} className="perm-panel">
                <div className="perm-panel-head">
                  <span className="perm-panel-title">
                    <Icon name={g.icon} /> {g.title}
                  </span>
                  <span className="perm-scope-count">{g.held.length} scopes</span>
                </div>
                <div className="perm-chips">
                  {g.held.map((p) => (
                    <span key={p} className={`perm-chip perm-${permKind(p)}`}>
                      {p}
                    </span>
                  ))}
                </div>
              </div>
            ))}
          </div>
        )}

        <div className="perm-legend">
          <span className="legend-item">
            <span className="legend-dot perm-read" /> Read &amp; query
          </span>
          <span className="legend-item">
            <span className="legend-dot perm-manage" /> Manage &amp; configure
          </span>
          <span className="legend-item">
            <span className="legend-dot perm-approve" /> Approval gate
          </span>
        </div>
      </div>

      {/* --- Quick links --- */}
      <div className="admin-links">
        <LinkCard
          icon="members"
          title="Members & Invites"
          desc={`Provision teammates into ${me.active_organization?.name ?? "your organization"} and assign workspace roles.`}
          href="/admin/members"
          cta="Manage members"
        />
        <LinkCard
          icon="roles"
          title="Roles & RBAC Policies"
          desc="Review permission boundaries across Admin, Analyst, and Viewer roles."
          href="/admin/roles"
          cta="Inspect roles"
        />
        <LinkCard
          icon="audit"
          title="Append-Only Audit Log"
          desc="Track organization changes, role assignments, and authentication events."
          href="/admin/audit"
          cta="Open audit log"
        />
      </div>
    </div>
  );
}

function LinkCard({
  icon,
  title,
  desc,
  href,
  cta,
}: {
  icon: IconName;
  title: string;
  desc: string;
  href: string;
  cta: string;
}) {
  return (
    <Link href={href} className="card link-card">
      <span className="link-card-title">
        <Icon name={icon} /> {title}
      </span>
      <p className="link-card-desc">{desc}</p>
      <span className="link-card-cta">{cta} →</span>
    </Link>
  );
}
