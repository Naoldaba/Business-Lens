import { redirect } from "next/navigation";
import { getSession } from "@/lib/auth";
import AppShell from "@/components/AppShell";

/**
 * Shared frame for every signed-in surface. Mounting AppShell once here — rather
 * than in a per-section layout — keeps the sidebar and top bar persistent across
 * navigation: the App Router preserves this layout and only swaps the page
 * children, so moving between sections no longer unmounts/remounts the sidebar.
 * Public routes (login, signup, invite, password/verify flows) live outside this
 * route group and render without the shell. The "(app)" group does not affect URLs.
 */
export default async function AppLayout({
  children,
}: {
  children: React.ReactNode;
}) {
  const { signedIn, me } = await getSession();
  if (!signedIn || !me) redirect("/login");

  return <AppShell me={me}>{children}</AppShell>;
}
