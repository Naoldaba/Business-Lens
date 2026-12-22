"use client";

import { useMemo, useState } from "react";
import PageHeader from "@/components/PageHeader";
import { api } from "@/lib/client";
import type {
  Insight,
  InsightStatus,
  InsightSeverity,
  InsightKind,
  MetricTarget,
  Metric,
} from "@/lib/api";

const KIND_LABEL: Record<InsightKind, string> = {
  spike: "Spike",
  drop: "Drop",
  outlier: "Outlier",
  trend_up: "Upward trend",
  trend_down: "Downward trend",
  vs_target: "Off target",
  vs_prior: "Period change",
  correlation: "Correlation",
  seasonality: "Seasonality",
};

function sevClass(sev: InsightSeverity): string {
  return `insight-${sev}`;
}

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

const FILTERS: { value: InsightStatus | "all"; label: string }[] = [
  { value: "open", label: "Open" },
  { value: "confirmed", label: "Confirmed" },
  { value: "dismissed", label: "Dismissed" },
  { value: "all", label: "All" },
];

export default function InsightsClient({
  insights: initialInsights,
  targets: initialTargets,
  metrics,
  canManage,
}: {
  insights: Insight[];
  targets: MetricTarget[];
  metrics: Metric[];
  canManage: boolean;
}) {
  const [insights, setInsights] = useState(initialInsights);
  const [targets, setTargets] = useState(initialTargets);
  const [filter, setFilter] = useState<InsightStatus | "all">("open");
  const [scanBusy, setScanBusy] = useState(false);
  const [scanNote, setScanNote] = useState<string | null>(null);

  const publishedMetrics = useMemo(() => metrics.filter((m) => m.status === "published"), [metrics]);

  const shown = useMemo(
    () => (filter === "all" ? insights : insights.filter((i) => i.status === filter)),
    [insights, filter],
  );
  const openCount = insights.filter((i) => i.status === "open").length;

  async function scan() {
    setScanBusy(true);
    setScanNote(null);
    const res = await api<{
      status: string;
      series_analyzed: number;
      detected: number;
      new: number;
      error?: string;
    }>("/v1/insights/scan", { method: "POST" });
    setScanBusy(false);
    if (res.ok && res.data) {
      if (res.data.status === "error") {
        setScanNote(res.data.error ?? "Scan failed.");
        return;
      }
      setScanNote(
        `Analyzed ${res.data.series_analyzed} metric series — ${res.data.new} new signal${
          res.data.new === 1 ? "" : "s"
        } detected.`,
      );
      // Refresh the list.
      const l = await api<{ insights: Insight[] }>("/v1/insights");
      if (l.ok && l.data) setInsights(l.data.insights);
    } else {
      setScanNote(res.error ?? "Scan failed.");
    }
  }

  async function setStatus(id: string, status: InsightStatus) {
    const res = await api(`/v1/insights/${id}/status`, {
      method: "POST",
      body: JSON.stringify({ status }),
    });
    if (res.ok) setInsights((prev) => prev.map((i) => (i.id === id ? { ...i, status } : i)));
  }

  return (
    <div className="page analyst-page">
      <PageHeader
        title="Automated Insights"
        subtitle="Statistical signals detected across your governed metrics — spikes, trends, off-target movement, and correlations."
        actions={
          canManage && (
            <button className="btn btn-primary" disabled={scanBusy} onClick={scan}>
              {scanBusy ? "Scanning…" : "Scan now"}
            </button>
          )
        }
      />

      {/* Hypothesis framing — spec §10: signals are leads to investigate, not causes. */}
      <div className="card hypothesis-note">
        <span className="badge badge-green">
          <span className="dot" /> Hypotheses, not conclusions
        </span>
        <p className="muted" style={{ margin: "8px 0 0" }}>
          Every insight here is a statistical observation to investigate — it reports{" "}
          <em>what</em> the numbers did, never <em>why</em>. Confirm one once you&apos;ve validated
          the cause; dismiss it if it isn&apos;t actionable.
        </p>
      </div>

      {scanNote && (
        <p className="ok" style={{ marginBottom: 14 }}>
          {scanNote}
        </p>
      )}

      {/* Filter tabs */}
      <div className="segmented" style={{ marginBottom: 16 }}>
        {FILTERS.map((f) => (
          <button
            key={f.value}
            className={`seg${filter === f.value ? " on" : ""}`}
            onClick={() => setFilter(f.value)}
          >
            {f.label}
            {f.value === "open" && openCount > 0 ? ` (${openCount})` : ""}
          </button>
        ))}
      </div>

      {shown.length === 0 ? (
        <div className="card">
          <p className="muted" style={{ margin: 0 }}>
            {filter === "open"
              ? "No open insights. Run a scan to detect new signals across your published, time-aware metrics."
              : `No ${filter} insights.`}
          </p>
        </div>
      ) : (
        <div className="insight-list">
          {shown.map((i) => (
            <InsightCard key={i.id} insight={i} canManage={canManage} onStatus={setStatus} />
          ))}
        </div>
      )}

      {/* Governed targets */}
      <div className="section-h">Governed targets</div>
      <p className="muted" style={{ marginTop: -4, marginBottom: 14, fontSize: 13 }}>
        Set a target or budget on a published metric so the detector can flag when actuals fall
        short of (or exceed) it.
      </p>
      <TargetsPanel
        metrics={publishedMetrics}
        targets={targets}
        canManage={canManage}
        onChange={setTargets}
      />
    </div>
  );
}

