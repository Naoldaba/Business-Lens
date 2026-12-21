"use client";

import type { AnalystResult } from "@/lib/api";

// Renders a result's data as the right form for its shape (dataviz skill):
// a hero KPI for a single number, a single-series horizontal bar for
// magnitude-by-category, a single-series line for change-over-time, and a table
// otherwise. One data color (the design system's orange "data" hue); value and
// label text use text tokens, never the series color. `mode` lets the caller
// switch to the raw evidence rows (drill-through to the data behind the answer).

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

export default function AnalystResultView({
  result,
  mode = "chart",
}: {
  result: AnalystResult;
  mode?: "chart" | "rows";
}) {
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

  // Evidence drill-through: always show the underlying rows as a table.
  if (mode === "rows") {
    return <DataTable columns={columns} rows={rows} valueCol={valueCol} />;
  }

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

  // Line: change over time (single series → one color, direct-labeled end point).
  if (chart === "line" && valueCol && labelCol && rows.length > 1) {
    return (
      <LineChart
        points={rows.map((r) => ({
          label: String(r[labelCol] ?? "—"),
          value: toNumber(r[valueCol]) ?? 0,
        }))}
        valueCol={valueCol}
        labelCol={labelCol}
      />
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

  // Table fallback.
  return <DataTable columns={columns} rows={rows} valueCol={valueCol} />;
}

function DataTable({
  columns,
  rows,
  valueCol,
}: {
  columns: string[];
  rows: Record<string, unknown>[];
  valueCol: string | null;
}) {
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

// LineChart is a single-series time-series: a recessive grid, one 2px orange data
// line, >=8px markers with hover tooltips, and a direct value label at the last
// point. Axis text uses text tokens, never the series color (dataviz skill).
function LineChart({
  points,
  valueCol,
  labelCol,
}: {
  points: { label: string; value: number }[];
  valueCol: string;
  labelCol: string;
}) {
  const data = points.slice(0, 120);
  const W = 640;
  const H = 240;
  const padL = 56;
  const padR = 24;
  const padT = 18;
  const padB = 34;
  const plotW = W - padL - padR;
  const plotH = H - padT - padB;

  const values = data.map((d) => d.value);
  let min = Math.min(...values);
  let max = Math.max(...values);
  if (min === max) {
    // Flat series: pad so the line sits mid-plot.
    min = min === 0 ? -1 : min - Math.abs(min) * 0.1;
    max = max === 0 ? 1 : max + Math.abs(max) * 0.1;
  }
  const niceMin = Math.min(min, 0) === 0 && min > 0 ? 0 : min; // include baseline when natural

  const x = (i: number) => padL + (data.length === 1 ? plotW / 2 : (i / (data.length - 1)) * plotW);
  const y = (v: number) => padT + plotH - ((v - niceMin) / (max - niceMin || 1)) * plotH;

  const linePath = data.map((d, i) => `${i === 0 ? "M" : "L"}${x(i).toFixed(1)},${y(d.value).toFixed(1)}`).join(" ");
  const areaPath =
    `M${x(0).toFixed(1)},${(padT + plotH).toFixed(1)} ` +
    data.map((d, i) => `L${x(i).toFixed(1)},${y(d.value).toFixed(1)}`).join(" ") +
    ` L${x(data.length - 1).toFixed(1)},${(padT + plotH).toFixed(1)} Z`;

  // 4 recessive gridlines with value labels.
  const ticks = 4;
  const gridlines = Array.from({ length: ticks + 1 }, (_, i) => {
    const v = niceMin + ((max - niceMin) * i) / ticks;
    return { v, yy: y(v) };
  });

  // x-axis labels: first, middle, last to avoid crowding.
  const xlabelIdx = data.length <= 3 ? data.map((_, i) => i) : [0, Math.floor((data.length - 1) / 2), data.length - 1];

  const last = data[data.length - 1];

  return (
    <div className="linechart-wrap">
      <svg
        viewBox={`0 0 ${W} ${H}`}
        width="100%"
        preserveAspectRatio="xMidYMid meet"
        role="img"
        aria-label={`Line chart of ${valueCol} over ${labelCol}`}
        className="linechart"
      >
        {gridlines.map((g, i) => (
          <g key={i}>
            <line x1={padL} x2={W - padR} y1={g.yy} y2={g.yy} className="lc-grid" />
            <text x={padL - 8} y={g.yy + 3.5} textAnchor="end" className="lc-axis">
              {fmt(g.v)}
            </text>
          </g>
        ))}
        <path d={areaPath} className="lc-area" />
        <path d={linePath} className="lc-line" />
        {data.map((d, i) => (
          <circle key={i} cx={x(i)} cy={y(d.value)} r={3.5} className="lc-dot">
            <title>{`${d.label}: ${fmt(d.value)}`}</title>
          </circle>
        ))}
        {xlabelIdx.map((idx) => (
          <text key={idx} x={x(idx)} y={H - 12} textAnchor="middle" className="lc-axis">
            {data[idx].label}
          </text>
        ))}
        {/* Direct label at the last point (dataviz: selective direct labels). */}
        <text x={x(data.length - 1)} y={y(last.value) - 10} textAnchor="end" className="lc-endlabel">
          {fmt(last.value)}
        </text>
      </svg>
    </div>
  );
}
