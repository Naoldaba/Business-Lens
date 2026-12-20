import Link from "next/link";
import Image from "next/image";
import { getSession } from "@/lib/auth";

export default async function Home() {
  const { signedIn, me } = await getSession();

  return (
    <main className="auth-wrap">
      <div style={{ maxWidth: 560, textAlign: "center" }}>
        <Image
          src="/logo.png"
          alt="Business Lens"
          width={72}
          height={72}
          style={{ borderRadius: 16 }}
        />
        <h1 style={{ fontSize: 36, marginBottom: 8, marginTop: 20 }}>Business Lens</h1>
        <p className="muted" style={{ fontSize: 17 }}>
          Your AI analyst for understanding what is happening in the business,
          why it may be happening, what could happen next, and what to do about
          it.
        </p>

        <div style={{ display: "flex", gap: 12, justifyContent: "center", marginTop: 24 }}>
          {!signedIn ? (
            <>
              <Link className="btn btn-primary" href="/signup">
                Create an organization
              </Link>
              <Link className="btn" href="/login">
                Sign in
              </Link>
            </>
          ) : (
            <Link className="btn btn-primary" href="/admin">
              Go to {me?.active_organization?.name ?? "your workspace"}
            </Link>
          )}
        </div>

        <p style={{ marginTop: 40 }}>
          <span className="badge badge-green">
            <span className="dot" /> Read-only by default · evidence-first
          </span>
        </p>
      </div>
    </main>
  );
}
