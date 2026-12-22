"use client";

import type { ForecastPoint } from "@/lib/api";

// A forecast chart (dataviz skill): the actual history as one solid orange "data"
// line, the projected expected path as a dashed continuation, and the confidence
// range as a shaded band — so the eye reads the range, not a single line, as the
// forecast (spec §10). A vertical divider marks "now". Axis text uses text tokens,
// never the series color.

function humanize(v: number, format?: string): string {
  if (format === "percent") return `${trim((v * 100).toFixed(1))}%`;
  const prefix = format === "currency" ? "$" : "";
  const a = Math.abs(v);
  if (a >= 1_000_000_000) return `${prefix}${trim((v / 1e9).toFixed(2))}B`;
  if (a >= 1_000_000) return `${prefix}${trim((v / 1e6).toFixed(2))}M`;
  if (a >= 1_000) return `${prefix}${trim((v / 1e3).toFixed(1))}K`;
  if (Number.isInteger(v)) return `${prefix}${v}`;
  return `${prefix}${trim(v.toFixed(2))}`;
}
function trim(s: string): string {
  return s.includes(".") ? s.replace(/0+$/, "").replace(/\.$/, "") : s;
}
function shortPeriod(p: string): string {
  const d = new Date(p);
  if (!Number.isNaN(d.getTime())) {
    return d.toLocaleDateString(undefined, { month: "short", year: "2-digit" });
  }
  return p.length > 7 ? p.slice(0, 7) : p;
}

