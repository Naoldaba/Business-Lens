"use client";

import { useMemo, useState } from "react";
import PageHeader from "@/components/PageHeader";
import { api } from "@/lib/client";
import type {
  ActionRequest,
  ActionDestination,
  ActionType,
  ActionStatus,
  Task,
  Workflow,
  Metric,
} from "@/lib/api";

const ACTION_LABELS: Record<ActionType, string> = {
  create_task: "Create follow-up task",
  draft_email: "Draft email",
  draft_notification: "Draft notification",
  push_summary: "Push weekly summary",
  push_metric: "Push metric",
  trigger_workflow: "Workflow action",
};

const OUTWARD_TYPES: ActionType[] = ["draft_email", "draft_notification", "push_summary", "push_metric"];

function statusBadge(s: ActionStatus): string {
  switch (s) {
    case "pending":
      return "badge-amber";
    case "executed":
      return "badge-green";
    case "rejected":
    case "failed":
      return "badge-red";
    case "rolled_back":
      return "";
    default:
      return "";
  }
}

function timeAgo(iso?: string): string {
  if (!iso) return "";
  const d = new Date(iso).getTime();
  if (Number.isNaN(d)) return "";
  const mins = Math.round((Date.now() - d) / 60000);
  if (mins < 1) return "just now";
  if (mins < 60) return `${mins}m ago`;
  const hrs = Math.round(mins / 60);
  if (hrs < 24) return `${hrs}h ago`;
  return `${Math.round(hrs / 24)}d ago`;
}

type Tab = "inbox" | "history" | "tasks" | "workflows" | "destinations";

export default function ActionsClient({
  actions: initialActions,
  tasks: initialTasks,
  destinations: initialDestinations,
  workflows: initialWorkflows,
  metrics,
  canManage,
  canApprove,
}: {
  actions: ActionRequest[];
  tasks: Task[];
  destinations: ActionDestination[];
  workflows: Workflow[];
  metrics: Metric[];
  canManage: boolean;
  canApprove: boolean;
}) {
  const [actions, setActions] = useState(initialActions);
  const [tasks, setTasks] = useState(initialTasks);
  const [destinations, setDestinations] = useState(initialDestinations);
  const [workflows, setWorkflows] = useState(initialWorkflows);
  const [tab, setTab] = useState<Tab>("inbox");
  const [composing, setComposing] = useState(false);

  const pending = useMemo(() => actions.filter((a) => a.status === "pending"), [actions]);
  const history = useMemo(() => actions.filter((a) => a.status !== "pending"), [actions]);
  const publishedMetrics = useMemo(() => metrics.filter((m) => m.status === "published"), [metrics]);

  async function refreshActions() {
    const res = await api<{ actions: ActionRequest[] }>("/v1/actions");
    if (res.ok && res.data) setActions(res.data.actions ?? []);
  }

  async function decide(id: string, decision: "approve" | "reject") {
    const res = await api<{ action: ActionRequest }>(`/v1/actions/${id}/decision`, {
      method: "POST",
      body: JSON.stringify({ decision }),
    });
    if (res.ok && res.data) {
      setActions((prev) => prev.map((a) => (a.id === id ? res.data!.action : a)));
      // Approving a create_task action executes it and inserts a task; refetch
      // so the Tasks tab reflects it without a full page reload.
      if (decision === "approve") {
        const t = await api<{ tasks: Task[] }>("/v1/tasks");
        if (t.ok && t.data) setTasks(t.data.tasks ?? []);
      }
    }
  }

  async function rollback(id: string) {
    const res = await api<{ action: ActionRequest }>(`/v1/actions/${id}/rollback`, { method: "POST" });
    if (res.ok && res.data) {
      setActions((prev) => prev.map((a) => (a.id === id ? res.data!.action : a)));
      const t = await api<{ tasks: Task[] }>("/v1/tasks");
      if (t.ok && t.data) setTasks(t.data.tasks ?? []);
    }
  }

  const tabs: { value: Tab; label: string; count?: number }[] = [
    { value: "inbox", label: "Approval inbox", count: pending.length },
    { value: "history", label: "History" },
    { value: "tasks", label: "Tasks" },
    { value: "workflows", label: "Workflows" },
    { value: "destinations", label: "Destinations" },
  ];

  return (
    <div className="page analyst-page">
      <PageHeader
        title="Controlled Actions"
        subtitle="Turn analysis into action — every write, message, or workflow runs only after explicit human approval."
        actions={
          canManage && (
            <button className="btn btn-primary" onClick={() => setComposing(true)}>
              + New action
            </button>
          )
        }
      />

      {/* Human-control framing — spec §3.J / §10. */}
      <div className="card hypothesis-note">
        <span className="badge badge-green">
          <span className="dot" /> Approval-gated &amp; reversible
        </span>
        <p className="muted" style={{ margin: "8px 0 0" }}>
          Nothing here happens on its own. Each action is composed with a <em>dry-run preview</em>,
          waits for a human to approve it, and — where the effect supports it — can be rolled back.
          Outward delivery is recorded as intent (transport deferred).
        </p>
      </div>

      <div className="segmented" style={{ marginBottom: 16 }}>
        {tabs.map((t) => (
          <button
            key={t.value}
            className={`seg${tab === t.value ? " on" : ""}`}
            onClick={() => setTab(t.value)}
          >
            {t.label}
            {t.count ? ` (${t.count})` : ""}
          </button>
        ))}
      </div>

      {tab === "inbox" && (
        <ActionList
          actions={pending}
          canApprove={canApprove}
          onDecide={decide}
          onRollback={rollback}
          empty="No actions awaiting approval."
        />
      )}
      {tab === "history" && (
        <ActionList
          actions={history}
          canApprove={canApprove}
          onDecide={decide}
          onRollback={rollback}
          empty="No past actions yet."
        />
      )}
      {tab === "tasks" && (
        <TasksPanel tasks={tasks} canManage={canManage} onChange={setTasks} />
      )}
      {tab === "workflows" && (
        <WorkflowsPanel
          workflows={workflows}
          metrics={publishedMetrics}
          destinations={destinations}
          canManage={canManage}
          onChange={setWorkflows}
          onFired={refreshActions}
        />
      )}
      {tab === "destinations" && (
        <DestinationsPanel
          destinations={destinations}
          canManage={canManage}
          onChange={setDestinations}
        />
      )}

      {composing && (
        <ActionComposer
          destinations={destinations}
          metrics={publishedMetrics}
          onClose={() => setComposing(false)}
          onCreated={(a) => {
            setActions((prev) => [a, ...prev]);
            setComposing(false);
            setTab("inbox");
          }}
        />
      )}
    </div>
  );
}

