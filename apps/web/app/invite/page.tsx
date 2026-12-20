"use client";

import { Suspense, useEffect, useState } from "react";
import { useRouter, useSearchParams } from "next/navigation";
import { api } from "@/lib/client";

interface Preview {
  email: string;
  role: string;
  account_exists: boolean;
}

function InviteInner() {
  const router = useRouter();
  const params = useSearchParams();
  const token = params.get("token") ?? "";

  const [preview, setPreview] = useState<Preview | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [name, setName] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (!token) {
      setLoadError("This invitation link is missing its token.");
      return;
    }
    api<Preview>(`/v1/invitations/${encodeURIComponent(token)}`).then(
      ({ ok, data, error }) => {
        if (ok && data) setPreview(data);
        else setLoadError(error ?? "Invitation not found.");
      },
    );
  }, [token]);

  async function onSubmit(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    const { ok, error } = await api("/v1/auth/accept-invitation", {
      method: "POST",
      body: JSON.stringify({ token, name, password }),
    });
    setBusy(false);
    if (ok) {
      router.push("/admin");
      router.refresh();
    } else {
      setError(error);
    }
  }

  if (loadError) {
    return (
      <main style={{ maxWidth: 420, margin: "0 auto", padding: "80px 24px" }}>
        <h1 style={{ fontSize: 24 }}>Invitation</h1>
        <p className="error">{loadError}</p>
      </main>
    );
  }
  if (!preview) {
    return (
      <main style={{ maxWidth: 420, margin: "0 auto", padding: "80px 24px" }}>
        <p className="muted">Loading invitation…</p>
      </main>
    );
  }

  return (
    <main style={{ maxWidth: 420, margin: "0 auto", padding: "64px 24px" }}>
      <h1 style={{ fontSize: 24 }}>Accept invitation</h1>
      <p className="muted">
        You were invited as <strong>{preview.email}</strong> with the{" "}
        <span className="badge">{preview.role}</span> role.
      </p>
      <form className="card" onSubmit={onSubmit} style={{ marginTop: 16 }}>
        {preview.account_exists ? (
          <p className="muted" style={{ marginTop: 0 }}>
            An account already exists for this email. Accepting adds this
            organization to it.
          </p>
        ) : (
          <>
            <div className="field">
              <label htmlFor="name">Your name</label>
              <input id="name" className="input" value={name} onChange={(e) => setName(e.target.value)} />
            </div>
            <div className="field">
              <label htmlFor="password">Choose a password (min 8 characters)</label>
              <input id="password" className="input" type="password" autoComplete="new-password" value={password} onChange={(e) => setPassword(e.target.value)} required minLength={8} />
            </div>
          </>
        )}
        {error && <p className="error">{error}</p>}
        <button className="btn btn-primary" type="submit" disabled={busy}>
          {busy ? "Joining…" : "Accept & join"}
        </button>
      </form>
    </main>
  );
}

export default function InvitePage() {
  return (
    <Suspense fallback={<main style={{ padding: 80 }} className="muted">Loading…</main>}>
      <InviteInner />
    </Suspense>
  );
}
