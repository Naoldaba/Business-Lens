import { redirect } from "next/navigation";
import { getSession } from "@/lib/auth";
import PageHeader from "@/components/PageHeader";
import ProfileClient from "@/components/ProfileClient";

export default async function ProfilePage() {
  const { signedIn, me } = await getSession();
  if (!signedIn || !me) redirect("/login");

  return (
    <div className="page">
      <PageHeader
        title="Profile Management"
        subtitle="Manage your personal details, avatar, password, and workspace preferences."
      />
      <ProfileClient me={me} />
    </div>
  );
}
