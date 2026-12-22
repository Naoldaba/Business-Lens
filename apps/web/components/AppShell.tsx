import Sidebar from "@/components/Sidebar";
import { serverFetch, type Me } from "@/lib/api";

/**
 * AppShell is the signed-in application frame from the Figma mockups
 * (docs/figma): a persistent left sidebar, a top context bar carrying the
 * read-only data-posture pill, and the page body. Both the admin area and the
 * workspace surfaces (Data Sources, analyst, dashboards, alerts) render inside it
 * so the product reads as one system.
 */
export default async function AppShell({
  me,
  children,
}: {
  me: Me;
  children: React.ReactNode;
}) {
  // Open-breach count for the sidebar Alerts badge (Phase 8) and open-insight
  // count for the Insights badge (Phase 9). Best-effort: a missing permission or
  // an unreachable API simply shows no badge.
  let alertCount = 0;
  let insightCount = 0;
  let agentCount = 0;
  let actionCount = 0;
  try {
    const [ares, ires, apres, actres] = await Promise.all([
      serverFetch("/v1/alerts/events?limit=1"),
      serverFetch("/v1/insights?status=open&limit=1"),
      serverFetch("/v1/agents/approvals?status=pending&limit=1"),
      serverFetch("/v1/actions?status=pending&limit=1"),
    ]);
    if (ares.status === 200) {
      const data = (await ares.json()) as { unacknowledged?: number };
      alertCount = data.unacknowledged ?? 0;
    }
    if (ires.status === 200) {
      const data = (await ires.json()) as { open?: number };
      insightCount = data.open ?? 0;
    }
    if (apres.status === 200) {
      const data = (await apres.json()) as { pending?: number };
      agentCount = data.pending ?? 0;
    }
    if (actres.status === 200) {
      const data = (await actres.json()) as { pending?: number };
      actionCount = data.pending ?? 0;
    }
  } catch {
    // ignore
  }

  return (
    <div className="shell">
      <Sidebar
        me={me}
        alertCount={alertCount}
        insightCount={insightCount}
        agentCount={agentCount}
        actionCount={actionCount}
      />
      <div className="content">
        <div className="topbar">
          {/* Governed data posture — echoes the read-only source pill in the
              Figma mockups. */}
          <span className="badge badge-green">
            <span className="dot" />
            {me.active_organization?.slug ?? "no-org"}
          </span>
        </div>
        {children}
      </div>
    </div>
  );
}
