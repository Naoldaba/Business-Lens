"use client";

import { useState } from "react";
import { useRouter } from "next/navigation";
import Link from "next/link";
import { api } from "@/lib/client";
import AuthLayout from "@/components/AuthLayout";
import PasswordInput from "@/components/PasswordInput";

export default function LoginPage() {
  const router = useRouter();
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [showReset, setShowReset] = useState(false);
  const [busy, setBusy] = useState(false);

  async function onSubmit(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    const { ok, error } = await api("/v1/auth/login", {
      method: "POST",
      body: JSON.stringify({ email, password }),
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
    <AuthLayout
      topPrompt="New to Business Lens?"
      topCta="Create organization"
      topCtaHref="/signup"
      footerNote="Session-based auth"
    >
      <div className="panel-eyebrow">
        <span className="eb-main">Workspace sign in</span>
      </div>
      <h2 className="panel-title">Welcome back</h2>
      <p className="panel-lead">
        Sign in to your organization workspace with SSO or your work email.
      </p>

      <div className="sso-row">
        <button type="button" className="btn sso-btn" disabled title="SSO sign-in is coming soon">
          Google SSO
        </button>
        <button type="button" className="btn sso-btn" disabled title="SSO sign-in is coming soon">
          Microsoft SSO
        </button>
      </div>
      <div className="or-sep">or with email</div>

      <form onSubmit={onSubmit}>
        <div className="field">
          <label htmlFor="email">Work email</label>
          <input
            id="email"
            className="input"
            type="email"
            autoComplete="email"
            placeholder="you@company.com"
            value={email}
            onChange={(e) => setEmail(e.target.value)}
            required
          />
        </div>
        <div className="field">
          <div className="field-row">
            <label htmlFor="password">Password</label>
            <button
              type="button"
              className="link-btn link-sm"
              onClick={() => setShowReset((s) => !s)}
            >
              Forgot password?
            </button>
          </div>
          <PasswordInput
            id="password"
            value={password}
            onChange={setPassword}
            autoComplete="current-password"
          />
          {showReset && (
            <p className="muted" style={{ fontSize: 12, marginTop: 8 }}>
              Self-service reset isn&apos;t available yet — ask a workspace admin
              to reset your password.
            </p>
          )}
        </div>
        {error && <p className="error">{error}</p>}
        <button className="btn btn-primary btn-block" type="submit" disabled={busy}>
          {busy ? "Signing in…" : "Sign in →"}
        </button>
      </form>

      <div className="alt-action">
        <span className="muted">Don&apos;t have a workspace yet?</span>
        <Link className="btn btn-block" href="/signup">
          Create an organization
        </Link>
      </div>
    </AuthLayout>
  );
}
