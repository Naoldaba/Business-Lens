import {
  serverFetch,
  getMe,
  type Agent,
  type AgentApproval,
  type AgentTemplate,
  type Metric,
} from "@/lib/api";
import PageHeader from "@/components/PageHeader";
import AgentsClient from "@/components/AgentsClient";

export default async function AgentsPage() {
  const [ares, me] = await Promise.all([serverFetch("/v1/agents"), getMe()]);

  if (ares.status === 403) {
    return (
      <div className="page">
        <PageHeader title="Agent Control Center" />
        <p className="muted">Your role does not permit viewing agents.</p>
      </div>
    );
  }

  const agents: Agent[] = ares.status === 200 ? ((await ares.json()).agents ?? []) : [];
  const canManage = me?.permissions.includes("agents.manage") ?? false;
  const canApprove = me?.permissions.includes("agents.approve") ?? false;

  const [apres, tres, mres] = await Promise.all([
    serverFetch("/v1/agents/approvals"),
    serverFetch("/v1/agents/templates"),
    serverFetch("/v1/metrics"),
  ]);
  const approvals: AgentApproval[] =
    apres.status === 200 ? ((await apres.json()).approvals ?? []) : [];
  const templates: AgentTemplate[] =
    tres.status === 200 ? ((await tres.json()).templates ?? []) : [];
  const metrics: Metric[] = mres.status === 200 ? ((await mres.json()).metrics ?? []) : [];

  return (
    <AgentsClient
      agents={agents}
      approvals={approvals}
      templates={templates}
      metrics={metrics}
      canManage={canManage}
      canApprove={canApprove}
    />
  );
}
