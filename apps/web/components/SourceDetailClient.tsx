"use client";

import { useState } from "react";
import { useRouter } from "next/navigation";
import { api } from "@/lib/client";
import PageHeader from "@/components/PageHeader";
import type {
  DataSourceDetail,
  Dataset,
  DatasetColumn,
  DatasetRelationship,
} from "@/lib/api";

// Human labels for the data-quality flags the backend emits.
const flagLabels: Record<string, string> = {
  no_primary_key: "no primary key",
  empty: "empty table",
  all_null: "all null",
  high_null: "mostly null",
  constant: "single value",
  unique_key: "candidate key",
};

function label(flag: string): string {
  return flagLabels[flag] ?? flag.replace(/_/g, " ");
}

function QualityChip({ flag }: { flag: string }) {
  // Candidate-key is a positive signal (green); the rest warn (orange/peach).
  const positive = flag === "unique_key";
  return (
    <span className={`badge ${positive ? "badge-green" : "badge-orange"}`} style={{ marginRight: 6 }}>
      {label(flag)}
    </span>
  );
}

function datasetName(d: Dataset): string {
  const base = d.schema_name ? `${d.schema_name}.${d.table_name}` : d.table_name;
  return base;
}

function pct(part?: number, whole?: number): string | null {
  if (part == null || !whole) return null;
  return `${Math.round((part / whole) * 100)}%`;
}

