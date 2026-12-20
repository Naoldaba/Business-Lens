import { serverFetch } from "@/lib/api";
import PageHeader from "@/components/PageHeader";

interface RoleDef {
  role: string;
  permissions: string[];
}

export default async function RolesPage() {
  const res = await serverFetch("/v1/roles");
  const roles: RoleDef[] =
    res.status === 200 ? ((await res.json()).roles ?? []) : [];

  return (
    <div className="page">
      <PageHeader
        title="Roles & permissions"
        subtitle="The governed role matrix enforced by the backend. A member's role is set on the Members page."
      />
      <div style={{ display: "flex", flexDirection: "column", gap: 16 }}>
        {roles.map((r) => (
          <div key={r.role} className="card">
            <h2 style={{ marginTop: 0, fontSize: 16, textTransform: "capitalize" }}>{r.role}</h2>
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
