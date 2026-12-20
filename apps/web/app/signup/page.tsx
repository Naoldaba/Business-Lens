"use client";

import { useState } from "react";
import { useRouter } from "next/navigation";
import Link from "next/link";
import { api } from "@/lib/client";
import AuthLayout from "@/components/AuthLayout";
import PasswordInput from "@/components/PasswordInput";

/** Turn an email local-part into a reasonable default display name. */
function nameFromEmail(email: string): string {
  const local = email.split("@")[0] ?? "";
  return (
    local
      .split(/[._-]+/)
      .filter(Boolean)
      .map((p) => p.charAt(0).toUpperCase() + p.slice(1))
      .join(" ") || local
  );
}

export default function SignupPage() {
  const router = useRouter();
  const [organizationName, setOrganizationName] = useState("");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  async function onSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (password !== confirm) {
      setError("Passwords do not match.");
      return;
    }
    setBusy(true);
    setError(null);
    const { ok, error } = await api("/v1/auth/signup", {
      method: "POST",
      body: JSON.stringify({
        organization_name: organizationName,
        name: nameFromEmail(email),
        email,
        password,
      }),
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
      topPrompt="Already have an organization?"
      topCta="Sign in"
      topCtaHref="/login"
      showPill
      footerNote="Multi-tenant isolation"
    >
      <div className="panel-eyebrow">
        <span className="eb-main">New tenant workspace</span>
        <span className="eb-aside">Admin owner</span>
      </div>
      <h2 className="panel-title">Create organization</h2>
      <p className="panel-lead">
        Provision an isolated workspace and create the initial Admin account.
      </p>

      <form onSubmit={onSubmit}>
        <div className="field">
          <label htmlFor="org">Organization name</label>
          <input
            id="org"
            className="input"
            placeholder="Northstar Commerce"
            value={organizationName}
            onChange={(e) => setOrganizationName(e.target.value)}
            required
          />
        </div>
        <div className="field">
          <label htmlFor="email">Admin work email</label>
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
        <div className="form-grid-2">
          <div className="field">
            <label htmlFor="password">Password</label>
            <PasswordInput
              id="password"
              value={password}
              onChange={setPassword}
              autoComplete="new-password"
              minLength={8}
            />
          </div>
          <div className="field">
            <label htmlFor="confirm">Confirm password</label>
            <PasswordInput
              id="confirm"
              value={confirm}
              onChange={setConfirm}
              autoComplete="new-password"
              minLength={8}
            />
          </div>
        </div>
        <p className="panel-note">
          All data sources, governed metrics, and audit logs are scoped to this
          organization. Passwords need at least 8 characters.
        </p>
        {error && <p className="error">{error}</p>}
        <button className="btn btn-primary btn-block" type="submit" disabled={busy}>
          {busy ? "Creating…" : "Create organization →"}
        </button>
      </form>

      <div className="panel-foot">
        <span>Already registered?</span>
        <Link href="/login">Sign in to workspace</Link>
      </div>
    </AuthLayout>
  );
}
