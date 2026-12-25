"use client";

import { Suspense, useState } from "react";
import { useRouter, useSearchParams } from "next/navigation";
import Link from "next/link";
import { api } from "@/lib/client";
import AuthLayout from "@/components/AuthLayout";
import PasswordInput from "@/components/PasswordInput";

function ResetInner() {
  const router = useRouter();
  const token = useSearchParams().get("token") ?? "";

  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [done, setDone] = useState(false);

  async function onSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (password !== confirm) {
      setError("Passwords don't match.");
      return;
    }
    setBusy(true);
    setError(null);
    const { ok, error } = await api("/v1/auth/reset-password", {
      method: "POST",
      body: JSON.stringify({ token, password }),
    });
    setBusy(false);
    if (ok) {
      setDone(true);
      setTimeout(() => router.push("/login"), 1800);
    } else {
      setError(error);
    }
  }

  return (
    <AuthLayout topPrompt="Need an account?" topCta="Create organization" topCtaHref="/signup" footerNote="Session-based auth">
      <div className="panel-eyebrow">
        <span className="eb-main">Password reset</span>
      </div>
      <h2 className="panel-title">Choose a new password</h2>

      {!token ? (
        <p className="error">This reset link is missing its token. Request a new one.</p>
      ) : done ? (
        <>
          <p className="panel-lead">
            Your password has been reset. Redirecting you to sign in…
          </p>
          <Link className="btn btn-block" href="/login">
            Sign in now
          </Link>
        </>
      ) : (
        <form onSubmit={onSubmit}>
          <div className="field">
            <label htmlFor="password">New password (min 8 characters)</label>
            <PasswordInput id="password" value={password} onChange={setPassword} autoComplete="new-password" />
          </div>
          <div className="field">
            <label htmlFor="confirm">Confirm new password</label>
            <PasswordInput id="confirm" value={confirm} onChange={setConfirm} autoComplete="new-password" />
          </div>
          {error && <p className="error">{error}</p>}
          <button className="btn btn-primary btn-block" type="submit" disabled={busy}>
            {busy ? "Resetting…" : "Reset password →"}
          </button>
        </form>
      )}
    </AuthLayout>
  );
}

export default function ResetPasswordPage() {
  return (
    <Suspense fallback={<main style={{ padding: 80 }} className="muted">Loading…</main>}>
      <ResetInner />
    </Suspense>
  );
}
