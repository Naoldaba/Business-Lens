/**
 * API access for the Go core backend.
 *
 * - Server components call `serverFetch`, which forwards the caller's session
 *   cookie to the API directly (server-to-server).
 * - Client components call the same-origin proxy at `/api/bff/*`
 *   (see app/api/bff/[...path]/route.ts), so the session cookie stays on the
 *   web origin and Set-Cookie from the API is relayed back to the browser.
 */
import { cookies } from "next/headers";

export const SESSION_COOKIE = "bl_session";

/** Base URL the server uses to reach the API (internal in Docker). */
export function apiBaseURL(): string {
  return (
    process.env.API_INTERNAL_URL ??
    process.env.NEXT_PUBLIC_API_BASE_URL ??
    "http://localhost:8080"
  );
}

export type Role = "admin" | "analyst" | "viewer";

export interface OrgSummary {
  id: string;
  name: string;
  slug: string;
  accent_color?: string;
  logo_url?: string;
}

// Full tenant settings shown on the Organization page (GET /v1/orgs/current).
export interface OrgSettings {
  id: string;
  name: string;
  slug: string;
  accent_color: string;
  timezone: string;
  fiscal_year_start_month: number;
  currency: string;
  logo_url: string;
  alert_webhook_url: string;
  role_counts: Record<string, number>;
}

export interface Me {
  user: {
    id: string;
    email: string;
    name: string;
    job_title: string;
    timezone: string;
    avatar_url: string;
    password_changed_at: string;
  };
  active_organization: OrgSummary | null;
  role?: Role;
  permissions: string[];
  organizations: { organization: OrgSummary; role: Role }[];
}

// --- Data sources (Phase 2) ---------------------------------------------

export type SourceKind = "postgres" | "file";
export type SourceStatus = "pending" | "connected" | "error";

export interface DataSource {
  id: string;
  name: string;
  kind: SourceKind;
  status: SourceStatus;
  host?: string;
  port?: number;
  database?: string;
  db_username?: string;
  ssl_mode?: string;
  last_error?: string;
  last_tested_at?: string;
  last_synced_at?: string;
  dataset_count: number;
  created_at: string;
  updated_at: string;
}

export interface DatasetColumn {
  name: string;
  ordinal: number;
  data_type: string;
  source_type?: string;
  nullable: boolean;
  is_primary_key: boolean;
  references_dataset?: string;
  references_column?: string;
  null_count?: number;
  distinct_count?: number;
  sample_values?: string[];
  quality_flags?: string[];
}

export interface Dataset {
  id: string;
  source_id: string;
  schema_name?: string;
  table_name: string;
  display_name?: string;
  kind: string;
  row_count?: number;
  quality?: { flags?: string[]; profiled_rows?: number };
  columns?: DatasetColumn[];
  created_at: string;
}

export interface DatasetRelationship {
  constraint_name?: string;
  from_dataset: string;
  from_column: string;
  to_dataset: string;
  to_column: string;
}

export interface DataSourceDetail {
  source: DataSource;
  datasets: Dataset[];
  relationships: DatasetRelationship[];
}

// --- Semantic layer / governed metrics (Phase 3) ------------------------

export type MetricStatus = "draft" | "published" | "archived";
export type Aggregation =
  | "sum"
  | "avg"
  | "count"
  | "count_distinct"
  | "min"
  | "max"
  | "ratio";

export interface MetricFilter {
  column: string;
  op: string;
  value?: unknown;
}

export interface MetricMeasure {
  aggregation: Aggregation;
  column?: string;
  filters?: MetricFilter[];
}

export interface MetricDefinition {
  aggregation: Aggregation;
  column?: string;
  numerator?: MetricMeasure;
  denominator?: MetricMeasure;
  filters?: MetricFilter[];
  time_column?: string;
  format?: string;
  unit?: string;
}

export interface Metric {
  id: string;
  metric_key: string;
  display_name: string;
  description: string;
  status: MetricStatus;
  dataset_id?: string;
  dataset_label?: string;
  source_id?: string;
  source_name?: string;
  owner_name?: string;
  current_version: number;
  definition?: MetricDefinition;
  synonyms?: string[];
  created_at: string;
  updated_at: string;
}

export interface MetricVersion {
  version: number;
  definition: MetricDefinition;
  change_note?: string;
  created_by_name?: string;
  created_at: string;
}

