"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import PageHeader from "@/components/PageHeader";
import AnalystTurn from "@/components/AnalystTurn";
import type { AnalystResult, DataSource } from "@/lib/api";
import { friendlyStatusMessage } from "@/lib/client";

const PROGRESS = [
  "Understanding your question",
  "Resolving governed metrics",
  "Generating read-only SQL",
  "Checking the safety gate",
  "Running the query",
];

export interface AnalystInitial {
  sourceId?: string;
  conversationId?: string;
  turns?: AnalystResult[];
  label?: string;
  question?: string;
}

export default function AnalystClient({
  sources,
  initial,
}: {
  sources: DataSource[];
  initial?: AnalystInitial;
}) {
  const [sourceId, setSourceId] = useState(initial?.sourceId ?? sources[0]?.id ?? "");
  const [question, setQuestion] = useState(initial?.question ?? "");
  const [turns, setTurns] = useState<AnalystResult[]>(initial?.turns ?? []);
  const [conversationId, setConversationId] = useState<string>(initial?.conversationId ?? "");
  const [loading, setLoading] = useState(false);
  const [stage, setStage] = useState(0);
  const [error, setError] = useState<string | null>(null);
  const [suggestions, setSuggestions] = useState<string[]>([]);
  const abortRef = useRef<AbortController | null>(null);
  const threadEndRef = useRef<HTMLDivElement | null>(null);

  const activeSource = sources.find((s) => s.id === sourceId);

  // Animate progress stages while a request is in flight.
  useEffect(() => {
    if (!loading) return;
    setStage(0);
    const t = setInterval(() => setStage((s) => Math.min(s + 1, PROGRESS.length - 1)), 700);
    return () => clearInterval(t);
  }, [loading]);

  // Load role-aware, data-grounded suggested questions for the selected source.
  useEffect(() => {
    if (!sourceId) {
      setSuggestions([]);
      return;
    }
    let cancelled = false;
    (async () => {
      try {
        const res = await fetch(`/api/bff/v1/analyst/suggestions?source_id=${encodeURIComponent(sourceId)}`);
        if (!res.ok) return;
        const data = (await res.json()) as { suggestions?: string[] };
        if (!cancelled) setSuggestions(data.suggestions ?? []);
      } catch {
        /* suggestions are best-effort */
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [sourceId]);

  // Keep the newest turn in view as the conversation grows.
  useEffect(() => {
    threadEndRef.current?.scrollIntoView({ behavior: "smooth", block: "nearest" });
  }, [turns.length, loading]);

  const run = useCallback(
    async (opts?: { sqlOverride?: string; q?: string }) => {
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
      setLoading(true);
      setQuestion("");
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
            conversation_id: conversationId,
          }),
          signal: controller.signal,
        });
        const data = (await res.json()) as AnalystResult & { error?: { message?: string } };
        if (!res.ok && (data as { error?: { message?: string } }).error) {
          setError((data as { error?: { message?: string } }).error?.message ?? friendlyStatusMessage(res.status));
        } else {
          if (!data.question) data.question = q;
          setTurns((prev) => [...prev, data]);
          if (data.conversation_id) setConversationId(data.conversation_id);
        }
      } catch (e) {
        if ((e as Error).name === "AbortError") setError("Analysis canceled.");
        else setError("Something went wrong running the analysis.");
      } finally {
        setLoading(false);
        abortRef.current = null;
      }
    },
    [question, sourceId, conversationId],
  );

  function cancel() {
    abortRef.current?.abort();
  }

  function newAnalysis() {
    setTurns([]);
    setConversationId("");
    setQuestion("");
    setError(null);
  }

  const saveTurn = useCallback(
    async (result: AnalystResult, name: string): Promise<boolean> => {
      try {
        const res = await fetch("/api/bff/v1/analyses", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({
            name,
            source_id: sourceId,
            question: result.question,
            result,
          }),
        });
        return res.ok;
      } catch {
        return false;
      }
    },
    [sourceId],
  );

  if (sources.length === 0) {
    return (
      <div className="page">
        <PageHeader
          title="AI Data Analyst"
          subtitle="Ask questions in plain language. Every answer traces to read-only SQL and governed metrics."
        />
        <div className="card">
          <p className="muted" style={{ margin: 0 }}>
            No connected data sources yet. <a href="/sources">Connect a database or import a file</a> to start asking
            questions.
          </p>
        </div>
      </div>
    );
  }

  const hasThread = turns.length > 0;

  return (
    <div className="page analyst-page">
      <PageHeader
        title="AI Data Analyst"
        subtitle={
          initial?.label
            ? `Reopened: ${initial.label}`
            : "Ask questions in plain language. Every answer traces to read-only SQL and governed metrics."
        }
        actions={
          <>
            <select
              className="select source-pill"
              value={sourceId}
              onChange={(e) => {
                setSourceId(e.target.value);
                newAnalysis();
              }}
              aria-label="Data source"
            >
              {sources.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name}
                </option>
              ))}
            </select>
            <a className="btn" href="/analyses">
              Saved
            </a>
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
            placeholder={
              hasThread ? "Ask a follow-up…" : `Ask about ${activeSource?.name ?? "your data"}…`
            }
            aria-label="Ask a question"
          />
          {loading ? (
            <button className="btn" onClick={cancel}>
              Cancel
            </button>
          ) : (
            <button className="btn btn-primary" onClick={() => run()}>
              {hasThread ? "Ask" : "Run query"}
            </button>
          )}
        </div>
        {suggestions.length > 0 && (
          <div className="followups">
            <span className="muted" style={{ fontSize: 13 }}>
              {hasThread ? "Follow-ups:" : "Try:"}
            </span>
            {suggestions.map((s) => (
              <button
                key={s}
                className="chip"
                onClick={() => run({ q: s })}
                disabled={loading}
              >
                {s}
              </button>
            ))}
          </div>
        )}
      </div>

      {error && <p className="error">{error}</p>}

      {/* Conversation thread */}
      <div className="thread">
        {turns.map((t, i) => (
          <AnalystTurn
            key={i}
            result={t}
            showQuestion={hasThread}
            onRunSuggestion={(q) => run({ q })}
            onEditRerun={(sql) => run({ sqlOverride: sql })}
            onSave={(name) => saveTurn(t, name)}
          />
        ))}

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
        <div ref={threadEndRef} />
      </div>
    </div>
  );
}
