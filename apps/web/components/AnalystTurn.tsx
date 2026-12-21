"use client";

import { useState } from "react";
import AnalystResultView from "@/components/AnalystResult";
import type { AnalystResult } from "@/lib/api";

// AnalystTurn renders one exchange in a conversation: the question asked and the
// evidence-first answer (or a clarification / blocked / error outcome). An answer
// offers a Chart ⇄ Evidence-rows toggle (drill-through), CSV export, Save, and the
// right-hand Generated-SQL + lineage/evidence panel.

export default function AnalystTurn({
  result,
  showQuestion,
  onRunSuggestion,
  onEditRerun,
  onSave,
}: {
  result: AnalystResult;
  showQuestion?: boolean;
  onRunSuggestion: (q: string) => void;
  onEditRerun: (sql: string) => void;
  onSave: (name: string) => Promise<boolean>;
}) {
  return (
    <div className="turn">
      {showQuestion && result.question && (
        <div className="turn-q">
          <span className="ask-icon mono">&gt;_</span>
          <span>{result.question}</span>
        </div>
      )}

      {result.status === "clarification" && (
        <div className="card clarify-card">
          <span className="badge badge-orange" style={{ marginBottom: 10 }}>
            Needs clarification
          </span>
          <p style={{ marginTop: 0, fontSize: 16 }}>{result.clarification}</p>
          {result.options && result.options.length > 0 && (
            <div className="followups">
              {result.options.map((o) => (
                <button key={o.value} className="chip" onClick={() => onRunSuggestion(o.value)}>
                  {o.label}
                </button>
              ))}
            </div>
          )}
          <p className="muted" style={{ fontSize: 13, marginBottom: 0 }}>
            The analyst never guesses — refine your question and ask again.
          </p>
        </div>
      )}

      {result.status === "blocked" && (
        <div className="card">
          <span className="badge" style={{ color: "var(--danger)", borderColor: "#3a2630", marginBottom: 10 }}>
            Blocked by safety gate
          </span>
          <p style={{ marginTop: 0 }}>{result.blocked_reason}</p>
          <pre className="sql-block">{result.sql}</pre>
          <p className="muted" style={{ fontSize: 13, marginBottom: 0 }}>
            Business Lens only runs read-only, bounded queries. This statement was not executed.
          </p>
        </div>
      )}

      {result.status === "error" && (
        <div className="card">
          <span className="badge" style={{ color: "var(--danger)", borderColor: "#3a2630", marginBottom: 10 }}>
            Query error
          </span>
          <p style={{ marginTop: 0 }}>{result.error}</p>
          <pre className="sql-block">{result.sql}</pre>
        </div>
      )}

      {result.status === "answer" && (
        <AnswerView result={result} onEditRerun={onEditRerun} onSave={onSave} />
      )}
    </div>
  );
}

