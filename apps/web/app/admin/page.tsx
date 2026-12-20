import { getSession } from "@/lib/auth";
import PageHeader from "@/components/PageHeader";

export default async function AdminOverview() {
  const { me } = await getSession();

  return (
    <div className="page">
      <PageHeader
        title={`Welcome${me?.user.name ? `, ${me.user.name}` : ""}`}
        subtitle="Phase 1 administration: organizations, members, roles, and the append-only audit log. The analyst, dashboards, and data connectivity arrive in later phases."
      />

      <div className="kpi-row">
        <div className="kpi">
          <div className="kpi-top">
            <span className="kpi-label">Organization</span>
            <span className="badge">{me?.active_organization?.slug ?? "—"}</span>
          </div>
          <div className="kpi-value" style={{ fontSize: 22 }}>
            {me?.active_organization?.name ?? "—"}
          </div>
          <div className="kpi-sub">Your active tenant</div>
        </div>

        <div className="kpi">
          <div className="kpi-top">
            <span className="kpi-label">Your role</span>
          </div>
          <div className="kpi-value" style={{ textTransform: "capitalize" }}>
            {me?.role ?? "—"}
          </div>
          <div className="kpi-sub">{me?.permissions.length ?? 0} permissions granted</div>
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
          <div className="kpi-sub">Writes require approval (later phases)</div>
        </div>
      </div>

      <div className="card" style={{ marginTop: 24 }}>
        <h2 style={{ marginTop: 0, fontSize: 16 }}>Your permissions</h2>
        <div style={{ display: "flex", flexWrap: "wrap", gap: 6 }}>
          {me?.permissions.length ? (
            me.permissions.map((p) => (
              <span key={p} className="badge">
                {p}
              </span>
            ))
          ) : (
            <span className="muted">none</span>
          )}
        </div>
      </div>
    </div>
  );
}