function ActionList({
  actions,
  canApprove,
  onDecide,
  onRollback,
  empty,
}: {
  actions: ActionRequest[];
  canApprove: boolean;
  onDecide: (id: string, d: "approve" | "reject") => void;
  onRollback: (id: string) => void;
  empty: string;
}) {
  if (actions.length === 0) {
    return (
      <div className="card">
        <p className="muted" style={{ margin: 0 }}>
          {empty}
        </p>
      </div>
    );
  }
  return (
    <div className="insight-list">
      {actions.map((a) => (
        <ActionCard key={a.id} action={a} canApprove={canApprove} onDecide={onDecide} onRollback={onRollback} />
      ))}
    </div>
  );
}

function ActionCard({
  action: a,
  canApprove,
  onDecide,
  onRollback,
}: {
  action: ActionRequest;
  canApprove: boolean;
  onDecide: (id: string, d: "approve" | "reject") => void;
  onRollback: (id: string) => void;
}) {
  const preview = (a.preview ?? {}) as Record<string, unknown>;
  const result = (a.result ?? {}) as Record<string, unknown>;
  const reversible = a.action_type === "create_task";
  return (
    <div className="card insight-card">
      <div className="insight-top">
        <span className={`badge ${statusBadge(a.status)}`}>{a.status.replace("_", " ")}</span>
        <span className="kind-chip">{ACTION_LABELS[a.action_type] ?? a.action_type}</span>
        {a.source_type === "workflow" && (
          <span className="badge badge-green hyp-pill">workflow</span>
        )}
        {a.destination_name && (
          <span className="muted mono" style={{ fontSize: 12 }}>
            → {a.destination_name}
          </span>
        )}
        <span className="muted" style={{ marginLeft: "auto", fontSize: 12 }}>
          {timeAgo(a.created_at)}
        </span>
      </div>
      <div className="insight-headline">{a.title}</div>
      {a.detail && <p className="insight-detail">{a.detail}</p>}

      {typeof preview.summary === "string" && (
        <div className="preview-box">
          <div className="preview-label">Dry-run preview</div>
          <p style={{ margin: "4px 0 0" }}>{preview.summary as string}</p>
          {typeof preview.body_preview === "string" && preview.body_preview && (
            <pre className="mono preview-body">{preview.body_preview as string}</pre>
          )}
          {typeof preview.value === "string" && (
            <p className="mono" style={{ margin: "6px 0 0" }}>
              {String(preview.metric ?? "")}: {preview.value as string}
            </p>
          )}
          {typeof preview.delivery === "string" && (
            <p className="muted" style={{ margin: "6px 0 0", fontSize: 12 }}>
              {preview.delivery as string}
            </p>
          )}
        </div>
      )}

      {typeof result.message === "string" && (
        <p className="ok" style={{ margin: "8px 0 0", fontSize: 13 }}>
          {result.message as string}
        </p>
      )}

      {a.status === "pending" ? (
        canApprove ? (
          <div className="insight-actions">
            <button className="btn btn-primary" onClick={() => onDecide(a.id, "approve")}>
              Approve &amp; execute
            </button>
            <button className="link-btn" style={{ color: "var(--danger)" }} onClick={() => onDecide(a.id, "reject")}>
              Reject
            </button>
          </div>
        ) : (
          <p className="muted" style={{ marginTop: 10, fontSize: 12 }}>
            Awaiting approval by someone with the approve permission.
          </p>
        )
      ) : (
        <div className="insight-actions">
          {a.decided_by_name && (
            <span className="muted" style={{ fontSize: 12 }}>
              {a.status === "rejected" ? "Rejected" : "Decided"} by {a.decided_by_name}
            </span>
          )}
          {a.status === "executed" && reversible && a.rollback_ref && canApprove && (
            <button className="link-btn" onClick={() => onRollback(a.id)}>
              Roll back
            </button>
          )}
        </div>
      )}
    </div>
  );
}