export interface MetricDetail {
  metric: Metric;
  versions: MetricVersion[];
  resolved_sql?: string;
  resolved_sql_error?: string;
}

// --- AI Data Analyst (Phase 4) ------------------------------------------

export interface AnalystOption {
  label: string;
  value: string;
}

// Phase 5 evidence: an answer traces to the source tables/fields it read and the
// governed metrics it resolved.
export interface EvidenceTable {
  table: string;
  dataset: string;
  columns: string[];
}

export interface EvidenceMetric {
  key: string;
  display_name?: string;
}

export interface AnalystEvidence {
  source_tables: EvidenceTable[];
  metrics: EvidenceMetric[];
  row_sample: number;
  truncated: boolean;
}

export interface AnalystResult {
  status: "answer" | "clarification" | "blocked" | "error";
  question: string;
  // clarification
  clarification?: string;
  options?: AnalystOption[];
  // answer
  title?: string;
  explanation?: string;
  assumptions?: string[];
  metrics_used?: string[];
  chart_type?: "bar" | "line" | "table" | "kpi";
  sql?: string;
  columns?: string[];
  rows?: Record<string, unknown>[];
  row_count?: number;
  truncated?: boolean;
  elapsed_ms?: number;
  evidence?: AnalystEvidence;
  provider?: string;
  prompt_version?: string;
  // blocked / error
  blocked_reason?: string;
  error?: string;
  // Phase 6: the conversation this turn belongs to.
  conversation_id?: string;
  turn?: number;
}

// --- Conversations & saved analyses (Phase 6) ---------------------------

export interface Conversation {
  id: string;
  source_id?: string;
  source_name?: string;
  title: string;
  turn_count: number;
  created_at: string;
  updated_at: string;
}

export interface ConversationTurn {
  id: string;
  seq: number;
  question: string;
  result: AnalystResult;
  created_at: string;
}

export interface SavedAnalysis {
  id: string;
  source_id?: string;
  source_name?: string;
  name: string;
  question: string;
  result?: AnalystResult;
  created_by_name?: string;
  created_at: string;
  updated_at: string;
}

// --- Dashboards (Phase 7) -----------------------------------------------

export type DashboardVisibility = "private" | "org";
export type TileType = "kpi" | "chart" | "table" | "analysis" | "summary";
export type TileWidth = "third" | "half" | "full";

export interface Dashboard {
  id: string;
  name: string;
  description: string;
  visibility: DashboardVisibility;
  filters?: Record<string, unknown>;
  tile_count: number;
  created_by_name?: string;
  created_at: string;
  updated_at: string;
}

export interface TileConfig {
  chart_type?: "bar" | "line" | "table" | "kpi";
  time_grain?: "day" | "week" | "month" | "quarter" | "year";
  group_by?: string[];
}

// A summary tile's resolved data (the latest weekly summary).
export interface TileSummaryData {
  headline: string;
  summary: string;
  period_start: string;
  period_end: string;
}

export interface DashboardTile {
  id: string;
  seq: number;
  tile_type: TileType;
  title: string;
  subtitle: string;
  width: TileWidth;
  metric_id?: string;
  metric_key?: string;
  analysis_id?: string;
  config?: TileConfig;
  // Resolved at view time: an AnalystResult for metric/analysis tiles, a weekly
  // summary for a summary tile. Undefined when the governed object is gone.
  data?: AnalystResult | TileSummaryData;
}

export interface DashboardDetail {
  dashboard: Dashboard;
  tiles: DashboardTile[];
}

// --- KPI alerts & weekly summaries (Phase 8) ----------------------------

export type AlertComparison = "gt" | "gte" | "lt" | "lte" | "eq" | "neq";
export type AlertCadence = "hourly" | "daily" | "weekly";

export interface Alert {
  id: string;
  metric_id: string;
  metric_key?: string;
  metric_name?: string;
  name: string;
  comparison: AlertComparison;
  threshold: number;
  cadence: AlertCadence;
  recipients: string[];
  enabled: boolean;
  last_value?: number;
  last_evaluated_at?: string;
  next_run_at?: string;
  created_by_name?: string;
  created_at: string;
  updated_at: string;
}

