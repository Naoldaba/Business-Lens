"use client";

import { useState } from "react";
import PageHeader from "@/components/PageHeader";
import AnalystResultView from "@/components/AnalystResult";
import { api } from "@/lib/client";
import type {
  Report,
  ReportTemplate,
  ReportRun,
  ReportSection,
  ReportRunSection,
  Metric,
  AnalystResult,
  TileSummaryData,
  Insight,
} from "@/lib/api";

function fmtDate(iso?: string): string {
  if (!iso) return "—";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleDateString(undefined, { month: "short", day: "numeric", year: "numeric" });
}

const CADENCE_LABEL: Record<string, string> = {
  manual: "On demand",
  daily: "Daily",
  weekly: "Weekly",
  monthly: "Monthly",
};

export default function ReportsClient({
  reports: initialReports,
  templates,
  metrics,
  canManage,
}: {
  reports: Report[];
  templates: ReportTemplate[];
  metrics: Metric[];
  canManage: boolean;
}) {
  const [reports, setReports] = useState(initialReports);
  const [selectedId, setSelectedId] = useState<string | null>(initialReports[0]?.id ?? null);
  const [creating, setCreating] = useState(false);

  const selected = reports.find((r) => r.id === selectedId) ?? null;

  function onCreated(report: Report) {
    setReports((prev) => [report, ...prev]);
    setSelectedId(report.id);
    setCreating(false);
  }

  function onDeleted(id: string) {
    setReports((prev) => prev.filter((r) => r.id !== id));
    setSelectedId((cur) => (cur === id ? null : cur));
  }

  return (
    <div className="page analyst-page">
      <PageHeader
        title="Reports Center"
        subtitle="Governed daily, weekly, and monthly reports — each section resolves live through the semantic layer and cites its data."
        actions={
          canManage && (
            <button className="btn btn-primary" onClick={() => setCreating((v) => !v)}>
              {creating ? "Close" : "+ New report"}
            </button>
          )
        }
      />

      {creating && canManage && (
        <CreateReport
          templates={templates}
          metrics={metrics.filter((m) => m.status === "published")}
          onCreated={onCreated}
          onCancel={() => setCreating(false)}
        />
      )}

      {reports.length === 0 ? (
        <div className="card">
          <p className="muted" style={{ margin: 0 }}>
            No reports yet.{" "}
            {canManage
              ? "Create one from a template or from scratch to generate a governed digest."
              : "An admin or analyst can author a report."}
          </p>
        </div>
      ) : (
        <div className="report-grid">
          <div className="report-list">
            {reports.map((r) => (
              <button
                key={r.id}
                className={`report-item${r.id === selectedId ? " active" : ""}`}
                onClick={() => setSelectedId(r.id)}
              >
                <span className="report-item-name">{r.name}</span>
                <span className="report-item-meta">
                  <span className="badge badge-orange" style={{ fontSize: 11 }}>{r.report_type}</span>
                  <span>{CADENCE_LABEL[r.cadence] ?? r.cadence}</span>
                  {!r.enabled && <span className="muted">· paused</span>}
                </span>
              </button>
            ))}
          </div>

          <div>
            {selected ? (
              <ReportDetail
                key={selected.id}
                report={selected}
                metrics={metrics}
                canManage={canManage}
                onDeleted={() => onDeleted(selected.id)}
              />
            ) : (
              <div className="card">
                <p className="muted" style={{ margin: 0 }}>Select a report to view it.</p>
              </div>
            )}
          </div>
        </div>
      )}
    </div>
  );
}

