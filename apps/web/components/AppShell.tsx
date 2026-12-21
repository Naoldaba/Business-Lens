import Sidebar from "@/components/Sidebar";
import type { Me } from "@/lib/api";

/**
 * AppShell is the signed-in application frame from the Figma mockups
 * (docs/figma): a persistent left sidebar, a top context bar carrying the
 * read-only data-posture pill, and the page body. Both the admin area and the
 * workspace surfaces (Data Sources, and later the analyst/dashboards) render
 * inside it so the product reads as one system.
 */
export default function AppShell({
  me,
  children,
}: {
  me: Me;
  children: React.ReactNode;
}) {
  return (
    <div className="shell">
      <Sidebar me={me} />
      <div className="content">
        <div className="topbar">
          {/* Governed data posture — echoes the read-only source pill in the
              Figma mockups. */}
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
