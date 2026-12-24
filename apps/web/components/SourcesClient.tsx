"use client";

import { useRef, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { api, friendlyStatusMessage, NETWORK_ERROR_MESSAGE } from "@/lib/client";
import PageHeader from "@/components/PageHeader";
import type { DataSource } from "@/lib/api";

type Panel = "none" | "postgres" | "file";

function StatusPill({ status }: { status: DataSource["status"] }) {
  if (status === "connected") {
    return (
      <span className="badge badge-green">
        <span className="dot" /> connected
      </span>
    );
  }
  if (status === "error") {
    return (
      <span className="badge" style={{ color: "var(--danger)", borderColor: "#3a2630" }}>
        <span className="dot" /> error
      </span>
    );
  }
  return (
    <span className="badge">
      <span className="dot" /> pending
    </span>
  );
}

export default function SourcesClient({
  sources,
  canManage,
}: {
  sources: DataSource[];
  canManage: boolean;
}) {
  const router = useRouter();
  const [panel, setPanel] = useState<Panel>("none");
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  // Postgres form.
  const [pg, setPg] = useState({
    name: "",
    host: "",
    port: "5432",
    database: "",
    username: "",
    password: "",
    ssl_mode: "require",
  });

  // File import.
  const fileRef = useRef<HTMLInputElement>(null);
  const [fileName, setFileName] = useState("");

  function reset() {
    setError(null);
    setNotice(null);
  }

  async function connectPostgres(e: React.FormEvent) {
    e.preventDefault();
    reset();
    setBusy(true);
    const { ok, error } = await api("/v1/sources/postgres", {
      method: "POST",
      body: JSON.stringify({
        name: pg.name,
        host: pg.host,
        port: Number(pg.port) || 5432,
        database: pg.database,
        username: pg.username,
        password: pg.password,
        ssl_mode: pg.ssl_mode,
      }),
    });
    setBusy(false);
    if (ok) {
      setPanel("none");
      setPg({ ...pg, password: "" });
      setNotice("Database connected and schema discovered.");
      router.refresh();
    } else {
      setError(error);
    }
  }

  async function importFile(e: React.FormEvent) {
    e.preventDefault();
    reset();
    const file = fileRef.current?.files?.[0];
    if (!file) {
      setError("Choose a CSV or Excel file to import.");
      return;
    }
    setBusy(true);
    const form = new FormData();
    form.append("file", file);
    // Raw fetch (not the JSON helper) so the browser sets the multipart boundary.
    let res: Response;
    try {
      res = await fetch("/api/bff/v1/sources/files", { method: "POST", body: form });
    } catch {
      setBusy(false);
      setError(NETWORK_ERROR_MESSAGE);
      return;
    }
    setBusy(false);
    if (res.ok) {
      const data = await res.json().catch(() => null);
      setPanel("none");
      setFileName("");
      if (fileRef.current) fileRef.current.value = "";
      setNotice(
        data?.truncated
          ? "File imported (truncated to the first 50,000 rows)."
          : "File imported and profiled.",
      );
      router.refresh();
    } else {
      const data = await res.json().catch(() => null);
      setError(data?.error?.message ?? friendlyStatusMessage(res.status));
    }
  }

  return (
    <div className="page">
      <PageHeader
        title="Data Sources"
        subtitle="Connect read-only databases and import files. Every connection is least-privilege and provably read-only."
        actions={
          canManage ? (
            <>
              <button
                className="btn"
                onClick={() => {
                  reset();
                  setPanel(panel === "file" ? "none" : "file");
                }}
              >
                Import file
              </button>
              <button
                className="btn btn-primary"
                onClick={() => {
                  reset();
                  setPanel(panel === "postgres" ? "none" : "postgres");
                }}
              >
                Connect database
              </button>
            </>
          ) : undefined
        }
      />

      {error && <p className="error">{error}</p>}
      {notice && <p className="ok">{notice}</p>}

      {canManage && panel === "postgres" && (
        <form className="card" onSubmit={connectPostgres} style={{ marginBottom: 20 }}>
          <h2 style={{ marginTop: 0, fontSize: 17 }}>Connect a PostgreSQL database</h2>
          <p className="muted" style={{ marginTop: 0 }}>
            Use a <strong>read-only</strong> user. Credentials are encrypted at rest; Business Lens
            never writes to your source.
          </p>
          <div className="field">
            <label htmlFor="pg-name">Display name</label>
            <input
              id="pg-name"
              className="input"
              value={pg.name}
              onChange={(e) => setPg({ ...pg, name: e.target.value })}
              placeholder="Production analytics"
              required
            />
          </div>
          <div className="form-grid-2">
            <div className="field">
              <label htmlFor="pg-host">Host</label>
              <input
                id="pg-host"
                className="input"
                value={pg.host}
                onChange={(e) => setPg({ ...pg, host: e.target.value })}
                placeholder="db.internal"
                required
              />
            </div>
            <div className="field">
              <label htmlFor="pg-port">Port</label>
              <input
                id="pg-port"
                className="input"
                value={pg.port}
                onChange={(e) => setPg({ ...pg, port: e.target.value })}
                inputMode="numeric"
              />
            </div>
          </div>
          <div className="form-grid-2">
            <div className="field">
              <label htmlFor="pg-db">Database</label>
              <input
                id="pg-db"
                className="input"
                value={pg.database}
                onChange={(e) => setPg({ ...pg, database: e.target.value })}
                required
              />
            </div>
            <div className="field">
              <label htmlFor="pg-ssl">SSL mode</label>
              <select
                id="pg-ssl"
                className="select"
                value={pg.ssl_mode}
                onChange={(e) => setPg({ ...pg, ssl_mode: e.target.value })}
              >
                <option value="require">require</option>
                <option value="verify-full">verify-full</option>
                <option value="verify-ca">verify-ca</option>
                <option value="disable">disable</option>
              </select>
            </div>
          </div>
          <div className="form-grid-2">
            <div className="field">
              <label htmlFor="pg-user">Username</label>
              <input
                id="pg-user"
                className="input"
                value={pg.username}
                onChange={(e) => setPg({ ...pg, username: e.target.value })}
                autoComplete="off"
                required
              />
            </div>
            <div className="field">
              <label htmlFor="pg-pass">Password</label>
              <input
                id="pg-pass"
                className="input"
                type="password"
                value={pg.password}
                onChange={(e) => setPg({ ...pg, password: e.target.value })}
                autoComplete="new-password"
              />
            </div>
          </div>
          <div style={{ display: "flex", gap: 10 }}>
            <button className="btn btn-primary" type="submit" disabled={busy}>
              {busy ? "Connecting…" : "Test & connect"}
            </button>
            <button className="btn" type="button" onClick={() => setPanel("none")} disabled={busy}>
              Cancel
            </button>
          </div>
        </form>
      )}

      {canManage && panel === "file" && (
        <form className="card" onSubmit={importFile} style={{ marginBottom: 20 }}>
          <h2 style={{ marginTop: 0, fontSize: 17 }}>Import a CSV or Excel file</h2>
          <p className="muted" style={{ marginTop: 0 }}>
            Column types are inferred and the data is stored as a tenant-scoped, queryable table.
          </p>
          <div
            className="field"
            style={{ display: "flex", flexDirection: "row", gap: 12, alignItems: "center" }}
          >
            <input
              ref={fileRef}
              type="file"
              accept=".csv,.tsv,.xlsx"
              onChange={(e) => setFileName(e.target.files?.[0]?.name ?? "")}
              style={{ display: "none" }}
              id="file-input"
            />
            <label htmlFor="file-input" className="btn" style={{ cursor: "pointer" }}>
              Choose file
            </label>
            <span className="muted mono">{fileName || "no file selected"}</span>
          </div>
          <div style={{ display: "flex", gap: 10 }}>
            <button className="btn btn-primary" type="submit" disabled={busy}>
              {busy ? "Importing…" : "Import"}
            </button>
            <button className="btn" type="button" onClick={() => setPanel("none")} disabled={busy}>
              Cancel
            </button>
          </div>
        </form>
      )}

      {sources.length === 0 ? (
        <div className="card">
          <p className="muted" style={{ margin: 0 }}>
            No data sources yet.{" "}
            {canManage
              ? "Connect a database or import a file to begin."
              : "Ask an admin or analyst to connect one."}
          </p>
        </div>
      ) : (
        <div className="source-grid">
          {sources.map((s) => (
            <Link key={s.id} href={`/sources/${s.id}`} className="source-card">
              <div className="source-card-top">
                <span className="badge badge-orange">{s.kind}</span>
                <StatusPill status={s.status} />
              </div>
              <div className="source-name">{s.name}</div>
              <div className="source-meta mono">
                {s.kind === "postgres"
                  ? `${s.host ?? ""}${s.port ? ":" + s.port : ""}/${s.database ?? ""}`
                  : "imported file"}
              </div>
              {s.status === "error" && s.last_error && (
                <div className="source-error">{s.last_error}</div>
              )}
              <div className="source-card-foot">
                <span>
                  {s.dataset_count} {s.dataset_count === 1 ? "table" : "tables"}
                </span>
                <span className="source-arrow">View catalog →</span>
              </div>
            </Link>
          ))}
        </div>
      )}
    </div>
  );
}