function ReportDetail({
  report,
  metrics,
  canManage,
  onDeleted,
}: {
  report: Report;
  metrics: Metric[];
  canManage: boolean;
  onDeleted: () => void;
}) {
  const [run, setRun] = useState<ReportRun | null>(null);
  const [loaded, setLoaded] = useState(false);
  const [busy, setBusy] = useState(false);
  const [note, setNote] = useState<string | null>(null);

  async function loadLatest() {
    const res = await api<{ runs: ReportRun[] }>(`/v1/reports/runs?report_id=${report.id}&limit=1`);
    setLoaded(true);
    if (res.ok && res.data && res.data.runs.length > 0) {
      const full = await api<{ run: ReportRun }>(`/v1/reports/runs/${res.data.runs[0].id}`);
      if (full.ok && full.data) setRun(full.data.run);
    }
  }

  // Lazy-load the latest run the first time the detail renders.
  if (!loaded) void loadLatest();

  async function runNow() {
    setBusy(true);
    setNote(null);
    const res = await api<{ status: string; run?: ReportRun; error?: string }>(
      `/v1/reports/${report.id}/run`,
      { method: "POST" },
    );
    setBusy(false);
    if (res.ok && res.data?.status === "generated" && res.data.run) {
      const full = await api<{ run: ReportRun }>(`/v1/reports/runs/${res.data.run.id}`);
      if (full.ok && full.data) setRun(full.data.run);
      setNote("Report generated.");
    } else {
      setNote(res.data?.error ?? res.error ?? "Generation failed.");
    }
  }

  async function remove() {
    const res = await api(`/v1/reports/${report.id}`, { method: "DELETE" });
    if (res.ok) onDeleted();
  }

  const metricName = (id?: string) => metrics.find((m) => m.id === id)?.display_name ?? id ?? "";

  return (
    <div className="card">
      <div className="page-header" style={{ marginBottom: 14 }}>
        <div>
          <h1 style={{ fontSize: 20 }}>{report.name}</h1>
          {report.description && <p className="subtitle">{report.description}</p>}
        </div>
        {canManage && (
          <div className="page-actions">
            <button className="btn btn-primary" disabled={busy} onClick={runNow}>
              {busy ? "Generating…" : "Run now"}
            </button>
            <button className="btn btn-danger" onClick={remove}>Delete</button>
          </div>
        )}
      </div>

      <div className="board-meta">
        <span className="badge badge-orange">{report.report_type}</span>
        <span className="badge">{CADENCE_LABEL[report.cadence] ?? report.cadence}</span>
        <span className="badge">{report.enabled ? "active" : "paused"}</span>
        <span className="muted" style={{ fontSize: 12 }}>
          Last run {fmtDate(report.last_run_at)}
        </span>
      </div>

      {/* Section outline */}
      <div className="report-section-title">Sections</div>
      <ul className="lineage-list" style={{ marginBottom: 16 }}>
        {report.sections.length === 0 && <li>No sections defined.</li>}
        {report.sections.map((sec, idx) => (
          <li key={idx}>
            {sec.type === "metric"
              ? `Metric — ${sec.title || metricName(sec.metric_id)}${sec.time_grain ? ` (${sec.time_grain} trend)` : ""}`
              : sec.type === "summary"
                ? "AI weekly summary"
                : sec.type === "insights"
                  ? "Open insights"
                  : `Heading — ${sec.title}`}
          </li>
        ))}
      </ul>

      {report.recipients.length > 0 && (
        <p className="muted" style={{ fontSize: 12, marginTop: -6, marginBottom: 14 }}>
          Delivers to: {report.recipients.join(", ")} (email delivery logged in dev)
        </p>
      )}

      {note && <p className="ok" style={{ marginBottom: 12 }}>{note}</p>}

      {/* Latest generated run */}
      {run ? (
        <div>
          <div className="report-section-title">
            Latest run · {run.content?.period_label ?? run.period_key}
          </div>
          <ReportRunView content={run.content} />
        </div>
      ) : loaded ? (
        <p className="muted" style={{ margin: 0 }}>
          No runs yet. {canManage ? "Use “Run now” to generate the first one." : ""}
        </p>
      ) : (
        <p className="muted" style={{ margin: 0 }}>Loading latest run…</p>
      )}
    </div>
  );
}

function ReportRunView({ content }: { content?: ReportRun["content"] }) {
  const sections = content?.sections ?? [];
  if (sections.length === 0) {
    return <p className="muted" style={{ margin: 0 }}>This run has no sections.</p>;
  }
  return (
    <div>
      {sections.map((sec, idx) => (
        <ReportSectionView key={idx} section={sec} />
      ))}
    </div>
  );
}

