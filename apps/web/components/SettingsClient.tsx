"use client";

import { useState } from "react";
import { useRouter } from "next/navigation";
import { api } from "@/lib/client";

export default function SettingsClient({
  name,
  slug,
  canManage,
}: {
  name: string;
  slug: string;
  canManage: boolean;
}) {
  const router = useRouter();
  const [orgName, setOrgName] = useState(name);
  const [status, setStatus] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  async function save(e: React.FormEvent) {
    e.preventDefault();
    setStatus(null);
    setError(null);
    const { ok, error } = await api("/v1/orgs/current", {
      method: "PATCH",
      body: JSON.stringify({ name: orgName }),
    });
    if (ok) {
      setStatus("Saved.");
      router.refresh();
    } else {
      setError(error);
    }
  }

  return (
    <form className="card" onSubmit={save} style={{ maxWidth: 480 }}>
      <div className="field">
        <label htmlFor="orgName">Organization name</label>
        <input
          id="orgName"
          className="input"
          value={orgName}
          onChange={(e) => setOrgName(e.target.value)}
          disabled={!canManage}
          required
        />
      </div>
      <div className="field">
        <label>Slug</label>
        <code className="muted">{slug}</code>
      </div>
      {error && <p className="error">{error}</p>}
      {status && <p style={{ color: "var(--ok)", fontSize: 14 }}>{status}</p>}
      {canManage ? (
        <button className="btn btn-primary" type="submit">
          Save changes
        </button>
      ) : (
        <p className="muted">Only administrators can change organization settings.</p>
      )}
    </form>
  );
}
