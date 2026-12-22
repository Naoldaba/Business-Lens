"use client";

import { useState } from "react";
import PageHeader from "@/components/PageHeader";
import { api } from "@/lib/client";
import type {
  Alert,
  AlertEvent,
  AlertComparison,
  AlertCadence,
  Metric,
  WeeklySummary,
} from "@/lib/api";

const COMPARISONS: { value: AlertComparison; label: string }[] = [
  { value: "gt", label: "is above" },
  { value: "gte", label: "is at or above" },
  { value: "lt", label: "is below" },
  { value: "lte", label: "is at or below" },
  { value: "eq", label: "equals" },
  { value: "neq", label: "is not" },
];

function compLabel(op: AlertComparison): string {
  return COMPARISONS.find((c) => c.value === op)?.label ?? op;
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

function fmtDate(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleDateString(undefined, { month: "short", day: "numeric", year: "numeric" });
}

export default function AlertsClient({
  alerts: initialAlerts,
  events: initialEvents,
  metrics,
  summary: initialSummary,
  canManage,
}: {
  alerts: Alert[];
  events: AlertEvent[];
  metrics: Metric[];
  summary: WeeklySummary | null;
  canManage: boolean;
}) {
  const [alerts, setAlerts] = useState(initialAlerts);
  const [events, setEvents] = useState(initialEvents);
  const [summary, setSummary] = useState(initialSummary);
  const [genBusy, setGenBusy] = useState(false);
  const publishedMetrics = metrics.filter((m) => m.status === "published");

  async function generateSummary() {
    setGenBusy(true);
    const res = await api<{ summary: WeeklySummary }>("/v1/summaries/weekly", { method: "POST" });
    setGenBusy(false);
    if (res.ok && res.data) setSummary(res.data.summary);
  }

  async function acknowledge(id: string) {
    const res = await api(`/v1/alerts/events/${id}/acknowledge`, { method: "POST" });
    if (res.ok) setEvents((prev) => prev.map((e) => (e.id === id ? { ...e, acknowledged: true } : e)));
  }

  async function toggleAlert(a: Alert) {
    const res = await api<{ alert: Alert }>(`/v1/alerts/${a.id}`, {
      method: "PATCH",
      body: JSON.stringify({ enabled: !a.enabled }),
    });
    if (res.ok && res.data) setAlerts((prev) => prev.map((x) => (x.id === a.id ? res.data!.alert : x)));
  }

  async function runAlert(a: Alert) {
    const res = await api<{ new_event: boolean }>(`/v1/alerts/${a.id}/run`, { method: "POST" });
    // Refresh the inbox if a new breach was recorded.
    if (res.ok && res.data?.new_event) {
      const e = await api<{ events: AlertEvent[] }>("/v1/alerts/events");
      if (e.ok && e.data) setEvents(e.data.events);
    }
  }

  async function removeAlert(id: string) {
    const res = await api(`/v1/alerts/${id}`, { method: "DELETE" });
    if (res.ok) setAlerts((prev) => prev.filter((a) => a.id !== id));
  }

  function onCreated(a: Alert) {
    setAlerts((prev) => [a, ...prev]);
  }

  const openBreaches = events.filter((e) => e.status === "breach" && !e.acknowledged).length;

  return (
    <div className="page analyst-page">
      <PageHeader
        title="Alerts & Summaries"
        subtitle="Subscribe a governed metric to a threshold and get an alert when it breaches. The weekly summary digests KPI movement with its sources."
        actions={
          canManage && (
            <button className="btn btn-primary" disabled={genBusy} onClick={generateSummary}>
              {genBusy ? "Generating…" : "Generate weekly summary"}
            </button>
          )
        }
      />

      {/* AI weekly summary banner */}
      <div className="card" style={{ marginBottom: 20 }}>
        {summary ? (
          <div className="summary-banner" style={{ padding: 0, border: "none", background: "none" }}>
            <div className="summary-head">
              <span className="badge badge-orange">AI Weekly Summary</span>
              <span className="muted mono" style={{ fontSize: 12 }}>
                {fmtDate(summary.period_start)} – {fmtDate(summary.period_end)}
              </span>
            </div>
            <div className="summary-headline">{summary.headline}</div>
            <p className="summary-text">{summary.summary}</p>
            {summary.payload?.metrics && summary.payload.metrics.length > 0 && (
              <div className="evidence-cols" style={{ marginTop: 8 }}>
                {summary.payload.metrics.map((m) => (
                  <span key={m.metric_key} className="field-chip">
                    {m.display_name}
                    {m.delta_pct !== undefined
                      ? ` ${m.delta_pct >= 0 ? "▲" : "▼"} ${Math.abs(m.delta_pct * 100).toFixed(1)}%`
                      : ""}
                  </span>
                ))}
              </div>
            )}
          </div>
        ) : (
          <p className="muted" style={{ margin: 0 }}>
            No weekly summary yet.{" "}
            {canManage
              ? "Generate one to digest this week's KPI movement against the prior week."
              : "An admin or analyst can generate the weekly digest."}
          </p>
        )}
      </div>

      {/* Alerts inbox */}
      <div className="section-h">
        Alerts inbox
        {openBreaches > 0 && <span className="count" style={{ marginLeft: 8 }}>{openBreaches} open</span>}
      </div>
      {events.length === 0 ? (
        <div className="card">
          <p className="muted" style={{ margin: 0 }}>
            No alerts fired yet. When a subscribed metric breaches its threshold, the breach appears here.
          </p>
        </div>
      ) : (
        <div className="card" style={{ padding: 0 }}>
          <table className="data">
            <thead>
              <tr>
                <th>Alert</th>
                <th>Detail</th>
                <th>Metric</th>
                <th>When</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {events.map((e) => (
                <tr key={e.id} style={{ opacity: e.acknowledged ? 0.55 : 1 }}>
                  <td>
                    <span className={`badge ${e.status === "breach" ? "badge-orange" : "badge-green"}`}>
                      {e.status}
                    </span>{" "}
                    {e.alert_name}
                  </td>
                  <td className="muted">{e.message}</td>
                  <td className="mono">{e.metric_key || "—"}</td>
                  <td className="muted">{timeAgo(e.created_at)}</td>
                  <td style={{ textAlign: "right" }}>
                    {!e.acknowledged ? (
                      <button className="link-btn" onClick={() => acknowledge(e.id)}>
                        Acknowledge
                      </button>
                    ) : (
                      <span className="muted" style={{ fontSize: 12 }}>
                        ✓ acknowledged
                      </span>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      {/* Subscriptions */}
      <div className="section-h">KPI subscriptions</div>
      {canManage && (
        <CreateAlert metrics={publishedMetrics} onCreated={onCreated} />
      )}
      {alerts.length === 0 ? (
        <div className="card">
          <p className="muted" style={{ margin: 0 }}>
            No subscriptions yet.
            {canManage ? " Create one above to watch a governed metric." : ""}
          </p>
        </div>
      ) : (
        <div className="card" style={{ padding: 0 }}>
          <table className="data">
            <thead>
              <tr>
                <th>Subscription</th>
                <th>Condition</th>
                <th>Cadence</th>
                <th>Last value</th>
                <th>Status</th>
                {canManage && <th />}
              </tr>
            </thead>
            <tbody>
              {alerts.map((a) => (
                <tr key={a.id}>
                  <td>
                    {a.name}
                    <div className="muted mono" style={{ fontSize: 11 }}>
                      {a.metric_key}
                    </div>
                  </td>
                  <td className="muted">
                    {compLabel(a.comparison)} <span className="mono">{a.threshold}</span>
                  </td>
                  <td className="muted">{a.cadence}</td>
                  <td className="num mono">{a.last_value ?? "—"}</td>
                  <td>
                    <span className={`badge ${a.enabled ? "badge-green" : ""}`}>
                      {a.enabled ? "active" : "paused"}
                    </span>
                  </td>
                  {canManage && (
                    <td style={{ textAlign: "right", whiteSpace: "nowrap" }}>
                      <button className="link-btn" onClick={() => runAlert(a)} title="Evaluate now">
                        Run
                      </button>
                      {" · "}
                      <button className="link-btn" onClick={() => toggleAlert(a)}>
                        {a.enabled ? "Pause" : "Resume"}
                      </button>
                      {" · "}
                      <button className="link-btn" style={{ color: "var(--danger)" }} onClick={() => removeAlert(a.id)}>
                        Delete
                      </button>
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}

function CreateAlert({
  metrics,
  onCreated,
}: {
  metrics: Metric[];
  onCreated: (a: Alert) => void;
}) {
  const [open, setOpen] = useState(false);
  const [metricId, setMetricId] = useState(metrics[0]?.id ?? "");
  const [comparison, setComparison] = useState<AlertComparison>("lt");
  const [threshold, setThreshold] = useState("");
  const [cadence, setCadence] = useState<AlertCadence>("daily");
  const [recipients, setRecipients] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function submit() {
    if (!metricId) {
      setError("Choose a metric");
      return;
    }
    const t = Number(threshold);
    if (Number.isNaN(t)) {
      setError("Threshold must be a number");
      return;
    }
    setBusy(true);
    setError(null);
    const res = await api<{ alert: Alert }>("/v1/alerts", {
      method: "POST",
      body: JSON.stringify({
        metric_id: metricId,
        comparison,
        threshold: t,
        cadence,
        recipients: recipients.split(",").map((s) => s.trim()).filter(Boolean),
      }),
    });
    setBusy(false);
    if (res.ok && res.data) {
      onCreated(res.data.alert);
      setOpen(false);
      setThreshold("");
      setRecipients("");
    } else {
      setError(res.error ?? "Could not create alert");
    }
  }

  if (metrics.length === 0) {
    return (
      <div className="card" style={{ marginBottom: 16 }}>
        <p className="muted" style={{ margin: 0 }}>
          Publish a metric in the Metric Catalog to subscribe to it.
        </p>
      </div>
    );
  }

  if (!open) {
    return (
      <button className="btn btn-primary" style={{ marginBottom: 16 }} onClick={() => setOpen(true)}>
        + New subscription
      </button>
    );
  }

  return (
    <div className="card add-tile" style={{ marginBottom: 16 }}>
      <div className="add-tile-grid">
        <div className="field" style={{ margin: 0 }}>
          <label>Metric</label>
          <select className="select" value={metricId} onChange={(e) => setMetricId(e.target.value)}>
            {metrics.map((m) => (
              <option key={m.id} value={m.id}>
                {m.display_name} ({m.metric_key})
              </option>
            ))}
          </select>
        </div>
        <div className="field" style={{ margin: 0 }}>
          <label>Condition</label>
          <select className="select" value={comparison} onChange={(e) => setComparison(e.target.value as AlertComparison)}>
            {COMPARISONS.map((c) => (
              <option key={c.value} value={c.value}>
                {c.label}
              </option>
            ))}
          </select>
        </div>
        <div className="field" style={{ margin: 0 }}>
          <label>Threshold</label>
          <input className="input" placeholder="e.g. 0.95" value={threshold} onChange={(e) => setThreshold(e.target.value)} />
        </div>
        <div className="field" style={{ margin: 0 }}>
          <label>Cadence</label>
          <select className="select" value={cadence} onChange={(e) => setCadence(e.target.value as AlertCadence)}>
            <option value="hourly">Hourly</option>
            <option value="daily">Daily</option>
            <option value="weekly">Weekly</option>
          </select>
        </div>
        <div className="field" style={{ margin: 0 }}>
          <label>Recipients (emails, optional)</label>
          <input
            className="input"
            placeholder="ops@acme.com, cfo@acme.com"
            value={recipients}
            onChange={(e) => setRecipients(e.target.value)}
          />
        </div>
      </div>
      {error && <p className="error">{error}</p>}
      <div className="add-tile-foot">
        <button className="btn btn-primary" disabled={busy} onClick={submit}>
          {busy ? "Creating…" : "Create subscription"}
        </button>
        <button className="btn" onClick={() => setOpen(false)}>
          Cancel
        </button>
      </div>
    </div>
  );
}
