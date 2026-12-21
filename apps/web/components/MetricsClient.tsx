"use client";

import { useMemo, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { api } from "@/lib/client";
import PageHeader from "@/components/PageHeader";
import type {
  Aggregation,
  DataSource,
  Dataset,
  DataSourceDetail,
  Metric,
  MetricDefinition,
} from "@/lib/api";

const AGGREGATIONS: { value: Aggregation; label: string; needsColumn: boolean }[] = [
  { value: "sum", label: "Sum", needsColumn: true },
  { value: "avg", label: "Average", needsColumn: true },
  { value: "count", label: "Count (rows)", needsColumn: false },
  { value: "count_distinct", label: "Count distinct", needsColumn: true },
  { value: "min", label: "Minimum", needsColumn: true },
  { value: "max", label: "Maximum", needsColumn: true },
  { value: "ratio", label: "Ratio (A ÷ B)", needsColumn: false },
];

const OPS = ["=", "!=", ">", ">=", "<", "<=", "in", "like", "is_null", "is_not_null"];

function StatusBadge({ status }: { status: Metric["status"] }) {
  if (status === "published") {
    return (
      <span className="badge badge-green">
        <span className="dot" /> published
      </span>
    );
  }
  if (status === "archived") {
    return <span className="badge">archived</span>;
  }
  return <span className="badge badge-orange">draft</span>;
}

export default function MetricsClient({
  metrics,
  sources,
  canManage,
}: {
  metrics: Metric[];
  sources: DataSource[];
  canManage: boolean;
}) {
  const router = useRouter();
  const [open, setOpen] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  // Builder state.
  const [form, setForm] = useState({
    metric_key: "",
    display_name: "",
    description: "",
    source_id: "",
    dataset_id: "",
    aggregation: "sum" as Aggregation,
    column: "",
    time_column: "",
    filter_column: "",
    filter_op: "=",
    filter_value: "",
    num_agg: "count" as Aggregation,
    num_column: "",
    num_filter_column: "",
    num_filter_op: "=",
    num_filter_value: "",
    den_agg: "count" as Aggregation,
    den_column: "",
    format: "number",
    unit: "",
    synonyms: "",
    status: "draft",
  });
  const [detail, setDetail] = useState<DataSourceDetail | null>(null);

  const datasets: Dataset[] = detail?.datasets ?? [];
  const activeDataset = datasets.find((d) => d.id === form.dataset_id);
  const columns = activeDataset?.columns ?? [];
  const numericColumns = useMemo(
    () => columns.filter((c) => c.data_type === "number" || c.data_type === "integer"),
    [columns],
  );
  const timeColumns = useMemo(
    () => columns.filter((c) => c.data_type === "timestamp" || c.data_type === "date"),
    [columns],
  );

  const isRatio = form.aggregation === "ratio";
  const aggNeedsColumn = AGGREGATIONS.find((a) => a.value === form.aggregation)?.needsColumn;

  async function pickSource(sourceId: string) {
    setForm((f) => ({ ...f, source_id: sourceId, dataset_id: "", column: "", time_column: "" }));
    setDetail(null);
    if (!sourceId) return;
    const { ok, data } = await api<DataSourceDetail>(`/v1/sources/${sourceId}`);
    if (ok && data) setDetail(data);
  }

  function buildDefinition(): MetricDefinition | string {
    const def: MetricDefinition = { aggregation: form.aggregation };
    if (isRatio) {
      def.numerator = { aggregation: form.num_agg };
      if (form.num_agg !== "count") {
        if (!form.num_column) return "Choose a numerator column.";
        def.numerator.column = form.num_column;
      }
      if (form.num_filter_column) {
        def.numerator.filters = [coerceFilter(form.num_filter_column, form.num_filter_op, form.num_filter_value)];
      }
      def.denominator = { aggregation: form.den_agg };
      if (form.den_agg !== "count") {
        if (!form.den_column) return "Choose a denominator column.";
        def.denominator.column = form.den_column;
      }
    } else {
      if (aggNeedsColumn) {
        if (!form.column) return "Choose a column to aggregate.";
        def.column = form.column;
      }
    }
    if (form.filter_column) {
      def.filters = [coerceFilter(form.filter_column, form.filter_op, form.filter_value)];
    }
    if (form.time_column) def.time_column = form.time_column;
    if (form.format) def.format = form.format;
    if (form.unit) def.unit = form.unit;
    return def;
  }

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    setNotice(null);
    if (!form.dataset_id) {
      setError("Choose a source and dataset for the metric's base table.");
      return;
    }
    const def = buildDefinition();
    if (typeof def === "string") {
      setError(def);
      return;
    }
    setBusy(true);
    const { ok, error } = await api("/v1/metrics", {
      method: "POST",
      body: JSON.stringify({
        metric_key: form.metric_key,
        display_name: form.display_name,
        description: form.description,
        dataset_id: form.dataset_id,
        definition: def,
        status: form.status,
        synonyms: form.synonyms
          .split(",")
          .map((s) => s.trim())
          .filter(Boolean),
      }),
    });
    setBusy(false);
    if (ok) {
      setOpen(false);
      setNotice(`Metric “${form.display_name}” created.`);
      router.refresh();
    } else {
      setError(error);
    }
  }

  return (
    <div className="page">
      <PageHeader
        title="Metric Catalog"
        subtitle="Governed KPI definitions. A metric means one thing everywhere — the analyst, dashboards and reports all resolve against these."
        actions={
          canManage ? (
            <button className="btn btn-primary" onClick={() => setOpen((v) => !v)}>
              {open ? "Close" : "Define metric"}
            </button>
          ) : undefined
        }
      />

      {error && <p className="error">{error}</p>}
      {notice && <p className="ok">{notice}</p>}

      {canManage && open && (
        <form className="card" onSubmit={submit} style={{ marginBottom: 20 }}>
          <h2 style={{ marginTop: 0, fontSize: 17 }}>Define a governed metric</h2>
          <p className="muted" style={{ marginTop: 0 }}>
            The definition is versioned and compiled to read-only SQL identically everywhere it is used.
          </p>

          <div className="form-grid-2">
            <div className="field">
              <label htmlFor="m-key">Metric key (monospace id)</label>
              <input
                id="m-key"
                className="input mono"
                value={form.metric_key}
                onChange={(e) => setForm({ ...form, metric_key: e.target.value })}
                placeholder="net_return_rate"
                required
              />
            </div>
            <div className="field">
              <label htmlFor="m-name">Display name</label>
              <input
                id="m-name"
                className="input"
                value={form.display_name}
                onChange={(e) => setForm({ ...form, display_name: e.target.value })}
                placeholder="Net Return Rate"
                required
              />
            </div>
          </div>

          <div className="field">
            <label htmlFor="m-desc">Description</label>
            <input
              id="m-desc"
              className="input"
              value={form.description}
              onChange={(e) => setForm({ ...form, description: e.target.value })}
              placeholder="Share of completed orders that were returned."
            />
          </div>

          <div className="form-grid-2">
            <div className="field">
              <label htmlFor="m-source">Source</label>
              <select
                id="m-source"
                className="select"
                value={form.source_id}
                onChange={(e) => pickSource(e.target.value)}
                required
              >
                <option value="">Choose a source…</option>
                {sources.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.name}
                  </option>
                ))}
              </select>
            </div>
            <div className="field">
              <label htmlFor="m-dataset">Base dataset</label>
              <select
                id="m-dataset"
                className="select"
                value={form.dataset_id}
                onChange={(e) => setForm({ ...form, dataset_id: e.target.value, column: "" })}
                disabled={!detail}
                required
              >
                <option value="">{detail ? "Choose a table…" : "Pick a source first"}</option>
                {datasets.map((d) => (
                  <option key={d.id} value={d.id}>
                    {d.display_name || d.table_name}
                  </option>
                ))}
              </select>
            </div>
          </div>

          <div className="field">
            <label htmlFor="m-agg">Aggregation</label>
            <select
              id="m-agg"
              className="select"
              value={form.aggregation}
              onChange={(e) => setForm({ ...form, aggregation: e.target.value as Aggregation })}
            >
              {AGGREGATIONS.map((a) => (
                <option key={a.value} value={a.value}>
                  {a.label}
                </option>
              ))}
            </select>
          </div>

          {!isRatio && aggNeedsColumn && (
            <div className="field">
              <label htmlFor="m-col">Measure column</label>
              <ColumnSelect
                id="m-col"
                columns={form.aggregation === "sum" || form.aggregation === "avg" ? numericColumns : columns}
                value={form.column}
                onChange={(v) => setForm({ ...form, column: v })}
              />
            </div>
          )}

          {isRatio && (
            <div className="card" style={{ background: "var(--surface-2)", marginBottom: 16 }}>
              <div className="form-grid-2">
                <div className="field">
                  <label>Numerator aggregation</label>
                  <select
                    className="select"
                    value={form.num_agg}
                    onChange={(e) => setForm({ ...form, num_agg: e.target.value as Aggregation })}
                  >
                    {AGGREGATIONS.filter((a) => a.value !== "ratio").map((a) => (
                      <option key={a.value} value={a.value}>
                        {a.label}
                      </option>
                    ))}
                  </select>
                </div>
                {form.num_agg !== "count" && (
                  <div className="field">
                    <label>Numerator column</label>
                    <ColumnSelect columns={columns} value={form.num_column} onChange={(v) => setForm({ ...form, num_column: v })} />
                  </div>
                )}
              </div>
              <div className="form-grid-2" style={{ alignItems: "end" }}>
                <div className="field">
                  <label>Numerator filter (optional)</label>
                  <ColumnSelect
                    columns={columns}
                    value={form.num_filter_column}
                    onChange={(v) => setForm({ ...form, num_filter_column: v })}
                    allowBlank
                  />
                </div>
                <div className="form-grid-2">
                  <div className="field">
                    <label>Op</label>
                    <select className="select" value={form.num_filter_op} onChange={(e) => setForm({ ...form, num_filter_op: e.target.value })}>
                      {OPS.map((o) => (
                        <option key={o}>{o}</option>
                      ))}
                    </select>
                  </div>
                  <div className="field">
                    <label>Value</label>
                    <input className="input" value={form.num_filter_value} onChange={(e) => setForm({ ...form, num_filter_value: e.target.value })} />
                  </div>
                </div>
              </div>
              <div className="form-grid-2">
                <div className="field">
                  <label>Denominator aggregation</label>
                  <select
                    className="select"
                    value={form.den_agg}
                    onChange={(e) => setForm({ ...form, den_agg: e.target.value as Aggregation })}
                  >
                    {AGGREGATIONS.filter((a) => a.value !== "ratio").map((a) => (
                      <option key={a.value} value={a.value}>
                        {a.label}
                      </option>
                    ))}
                  </select>
                </div>
                {form.den_agg !== "count" && (
                  <div className="field">
                    <label>Denominator column</label>
                    <ColumnSelect columns={columns} value={form.den_column} onChange={(v) => setForm({ ...form, den_column: v })} />
                  </div>
                )}
              </div>
            </div>
          )}

          <div className="form-grid-2" style={{ alignItems: "end" }}>
            <div className="field">
              <label>Metric filter (optional)</label>
              <ColumnSelect columns={columns} value={form.filter_column} onChange={(v) => setForm({ ...form, filter_column: v })} allowBlank />
            </div>
            <div className="form-grid-2">
              <div className="field">
                <label>Op</label>
                <select className="select" value={form.filter_op} onChange={(e) => setForm({ ...form, filter_op: e.target.value })}>
                  {OPS.map((o) => (
                    <option key={o}>{o}</option>
                  ))}
                </select>
              </div>
              <div className="field">
                <label>Value</label>
                <input className="input" value={form.filter_value} onChange={(e) => setForm({ ...form, filter_value: e.target.value })} />
              </div>
            </div>
          </div>

          <div className="form-grid-2">
            <div className="field">
              <label htmlFor="m-time">Time column (optional)</label>
              <ColumnSelect id="m-time" columns={timeColumns} value={form.time_column} onChange={(v) => setForm({ ...form, time_column: v })} allowBlank />
            </div>
            <div className="field">
              <label htmlFor="m-fmt">Format</label>
              <select id="m-fmt" className="select" value={form.format} onChange={(e) => setForm({ ...form, format: e.target.value })}>
                <option value="number">Number</option>
                <option value="integer">Integer</option>
                <option value="currency">Currency</option>
                <option value="percent">Percent</option>
              </select>
            </div>
          </div>

          <div className="form-grid-2">
            <div className="field">
              <label htmlFor="m-syn">Synonyms (comma-separated)</label>
              <input
                id="m-syn"
                className="input"
                value={form.synonyms}
                onChange={(e) => setForm({ ...form, synonyms: e.target.value })}
                placeholder="return rate, returns %"
              />
            </div>
            <div className="field">
              <label htmlFor="m-status">Status</label>
              <select id="m-status" className="select" value={form.status} onChange={(e) => setForm({ ...form, status: e.target.value })}>
                <option value="draft">Draft (proposed)</option>
                <option value="published">Published (governed)</option>
              </select>
            </div>
          </div>

          <div style={{ display: "flex", gap: 10 }}>
            <button className="btn btn-primary" type="submit" disabled={busy}>
              {busy ? "Saving…" : "Create metric"}
            </button>
            <button className="btn" type="button" onClick={() => setOpen(false)} disabled={busy}>
              Cancel
            </button>
          </div>
        </form>
      )}

      {metrics.length === 0 ? (
        <div className="card">
          <p className="muted" style={{ margin: 0 }}>
            No metrics defined yet.{" "}
            {canManage ? "Define one to give your KPIs a single governed meaning." : "Ask an analyst or admin to define one."}
          </p>
        </div>
      ) : (
        <div className="source-grid">
          {metrics.map((m) => (
            <Link key={m.id} href={`/metrics/${m.id}`} className="source-card">
              <div className="source-card-top">
                <span className="badge mono">{m.metric_key}</span>
                <StatusBadge status={m.status} />
              </div>
              <div className="source-name">{m.display_name}</div>
              {m.description && <div className="source-meta" style={{ wordBreak: "normal" }}>{m.description}</div>}
              <div className="source-card-foot">
                <span>{m.dataset_label || "—"}</span>
                <span className="muted mono">v{m.current_version}</span>
              </div>
            </Link>
          ))}
        </div>
      )}
    </div>
  );
}