export interface AlertEvent {
  id: string;
  alert_id: string;
  alert_name?: string;
  metric_key?: string;
  period_key: string;
  status: "breach" | "ok";
  value?: number;
  threshold: number;
  comparison: AlertComparison;
  message: string;
  acknowledged: boolean;
  created_at: string;
}

export interface WeeklySummary {
  id: string;
  period_start: string;
  period_end: string;
  headline: string;
  summary: string;
  payload?: {
    metrics?: {
      metric_key: string;
      display_name: string;
      source_name?: string;
      format?: string;
      current?: number;
      prior?: number;
      delta_pct?: number;
      sql?: string;
    }[];
    period_start?: string;
    period_end?: string;
  };
  created_at: string;
}

// --- Automated insights & anomaly detection (Phase 9) -------------------

export type InsightKind =
  | "spike"
  | "drop"
  | "outlier"
  | "trend_up"
  | "trend_down"
  | "vs_target"
  | "vs_prior"
  | "correlation"
  | "seasonality";
export type InsightSeverity = "info" | "warning" | "critical";
export type InsightStatus = "open" | "dismissed" | "confirmed";

export interface Insight {
  id: string;
  metric_id?: string;
  metric_key?: string;
  metric_name?: string;
  kind: InsightKind;
  severity: InsightSeverity;
  headline: string;
  detail: string;
  is_hypothesis: boolean;
  status: InsightStatus;
  payload?: {
    value?: number;
    baseline?: number;
    delta_pct?: number;
    score?: number;
    grain?: string;
    related_metric_key?: string;
    method_version?: string;
  };
  period_key?: string;
  detected_at: string;
  reviewed_by_name?: string;
  reviewed_at?: string;
}

export interface MetricTarget {
  id: string;
  metric_id: string;
  metric_key?: string;
  metric_name?: string;
  target_value: number;
  comparison: "gte" | "lte";
  note?: string;
  created_by_name?: string;
  created_at: string;
  updated_at: string;
}

// --- Reports Center (Phase 10) ------------------------------------------

export type ReportType = "executive" | "department" | "operational" | "custom";
export type ReportCadence = "manual" | "daily" | "weekly" | "monthly";
export type ReportSectionType = "heading" | "metric" | "summary" | "insights";

export interface ReportSection {
  type: ReportSectionType;
  title: string;
  metric_id?: string;
  time_grain?: "day" | "week" | "month" | "quarter" | "year";
  group_by?: string[];
  chart_type?: "bar" | "line" | "table" | "kpi";
}

export interface Report {
  id: string;
  name: string;
  description: string;
  report_type: ReportType;
  cadence: ReportCadence;
  sections: ReportSection[];
  recipients: string[];
  enabled: boolean;
  last_run_at?: string;
  next_run_at?: string;
  created_by_name?: string;
  created_at: string;
  updated_at: string;
}

export interface ReportTemplate {
  id: string;
  name: string;
  description: string;
  report_type: ReportType;
  cadence: ReportCadence;
  sections: ReportSection[];
}

// A resolved section inside a generated report run.
export interface ReportRunSection {
  type: ReportSectionType;
  title: string;
  error?: string;
  data?: AnalystResult | TileSummaryData | { insights: Insight[] };
}

export interface ReportRunContent {
  period_label?: string;
  generated_at?: string;
  report_type?: string;
  sections?: ReportRunSection[];
}

export interface ReportRun {
  id: string;
  report_id: string;
  report_name?: string;
  period_start?: string;
  period_end?: string;
  period_key: string;
  title: string;
  content?: ReportRunContent;
  status: "generated" | "delivered" | "failed";
  created_at: string;
}

export interface DashboardTemplate {
  id: string;
  name: string;
  description: string;
  keywords: string[];
}

// --- Forecasting & what-if (Phase 11) -----------------------------------

export type ForecastGrain = "day" | "week" | "month" | "quarter" | "year";
export type ForecastCadence = "manual" | "daily" | "weekly" | "monthly";

export interface ForecastPoint {
  period: string;
  expected: number;
  lower: number;
  upper: number;
  best: number;
  worst: number;
}

export interface ForecastScenario {
  name: "best" | "expected" | "worst";
  total: number;
  final: number;
  note: string;
}

