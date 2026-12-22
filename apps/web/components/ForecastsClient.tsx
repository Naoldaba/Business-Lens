"use client";

import { useMemo, useState } from "react";
import PageHeader from "@/components/PageHeader";
import ForecastChart from "@/components/ForecastChart";
import { api } from "@/lib/client";
import type {
  Forecast,
  ForecastContent,
  ForecastDetail,
  ForecastGrain,
  Metric,
} from "@/lib/api";

const GRAINS: ForecastGrain[] = ["day", "week", "month", "quarter", "year"];
const CONFIDENCES = [
  { v: 0.8, label: "80%" },
  { v: 0.9, label: "90%" },
  { v: 0.95, label: "95%" },
];

function fmtValue(v: number, format?: string): string {
  if (format === "percent") return `${(v * 100).toFixed(1)}%`;
  const prefix = format === "currency" ? "$" : "";
  const a = Math.abs(v);
  if (a >= 1e9) return `${prefix}${(v / 1e9).toFixed(2)}B`;
  if (a >= 1e6) return `${prefix}${(v / 1e6).toFixed(2)}M`;
  if (a >= 1e3) return `${prefix}${(v / 1e3).toFixed(1)}K`;
  return `${prefix}${Number.isInteger(v) ? v : v.toFixed(2)}`;
}

