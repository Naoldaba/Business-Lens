"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useRouter } from "next/navigation";
import { api } from "@/lib/client";
import type { Metric, Dashboard, DataSource, SavedAnalysis } from "@/lib/api";

// A global search / command palette for the top bar. It indexes the app's
// navigable sections plus the user's metrics, dashboards, data sources, and saved
// analyses, and offers "ask the analyst" as a fallback for free-text questions.

type HitType = "Section" | "Metric" | "Dashboard" | "Data source" | "Saved analysis";

interface Hit {
  type: HitType;
  label: string;
  sub?: string;
  href: string;
}

const SECTIONS: Hit[] = [
  { type: "Section", label: "Admin Home", href: "/admin" },
  { type: "Section", label: "AI Data Analyst", href: "/analyst" },
  { type: "Section", label: "Insights", href: "/insights" },
  { type: "Section", label: "Forecasts", href: "/forecasts" },
  { type: "Section", label: "AI Agents", href: "/agents" },
  { type: "Section", label: "Actions", href: "/actions" },
  { type: "Section", label: "Dashboards", href: "/dashboards" },
  { type: "Section", label: "Reports", href: "/reports" },
  { type: "Section", label: "Saved Analyses", href: "/analyses" },
  { type: "Section", label: "Data Sources", href: "/sources" },
  { type: "Section", label: "Metric Catalog", href: "/metrics" },
  { type: "Section", label: "Members", href: "/admin/members" },
  { type: "Section", label: "Roles", href: "/admin/roles" },
  { type: "Section", label: "Alerts", href: "/alerts" },
  { type: "Section", label: "Governance", href: "/admin/governance" },
  { type: "Section", label: "Audit Log", href: "/admin/audit" },
  { type: "Section", label: "Organization", href: "/admin/settings" },
  { type: "Section", label: "Profile", href: "/profile" },
];

const GROUP_ORDER: HitType[] = ["Section", "Metric", "Dashboard", "Data source", "Saved analysis"];
const PER_GROUP = 6;