// The resolved projection body: recent history, predicted points with their
// confidence band and scenarios, and the assumptions. A projection is always an
// estimate — never a fact (spec §10).
export interface ForecastContent {
  metric_id: string;
  metric_key: string;
  metric_name: string;
  format?: string;
  unit?: string;
  grain: ForecastGrain;
  horizon: number;
  confidence: number;
  adjustment_pct: number;
  ok: boolean;
  reason?: string;
  method: string;
  method_version?: string;
  backtest_mape: number;
  backtest_points: number;
  assumptions: string[];
  history: { period: string; value: number }[];
  points: ForecastPoint[];
  scenarios: ForecastScenario[];
  generated_at?: string;
}

export interface Forecast {
  id: string;
  metric_id: string;
  metric_key?: string;
  metric_name?: string;
  name: string;
  description: string;
  grain: ForecastGrain;
  horizon: number;
  confidence: number;
  adjustment_pct: number;
  cadence: ForecastCadence;
  enabled: boolean;
  last_run_at?: string;
  next_run_at?: string;
  created_by_name?: string;
  created_at: string;
  updated_at: string;
}

export interface ForecastRunSummary {
  id: string;
  forecast_id: string;
  forecast_name?: string;
  grain: ForecastGrain;
  horizon: number;
  method: string;
  backtest_mape: number;
  period_key: string;
  created_at: string;
}

export interface ForecastAccuracy {
  available: boolean;
  reason?: string;
  matched?: number;
  mape?: number;
  comparisons?: {
    period: string;
    predicted: number;
    actual: number;
    error_pct: number;
  }[];
}

export interface ForecastDetail {
  forecast: Forecast;
  latest_run?: ForecastRunSummary & { content?: ForecastContent };
  accuracy?: ForecastAccuracy;
  runs?: ForecastRunSummary[];
}

// --- Proactive AI agents (Phase 12) -------------------------------------

export type AgentType = "monitoring" | "briefing" | "investigation";
export type AgentCadence = "manual" | "hourly" | "daily" | "weekly";
export type AgentRunStatus = "running" | "completed" | "failed";
export type AgentStepType =
  | "plan"
  | "query"
  | "metric"
  | "insight"
  | "finding"
  | "proposal"
  | "note"
  | "error";
export type ApprovalStatus = "pending" | "approved" | "rejected" | "executed";

export interface AgentConfig {
  metric_ids?: string[];
  focus_metric_id?: string;
  recipients?: string[];
}

export interface Agent {
  id: string;
  name: string;
  description: string;
  agent_type: AgentType;
  goal: string;
  config: AgentConfig;
  cadence: AgentCadence;
  max_steps: number;
  can_propose_actions: boolean;
  enabled: boolean;
  last_run_at?: string;
  next_run_at?: string;
  created_by_name?: string;
  created_at: string;
  updated_at: string;
}

export interface AgentRun {
  id: string;
  agent_id: string;
  agent_name?: string;
  agent_type?: AgentType;
  trigger: "manual" | "scheduled";
  status: AgentRunStatus;
  summary: string;
  steps_count: number;
  proposals_count: number;
  started_at: string;
  finished_at?: string;
}

export interface AgentStep {
  id: string;
  seq: number;
  step_type: AgentStepType;
  title: string;
  detail: string;
  data?: Record<string, unknown>;
  created_at: string;
}

export interface AgentApproval {
  id: string;
  agent_id: string;
  agent_name?: string;
  run_id?: string;
  action_type: string;
  title: string;
  detail: string;
  payload?: Record<string, unknown>;
  status: ApprovalStatus;
  decided_by_name?: string;
  decided_at?: string;
  note?: string;
  created_at: string;
}

export interface AgentTemplate {
  id: string;
  name: string;
  description: string;
  agent_type: AgentType;
  goal: string;
  cadence: AgentCadence;
  can_propose_actions: boolean;
}

// --- Controlled business actions (Phase 13) -----------------------------

export type ActionType =
  | "create_task"
  | "draft_email"
  | "draft_notification"
  | "push_summary"
  | "push_metric"
  | "trigger_workflow";
export type ActionStatus =
  | "draft"
  | "pending"
  | "approved"
  | "executed"
  | "rejected"
  | "failed"
  | "rolled_back";
export type DestinationKind = "email" | "slack" | "webhook" | "task";

export interface ActionDestination {
  id: string;
  name: string;
  kind: DestinationKind;
  config?: Record<string, unknown>;
  enabled: boolean;
  created_by_name?: string;
  created_at: string;
  updated_at: string;
}

