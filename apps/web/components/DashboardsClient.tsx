"use client";

import { useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import PageHeader from "@/components/PageHeader";
import { api } from "@/lib/client";
import type { Dashboard, DashboardTemplate } from "@/lib/api";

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

  const [generating, setGenerating] = useState(false);
  const [prompt, setPrompt] = useState("");
  const [templates, setTemplates] = useState<DashboardTemplate[]>([]);
  const [genBusy, setGenBusy] = useState(false);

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

  async function openGenerate() {
    setGenerating(true);
    setCreating(false);
    if (templates.length === 0) {
      const res = await api<{ templates: DashboardTemplate[] }>("/v1/dashboards/templates");
      if (res.ok && res.data) setTemplates(res.data.templates);
    }
  }

  async function generate(opts: { prompt?: string; template?: string; name?: string }) {
    setGenBusy(true);
    setError(null);
    const res = await api<{ dashboard: Dashboard }>("/v1/dashboards/generate", {
      method: "POST",
      body: JSON.stringify(opts),
    });
    setGenBusy(false);
    if (res.ok && res.data) {
      router.push(`/dashboards/${res.data.dashboard.id}`);
    } else {
      setError(res.error ?? "Could not generate dashboard");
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
            <>
              <button className="btn" onClick={openGenerate}>
                ✦ Generate
              </button>
              <button className="btn btn-primary" onClick={() => setCreating(true)}>
                + New dashboard
              </button>
            </>
          ))
        }
      />

      {generating && canManage && (
        <div className="card add-tile" style={{ marginBottom: 18 }}>
          <div className="report-section-title">Generate a dashboard from your governed metrics</div>
          <div className="ask-row" style={{ marginBottom: 12 }}>
            <span className="ask-icon">✦</span>
            <input
              className="ask-input"
              placeholder="e.g. revenue, margin and returns for the exec team"
              value={prompt}
              onChange={(e) => setPrompt(e.target.value)}
              onKeyDown={(e) => e.key === "Enter" && prompt.trim() && generate({ prompt })}
            />
            <button
              className="btn btn-primary"
              disabled={genBusy || !prompt.trim()}
              onClick={() => generate({ prompt })}
            >
              {genBusy ? "Generating…" : "Generate"}
            </button>
          </div>
          {templates.length > 0 && (
            <>
              <div className="report-section-title">Or start from a template</div>
              <div className="followups" style={{ marginTop: 0 }}>
                {templates.map((t) => (
                  <button
                    key={t.id}
                    className="chip"
                    title={t.description}
                    disabled={genBusy}
                    onClick={() => generate({ template: t.id, name: t.name })}
                  >
                    {t.name}
                  </button>
                ))}
              </div>
            </>
          )}
          <div className="add-tile-foot" style={{ marginTop: 12 }}>
            <button className="btn" onClick={() => setGenerating(false)}>
              Cancel
            </button>
          </div>
        </div>
      )}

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
