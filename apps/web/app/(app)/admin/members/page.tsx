import { getSession } from "@/lib/auth";
import { serverFetch } from "@/lib/api";
import PageHeader from "@/components/PageHeader";
import MembersClient, {
  type Member,
  type Invitation,
} from "@/components/MembersClient";

export default async function MembersPage() {
  const { me } = await getSession();
  const canManage = me?.role === "admin";

  const membersRes = await serverFetch("/v1/members");
  if (membersRes.status === 403) {
    return (
      <div className="page">
        <PageHeader title="Members" />
        <p className="muted">Your role does not permit viewing the member list.</p>
      </div>
    );
  }
  const members: Member[] = ((await membersRes.json()).members ?? []) as Member[];

  let invitations: Invitation[] = [];
  if (canManage) {
    const invRes = await serverFetch("/v1/invitations");
    if (invRes.status === 200) {
      invitations = ((await invRes.json()).invitations ?? []) as Invitation[];
    }
  }

  return (
    <MembersClient
      members={members}
      invitations={invitations}
      canManage={canManage}
      currentUserId={me?.user.id ?? ""}
    />
  );
}
