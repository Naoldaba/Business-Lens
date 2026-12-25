import { getSession } from "@/lib/auth";
import { serverFetch, type OrgSettings } from "@/lib/api";
import PageHeader from "@/components/PageHeader";
import SettingsClient from "@/components/SettingsClient";

export default async function SettingsPage() {
  const { me } = await getSession();
  const res = await serverFetch("/v1/orgs/current");
  if (res.status !== 200) {
    return (
      <div className="page">
        <PageHeader title="Organization" />
        <p className="muted">Could not load organization settings.</p>
      </div>
    );
  }
  const org = (await res.json()) as OrgSettings;

  return (
    <div className="page">
      <PageHeader title="Organization" subtitle="Branding, defaults, and membership for your tenant." />
      <SettingsClient org={org} canManage={me?.role === "admin"} />
    </div>
  );
}
