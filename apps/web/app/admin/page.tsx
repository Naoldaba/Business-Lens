import { getSession } from "@/lib/auth";

export default async function AdminOverview() {
  const { me } = await getSession();

  return (
    <div>
      <h1 style={{ marginTop: 0 }}>Welcome{me?.user.name ? `, ${me.user.name}` : ""}</h1>
      <p className="muted">
        This is the Phase 1 administration area: organizations, members, roles,
        and the audit log. Data connectivity, the semantic layer, and the AI
        analyst arrive in later phases.
      </p>

      <div className="card" style={{ marginTop: 24 }}>
        <h2 style={{ marginTop: 0, fontSize: 18 }}>Your access</h2>
        <p className="muted" style={{ marginBottom: 8 }}>
          Active organization: <strong>{me?.active_organization?.name ?? "—"}</strong>{" "}
          {me?.role && <span className="badge">{me.role}</span>}
        </p>
        <p className="muted" style={{ marginBottom: 0 }}>
          Permissions:{" "}
          {me?.permissions.length
            ? me.permissions.map((p) => (
                <span key={p} className="badge" style={{ marginRight: 6 }}>
                  {p}
                </span>
              ))
            : "none"}
        </p>
      </div>
    </div>
  );
}
