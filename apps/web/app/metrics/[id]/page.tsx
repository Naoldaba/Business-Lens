import { notFound } from "next/navigation";
import { getSession } from "@/lib/auth";
import { serverFetch, type MetricDetail } from "@/lib/api";
import MetricDetailClient from "@/components/MetricDetailClient";

export default async function MetricDetailPage({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  const { id } = await params;
  const { me } = await getSession();
  const canManage = me?.permissions?.includes("metrics.manage") ?? false;

  const res = await serverFetch(`/v1/metrics/${id}`);
  if (res.status === 404) notFound();
  if (res.status !== 200) {
    return (
      <div className="page">
        <p className="error">Could not load this metric ({res.status}).</p>
      </div>
    );
  }
  const detail = (await res.json()) as MetricDetail;
  return <MetricDetailClient detail={detail} canManage={canManage} />;
}