function RelationshipList({
  relationships,
  datasets,
}: {
  relationships: DatasetRelationship[];
  datasets: Dataset[];
}) {
  const nameById = new Map(datasets.map((d) => [d.id, datasetName(d)]));
  if (relationships.length === 0) return null;
  return (
    <>
      <h2 className="section-h">Relationships</h2>
      <div className="card" style={{ padding: 0, overflow: "hidden" }}>
        <table className="data">
          <thead>
            <tr>
              <th>From</th>
              <th>To</th>
              <th>Constraint</th>
            </tr>
          </thead>
          <tbody>
            {relationships.map((r, i) => (
              <tr key={i}>
                <td className="mono">
                  {nameById.get(r.from_dataset) ?? "?"}.{r.from_column}
                </td>
                <td className="mono">
                  {nameById.get(r.to_dataset) ?? "?"}.{r.to_column}
                </td>
                <td className="mono muted">{r.constraint_name || "—"}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </>
  );
}

function DatasetCard({ dataset }: { dataset: Dataset }) {
  const [sample, setSample] = useState<{ columns: string[]; rows: Record<string, unknown>[] } | null>(
    null,
  );
  const [loadingSample, setLoadingSample] = useState(false);
  const flags = dataset.quality?.flags ?? [];

  async function preview() {
    setLoadingSample(true);
    const { ok, data } = await api<{ columns: string[]; rows: Record<string, unknown>[] }>(
      `/v1/datasets/${dataset.id}/sample`,
    );
    setLoadingSample(false);
    if (ok && data) setSample(data);
  }

  return (
    <div className="card" style={{ marginBottom: 16 }}>
      <div className="dataset-head">
        <div>
          <span className="dataset-title mono">{datasetName(dataset)}</span>
          <span className="badge" style={{ marginLeft: 10 }}>
            {dataset.kind}
          </span>
        </div>
        <div className="muted" style={{ fontSize: 13 }}>
          {dataset.row_count != null ? `${dataset.row_count.toLocaleString()} rows` : "—"}
          {dataset.quality?.profiled_rows
            ? ` · profiled ${dataset.quality.profiled_rows.toLocaleString()}`
            : ""}
        </div>
      </div>

      {flags.length > 0 && (
        <div style={{ marginBottom: 12 }}>
          {flags.map((f) => (
            <QualityChip key={f} flag={f} />
          ))}
        </div>
      )}

      <div style={{ overflowX: "auto" }}>
        <table className="data">
          <thead>
            <tr>
              <th>Column</th>
              <th>Type</th>
              <th>Null</th>
              <th>Distinct</th>
              <th>Sample / signals</th>
            </tr>
          </thead>
          <tbody>
            {(dataset.columns ?? []).map((c: DatasetColumn) => {
              const nullPct = pct(c.null_count ?? undefined, dataset.quality?.profiled_rows);
              return (
                <tr key={c.name}>
                  <td className="mono">
                    {c.name}
                    {c.is_primary_key && (
                      <span className="badge badge-green" style={{ marginLeft: 8 }}>
                        PK
                      </span>
                    )}
                    {c.references_column && (
                      <span className="badge badge-orange" style={{ marginLeft: 8 }} title="foreign key">
                        FK
                      </span>
                    )}
                  </td>
                  <td className="mono">{c.data_type}</td>
                  <td className="muted">{nullPct ?? (c.nullable ? "nullable" : "—")}</td>
                  <td className="muted">{c.distinct_count ?? "—"}</td>
                  <td className="muted" style={{ fontSize: 12 }}>
                    {(c.quality_flags ?? []).map((f) => (
                      <QualityChip key={f} flag={f} />
                    ))}
                    {(c.sample_values ?? []).length > 0 && (
                      <span className="mono">{(c.sample_values ?? []).slice(0, 3).join(", ")}</span>
                    )}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>

      {dataset.kind === "file" && (
        <div style={{ marginTop: 12 }}>
          {!sample ? (
            <button className="btn" onClick={preview} disabled={loadingSample}>
              {loadingSample ? "Loading…" : "Preview rows"}
            </button>
          ) : (
            <div style={{ overflowX: "auto", marginTop: 4 }}>
              <table className="data">
                <thead>
                  <tr>
                    {sample.columns.map((c) => (
                      <th key={c} className="mono">
                        {c}
                      </th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {sample.rows.map((row, i) => (
                    <tr key={i}>
                      {sample.columns.map((c) => (
                        <td key={c} className="mono" style={{ fontSize: 12 }}>
                          {row[c] == null ? <span className="muted">null</span> : String(row[c])}
                        </td>
                      ))}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>
      )}
    </div>
  );
}

export default function SourceDetailClient({
  detail,
  canManage,
}: {
  detail: DataSourceDetail;
  canManage: boolean;
}) {
  const router = useRouter();
  const { source, datasets, relationships } = detail;
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState<"sync" | "delete" | null>(null);

  const totalColumns = datasets.reduce((n, d) => n + (d.columns?.length ?? 0), 0);

  async function sync() {
    setError(null);
    setBusy("sync");
    const { ok, error } = await api(`/v1/sources/${source.id}/sync`, { method: "POST" });
    setBusy(null);
    if (ok) router.refresh();
    else setError(error);
  }

  async function remove() {
    if (!confirm(`Delete “${source.name}” and its discovered catalog? This cannot be undone.`)) {
      return;
    }
    setError(null);
    setBusy("delete");
    const { ok, error } = await api(`/v1/sources/${source.id}`, { method: "DELETE" });
    if (ok) {
      router.push("/sources");
      router.refresh();
    } else {
      setBusy(null);
      setError(error);
    }
  }

  return (
    <div className="page">
      <PageHeader
        title={source.name}
        subtitle={
          source.kind === "postgres"
            ? `PostgreSQL · ${source.host ?? ""}${source.port ? ":" + source.port : ""}/${source.database ?? ""} · read-only`
            : "Imported file"
        }
        actions={
          canManage ? (
            <>
              {source.kind === "postgres" && (
                <button className="btn" onClick={sync} disabled={busy !== null}>
                  {busy === "sync" ? "Syncing…" : "Re-sync schema"}
                </button>
              )}
              <button className="btn btn-danger" onClick={remove} disabled={busy !== null}>
                {busy === "delete" ? "Deleting…" : "Delete"}
              </button>
            </>
          ) : undefined
        }
      />

      {error && <p className="error">{error}</p>}
      {source.status === "error" && source.last_error && (
        <p className="error">Last sync failed: {source.last_error}</p>
      )}

      <div className="kpi-row" style={{ marginBottom: 24 }}>
        <div className="kpi">
          <div className="kpi-top">
            <span className="kpi-label">Status</span>
          </div>
          <div className="kpi-value" style={{ fontSize: 20, textTransform: "capitalize" }}>
            {source.status}
          </div>
          <div className="kpi-sub">
            {source.last_synced_at
              ? `Synced ${new Date(source.last_synced_at).toLocaleString()}`
              : "Not yet synced"}
          </div>
        </div>
        <div className="kpi">
          <div className="kpi-top">
            <span className="kpi-label">Tables</span>
          </div>
          <div className="kpi-value">{datasets.length}</div>
          <div className="kpi-sub">discovered datasets</div>
        </div>
        <div className="kpi">
          <div className="kpi-top">
            <span className="kpi-label">Columns</span>
          </div>
          <div className="kpi-value">{totalColumns}</div>
          <div className="kpi-sub">across all tables</div>
        </div>
        <div className="kpi">
          <div className="kpi-top">
            <span className="kpi-label">Relationships</span>
          </div>
          <div className="kpi-value">{relationships.length}</div>
          <div className="kpi-sub">foreign keys</div>
        </div>
      </div>

      <h2 className="section-h">Discovered tables</h2>
      {datasets.length === 0 ? (
        <div className="card">
          <p className="muted" style={{ margin: 0 }}>
            No tables discovered yet.
          </p>
        </div>
      ) : (
        datasets.map((d) => <DatasetCard key={d.id} dataset={d} />)
      )}

      <RelationshipList relationships={relationships} datasets={datasets} />
    </div>
  );
}
