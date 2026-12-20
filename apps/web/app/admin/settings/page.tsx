import { getSession } from "@/lib/auth";
import { serverFetch } from "@/lib/api";
import SettingsClient from "@/components/SettingsClient";

export default async function SettingsPage() {
  const { me } = await getSession();
  const res = await serverFetch("/v1/orgs/current");
  if (res.status !== 200) {
    return (
      <div>
        <h1 style={{ marginTop: 0 }}>Organization</h1>
        <p className="muted">Could not load organization settings.</p>
      </div>
    );
  }
  const org = (await res.json()) as { name: string; slug: string };

  return (
    <div>
      <h1 style={{ marginTop: 0 }}>Organization</h1>
      <SettingsClient name={org.name} slug={org.slug} canManage={me?.role === "admin"} />
    </div>
  );
}
