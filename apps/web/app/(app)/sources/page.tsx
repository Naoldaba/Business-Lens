import { getSession } from "@/lib/auth";
import { serverFetch, type DataSource } from "@/lib/api";
import PageHeader from "@/components/PageHeader";
import SourcesClient from "@/components/SourcesClient";

export default async function SourcesPage() {
  const { me } = await getSession();
  const canManage = me?.permissions?.includes("sources.manage") ?? false;

  const res = await serverFetch("/v1/sources");
  if (res.status === 403) {
    return (
      <div className="page">
        <PageHeader title="Data Sources" />
        <p className="muted">Your role does not permit viewing data sources.</p>
      </div>
    );
  }
  const sources: DataSource[] = res.status === 200 ? ((await res.json()).sources ?? []) : [];

  return <SourcesClient sources={sources} canManage={canManage} />;
}
