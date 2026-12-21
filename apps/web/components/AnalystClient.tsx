"use client";

import { useEffect, useRef, useState } from "react";
import PageHeader from "@/components/PageHeader";
import AnalystResultView from "@/components/AnalystResult";
import type { AnalystResult, DataSource } from "@/lib/api";

const PROGRESS = [
  "Understanding your question",
  "Resolving governed metrics",
  "Generating read-only SQL",
  "Checking the safety gate",
  "Running the query",
];

const SUGGESTIONS = [
  "How many rows are in each table?",
  "What is the total by category?",
  "Show the top 10 by value",
];

export default function AnalystClient({ sources }: { sources: DataSource[] }) {
  const [sourceId, setSourceId] = useState(sources[0]?.id ?? "");
  const [question, setQuestion] = useState("");
  const [result, setResult] = useState<AnalystResult | null>(null);
  const [loading, setLoading] = useState(false);
  const [stage, setStage] = useState(0);
  const [error, setError] = useState<string | null>(null);
  const [editSQL, setEditSQL] = useState<string | null>(null);
  const abortRef = useRef<AbortController | null>(null);

  const activeSource = sources.find((s) => s.id === sourceId);

  // Animate progress stages while a request is in flight.
  useEffect(() => {
    if (!loading) return;
    setStage(0);
    const t = setInterval(() => setStage((s) => Math.min(s + 1, PROGRESS.length - 1)), 700);
    return () => clearInterval(t);
  }, [loading]);

  async function run(opts?: { sqlOverride?: string; q?: string }) {
    const q = opts?.q ?? question;
    if (!sourceId) {
      setError("Connect and select a data source to query.");
      return;
    }
    if (!q.trim() && !opts?.sqlOverride) {
      setError("Ask a question first.");
      return;
    }
    setError(null);
    setResult(null);
    setLoading(true);
    const controller = new AbortController();
    abortRef.current = controller;
    try {
      const res = await fetch("/api/bff/v1/analyst/query", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          source_id: sourceId,
          question: q,
          sql_override: opts?.sqlOverride ?? "",
        }),
        signal: controller.signal,
      });
      const data = (await res.json()) as AnalystResult & { error?: { message?: string } };
      if (!res.ok && (data as { error?: { message?: string } }).error) {
        setError((data as { error?: { message?: string } }).error?.message ?? `Request failed (${res.status})`);
      } else {
        setResult(data);
        setEditSQL(null);
      }
    } catch (e) {
      if ((e as Error).name === "AbortError") setError("Analysis canceled.");
      else setError("Something went wrong running the analysis.");
    } finally {
      setLoading(false);
      abortRef.current = null;
    }
  }

  function cancel() {
    abortRef.current?.abort();
  }

  function newAnalysis() {
    setResult(null);
    setQuestion("");
    setError(null);
    setEditSQL(null);
  }

  if (sources.length === 0) {
    return (
      <div className="page">
        <PageHeader title="AI Data Analyst" subtitle="Ask questions in plain language. Every answer traces to read-only SQL and governed metrics." />
        <div className="card">
          <p className="muted" style={{ margin: 0 }}>
            No connected data sources yet. <a href="/sources">Connect a database or import a file</a> to start asking questions.
          </p>
        </div>
      </div>
    );
  }

  return (
    <div className="page analyst-page">
      <PageHeader
        title="AI Data Analyst"
        subtitle="Ask questions in plain language. Every answer traces to read-only SQL and governed metrics."
        actions={
          <>
            <select
              className="select source-pill"
              value={sourceId}
              onChange={(e) => setSourceId(e.target.value)}
              aria-label="Data source"
            >
              {sources.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name}
                </option>
              ))}
            </select>
            <button className="btn" onClick={newAnalysis}>
              + New analysis
            </button>
          </>
        }
      />

      {/* Ask box */}
      <div className="ask-card">
        <div className="ask-row">
          <span className="ask-icon mono">&gt;_</span>
          <input
            className="ask-input"
            value={question}
            onChange={(e) => setQuestion(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter" && !loading) run();
            }}
            placeholder={`Ask about ${activeSource?.name ?? "your data"}…`}
          />
          {loading ? (
            <button className="btn" onClick={cancel}>
              Cancel
            </button>
          ) : (
            <button className="btn btn-primary" onClick={() => run()}>
              Run query
            </button>
          )}
        </div>
        <div className="followups">
          <span className="muted" style={{ fontSize: 13 }}>
            Try:
          </span>
          {SUGGESTIONS.map((s) => (
            <button key={s} className="chip" onClick={() => { setQuestion(s); run({ q: s }); }} disabled={loading}>
              {s}
            </button>
          ))}
        </div>
      </div>

      {error && <p className="error">{error}</p>}

      {loading && (
        <div className="card progress-card">
          {PROGRESS.map((p, i) => (
            <div key={p} className={`progress-step ${i < stage ? "done" : i === stage ? "active" : ""}`}>
              <span className="progress-dot" />
              {p}
              {i === stage && <span className="progress-ellipsis">…</span>}
            </div>
          ))}
        </div>
      )}

      {result && result.status === "clarification" && (
        <div className="card clarify-card">
          <span className="badge badge-orange" style={{ marginBottom: 10 }}>
            Needs clarification
          </span>
          <p style={{ marginTop: 0, fontSize: 16 }}>{result.clarification}</p>
          {result.options && result.options.length > 0 && (
            <div className="followups">
              {result.options.map((o) => (
                <button key={o.value} className="chip" onClick={() => { setQuestion(o.value); run({ q: o.value }); }}>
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

      {result && result.status === "blocked" && (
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

      {result && result.status === "error" && (
        <div className="card">
          <span className="badge" style={{ color: "var(--danger)", borderColor: "#3a2630", marginBottom: 10 }}>
            Query error
          </span>
          <p style={{ marginTop: 0 }}>{result.error}</p>
          <pre className="sql-block">{result.sql}</pre>
        </div>
      )}

      {result && result.status === "answer" && (
        <div className="analyst-grid">
          {/* Left: the answer */}
          <div>
            <div className="card answer-card">
              <div style={{ display: "flex", gap: 8, alignItems: "center", marginBottom: 12, flexWrap: "wrap" }}>
                <span className="badge badge-green">
                  <span className="dot" /> Verified answer
                </span>
                {result.metrics_used?.map((m) => (
                  <span key={m} className="badge mono">
                    {m}
                  </span>
                ))}
              </div>
              {result.title && <h2 className="answer-title">{result.title}</h2>}
              {result.explanation && <p className="answer-text">{result.explanation}</p>}

              <div className="answer-viz">
                <AnalystResultView result={result} />
              </div>
            </div>
          </div>

          {/* Right: SQL + lineage */}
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
                    <button className="btn btn-primary" onClick={() => run({ sqlOverride: editSQL })}>
                      Run edited SQL
                    </button>
                  </div>
                </>
              )}
            </div>

            <div className="card lineage-card">
              <div className="dataset-title" style={{ marginBottom: 12 }}>Lineage &amp; assumptions</div>
              <ul className="lineage-list">
                {(result.assumptions ?? []).length === 0 && (
                  <li className="muted">No special assumptions were applied.</li>
                )}
                {result.assumptions?.map((a, i) => (
                  <li key={i}>{a}</li>
                ))}
                {result.metrics_used && result.metrics_used.length > 0 && (
                  <li>
                    Governed metrics: <span className="mono">{result.metrics_used.join(", ")}</span>
                  </li>
                )}
              </ul>
              <div className="provider-note muted mono">
                {result.provider ? `generated by ${result.provider}` : ""}
                {result.prompt_version ? ` · ${result.prompt_version}` : ""}
              </div>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
