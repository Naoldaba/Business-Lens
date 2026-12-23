"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import Sidebar from "@/components/Sidebar";
import TopSearch from "@/components/TopSearch";
import type { Me } from "@/lib/api";

/**
 * ShellFrame is the client-side application frame. It owns the collapsible
 * sidebar state (persisted in localStorage) so the shell grid can shrink when
 * the sidebar is closed, and renders the top context bar: a global "ask the
 * analyst" box on the left, and the org pill + profile chip on the right.
 */

function initials(me: Me): string {
  const base = me.user.name?.trim() || me.user.email;
  const parts = base.split(/[\s@._-]+/).filter(Boolean);
  return (parts[0]?.[0] ?? "?").concat(parts[1]?.[0] ?? "").toUpperCase();
}

export default function ShellFrame({
  me,
  alertCount,
  insightCount,
  agentCount,
  actionCount,
  children,
}: {
  me: Me;
  alertCount: number;
  insightCount: number;
  agentCount: number;
  actionCount: number;
  children: React.ReactNode;
}) {
  const [collapsed, setCollapsed] = useState(false);

  useEffect(() => {
    setCollapsed(localStorage.getItem("bl_sidebar_collapsed") === "1");
  }, []);

  function toggle() {
    setCollapsed((c) => {
      const next = !c;
      localStorage.setItem("bl_sidebar_collapsed", next ? "1" : "0");
      return next;
    });
  }

  return (
    <div className={`shell${collapsed ? " sidebar-collapsed" : ""}`}>
      <Sidebar
        me={me}
        alertCount={alertCount}
        insightCount={insightCount}
        agentCount={agentCount}
        actionCount={actionCount}
        onToggle={toggle}
      />
      <div className="content">
        <div className="topbar">
          <div className="topbar-left">
            {collapsed && (
              <button
                type="button"
                className="sidebar-reopen"
                onClick={toggle}
                aria-label="Open sidebar"
                title="Open sidebar"
              >
                <ChevronRight />
              </button>
            )}
            <TopSearch />
          </div>

          <div className="topbar-right">
            {/* Governed data posture — echoes the read-only source pill. */}
            <span className="badge badge-green">
              <span className="dot" />
              {me.active_organization?.slug ?? "no-org"}
            </span>
            <Link href="/profile" className="user-chip topbar-chip" title="Profile settings">
              {me.user.avatar_url ? (
                // eslint-disable-next-line @next/next/no-img-element
                <img className="avatar" src={`/api/bff${me.user.avatar_url}`} alt="" />
              ) : (
                <span className="avatar">{initials(me)}</span>
              )}
              <span className="chip-text">
                <span className="u-name">{me.user.name || me.user.email}</span>
                <span className="u-role">{me.role ?? "member"}</span>
              </span>
            </Link>
          </div>
        </div>
        {children}
      </div>
    </div>
  );
}

function ChevronRight() {
  return (
    <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden>
      <path d="m9 18 6-6-6-6" />
    </svg>
  );
}
