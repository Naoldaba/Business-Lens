import {
  serverFetch,
  getMe,
  type GovernanceSettings,
  type ConnectorType,
  type SensitiveColumn,
} from "@/lib/api";
import PageHeader from "@/components/PageHeader";
import GovernanceClient from "@/components/GovernanceClient";

export default async function GovernancePage() {
  const [gres, me] = await Promise.all([serverFetch("/v1/governance"), getMe()]);

  if (gres.status === 403) {
    return (
      <div className="page">
        <PageHeader title="Governance" />
        <p className="muted">Your role does not permit viewing governance settings.</p>
      </div>
    );
  }

  const governance: GovernanceSettings | null =
    gres.status === 200 ? ((await gres.json()).governance ?? null) : null;
  const canManage = me?.permissions.includes("governance.manage") ?? false;

  const [cres, sres] = await Promise.all([
    serverFetch("/v1/connectors"),
    serverFetch("/v1/governance/sensitive-columns"),
  ]);
  const connectors: ConnectorType[] = cres.status === 200 ? ((await cres.json()).connectors ?? []) : [];
  const columns: SensitiveColumn[] = sres.status === 200 ? ((await sres.json()).columns ?? []) : [];

  return (
    <GovernanceClient
      governance={governance}
      connectors={connectors}
      columns={columns}
      canManage={canManage}
    />
  );
}
