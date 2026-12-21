"use client";

import { useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import PageHeader from "@/components/PageHeader";
import { api } from "@/lib/client";
import type { Dashboard } from "@/lib/api";

function timeAgo(iso: string): string {
  const d = new Date(iso).getTime();
  if (Number.isNaN(d)) return "";
  const mins = Math.round((Date.now() - d) / 60000);
  if (mins < 1) return "just now";
  if (mins < 60) return `${mins}m ago`;
  const hrs = Math.round(mins / 60);
  if (hrs < 24) return `${hrs}h ago`;
  return `${Math.round(hrs / 24)}d ago`;
}

export default function DashboardsClient({
  dashboards,
  canManage,
}: {
  dashboards: Dashboard[];
  canManage: boolean;
}) {
  const router = useRouter();
  const [creating, setCreating] = useState(false);
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function create() {
    const n = name.trim();
    if (!n) return;
    setBusy(true);
    setError(null);
    const res = await api<{ dashboard: Dashboard }>("/v1/dashboards", {
      method: "POST",
      body: JSON.stringify({ name: n }),
    });
    setBusy(false);
    if (res.ok && res.data) {
      router.push(`/dashboards/${res.data.dashboard.id}`);
    } else {
      setError(res.error ?? "Could not create dashboard");
    }
  }

  return (
    <div className="page">
      <PageHeader
        title="Dashboards & KPIs"
        subtitle="Governed executive boards assembled from saved analyses and metrics, shared within your organization."
        actions={
          canManage &&
          (creating ? (
            <div className="save-inline">
              <input
                className="input save-input"
                placeholder="Dashboard name"
                value={name}
                autoFocus
                onChange={(e) => setName(e.target.value)}
                onKeyDown={(e) => e.key === "Enter" && create()}
              />
              <button className="btn btn-primary" disabled={busy} onClick={create}>
                {busy ? "Creating…" : "Create"}
              </button>
              <button className="btn" onClick={() => setCreating(false)}>
                Cancel
              </button>
            </div>
          ) : (
            <button className="btn btn-primary" onClick={() => setCreating(true)}>
              + New dashboard
            </button>
          ))
        }
      />

      {error && <p className="error">{error}</p>}

      {dashboards.length === 0 ? (
        <div className="card">
          <p className="muted" style={{ margin: 0 }}>
            No dashboards yet.{" "}
            {canManage
              ? "Create one, then add KPI, chart, and saved-analysis tiles."
              : "Shared boards will appear here once an analyst builds one."}
          </p>
        </div>
      ) : (
        <div className="source-grid">
          {dashboards.map((d) => (
            <Link key={d.id} href={`/dashboards/${d.id}`} className="source-card">
              <div className="source-card-top">
                <span className="source-name">{d.name}</span>
                <span
                  className={`badge ${d.visibility === "org" ? "badge-green" : ""}`}
                >
                  {d.visibility === "org" ? "shared" : "private"}
                </span>
              </div>
              {d.description && <div className="source-meta">{d.description}</div>}
              <div className="source-card-foot">
                <span>
                  {d.tile_count} {d.tile_count === 1 ? "tile" : "tiles"}
                </span>
                <span className="muted">{timeAgo(d.updated_at)}</span>
              </div>
            </Link>
          ))}
        </div>
      )}
    </div>
  );
}