export default function TopSearch() {
  const router = useRouter();
  const [q, setQ] = useState("");
  const [open, setOpen] = useState(false);
  const [active, setActive] = useState(0);
  const [index, setIndex] = useState<Hit[] | null>(null);
  const [loading, setLoading] = useState(false);
  const wrapRef = useRef<HTMLDivElement>(null);

  const loadIndex = useCallback(async () => {
    if (index || loading) return;
    setLoading(true);
    const [m, d, s, a] = await Promise.all([
      api<{ metrics: Metric[] }>("/v1/metrics"),
      api<{ dashboards: Dashboard[] }>("/v1/dashboards"),
      api<{ sources: DataSource[] }>("/v1/sources"),
      api<{ analyses: SavedAnalysis[] }>("/v1/analyses"),
    ]);
    const hits: Hit[] = [...SECTIONS];
    (m.data?.metrics ?? []).forEach((x) =>
      hits.push({ type: "Metric", label: x.display_name || x.metric_key, sub: x.metric_key, href: `/metrics/${x.id}` }),
    );
    (d.data?.dashboards ?? []).forEach((x) =>
      hits.push({ type: "Dashboard", label: x.name, sub: x.description, href: `/dashboards/${x.id}` }),
    );
    (s.data?.sources ?? []).forEach((x) =>
      hits.push({ type: "Data source", label: x.name, sub: x.kind, href: `/sources/${x.id}` }),
    );
    (a.data?.analyses ?? []).forEach((x) =>
      hits.push({ type: "Saved analysis", label: x.name, sub: x.question, href: `/analyst?analysis=${x.id}` }),
    );
    setIndex(hits);
    setLoading(false);
  }, [index, loading]);

  // Close on outside click.
  useEffect(() => {
    function onDown(e: MouseEvent) {
      if (wrapRef.current && !wrapRef.current.contains(e.target as Node)) setOpen(false);
    }
    document.addEventListener("mousedown", onDown);
    return () => document.removeEventListener("mousedown", onDown);
  }, []);

  const needle = q.trim().toLowerCase();

  // Grouped, capped results for the current query.
  const groups = useMemo(() => {
    if (!needle || !index) return [] as { type: HitType; items: Hit[] }[];
    const match = (h: Hit) =>
      h.label.toLowerCase().includes(needle) || (h.sub?.toLowerCase().includes(needle) ?? false);
    return GROUP_ORDER.map((type) => ({
      type,
      items: index.filter((h) => h.type === type && match(h)).slice(0, PER_GROUP),
    })).filter((g) => g.items.length > 0);
  }, [needle, index]);

  // Flat list for keyboard navigation: all hits, then the "ask analyst" action.
  const flat = useMemo(() => {
    const items: ({ kind: "hit"; hit: Hit } | { kind: "ask" })[] = [];
    groups.forEach((g) => g.items.forEach((hit) => items.push({ kind: "hit", hit })));
    if (needle) items.push({ kind: "ask" });
    return items;
  }, [groups, needle]);

  useEffect(() => setActive(0), [needle]);

  function go(href: string) {
    router.push(href);
    setOpen(false);
    setQ("");
  }

  function ask() {
    router.push(`/analyst?q=${encodeURIComponent(q.trim())}`);
    setOpen(false);
    setQ("");
  }

  function activate(i: number) {
    const item = flat[i];
    if (!item) return;
    if (item.kind === "ask") ask();
    else go(item.hit.href);
  }

  function onKeyDown(e: React.KeyboardEvent) {
    if (e.key === "ArrowDown") {
      e.preventDefault();
      setActive((a) => Math.min(a + 1, flat.length - 1));
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      setActive((a) => Math.max(a - 1, 0));
    } else if (e.key === "Enter") {
      e.preventDefault();
      if (flat.length) activate(active);
    } else if (e.key === "Escape") {
      setOpen(false);
    }
  }

  // Index of each hit in the flat list, for highlight + click.
  let flatCursor = 0;

  return (
    <div className="search-wrap" ref={wrapRef}>
      <div className="topbar-search">
        <SearchIcon />
        <input
          className="topbar-search-input"
          type="text"
          placeholder="Search metrics, dashboards, sources, or ask a question…"
          value={q}
          onChange={(e) => setQ(e.target.value)}
          onFocus={() => {
            setOpen(true);
            void loadIndex();
          }}
          onKeyDown={onKeyDown}
          aria-label="Search"
          aria-expanded={open}
          role="combobox"
          aria-controls="top-search-panel"
        />
      </div>

      {open && needle && (
        <div className="search-panel" id="top-search-panel" role="listbox">
          {loading && !index ? (
            <div className="search-empty">Loading…</div>
          ) : (
            <>
              {groups.map((g) => (
                <div className="search-group" key={g.type}>
                  <div className="search-group-label">{g.type}</div>
                  {g.items.map((hit) => {
                    const i = flatCursor++;
                    return (
                      <button
                        key={hit.href}
                        type="button"
                        className={`search-item${i === active ? " active" : ""}`}
                        onMouseEnter={() => setActive(i)}
                        onClick={() => go(hit.href)}
                      >
                        <span className="search-item-label">{hit.label}</span>
                        {hit.sub && <span className="search-item-sub">{hit.sub}</span>}
                      </button>
                    );
                  })}
                </div>
              ))}
              {(() => {
                const i = flatCursor++;
                return (
                  <button
                    type="button"
                    className={`search-item search-ask${i === active ? " active" : ""}`}
                    onMouseEnter={() => setActive(i)}
                    onClick={ask}
                  >
                    <span className="search-item-label">Ask the analyst: “{q.trim()}”</span>
                    <span className="search-item-sub">Opens the AI Data Analyst</span>
                  </button>
                );
              })()}
              {groups.length === 0 && !loading && (
                <div className="search-empty">No matches — ask the analyst instead.</div>
              )}
            </>
          )}
        </div>
      )}
    </div>
  );
}

function SearchIcon() {
  return (
    <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden>
      <circle cx="11" cy="11" r="7" />
      <path d="m21 21-4.3-4.3" />
    </svg>
  );
}
