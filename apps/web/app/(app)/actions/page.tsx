import {
  serverFetch,
  getMe,
  type ActionRequest,
  type ActionDestination,
  type Task,
  type Workflow,
  type Metric,
} from "@/lib/api";
import PageHeader from "@/components/PageHeader";
import ActionsClient from "@/components/ActionsClient";

export default async function ActionsPage() {
  const [actres, me] = await Promise.all([serverFetch("/v1/actions"), getMe()]);

  if (actres.status === 403) {
    return (
      <div className="page">
        <PageHeader title="Controlled Actions" />
        <p className="muted">Your role does not permit viewing actions.</p>
      </div>
    );
  }

  const actions: ActionRequest[] =
    actres.status === 200 ? ((await actres.json()).actions ?? []) : [];
  const canManage = me?.permissions.includes("actions.manage") ?? false;
  const canApprove = me?.permissions.includes("actions.approve") ?? false;

  const [tres, dres, wres, mres] = await Promise.all([
    serverFetch("/v1/tasks"),
    serverFetch("/v1/action-destinations"),
    serverFetch("/v1/workflows"),
    serverFetch("/v1/metrics"),
  ]);
  const tasks: Task[] = tres.status === 200 ? ((await tres.json()).tasks ?? []) : [];
  const destinations: ActionDestination[] =
    dres.status === 200 ? ((await dres.json()).destinations ?? []) : [];
  const workflows: Workflow[] = wres.status === 200 ? ((await wres.json()).workflows ?? []) : [];
  const metrics: Metric[] = mres.status === 200 ? ((await mres.json()).metrics ?? []) : [];

  return (
    <ActionsClient
      actions={actions}
      tasks={tasks}
      destinations={destinations}
      workflows={workflows}
      metrics={metrics}
      canManage={canManage}
      canApprove={canApprove}
    />
  );
}
