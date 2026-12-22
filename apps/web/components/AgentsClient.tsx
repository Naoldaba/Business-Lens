"use client";

import { useMemo, useState } from "react";
import PageHeader from "@/components/PageHeader";
import { api } from "@/lib/client";
import type {
  Agent,
  AgentApproval,
  AgentRun,
  AgentStep,
  AgentTemplate,
  AgentType,
  Metric,
} from "@/lib/api";

const TYPE_LABEL: Record<AgentType, string> = {
  monitoring: "Monitoring",
  briefing: "Briefing",
  investigation: "Investigation",
};

const STEP_TONE: Record<string, string> = {
  plan: "step-plan",
  query: "step-query",
  metric: "step-metric",
  insight: "step-insight",
  finding: "step-finding",
  proposal: "step-proposal",
  note: "step-note",
  error: "step-error",
};

function when(iso?: string): string {
  if (!iso) return "—";
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? "—" : d.toLocaleString();
}

export default function AgentsClient({
  agents: initialAgents,
  approvals: initialApprovals,
  templates,
  metrics,
  canManage,
  canApprove,
}: {
  agents: Agent[];
  approvals: AgentApproval[];
  templates: AgentTemplate[];
  metrics: Metric[];
  canManage: boolean;
  canApprove: boolean;
}) {
  const [agents, setAgents] = useState(initialAgents);
  const [approvals, setApprovals] = useState(initialApprovals);
  const [note, setNote] = useState<string | null>(null);
  const [creating, setCreating] = useState(false);

  // Run activity drawer.
  const [activeRun, setActiveRun] = useState<{ run: AgentRun; steps: AgentStep[] } | null>(null);
  const [runsForAgent, setRunsForAgent] = useState<{ agentId: string; runs: AgentRun[] } | null>(null);

  const publishedMetrics = useMemo(() => metrics.filter((m) => m.status === "published"), [metrics]);
  const pending = approvals.filter((a) => a.status === "pending");

  async function refreshApprovals() {
    const res = await api<{ approvals: AgentApproval[] }>("/v1/agents/approvals");
    if (res.ok && res.data) setApprovals(res.data.approvals);
  }

  async function runAgent(a: Agent) {
    setNote(`Running "${a.name}"…`);
    const res = await api<{ status: string; run?: AgentRun; error?: string }>(`/v1/agents/${a.id}/run`, {
      method: "POST",
    });
    if (res.ok && res.data?.run) {
      setNote(`"${a.name}": ${res.data.run.summary}`);
      await openRunLog(res.data.run.id);
      await refreshApprovals();
      // Refresh the agent's last-run timestamp.
      const l = await api<{ agents: Agent[] }>("/v1/agents");
      if (l.ok && l.data) setAgents(l.data.agents);
    } else {
      setNote(res.data?.error ?? res.error ?? "Run failed.");
    }
  }

  async function openRunLog(runId: string) {
    const res = await api<{ run: AgentRun; steps: AgentStep[] }>(`/v1/agents/runs/${runId}`);
    if (res.ok && res.data) setActiveRun({ run: res.data.run, steps: res.data.steps });
  }

  async function viewRuns(a: Agent) {
    const res = await api<{ runs: AgentRun[] }>(`/v1/agents/runs?agent_id=${a.id}`);
    if (res.ok && res.data) setRunsForAgent({ agentId: a.id, runs: res.data.runs });
  }

  async function toggleEnabled(a: Agent) {
    const res = await api<{ agent: Agent }>(`/v1/agents/${a.id}`, {
      method: "PATCH",
      body: JSON.stringify({ enabled: !a.enabled }),
    });
    if (res.ok && res.data) setAgents((prev) => prev.map((x) => (x.id === a.id ? res.data!.agent : x)));
  }

  async function deleteAgent(a: Agent) {
    if (!window.confirm(`Delete agent "${a.name}"?`)) return;
    const res = await api(`/v1/agents/${a.id}`, { method: "DELETE" });
    if (res.ok) setAgents((prev) => prev.filter((x) => x.id !== a.id));
  }

  async function decide(ap: AgentApproval, decision: "approve" | "reject") {
    const res = await api<{ approval: AgentApproval }>(`/v1/agents/approvals/${ap.id}/decision`, {
      method: "POST",
      body: JSON.stringify({ decision }),
    });
    if (res.ok && res.data) {
      setApprovals((prev) => prev.map((x) => (x.id === ap.id ? res.data!.approval : x)));
    }
  }

  return (
    <div className="page agents-page">
      <PageHeader
        title="Agent Control Center"
        subtitle="Bounded, read-only agents that monitor KPIs, prepare briefings, and investigate anomalies — every step logged, every outward action gated by your approval."
        actions={
          canManage && (
            <button className="btn btn-primary" onClick={() => setCreating((v) => !v)}>
              {creating ? "Close" : "+ New agent"}
            </button>
          )
        }
      />

      {/* Autonomy framing — spec §3.I / §10. */}
      <div className="card hypothesis-note">
        <span className="badge badge-green">
          <span className="dot" /> Human-controlled autonomy
        </span>
        <p className="muted" style={{ margin: "8px 0 0" }}>
          Agents only read governed data within a step budget and log every step. They never send,
          notify, or change anything on their own — any consequential action waits in the approval
          inbox below for a person to authorize.
        </p>
      </div>

      {note && <p className="ok" style={{ marginBottom: 14 }}>{note}</p>}

      {creating && canManage && (
        <CreateAgentForm
          templates={templates}
          metrics={publishedMetrics}
          onCreated={(a) => {
            setAgents((prev) => [a, ...prev]);
            setCreating(false);
            setNote(`Created agent "${a.name}".`);
          }}
          onCancel={() => setCreating(false)}
        />
      )}

      {/* ---- Approval inbox ---- */}
      <div className="section-h">
        Approval inbox{pending.length > 0 ? ` (${pending.length} pending)` : ""}
      </div>
      {pending.length === 0 ? (
        <div className="card">
          <p className="muted" style={{ margin: 0 }}>
            No actions awaiting approval. When an agent proposes a consequential action, it appears
            here for you to approve or reject.
          </p>
        </div>
      ) : (
        <div className="approval-list">
          {pending.map((ap) => (
            <div key={ap.id} className="card approval-card">
              <div className="approval-top">
                <span className="badge badge-orange">{ap.action_type}</span>
                <span className="muted" style={{ fontSize: 12 }}>
                  from {ap.agent_name} · {when(ap.created_at)}
                </span>
              </div>
              <div className="approval-title">{ap.title}</div>
              <p className="approval-detail muted">{ap.detail}</p>
              <ApprovalPayload payload={ap.payload} />
              {canApprove ? (
                <div className="approval-actions">
                  <button className="btn btn-primary" onClick={() => decide(ap, "approve")}>
                    Approve
                  </button>
                  <button className="btn btn-danger" onClick={() => decide(ap, "reject")}>
                    Reject
                  </button>
                </div>
              ) : (
                <p className="muted" style={{ fontSize: 12, marginBottom: 0 }}>
                  You do not have permission to approve agent actions.
                </p>
              )}
            </div>
          ))}
        </div>
      )}

      {/* ---- Agents ---- */}
      <div className="section-h">Agents</div>
      {agents.length === 0 ? (
        <div className="card">
          <p className="muted" style={{ margin: 0 }}>
            No agents yet.{" "}
            {canManage ? "Create one from a template to start monitoring your KPIs." : ""}
          </p>
        </div>
      ) : (
        <div className="agent-grid">
          {agents.map((a) => (
            <div key={a.id} className="card agent-card">
              <div className="agent-head">
                <span className={`badge agent-type agent-${a.agent_type}`}>{TYPE_LABEL[a.agent_type]}</span>
                {!a.enabled && <span className="badge">paused</span>}
                <span className="muted" style={{ marginLeft: "auto", fontSize: 12 }}>{a.cadence}</span>
              </div>
              <div className="agent-name">{a.name}</div>
              <p className="agent-goal muted">{a.goal || a.description || "No goal set."}</p>
              <div className="agent-meta">
                <span className="muted">
                  {a.can_propose_actions ? "Can propose actions (gated)" : "Read-only, no actions"}
                </span>
                <span className="muted">· budget {a.max_steps} steps</span>
              </div>
              <div className="agent-meta">
                <span className="muted" style={{ fontSize: 12 }}>Last run: {when(a.last_run_at)}</span>
              </div>
              <div className="agent-actions">
                {canManage && (
                  <button className="btn btn-primary" onClick={() => runAgent(a)}>
                    Run now
                  </button>
                )}
                <button className="btn" onClick={() => viewRuns(a)}>
                  Activity
                </button>
                {canManage && (
                  <>
                    <button className="link-btn" onClick={() => toggleEnabled(a)}>
                      {a.enabled ? "Pause" : "Resume"}
                    </button>
                    {" · "}
                    <button
                      className="link-btn"
                      style={{ color: "var(--danger)" }}
                      onClick={() => deleteAgent(a)}
                    >
                      Delete
                    </button>
                  </>
                )}
              </div>

              {runsForAgent?.agentId === a.id && (
                <div className="agent-runs">
                  {runsForAgent.runs.length === 0 ? (
                    <p className="muted" style={{ fontSize: 13, margin: 0 }}>No runs yet.</p>
                  ) : (
                    runsForAgent.runs.map((run) => (
                      <button key={run.id} className="run-row" onClick={() => openRunLog(run.id)}>
                        <span className={`run-dot run-${run.status}`} />
                        <span className="run-when">{when(run.started_at)}</span>
                        <span className="run-summary">{run.summary || run.status}</span>
                        {run.proposals_count > 0 && (
                          <span className="badge badge-orange">{run.proposals_count} proposed</span>
                        )}
                      </button>
                    ))
                  )}
                </div>
              )}
            </div>
          ))}
        </div>
      )}

      {/* ---- Run activity log drawer ---- */}
      {activeRun && (
        <RunLogDrawer
          run={activeRun.run}
          steps={activeRun.steps}
          stepTone={STEP_TONE}
          onClose={() => setActiveRun(null)}
        />
      )}
    </div>
  );
}

