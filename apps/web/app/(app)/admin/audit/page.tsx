import { serverFetch } from "@/lib/api";
import PageHeader from "@/components/PageHeader";

interface AuditEntry {
  id: number;
  action: string;
  actor_user_id?: string;
  resource_type?: string;
  resource_id?: string;
  created_at: string;
}

export default async function AuditPage() {
  const res = await serverFetch("/v1/audit?limit=100");
  if (res.status === 403) {
    return (
      <div className="page">
        <PageHeader title="Audit log" />
        <p className="muted">Your role does not permit viewing the audit log.</p>
      </div>
    );
  }
  const entries: AuditEntry[] =
    res.status === 200 ? ((await res.json()).entries ?? []) : [];

  return (
    <div className="page">
      <PageHeader
        title="Audit log"
        subtitle="Append-only record of privileged actions in this organization."
      />
      <div className="card" style={{ padding: 0, overflow: "hidden" }}>
        <table className="data">
          <thead>
            <tr>
              <th>When</th>
              <th>Action</th>
              <th>Resource</th>
            </tr>
          </thead>
          <tbody>
            {entries.length === 0 ? (
              <tr>
                <td colSpan={3} className="muted">
                  No entries yet.
                </td>
              </tr>
            ) : (
              entries.map((e) => (
                <tr key={e.id}>
                  <td className="muted">{new Date(e.created_at).toLocaleString()}</td>
                  <td>
                    <span className="badge badge-green">{e.action}</span>
                  </td>
                  <td className="muted mono">
                    {e.resource_type}
                    {e.resource_id ? ` · ${e.resource_id.slice(0, 8)}` : ""}
                  </td>
                </tr>
              ))
            )}
          </tbody>
        </table>
      </div>
    </div>
  );
}