// --- Composer ------------------------------------------------------------

function ActionComposer({
  destinations,
  metrics,
  onClose,
  onCreated,
}: {
  destinations: ActionDestination[];
  metrics: Metric[];
  onClose: () => void;
  onCreated: (a: ActionRequest) => void;
}) {
  const [actionType, setActionType] = useState<ActionType>("create_task");
  const [title, setTitle] = useState("");
  const [destinationId, setDestinationId] = useState("");
  const [taskDetail, setTaskDetail] = useState("");
  const [priority, setPriority] = useState("normal");
  const [subject, setSubject] = useState("");
  const [body, setBody] = useState("");
  const [metricId, setMetricId] = useState("");
  const [preview, setPreview] = useState<Record<string, unknown> | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const isOutward = OUTWARD_TYPES.includes(actionType);
  const needsMetric = actionType === "push_metric";

  function buildBody(previewOnly: boolean) {
    return JSON.stringify({
      action_type: actionType,
      title: title.trim() || ACTION_LABELS[actionType],
      destination_id: isOutward ? destinationId : "",
      preview: previewOnly,
      payload: {
        task_title: title.trim(),
        task_detail: taskDetail.trim(),
        priority,
        subject: subject.trim(),
        body: body.trim(),
        metric_id: needsMetric ? metricId : "",
      },
    });
  }

  async function doPreview() {
    setError(null);
    if (isOutward && !destinationId) {
      setError("Choose a destination first.");
      return;
    }
    if (needsMetric && !metricId) {
      setError("Choose a metric first.");
      return;
    }
    setBusy(true);
    const res = await api<{ preview: Record<string, unknown> }>("/v1/actions", {
      method: "POST",
      body: buildBody(true),
    });
    setBusy(false);
    if (res.ok && res.data) setPreview(res.data.preview);
    else setError(res.error ?? "Preview failed.");
  }

  async function submit() {
    setError(null);
    setBusy(true);
    const res = await api<{ action: ActionRequest }>("/v1/actions", {
      method: "POST",
      body: buildBody(false),
    });
    setBusy(false);
    if (res.ok && res.data) onCreated(res.data.action);
    else setError(res.error ?? "Could not submit the action.");
  }

  return (
    <div className="modal-backdrop" onClick={onClose}>
      <div className="modal card" onClick={(e) => e.stopPropagation()}>
        <div className="section-h" style={{ marginTop: 0 }}>Compose a controlled action</div>
        <div className="form-grid">
          <label>
            Action
            <select className="select" value={actionType} onChange={(e) => { setActionType(e.target.value as ActionType); setPreview(null); }}>
              {(Object.keys(ACTION_LABELS) as ActionType[])
                .filter((t) => t !== "trigger_workflow")
                .map((t) => (
                  <option key={t} value={t}>
                    {ACTION_LABELS[t]}
                  </option>
                ))}
            </select>
          </label>
          <label>
            Title
            <input className="input" value={title} onChange={(e) => setTitle(e.target.value)} placeholder={ACTION_LABELS[actionType]} />
          </label>

          {isOutward && (
            <label>
              Destination
              <select className="select" value={destinationId} onChange={(e) => setDestinationId(e.target.value)}>
                <option value="">Select a connected tool…</option>
                {destinations.map((d) => (
                  <option key={d.id} value={d.id}>
                    {d.name} ({d.kind})
                  </option>
                ))}
              </select>
            </label>
          )}

          {actionType === "create_task" && (
            <label>
              Priority
              <select className="select" value={priority} onChange={(e) => setPriority(e.target.value)}>
                <option value="low">Low</option>
                <option value="normal">Normal</option>
                <option value="high">High</option>
              </select>
            </label>
          )}

          {needsMetric && (
            <label>
              Metric
              <select className="select" value={metricId} onChange={(e) => { setMetricId(e.target.value); setPreview(null); }}>
                <option value="">Select a published metric…</option>
                {metrics.map((m) => (
                  <option key={m.id} value={m.id}>
                    {m.display_name}
                  </option>
                ))}
              </select>
            </label>
          )}
        </div>

        {actionType === "create_task" && (
          <label className="block-label">
            Detail
            <textarea className="input" rows={3} value={taskDetail} onChange={(e) => setTaskDetail(e.target.value)} />
          </label>
        )}
        {(actionType === "draft_email" || actionType === "draft_notification") && (
          <>
            <label className="block-label">
              Subject
              <input className="input" value={subject} onChange={(e) => setSubject(e.target.value)} />
            </label>
            <label className="block-label">
              Message
              <textarea className="input" rows={4} value={body} onChange={(e) => setBody(e.target.value)} />
            </label>
          </>
        )}

        {preview && typeof preview.summary === "string" && (
          <div className="preview-box">
            <div className="preview-label">Dry-run preview</div>
            <p style={{ margin: "4px 0 0" }}>{preview.summary as string}</p>
            {typeof preview.error === "string" && <p className="err" style={{ margin: "6px 0 0" }}>{preview.error as string}</p>}
            {typeof preview.delivery === "string" && (
              <p className="muted" style={{ margin: "6px 0 0", fontSize: 12 }}>{preview.delivery as string}</p>
            )}
          </div>
        )}

        {error && <p className="err" style={{ marginTop: 10 }}>{error}</p>}

        <div className="modal-actions">
          <button className="btn" disabled={busy} onClick={doPreview}>
            {busy ? "…" : "Preview"}
          </button>
          <button className="btn btn-primary" disabled={busy} onClick={submit}>
            Submit for approval
          </button>
          <button className="link-btn" onClick={onClose}>
            Cancel
          </button>
        </div>
      </div>
    </div>
  );
}

