import { getSession } from "@/lib/auth";
import { serverFetch } from "@/lib/api";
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
  const org = (await res.json()) as { name: string; slug: string };

  return (
    <div className="page">
      <PageHeader title="Organization" subtitle="Settings for your tenant." />
      <SettingsClient name={org.name} slug={org.slug} canManage={me?.role === "admin"} />
    </div>
  );
}
