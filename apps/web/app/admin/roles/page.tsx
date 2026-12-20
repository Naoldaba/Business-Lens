import { serverFetch } from "@/lib/api";

interface RoleDef {
  role: string;
  permissions: string[];
}

export default async function RolesPage() {
  const res = await serverFetch("/v1/roles");
  const roles: RoleDef[] =
    res.status === 200 ? ((await res.json()).roles ?? []) : [];

  return (
    <div>
      <h1 style={{ marginTop: 0 }}>Roles & permissions</h1>
      <p className="muted">
        Roles and their permissions are defined in the backend&rsquo;s governed
        matrix. They are shown here for reference; a member&rsquo;s role is set on
        the Members page.
      </p>
      <div style={{ display: "flex", flexDirection: "column", gap: 16, marginTop: 16 }}>
        {roles.map((r) => (
          <div key={r.role} className="card">
            <h2 style={{ marginTop: 0, fontSize: 18, textTransform: "capitalize" }}>{r.role}</h2>
            <div style={{ display: "flex", flexWrap: "wrap", gap: 6 }}>
              {r.permissions.map((p) => (
                <span key={p} className="badge">
                  {p}
                </span>
              ))}
            </div>
          </div>
        ))}
      </div>
    </div>
  );
}
