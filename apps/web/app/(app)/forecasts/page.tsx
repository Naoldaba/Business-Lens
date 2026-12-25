import { serverFetch, getMe, type Forecast, type Metric } from "@/lib/api";
import PageHeader from "@/components/PageHeader";
import ForecastsClient from "@/components/ForecastsClient";

export default async function ForecastsPage() {
  const [fres, me] = await Promise.all([serverFetch("/v1/forecasts"), getMe()]);

  if (fres.status === 403) {
    return (
      <div className="page">
        <PageHeader title="Forecasting & What-If" />
        <p className="muted">Your role does not permit viewing forecasts.</p>
      </div>
    );
  }

  const forecasts: Forecast[] = fres.status === 200 ? ((await fres.json()).forecasts ?? []) : [];
  const canManage = me?.permissions.includes("forecasts.manage") ?? false;

  const mres = await serverFetch("/v1/metrics");
  const metrics: Metric[] = mres.status === 200 ? ((await mres.json()).metrics ?? []) : [];

  return <ForecastsClient forecasts={forecasts} metrics={metrics} canManage={canManage} />;
}