function ApprovalPayload({ payload }: { payload?: Record<string, unknown> }) {
  if (!payload) return null;
  const briefing = typeof payload.briefing === "string" ? payload.briefing : null;
  const findings = Array.isArray(payload.findings) ? (payload.findings as string[]) : null;
  const recipients = Array.isArray(payload.recipients) ? (payload.recipients as string[]) : null;
  return (
    <div className="approval-payload">
      {briefing && <pre className="approval-pre">{briefing}</pre>}
      {findings && findings.length > 0 && (
        <ul className="approval-findings">
          {findings.map((f, i) => (
            <li key={i}>{f}</li>
          ))}
        </ul>
      )}
      {recipients && recipients.length > 0 && (
        <div className="muted" style={{ fontSize: 12 }}>
          Recipients: {recipients.join(", ")}
        </div>
      )}
    </div>
  );
}

function RunLogDrawer({
  run,
  steps,
  stepTone,
  onClose,
}: {
  run: AgentRun;
  steps: AgentStep[];
  stepTone: Record<string, string>;
  onClose: () => void;
}) {
  return (
    <div className="drawer-backdrop" onClick={onClose}>
      <div className="drawer" onClick={(e) => e.stopPropagation()}>
        <div className="drawer-head">
          <div>
            <div className="drawer-title">{run.agent_name} — activity log</div>
            <div className="muted" style={{ fontSize: 12 }}>
              {when(run.started_at)} · {run.status} · {run.steps_count} steps
            </div>
          </div>
          <button className="link-btn" onClick={onClose}>
            Close
          </button>
        </div>
        <p className="muted" style={{ fontSize: 13 }}>{run.summary}</p>
        <ol className="step-list">
          {steps.map((st) => (
            <li key={st.id} className={`step-item ${stepTone[st.step_type] ?? ""}`}>
              <div className="step-top">
                <span className="step-type">{st.step_type}</span>
                <span className="step-title">{st.title}</span>
              </div>
              {st.detail && <p className="step-detail">{st.detail}</p>}
              {typeof st.data?.sql === "string" && (
                <pre className="step-sql mono">{st.data.sql as string}</pre>
              )}
            </li>
          ))}
        </ol>
      </div>
    </div>
  );
}

