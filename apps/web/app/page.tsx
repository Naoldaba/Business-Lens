import Link from "next/link";
import { getSession } from "@/lib/auth";

export default async function Home() {
  const { signedIn, me } = await getSession();

  return (
    <main style={{ maxWidth: 880, margin: "0 auto", padding: "64px 24px" }}>
      <h1 style={{ fontSize: 40, marginBottom: 8 }}>Business Lens</h1>
      <p style={{ color: "var(--text-muted)", fontSize: 18, marginTop: 0 }}>
        Your AI analyst for understanding what is happening in the business, why
        it may be happening, what could happen next, and what to do about it.
      </p>

      {!signedIn ? (
        <section className="card" style={{ marginTop: 32 }}>
          <h2 style={{ marginTop: 0 }}>Get started</h2>
          <p className="muted">
            Phase 1 delivers the security substrate: organizations, members,
            roles, and an append-only audit log.
          </p>
          <div style={{ display: "flex", gap: 12, marginTop: 8 }}>
            <Link className="btn btn-primary" href="/signup">
              Create an organization
            </Link>
            <Link className="btn" href="/login">
              Sign in
            </Link>
          </div>
        </section>
      ) : (
        <section className="card" style={{ marginTop: 32 }}>
          <h2 style={{ marginTop: 0 }}>
            Signed in to {me?.active_organization?.name ?? "your account"}
          </h2>
          <p className="muted">Role: {me?.role ?? "—"}</p>
          <Link className="btn btn-primary" href="/admin">
            Go to administration
          </Link>
        </section>
      )}

      <p style={{ marginTop: 48, fontSize: 13, color: "var(--text-muted)" }}>
        API base: <code>{process.env.NEXT_PUBLIC_API_BASE_URL ?? "unset"}</code>
      </p>
    </main>
  );
}