function InsightCard({
  insight: i,
  canManage,
  onStatus,
}: {
  insight: Insight;
  canManage: boolean;
  onStatus: (id: string, status: InsightStatus) => void;
}) {
  const delta = i.payload?.delta_pct;
  return (
    <div className={`card insight-card ${sevClass(i.severity)}`} style={{ opacity: i.status === "dismissed" ? 0.6 : 1 }}>
      <div className="insight-top">
        <span className={`badge insight-sev ${sevClass(i.severity)}`}>{i.severity}</span>
        <span className="kind-chip">{KIND_LABEL[i.kind] ?? i.kind}</span>
        {i.is_hypothesis && <span className="badge badge-green hyp-pill">hypothesis</span>}
        {i.metric_key && <span className="muted mono" style={{ fontSize: 12 }}>{i.metric_key}</span>}
        {i.payload?.related_metric_key && (
          <span className="muted mono" style={{ fontSize: 12 }}>↔ {i.payload.related_metric_key}</span>
        )}
        {typeof delta === "number" && i.kind !== "correlation" && (
          <span className={`delta-chip ${delta >= 0 ? "up" : "down"}`}>
            {delta >= 0 ? "▲" : "▼"} {Math.abs(delta * 100).toFixed(1)}%
          </span>
        )}
        <span className="muted" style={{ marginLeft: "auto", fontSize: 12 }}>
          {timeAgo(i.detected_at)}
        </span>
      </div>
      <div className="insight-headline">{i.headline}</div>
      <p className="insight-detail">{i.detail}</p>
      {i.status !== "open" ? (
        <div className="insight-actions">
          <span className={`badge ${i.status === "confirmed" ? "badge-green" : ""}`}>{i.status}</span>
          {i.reviewed_by_name && <span className="muted" style={{ fontSize: 12 }}>by {i.reviewed_by_name}</span>}
          {canManage && (
            <button className="link-btn" onClick={() => onStatus(i.id, "open")}>
              Reopen
            </button>
          )}
        </div>
      ) : (
        canManage && (
          <div className="insight-actions">
            <button className="btn" onClick={() => onStatus(i.id, "confirmed")}>
              Confirm
            </button>
            <button className="link-btn" onClick={() => onStatus(i.id, "dismissed")}>
              Dismiss
            </button>
          </div>
        )
      )}
    </div>
  );
}

