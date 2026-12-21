import { notFound } from "next/navigation";
import { getSession } from "@/lib/auth";
import { serverFetch, type DataSourceDetail } from "@/lib/api";
import SourceDetailClient from "@/components/SourceDetailClient";

export default async function SourceDetailPage({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  const { id } = await params;
  const { me } = await getSession();
  const canManage = me?.permissions?.includes("sources.manage") ?? false;

  const res = await serverFetch(`/v1/sources/${id}`);
  if (res.status === 404) notFound();
  if (res.status === 403) {
    return (
      <div className="page">
        <p className="muted">Your role does not permit viewing this data source.</p>
      </div>
    );
  }
  const detail = (await res.json()) as DataSourceDetail;

  return <SourceDetailClient detail={detail} canManage={canManage} />;
}
