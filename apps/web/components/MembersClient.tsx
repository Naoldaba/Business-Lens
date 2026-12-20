"use client";

import { useState } from "react";
import { useRouter } from "next/navigation";
import { api } from "@/lib/client";
import PageHeader from "@/components/PageHeader";
import type { Role } from "@/lib/api";

export interface Member {
  user_id: string;
  email: string;
  name: string;
  role: Role;
}

export interface Invitation {
  id: string;
  email: string;
  role: Role;
  status: string;
  created_at: string;
  expires_at: string;
}

const roles: Role[] = ["admin", "analyst", "viewer"];

export default function MembersClient({
  members,
  invitations,
  canManage,
  currentUserId,
}: {
  members: Member[];
  invitations: Invitation[];
  canManage: boolean;
  currentUserId: string;
}) {
  const router = useRouter();
  const [error, setError] = useState<string | null>(null);

  // Invite form.
  const [inviteEmail, setInviteEmail] = useState("");
  const [inviteRole, setInviteRole] = useState<Role>("viewer");
  const [inviteLink, setInviteLink] = useState<string | null>(null);

  async function changeRole(userId: string, role: Role) {
    setError(null);
    const { ok, error } = await api(`/v1/members/${userId}`, {
      method: "PATCH",
      body: JSON.stringify({ role }),
    });
    if (ok) router.refresh();
    else setError(error);
  }

  async function removeMember(userId: string) {
    setError(null);
    const { ok, error } = await api(`/v1/members/${userId}`, { method: "DELETE" });
    if (ok) router.refresh();
    else setError(error);
  }

  async function invite(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    setInviteLink(null);
    const { ok, data, error } = await api<{ token: string }>("/v1/invitations", {
      method: "POST",
      body: JSON.stringify({ email: inviteEmail, role: inviteRole }),
    });
    if (ok && data) {
      const url = `${window.location.origin}/invite?token=${encodeURIComponent(data.token)}`;
      setInviteLink(url);
      setInviteEmail("");
      router.refresh();
    } else {
      setError(error);
    }
  }

  async function revoke(id: string) {
    setError(null);
    const { ok, error } = await api(`/v1/invitations/${id}`, { method: "DELETE" });
    if (ok) router.refresh();
    else setError(error);
  }

  return (
    <div className="page">
      <PageHeader
        title="Members"
        subtitle="People in this organization and their roles. Role changes take effect on the member's next request."
      />
      {error && <p className="error">{error}</p>}

      <div className="card" style={{ padding: 0, overflow: "hidden" }}>
        <table className="data">
          <thead>
            <tr>
              <th>Name</th>
              <th>Email</th>
              <th>Role</th>
              {canManage && <th style={{ width: 80 }}></th>}
            </tr>
          </thead>
          <tbody>
            {members.map((m) => (
              <tr key={m.user_id}>
                <td>{m.name || "—"}</td>
                <td>{m.email}</td>
                <td>
                  {canManage ? (
                    <select
                      className="select"
                      value={m.role}
                      onChange={(e) => changeRole(m.user_id, e.target.value as Role)}
                      aria-label={`Role for ${m.email}`}
                    >
                      {roles.map((r) => (
                        <option key={r} value={r}>
                          {r}
                        </option>
                      ))}
                    </select>
                  ) : (
                    <span className="badge">{m.role}</span>
                  )}
                </td>
                {canManage && (
                  <td>
                    {m.user_id !== currentUserId && (
                      <button className="btn btn-danger" onClick={() => removeMember(m.user_id)}>
                        Remove
                      </button>
                    )}
                  </td>
                )}
              </tr>
            ))}
          </tbody>
        </table>
      </div>

      {canManage && (
        <>
          <h2 style={{ marginTop: 32, fontSize: 18 }}>Invite a member</h2>
          <form className="card" onSubmit={invite} style={{ display: "flex", gap: 12, alignItems: "flex-end", flexWrap: "wrap" }}>
            <div className="field" style={{ marginBottom: 0, flex: 1, minWidth: 220 }}>
              <label htmlFor="inviteEmail">Email</label>
              <input id="inviteEmail" className="input" type="email" value={inviteEmail} onChange={(e) => setInviteEmail(e.target.value)} required />
            </div>
            <div className="field" style={{ marginBottom: 0 }}>
              <label htmlFor="inviteRole">Role</label>
              <select id="inviteRole" className="select" value={inviteRole} onChange={(e) => setInviteRole(e.target.value as Role)}>
                {roles.map((r) => (
                  <option key={r} value={r}>
                    {r}
                  </option>
                ))}
              </select>
            </div>
            <button className="btn btn-primary" type="submit">
              Create invitation
            </button>
          </form>

          {inviteLink && (
            <div className="card" style={{ marginTop: 12 }}>
              <p className="muted" style={{ marginTop: 0 }}>
                Share this invitation link (email delivery arrives in Phase 8):
              </p>
              <code style={{ wordBreak: "break-all" }}>{inviteLink}</code>
            </div>
          )}

          {invitations.length > 0 && (
            <>
              <h2 style={{ marginTop: 32, fontSize: 18 }}>Pending invitations</h2>
              <div className="card" style={{ padding: 0, overflow: "hidden" }}>
                <table className="data">
                  <thead>
                    <tr>
                      <th>Email</th>
                      <th>Role</th>
                      <th>Status</th>
                      <th style={{ width: 80 }}></th>
                    </tr>
                  </thead>
                  <tbody>
                    {invitations.map((inv) => (
                      <tr key={inv.id}>
                        <td>{inv.email}</td>
                        <td>
                          <span className="badge">{inv.role}</span>
                        </td>
                        <td>{inv.status}</td>
                        <td>
                          {inv.status === "pending" && (
                            <button className="btn btn-danger" onClick={() => revoke(inv.id)}>
                              Revoke
                            </button>
                          )}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </>
          )}
        </>
      )}
    </div>
  );
}
