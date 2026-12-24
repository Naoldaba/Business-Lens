"use client";

import { useState } from "react";
import Link from "next/link";
import PageHeader from "@/components/PageHeader";
import type { SavedAnalysis, Conversation } from "@/lib/api";
import { api } from "@/lib/client";

function timeAgo(iso: string): string {
  const d = new Date(iso).getTime();
  if (Number.isNaN(d)) return "";
  const mins = Math.round((Date.now() - d) / 60000);
  if (mins < 1) return "just now";
  if (mins < 60) return `${mins}m ago`;
  const hrs = Math.round(mins / 60);
  if (hrs < 24) return `${hrs}h ago`;
  const days = Math.round(hrs / 24);
  return `${days}d ago`;
}

export default function AnalysesClient({
  analyses: initialAnalyses,
  conversations,
}: {
  analyses: SavedAnalysis[];
  conversations: Conversation[];
}) {
  const [analyses, setAnalyses] = useState(initialAnalyses);
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  async function remove(id: string) {
    setBusy(id);
    setError(null);
    try {
      const { ok, error } = await api(`/v1/analyses/${id}`, { method: "DELETE" });
      if (ok) setAnalyses((prev) => prev.filter((a) => a.id !== id));
      else setError(error ?? "Couldn't delete that analysis. Please try again.");
    } finally {
      setBusy(null);
    }
  }

  return (
    <div className="page">
      <PageHeader
        title="Saved Analyses"
        subtitle="Revisit saved answers and prior conversations. Each reopens with its working SQL, result, and evidence."
        actions={
          <Link className="btn btn-primary" href="/analyst">
            + New analysis
          </Link>
        }
      />

      {error && <p className="error">{error}</p>}

      <div className="section-h">Saved analyses</div>
      {analyses.length === 0 ? (
        <div className="card">
          <p className="muted" style={{ margin: 0 }}>
            No saved analyses yet. Run a question in the{" "}
            <Link href="/analyst">AI Data Analyst</Link> and choose <strong>★ Save analysis</strong>.
          </p>
        </div>
      ) : (
        <div className="source-grid">
          {analyses.map((a) => (
            <div key={a.id} className="source-card" style={{ cursor: "default" }}>
              <div className="source-card-top">
                <span className="source-name">{a.name}</span>
                <span className="badge mono">{a.result?.chart_type ?? "table"}</span>
              </div>
              {a.question && <div className="source-meta">{a.question}</div>}
              <div className="muted" style={{ fontSize: 12 }}>
                {a.source_name ? `${a.source_name} · ` : ""}
                {timeAgo(a.created_at)}
                {a.created_by_name ? ` · ${a.created_by_name}` : ""}
              </div>
              <div className="source-card-foot">
                <Link href={`/analyst?analysis=${a.id}`} className="source-arrow">
                  Reopen →
                </Link>
                <button
                  className="link-btn"
                  style={{ color: "var(--danger)" }}
                  disabled={busy === a.id}
                  onClick={() => remove(a.id)}
                >
                  {busy === a.id ? "Deleting…" : "Delete"}
                </button>
              </div>
            </div>
          ))}
        </div>
      )}

      <div className="section-h">Recent conversations</div>
      {conversations.length === 0 ? (
        <div className="card">
          <p className="muted" style={{ margin: 0 }}>
            No conversations yet. Your analytical threads appear here once you ask a question.
          </p>
        </div>
      ) : (
        <div className="card" style={{ padding: 0 }}>
          <table className="data">
            <thead>
              <tr>
                <th>Conversation</th>
                <th>Source</th>
                <th className="num">Turns</th>
                <th>Updated</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {conversations.map((c) => (
                <tr key={c.id}>
                  <td>{c.title || "Untitled analysis"}</td>
                  <td className="muted">{c.source_name || "—"}</td>
                  <td className="num mono">{c.turn_count}</td>
                  <td className="muted">{timeAgo(c.updated_at)}</td>
                  <td style={{ textAlign: "right" }}>
                    <Link href={`/analyst?conversation=${c.id}`} className="source-arrow">
                      Open →
                    </Link>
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
