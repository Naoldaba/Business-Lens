import { serverFetch, type SavedAnalysis, type Conversation } from "@/lib/api";
import PageHeader from "@/components/PageHeader";
import AnalysesClient from "@/components/AnalysesClient";

export default async function AnalysesPage() {
  const [ares, cres] = await Promise.all([
    serverFetch("/v1/analyses"),
    serverFetch("/v1/conversations?limit=25"),
  ]);

  if (ares.status === 403) {
    return (
      <div className="page">
        <PageHeader title="Saved Analyses" />
        <p className="muted">Your role does not permit viewing analyses.</p>
      </div>
    );
  }

  const analyses: SavedAnalysis[] = ares.status === 200 ? ((await ares.json()).analyses ?? []) : [];
  const conversations: Conversation[] =
    cres.status === 200 ? ((await cres.json()).conversations ?? []) : [];

  return <AnalysesClient analyses={analyses} conversations={conversations} />;
}
