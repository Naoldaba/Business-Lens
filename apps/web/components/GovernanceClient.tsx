"use client";

import { useEffect, useMemo, useState } from "react";
import PageHeader from "@/components/PageHeader";
import { api } from "@/lib/client";
import type {
  GovernanceSettings,
  ConnectorType,
  SensitiveColumn,
  Sensitivity,
  ColumnMasking,
  LLMCatalog,
} from "@/lib/api";

const SENS_LABEL: Record<Sensitivity, string> = {
  none: "Not sensitive",
  pii: "Personal data",
  sensitive: "Sensitive",
  restricted: "Restricted",
};

function sensClass(s: Sensitivity): string {
  return s === "none" ? "sens-chip" : `sens-chip sens-${s}`;
}

export default function GovernanceClient({
  governance,
  connectors,
  columns: initialColumns,
  canManage,
}: {
  governance: GovernanceSettings | null;
  connectors: ConnectorType[];
  columns: SensitiveColumn[];
  canManage: boolean;
}) {
  const fallback: GovernanceSettings = {
    retention_days: 0,
    masking_enabled: true,
    export_enabled: true,
    approved_source_kinds: ["postgres", "file"],
    approved_models: [],
    updated_at: "",
  };
  const [gov, setGov] = useState<GovernanceSettings>(governance ?? fallback);
  const [columns, setColumns] = useState(initialColumns);
  const [saving, setSaving] = useState(false);
  const [note, setNote] = useState<string | null>(null);
  const [catalog, setCatalog] = useState<LLMCatalog | null>(null);

  // Load the models offered by the LLM providers configured in .env, so the
  // approved-models allow-list is a selection rather than free-text entry.
  useEffect(() => {
    let alive = true;
    api<LLMCatalog>("/v1/governance/models").then((r) => {
      if (alive && r.ok && r.data) setCatalog(r.data);
    });
    return () => {
      alive = false;
    };
  }, []);

  const approved = useMemo(() => new Set(gov.approved_source_kinds), [gov.approved_source_kinds]);
  const approvedModels = useMemo(() => new Set(gov.approved_models), [gov.approved_models]);

  function toggleKind(kind: string) {
    setGov((g) => {
      const set = new Set(g.approved_source_kinds);
      if (set.has(kind)) set.delete(kind);
      else set.add(kind);
      return { ...g, approved_source_kinds: Array.from(set) };
    });
  }

  function toggleModel(model: string) {
    setGov((g) => {
      const set = new Set(g.approved_models);
      if (set.has(model)) set.delete(model);
      else set.add(model);
      return { ...g, approved_models: Array.from(set) };
    });
  }

  // Models already approved that no longer belong to any configured provider —
  // kept visible so they are preserved (or can be removed), never silently lost.
  const extraModels = useMemo(() => {
    if (!catalog) return [] as string[];
    const known = new Set(catalog.providers.flatMap((p) => p.models));
    return gov.approved_models.filter((m) => !known.has(m));
  }, [catalog, gov.approved_models]);

  const configuredProviders = catalog?.providers.filter((p) => p.configured) ?? [];

  async function save() {
    setSaving(true);
    setNote(null);
    const res = await api<{ governance: GovernanceSettings }>("/v1/governance", {
      method: "PUT",
      body: JSON.stringify({
        retention_days: Number(gov.retention_days) || 0,
        masking_enabled: gov.masking_enabled,
        export_enabled: gov.export_enabled,
        approved_source_kinds: gov.approved_source_kinds,
        approved_models: gov.approved_models,
      }),
    });
    setSaving(false);
    if (res.ok && res.data) {
      setGov(res.data.governance);
      setNote("Governance policy saved.");
    } else {
      setNote(res.error ?? "Could not save.");
    }
  }

  return (
    <div className="page analyst-page">
      <PageHeader
        title="Governance"
        subtitle="Data-governance posture — sensitive-data masking, retention, approved sources and models, and the connector catalog."
      />

      <div className="card hypothesis-note">
        <span className="badge badge-green">
          <span className="dot" /> Least privilege &amp; data protection
        </span>
        <p className="muted" style={{ margin: "8px 0 0" }}>
          Columns are auto-classified for sensitivity at discovery; when masking is on, classified
          values are masked before they leave the data plane. Sources connect read-only, and only
          approved connector kinds can be added.
        </p>
      </div>

      {/* Policy */}
      <div className="section-h">Policy</div>
      <div className="card">
        <div className="form-grid">
          <label>
            Data retention (days)
            <input
              className="input"
              type="number"
              min={0}
              value={gov.retention_days}
              disabled={!canManage}
              onChange={(e) => setGov({ ...gov, retention_days: Number(e.target.value) })}
            />
            <span className="muted" style={{ fontSize: 11 }}>0 = keep indefinitely</span>
          </label>
          <label>
            Sensitive-data masking
            <select
              className="select"
              value={gov.masking_enabled ? "on" : "off"}
              disabled={!canManage}
              onChange={(e) => setGov({ ...gov, masking_enabled: e.target.value === "on" })}
            >
              <option value="on">Enabled</option>
              <option value="off">Disabled</option>
            </select>
          </label>
          <label>
            Result &amp; dashboard export
            <select
              className="select"
              value={gov.export_enabled ? "on" : "off"}
              disabled={!canManage}
              onChange={(e) => setGov({ ...gov, export_enabled: e.target.value === "on" })}
            >
              <option value="on">Allowed</option>
              <option value="off">Withheld</option>
            </select>
          </label>
        </div>

        <div className="section-h" style={{ fontSize: 13, marginTop: 18 }}>Approved models</div>
        <p className="muted" style={{ fontSize: 11, margin: "0 0 10px" }}>
          Models offered by the LLM providers configured in <code>.env</code>. Approve the ones
          analysts and agents may use.
        </p>
        {!catalog ? (
          <p className="muted" style={{ fontSize: 12 }}>Loading models…</p>
        ) : configuredProviders.length === 0 && extraModels.length === 0 ? (
          <p className="muted" style={{ fontSize: 12 }}>
            No LLM providers are configured in <code>.env</code>. Set a provider API key
            (<code>ANTHROPIC_API_KEY</code>, <code>GEMINI_API_KEY</code>, or <code>OPENAI_API_KEY</code>)
            to choose approved models.
          </p>
        ) : (
          <div className="model-groups">
            {configuredProviders.map((p) => (
              <div key={p.id} className="model-group">
                <div className="model-group-head">
                  <span>{p.label}</span>
                  {p.active && (
                    <span className="badge badge-green">
                      <span className="dot" /> active
                    </span>
                  )}
                </div>
                <div className="connector-grid">
                  {p.models.map((m) => (
                    <label key={m} className="chk-row" style={{ display: "flex", gap: 8, alignItems: "center" }}>
                      <input
                        type="checkbox"
                        checked={approvedModels.has(m)}
                        disabled={!canManage}
                        onChange={() => toggleModel(m)}
                      />
                      <span className="mono" style={{ fontSize: 12 }}>{m}</span>
                      {m === catalog.active_model && (
                        <span className="muted" style={{ fontSize: 11 }}>default</span>
                      )}
                    </label>
                  ))}
                </div>
              </div>
            ))}
            {extraModels.length > 0 && (
              <div className="model-group">
                <div className="model-group-head">
                  <span>Other</span>
                  <span className="muted" style={{ fontSize: 11 }}>no configured provider</span>
                </div>
                <div className="connector-grid">
                  {extraModels.map((m) => (
                    <label key={m} className="chk-row" style={{ display: "flex", gap: 8, alignItems: "center" }}>
                      <input
                        type="checkbox"
                        checked
                        disabled={!canManage}
                        onChange={() => toggleModel(m)}
                      />
                      <span className="mono" style={{ fontSize: 12 }}>{m}</span>
                      <span className="muted" style={{ fontSize: 11 }}>unavailable</span>
                    </label>
                  ))}
                </div>
              </div>
            )}
          </div>
        )}

        <div className="section-h" style={{ fontSize: 13, marginTop: 18 }}>Approved source kinds</div>
        <div className="connector-grid">
          {connectors.map((c) => (
            <label key={c.kind} className="chk-row" style={{ display: "flex", gap: 8, alignItems: "center" }}>
              <input
                type="checkbox"
                checked={approved.has(c.kind)}
                disabled={!canManage}
                onChange={() => toggleKind(c.kind)}
              />
              <span>{c.label}</span>
              {c.availability === "planned" && <span className="muted" style={{ fontSize: 11 }}>planned</span>}
            </label>
          ))}
        </div>

        {canManage && (
          <div className="modal-actions">
            <button className="btn btn-primary" disabled={saving} onClick={save}>
              {saving ? "Saving…" : "Save policy"}
            </button>
            {note && <span className={note.includes("saved") ? "ok" : "err"}>{note}</span>}
          </div>
        )}
        {gov.updated_by_name && (
          <p className="muted" style={{ fontSize: 12, marginTop: 10 }}>
            Last updated by {gov.updated_by_name}.
          </p>
        )}
      </div>

      {/* Connector catalog */}
      <div className="section-h">Connector catalog</div>
      <p className="muted" style={{ marginTop: -4, marginBottom: 14, fontSize: 13 }}>
        Every source type Business Lens targets. PostgreSQL and CSV/Excel are available today; the
        rest are on the roadmap.
      </p>
      <div className="connector-grid" style={{ marginBottom: 8 }}>
        {connectors.map((c) => (
          <div key={c.kind} className={`card connector-card${c.availability === "planned" ? " conn-dim" : ""}`}>
            <div className="conn-top">
              <strong>{c.label}</strong>
              <span className="badge" style={{ marginLeft: "auto" }}>
                {c.availability === "available" ? "available" : "planned"}
              </span>
            </div>
            <span className="muted" style={{ fontSize: 12 }}>{c.description}</span>
            <div style={{ display: "flex", gap: 6, flexWrap: "wrap", marginTop: 2 }}>
              {c.read_only && <span className="kind-chip">read-only</span>}
              {c.scheduled_sync && <span className="kind-chip">scheduled sync</span>}
              {c.incremental && <span className="kind-chip">incremental</span>}
              {c.approved && <span className="badge badge-green">approved</span>}
            </div>
          </div>
        ))}
      </div>

      {/* Sensitive columns */}
      <div className="section-h">Sensitive columns</div>
      <p className="muted" style={{ marginTop: -4, marginBottom: 14, fontSize: 13 }}>
        Columns auto-classified above “not sensitive”. Override a classification to change how it is
        masked.
      </p>
      {columns.length === 0 ? (
        <div className="card">
          <p className="muted" style={{ margin: 0 }}>
            No sensitive columns detected. Connect a source to run classification.
          </p>
        </div>
      ) : (
        <div className="card" style={{ padding: 0 }}>
          <table className="data">
            <thead>
              <tr>
                <th>Column</th>
                <th>Source · dataset</th>
                <th>Sensitivity</th>
                <th>Masking</th>
                {canManage && <th />}
              </tr>
            </thead>
            <tbody>
              {columns.map((c) => (
                <ColumnRow
                  key={`${c.dataset_id}.${c.column}`}
                  col={c}
                  canManage={canManage}
                  onSaved={(u) =>
                    setColumns((prev) =>
                      prev
                        .map((x) => (x.dataset_id === u.dataset_id && x.column === u.column ? u : x))
                        .filter((x) => x.sensitivity !== "none"),
                    )
                  }
                />
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}

function ColumnRow({
  col,
  canManage,
  onSaved,
}: {
  col: SensitiveColumn;
  canManage: boolean;
  onSaved: (c: SensitiveColumn) => void;
}) {
  const [editing, setEditing] = useState(false);
  const [sensitivity, setSensitivity] = useState<Sensitivity>(col.sensitivity);
  const [masking, setMasking] = useState<ColumnMasking>(col.masking);
  const [busy, setBusy] = useState(false);

  async function save() {
    setBusy(true);
    const res = await api(`/v1/datasets/${col.dataset_id}/columns/${encodeURIComponent(col.column)}/sensitivity`, {
      method: "POST",
      body: JSON.stringify({ sensitivity, masking }),
    });
    setBusy(false);
    if (res.ok) {
      onSaved({ ...col, sensitivity, masking, sensitivity_source: "manual" });
      setEditing(false);
    }
  }

  return (
    <tr>
      <td>
        <span className="mono">{col.column}</span>
        <div className="muted" style={{ fontSize: 11 }}>{col.data_type}</div>
      </td>
      <td className="muted" style={{ fontSize: 12 }}>
        {col.source_name} · {col.dataset_name}
      </td>
      <td>
        {editing ? (
          <select className="select" value={sensitivity} onChange={(e) => setSensitivity(e.target.value as Sensitivity)}>
            <option value="none">Not sensitive</option>
            <option value="pii">Personal data</option>
            <option value="sensitive">Sensitive</option>
            <option value="restricted">Restricted</option>
          </select>
        ) : (
          <>
            <span className={sensClass(col.sensitivity)}>{SENS_LABEL[col.sensitivity]}</span>
            {col.sensitivity_source === "auto" && (
              <span className="muted" style={{ fontSize: 11, marginLeft: 6 }}>auto</span>
            )}
          </>
        )}
      </td>
      <td>
        {editing ? (
          <select className="select" value={masking} onChange={(e) => setMasking(e.target.value as ColumnMasking)}>
            <option value="none">None</option>
            <option value="mask">Mask</option>
            <option value="hash">Hash</option>
            <option value="redact">Redact</option>
          </select>
        ) : (
          <span className="kind-chip">{col.masking}</span>
        )}
      </td>
      {canManage && (
        <td style={{ textAlign: "right", whiteSpace: "nowrap" }}>
          {editing ? (
            <>
              <button className="link-btn" disabled={busy} onClick={save}>
                {busy ? "Saving…" : "Save"}
              </button>
              {" · "}
              <button className="link-btn" onClick={() => setEditing(false)}>
                Cancel
              </button>
            </>
          ) : (
            <button className="link-btn" onClick={() => setEditing(true)}>
              Edit
            </button>
          )}
        </td>
      )}
    </tr>
  );
}
