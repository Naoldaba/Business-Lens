import { getSession } from "@/lib/auth";
import { serverFetch, type Metric, type DataSource } from "@/lib/api";
import PageHeader from "@/components/PageHeader";
import MetricsClient from "@/components/MetricsClient";

export default async function MetricsPage() {
  const { me } = await getSession();
  const canManage = me?.permissions?.includes("metrics.manage") ?? false;

  const res = await serverFetch("/v1/metrics");
  if (res.status === 403) {
    return (
      <div className="page">
        <PageHeader title="Metric Catalog" />
        <p className="muted">Your role does not permit viewing the metric catalog.</p>
      </div>
    );
  }
  const metrics: Metric[] = res.status === 200 ? ((await res.json()).metrics ?? []) : [];

  // Sources + their datasets/columns power the metric builder.
  let sources: DataSource[] = [];
  const sres = await serverFetch("/v1/sources");
  if (sres.status === 200) sources = (await sres.json()).sources ?? [];

  return <MetricsClient metrics={metrics} sources={sources} canManage={canManage} />;
}