export default function ForecastsClient({
  forecasts: initialForecasts,
  metrics,
  canManage,
}: {
  forecasts: Forecast[];
  metrics: Metric[];
  canManage: boolean;
}) {
  const forecastable = useMemo(
    () => metrics.filter((m) => m.status === "published" && m.definition?.time_column),
    [metrics],
  );

  const [forecasts, setForecasts] = useState(initialForecasts);
  const [metricId, setMetricId] = useState(forecastable[0]?.id ?? "");
  const [grain, setGrain] = useState<ForecastGrain>("month");
  const [horizon, setHorizon] = useState(6);
  const [confidence, setConfidence] = useState(0.8);
  const [adjustment, setAdjustment] = useState(0);

  const [result, setResult] = useState<ForecastContent | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [savedNote, setSavedNote] = useState<string | null>(null);

  // Detail of a selected saved forecast (its latest run + accuracy).
  const [detail, setDetail] = useState<ForecastDetail | null>(null);

  const selectedMetric = forecastable.find((m) => m.id === metricId);

  async function runPreview() {
    if (!metricId) return;
    setBusy(true);
    setError(null);
    setSavedNote(null);
    setDetail(null);
    const res = await api<{ status: string; forecast?: ForecastContent; error?: string }>(
      "/v1/forecasts/preview",
      {
        method: "POST",
        body: JSON.stringify({
          metric_id: metricId,
          grain,
          horizon,
          confidence,
          adjustment_pct: adjustment,
        }),
      },
    );
    setBusy(false);
    if (res.ok && res.data?.status === "ok" && res.data.forecast) {
      setResult(res.data.forecast);
    } else {
      setError(res.data?.error ?? res.error ?? "Forecast failed.");
    }
  }

  async function saveForecast() {
    if (!result || !metricId) return;
    const name = window.prompt(
      "Name this forecast",
      `${selectedMetric?.display_name ?? "Metric"} — ${horizon}-${grain} forecast`,
    );
    if (!name) return;
    const res = await api<{ forecast: Forecast }>("/v1/forecasts", {
      method: "POST",
      body: JSON.stringify({
        metric_id: metricId,
        name,
        grain,
        horizon,
        confidence,
        adjustment_pct: adjustment,
        cadence: "weekly",
      }),
    });
    if (res.ok && res.data) {
      setForecasts((prev) => [res.data!.forecast, ...prev]);
      setSavedNote(`Saved "${name}" — it will refresh weekly to build an accuracy record.`);
    } else {
      setError(res.error ?? "Could not save the forecast.");
    }
  }

  async function openForecast(f: Forecast) {
    setBusy(true);
    setError(null);
    setResult(null);
    setSavedNote(null);
    // Load its stored detail, and run a fresh projection so the chart is current.
    const [dres, pres] = await Promise.all([
      api<ForecastDetail>(`/v1/forecasts/${f.id}`),
      api<{ status: string; forecast?: ForecastContent }>("/v1/forecasts/preview", {
        method: "POST",
        body: JSON.stringify({
          metric_id: f.metric_id,
          grain: f.grain,
          horizon: f.horizon,
          confidence: f.confidence,
          adjustment_pct: f.adjustment_pct,
        }),
      }),
    ]);
    setBusy(false);
    setMetricId(f.metric_id);
    setGrain(f.grain);
    setHorizon(f.horizon);
    setConfidence(f.confidence);
    setAdjustment(f.adjustment_pct);
    if (dres.ok && dres.data) setDetail(dres.data);
    if (pres.ok && pres.data?.forecast) setResult(pres.data.forecast);
  }

  async function runSnapshot(f: Forecast) {
    const res = await api(`/v1/forecasts/${f.id}/run`, { method: "POST" });
    if (res.ok) {
      setSavedNote(`Snapshot generated for "${f.name}".`);
      const dres = await api<ForecastDetail>(`/v1/forecasts/${f.id}`);
      if (dres.ok && dres.data) setDetail(dres.data);
    }
  }

  async function deleteForecast(f: Forecast) {
    if (!window.confirm(`Delete forecast "${f.name}"?`)) return;
    const res = await api(`/v1/forecasts/${f.id}`, { method: "DELETE" });
    if (res.ok) {
      setForecasts((prev) => prev.filter((x) => x.id !== f.id));
      if (detail?.forecast.id === f.id) setDetail(null);
    }
  }

  return (
    <div className="page forecasts-page">
      <PageHeader
        title="Forecasting & What-If"
        subtitle="Project a governed metric forward with a confidence range. Adjust an assumption to simulate an outcome — every projection is an estimate, never a fact."
      />

      {/* Uncertainty framing — spec §10: forecasts are labelled estimates. */}
      <div className="card hypothesis-note">
        <span className="badge badge-green">
          <span className="dot" /> Estimates, not facts
        </span>
        <p className="muted" style={{ margin: "8px 0 0" }}>
          A forecast shows a <em>range</em> of likely outcomes, not a single certain number. The
          shaded band widens further out because uncertainty compounds. Treat the band and the
          best/worst scenarios — not the center line — as the forecast.
        </p>
      </div>

      {forecastable.length === 0 ? (
        <div className="card">
          <p className="muted" style={{ margin: 0 }}>
            No forecastable metrics yet. Publish a <strong>time-aware</strong> metric (one with a
            time column) in the Metric Catalog to forecast it.
          </p>
        </div>
      ) : (
        <div className="forecast-layout">
          {/* ---- Controls ---- */}
          <div className="card forecast-controls">
            <div className="section-h" style={{ marginTop: 0 }}>What-if simulator</div>
            <div className="field">
              <label htmlFor="fc-metric">Metric</label>
              <select
                id="fc-metric"
                className="select"
                value={metricId}
                onChange={(e) => setMetricId(e.target.value)}
              >
                {forecastable.map((m) => (
                  <option key={m.id} value={m.id}>
                    {m.display_name}
                  </option>
                ))}
              </select>
            </div>
            <div className="field">
              <label htmlFor="fc-grain">Granularity</label>
              <select
                id="fc-grain"
                className="select"
                value={grain}
                onChange={(e) => setGrain(e.target.value as ForecastGrain)}
              >
                {GRAINS.map((g) => (
                  <option key={g} value={g}>
                    {g}
                  </option>
                ))}
              </select>
            </div>
            <div className="field">
              <label htmlFor="fc-horizon">Horizon ({horizon} {grain}s ahead)</label>
              <input
                id="fc-horizon"
                className="input"
                type="range"
                min={1}
                max={24}
                value={horizon}
                onChange={(e) => setHorizon(Number(e.target.value))}
              />
            </div>
            <div className="field">
              <label>Confidence</label>
              <div className="segmented">
                {CONFIDENCES.map((c) => (
                  <button
                    key={c.v}
                    type="button"
                    className={`seg${confidence === c.v ? " on" : ""}`}
                    onClick={() => setConfidence(c.v)}
                  >
                    {c.label}
                  </button>
                ))}
              </div>
            </div>
            <div className="field">
              <label htmlFor="fc-adj">
                What-if adjustment: <span className="mono">{adjustment > 0 ? "+" : ""}{adjustment}%</span>
              </label>
              <input
                id="fc-adj"
                className="input"
                type="range"
                min={-50}
                max={50}
                step={5}
                value={adjustment}
                onChange={(e) => setAdjustment(Number(e.target.value))}
              />
              <span className="muted" style={{ fontSize: 12 }}>
                Simulate a better/worse trajectory by shifting the expected path by this much at the
                horizon.
              </span>
            </div>
            <div style={{ display: "flex", gap: 8, marginTop: 4 }}>
              <button className="btn btn-primary" disabled={busy || !metricId} onClick={runPreview}>
                {busy ? "Projecting…" : "Run forecast"}
              </button>
              {canManage && result?.ok && (
                <button className="btn" onClick={saveForecast}>
                  ★ Save
                </button>
              )}
            </div>
            {savedNote && <p className="ok" style={{ marginTop: 10 }}>{savedNote}</p>}
            {error && <p className="err" style={{ marginTop: 10, color: "var(--danger)" }}>{error}</p>}
          </div>

          {/* ---- Result ---- */}
          <div className="forecast-result">
            {!result ? (
              <div className="card">
                <p className="muted" style={{ margin: 0 }}>
                  Choose a metric and run a forecast to see its projected range and scenarios.
                </p>
              </div>
            ) : !result.ok ? (
              <div className="card">
                <div className="section-h" style={{ marginTop: 0 }}>Cannot forecast yet</div>
                <p className="muted" style={{ margin: 0 }}>{result.reason}</p>
              </div>
            ) : (
              <ForecastResultView result={result} detail={detail} />
            )}
          </div>
        </div>
      )}

      {/* ---- Saved forecasts ---- */}
      <div className="section-h">Saved forecasts</div>
      {forecasts.length === 0 ? (
        <div className="card">
          <p className="muted" style={{ margin: 0 }}>
            No saved forecasts. Run a projection above and save it to track its accuracy over time.
          </p>
        </div>
      ) : (
        <div className="card" style={{ padding: 0 }}>
          <table className="data">
            <thead>
              <tr>
                <th>Forecast</th>
                <th>Metric</th>
                <th>Horizon</th>
                <th>Accuracy</th>
                <th>Cadence</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {forecasts.map((f) => (
                <tr key={f.id}>
                  <td>
                    <button className="link-btn" onClick={() => openForecast(f)}>
                      {f.name}
                    </button>
                  </td>
                  <td className="mono" style={{ fontSize: 12 }}>{f.metric_key}</td>
                  <td>{f.horizon} {f.grain}s</td>
                  <td>
                    {detail?.forecast.id === f.id && detail.accuracy?.available ? (
                      <span className="mono">±{detail.accuracy.mape?.toFixed(1)}%</span>
                    ) : (
                      <span className="muted" style={{ fontSize: 12 }}>open to view</span>
                    )}
                  </td>
                  <td>{f.cadence}</td>
                  <td style={{ textAlign: "right", whiteSpace: "nowrap" }}>
                    {canManage && (
                      <>
                        <button className="link-btn" onClick={() => runSnapshot(f)}>Snapshot</button>
                        {" · "}
                        <button
                          className="link-btn"
                          style={{ color: "var(--danger)" }}
                          onClick={() => deleteForecast(f)}
                        >
                          Delete
                        </button>
                      </>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}

function ForecastResultView({
  result,
  detail,
}: {
  result: ForecastContent;
  detail: ForecastDetail | null;
}) {
  const fmt = result.format;
  const scenarioOrder = ["worst", "expected", "best"] as const;
  const byName = Object.fromEntries(result.scenarios.map((s) => [s.name, s]));

  return (
    <>
      <div className="card">
        <div className="forecast-head">
          <div>
            <div className="forecast-title">{result.metric_name}</div>
            <div className="muted mono" style={{ fontSize: 12 }}>{result.metric_key}</div>
          </div>
          <span className="badge badge-orange">
            {result.method.replace(/_/g, " ")}
            {result.backtest_mape >= 0 ? ` · ±${result.backtest_mape.toFixed(1)}% back-test` : ""}
          </span>
        </div>
        <ForecastChart
          history={result.history}
          points={result.points}
          format={fmt}
          confidence={result.confidence}
        />
      </div>

      {/* Scenarios */}
      <div className="scenario-row">
        {scenarioOrder.map((name) => {
          const sc = byName[name];
          if (!sc) return null;
          return (
            <div key={name} className={`card scenario-tile scenario-${name}`}>
              <div className="scenario-name">{name}</div>
              <div className="scenario-final mono">{fmtValue(sc.final, fmt)}</div>
              <div className="scenario-note muted">{sc.note}</div>
            </div>
          );
        })}
      </div>

      {/* Accuracy track record (for a saved forecast) */}
      {detail?.accuracy && (
        <div className="card">
          <div className="section-h" style={{ marginTop: 0 }}>Forecast vs. actual</div>
          {detail.accuracy.available ? (
            <>
              <p className="muted" style={{ marginTop: 0 }}>
                Across {detail.accuracy.matched} elapsed period
                {detail.accuracy.matched === 1 ? "" : "s"}, past projections missed the actual by{" "}
                <span className="mono" style={{ color: "var(--text)" }}>
                  {detail.accuracy.mape?.toFixed(1)}%
                </span>{" "}
                on average.
              </p>
              <table className="data">
                <thead>
                  <tr>
                    <th>Period</th>
                    <th className="num">Predicted</th>
                    <th className="num">Actual</th>
                    <th className="num">Error</th>
                  </tr>
                </thead>
                <tbody>
                  {detail.accuracy.comparisons?.map((c) => (
                    <tr key={c.period}>
                      <td className="mono" style={{ fontSize: 12 }}>{c.period}</td>
                      <td className="num mono">{fmtValue(c.predicted, fmt)}</td>
                      <td className="num mono">{fmtValue(c.actual, fmt)}</td>
                      <td className="num mono" style={{ color: Math.abs(c.error_pct) > 0.15 ? "var(--danger)" : undefined }}>
                        {c.error_pct >= 0 ? "+" : ""}{(c.error_pct * 100).toFixed(1)}%
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </>
          ) : (
            <p className="muted" style={{ margin: 0 }}>{detail.accuracy.reason}</p>
          )}
        </div>
      )}

      {/* Assumptions & limitations */}
      <div className="card">
        <div className="section-h" style={{ marginTop: 0 }}>Assumptions &amp; limitations</div>
        <ul className="assumption-list">
          {result.assumptions.map((a, i) => (
            <li key={i}>{a}</li>
          ))}
        </ul>
      </div>
    </>
  );
}
