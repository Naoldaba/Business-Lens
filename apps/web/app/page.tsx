import { getSession } from "@/lib/auth";

const sections = [
  "Conversational Analyst",
  "Dashboard Builder",
  "Data Catalog",
  "Metric Explorer",
  "Reports Center",
  "Alerts Inbox",
  "Agent Control Center",
  "Administration",
];

export default async function Home() {
  const { signedIn } = await getSession();

  return (
    <main style={{ maxWidth: 880, margin: "0 auto", padding: "64px 24px" }}>
      <h1 style={{ fontSize: 40, marginBottom: 8 }}>Business Lens</h1>
      <p style={{ color: "var(--text-muted)", fontSize: 18, marginTop: 0 }}>
        Your AI analyst for understanding what is happening in the business, why
        it may be happening, what could happen next, and what to do about it.
      </p>

      {!signedIn ? (
        <section
          style={{
            marginTop: 32,
            padding: 24,
            background: "var(--surface)",
            border: "1px solid var(--border)",
            borderRadius: "var(--radius)",
          }}
        >
          <h2 style={{ marginTop: 0 }}>Welcome</h2>
          <p style={{ color: "var(--text-muted)" }}>
            Authentication arrives in Phase 1. This is the Phase 0 app shell.
          </p>
        </section>
      ) : (
        <section style={{ marginTop: 32 }}>
          <h2>Workspace</h2>
          <ul>
            {sections.map((s) => (
              <li key={s} style={{ color: "var(--text-muted)" }}>
                {s}
              </li>
            ))}
          </ul>
        </section>
      )}

      <p style={{ marginTop: 48, fontSize: 13, color: "var(--text-muted)" }}>
        API base: <code>{process.env.NEXT_PUBLIC_API_BASE_URL ?? "unset"}</code>
      </p>
    </main>
  );
}
