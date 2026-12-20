import { redirect } from "next/navigation";
import { getSession } from "@/lib/auth";
import Sidebar from "@/components/Sidebar";

export default async function AdminLayout({
  children,
}: {
  children: React.ReactNode;
}) {
  const { signedIn, me } = await getSession();
  if (!signedIn || !me) redirect("/login");

  return (
    <div className="shell">
      <Sidebar me={me} />
      <div className="content">
        <div className="topbar">
          {/* Governed data posture — echoes the read-only source pill in the
              Figma mockups; real data-source context arrives in Phase 2. */}
          <span className="badge badge-green">
            <span className="dot" />
            {me.active_organization?.slug ?? "no-org"}
          </span>
        </div>
        {children}
      </div>
    </div>
  );
}
