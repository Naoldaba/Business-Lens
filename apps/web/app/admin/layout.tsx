import { redirect } from "next/navigation";
import Link from "next/link";
import { getSession } from "@/lib/auth";
import SignOutButton from "@/components/SignOutButton";
import OrgSwitcher from "@/components/OrgSwitcher";

const navItems = [
  { href: "/admin", label: "Overview" },
  { href: "/admin/members", label: "Members" },
  { href: "/admin/settings", label: "Organization" },
  { href: "/admin/roles", label: "Roles" },
  { href: "/admin/audit", label: "Audit log" },
];

export default async function AdminLayout({
  children,
}: {
  children: React.ReactNode;
}) {
  const { signedIn, me } = await getSession();
  if (!signedIn || !me) redirect("/login");

  return (
    <div style={{ display: "grid", gridTemplateColumns: "240px 1fr", minHeight: "100vh" }}>
      <aside style={{ borderRight: "1px solid var(--border)", padding: 20 }}>
        <Link href="/" style={{ fontWeight: 700, fontSize: 18, color: "var(--text)", textDecoration: "none" }}>
          Business Lens
        </Link>
        <nav className="nav" style={{ marginTop: 24, display: "flex", flexDirection: "column", gap: 2 }}>
          {navItems.map((item) => (
            <Link key={item.href} href={item.href}>
              {item.label}
            </Link>
          ))}
        </nav>
      </aside>

      <div>
        <header
          style={{
            display: "flex",
            justifyContent: "space-between",
            alignItems: "center",
            padding: "16px 28px",
            borderBottom: "1px solid var(--border)",
          }}
        >
          <OrgSwitcher me={me} />
          <div style={{ display: "flex", alignItems: "center", gap: 12 }}>
            <span className="muted" style={{ fontSize: 14 }}>
              {me.user.email}
            </span>
            {me.role && <span className="badge">{me.role}</span>}
            <SignOutButton />
          </div>
        </header>
        <main style={{ padding: "28px", maxWidth: 1000 }}>{children}</main>
      </div>
    </div>
  );
}
