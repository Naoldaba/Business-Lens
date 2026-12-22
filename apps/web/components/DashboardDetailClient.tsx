"use client";

import { useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import PageHeader from "@/components/PageHeader";
import AnalystResultView from "@/components/AnalystResult";
import { api } from "@/lib/client";
import type {
  DashboardDetail,
  Dashboard,
  DashboardTile,
  Metric,
  SavedAnalysis,
  AnalystResult,
  TileSummaryData,
  TileType,
  TileWidth,
} from "@/lib/api";

const WIDTHS: TileWidth[] = ["third", "half", "full"];

// Board-level time ranges (Phase 10 cross-filter): one control reframes every
// metric tile on the board.
const TIME_RANGES: { value: string; label: string }[] = [
  { value: "all", label: "All time" },
  { value: "last_30d", label: "Last 30 days" },
  { value: "last_90d", label: "Last 90 days" },
  { value: "last_6m", label: "Last 6 months" },
  { value: "last_12m", label: "Last 12 months" },
  { value: "ytd", label: "Year to date" },
];

function isSummaryData(d: unknown): d is TileSummaryData {
  return !!d && typeof d === "object" && "headline" in (d as object);
}

export default function DashboardDetailClient({
  detail,
  canManage,
  metrics,
  analyses,
}: {
  detail: DashboardDetail;
  canManage: boolean;
  metrics: Metric[];
  analyses: SavedAnalysis[];
}) {
  const router = useRouter();
  const [dashboard, setDashboard] = useState<Dashboard>(detail.dashboard);
  const [tiles, setTiles] = useState<DashboardTile[]>(detail.tiles);
  const [adding, setAdding] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const initialRange =
    typeof detail.dashboard.filters?.time_range === "string"
      ? (detail.dashboard.filters.time_range as string)
      : "all";
  const [timeRange, setTimeRange] = useState(initialRange);
  const [rangeBusy, setRangeBusy] = useState(false);

  const publishedMetrics = metrics.filter((m) => m.status === "published");

  // Changing the board time range persists it, then re-resolves every tile under
  // the new window in a single round trip (business rows stay in the Go plane).
  async function changeTimeRange(next: string) {
    setTimeRange(next);
    setRangeBusy(true);
    setError(null);
    const patch = await api<{ dashboard: Dashboard }>(`/v1/dashboards/${dashboard.id}`, {
      method: "PATCH",
      body: JSON.stringify({ filters: { time_range: next } }),
    });
    if (!patch.ok) {
      setRangeBusy(false);
      setError(patch.error ?? "Could not apply the time range");
      return;
    }
    const res = await api<{ dashboard: Dashboard; tiles: DashboardTile[] }>(
      `/v1/dashboards/${dashboard.id}`,
    );
    setRangeBusy(false);
    if (res.ok && res.data) {
      setDashboard(res.data.dashboard);
      setTiles(res.data.tiles);
    }
  }

  async function toggleShare() {
    const next = dashboard.visibility === "org" ? "private" : "org";
    setBusy(true);
    const res = await api<{ dashboard: Dashboard }>(`/v1/dashboards/${dashboard.id}`, {
      method: "PATCH",
      body: JSON.stringify({ visibility: next }),
    });
    setBusy(false);
    if (res.ok && res.data) setDashboard(res.data.dashboard);
    else setError(res.error ?? "Could not update sharing");
  }

  async function removeTile(id: string) {
    const res = await api(`/v1/dashboards/${dashboard.id}/tiles/${id}`, { method: "DELETE" });
    if (res.ok) setTiles((prev) => prev.filter((t) => t.id !== id));
  }

  async function cycleWidth(tile: DashboardTile) {
    const next = WIDTHS[(WIDTHS.indexOf(tile.width) + 1) % WIDTHS.length];
    setTiles((prev) => prev.map((t) => (t.id === tile.id ? { ...t, width: next } : t)));
    await api(`/v1/dashboards/${dashboard.id}/tiles/${tile.id}`, {
      method: "PATCH",
      body: JSON.stringify({ width: next }),
    });
  }

  async function move(index: number, dir: -1 | 1) {
    const to = index + dir;
    if (to < 0 || to >= tiles.length) return;
    const next = [...tiles];
    [next[index], next[to]] = [next[to], next[index]];
    setTiles(next);
    await api(`/v1/dashboards/${dashboard.id}/tiles/reorder`, {
      method: "POST",
      body: JSON.stringify({ tile_ids: next.map((t) => t.id) }),
    });
  }

  async function deleteBoard() {
    if (!confirm(`Delete dashboard "${dashboard.name}"? This cannot be undone.`)) return;
    const res = await api(`/v1/dashboards/${dashboard.id}`, { method: "DELETE" });
    if (res.ok) router.push("/dashboards");
  }

  function onTileAdded(tile: DashboardTile) {
    setTiles((prev) => [...prev, tile]);
    setAdding(false);
  }

  return (
    <div className="page analyst-page">
      <PageHeader
        title={dashboard.name}
        subtitle={dashboard.description || "Governed board — every tile resolves through the semantic layer."}
        actions={
          <div className="page-actions">
            <Link className="btn" href="/dashboards">
              ← All boards
            </Link>
            {canManage && (
              <>
                <button className="btn" disabled={busy} onClick={toggleShare}>
                  {dashboard.visibility === "org" ? "Make private" : "Share to org"}
                </button>
                <button className="btn btn-primary" onClick={() => setAdding((v) => !v)}>
                  + Add tile
                </button>
              </>
            )}
          </div>
        }
      />

      <div className="board-meta">
        <span className={`badge ${dashboard.visibility === "org" ? "badge-green" : ""}`}>
          <span className="dot" /> {dashboard.visibility === "org" ? "Shared within org" : "Private draft"}
        </span>
        <span className="badge mono">{tiles.length} tiles</span>
        <span className="save-inline" style={{ marginLeft: "auto" }}>
          <label className="muted" style={{ fontSize: 12 }} htmlFor="board-range">
            Time range
          </label>
          <select
            id="board-range"
            className="select"
            style={{ padding: "5px 9px", fontSize: 13 }}
            value={timeRange}
            disabled={rangeBusy}
            onChange={(e) => changeTimeRange(e.target.value)}
          >
            {TIME_RANGES.map((r) => (
              <option key={r.value} value={r.value}>
                {r.label}
              </option>
            ))}
          </select>
        </span>
        {canManage && (
          <button className="link-btn" style={{ color: "var(--danger)" }} onClick={deleteBoard}>
            Delete board
          </button>
        )}
      </div>

      {error && <p className="error">{error}</p>}

      {adding && canManage && (
        <AddTilePanel
          dashboardId={dashboard.id}
          metrics={publishedMetrics}
          analyses={analyses}
          onAdded={onTileAdded}
          onCancel={() => setAdding(false)}
        />
      )}

      {tiles.length === 0 ? (
        <div className="card">
          <p className="muted" style={{ margin: 0 }}>
            This board has no tiles yet.
            {canManage ? " Use “Add tile” to pin a KPI, chart, saved analysis, or the weekly summary." : ""}
          </p>
        </div>
      ) : (
        <div className="tile-grid">
          {tiles.map((tile, i) => (
            <TileView
              key={tile.id}
              tile={tile}
              index={i}
              count={tiles.length}
              canManage={canManage}
              onRemove={() => removeTile(tile.id)}
              onWidth={() => cycleWidth(tile)}
              onMove={(dir) => move(i, dir)}
            />
          ))}
        </div>
      )}
    </div>
  );
}

function TileView({
  tile,
  index,
  count,
  canManage,
  onRemove,
  onWidth,
  onMove,
}: {
  tile: DashboardTile;
  index: number;
  count: number;
  canManage: boolean;
  onRemove: () => void;
  onWidth: () => void;
  onMove: (dir: -1 | 1) => void;
}) {
  // Summary tiles render as a full-width banner regardless of width.
  if (tile.tile_type === "summary") {
    return (
      <div className="tile tile-full">
        <SummaryBanner data={tile.data} />
        {canManage && <TileTools tile={tile} index={index} count={count} onRemove={onRemove} onWidth={onWidth} onMove={onMove} hideWidth />}
      </div>
    );
  }

  const data = tile.data as AnalystResult | undefined;
  const isKpi = tile.tile_type === "kpi";

  return (
    <div className={`tile tile-${tile.width}`}>
      <div className="tile-head">
        <div>
          <div className="tile-title">{tile.title || data?.title || tile.metric_key || "Tile"}</div>
          {tile.subtitle && <div className="tile-subtitle">{tile.subtitle}</div>}
        </div>
        {tile.metric_key && <span className="badge mono">{tile.metric_key}</span>}
      </div>

      <div className={isKpi ? "" : "tile-body"}>
        {!data || data.status === "error" ? (
          <p className="muted" style={{ margin: 0, fontSize: 13 }}>
            {data?.error ?? "This tile’s data is unavailable."}
          </p>
        ) : (
          <AnalystResultView result={data} />
        )}
      </div>

      {canManage && <TileTools tile={tile} index={index} count={count} onRemove={onRemove} onWidth={onWidth} onMove={onMove} />}
    </div>
  );
}

function TileTools({
  tile,
  index,
  count,
  onRemove,
  onWidth,
  onMove,
  hideWidth,
}: {
  tile: DashboardTile;
  index: number;
  count: number;
  onRemove: () => void;
  onWidth: () => void;
  onMove: (dir: -1 | 1) => void;
  hideWidth?: boolean;
}) {
  return (
    <div className="tile-tools">
      <button className="link-btn" disabled={index === 0} onClick={() => onMove(-1)} title="Move earlier">
        ↑
      </button>
      <button className="link-btn" disabled={index === count - 1} onClick={() => onMove(1)} title="Move later">
        ↓
      </button>
      {!hideWidth && (
        <button className="link-btn" onClick={onWidth} title="Resize">
          {tile.width}
        </button>
      )}
      <button className="link-btn" style={{ color: "var(--danger)" }} onClick={onRemove}>
        Remove
      </button>
    </div>
  );
}

function SummaryBanner({ data }: { data?: DashboardTile["data"] }) {
  if (!isSummaryData(data)) {
    return (
      <p className="muted" style={{ margin: 0 }}>
        No weekly summary generated yet. Generate one from the Alerts page.
      </p>
    );
  }
  const period = `${fmtDate(data.period_start)} – ${fmtDate(data.period_end)}`;
  return (
    <div className="summary-banner">
      <div className="summary-head">
        <span className="badge badge-orange">AI Weekly Summary</span>
        <span className="muted mono" style={{ fontSize: 12 }}>
          {period}
        </span>
      </div>
      <div className="summary-headline">{data.headline}</div>
      <p className="summary-text">{data.summary}</p>
    </div>
  );
}

function AddTilePanel({
  dashboardId,
  metrics,
  analyses,
  onAdded,
  onCancel,
}: {
  dashboardId: string;
  metrics: Metric[];
  analyses: SavedAnalysis[];
  onAdded: (tile: DashboardTile) => void;
  onCancel: () => void;
}) {
  const [type, setType] = useState<TileType>("kpi");
  const [metricId, setMetricId] = useState(metrics[0]?.id ?? "");
  const [analysisId, setAnalysisId] = useState(analyses[0]?.id ?? "");
  const [grain, setGrain] = useState<"day" | "week" | "month" | "quarter" | "year">("month");
  const [groupBy, setGroupBy] = useState("");
  const [width, setWidth] = useState<TileWidth>("third");
  const [title, setTitle] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const metricTile = type === "kpi" || type === "chart" || type === "table";

  async function submit() {
    setBusy(true);
    setError(null);
    const body: Record<string, unknown> = { tile_type: type, width, title: title.trim() };
    if (metricTile) {
      if (!metricId) {
        setBusy(false);
        setError("Choose a metric");
        return;
      }
      body.metric_id = metricId;
      const config: Record<string, unknown> = {};
      if (type === "chart" && grain) config.time_grain = grain;
      if ((type === "table" || type === "chart") && groupBy.trim()) {
        config.group_by = groupBy.split(",").map((s) => s.trim()).filter(Boolean);
      }
      body.config = config;
    } else if (type === "analysis") {
      if (!analysisId) {
        setBusy(false);
        setError("Choose a saved analysis");
        return;
      }
      body.analysis_id = analysisId;
      body.width = width === "third" ? "half" : width;
    } else if (type === "summary") {
      body.width = "full";
    }
    const res = await api<{ tile: DashboardTile }>(`/v1/dashboards/${dashboardId}/tiles`, {
      method: "POST",
      body: JSON.stringify(body),
    });
    setBusy(false);
    if (res.ok && res.data) onAdded(res.data.tile);
    else setError(res.error ?? "Could not add tile");
  }

  return (
    <div className="card add-tile">
      <div className="section-h" style={{ marginTop: 0 }}>
        Add a tile
      </div>
      <div className="add-tile-grid">
        <div className="field" style={{ margin: 0 }}>
          <label>Tile type</label>
          <select className="select" value={type} onChange={(e) => setType(e.target.value as TileType)}>
            <option value="kpi">KPI (single value)</option>
            <option value="chart">Chart (trend / breakdown)</option>
            <option value="table">Table (breakdown)</option>
            <option value="analysis">Saved analysis</option>
            <option value="summary">AI weekly summary</option>
          </select>
        </div>

        {metricTile && (
          <div className="field" style={{ margin: 0 }}>
            <label>Metric</label>
            <select className="select" value={metricId} onChange={(e) => setMetricId(e.target.value)}>
              {metrics.length === 0 && <option value="">No published metrics</option>}
              {metrics.map((m) => (
                <option key={m.id} value={m.id}>
                  {m.display_name} ({m.metric_key})
                </option>
              ))}
            </select>
          </div>
        )}

        {type === "chart" && (
          <div className="field" style={{ margin: 0 }}>
            <label>Time grain</label>
            <select className="select" value={grain} onChange={(e) => setGrain(e.target.value as typeof grain)}>
              <option value="day">Day</option>
              <option value="week">Week</option>
              <option value="month">Month</option>
              <option value="quarter">Quarter</option>
              <option value="year">Year</option>
            </select>
          </div>
        )}

        {(type === "chart" || type === "table") && (
          <div className="field" style={{ margin: 0 }}>
            <label>Group by (column, optional)</label>
            <input
              className="input"
              placeholder="e.g. channel"
              value={groupBy}
              onChange={(e) => setGroupBy(e.target.value)}
            />
          </div>
        )}

        {type === "analysis" && (
          <div className="field" style={{ margin: 0 }}>
            <label>Saved analysis</label>
            <select className="select" value={analysisId} onChange={(e) => setAnalysisId(e.target.value)}>
              {analyses.length === 0 && <option value="">No saved analyses</option>}
              {analyses.map((a) => (
                <option key={a.id} value={a.id}>
                  {a.name}
                </option>
              ))}
            </select>
          </div>
        )}

        {type !== "summary" && (
          <>
            <div className="field" style={{ margin: 0 }}>
              <label>Title (optional)</label>
              <input className="input" placeholder="Tile title" value={title} onChange={(e) => setTitle(e.target.value)} />
            </div>
            <div className="field" style={{ margin: 0 }}>
              <label>Width</label>
              <select className="select" value={width} onChange={(e) => setWidth(e.target.value as TileWidth)}>
                <option value="third">Third</option>
                <option value="half">Half</option>
                <option value="full">Full</option>
              </select>
            </div>
          </>
        )}
      </div>

      {error && <p className="error">{error}</p>}
      <div className="add-tile-foot">
        <button className="btn btn-primary" disabled={busy} onClick={submit}>
          {busy ? "Adding…" : "Add tile"}
        </button>
        <button className="btn" onClick={onCancel}>
          Cancel
        </button>
      </div>
    </div>
  );
}

function fmtDate(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleDateString(undefined, { month: "short", day: "numeric", year: "numeric" });
}
