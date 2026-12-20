"use client";

import { useState } from "react";
import { useRouter } from "next/navigation";
import Link from "next/link";
import { api } from "@/lib/client";

export default function SignupPage() {
  const router = useRouter();
  const [form, setForm] = useState({
    organization_name: "",
    name: "",
    email: "",
    password: "",
  });
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  function set(key: keyof typeof form) {
    return (e: React.ChangeEvent<HTMLInputElement>) =>
      setForm((f) => ({ ...f, [key]: e.target.value }));
  }

  async function onSubmit(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    const { ok, error } = await api("/v1/auth/signup", {
      method: "POST",
      body: JSON.stringify(form),
    });
    setBusy(false);
    if (ok) {
      router.push("/admin");
      router.refresh();
    } else {
      setError(error);
    }
  }

  return (
    <main style={{ maxWidth: 460, margin: "0 auto", padding: "64px 24px" }}>
      <h1 style={{ fontSize: 28 }}>Create your organization</h1>
      <p className="muted" style={{ marginTop: 0 }}>
        You become the first administrator. Read-only data access and approval
        gates come later — this just sets up your workspace.
      </p>
      <form className="card" onSubmit={onSubmit} style={{ marginTop: 16 }}>
        <div className="field">
          <label htmlFor="org">Organization name</label>
          <input id="org" className="input" value={form.organization_name} onChange={set("organization_name")} required />
        </div>
        <div className="field">
          <label htmlFor="name">Your name</label>
          <input id="name" className="input" value={form.name} onChange={set("name")} />
        </div>
        <div className="field">
          <label htmlFor="email">Email</label>
          <input id="email" className="input" type="email" autoComplete="email" value={form.email} onChange={set("email")} required />
        </div>
        <div className="field">
          <label htmlFor="password">Password (min 8 characters)</label>
          <input id="password" className="input" type="password" autoComplete="new-password" value={form.password} onChange={set("password")} required minLength={8} />
        </div>
        {error && <p className="error">{error}</p>}
        <button className="btn btn-primary" type="submit" disabled={busy}>
          {busy ? "Creating…" : "Create organization"}
        </button>
      </form>
      <p className="muted" style={{ marginTop: 16, fontSize: 14 }}>
        Already have an account? <Link href="/login">Sign in</Link>
      </p>
    </main>
  );
}
