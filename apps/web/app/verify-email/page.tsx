"use client";

import { Suspense, useEffect, useRef, useState } from "react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { api } from "@/lib/client";
import AuthLayout from "@/components/AuthLayout";

type State = "verifying" | "ok" | "error";

function VerifyInner() {
  const token = useSearchParams().get("token") ?? "";
  const [state, setState] = useState<State>("verifying");
  const [error, setError] = useState<string | null>(null);
  const ran = useRef(false);

  useEffect(() => {
    if (ran.current) return; // guard React 18 double-invoke in dev
    ran.current = true;
    if (!token) {
      setState("error");
      setError("This confirmation link is missing its token.");
      return;
    }
    api("/v1/auth/verify-email", {
      method: "POST",
      body: JSON.stringify({ token }),
    }).then(({ ok, error }) => {
      if (ok) setState("ok");
      else {
        setState("error");
        setError(error);
      }
    });
  }, [token]);

  return (
    <AuthLayout topPrompt="All set?" topCta="Go to sign in" topCtaHref="/login" footerNote="Session-based auth">
      <div className="panel-eyebrow">
        <span className="eb-main">Email confirmation</span>
      </div>
      {state === "verifying" && (
        <>
          <h2 className="panel-title">Confirming your email…</h2>
          <p className="panel-lead">One moment while we verify your link.</p>
        </>
      )}
      {state === "ok" && (
        <>
          <h2 className="panel-title">Email confirmed</h2>
          <p className="panel-lead">
            Thanks — your email address is confirmed. Your account is all set.
          </p>
          <Link className="btn btn-primary btn-block" href="/login">
            Continue to sign in →
          </Link>
        </>
      )}
      {state === "error" && (
        <>
          <h2 className="panel-title">Confirmation failed</h2>
          <p className="error">{error}</p>
          <p className="panel-lead">
            The link may have expired or already been used. Sign in to continue —
            a new confirmation email can be sent to you.
          </p>
          <Link className="btn btn-block" href="/login">
            Back to sign in
          </Link>
        </>
      )}
    </AuthLayout>
  );
}

export default function VerifyEmailPage() {
  return (
    <Suspense fallback={<main style={{ padding: 80 }} className="muted">Loading…</main>}>
      <VerifyInner />
    </Suspense>
  );
}
