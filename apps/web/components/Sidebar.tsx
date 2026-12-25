"use client";

import Image from "next/image";
import Link from "next/link";
import { usePathname } from "next/navigation";
import Icon, { type IconName } from "@/components/Icon";
import SignOutButton from "@/components/SignOutButton";
import type { Me } from "@/lib/api";

interface NavItem {
  label: string;
  href?: string;
  icon: IconName;
  soon?: boolean;
  count?: number;
}

// Mirrors the Figma navigation (docs/figma): a WORKSPACE section for the product
// surfaces and a GOVERNANCE section for administration. An item without an href
// renders as a disabled placeholder (none currently).
const workspace: NavItem[] = [
  { label: "AI Data Analyst", href: "/analyst", icon: "analyst" },
  { label: "Insights", href: "/insights", icon: "insight" },
  { label: "Forecasts", href: "/forecasts", icon: "forecast" },
  { label: "AI Agents", href: "/agents", icon: "agent" },
  { label: "Actions", href: "/actions", icon: "action" },
  { label: "Dashboards", href: "/dashboards", icon: "dashboard" },
  { label: "Reports", href: "/reports", icon: "report" },
  { label: "Saved Analyses", href: "/analyses", icon: "saved" },
  { label: "Data Sources", href: "/sources", icon: "data" },
  { label: "Metric Catalog", href: "/metrics", icon: "metric" },
];

const governance: NavItem[] = [
  { label: "Members", href: "/admin/members", icon: "members" },
  { label: "Roles", href: "/admin/roles", icon: "roles" },
  { label: "Alerts", href: "/alerts", icon: "alerts" },
  { label: "Governance", href: "/admin/governance", icon: "governance" },
  { label: "Audit Log", href: "/admin/audit", icon: "audit" },
  { label: "Organization", href: "/admin/settings", icon: "org" },
];

function ChevronLeft() {
  return (
    <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden>
      <path d="m15 18-6-6 6-6" />
    </svg>
  );
}

function NavRow({ item, pathname }: { item: NavItem; pathname: string }) {
  const content = (
    <>
      <Icon name={item.icon} />
      <span className="nav-grow">{item.label}</span>
      {item.soon && <span className="soon">soon</span>}
      {item.count !== undefined && <span className="count">{item.count}</span>}
    </>
  );
  if (!item.href) {
    return (
      <span className="nav-item disabled" aria-disabled="true" title={item.label}>
        {content}
      </span>
    );
  }
  const active = pathname === item.href || pathname.startsWith(item.href + "/");
  return (
    <Link href={item.href} className={`nav-item${active ? " active" : ""}`} title={item.label}>
      {content}
    </Link>
  );
}

export default function Sidebar({
  me,
  alertCount = 0,
  insightCount = 0,
  agentCount = 0,
  actionCount = 0,
  onToggle,
}: {
  me: Me;
  alertCount?: number;
  insightCount?: number;
  agentCount?: number;
  actionCount?: number;
  onToggle?: () => void;
}) {
  const pathname = usePathname();
  const orgLogo = me.active_organization?.logo_url
    ? `/api/bff${me.active_organization.logo_url}`
    : "";
  const workspaceNav = workspace.map((item) => {
    if (item.label === "Insights" && insightCount > 0) return { ...item, count: insightCount };
    if (item.label === "AI Agents" && agentCount > 0) return { ...item, count: agentCount };
    if (item.label === "Actions" && actionCount > 0) return { ...item, count: actionCount };
    return item;
  });
  const governanceNav = governance.map((item) =>
    item.label === "Alerts" && alertCount > 0 ? { ...item, count: alertCount } : item,
  );
  return (
    <aside className="sidebar">
      <div className="sidebar-head">
        <Link href="/admin" className="brand" style={{ textDecoration: "none", color: "inherit" }}>
          {orgLogo ? (
            // eslint-disable-next-line @next/next/no-img-element
            <img
              src={orgLogo}
              alt={me.active_organization?.name ?? "Organization"}
              width={34}
              height={34}
              style={{ borderRadius: 8, objectFit: "contain", background: "#fff" }}
            />
          ) : (
            <Image src="/logo.png" alt="Business Lens" width={34} height={34} />
          )}
          <span>
            <span className="brand-name" style={{ display: "block" }}>
              Business Lens
            </span>
            <span className="brand-org">{me.active_organization?.name ?? "No organization"}</span>
          </span>
        </Link>
        <button
          type="button"
          className="sidebar-toggle"
          onClick={onToggle}
          aria-label="Collapse sidebar"
          title="Collapse sidebar"
        >
          <ChevronLeft />
        </button>
      </div>

      <div className="sidebar-scroll">
        <div className="nav-section">Workspace</div>
        <nav className="nav">
          {workspaceNav.map((item) => (
            <NavRow key={item.label} item={item} pathname={pathname} />
          ))}
        </nav>

        <div className="nav-section">Governance</div>
        <nav className="nav">
          {governanceNav.map((item) => (
            <NavRow key={item.label} item={item} pathname={pathname} />
          ))}
        </nav>
      </div>

      <div className="sidebar-footer">
        <span className="badge badge-green">
          <span className="dot" /> Read-only enforced
        </span>
        <SignOutButton />
      </div>
    </aside>
  );
}
