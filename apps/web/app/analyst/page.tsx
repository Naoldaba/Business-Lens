import { serverFetch, type DataSource } from "@/lib/api";
import AnalystClient from "@/components/AnalystClient";

export default async function AnalystPage() {
  const res = await serverFetch("/v1/sources");
  const sources: DataSource[] = res.status === 200 ? ((await res.json()).sources ?? []) : [];
  // Only connected sources can be queried.
  const queryable = sources.filter((s) => s.status === "connected");
  return <AnalystClient sources={queryable} />;
}
