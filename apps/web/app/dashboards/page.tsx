import { serverFetch, getMe, type Dashboard } from "@/lib/api";
import PageHeader from "@/components/PageHeader";
import DashboardsClient from "@/components/DashboardsClient";

export default async function DashboardsPage() {
  const [res, me] = await Promise.all([serverFetch("/v1/dashboards"), getMe()]);

  if (res.status === 403) {
    return (
      <div className="page">
        <PageHeader title="Dashboards & KPIs" />
        <p className="muted">Your role does not permit viewing dashboards.</p>
      </div>
    );
  }

  const dashboards: Dashboard[] =
    res.status === 200 ? ((await res.json()).dashboards ?? []) : [];
  const canManage = me?.permissions.includes("dashboards.manage") ?? false;

  return <DashboardsClient dashboards={dashboards} canManage={canManage} />;
}