function CreateAgentForm({
  templates,
  metrics,
  onCreated,
  onCancel,
}: {
  templates: AgentTemplate[];
  metrics: Metric[];
  onCreated: (a: Agent) => void;
  onCancel: () => void;
}) {
  const [name, setName] = useState("");
  const [type, setType] = useState<AgentType>("monitoring");
  const [goal, setGoal] = useState("");
  const [cadence, setCadence] = useState("manual");
  const [maxSteps, setMaxSteps] = useState(25);
  const [canPropose, setCanPropose] = useState(false);
  const [recipients, setRecipients] = useState("");
  const [metricIds, setMetricIds] = useState<string[]>([]);
  const [focusMetricId, setFocusMetricId] = useState("");
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);

  function applyTemplate(t: AgentTemplate) {
    setName(t.name);
    setType(t.agent_type);
    setGoal(t.goal);
    setCadence(t.cadence);
    setCanPropose(t.can_propose_actions);
  }

  function toggleMetric(id: string) {
    setMetricIds((prev) => (prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]));
  }

  async function submit() {
    if (!name.trim()) {
      setErr("Name is required.");
      return;
    }
    setBusy(true);
    setErr(null);
    const res = await api<{ agent: Agent }>("/v1/agents", {
      method: "POST",
      body: JSON.stringify({
        name: name.trim(),
        agent_type: type,
        goal: goal.trim(),
        cadence,
        max_steps: maxSteps,
        can_propose_actions: canPropose,
        config: {
          metric_ids: metricIds,
          focus_metric_id: type === "investigation" ? focusMetricId : "",
          recipients: recipients
            .split(",")
            .map((s) => s.trim())
            .filter(Boolean),
        },
      }),
    });
    setBusy(false);
    if (res.ok && res.data) onCreated(res.data.agent);
    else setErr(res.error ?? "Could not create the agent.");
  }

  return (
    <div className="card create-agent">
      <div className="section-h" style={{ marginTop: 0 }}>New agent</div>

      <div className="template-row">
        {templates.map((t) => (
          <button key={t.id} className="template-chip" onClick={() => applyTemplate(t)} type="button">
            <strong>{t.name}</strong>
            <span className="muted">{t.description}</span>
          </button>
        ))}
      </div>

      <div className="form-grid">
        <div className="field">
          <label htmlFor="ag-name">Name</label>
          <input id="ag-name" className="input" value={name} onChange={(e) => setName(e.target.value)} />
        </div>
        <div className="field">
          <label htmlFor="ag-type">Type</label>
          <select
            id="ag-type"
            className="select"
            value={type}
            onChange={(e) => setType(e.target.value as AgentType)}
          >
            <option value="monitoring">Monitoring</option>
            <option value="briefing">Briefing</option>
            <option value="investigation">Investigation</option>
          </select>
        </div>
        <div className="field">
          <label htmlFor="ag-cadence">Cadence</label>
          <select
            id="ag-cadence"
            className="select"
            value={cadence}
            onChange={(e) => setCadence(e.target.value)}
          >
            <option value="manual">Manual</option>
            <option value="hourly">Hourly</option>
            <option value="daily">Daily</option>
            <option value="weekly">Weekly</option>
          </select>
        </div>
        <div className="field">
          <label htmlFor="ag-budget">Step budget ({maxSteps})</label>
          <input
            id="ag-budget"
            className="input"
            type="range"
            min={5}
            max={100}
            step={5}
            value={maxSteps}
            onChange={(e) => setMaxSteps(Number(e.target.value))}
          />
        </div>
      </div>

      <div className="field">
        <label htmlFor="ag-goal">Goal</label>
        <textarea
          id="ag-goal"
          className="input"
          rows={2}
          value={goal}
          onChange={(e) => setGoal(e.target.value)}
          placeholder="What should this agent accomplish?"
        />
      </div>

      <div className="field">
        <label>
          {type === "investigation" ? "Focus metric" : "Metrics in scope"}{" "}
          <span className="muted">(leave empty for all published metrics)</span>
        </label>
        {type === "investigation" ? (
          <select
            className="select"
            value={focusMetricId}
            onChange={(e) => setFocusMetricId(e.target.value)}
          >
            <option value="">All published metrics</option>
            {metrics
              .filter((m) => m.definition?.time_column)
              .map((m) => (
                <option key={m.id} value={m.id}>
                  {m.display_name}
                </option>
              ))}
          </select>
        ) : (
          <div className="metric-pick">
            {metrics.length === 0 ? (
              <span className="muted" style={{ fontSize: 13 }}>No published metrics.</span>
            ) : (
              metrics.map((m) => (
                <label key={m.id} className="metric-check">
                  <input
                    type="checkbox"
                    checked={metricIds.includes(m.id)}
                    onChange={() => toggleMetric(m.id)}
                  />
                  {m.display_name}
                </label>
              ))
            )}
          </div>
        )}
      </div>

      <div className="form-grid">
        <div className="field">
          <label htmlFor="ag-recipients">Recipients (comma-separated)</label>
          <input
            id="ag-recipients"
            className="input"
            value={recipients}
            onChange={(e) => setRecipients(e.target.value)}
            placeholder="ops@acme.test, lead@acme.test"
          />
        </div>
        <div className="field" style={{ justifyContent: "flex-end" }}>
          <label className="metric-check" style={{ marginTop: 22 }}>
            <input
              type="checkbox"
              checked={canPropose}
              onChange={(e) => setCanPropose(e.target.checked)}
            />
            May propose actions (still require approval)
          </label>
        </div>
      </div>

      {err && <p style={{ color: "var(--danger)" }}>{err}</p>}
      <div style={{ display: "flex", gap: 8 }}>
        <button className="btn btn-primary" disabled={busy} onClick={submit}>
          {busy ? "Creating…" : "Create agent"}
        </button>
        <button className="btn" onClick={onCancel}>
          Cancel
        </button>
      </div>
    </div>
  );
}
