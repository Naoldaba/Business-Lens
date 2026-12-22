import {
  serverFetch,
  getMe,
  type Insight,
  type MetricTarget,
  type Metric,
} from "@/lib/api";
import PageHeader from "@/components/PageHeader";
import InsightsClient from "@/components/InsightsClient";

export default async function InsightsPage() {
  const [ires, me] = await Promise.all([serverFetch("/v1/insights"), getMe()]);

  if (ires.status === 403) {
    return (
      <div className="page">
        <PageHeader title="Automated Insights" />
        <p className="muted">Your role does not permit viewing insights.</p>
      </div>
    );
  }

  const body = ires.status === 200 ? await ires.json() : { insights: [], open: 0 };
  const insights: Insight[] = body.insights ?? [];

  const canManage = me?.permissions.includes("insights.manage") ?? false;

  const [tres, mres] = await Promise.all([
    serverFetch("/v1/targets"),
    serverFetch("/v1/metrics"),
  ]);
  const targets: MetricTarget[] = tres.status === 200 ? ((await tres.json()).targets ?? []) : [];
  const metrics: Metric[] = mres.status === 200 ? ((await mres.json()).metrics ?? []) : [];

  return (
    <InsightsClient
      insights={insights}
      targets={targets}
      metrics={metrics}
      canManage={canManage}
    />
  );
}
