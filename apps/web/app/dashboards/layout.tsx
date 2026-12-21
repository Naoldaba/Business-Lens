import { redirect } from "next/navigation";
import { getSession } from "@/lib/auth";
import AppShell from "@/components/AppShell";

export default async function DashboardsLayout({
  children,
}: {
  children: React.ReactNode;
}) {
  const { signedIn, me } = await getSession();
  if (!signedIn || !me) redirect("/login");

  return <AppShell me={me}>{children}</AppShell>;
}
