import {
  serverFetch,
  type DataSource,
  type SavedAnalysis,
  type Conversation,
  type ConversationTurn,
} from "@/lib/api";
import AnalystClient, { type AnalystInitial } from "@/components/AnalystClient";

export default async function AnalystPage({
  searchParams,
}: {
  searchParams: Promise<{ analysis?: string; conversation?: string; q?: string }>;
}) {
  const res = await serverFetch("/v1/sources");
  const sources: DataSource[] = res.status === 200 ? ((await res.json()).sources ?? []) : [];
  // Only connected sources can be queried.
  const queryable = sources.filter((s) => s.status === "connected");

  const sp = await searchParams;
  let initial = await loadInitial(sp, queryable);
  // A free-text question from the global top-bar "ask" box prefills the composer.
  if (!initial && sp.q) {
    initial = { question: sp.q };
  }

  return <AnalystClient sources={queryable} initial={initial} />;
}

// loadInitial reopens a saved analysis or a prior conversation when the URL asks
// for one, seeding the thread with its stored turns and evidence (Phase 6).
async function loadInitial(
  sp: { analysis?: string; conversation?: string },
  queryable: DataSource[],
): Promise<AnalystInitial | undefined> {
  const okSource = (id?: string) => (id && queryable.some((s) => s.id === id) ? id : undefined);

  if (sp.analysis) {
    const r = await serverFetch(`/v1/analyses/${sp.analysis}`);
    if (r.status === 200) {
      const a: SavedAnalysis = (await r.json()).analysis;
      return {
        sourceId: okSource(a.source_id),
        turns: a.result ? [{ ...a.result, question: a.result.question || a.question }] : [],
        label: a.name,
      };
    }
  }

  if (sp.conversation) {
    const r = await serverFetch(`/v1/conversations/${sp.conversation}`);
    if (r.status === 200) {
      const body = (await r.json()) as { conversation: Conversation; turns: ConversationTurn[] };
      return {
        sourceId: okSource(body.conversation.source_id),
        conversationId: body.conversation.id,
        turns: (body.turns ?? []).map((t) => ({ ...t.result, question: t.result.question || t.question })),
        label: body.conversation.title,
      };
    }
  }

  return undefined;
}
