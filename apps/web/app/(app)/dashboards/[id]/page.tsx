import { notFound } from "next/navigation";
import {
  serverFetch,
  getMe,
  type DashboardDetail,
  type Metric,
  type SavedAnalysis,
} from "@/lib/api";
import DashboardDetailClient from "@/components/DashboardDetailClient";

export default async function DashboardPage({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  const { id } = await params;
  const [dres, me] = await Promise.all([serverFetch(`/v1/dashboards/${id}`), getMe()]);

  if (dres.status === 404) notFound();
  if (dres.status === 403) {
    return (
      <div className="page">
        <p className="muted">Your role does not permit viewing this dashboard.</p>
      </div>
    );
  }
  const detail = (await dres.json()) as DashboardDetail;

  const canManage = me?.permissions.includes("dashboards.manage") ?? false;

  // Tile-picker sources — only loaded for editors.
  let metrics: Metric[] = [];
  let analyses: SavedAnalysis[] = [];
  if (canManage) {
    const [mres, ares] = await Promise.all([
      serverFetch("/v1/metrics"),
      serverFetch("/v1/analyses"),
    ]);
    metrics = mres.status === 200 ? ((await mres.json()).metrics ?? []) : [];
    analyses = ares.status === 200 ? ((await ares.json()).analyses ?? []) : [];
  }

  return (
    <DashboardDetailClient
      detail={detail}
      canManage={canManage}
      metrics={metrics}
      analyses={analyses}
    />
  );
}
