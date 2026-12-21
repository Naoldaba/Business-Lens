"use client";

import type { AnalystResult } from "@/lib/api";

// Renders the result's data as the right form for its shape (dataviz skill):
// a single-series horizontal bar chart for magnitude-by-category, a hero KPI for
// a single number, and a table otherwise. One data color (the design system's
// orange "data" hue); value/label text use text tokens, never the series color.

function toNumber(v: unknown): number | null {
  if (typeof v === "number") return v;
  if (typeof v === "string" && v.trim() !== "" && !isNaN(Number(v))) return Number(v);
  return null;
}

function fmt(v: unknown): string {
  const n = toNumber(v);
  if (n === null) return v === null || v === undefined ? "—" : String(v);
  if (Number.isInteger(n)) return n.toLocaleString();
  return n.toLocaleString(undefined, { maximumFractionDigits: 2 });
}

function valueColumn(columns: string[]): string | null {
  if (columns.includes("value")) return "value";
  return columns.length ? columns[columns.length - 1] : null;
}

export default function AnalystResultView({ result }: { result: AnalystResult }) {
  const columns = result.columns ?? [];
  const rows = result.rows ?? [];
  const chart = result.chart_type ?? "table";

  if (rows.length === 0) {
    return (
      <p className="muted" style={{ margin: 0 }}>
        The query ran successfully and returned no rows.
      </p>
    );
  }

  const valueCol = valueColumn(columns);
  const labelCol = columns.find((c) => c !== valueCol) ?? null;

  // KPI: a single value (one row, a value column).
  if (chart === "kpi" && valueCol && rows.length === 1) {
    return (
      <div className="kpi" style={{ background: "var(--surface-2)" }}>
        <div className="kpi-label">{result.title || valueCol}</div>
        <div className="kpi-value">{fmt(rows[0][valueCol])}</div>
        {result.metrics_used && result.metrics_used.length > 0 && (
          <div className="kpi-sub mono">{result.metrics_used.join(", ")}</div>
        )}
      </div>
    );
  }

  // Bar: magnitude by category (single series → one color, direct value labels).
  if (chart === "bar" && valueCol && labelCol) {
    const data = rows
      .map((r) => ({ label: String(r[labelCol] ?? "—"), value: toNumber(r[valueCol]) ?? 0 }))
      .slice(0, 20);
    const max = Math.max(...data.map((d) => Math.abs(d.value)), 1);
    return (
      <div className="bars" role="img" aria-label={`Bar chart of ${valueCol} by ${labelCol}`}>
        {data.map((d, i) => (
          <div className="bar-row" key={i} title={`${d.label}: ${fmt(d.value)}`}>
            <div className="bar-label" title={d.label}>
              {d.label}
            </div>
            <div className="bar-track">
              <div
                className="bar-fill"
                style={{ width: `${Math.max((Math.abs(d.value) / max) * 100, 1.5)}%` }}
              />
            </div>
            <div className="bar-value mono">{fmt(d.value)}</div>
          </div>
        ))}
      </div>
    );
  }

  // Table fallback (and chart_type "table"/"line").
  return (
    <div className="table-scroll">
      <table className="data">
        <thead>
          <tr>
            {columns.map((c) => (
              <th key={c} className={c === valueCol ? "num" : undefined}>
                {c}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.slice(0, 100).map((r, i) => (
            <tr key={i}>
              {columns.map((c) => (
                <td key={c} className={toNumber(r[c]) !== null ? "num mono" : undefined}>
                  {fmt(r[c])}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
