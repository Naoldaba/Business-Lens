import type { ReactNode } from "react";
import Image from "next/image";
import Link from "next/link";

/** Shared scaffold for the login / registration screens (see docs/figma). */
export default function AuthLayout({
  topPrompt,
  topCta,
  topCtaHref,
  showPill = false,
  footerNote,
  children,
}: {
  topPrompt: string;
  topCta: string;
  topCtaHref: string;
  showPill?: boolean;
  footerNote: string;
  children: ReactNode;
}) {
  return (
    <main className="auth">
      <header className="auth-top">
        <div className="brand-lockup">
          <Image src="/logo.png" alt="Business Lens" width={36} height={36} priority />
          <div>
            <div className="brand-name">Business Lens</div>
            <div className="brand-sub">Evidence-first AI BI</div>
          </div>
        </div>
        <div className="auth-top-right">
          <span>{topPrompt}</span>
          <Link className="btn" href={topCtaHref}>
            {topCta}
          </Link>
        </div>
      </header>

      <div className="auth-body">
        <section className="auth-hero">
          {showPill && (
            <span className="badge badge-green hero-pill">
              <ShieldIcon /> Read-only by default
            </span>
          )}
          <h1 className="hero-title">
            Ask <span className="accent-green">plain-language</span> questions.
            Inspect every <span className="accent-orange">SQL row.</span>
          </h1>
          <p className="hero-lead">
            Business Lens is an evidence-first AI BI workspace where every answer
            traces back to read-only SQL, governed metric definitions, and source
            rows.
          </p>
          <hr className="hero-divider" />
          <div className="features">
            <Feature
              icon={<LockIcon />}
              title="Zero-mutation SQL gate"
              desc="All analytical queries run against least-privilege, read-only database roles with automatic row limits."
            />
            <Feature
              icon={<LayersIcon />}
              title="Governed semantic layer"
              desc="Versioned metric definitions ensure Revenue, Margin, and Return Rate mean one thing everywhere."
            />
            <Feature
              icon={<ShieldIcon />}
              title="Tenant-isolated from day one"
              desc="Strict organization boundaries, RBAC roles, and an append-only audit log for every query and export."
            />
          </div>
        </section>

        <section className="auth-panel">{children}</section>
      </div>

      <footer className="auth-foot">
        <span className="mono">
          <span className="foot-accent">{footerNote}</span> · Read-only SQL enforcement
        </span>
        <span className="mono">Business Lens © 2026</span>
      </footer>
    </main>
  );
}

function Feature({ icon, title, desc }: { icon: ReactNode; title: string; desc: string }) {
  return (
    <div className="feature">
      <span className="feature-ico accent-orange">{icon}</span>
      <div className="feature-body">
        <p className="feature-title">{title}</p>
        <p className="feature-desc">{desc}</p>
      </div>
    </div>
  );
}

/* --- inline icons (currentColor) --- */
function LockIcon() {
  return (
    <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden>
      <rect x="4" y="11" width="16" height="9" rx="2" />
      <path d="M8 11V8a4 4 0 0 1 8 0v3" />
    </svg>
  );
}
function LayersIcon() {
  return (
    <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden>
      <path d="M12 3 3 8l9 5 9-5-9-5Z" />
      <path d="m3 13 9 5 9-5" />
    </svg>
  );
}
function ShieldIcon() {
  return (
    <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden>
      <path d="M12 3 5 6v5c0 4.5 3 8 7 9 4-1 7-4.5 7-9V6l-7-3Z" />
      <path d="m9 12 2 2 4-4" />
    </svg>
  );
}