function ReportSectionView({ section }: { section: ReportRunSection }) {
  if (section.type === "heading") {
    return <div className="report-section-heading">{section.title}</div>;
  }
  return (
    <div className="report-section">
      {section.title && <div className="report-section-title">{section.title}</div>}
      {section.error ? (
        <p className="muted" style={{ margin: 0 }}>{section.error}</p>
      ) : section.type === "summary" ? (
        <SummaryBlock data={section.data as TileSummaryData} />
      ) : section.type === "insights" ? (
        <InsightsBlock data={section.data as { insights: Insight[] }} />
      ) : (
        <AnalystResultView result={section.data as AnalystResult} />
      )}
    </div>
  );
}

function SummaryBlock({ data }: { data?: TileSummaryData }) {
  if (!data) return <p className="muted" style={{ margin: 0 }}>No summary.</p>;
  return (
    <div className="summary-banner">
      <div className="summary-headline">{data.headline}</div>
      <p className="summary-text">{data.summary}</p>
    </div>
  );
}

function InsightsBlock({ data }: { data?: { insights: Insight[] } }) {
  const insights = data?.insights ?? [];
  if (insights.length === 0) {
    return <p className="muted" style={{ margin: 0 }}>No open insights for this period.</p>;
  }
  return (
    <div className="insight-list">
      {insights.map((i, idx) => (
        <div key={idx} className={`card insight-card insight-${i.severity}`}>
          <div className="insight-top">
            <span className={`badge insight-sev insight-${i.severity}`}>{i.severity}</span>
            {i.is_hypothesis && <span className="badge badge-green hyp-pill">hypothesis</span>}
            {i.metric_key && <span className="muted mono" style={{ fontSize: 12 }}>{i.metric_key}</span>}
          </div>
          <div className="insight-headline" style={{ fontSize: 14 }}>{i.headline}</div>
          <p className="insight-detail" style={{ margin: 0 }}>{i.detail}</p>
        </div>
      ))}
    </div>
  );
}

// ---------------------------------------------------------------- create form

