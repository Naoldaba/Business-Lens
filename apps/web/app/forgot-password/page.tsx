"use client";

import { useState } from "react";
import Link from "next/link";
import { api } from "@/lib/client";
import AuthLayout from "@/components/AuthLayout";

export default function ForgotPasswordPage() {
  const [email, setEmail] = useState("");
  const [sent, setSent] = useState(false);
  const [busy, setBusy] = useState(false);

  async function onSubmit(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    // The endpoint always returns 200 (enumeration-safe), so we show the same
    // confirmation whether or not the email is registered.
    await api("/v1/auth/forgot-password", {
      method: "POST",
      body: JSON.stringify({ email }),
    });
    setBusy(false);
    setSent(true);
  }

  return (
    <AuthLayout
      topPrompt="Remembered it?"
      topCta="Back to sign in"
      topCtaHref="/login"
      footerNote="Session-based auth"
    >
      <div className="panel-eyebrow">
        <span className="eb-main">Password reset</span>
      </div>
      <h2 className="panel-title">Reset your password</h2>

      {sent ? (
        <>
          <p className="panel-lead">
            If an account exists for <strong>{email}</strong>, we&apos;ve sent a
            password reset link. Check your inbox and follow the link to choose a
            new password. The link expires in one hour.
          </p>
          <Link className="btn btn-block" href="/login">
            Back to sign in
          </Link>
        </>
      ) : (
        <>
          <p className="panel-lead">
            Enter your work email and we&apos;ll send you a link to reset your
            password.
          </p>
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
            <button className="btn btn-primary btn-block" type="submit" disabled={busy}>
              {busy ? "Sending…" : "Send reset link →"}
            </button>
          </form>
        </>
      )}
    </AuthLayout>
  );
}
