import {
  serverFetch,
  getMe,
  type Alert,
  type AlertEvent,
  type Metric,
  type WeeklySummary,
} from "@/lib/api";
import PageHeader from "@/components/PageHeader";
import AlertsClient from "@/components/AlertsClient";

export default async function AlertsPage() {
  const [ares, eres, me] = await Promise.all([
    serverFetch("/v1/alerts"),
    serverFetch("/v1/alerts/events"),
    getMe(),
  ]);

  if (ares.status === 403) {
    return (
      <div className="page">
        <PageHeader title="Alerts & Summaries" />
        <p className="muted">Your role does not permit viewing alerts.</p>
      </div>
    );
  }

  const alerts: Alert[] = ares.status === 200 ? ((await ares.json()).alerts ?? []) : [];
  const eventsBody = eres.status === 200 ? await eres.json() : { events: [], unacknowledged: 0 };
  const events: AlertEvent[] = eventsBody.events ?? [];

  const canManage = me?.permissions.includes("alerts.manage") ?? false;

  let metrics: Metric[] = [];
  let summary: WeeklySummary | null = null;
  const [mres, sres] = await Promise.all([
    serverFetch("/v1/metrics"),
    serverFetch("/v1/summaries/weekly"),
  ]);
  metrics = mres.status === 200 ? ((await mres.json()).metrics ?? []) : [];
  summary = sres.status === 200 ? ((await sres.json()).summary ?? null) : null;

  return (
    <AlertsClient
      alerts={alerts}
      events={events}
      metrics={metrics}
      summary={summary}
      canManage={canManage}
    />
  );
}