function CreateReport({
  templates,
  metrics,
  onCreated,
  onCancel,
}: {
  templates: ReportTemplate[];
  metrics: Metric[];
  onCreated: (r: Report) => void;
  onCancel: () => void;
}) {
  const [name, setName] = useState("");
  const [reportType, setReportType] = useState<Report["report_type"]>("executive");
  const [cadence, setCadence] = useState<Report["cadence"]>("weekly");
  const [recipients, setRecipients] = useState("");
  const [includeSummary, setIncludeSummary] = useState(true);
  const [includeInsights, setIncludeInsights] = useState(true);
  const [metricIds, setMetricIds] = useState<string[]>([]);
  const [trend, setTrend] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  function applyTemplate(t: ReportTemplate) {
    setName(t.name);
    setReportType(t.report_type);
    setCadence(t.cadence);
    setIncludeSummary(t.sections.some((s) => s.type === "summary"));
    setIncludeInsights(t.sections.some((s) => s.type === "insights"));
  }

  function toggleMetric(id: string) {
    setMetricIds((prev) => (prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]));
  }

  function buildSections(): ReportSection[] {
    const sections: ReportSection[] = [{ type: "heading", title: name || "Report" }];
    if (includeSummary) sections.push({ type: "summary", title: "AI weekly summary" });
    for (const id of metricIds) {
      const m = metrics.find((x) => x.id === id);
      sections.push({
        type: "metric",
        title: m?.display_name ?? "",
        metric_id: id,
        ...(trend ? { time_grain: "month", chart_type: "line" } : {}),
      });
    }
    if (includeInsights) sections.push({ type: "insights", title: "Open insights" });
    return sections;
  }

  async function submit() {
    if (!name.trim()) {
      setError("Give the report a name");
      return;
    }
    setBusy(true);
    setError(null);
    const res = await api<{ report: Report }>("/v1/reports", {
      method: "POST",
      body: JSON.stringify({
        name: name.trim(),
        report_type: reportType,
        cadence,
        sections: buildSections(),
        recipients: recipients.split(",").map((s) => s.trim()).filter(Boolean),
      }),
    });
    setBusy(false);
    if (res.ok && res.data) onCreated(res.data.report);
    else setError(res.error ?? "Could not create report");
  }

  return (
    <div className="card add-tile" style={{ marginBottom: 18 }}>
      {templates.length > 0 && (
        <>
          <div className="report-section-title">Start from a template</div>
          <div className="followups" style={{ marginTop: 0, marginBottom: 14 }}>
            {templates.map((t) => (
              <button key={t.id} className="chip" title={t.description} onClick={() => applyTemplate(t)}>
                {t.name}
              </button>
            ))}
          </div>
        </>
      )}

      <div className="add-tile-grid">
        <div className="field" style={{ margin: 0 }}>
          <label>Name</label>
          <input className="input" placeholder="Executive Weekly" value={name} onChange={(e) => setName(e.target.value)} />
        </div>
        <div className="field" style={{ margin: 0 }}>
          <label>Type</label>
          <select className="select" value={reportType} onChange={(e) => setReportType(e.target.value as Report["report_type"])}>
            <option value="executive">Executive</option>
            <option value="department">Department</option>
            <option value="operational">Operational</option>
            <option value="custom">Custom</option>
          </select>
        </div>
        <div className="field" style={{ margin: 0 }}>
          <label>Cadence</label>
          <select className="select" value={cadence} onChange={(e) => setCadence(e.target.value as Report["cadence"])}>
            <option value="manual">On demand</option>
            <option value="daily">Daily</option>
            <option value="weekly">Weekly</option>
            <option value="monthly">Monthly</option>
          </select>
        </div>
        <div className="field" style={{ margin: 0 }}>
          <label>Recipients (emails, optional)</label>
          <input
            className="input"
            placeholder="cfo@acme.com, ops@acme.com"
            value={recipients}
            onChange={(e) => setRecipients(e.target.value)}
          />
        </div>
      </div>

      <div className="report-section-title" style={{ marginTop: 6 }}>Sections</div>
      <div className="followups" style={{ marginTop: 0, marginBottom: 12 }}>
        <label className="chip" style={{ cursor: "pointer" }}>
          <input type="checkbox" checked={includeSummary} onChange={(e) => setIncludeSummary(e.target.checked)} /> AI weekly summary
        </label>
        <label className="chip" style={{ cursor: "pointer" }}>
          <input type="checkbox" checked={includeInsights} onChange={(e) => setIncludeInsights(e.target.checked)} /> Open insights
        </label>
        <label className="chip" style={{ cursor: "pointer" }}>
          <input type="checkbox" checked={trend} onChange={(e) => setTrend(e.target.checked)} /> Metrics as monthly trends
        </label>
      </div>

      <div className="report-section-title">Governed metrics</div>
      {metrics.length === 0 ? (
        <p className="muted" style={{ fontSize: 13, margin: "0 0 12px" }}>
          Publish a metric to include it in a report.
        </p>
      ) : (
        <div className="followups" style={{ marginTop: 0, marginBottom: 14 }}>
          {metrics.map((m) => (
            <button
              key={m.id}
              className={`chip${metricIds.includes(m.id) ? " on" : ""}`}
              style={metricIds.includes(m.id) ? { borderColor: "var(--orange)", color: "var(--text)" } : undefined}
              onClick={() => toggleMetric(m.id)}
            >
              {metricIds.includes(m.id) ? "✓ " : ""}
              {m.display_name}
            </button>
          ))}
        </div>
      )}

      {error && <p className="error">{error}</p>}
      <div className="add-tile-foot">
        <button className="btn btn-primary" disabled={busy} onClick={submit}>
          {busy ? "Creating…" : "Create report"}
        </button>
        <button className="btn" onClick={onCancel}>Cancel</button>
      </div>
    </div>
  );
}