function TargetsPanel({
  metrics,
  targets,
  canManage,
  onChange,
}: {
  metrics: Metric[];
  targets: MetricTarget[];
  canManage: boolean;
  onChange: (t: MetricTarget[]) => void;
}) {
  const byMetric = useMemo(() => {
    const m: Record<string, MetricTarget> = {};
    for (const t of targets) m[t.metric_id] = t;
    return m;
  }, [targets]);

  if (metrics.length === 0) {
    return (
      <div className="card">
        <p className="muted" style={{ margin: 0 }}>
          Publish a metric in the Metric Catalog to set a target for it.
        </p>
      </div>
    );
  }

  return (
    <div className="card" style={{ padding: 0 }}>
      <table className="data">
        <thead>
          <tr>
            <th>Metric</th>
            <th>Target</th>
            {canManage && <th />}
          </tr>
        </thead>
        <tbody>
          {metrics.map((m) => (
            <TargetRow
              key={m.id}
              metric={m}
              target={byMetric[m.id]}
              canManage={canManage}
              onSaved={(t) => onChange([...targets.filter((x) => x.metric_id !== m.id), t])}
              onRemoved={() => onChange(targets.filter((x) => x.metric_id !== m.id))}
            />
          ))}
        </tbody>
      </table>
    </div>
  );
}

function TargetRow({
  metric,
  target,
  canManage,
  onSaved,
  onRemoved,
}: {
  metric: Metric;
  target?: MetricTarget;
  canManage: boolean;
  onSaved: (t: MetricTarget) => void;
  onRemoved: () => void;
}) {
  const [editing, setEditing] = useState(false);
  const [value, setValue] = useState(target ? String(target.target_value) : "");
  const [comparison, setComparison] = useState<"gte" | "lte">(target?.comparison ?? "gte");
  const [busy, setBusy] = useState(false);

  async function save() {
    const v = Number(value);
    if (Number.isNaN(v)) return;
    setBusy(true);
    const res = await api<{ target: MetricTarget }>(`/v1/metrics/${metric.id}/target`, {
      method: "PUT",
      body: JSON.stringify({ target_value: v, comparison }),
    });
    setBusy(false);
    if (res.ok && res.data) {
      onSaved(res.data.target);
      setEditing(false);
    }
  }

  async function remove() {
    const res = await api(`/v1/metrics/${metric.id}/target`, { method: "DELETE" });
    if (res.ok) {
      onRemoved();
      setValue("");
    }
  }

  return (
    <tr>
      <td>
        {metric.display_name}
        <div className="muted mono" style={{ fontSize: 11 }}>{metric.metric_key}</div>
      </td>
      <td>
        {editing ? (
          <span className="save-inline">
            <select
              className="select"
              style={{ width: 120 }}
              value={comparison}
              onChange={(e) => setComparison(e.target.value as "gte" | "lte")}
            >
              <option value="gte">at least</option>
              <option value="lte">at most</option>
            </select>
            <input
              className="input save-input"
              style={{ width: 120 }}
              placeholder="e.g. 300000"
              value={value}
              onChange={(e) => setValue(e.target.value)}
            />
          </span>
        ) : target ? (
          <span className="muted">
            {target.comparison === "gte" ? "at least" : "at most"}{" "}
            <span className="mono" style={{ color: "var(--text)" }}>{target.target_value.toLocaleString()}</span>
          </span>
        ) : (
          <span className="muted" style={{ fontSize: 13 }}>No target</span>
        )}
      </td>
      {canManage && (
        <td style={{ textAlign: "right", whiteSpace: "nowrap" }}>
          {editing ? (
            <>
              <button className="link-btn" disabled={busy} onClick={save}>
                {busy ? "Saving…" : "Save"}
              </button>
              {" · "}
              <button className="link-btn" onClick={() => setEditing(false)}>
                Cancel
              </button>
            </>
          ) : (
            <>
              <button className="link-btn" onClick={() => setEditing(true)}>
                {target ? "Edit" : "Set target"}
              </button>
              {target && (
                <>
                  {" · "}
                  <button className="link-btn" style={{ color: "var(--danger)" }} onClick={remove}>
                    Remove
                  </button>
                </>
              )}
            </>
          )}
        </td>
      )}
    </tr>
  );
}
