import {
  serverFetch,
  getMe,
  type Report,
  type ReportTemplate,
  type Metric,
} from "@/lib/api";
import PageHeader from "@/components/PageHeader";
import ReportsClient from "@/components/ReportsClient";

export default async function ReportsPage() {
  const [rres, me] = await Promise.all([serverFetch("/v1/reports"), getMe()]);

  if (rres.status === 403) {
    return (
      <div className="page">
        <PageHeader title="Reports Center" />
        <p className="muted">Your role does not permit viewing reports.</p>
      </div>
    );
  }

  const reports: Report[] = rres.status === 200 ? ((await rres.json()).reports ?? []) : [];
  const canManage = me?.permissions.includes("reports.manage") ?? false;

  const [tres, mres] = await Promise.all([
    serverFetch("/v1/reports/templates"),
    serverFetch("/v1/metrics"),
  ]);
  const templates: ReportTemplate[] = tres.status === 200 ? ((await tres.json()).templates ?? []) : [];
  const metrics: Metric[] = mres.status === 200 ? ((await mres.json()).metrics ?? []) : [];

  return (
    <ReportsClient
      reports={reports}
      templates={templates}
      metrics={metrics}
      canManage={canManage}
    />
  );
}