function AnswerView({
  result,
  onEditRerun,
  onSave,
}: {
  result: AnalystResult;
  onEditRerun: (sql: string) => void;
  onSave: (name: string) => Promise<boolean>;
}) {
  const [mode, setMode] = useState<"chart" | "rows">("chart");
  const [editSQL, setEditSQL] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [saved, setSaved] = useState(false);
  const [nameDraft, setNameDraft] = useState<string | null>(null);

  const evidence = result.evidence;

  async function confirmSave() {
    const name = (nameDraft ?? "").trim();
    if (!name) return;
    setSaving(true);
    const ok = await onSave(name);
    setSaving(false);
    if (ok) {
      setSaved(true);
      setNameDraft(null);
    }
  }

  return (
    <div className="analyst-grid">
      {/* Left: the answer */}
      <div>
        <div className="card answer-card">
          <div className="answer-badges">
            <span className="badge badge-green">
              <span className="dot" /> Verified answer
            </span>
            {result.metrics_used?.map((m) => (
              <span key={m} className="badge mono">
                {m}
              </span>
            ))}
            {saved && <span className="badge badge-orange">Saved</span>}
          </div>

          {/* Toolbar: save + export (Figma: chips under the verified badge). */}
          <div className="answer-toolbar">
            {saved ? (
              <span className="muted" style={{ fontSize: 13 }}>
                Saved to your analyses.
              </span>
            ) : nameDraft === null ? (
              <button className="chip" onClick={() => setNameDraft(result.title || result.question || "")}>
                ★ Save analysis
              </button>
            ) : (
              <span className="save-inline">
                <input
                  className="input save-input"
                  value={nameDraft}
                  autoFocus
                  placeholder="Name this analysis"
                  onChange={(e) => setNameDraft(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === "Enter") confirmSave();
                    if (e.key === "Escape") setNameDraft(null);
                  }}
                />
                <button className="btn btn-primary" disabled={saving || !nameDraft.trim()} onClick={confirmSave}>
                  {saving ? "Saving…" : "Save"}
                </button>
                <button className="link-btn" onClick={() => setNameDraft(null)}>
                  Cancel
                </button>
              </span>
            )}
            <button className="chip" onClick={() => exportCSV(result)} disabled={!result.rows?.length}>
              ↓ Export CSV
            </button>
          </div>

          {result.title && <h2 className="answer-title">{result.title}</h2>}
          {result.explanation && <p className="answer-text">{result.explanation}</p>}

          <div className="viz-head">
            <span className="viz-title">Result</span>
            <div className="segmented" role="tablist" aria-label="Result view">
              <button
                role="tab"
                aria-selected={mode === "chart"}
                className={`seg ${mode === "chart" ? "on" : ""}`}
                onClick={() => setMode("chart")}
              >
                Chart
              </button>
              <button
                role="tab"
                aria-selected={mode === "rows"}
                className={`seg ${mode === "rows" ? "on" : ""}`}
                onClick={() => setMode("rows")}
              >
                Evidence rows
              </button>
            </div>
          </div>

          <div className="answer-viz">
            <AnalystResultView result={result} mode={mode} />
          </div>
        </div>
      </div>

      {/* Right: SQL + lineage/evidence */}
      <div>
        <div className="card sql-card">
          <div className="dataset-head">
            <div className="dataset-title">Generated SQL</div>
            <span className="badge badge-green">
              <span className="dot" /> Read-only gate
            </span>
          </div>
          {editSQL === null ? (
            <>
              <pre className="sql-block">{result.sql}</pre>
              <div className="sql-foot">
                <span className="muted mono">
                  {typeof result.elapsed_ms === "number" ? `Executed in ${result.elapsed_ms}ms` : ""}
                  {typeof result.row_count === "number" ? ` · ${result.row_count} rows` : ""}
                  {result.truncated ? " · truncated" : ""}
                </span>
                <button className="link-btn" onClick={() => setEditSQL(result.sql ?? "")}>
                  Edit &amp; re-run
                </button>
              </div>
            </>
          ) : (
            <>
              <textarea
                className="input sql-edit mono"
                value={editSQL}
                onChange={(e) => setEditSQL(e.target.value)}
                rows={10}
              />
              <div className="sql-foot">
                <button className="link-btn" onClick={() => setEditSQL(null)}>
                  Cancel
                </button>
                <button
                  className="btn btn-primary"
                  onClick={() => {
                    const sql = editSQL;
                    setEditSQL(null);
                    onEditRerun(sql);
                  }}
                >
                  Run edited SQL
                </button>
              </div>
            </>
          )}
        </div>

        <div className="card lineage-card">
          <div className="dataset-title" style={{ marginBottom: 12 }}>
            Evidence &amp; lineage
          </div>
          <ul className="lineage-list">
            {evidence?.metrics?.map((m) => (
              <li key={m.key}>
                Resolved <strong>{m.display_name || m.key}</strong> from the governed definition{" "}
                <span className="mono">{m.key}</span>.
              </li>
            ))}
            {result.assumptions?.map((a, i) => (
              <li key={`a${i}`}>{a}</li>
            ))}
            {evidence && evidence.source_tables.length > 0 && (
              <li>
                Source tables:{" "}
                {evidence.source_tables.map((t, i) => (
                  <span key={t.table}>
                    {i > 0 && ", "}
                    <span className="mono">{t.table}</span>
                  </span>
                ))}
                .
              </li>
            )}
            {(result.assumptions ?? []).length === 0 &&
              (!evidence || (evidence.metrics.length === 0 && evidence.source_tables.length === 0)) && (
                <li className="muted">No special assumptions were applied.</li>
              )}
            {evidence && (
              <li className="muted">
                Based on a sample of {evidence.row_sample} row{evidence.row_sample === 1 ? "" : "s"}
                {evidence.truncated ? " (truncated)" : ""}.
              </li>
            )}
          </ul>

          {evidence && evidence.source_tables.length > 0 && (
            <details className="evidence-fields">
              <summary>Fields referenced</summary>
              {evidence.source_tables.map((t) => (
                <div key={t.table} className="evidence-table">
                  <div className="mono evidence-table-name">{t.table}</div>
                  <div className="evidence-cols">
                    {t.columns.map((c) => (
                      <span key={c} className="field-chip mono">
                        {c}
                      </span>
                    ))}
                  </div>
                </div>
              ))}
            </details>
          )}

          <div className="provider-note muted mono">
            {result.provider ? `generated by ${result.provider}` : ""}
            {result.prompt_version ? ` · ${result.prompt_version}` : ""}
          </div>
        </div>
      </div>
    </div>
  );
}

// exportCSV builds a CSV from the answer's columns + rows and downloads it in the
// browser — the data never leaves the tenant's session (spec §4, Phase 5 export).
function exportCSV(result: AnalystResult) {
  const columns = result.columns ?? [];
  const rows = result.rows ?? [];
  if (!columns.length || !rows.length) return;
  const esc = (v: unknown) => {
    const s = v === null || v === undefined ? "" : String(v);
    return /[",\n]/.test(s) ? `"${s.replace(/"/g, '""')}"` : s;
  };
  const lines = [columns.map(esc).join(",")];
  for (const r of rows) lines.push(columns.map((c) => esc(r[c])).join(","));
  const blob = new Blob([lines.join("\n")], { type: "text/csv;charset=utf-8;" });
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  const base = (result.title || result.question || "analysis").replace(/[^a-z0-9]+/gi, "_").slice(0, 40);
  a.download = `${base || "analysis"}.csv`;
  document.body.appendChild(a);
  a.click();
  document.body.removeChild(a);
  URL.revokeObjectURL(url);
}