export default function ForecastChart({
  history,
  points,
  format,
  confidence,
}: {
  history: { period: string; value: number }[];
  points: ForecastPoint[];
  format?: string;
  confidence: number;
}) {
  const hist = history.slice(-24);
  if (hist.length === 0 && points.length === 0) {
    return <p className="muted">No data to chart.</p>;
  }

  const W = 680;
  const H = 280;
  const padL = 60;
  const padR = 56;
  const padT = 18;
  const padB = 36;
  const plotW = W - padL - padR;
  const plotH = H - padT - padB;

  const n = hist.length + points.length;
  const allVals = [
    ...hist.map((h) => h.value),
    ...points.flatMap((p) => [p.lower, p.upper, p.expected]),
  ];
  let min = Math.min(...allVals);
  let max = Math.max(...allVals);
  if (min === max) {
    min = min === 0 ? -1 : min - Math.abs(min) * 0.1;
    max = max === 0 ? 1 : max + Math.abs(max) * 0.1;
  }
  const niceMin = min > 0 ? 0 : min; // include the baseline when natural

  const x = (i: number) => padL + (n <= 1 ? plotW / 2 : (i / (n - 1)) * plotW);
  const y = (v: number) => padT + plotH - ((v - niceMin) / (max - niceMin || 1)) * plotH;

  // History line.
  const histPath = hist
    .map((h, i) => `${i === 0 ? "M" : "L"}${x(i).toFixed(1)},${y(h.value).toFixed(1)}`)
    .join(" ");

  // Forecast line starts at the last history point (continuity).
  const anchorIdx = hist.length - 1;
  const fStartIdx = hist.length;
  const expectedPts: [number, number][] = [];
  if (anchorIdx >= 0) expectedPts.push([x(anchorIdx), y(hist[anchorIdx].value)]);
  points.forEach((p, i) => expectedPts.push([x(fStartIdx + i), y(p.expected)]));
  const expectedPath = expectedPts
    .map(([px, py], i) => `${i === 0 ? "M" : "L"}${px.toFixed(1)},${py.toFixed(1)}`)
    .join(" ");

  // Confidence band polygon (upper forward, lower back), anchored at the last actual.
  const upper: [number, number][] = [];
  const lower: [number, number][] = [];
  if (anchorIdx >= 0) {
    upper.push([x(anchorIdx), y(hist[anchorIdx].value)]);
    lower.push([x(anchorIdx), y(hist[anchorIdx].value)]);
  }
  points.forEach((p, i) => {
    upper.push([x(fStartIdx + i), y(p.upper)]);
    lower.push([x(fStartIdx + i), y(p.lower)]);
  });
  const bandPath =
    upper.map(([px, py], i) => `${i === 0 ? "M" : "L"}${px.toFixed(1)},${py.toFixed(1)}`).join(" ") +
    " " +
    lower
      .slice()
      .reverse()
      .map(([px, py]) => `L${px.toFixed(1)},${py.toFixed(1)}`)
      .join(" ") +
    " Z";

  const ticks = 4;
  const gridlines = Array.from({ length: ticks + 1 }, (_, i) => {
    const v = niceMin + ((max - niceMin) * i) / ticks;
    return { v, yy: y(v) };
  });

  // x labels: first, the "now" boundary, and last.
  const labelIdx = new Set<number>([0, Math.max(0, anchorIdx), n - 1]);
  const combined = [...hist.map((h) => h.period), ...points.map((p) => p.period)];

  const dividerX = anchorIdx >= 0 ? x(anchorIdx) : padL;
  const lastPoint = points[points.length - 1];

  return (
    <div className="forecast-chart-wrap">
      <svg
        viewBox={`0 0 ${W} ${H}`}
        width="100%"
        preserveAspectRatio="xMidYMid meet"
        role="img"
        aria-label={`Forecast chart: ${hist.length} actual periods and ${points.length} projected periods with a ${Math.round(
          confidence * 100,
        )}% confidence range`}
        className="forecast-chart"
      >
        {gridlines.map((g, i) => (
          <g key={i}>
            <line x1={padL} x2={W - padR} y1={g.yy} y2={g.yy} className="lc-grid" />
            <text x={padL - 8} y={g.yy + 3.5} textAnchor="end" className="lc-axis">
              {humanize(g.v, format)}
            </text>
          </g>
        ))}

        {/* confidence band */}
        {points.length > 0 && <path d={bandPath} className="fc-band" />}

        {/* "now" divider */}
        <line x1={dividerX} x2={dividerX} y1={padT} y2={padT + plotH} className="fc-divider" />
        <text x={dividerX + 4} y={padT + 10} className="fc-now">
          now
        </text>

        {/* history */}
        <path d={histPath} className="lc-line" />
        {/* forecast expected (dashed) */}
        <path d={expectedPath} className="fc-expected" />

        {hist.map((h, i) => (
          <circle key={`h${i}`} cx={x(i)} cy={y(h.value)} r={3} className="lc-dot">
            <title>{`${shortPeriod(h.period)} (actual): ${humanize(h.value, format)}`}</title>
          </circle>
        ))}
        {points.map((p, i) => (
          <circle key={`f${i}`} cx={x(fStartIdx + i)} cy={y(p.expected)} r={3} className="fc-dot">
            <title>
              {`${shortPeriod(p.period)} (projected): ${humanize(p.expected, format)} — range ${humanize(
                p.lower,
                format,
              )} to ${humanize(p.upper, format)}`}
            </title>
          </circle>
        ))}

        {[...labelIdx].map((idx) => (
          <text key={idx} x={x(idx)} y={H - 12} textAnchor="middle" className="lc-axis">
            {shortPeriod(combined[idx] ?? "")}
          </text>
        ))}

        {lastPoint && (
          <text
            x={x(n - 1)}
            y={y(lastPoint.expected) - 10}
            textAnchor="end"
            className="lc-endlabel"
          >
            {humanize(lastPoint.expected, format)}
          </text>
        )}
      </svg>
      <div className="fc-legend">
        <span className="fc-legend-item">
          <span className="fc-swatch fc-swatch-line" /> Actual
        </span>
        <span className="fc-legend-item">
          <span className="fc-swatch fc-swatch-dashed" /> Expected (projected)
        </span>
        <span className="fc-legend-item">
          <span className="fc-swatch fc-swatch-band" /> {Math.round(confidence * 100)}% range
        </span>
      </div>
    </div>
  );
}