// --- Tasks ---------------------------------------------------------------

function TasksPanel({
  tasks,
  canManage,
  onChange,
}: {
  tasks: Task[];
  canManage: boolean;
  onChange: (t: Task[]) => void;
}) {
  const [title, setTitle] = useState("");
  const [busy, setBusy] = useState(false);

  async function add() {
    if (!title.trim()) return;
    setBusy(true);
    const res = await api<{ task: Task }>("/v1/tasks", {
      method: "POST",
      body: JSON.stringify({ title: title.trim(), source_type: "manual" }),
    });
    setBusy(false);
    if (res.ok && res.data) {
      onChange([res.data.task, ...tasks]);
      setTitle("");
    }
  }

  async function setStatus(id: string, status: Task["status"]) {
    const res = await api<{ task: Task }>(`/v1/tasks/${id}/status`, {
      method: "POST",
      body: JSON.stringify({ status }),
    });
    if (res.ok && res.data) onChange(tasks.map((t) => (t.id === id ? res.data!.task : t)));
  }

  return (
    <div>
      {canManage && (
        <div className="card" style={{ marginBottom: 14 }}>
          <div className="save-inline">
            <input
              className="input"
              style={{ flex: 1 }}
              placeholder="Add a follow-up task…"
              value={title}
              onChange={(e) => setTitle(e.target.value)}
              onKeyDown={(e) => e.key === "Enter" && add()}
            />
            <button className="btn btn-primary" disabled={busy} onClick={add}>
              Add
            </button>
          </div>
        </div>
      )}
      {tasks.length === 0 ? (
        <div className="card">
          <p className="muted" style={{ margin: 0 }}>
            No tasks yet. Approve a “create task” action, or add one directly.
          </p>
        </div>
      ) : (
        <div className="card" style={{ padding: 0 }}>
          <table className="data">
            <thead>
              <tr>
                <th>Task</th>
                <th>Source</th>
                <th>Priority</th>
                <th>Status</th>
                {canManage && <th />}
              </tr>
            </thead>
            <tbody>
              {tasks.map((t) => (
                <tr key={t.id} style={{ opacity: t.status === "cancelled" ? 0.55 : 1 }}>
                  <td>
                    {t.title}
                    {t.detail && <div className="muted" style={{ fontSize: 12 }}>{t.detail}</div>}
                  </td>
                  <td className="muted" style={{ fontSize: 12 }}>{t.source_type}</td>
                  <td>
                    <span className="kind-chip">{t.priority}</span>
                  </td>
                  <td>
                    <span className={`badge ${t.status === "done" ? "badge-green" : ""}`}>{t.status}</span>
                  </td>
                  {canManage && (
                    <td style={{ textAlign: "right", whiteSpace: "nowrap" }}>
                      {t.status === "open" ? (
                        <>
                          <button className="link-btn" onClick={() => setStatus(t.id, "done")}>
                            Done
                          </button>
                          {" · "}
                          <button className="link-btn" style={{ color: "var(--danger)" }} onClick={() => setStatus(t.id, "cancelled")}>
                            Cancel
                          </button>
                        </>
                      ) : (
                        <button className="link-btn" onClick={() => setStatus(t.id, "open")}>
                          Reopen
                        </button>
                      )}
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}

// --- Workflows -----------------------------------------------------------

function WorkflowsPanel({
  workflows,
  metrics,
  destinations,
  canManage,
  onChange,
  onFired,
}: {
  workflows: Workflow[];
  metrics: Metric[];
  destinations: ActionDestination[];
  canManage: boolean;
  onChange: (w: Workflow[]) => void;
  onFired: () => void;
}) {
  const [adding, setAdding] = useState(false);
  const [name, setName] = useState("");
  const [metricId, setMetricId] = useState("");
  const [comparison, setComparison] = useState("gte");
  const [threshold, setThreshold] = useState("");
  const [actionType, setActionType] = useState<ActionType>("create_task");
  const [destinationId, setDestinationId] = useState("");
  const [busy, setBusy] = useState(false);
  const [note, setNote] = useState<string | null>(null);

  const isOutward = OUTWARD_TYPES.includes(actionType);

  async function create() {
    if (!name.trim() || !metricId) return;
    setBusy(true);
    const res = await api<{ workflow: Workflow }>("/v1/workflows", {
      method: "POST",
      body: JSON.stringify({
        name: name.trim(),
        trigger_type: "metric_threshold",
        metric_id: metricId,
        comparison,
        threshold: Number(threshold) || 0,
        action_type: actionType,
        destination_id: isOutward ? destinationId : "",
        cadence: "daily",
      }),
    });
    setBusy(false);
    if (res.ok && res.data) {
      onChange([res.data.workflow, ...workflows]);
      setAdding(false);
      setName("");
      setThreshold("");
      setMetricId("");
    }
  }

  async function toggle(w: Workflow) {
    const res = await api<{ workflow: Workflow }>(`/v1/workflows/${w.id}`, {
      method: "PATCH",
      body: JSON.stringify({ enabled: !w.enabled }),
    });
    if (res.ok && res.data) onChange(workflows.map((x) => (x.id === w.id ? res.data!.workflow : x)));
  }

  async function remove(id: string) {
    const res = await api(`/v1/workflows/${id}`, { method: "DELETE" });
    if (res.ok) onChange(workflows.filter((x) => x.id !== id));
  }

  async function run(id: string) {
    setNote(null);
    const res = await api<{ fired: boolean; error?: string }>(`/v1/workflows/${id}/run`, { method: "POST" });
    if (res.ok && res.data) {
      setNote(res.data.fired ? "Condition met — a pending action was queued for approval." : "Condition not met; nothing queued.");
      if (res.data.fired) onFired();
    }
  }

  return (
    <div>
      <p className="muted" style={{ marginTop: -4, marginBottom: 14, fontSize: 13 }}>
        A workflow watches a governed metric and, when its condition is met, <em>queues a pending
        action for approval</em> — it never acts on its own.
      </p>
      {canManage && !adding && (
        <button className="btn" style={{ marginBottom: 14 }} onClick={() => setAdding(true)}>
          + New workflow
        </button>
      )}
      {note && <p className="ok" style={{ marginBottom: 12 }}>{note}</p>}

      {adding && (
        <div className="card" style={{ marginBottom: 14 }}>
          <div className="form-grid">
            <label>
              Name
              <input className="input" value={name} onChange={(e) => setName(e.target.value)} />
            </label>
            <label>
              When metric
              <select className="select" value={metricId} onChange={(e) => setMetricId(e.target.value)}>
                <option value="">Select…</option>
                {metrics.map((m) => (
                  <option key={m.id} value={m.id}>
                    {m.display_name}
                  </option>
                ))}
              </select>
            </label>
            <label>
              Is
              <select className="select" value={comparison} onChange={(e) => setComparison(e.target.value)}>
                <option value="gte">at or above</option>
                <option value="gt">above</option>
                <option value="lte">at or below</option>
                <option value="lt">below</option>
              </select>
            </label>
            <label>
              Threshold
              <input className="input" value={threshold} onChange={(e) => setThreshold(e.target.value)} placeholder="e.g. 100000" />
            </label>
            <label>
              Propose
              <select className="select" value={actionType} onChange={(e) => setActionType(e.target.value as ActionType)}>
                {(Object.keys(ACTION_LABELS) as ActionType[])
                  .filter((t) => t !== "trigger_workflow")
                  .map((t) => (
                    <option key={t} value={t}>
                      {ACTION_LABELS[t]}
                    </option>
                  ))}
              </select>
            </label>
            {isOutward && (
              <label>
                Destination
                <select className="select" value={destinationId} onChange={(e) => setDestinationId(e.target.value)}>
                  <option value="">Select…</option>
                  {destinations.map((d) => (
                    <option key={d.id} value={d.id}>
                      {d.name} ({d.kind})
                    </option>
                  ))}
                </select>
              </label>
            )}
          </div>
          <div className="modal-actions">
            <button className="btn btn-primary" disabled={busy} onClick={create}>
              Create workflow
            </button>
            <button className="link-btn" onClick={() => setAdding(false)}>
              Cancel
            </button>
          </div>
        </div>
      )}

      {workflows.length === 0 ? (
        <div className="card">
          <p className="muted" style={{ margin: 0 }}>
            No workflows yet.
          </p>
        </div>
      ) : (
        <div className="card" style={{ padding: 0 }}>
          <table className="data">
            <thead>
              <tr>
                <th>Workflow</th>
                <th>Condition</th>
                <th>Proposes</th>
                <th>Status</th>
                {canManage && <th />}
              </tr>
            </thead>
            <tbody>
              {workflows.map((w) => (
                <tr key={w.id} style={{ opacity: w.enabled ? 1 : 0.6 }}>
                  <td>{w.name}</td>
                  <td className="muted" style={{ fontSize: 13 }}>
                    <span className="mono">{w.metric_name || w.metric_key}</span> {w.comparison}{" "}
                    {w.threshold.toLocaleString()}
                  </td>
                  <td>
                    <span className="kind-chip">{ACTION_LABELS[w.action_type] ?? w.action_type}</span>
                  </td>
                  <td>
                    <span className={`badge ${w.enabled ? "badge-green" : ""}`}>
                      {w.enabled ? "enabled" : "paused"}
                    </span>
                  </td>
                  {canManage && (
                    <td style={{ textAlign: "right", whiteSpace: "nowrap" }}>
                      <button className="link-btn" onClick={() => run(w.id)}>
                        Run now
                      </button>
                      {" · "}
                      <button className="link-btn" onClick={() => toggle(w)}>
                        {w.enabled ? "Pause" : "Enable"}
                      </button>
                      {" · "}
                      <button className="link-btn" style={{ color: "var(--danger)" }} onClick={() => remove(w.id)}>
                        Delete
                      </button>
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}

// --- Destinations --------------------------------------------------------

function DestinationsPanel({
  destinations,
  canManage,
  onChange,
}: {
  destinations: ActionDestination[];
  canManage: boolean;
  onChange: (d: ActionDestination[]) => void;
}) {
  const [name, setName] = useState("");
  const [kind, setKind] = useState("email");
  const [target, setTarget] = useState("");
  const [busy, setBusy] = useState(false);

  async function add() {
    if (!name.trim()) return;
    setBusy(true);
    const config: Record<string, string> = {};
    if (kind === "email") config.address = target.trim();
    else if (kind === "slack") config.channel = target.trim();
    else if (kind === "webhook") config.url = target.trim();
    const res = await api<{ destination: ActionDestination }>("/v1/action-destinations", {
      method: "POST",
      body: JSON.stringify({ name: name.trim(), kind, config }),
    });
    setBusy(false);
    if (res.ok && res.data) {
      onChange([res.data.destination, ...destinations]);
      setName("");
      setTarget("");
    }
  }

  async function remove(id: string) {
    const res = await api(`/v1/action-destinations/${id}`, { method: "DELETE" });
    if (res.ok) onChange(destinations.filter((d) => d.id !== id));
  }

  return (
    <div>
      <p className="muted" style={{ marginTop: -4, marginBottom: 14, fontSize: 13 }}>
        Connected tools an outward action can target. Delivery is recorded as intent in this release
        (real transport is a later hardening step).
      </p>
      {canManage && (
        <div className="card" style={{ marginBottom: 14 }}>
          <div className="form-grid">
            <label>
              Name
              <input className="input" value={name} onChange={(e) => setName(e.target.value)} />
            </label>
            <label>
              Kind
              <select className="select" value={kind} onChange={(e) => setKind(e.target.value)}>
                <option value="email">Email</option>
                <option value="slack">Slack</option>
                <option value="webhook">Webhook</option>
                <option value="task">Task system</option>
              </select>
            </label>
            {kind !== "task" && (
              <label>
                {kind === "email" ? "Address" : kind === "slack" ? "Channel" : "URL"}
                <input className="input" value={target} onChange={(e) => setTarget(e.target.value)} />
              </label>
            )}
          </div>
          <div className="modal-actions">
            <button className="btn btn-primary" disabled={busy} onClick={add}>
              Add destination
            </button>
          </div>
        </div>
      )}
      {destinations.length === 0 ? (
        <div className="card">
          <p className="muted" style={{ margin: 0 }}>
            No destinations configured.
          </p>
        </div>
      ) : (
        <div className="card" style={{ padding: 0 }}>
          <table className="data">
            <thead>
              <tr>
                <th>Name</th>
                <th>Kind</th>
                {canManage && <th />}
              </tr>
            </thead>
            <tbody>
              {destinations.map((d) => (
                <tr key={d.id}>
                  <td>{d.name}</td>
                  <td>
                    <span className="kind-chip">{d.kind}</span>
                  </td>
                  {canManage && (
                    <td style={{ textAlign: "right" }}>
                      <button className="link-btn" style={{ color: "var(--danger)" }} onClick={() => remove(d.id)}>
                        Remove
                      </button>
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}