export interface ActionRequest {
  id: string;
  action_type: ActionType;
  title: string;
  detail: string;
  destination_id?: string;
  destination_name?: string;
  destination_kind?: string;
  payload?: Record<string, unknown>;
  preview?: Record<string, unknown>;
  status: ActionStatus;
  requires_approval: boolean;
  source_type: string;
  source_ref?: string;
  result?: Record<string, unknown>;
  rollback_ref?: string;
  workflow_id?: string;
  created_by_name?: string;
  decided_by_name?: string;
  decided_at?: string;
  executed_at?: string;
  note?: string;
  created_at: string;
  updated_at: string;
}

export interface Task {
  id: string;
  title: string;
  detail: string;
  status: "open" | "done" | "cancelled";
  priority: "low" | "normal" | "high";
  source_type: string;
  source_ref?: string;
  due_date?: string;
  assignee_name?: string;
  created_by_name?: string;
  created_at: string;
  updated_at: string;
  completed_at?: string;
}

export interface Workflow {
  id: string;
  name: string;
  description: string;
  trigger_type: "metric_threshold" | "insight";
  metric_id?: string;
  metric_key?: string;
  metric_name?: string;
  comparison: AlertComparison;
  threshold: number;
  min_severity: InsightSeverity;
  action_type: ActionType;
  destination_id?: string;
  action_payload?: Record<string, unknown>;
  cadence: AlertCadence;
  enabled: boolean;
  last_triggered_at?: string;
  last_evaluated_at?: string;
  next_run_at?: string;
  created_by_name?: string;
  created_at: string;
  updated_at: string;
}

// --- Expanded connectivity & governance (Phase 14) ----------------------

export type ConnectorCategory = "database" | "warehouse" | "file" | "sheets" | "saas";
export type ConnectorAvailability = "available" | "planned";

export interface ConnectorType {
  kind: string;
  label: string;
  category: ConnectorCategory;
  availability: ConnectorAvailability;
  read_only: boolean;
  scheduled_sync: boolean;
  incremental: boolean;
  description: string;
  approved: boolean;
}

export interface GovernanceSettings {
  retention_days: number;
  masking_enabled: boolean;
  export_enabled: boolean;
  approved_source_kinds: string[];
  approved_models: string[];
  updated_by_name?: string;
  updated_at: string;
}

// LLM model catalog, derived from the providers configured in .env. The
// governance "approved models" allow-list is chosen from this rather than typed.
export interface LLMProviderInfo {
  id: string;
  label: string;
  configured: boolean;
  active: boolean;
  models: string[];
}
export interface LLMCatalog {
  active_provider: string;
  active_model: string;
  providers: LLMProviderInfo[];
}

export type Sensitivity = "none" | "pii" | "sensitive" | "restricted";
export type ColumnMasking = "none" | "mask" | "hash" | "redact";

export interface SensitiveColumn {
  dataset_id: string;
  dataset_name: string;
  source_name: string;
  column: string;
  data_type: string;
  sensitivity: Sensitivity;
  sensitivity_source: "auto" | "manual";
  masking: ColumnMasking;
}

export interface SourceSync {
  id: string;
  trigger: "manual" | "scheduled";
  mode: string;
  status: "running" | "completed" | "failed";
  datasets_count: number;
  rows_count: number;
  message?: string;
  started_at: string;
  finished_at?: string;
}

/** serverFetch calls the API from a server component, forwarding the session. */
export async function serverFetch(
  path: string,
  init?: RequestInit,
): Promise<Response> {
  const store = await cookies();
  const token = store.get(SESSION_COOKIE)?.value;
  const headers = new Headers(init?.headers);
  if (token) headers.set("Cookie", `${SESSION_COOKIE}=${token}`);
  return fetch(`${apiBaseURL()}${path}`, {
    ...init,
    headers,
    cache: "no-store",
  });
}

/**
 * getMe returns the signed-in caller, or null when unauthenticated or when the
 * API is unreachable (so public pages still render if the backend is down).
 */
export async function getMe(): Promise<Me | null> {
  try {
    const res = await serverFetch("/v1/me");
    if (res.status === 200) return (await res.json()) as Me;
    return null;
  } catch {
    return null;
  }
}