function ColumnSelect({
  id,
  columns,
  value,
  onChange,
  allowBlank,
}: {
  id?: string;
  columns: { name: string; data_type: string }[];
  value: string;
  onChange: (v: string) => void;
  allowBlank?: boolean;
}) {
  return (
    <select id={id} className="select" value={value} onChange={(e) => onChange(e.target.value)}>
      <option value="">{allowBlank ? "— none —" : "Choose a column…"}</option>
      {columns.map((c) => (
        <option key={c.name} value={c.name}>
          {c.name} ({c.data_type})
        </option>
      ))}
    </select>
  );
}

// coerceFilter turns the raw form value into a typed filter value for the API.
function coerceFilter(column: string, op: string, raw: string) {
  if (op === "is_null" || op === "is_not_null") return { column, op };
  if (op === "in") {
    return {
      column,
      op,
      value: raw
        .split(",")
        .map((v) => typedScalar(v.trim()))
        .filter((v) => v !== ""),
    };
  }
  return { column, op, value: typedScalar(raw.trim()) };
}

// typedScalar coerces a string to a number/boolean when it clearly is one, so a
// numeric filter binds as a number rather than text.
function typedScalar(v: string): unknown {
  if (v === "") return "";
  if (v === "true") return true;
  if (v === "false") return false;
  if (/^-?\d+(\.\d+)?$/.test(v)) return Number(v);
  return v;
}
