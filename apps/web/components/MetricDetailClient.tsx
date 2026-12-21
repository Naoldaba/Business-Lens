"use client";

import { useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { api } from "@/lib/client";
import PageHeader from "@/components/PageHeader";
import type { MetricDefinition, MetricDetail } from "@/lib/api";

function describeMeasure(agg: string, column?: string): string {
  const labels: Record<string, string> = {
    sum: "Sum of",
    avg: "Average of",
    count: "Count of rows",
    count_distinct: "Distinct count of",
    min: "Minimum of",
    max: "Maximum of",
  };
  if (agg === "count") return "Count of rows";
  return `${labels[agg] ?? agg} ${column ?? ""}`.trim();
}

function describeDefinition(def?: MetricDefinition): string {
  if (!def) return "—";
  if (def.aggregation === "ratio" && def.numerator && def.denominator) {
    const num = describeMeasure(def.numerator.aggregation, def.numerator.column);
    const den = describeMeasure(def.denominator.aggregation, def.denominator.column);
    return `Ratio of (${num}) ÷ (${den})`;
  }
  return describeMeasure(def.aggregation, def.column);
}

export default function MetricDetailClient({
  detail,
  canManage,
}: {
  detail: MetricDetail;
  canManage: boolean;
}) {
  const router = useRouter();
  const { metric, versions, resolved_sql, resolved_sql_error } = detail;
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function act(path: string, body: unknown, confirmMsg?: string) {
    if (confirmMsg && !window.confirm(confirmMsg)) return;
    setBusy(true);
    setError(null);
    const { ok, error } = await api(path, { method: "POST", body: JSON.stringify(body) });
    setBusy(false);
    if (ok) router.refresh();
    else setError(error);
  }

  async function del() {
    if (!window.confirm(`Delete metric “${metric.display_name}”? This cannot be undone.`)) return;
    setBusy(true);
    const { ok, error } = await api(`/v1/metrics/${metric.id}`, { method: "DELETE" });
    setBusy(false);
    if (ok) router.push("/metrics");
    else setError(error);
  }

  const def = metric.definition;
  const filterCols = [
    ...(def?.filters ?? []),
    ...(def?.numerator?.filters ?? []),
  ];

  return (
    <div className="page">
      <PageHeader
        title={metric.display_name}
        subtitle={metric.description || "Governed metric definition."}
        actions={
          <Link href="/metrics" className="btn">
            ← Catalog
          </Link>
        }
      />

      <div style={{ display: "flex", gap: 10, alignItems: "center", marginBottom: 18, flexWrap: "wrap" }}>
        <span className="badge mono">{metric.metric_key}</span>
        <span className={`badge ${metric.status === "published" ? "badge-green" : metric.status === "draft" ? "badge-orange" : ""}`}>
          {metric.status === "published" && <span className="dot" />} {metric.status}
        </span>
        <span className="muted mono">v{metric.current_version}</span>
        {metric.owner_name && <span className="muted">owner: {metric.owner_name}</span>}
      </div>

      {error && <p className="error">{error}</p>}

      <div className="metric-cols">
        <div>
          {/* Definition */}
          <div className="card" style={{ marginBottom: 16 }}>
            <div className="dataset-title" style={{ marginBottom: 12 }}>Definition</div>
            <dl className="defn">
              <dt>Computation</dt>
              <dd>{describeDefinition(def)}</dd>
              <dt>Base dataset</dt>
              <dd>
                {metric.dataset_label || "—"}
                {metric.source_name && <span className="muted"> · {metric.source_name}</span>}
              </dd>
              {def?.time_column && (
                <>
                  <dt>Time column</dt>
                  <dd className="mono">{def.time_column}</dd>
                </>
              )}
              {filterCols.length > 0 && (
                <>
                  <dt>Filters</dt>
                  <dd className="mono">
                    {filterCols.map((f, i) => (
                      <div key={i}>
                        {f.column} {f.op} {f.value !== undefined ? String(f.value) : ""}
                      </div>
                    ))}
                  </dd>
                </>
              )}
              {(def?.format || def?.unit) && (
                <>
                  <dt>Format</dt>
                  <dd>
                    {def?.format}
                    {def?.unit ? ` · ${def.unit}` : ""}
                  </dd>
                </>
              )}
              {metric.synonyms && metric.synonyms.length > 0 && (
                <>
                  <dt>Synonyms</dt>
                  <dd>
                    {metric.synonyms.map((s) => (
                      <span key={s} className="badge" style={{ marginRight: 6 }}>
                        {s}
                      </span>
                    ))}
                  </dd>
                </>
              )}
            </dl>
          </div>

          {/* Resolved SQL — the single compiled form every surface runs. */}
          <div className="card">
            <div className="dataset-head">
              <div className="dataset-title">Resolved SQL</div>
              <span className="badge badge-green">
                <span className="dot" /> Read-only
              </span>
            </div>
            {resolved_sql ? (
              <pre className="sql-block">{resolved_sql}</pre>
            ) : (
              <p className="muted" style={{ margin: 0 }}>
                {resolved_sql_error || "This metric cannot be resolved yet."}
              </p>
            )}
            <p className="muted" style={{ fontSize: 12, marginBottom: 0 }}>
              This is the exact query the analyst and dashboards resolve this metric to — one meaning everywhere.
            </p>
          </div>
        </div>

        {/* Version history + governance */}
        <div>
          {canManage && (
            <div className="card" style={{ marginBottom: 16 }}>
              <div className="dataset-title" style={{ marginBottom: 12 }}>Governance</div>
              <div style={{ display: "flex", flexDirection: "column", gap: 8 }}>
                {metric.status !== "published" && (
                  <button className="btn btn-primary" disabled={busy} onClick={() => act(`/v1/metrics/${metric.id}/status`, { status: "published" })}>
                    Publish
                  </button>
                )}
                {metric.status === "published" && (
                  <button className="btn" disabled={busy} onClick={() => act(`/v1/metrics/${metric.id}/status`, { status: "draft" })}>
                    Unpublish (back to draft)
                  </button>
                )}
                {metric.status !== "archived" && (
                  <button className="btn" disabled={busy} onClick={() => act(`/v1/metrics/${metric.id}/status`, { status: "archived" })}>
                    Archive
                  </button>
                )}
                <button className="btn btn-danger" disabled={busy} onClick={del}>
                  Delete metric
                </button>
              </div>
            </div>
          )}

          <div className="card">
            <div className="dataset-title" style={{ marginBottom: 12 }}>Version history</div>
            <div className="version-list">
              {versions.map((v) => (
                <div key={v.version} className="version-row">
                  <div>
                    <span className="mono" style={{ fontWeight: 600 }}>v{v.version}</span>
                    {v.version === metric.current_version && (
                      <span className="badge badge-green" style={{ marginLeft: 8 }}>
                        current
                      </span>
                    )}
                    <div className="muted" style={{ fontSize: 12 }}>
                      {v.change_note || "—"}
                      {v.created_by_name ? ` · ${v.created_by_name}` : ""}
                    </div>
                  </div>
                  {canManage && v.version !== metric.current_version && (
                    <button
                      className="link-btn"
                      disabled={busy}
                      onClick={() => act(`/v1/metrics/${metric.id}/revert`, { version: v.version }, `Revert to v${v.version}? This creates a new version.`)}
                    >
                      Revert
                    </button>
                  )}
                </div>
              ))}
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}
