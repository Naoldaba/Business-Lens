import { redirect } from "next/navigation";
import { getSession } from "@/lib/auth";
import AdminHomeClient from "@/components/AdminHomeClient";

export default async function AdminOverview() {
  const { signedIn, me } = await getSession();
  if (!signedIn || !me) redirect("/login");

  return (
    <div className="page">
      <AdminHomeClient me={me} />
    </div>
  );
}
