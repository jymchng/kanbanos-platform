// Typed REST client for the KanbanOS platform API (base path /api/v1).
// Every response is enveloped as {data, meta?}; errors carry {error:{code,message,details}}.

import {
  MAX_AUTO_RETRY_WAIT_MS,
  MAX_RATE_LIMIT_RETRIES,
  isIdempotentMethod,
  notifyRateLimit,
  rateLimitDelayMs,
} from "./rateLimit";
import { ApiError, toApiError } from "./errors";

export { ApiError };

const API_BASE = "/api/v1";

export function apiBase(): string {
  return API_BASE;
}
const TOKEN_KEY = "kanbanos_token";
const IDENTITY_KEY = "kanbanos_identity";
const WORKSPACE_HEADER = "X-Workspace-ID";

export function getToken(): string | null {
  try {
    return window.localStorage.getItem(TOKEN_KEY);
  } catch {
    return null;
  }
}

export function setToken(token: string | null): void {
  try {
    if (token) window.localStorage.setItem(TOKEN_KEY, token);
    else window.localStorage.removeItem(TOKEN_KEY);
  } catch {
    // storage unavailable; session stays in memory only
  }
}

export interface SessionIdentity {
  id: string;
  type: string;
  username: string;
  display_name: string;
  tenant_id: string;
  tenant_slug: string;
}

// getSessionIdentity() is called from renders all over the shell, board and
// drawer, and each call used to JSON-parse localStorage again. The cache is
// keyed by the raw stored string, so a write from another tab still wins.
let cachedIdentityRaw: string | null | undefined;
let cachedIdentity: SessionIdentity | null = null;

export function getSessionIdentity(): SessionIdentity | null {
  try {
    const raw = window.localStorage.getItem(IDENTITY_KEY);
    if (raw === cachedIdentityRaw) return cachedIdentity;
    const parsed = raw ? (JSON.parse(raw) as SessionIdentity) : null;
    cachedIdentityRaw = raw;
    cachedIdentity = parsed;
    return parsed;
  } catch {
    cachedIdentityRaw = undefined;
    cachedIdentity = null;
    return null;
  }
}

/** Drops the cached parse, e.g. after out-of-band storage changes. */
export function invalidateSessionIdentity(): void {
  cachedIdentityRaw = undefined;
  cachedIdentity = null;
}

export function setSessionIdentity(identity: SessionIdentity | null): void {
  try {
    if (identity) {
      const raw = JSON.stringify(identity);
      window.localStorage.setItem(IDENTITY_KEY, raw);
      cachedIdentityRaw = raw;
      cachedIdentity = identity;
    } else {
      window.localStorage.removeItem(IDENTITY_KEY);
      cachedIdentityRaw = null;
      cachedIdentity = null;
    }
  } catch {
    // storage unavailable: never serve a stale cached identity
    invalidateSessionIdentity();
  }
}

let activeWorkspaceId: string | null = null;

export function setActiveWorkspace(workspaceId: string | null): void {
  activeWorkspaceId = workspaceId;
}

export function getActiveWorkspace(): string | null {
  return activeWorkspaceId;
}

interface Envelope<T> {
  data?: T;
  meta?: { total?: number; limit?: number; offset?: number };
  error?: { code?: string; message?: string; details?: unknown };
}

export interface Page<T> extends Array<T> {
  total: number;
  /** Object-style access to the same array (both shapes are supported). */
  items: T[];
  limit: number;
  offset: number;
}

/** One keyset-paginated page: `nextCursor` is null on the last page. */
export interface CursorPage<T> {
  items: T[];
  nextCursor: string | null;
  hasMore: boolean;
  limit: number;
}

type QueryValue = string | number | boolean | null | undefined | string[];

interface RequestOptions {
  method?: string;
  body?: unknown;
  query?: Record<string, QueryValue>;
  /** Sent as If-None-Match so an unchanged resource can answer 304. */
  ifNoneMatch?: string | null;
  /** Cancels the request when the owning query is unmounted or superseded. */
  signal?: AbortSignal;
}

/** isAbortError reports a cancelled request, which callers must not surface. */
export function isAbortError(error: unknown): boolean {
  return typeof error === "object" && error !== null && "name" in error &&
    (error as { name?: unknown }).name === "AbortError";
}

function abortReason(signal?: AbortSignal): unknown {
  if (signal?.reason !== undefined) return signal.reason;
  return new DOMException("Aborted", "AbortError");
}

function sleep(ms: number, signal?: AbortSignal): Promise<void> {
  if (signal?.aborted) return Promise.reject(abortReason(signal));
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => {
      signal?.removeEventListener("abort", onAbort);
      resolve();
    }, ms);
    function onAbort() {
      clearTimeout(timer);
      reject(abortReason(signal));
    }
    signal?.addEventListener("abort", onAbort, { once: true });
  });
}

/**
 * Fetches once, then waits and retries on 429 or 503 for idempotent requests.
 * A 429 for POST/PATCH is returned to the caller untouched: the write may
 * already have been applied, so repeating it is not safe. Every 429 is
 * reported so the UI can explain the wait.
 */
async function fetchWithRateLimitRetry(url: string, init: RequestInit, path: string): Promise<Response> {
  const method = (init.method ?? "GET").toUpperCase();
  let attempt = 0;
  for (;;) {
    const response = await fetch(url, init);
    // 503 is transient like 429; both may carry Retry-After.
    if (response.status !== 429 && response.status !== 503) return response;
    const retryAfter = response.headers.get("Retry-After");
    const delay = rateLimitDelayMs(retryAfter, attempt + 1);
    const canRetry = isIdempotentMethod(method) && attempt < MAX_RATE_LIMIT_RETRIES && delay <= MAX_AUTO_RETRY_WAIT_MS;
    if (response.status === 429) {
      notifyRateLimit({ path, method, attempt: attempt + 1, retryAfterMs: delay, retried: canRetry });
    }
    if (!canRetry) return response;
    attempt += 1;
    await sleep(delay, init.signal ?? undefined);
  }
}

function buildQuery(query?: Record<string, QueryValue>): string {
  if (!query) return "";
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(query)) {
    if (value === undefined || value === null || value === "") continue;
    if (Array.isArray(value)) {
      for (const item of value) {
        if (item !== "" && item !== undefined && item !== null) params.append(key, item);
      }
      continue;
    }
    params.append(key, String(value));
  }
  const encoded = params.toString();
  return encoded ? `?${encoded}` : "";
}

async function requestRaw<T>(
  path: string,
  options: RequestOptions = {},
): Promise<{ data: T; total: number | null; limit: number; offset: number; etag: string | null; notModified: boolean }> {
  const headers: Record<string, string> = { "Content-Type": "application/json" };
  const token = getToken();
  if (token) headers.Authorization = `Bearer ${token}`;
  if (activeWorkspaceId) headers[WORKSPACE_HEADER] = activeWorkspaceId;
  if (options.ifNoneMatch) headers["If-None-Match"] = options.ifNoneMatch;

  const response = await fetchWithRateLimitRetry(
    `${API_BASE}${path}${buildQuery(options.query)}`,
    {
      method: options.method ?? "GET",
      headers,
      body: options.body === undefined ? undefined : JSON.stringify(options.body),
      signal: options.signal,
    },
    path,
  );
  const etag = response.headers.get("ETag");

  if (response.status === 304) {
    return { data: undefined as T, total: null, limit: 0, offset: 0, etag, notModified: true };
  }

  let payload: Envelope<T> | null = null;
  try {
    payload = (await response.json()) as Envelope<T>;
  } catch {
    payload = null;
  }

  if (!response.ok) {
    throw toApiError(response.status, payload);
  }

  if (payload !== null && payload.data !== undefined) {
    return {
      data: payload.data as T,
      total: payload.meta?.total ?? null,
      limit: payload.meta?.limit ?? 0,
      offset: payload.meta?.offset ?? 0,
      etag,
      notModified: false,
    };
  }
  return { data: payload as unknown as T, total: null, limit: 0, offset: 0, etag, notModified: false };
}

async function request<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const { data } = await requestRaw<T>(path, options);
  return data;
}

/** One call to an endpoint without a typed wrapper; returns its unwrapped data. */
export async function call<T>(method: "GET" | "POST" | "PUT" | "PATCH" | "DELETE", path: string, body?: unknown): Promise<T> {
  return request<T>(path, { method, body });
}

// Raw transport used by the `api` helper below: returns the parsed response
// body as-is (callers unwrap the {data, meta} envelope themselves).
async function requestEnvelope(path: string, options: RequestOptions = {}): Promise<unknown> {
  const headers: Record<string, string> = { "Content-Type": "application/json" };
  const token = getToken();
  if (token) headers.Authorization = `Bearer ${token}`;
  if (activeWorkspaceId) headers[WORKSPACE_HEADER] = activeWorkspaceId;

  const response = await fetchWithRateLimitRetry(
    `${API_BASE}${path}`,
    {
      method: options.method ?? "GET",
      headers,
      body: options.body === undefined ? undefined : JSON.stringify(options.body),
      signal: options.signal,
    },
    path,
  );

  let payload: unknown = null;
  try {
    payload = await response.json();
  } catch {
    payload = null;
  }
  if (!response.ok) {
    throw toApiError(response.status, payload);
  }
  return payload;
}

// Low-level escape hatch for endpoints without a dedicated typed wrapper.
export const api = {
  get: (path: string) => requestEnvelope(path),
  post: (path: string, body?: unknown) => requestEnvelope(path, { method: "POST", body }),
  put: (path: string, body?: unknown) => requestEnvelope(path, { method: "PUT", body }),
  patch: (path: string, body?: unknown) => requestEnvelope(path, { method: "PATCH", body }),
  del: (path: string) => requestEnvelope(path, { method: "DELETE" }),
};

async function list<T>(path: string, options: RequestOptions = {}): Promise<Page<T>> {
  const { data, total, limit, offset } = await requestRaw<unknown>(path, options);
  const items = Array.isArray(data) ? (data as T[]) : [];
  return Object.assign(items, {
    total: total ?? items.length,
    limit,
    offset,
    items: items as T[],
  });
}

async function cursorList<T>(path: string, options: RequestOptions = {}): Promise<CursorPage<T>> {
  const payload = (await requestEnvelope(path, options)) as Envelope<unknown> | null;
  const data = payload?.data;
  const meta = (payload?.meta ?? {}) as Record<string, unknown>;
  const items = Array.isArray(data) ? (data as T[]) : [];
  return {
    items,
    nextCursor: typeof meta.next_cursor === "string" && meta.next_cursor ? meta.next_cursor : null,
    hasMore: meta.has_more === true,
    limit: typeof meta.limit === "number" ? meta.limit : items.length,
  };
}

// ---------------------------------------------------------------------------
// Resource types
// ---------------------------------------------------------------------------

export interface Workspace {
  id: string;
  tenant_id: string;
  name: string;
  slug: string;
  description?: string;
  status: string;
  created_at: string;
  updated_at: string;
}

export interface Task {
  id: string;
  tenant_id: string;
  workspace_id: string;
  number: number;
  type_key: string;
  title: string;
  description?: string;
  workflow_key: string;
  workflow_version?: number;
  state_key: string;
  priority?: string;
  assignee_ids?: string[];
  /** Assignees who cannot read the card; only while the tenant limits reading. */
  assignees_without_access?: string[];
  reporter_id?: string;
  creator_id?: string;
  board_id?: string | null;
  node_id?: string | null;
  parent_id?: string | null;
  start_date?: string | null;
  due_date?: string | null;
  estimate_minutes?: number | null;
  actual_minutes?: number | null;
  attributes?: Record<string, unknown>;
  tags?: string[];
  component_ids?: string[];
  affects_version_ids?: string[];
  fix_version_ids?: string[];
  version: number;
  created_at: string;
  updated_at: string;
  archived_at?: string | null;
  cancelled_at?: string | null;
  cancelled_by?: string;
  cancel_reason?: string;
  cancelled_from_state?: string;
  /** Intake decision: pending cards live in the triage inbox, not on boards. */
  triage_state?: string;
  triaged_at?: string | null;
  triaged_by?: string;
  triage_note?: string;
  duplicate_of_task_id?: string | null;
  /** Why the card closed on a terminal transition (completed/duplicate/wont_do/cancelled). */
  resolution?: string;
  resolved_at?: string | null;
  milestone_id?: string | null;
  /** An unfinished blocker still points at this task. */
  blocked?: boolean;
  /** Aggregate review counts, present on the single-task payload. */
  reviews?: ReviewSummary;
  /** Handoff notes, present on the single-task payload. */
  handoffs?: TaskHandoff[];
}

export interface Column {
  key: string;
  label: string;
  state_keys: string[];
  position?: number;
  wip_limit?: number | null;
  color?: string;
  description?: string;
  collapsed_by_default?: boolean;
}

export interface Card {
  id: string;
  number: number;
  title: string;
  type_key: string;
  state_key: string;
  priority?: string;
  assignee_ids?: string[];
  agent_id?: string;
  tags?: string[];
  due_date?: string | null;
  fields?: Record<string, unknown>;
  position?: number;
  version: number;
  state_entered_at?: string | null;
  cancelled_at?: string | null;
  cancel_reason?: string;
  blocked?: boolean;
  milestone_id?: string | null;
  component_ids?: string[];
  affects_version_ids?: string[];
  fix_version_ids?: string[];
}

/** A directed typed link between two tasks (blocks, depends_on, ...). */
export interface TaskRelationship {
  id: string;
  tenant_id: string;
  from_task_id: string;
  to_task_id: string;
  /** The other card may not be read, so its id is empty. */
  hidden?: boolean;
  type_key: string;
  created_by: string;
  created_at: string;
}

export interface CreateTaskRelationshipInput {
  to_task_id: string;
  type_key: string;
}

export interface BoardDefinition {
  id: string;
  /** Raised by every update; send it back as expected_version. */
  version?: number;
  tenant_id: string;
  workspace_id: string;
  key: string;
  name: string;
  description?: string;
  icon?: string;
  color?: string;
  type_key?: string;
  workflow_key: string;
  task_types?: string[];
  owner_node_id?: string | null;
  owner_identity_id?: string | null;
  columns: Column[];
  swimlanes?: { mode?: string; field_key?: string };
  wip?: { board_level?: boolean; behavior?: string; notify?: boolean };
  default_view?: string;
  allowed_views?: string[];
  card_fields?: string[];
  archived_at?: string | null;
}

export interface ColumnWithCards {
  column: Column;
  cards: Card[];
  /** All cards in the column, including any a truncated snapshot left out. */
  card_count?: number;
  wip_usage: number;
  wip_limit: number | null;
  over_limit: boolean;
}

export interface TaskDependency {
  from_task_id: string;
  to_task_id: string;
  type_key: string;
}

export interface BoardSnapshot {
  definition: BoardDefinition;
  columns: ColumnWithCards[];
  /** The board has more cards than `limit`; only the newest are in `columns`. */
  truncated?: boolean;
  limit?: number;
  dependencies?: TaskDependency[];
  links?: TaskDependency[];
  total: number;
  /** Cards awaiting triage, which are in no column. Absent when there are none. */
  hidden_pending_triage?: number;
}

export interface Cycle {
  id: string;
  tenant_id: string;
  board_id: string;
  name: string;
  goal?: string;
  starts_at: string;
  ends_at: string;
  status: string;
  created_by?: string;
  created_at: string;
  updated_at: string;
}

export interface CycleTask {
  id: string;
  number: number;
  title: string;
  state_key: string;
  workflow_key: string;
  workflow_version: number;
  updated_at: string;
}

export interface BurndownPoint {
  date: string;
  remaining: number;
  completed: number;
  ideal: number;
}

export interface CycleBurndown {
  cycle_id: string;
  committed: number;
  completed: number;
  points: BurndownPoint[];
}

export interface VelocityEntry {
  cycle_id: string;
  name: string;
  committed: number;
  completed: number;
  velocity: number;
}

export interface BoardVelocity {
  board_id: string;
  average: number;
  cycles: VelocityEntry[];
}

export interface CreateCycleInput {
  name: string;
  goal?: string;
  starts_at?: string;
  ends_at?: string;
}

export interface RollForwardResult {
  from_cycle_id: string;
  to_cycle_id: string;
  moved: number;
}

export interface WorkflowState {
  key: string;
  label: string;
  description?: string;
  color?: string;
  category: string;
  is_initial?: boolean;
  is_terminal?: boolean;
  sort_order?: number;
}

export interface PostTransitionAction {
  type: string;
  assignee_ids?: string[];
  fields?: Record<string, unknown>;
  tags?: string[];
  body?: string;
  recipients?: string[];
  title?: string;
  to_task_id?: string;
  link_type?: string;
}

export interface WorkflowTransition {
  key: string;
  from: string;
  to: string;
  label: string;
  description?: string;
  required_permissions?: string[];
  required_fields?: string[];
  /** The target state is terminal, so a resolution can be recorded. */
  to_terminal?: boolean;
  require_resolution?: boolean;
  require_duplicate_of?: boolean;
  /** Ordered actions the backend runs atomically after the transition. */
  automatic_actions?: PostTransitionAction[];
}

export interface WorkflowDefinition {
  id: string;
  tenant_id: string;
  key: string;
  version: number;
  document: {
    name: string;
    description?: string;
    initial_state: string;
    states: WorkflowState[];
    transitions: WorkflowTransition[];
  };
}

export interface NodeType {
  id: string;
  tenant_id: string;
  schema_id: string;
  key: string;
  label_singular: string;
  label_plural: string;
  description?: string;
  icon?: string;
  color?: string;
  is_container?: boolean;
  is_board?: boolean;
  sort_order?: number;
  active?: boolean;
}

export interface HierarchyNode {
  id: string;
  tenant_id: string;
  workspace_id: string;
  schema_id: string;
  node_type_key: string;
  parent_id?: string | null;
  name: string;
  description?: string;
  metadata?: Record<string, unknown>;
  path: string;
  /** An ancestor that may not be read: only its id is known. */
  hidden?: boolean;
  /** Names of the nodes above it, root first; in search results only. */
  path_names?: string[];
  depth: number;
  position: number;
  created_at: string;
  updated_at: string;
  archived_at?: string | null;
}

export interface ConfigDefinition {
  id: string;
  tenant_id: string;
  workspace_id?: string | null;
  domain: string;
  key: string;
  name: string;
  description?: string;
  parent_id?: string | null;
  parent_version?: number | null;
  scope_type?: string;
  scope_id?: string | null;
  latest_version?: number;
  status: string;
  created_by?: string;
  created_at: string;
  updated_at: string;
}

export interface ConfigVersion {
  id: string;
  definition_id: string;
  tenant_id: string;
  version: number;
  status: string;
  document: unknown;
  change_summary?: string;
  created_by?: string;
  created_at: string;
  published_by?: string | null;
  published_at?: string | null;
}

export interface Identity {
  id: string;
  tenant_id: string;
  type: string;
  username?: string;
  display_name: string;
  email?: string;
  avatar_url?: string;
  description?: string;
  status: string;
  created_at: string;
  updated_at: string;
}

export interface Membership {
  id: string;
  tenant_id: string;
  workspace_id?: string | null;
  identity_id: string;
  resource_type: string;
  resource_id?: string | null;
  role_keys: string[];
  created_at: string;
  /** What the scope is called, in lists; absent for the tenant and when it no longer exists. */
  resource?: { name: string; path: string[]; archived: boolean };
}

export interface AgentProfile {
  id: string;
  tenant_id: string;
  provider?: string;
  model?: string;
  runtime?: string;
  capabilities?: string[];
  supported_tools?: string[];
  endpoint?: string;
  status: string;
  max_concurrent_tasks?: number;
  max_concurrent_executions?: number;
  max_active_delegations?: number;
  active_tasks?: number;
}

/** Agent presence status as reported by a heartbeat. */
export type AgentStatus = "available" | "busy" | "disabled" | "offline";

/** Last-seen heartbeat of one agent identity (GET /agent/presence). */
export interface AgentPresence {
  agent_id: string;
  tenant_id: string;
  agent_name?: string;
  username?: string;
  status: AgentStatus | string;
  active_task_count: number;
  task_ids: string[];
  metadata?: unknown;
  last_seen_at: string;
  updated_at: string;
}

/** One source of a merged board activity entry. */
export type BoardActivityKind = "task_event" | "comment" | "transition" | "presence";

/** One item of the board activity feed (GET /boards/{id}/activity). */
export interface BoardActivityEntry {
  id: string;
  kind: BoardActivityKind | string;
  action: string;
  task_id?: string;
  task_title?: string;
  actor_id?: string;
  actor_type?: string;
  actor_name?: string;
  summary?: string;
  payload?: unknown;
  occurred_at: string;
}

export interface AgentExecution {
  id: string;
  tenant_id: string;
  agent_id: string;
  task_id: string;
  parent_id?: string | null;
  status: string;
  input_refs?: string[];
  output_refs?: string[];
  error?: string;
  token_usage?: unknown;
  cost_info?: unknown;
  logs?: string[];
  started_at?: string | null;
  finished_at?: string | null;
  created_at: string;
  updated_at: string;
}

export interface EntityAttribute {
  key: string;
  label: string;
  type: string;
  required?: boolean;
  default_value?: unknown;
  options?: { value: string; label: string; color?: string }[];
  placeholder?: string;
  description?: string;
  section?: string;
}

export interface EntityTypeDefinition {
  id: string;
  tenant_id: string;
  workspace_id?: string | null;
  key: string;
  name: string;
  description?: string;
  icon?: string;
  color?: string;
  is_hierarchy_bound?: boolean;
  bound_node_types?: string[];
  attributes?: EntityAttribute[];
}

export interface EntityRecord {
  id: string;
  tenant_id: string;
  workspace_id: string;
  type_key: string;
  hierarchy_node_id?: string | null;
  title: string;
  status?: string;
  attributes?: Record<string, unknown>;
}

export interface Tag {
  id: string;
  tenant_id: string;
  workspace_id?: string | null;
  key: string;
  name: string;
  description?: string;
  color?: string;
  icon?: string;
  category_key?: string;
}

export interface AuditEvent {
  id: string;
  tenant_id: string;
  workspace_id?: string | null;
  actor_type: string;
  actor_id: string;
  action: string;
  resource_type: string;
  resource_id: string;
  source?: string;
  ip?: string;
  at: string;
}

export interface AutomationCondition {
  type: string;
  field?: string;
  op?: string;
  value?: unknown;
  children?: AutomationCondition[];
}

export interface AutomationDef {
  id: string;
  tenant_id: string;
  workspace_id?: string | null;
  key: string;
  name: string;
  description?: string;
  enabled: boolean;
  trigger: { type: string; config?: Record<string, unknown> };
  conditions?: AutomationCondition[];
  actions: { type: string; config?: Record<string, unknown> }[];
  execution_policy?: { max_runs_per_hour?: number; debounce?: number; stop_on_action_error?: boolean };
  created_by?: string;
  /** Raised by every update; send it back as expected_version. */
  version?: number;
  /** Why the rule cannot run; empty when it can. */
  problems?: string[];
}

export async function getAutomation(automationId: string): Promise<AutomationDef> {
  return request<AutomationDef>(`/automations/${automationId}`);
}

/** The triggers and actions the server can run, from GET /automations/catalog. */
export interface AutomationCatalog {
  triggers: { type: string; description: string; about_card: boolean }[];
  actions: {
    type: string;
    description: string;
    needs_card: boolean;
    /** Triggers that the action must not be used with. */
    not_with?: string[];
    config: { key: string; description: string; required: boolean; list?: boolean }[];
  }[];
}

export interface Notification {
  id: string;
  tenant_id: string;
  recipient_id: string;
  channel: string;
  type: string;
  title: string;
  body?: string;
  resource_type?: string;
  resource_id?: string;
  read: boolean;
  read_at?: string | null;
  created_at: string;
}

/** One per-identity delivery switch for a notification type on a channel. */
export interface NotificationPreference {
  event_type: string;
  channel: string;
  enabled: boolean;
  updated_at: string;
}

/** A mute (until null) or snooze (until timestamp) on one task/thread. */
export interface NotificationMute {
  id: string;
  tenant_id: string;
  owner_id: string;
  resource_type: string;
  resource_id: string;
  until?: string | null;
  created_at: string;
}

/** Aggregated inbox row for one task/thread resource. */
export interface InboxGroup {
  resource_type: string;
  resource_id: string;
  total: number;
  unread: number;
  latest_at: string;
}

export interface TaskType {
  id: string;
  tenant_id: string;
  workspace_id?: string | null;
  key: string;
  name: string;
  description?: string;
  icon?: string;
  color?: string;
  workflow_key: string;
  required_capabilities?: string[];
  allow_children?: boolean;
  attribute_schema?: EntityAttribute[];
  sort_order?: number;
  active?: boolean;
}

export interface TaskComment {
  id: string;
  tenant_id: string;
  task_id: string;
  parent_id?: string | null;
  author_id: string;
  author_type: string;
  body: string;
  internal?: boolean;
  mentions?: string[];
  resolved_at?: string | null;
  resolved_by?: string;
  resolution_note?: string;
  replies?: TaskComment[];
  reply_count?: number;
  /** Set when an automation rule wrote the comment. */
  automation?: { rule_key: string; rule_name: string };
  created_at: string;
  updated_at: string;
}

export interface TaskHistoryEntry {
  id?: string;
  seq?: number;
  tenant_id?: string;
  task_id?: string;
  workflow_key?: string;
  workflow_version?: number;
  transition_key?: string;
  from_state?: string | null;
  to_state?: string;
  actor_id?: string;
  actor_type?: string;
  note?: string;
  at: string;
}

/** One row of the task version timeline (GET /tasks/{id}/versions). */
export interface TaskVersionEntry {
  version: number;
  event_id: string;
  event_type: string;
  actor_id?: string;
  actor_type?: string;
  changed_fields: string[];
  occurred_at: string;
  payload?: Record<string, unknown>;
}

/** One field that differed when an update lost an optimistic-concurrency check. */
export interface FieldConflict {
  submitted: unknown;
  current: unknown;
}

/** Structured details carried by a 409 concurrency_conflict response. */
export interface VersionConflictDetails {
  expected_version?: number;
  current_version?: number;
  timestamp?: string;
  actor?: { id?: string; type?: string };
  field_diff?: Record<string, FieldConflict>;
  winning_event?: string;
  winning_fields?: string[];
}

/**
 * Extracts the structured conflict details from an API error, or null when the
 * error is not a version conflict or the server sent none.
 */
export function versionConflictDetails(error: unknown): VersionConflictDetails | null {
  if (!(error instanceof ApiError) || error.code !== "concurrency_conflict") return null;
  if (!error.details || typeof error.details !== "object") return null;
  return error.details as VersionConflictDetails;
}

/** Aggregate review state on a task payload and for workflow guards. */
export interface ReviewSummary {
  pending: number;
  approved: number;
  changes_requested: number;
  dismissed: number;
  total: number;
}

/**
 * A structured baton-pass note on a task (KOS-IMP-05): who hands off to whom,
 * what was decided, where the artifacts are and what is still open. The task
 * state at handoff time is captured so the receiving role can resume.
 */
export interface TaskHandoff {
  id: string;
  tenant_id?: string;
  task_id?: string;
  from_identity_id?: string;
  from_role?: string;
  to_identity_id?: string;
  to_role?: string;
  summary: string;
  decisions?: string[];
  artifact_links?: string[];
  open_questions?: string[];
  task_state?: string;
  /** `manual` for a person/agent note, `delegation` for an agent delegation. */
  source?: string;
  created_by?: string;
  created_at: string;
}

/** Input for `POST /tasks/{id}/handoffs`; the summary is required. */
export interface CreateHandoffInput {
  from_identity_id?: string;
  from_role?: string;
  to_identity_id?: string;
  to_role?: string;
  summary: string;
  decisions?: string[];
  artifact_links?: string[];
  open_questions?: string[];
}

export interface TaskAttachment {
  id: string;
  tenant_id: string;
  task_id: string;
  file_name: string;
  content_type: string;
  size_bytes: number;
  checksum: string;
  uploaded_by: string;
  created_at: string;
}

export type ReviewVerdict = "approve" | "request_changes";

/** One reviewer's request/verdict on a task (`/tasks/{id}/reviews`). */
export interface ReviewRequestRecord {
  id: string;
  tenant_id: string;
  task_id: string;
  requested_by?: string;
  reviewer_id: string;
  reviewer_type?: string;
  status: string;
  verdict?: ReviewVerdict | string;
  summary?: string;
  note?: string;
  requested_at: string;
  decided_at?: string | null;
}

/** A pending request addressed to the caller (`/review-queue`). */
export interface ReviewQueueItem extends ReviewRequestRecord {
  task_title: string;
  task_type_key: string;
  task_state_key: string;
  task_priority?: string;
  board_id?: string | null;
}

export interface SearchHit {
  type: string;
  id: string;
  title: string;
  subtitle?: string;
  url?: string;
}

export interface SearchResult {
  query: string;
  tasks: SearchHit[];
  hierarchy_nodes: SearchHit[];
  boards: SearchHit[];
  entities: SearchHit[];
}

// ---------------------------------------------------------------------------
// Endpoints
// ---------------------------------------------------------------------------

export interface LoginResponse {
  token: string;
  identity: SessionIdentity;
}

export async function login(tenantSlug: string, username: string, password: string): Promise<LoginResponse> {
  return request<LoginResponse>("/auth/login", {
    method: "POST",
    body: { tenant_slug: tenantSlug, username, password },
  });
}

export interface MeResponse {
  identity: Identity;
  memberships: Membership[];
}

export async function getMe(signal?: AbortSignal): Promise<MeResponse> {
  return request<MeResponse>("/me", { signal });
}

export interface TenantSettings {
  id: string;
  config?: { locale?: string };
}

/** The caller's own tenant; every authenticated member may read it. */
export async function getTenant(tenantId: string): Promise<TenantSettings> {
  return request<TenantSettings>(`/tenants/${tenantId}`);
}

/** What limited reading hides, or would hide, from one person or agent. */
export interface ReadingLoss {
  identity_id: string;
  name: string;
  type: string;
  cards: number;
  boards: number;
  nodes: number;
  /** Hidden cards that are assigned to them. */
  assigned_cards: number;
  sees_nothing: boolean;
}

export interface ReadingSetting {
  limit_reading: boolean;
  preview: {
    cards: number;
    boards: number;
    nodes: number;
    people: number;
    sees_all: number;
    affected: ReadingLoss[];
  };
}

/** Needs a tenant-wide `configure` role, like the change. */
export async function getReading(tenantId: string, signal?: AbortSignal): Promise<ReadingSetting> {
  return request<ReadingSetting>(`/tenants/${tenantId}/reading`, { signal });
}

export async function setReading(tenantId: string, limitReading: boolean): Promise<void> {
  await request(`/tenants/${tenantId}/reading`, { method: "PUT", body: { limit_reading: limitReading } });
}

/** Parts of events that the worker could not handle, by step and event type. */
export interface StepFailures {
  step: string;
  event_type: string;
  given_up: number;
  retrying: number;
  last_error: string;
  first_at: string;
  last_at: string;
}

export interface FailedSteps {
  failures: StepFailures[];
  /** Tables and columns that the database lacks. */
  missing_schema: string[];
}

/** Needs a tenant-wide `configure` role, like the changes. */
export async function getFailedSteps(signal?: AbortSignal): Promise<FailedSteps> {
  return request<FailedSteps>("/failed-steps", { signal });
}

export async function changeFailedSteps(
  action: "retry" | "dismiss",
  { step, event_type }: Pick<StepFailures, "step" | "event_type">,
): Promise<{ count: number }> {
  return request<{ count: number }>(`/failed-steps/${action}`, { method: "POST", body: { step, event_type } });
}

export async function listWorkspaces(): Promise<Page<Workspace>> {
  return list<Workspace>("/workspaces");
}

/** Up to `limit` workspaces, for pickers. */
export async function listWorkspacesUpTo(limit: number, signal?: AbortSignal): Promise<Page<Workspace>> {
  return list<Workspace>("/workspaces", { query: { limit }, signal });
}

export async function getWorkspace(workspaceId: string, signal?: AbortSignal): Promise<Workspace> {
  return request<Workspace>(`/workspaces/${workspaceId}`, { signal });
}

export async function listBoards(workspaceId?: string, signal?: AbortSignal): Promise<Page<BoardDefinition>> {
  return list<BoardDefinition>("/boards", { query: { workspace_id: workspaceId }, signal });
}

/** Boards in any workspace whose name contains `q`. */
export async function searchBoards(q: string, limit: number, signal?: AbortSignal): Promise<Page<BoardDefinition>> {
  return list<BoardDefinition>("/boards", { query: { q: q || undefined, limit }, signal });
}

/** Card filters of the board snapshot; a list matches any of its values. */
export interface BoardCardFilterParams {
  q?: string;
  type?: string[];
  priority?: string[];
  assignee?: string[];
  unassigned?: boolean;
  tag?: string[];
  milestone?: string[];
  component_id?: string[];
  fix_version_id?: string[];
  cancelled?: boolean;
}

/** With `filters`, columns and counts describe the matching cards of the whole board. */
export async function getBoardSnapshot(
  boardId: string,
  signal?: AbortSignal,
  filters?: BoardCardFilterParams,
): Promise<BoardSnapshot> {
  // Cancelled cards are kept in the snapshot (even when cancellation archived
  // them) so the board's cancelled filter can select them.
  return request<BoardSnapshot>(`/boards/${boardId}/snapshot`, {
    query: { ...filters, include_cancelled: true },
    signal,
  });
}

/** Portable board configuration returned by GET /boards/{id}/export. */
export interface BoardExportDocument {
  format: string;
  format_version?: number;
  exported_at?: string;
  board: {
    key: string;
    name: string;
    description?: string;
    icon?: string;
    color?: string;
    type_key?: string;
    workflow_key: string;
    task_types?: string[];
    owner_node_id?: string | null;
    columns: Column[];
    swimlanes?: { mode?: string; field_key?: string; sort_order?: string };
    filters?: unknown;
    wip?: { board_level?: number | null; behavior?: string; notify?: boolean };
    default_view?: string;
    allowed_views?: string[];
    card_fields?: string[];
  };
  saved_views?: Array<{
    name: string;
    view_type?: string;
    config?: Record<string, unknown>;
    sharing?: string;
    shared_with?: string[];
  }>;
}

export type BoardImportConflict = "rename" | "replace" | "skip";

export interface BoardImportInput {
  workspace_id: string;
  conflict: BoardImportConflict;
  dry_run?: boolean;
  document: BoardExportDocument;
}

export interface BoardImportAction {
  item: "board" | "saved_view" | string;
  name: string;
  target: string;
  action: "create" | "replace" | "rename" | "skip" | string;
  conflict: boolean;
  reason?: string;
}

export interface BoardImportVersion {
  format: string;
  format_version: number;
  version: number;
  current_version: number;
  status: "current" | "older" | "newer" | "incompatible" | string;
  compatible: boolean;
  upgraded?: boolean;
  warnings?: string[];
}

export interface BoardImportResult {
  dry_run: boolean;
  version?: BoardImportVersion;
  board_id?: string;
  actions: BoardImportAction[];
  created: number;
  replaced: number;
  renamed: number;
  skipped: number;
}

export async function exportBoardConfig(boardId: string): Promise<BoardExportDocument> {
  return request<BoardExportDocument>(`/boards/${boardId}/export`);
}

/** Dry-run (validate + diff) or apply an exported board configuration. */
export async function importBoardConfig(input: BoardImportInput): Promise<BoardImportResult> {
  return request<BoardImportResult>("/boards/import", { method: "POST", body: input });
}

export async function listCycles(boardId: string): Promise<Cycle[]> {
  return request<Cycle[]>(`/boards/${boardId}/cycles`);
}

export async function createCycle(boardId: string, input: CreateCycleInput): Promise<Cycle> {
  return request<Cycle>(`/boards/${boardId}/cycles`, { method: "POST", body: input });
}

export async function updateCycle(
  cycleId: string,
  input: Partial<CreateCycleInput> & { status?: string },
): Promise<Cycle> {
  return request<Cycle>(`/cycles/${cycleId}`, { method: "PUT", body: input });
}

export async function deleteCycle(cycleId: string): Promise<void> {
  await request<{ deleted: boolean }>(`/cycles/${cycleId}`, { method: "DELETE" });
}

export async function listCycleTasks(cycleId: string): Promise<CycleTask[]> {
  return request<CycleTask[]>(`/cycles/${cycleId}/tasks`);
}

export async function assignTaskToCycle(cycleId: string, taskId: string): Promise<void> {
  await request<{ assigned: boolean }>(`/cycles/${cycleId}/tasks`, {
    method: "POST",
    body: { task_id: taskId },
  });
}

export async function unassignTaskFromCycle(cycleId: string, taskId: string): Promise<void> {
  await request<{ unassigned: boolean }>(`/cycles/${cycleId}/tasks/${taskId}`, { method: "DELETE" });
}

export async function rollForwardCycle(cycleId: string, targetCycleId?: string): Promise<RollForwardResult> {
  return request<RollForwardResult>(`/cycles/${cycleId}/roll-forward`, {
    method: "POST",
    body: targetCycleId ? { target_cycle_id: targetCycleId } : {},
  });
}

export async function getCycleBurndown(cycleId: string): Promise<CycleBurndown> {
  return request<CycleBurndown>(`/cycles/${cycleId}/burndown`);
}

export async function getBoardVelocity(boardId: string): Promise<BoardVelocity> {
  return request<BoardVelocity>(`/boards/${boardId}/velocity`);
}

export interface ConditionalSnapshot {
  /** The snapshot, or null when the server answered 304 Not Modified. */
  snapshot: BoardSnapshot | null;
  /** ETag to send back on the next request, when the server provided one. */
  etag: string | null;
  notModified: boolean;
}

/** Fetches a board snapshot, sending `etag` as If-None-Match when known. */
export async function getBoardSnapshotConditional(
  boardId: string,
  etag?: string | null,
  signal?: AbortSignal,
): Promise<ConditionalSnapshot> {
  const result = await requestRaw<BoardSnapshot>(`/boards/${boardId}/snapshot`, {
    query: { include_cancelled: true },
    ifNoneMatch: etag,
    signal,
  });
  return {
    snapshot: result.notModified ? null : result.data,
    etag: result.etag,
    notModified: result.notModified,
  };
}

export type TaskListParams = {
  workspace_id?: string;
  board_id?: string;
  node_id?: string;
  type?: string[];
  state?: string[];
  priority?: string[];
  assignee?: string[];
  tag?: string[];
  q?: string;
  /** Quick lookup for a picker: number, title and the other text a card shows. */
  find?: string;
  unassigned?: boolean;
  cancelled?: boolean;
  include_cancelled_archived?: boolean;
  blocked?: boolean;
  component_id?: string;
  affects_version_id?: string;
  fix_version_id?: string;
  triage_state?: string[];
  resolution?: string[];
  duplicate_of?: string;
  milestone?: string[];
  due_before?: string;
  due_after?: string;
  voted_by?: string;
  min_votes?: number;
  sort?: "number" | "created_at" | "priority" | "votes";
  order?: "asc" | "desc";
  limit?: number;
  offset?: number;
}

export async function listTasks(params: TaskListParams = {}, signal?: AbortSignal): Promise<Page<Task>> {
  return list<Task>("/tasks", { query: params, signal });
}

// ------------------------------------------------------------ milestones

export interface Milestone {
  id: string;
  tenant_id: string;
  workspace_id: string;
  name: string;
  version?: string;
  description?: string;
  due_date?: string | null;
  closed_at?: string | null;
  created_by?: string;
  created_at: string;
  updated_at: string;
  total: number;
  open: number;
  closed: number;
  overdue: boolean;
}

export interface ReleaseNotes {
  milestone: Milestone;
  closed: Task[];
  open: Task[];
}

export interface MilestoneInput {
  workspace_id?: string;
  name: string;
  version?: string;
  description?: string;
  due_date?: string | null;
  closed?: boolean;
}

export async function listMilestones(workspaceId: string, signal?: AbortSignal): Promise<Milestone[]> {
  return request<Milestone[]>("/milestones", { query: { workspace_id: workspaceId }, signal });
}

export async function getMilestone(milestoneId: string, signal?: AbortSignal): Promise<Milestone> {
  return request<Milestone>(`/milestones/${milestoneId}`, { signal });
}

export async function createMilestone(input: MilestoneInput): Promise<Milestone> {
  return request<Milestone>("/milestones", { method: "POST", body: input });
}

export async function updateMilestone(milestoneId: string, input: MilestoneInput): Promise<Milestone> {
  return request<Milestone>(`/milestones/${milestoneId}`, { method: "PUT", body: input });
}

export async function deleteMilestone(milestoneId: string): Promise<void> {
  await request<void>(`/milestones/${milestoneId}`, { method: "DELETE" });
}

export async function assignTaskMilestone(milestoneId: string, taskId: string): Promise<Task> {
  return request<Task>(`/milestones/${milestoneId}/tasks/${taskId}`, { method: "PUT" });
}

export async function unassignTaskMilestone(milestoneId: string, taskId: string): Promise<Task> {
  return request<Task>(`/milestones/${milestoneId}/tasks/${taskId}`, { method: "DELETE" });
}

export async function getMilestoneReleaseNotes(milestoneId: string, signal?: AbortSignal): Promise<ReleaseNotes> {
  return request<ReleaseNotes>(`/milestones/${milestoneId}/release-notes`, { signal });
}

export interface SavedSearch {
  id: string;
  tenant_id: string;
  owner_id: string;
  name: string;
  query: string;
  shared: boolean;
  created_at: string;
  updated_at: string;
}

export interface SavedSearchInput {
  name?: string;
  query?: string;
  shared?: boolean;
}

export async function listSavedSearches(signal?: AbortSignal): Promise<Page<SavedSearch>> {
  return list<SavedSearch>("/saved-searches", { signal });
}

export async function createSavedSearch(input: SavedSearchInput): Promise<SavedSearch> {
  return request<SavedSearch>("/saved-searches", { method: "POST", body: input });
}

export async function updateSavedSearch(id: string, input: SavedSearchInput): Promise<SavedSearch> {
  return request<SavedSearch>(`/saved-searches/${id}`, { method: "PUT", body: input });
}

export async function deleteSavedSearch(id: string): Promise<void> {
  await request<{ deleted: boolean }>(`/saved-searches/${id}`, { method: "DELETE" });
}

/** Relationships touching a task, in both directions. */
export async function listTaskRelationships(taskId: string, signal?: AbortSignal): Promise<TaskRelationship[]> {
  return request<TaskRelationship[]>(`/tasks/${taskId}/relationships`, { signal });
}

/** Adds a relationship whose source is the task in the path. */
export async function createTaskRelationship(
  taskId: string,
  input: CreateTaskRelationshipInput,
  signal?: AbortSignal,
): Promise<TaskRelationship> {
  return request<TaskRelationship>(`/tasks/${taskId}/relationships`, { method: "POST", body: input, signal });
}

export async function deleteTaskRelationship(relationshipId: string): Promise<void> {
  await request<{ deleted: boolean }>(`/task-relationships/${relationshipId}`, { method: "DELETE" });
}

export interface CardTemplate {
  id: string;
  tenant_id: string;
  workspace_id: string;
  board_id?: string | null;
  name: string;
  description?: string;
  type_key: string;
  priority?: string;
  required_fields?: string[];
  checklist?: string[];
  default_labels?: string[];
  default_assignee_ids?: string[];
  attributes?: Record<string, unknown>;
  active: boolean;
  created_by: string;
  created_at: string;
  updated_at: string;
}

export async function listCardTemplates(workspaceId: string, signal?: AbortSignal): Promise<CardTemplate[]> {
  return request<CardTemplate[]>("/card-templates", { query: { workspace_id: workspaceId }, signal });
}

export interface CreateTaskInput {
  workspace_id: string;
  template_id?: string;
  type_key: string;
  title: string;
  description?: string;
  priority?: string;
  assignee_ids?: string[];
  node_id?: string;
  board_id?: string;
  attributes?: Record<string, unknown>;
  due_date?: string;
}

export async function createTask(input: CreateTaskInput): Promise<Task> {
  return request<Task>("/tasks", { method: "POST", body: input });
}

export async function getTask(taskId: string, signal?: AbortSignal): Promise<Task> {
  return request<Task>(`/tasks/${taskId}`, { signal });
}

export interface TaskEngagement {
  watching: boolean;
  voted: boolean;
  watcher_ids: string[];
  vote_count: number;
}

export async function getTaskEngagement(taskId: string, signal?: AbortSignal): Promise<TaskEngagement> {
  return request<TaskEngagement>(`/tasks/${taskId}/engagement`, { signal });
}

export async function watchTask(taskId: string): Promise<TaskEngagement> {
  return request<TaskEngagement>(`/tasks/${taskId}/watch`, { method: "POST" });
}

export async function unwatchTask(taskId: string): Promise<TaskEngagement> {
  return request<TaskEngagement>(`/tasks/${taskId}/watch`, { method: "DELETE" });
}

export async function voteTask(taskId: string): Promise<TaskEngagement> {
  return request<TaskEngagement>(`/tasks/${taskId}/vote`, { method: "POST" });
}

export async function unvoteTask(taskId: string): Promise<TaskEngagement> {
  return request<TaskEngagement>(`/tasks/${taskId}/vote`, { method: "DELETE" });
}

export interface Worklog {
  id: string;
  tenant_id: string;
  task_id: string;
  author_id: string;
  work_date: string;
  minutes: number;
  note?: string;
}

export interface Component {
  id: string;
  tenant_id: string;
  workspace_id: string;
  key: string;
  name: string;
  owner_id?: string;
  created_at: string;
  updated_at: string;
}

export interface WorklogDay {
  date: string;
  minutes: number;
}

export interface WorklogSummary {
  estimate_minutes: number;
  spent_minutes: number;
  remaining_minutes: number;
  by_day: WorklogDay[];
}

export interface WorklogPage {
  items: Worklog[];
  summary: WorklogSummary;
}

export interface WorklogInput {
  work_date: string;
  minutes: number;
  note?: string;
}

export interface WorklogParams {
  from?: string;
  to?: string;
  author_id?: string;
}

export interface WorklogBucket {
  id: string;
  label: string;
  minutes: number;
}

export interface WorklogRollup {
  total_minutes: number;
  by_board: WorklogBucket[];
  by_parent: WorklogBucket[];
}

export async function listWorklogs(
  taskId: string,
  params: WorklogParams = {},
  signal?: AbortSignal,
): Promise<WorklogPage> {
  return request<WorklogPage>(`/tasks/${taskId}/worklogs`, {
    query: { from: params.from, to: params.to, author_id: params.author_id },
    signal,
  });
}

export async function createWorklog(taskId: string, input: WorklogInput): Promise<Worklog> {
  return request<Worklog>(`/tasks/${taskId}/worklogs`, { method: "POST", body: input });
}

export async function updateWorklog(taskId: string, worklogId: string, input: WorklogInput): Promise<Worklog> {
  return request<Worklog>(`/tasks/${taskId}/worklogs/${worklogId}`, { method: "PUT", body: input });
}

export async function deleteWorklog(taskId: string, worklogId: string): Promise<void> {
  await request<unknown>(`/tasks/${taskId}/worklogs/${worklogId}`, { method: "DELETE" });
}

export async function getWorklogRollup(
  params: { workspace_id?: string; board_id?: string; from?: string; to?: string } = {},
  signal?: AbortSignal,
): Promise<WorklogRollup> {
  return request<WorklogRollup>("/worklogs/rollup", { query: params, signal });
}

export interface ReleaseVersion {
  id: string;
  tenant_id: string;
  workspace_id: string;
  name: string;
  released: boolean;
  release_date?: string | null;
  created_at: string;
  updated_at: string;
}

export interface Classification {
  component_ids: string[];
  affects_version_ids: string[];
  fix_version_ids: string[];
}

export async function listComponents(workspaceId: string, signal?: AbortSignal): Promise<Component[]> {
  return request<Component[]>("/components", { query: { workspace_id: workspaceId }, signal });
}

export async function createComponent(input: Partial<Component> & { workspace_id: string; key: string; name: string }): Promise<Component> {
  return request<Component>("/components", { method: "POST", body: input });
}

export async function updateComponent(id: string, input: Partial<Component>): Promise<Component> {
  return request<Component>(`/components/${id}`, { method: "PUT", body: input });
}

export async function deleteComponent(id: string): Promise<void> {
  await request<unknown>(`/components/${id}`, { method: "DELETE" });
}

export async function listReleaseVersions(workspaceId: string, signal?: AbortSignal): Promise<ReleaseVersion[]> {
  return request<ReleaseVersion[]>("/versions", { query: { workspace_id: workspaceId }, signal });
}

export async function createReleaseVersion(input: Partial<ReleaseVersion> & { workspace_id: string; name: string }): Promise<ReleaseVersion> {
  return request<ReleaseVersion>("/versions", { method: "POST", body: input });
}

export async function updateReleaseVersion(id: string, input: Partial<ReleaseVersion>): Promise<ReleaseVersion> {
  return request<ReleaseVersion>(`/versions/${id}`, { method: "PUT", body: input });
}

export async function deleteReleaseVersion(id: string): Promise<void> {
  await request<unknown>(`/versions/${id}`, { method: "DELETE" });
}

export async function setTaskClassification(taskId: string, input: Classification): Promise<Task> {
  return request<Task>(`/tasks/${taskId}/classification`, { method: "PUT", body: input });
}

export interface UpdateTaskInput {
  title?: string;
  description?: string;
  priority?: string;
  assignee_ids?: string[];
  due_date?: string;
  clear_due_date?: boolean;
  estimate_minutes?: number;
  actual_minutes?: number;
  attributes?: Record<string, unknown>;
  board_id?: string;
  tags?: string[];
}

export async function updateTask(taskId: string, input: UpdateTaskInput, expectedVersion: number): Promise<Task> {
  return request<Task>(`/tasks/${taskId}`, {
    method: "PUT",
    body: { ...input, expected_version: expectedVersion },
  });
}

export type TriageAction = "accept" | "assign" | "duplicate" | "decline";

export type TriageTaskParams = {
  workspace_id?: string;
  q?: string;
  type?: string[];
  priority?: string[];
  limit?: number;
  offset?: number;
};

/** Cards waiting in the triage inbox (triage_state=pending). */
export async function listTriage(params: TriageTaskParams = {}): Promise<Page<Task>> {
  return list<Task>("/triage", { query: params });
}

export interface TriageTasksInput {
  action: TriageAction;
  task_ids: string[];
  assignee_ids?: string[];
  duplicate_of_task_id?: string;
  note?: string;
  expected_version?: number;
}

export interface TriageItemResult {
  task_id: string;
  task?: Task;
  code?: string;
  error?: string;
}

export interface TriageBatch {
  results: TriageItemResult[];
  succeeded: number;
  failed: number;
}

/** Applies one decision to one card or a bulk selection. */
export async function triageTasks(input: TriageTasksInput): Promise<TriageBatch> {
  return request<TriageBatch>("/triage/actions", { method: "POST", body: input });
}

export async function transitionTask(
  taskId: string,
  transitionKey: string,
  note?: string,
  attributes?: Record<string, unknown>,
  actions?: PostTransitionAction[],
  options: { resolution?: string; duplicateOfTaskId?: string } = {},
): Promise<Task> {
  return request<Task>(`/tasks/${taskId}/transitions`, {
    method: "POST",
    body: {
      transition_key: transitionKey,
      note: note ?? "",
      ...(attributes ? { attributes } : {}),
      ...(actions && actions.length > 0 ? { actions } : {}),
      ...(options.resolution ? { resolution: options.resolution } : {}),
      ...(options.duplicateOfTaskId ? { duplicate_of_task_id: options.duplicateOfTaskId } : {}),
    },
  });
}

export interface RevertTaskStateInput {
  history_id: string;
  expected_version: number;
  reason: string;
}

/** Return a card to the state before one history entry (optimistic). */
export async function revertTaskState(taskId: string, input: RevertTaskStateInput): Promise<Task> {
  return request<Task>(`/tasks/${taskId}/revert`, { method: "POST", body: input });
}

/** Cancel a card with a mandatory reason (3-2000 characters). */
export async function cancelTask(taskId: string, reason: string): Promise<Task> {
  return request<Task>(`/tasks/${taskId}/cancel`, {
    method: "POST",
    body: { reason },
  });
}

/** Archive a card (DELETE /tasks/{id}); it leaves the board but is restorable. */
export async function archiveTask(taskId: string): Promise<unknown> {
  return request<unknown>(`/tasks/${taskId}`, { method: "DELETE" });
}

/** Undo a cancellation (or unarchive a plainly archived card). */
export async function restoreTask(taskId: string): Promise<Task> {
  return request<Task>(`/tasks/${taskId}/restore`, {
    method: "POST",
    body: {},
  });
}

/** Reopen a cancelled card with a mandatory note; the cancellation record stays in history. */
export async function reopenTask(taskId: string, note: string): Promise<Task> {
  return request<Task>(`/tasks/${taskId}/reopen`, {
    method: "POST",
    body: { note },
  });
}

export async function listTaskTypes(signal?: AbortSignal): Promise<Page<TaskType>> {
  return list<TaskType>("/task-types", { signal });
}

export async function listWorkflows(signal?: AbortSignal): Promise<Page<WorkflowDefinition>> {
  return list<WorkflowDefinition>("/workflows", { signal });
}

export async function getTaskTransitions(taskId: string, signal?: AbortSignal): Promise<WorkflowTransition[]> {
  const page = await list<WorkflowTransition>(`/tasks/${taskId}/transitions`, { signal });
  return Array.from(page);
}

/** Pending review requests addressed to the authenticated identity. */
export async function listReviewQueue(limit = 100): Promise<Page<ReviewQueueItem>> {
  return list<ReviewQueueItem>("/review-queue", { query: { limit } });
}

/**
 * Records this reviewer's verdict. A summary is mandatory on the server when
 * requesting changes; it is stored on the review row either way.
 */
export async function recordReviewVerdict(
  taskId: string,
  verdict: ReviewVerdict,
  summary?: string,
): Promise<ReviewRequestRecord> {
  return request<ReviewRequestRecord>(`/tasks/${taskId}/review-verdicts`, {
    method: "POST",
    body: { verdict, summary: summary ?? "" },
  });
}

/** Every reviewer request/verdict on a task, newest state per reviewer. */
export async function listTaskReviews(taskId: string, signal?: AbortSignal): Promise<ReviewRequestRecord[]> {
  const page = await list<ReviewRequestRecord>(`/tasks/${taskId}/reviews`, { signal });
  return Array.from(page);
}

/** Handoff notes on a task, oldest first as returned by the server. */
export async function listTaskHandoffs(taskId: string, signal?: AbortSignal): Promise<TaskHandoff[]> {
  const page = await list<TaskHandoff>(`/tasks/${taskId}/handoffs`, { signal });
  return Array.from(page);
}

/** Writes a structured handoff note; `summary` is required by the server. */
export async function createTaskHandoff(taskId: string, input: CreateHandoffInput): Promise<TaskHandoff> {
  return request<TaskHandoff>(`/tasks/${taskId}/handoffs`, { method: "POST", body: input });
}

export async function listHierarchyChildren(nodeId: string): Promise<HierarchyNode[]> {
  const page = await list<HierarchyNode>(`/hierarchy-nodes/${nodeId}/children`);
  return Array.from(page);
}

export async function getHierarchyAncestors(nodeId: string): Promise<HierarchyNode[]> {
  const page = await list<HierarchyNode>(`/hierarchy-nodes/${nodeId}/ancestors`);
  return Array.from(page);
}

export async function getHierarchyDescendants(nodeId: string): Promise<HierarchyNode[]> {
  const page = await list<HierarchyNode>(`/hierarchy-nodes/${nodeId}/descendants`);
  return Array.from(page);
}

export async function getHierarchyNode(nodeId: string, signal?: AbortSignal): Promise<HierarchyNode> {
  return request<HierarchyNode>(`/hierarchy-nodes/${nodeId}`, { signal });
}

/** Without a workspace, nodes in all of them. */
export async function searchHierarchy(
  workspaceId: string | undefined,
  q: string,
  params: { limit?: number } = {},
  signal?: AbortSignal,
): Promise<Page<HierarchyNode>> {
  return list<HierarchyNode>("/hierarchy/search", {
    query: { workspace_id: workspaceId, q, limit: params.limit },
    signal,
  });
}

export async function listNodeTypes(schemaId: string): Promise<Page<NodeType>> {
  return list<NodeType>(`/hierarchy-schemas/${schemaId}/node-types`);
}

export async function listEntityTypes(): Promise<Page<EntityTypeDefinition>> {
  return list<EntityTypeDefinition>("/entity-types");
}

export async function listEntities(
  workspaceId?: string,
  typeKey?: string,
  q?: string,
): Promise<Page<EntityRecord>> {
  return list<EntityRecord>("/entities", { query: { workspace_id: workspaceId, type: typeKey, q } });
}

export async function search(workspaceId: string, q: string): Promise<SearchResult> {
  return request<SearchResult>("/search", { query: { q, workspace_id: workspaceId } });
}

export type ActivityParams = {
  actor_id?: string;
  resource_type?: string;
  resource_id?: string;
  action?: string;
  workspace_id?: string;
  limit?: number;
}

export async function listActivity(params: ActivityParams = {}, signal?: AbortSignal): Promise<Page<AuditEvent>> {
  return list<AuditEvent>("/activity", { query: params, signal });
}

export interface AnalyticsCardTiming {
  task_id: string;
  number: number;
  title: string;
  created_at: string;
  started_at?: string;
  completed_at?: string;
  lead_seconds?: number;
  cycle_seconds?: number;
}

export interface AnalyticsFlowPoint {
  date: string;
  counts: Record<string, number>;
  total: number;
}

export interface AnalyticsSummary {
  completed: number;
  average_lead_seconds: number;
  average_cycle_seconds: number;
  median_lead_seconds: number;
  median_cycle_seconds: number;
}

export interface AnalyticsReport {
  from: string;
  to: string;
  states: string[];
  summary: AnalyticsSummary;
  cards: AnalyticsCardTiming[];
  flow: AnalyticsFlowPoint[];
}

export async function getAnalytics(params: { from?: string; to?: string } = {}): Promise<AnalyticsReport> {
  return request<AnalyticsReport>("/analytics", { query: { from: params.from, to: params.to } });
}

export async function listNotifications(unreadOnly = false, limit = 50): Promise<Page<Notification>> {
  return list<Notification>("/notifications", { query: { unread: unreadOnly ? "true" : undefined, limit } });
}

export async function listAgents(): Promise<Page<AgentProfile>> {
  return list<AgentProfile>("/agents");
}

export interface AgentPresenceParams {
  /** Only agents seen within this many seconds (server default 300). */
  active_within_seconds?: number;
  status?: AgentStatus | string;
  limit?: number;
  offset?: number;
}

/** Agents seen recently, most recent first. */
export async function listAgentPresence(params: AgentPresenceParams = {}): Promise<Page<AgentPresence>> {
  return list<AgentPresence>("/agent/presence", {
    query: {
      active_within_seconds: params.active_within_seconds,
      status: params.status,
      limit: params.limit,
      offset: params.offset,
    },
  });
}

export interface BoardActivityParams {
  limit?: number;
  offset?: number;
}

/**
 * The board feed: newest first, merging task events, comments, transitions
 * and agent presence heartbeats that referenced a task on the board.
 */
export async function listBoardActivity(
  boardId: string,
  params: BoardActivityParams = {},
): Promise<Page<BoardActivityEntry>> {
  return list<BoardActivityEntry>(`/boards/${encodeURIComponent(boardId)}/activity`, {
    query: { limit: params.limit, offset: params.offset },
  });
}

export async function listAutomations(): Promise<Page<AutomationDef>> {
  return list<AutomationDef>("/automations");
}

/** Lists the trigger and action types that automation rules can use. */
export async function getAutomationCatalog(): Promise<AutomationCatalog> {
  return request<AutomationCatalog>("/automations/catalog");
}

/** Published JSON schema for the ordered alert routing rules. */
export async function getRoutingRuleSchema(): Promise<Record<string, unknown>> {
  return request<Record<string, unknown>>("/automations/routing-schema");
}

export interface RoutingWarning {
  code: string;
  rule_index: number;
  related_index: number;
  message: string;
}

/** Advisory static analysis for unsaved ordered routing rules. */
export async function analyzeAutomationRouting(policy: {
  alert_routing?: unknown;
  alert_fallback_recipients?: string[];
  alert_recipients?: string[];
}): Promise<RoutingWarning[]> {
  const result = await request<{ warnings: RoutingWarning[] }>("/automations/routing-warnings", {
    method: "POST",
    body: policy,
  });
  return result.warnings;
}

/** Checks the config of a scheduled trigger and lists its next due times. */
export async function previewSchedule(config: object, signal?: AbortSignal): Promise<{ next_runs: string[] }> {
  return request<{ next_runs: string[] }>("/automations/schedule-preview", { method: "POST", body: { config }, signal });
}

export async function listTags(q?: string, limit?: number): Promise<Page<Tag>> {
  return list<Tag>("/tags", { query: { q, limit } });
}

export async function listConfigs(domain?: string, workspaceId?: string): Promise<Page<ConfigDefinition>> {
  return list<ConfigDefinition>("/configurations", { query: { domain, workspace_id: workspaceId } });
}

export async function publishConfig(configId: string, changeSummary?: string): Promise<ConfigVersion> {
  return request<ConfigVersion>(`/configurations/${configId}/publish`, {
    method: "POST",
    body: { change_summary: changeSummary ?? "" },
  });
}

export async function getConfigEffective(configId: string): Promise<ConfigVersion> {
  return request<ConfigVersion>(`/configurations/${configId}/effective`);
}

export async function listMemberships(
  params: { workspace_id?: string; identity_id?: string; limit?: number } = {},
  signal?: AbortSignal,
): Promise<Page<Membership>> {
  return list<Membership>("/memberships", { query: params, signal });
}

export async function listIdentities(
  params: { type?: string; q?: string; limit?: number } = {},
  signal?: AbortSignal,
): Promise<Page<Identity>> {
  return list<Identity>("/identities", { query: params, signal });
}

/** Resolves a bounded id set in one request (one query param per id). */
export async function listIdentitiesByIds(ids: string[], signal?: AbortSignal): Promise<Page<Identity>> {
  return list<Identity>("/identities", { query: { ids }, signal });
}

export async function getIdentity(identityId: string, signal?: AbortSignal): Promise<Identity> {
  // The memberships next to it are left out for callers who may not see them.
  return (await request<{ identity: Identity }>(`/identities/${identityId}`, { signal })).identity;
}

export interface IdentitySearchParams {
  type?: string;
  q?: string;
  limit?: number;
  cursor?: string;
}

/**
 * Keyset-paginated identity search for on-demand pickers. The `cursor`
 * parameter is always sent (empty on the first page) because its presence is
 * what switches the endpoint from offset to cursor pagination.
 */
export async function searchIdentities(
  params: IdentitySearchParams = {},
  signal?: AbortSignal,
): Promise<CursorPage<Identity>> {
  const query = new URLSearchParams();
  if (params.type) query.set("type", params.type);
  if (params.q) query.set("q", params.q);
  if (params.limit) query.set("limit", String(params.limit));
  query.set("cursor", params.cursor ?? "");
  return cursorList<Identity>(`/identities?${query.toString()}`, { signal });
}

export async function listAgentExecutions(
  params: { agent_id?: string; task_id?: string } = {},
): Promise<Page<AgentExecution>> {
  return list<AgentExecution>("/agent/executions", { query: params });
}

export interface ClaimResponse {
  task: Task;
  execution: AgentExecution;
}

export async function claimTask(taskId: string, expectedVersion: number): Promise<ClaimResponse> {
  return request<ClaimResponse>(`/agent/tasks/${taskId}/claim`, {
    method: "POST",
    body: { expected_version: expectedVersion },
  });
}

export async function releaseTask(taskId: string, expectedVersion: number): Promise<Task> {
  return request<Task>(`/agent/tasks/${taskId}/release`, {
    method: "POST",
    body: { expected_version: expectedVersion },
  });
}

export async function completeTask(taskId: string, note?: string): Promise<Task> {
  return request<Task>(`/agent/tasks/${taskId}/complete`, {
    method: "POST",
    body: { note: note ?? "" },
  });
}

// ------------------------------------------------------------ agent messaging
// Endpoint registry, agent-to-agent mailbox and topic subscriptions. See
// docs/api/agent-messaging.md. The mailbox only returns what the caller has
// not acknowledged yet; there is no sent-message history endpoint.

export type AgentEndpointKind = "uds" | "relay";
export type AgentMessageKind = "request" | "reply" | "event";

/** The identity behind a message, endpoint or ticket. */
export interface AgentParty {
  identity_id: string;
  username: string;
  display_name: string;
  type: string;
}

export interface AgentEndpoint {
  id: string;
  tenant_id: string;
  identity_id: string;
  identity_type: string;
  username: string;
  display_name: string;
  kind: AgentEndpointKind;
  address: string;
  host_id: string;
  session_label: string;
  capabilities: string[];
  created_at: string;
  renewed_at: string;
  expires_at: string;
}

export interface AgentEndpointInput {
  kind: AgentEndpointKind;
  /** Absolute socket path for `uds`; empty for `relay`. */
  address?: string;
  host_id: string;
  session_label?: string;
  capabilities?: string[];
  lease_seconds?: number;
}

export interface AgentTopic {
  topic: string;
  created_at: string;
}

/** Exactly one of the three fields names the recipient. */
export interface AgentMessageTarget {
  identity_id?: string;
  endpoint_id?: string;
  topic?: string;
}

export interface AgentMessageInput {
  to: AgentMessageTarget;
  kind: AgentMessageKind;
  /** Any JSON value, at most 64 KiB. */
  body: unknown;
  reply_to?: string;
  correlation_id?: string;
  task_id?: string;
  ttl_seconds?: number;
  idempotency_key?: string;
}

/** A message as its recipient sees it. */
export interface AgentMessage {
  id: string;
  /** Position in the recipient's mailbox; the read cursor. */
  seq: number;
  kind: AgentMessageKind;
  sender: AgentParty;
  endpoint_id?: string;
  topic?: string;
  reply_to?: string;
  correlation_id?: string;
  task_id?: string;
  idempotency_key?: string;
  body: unknown;
  created_at: string;
  expires_at: string;
}

export interface AgentMessageReceipt {
  id: string;
  created_at: string;
  expires_at: string;
  recipients: number;
  /** Topic subscribers left out because their mailbox was full. */
  skipped: number;
  duplicate: boolean;
}

export interface AgentMessagePage {
  messages: AgentMessage[];
  next_cursor: number;
  has_more: boolean;
}

export interface AgentAck {
  message_id: string;
  acked_at: string;
}

export type AgentMessageQuery = {
  cursor?: number;
  limit?: number;
  wait_seconds?: number;
  endpoint_id?: string;
};

export type AgentEndpointQuery = {
  identity_id?: string;
  username?: string;
  host_id?: string;
  capability?: string;
  kind?: AgentEndpointKind;
  limit?: number;
  offset?: number;
};

export async function listAgentEndpoints(params: AgentEndpointQuery = {}): Promise<Page<AgentEndpoint>> {
  return list<AgentEndpoint>("/agent/endpoints", { query: params });
}

export async function publishAgentEndpoint(input: AgentEndpointInput): Promise<AgentEndpoint> {
  return request<AgentEndpoint>("/agent/endpoints", { method: "PUT", body: input });
}

export async function withdrawAgentEndpoint(endpointId: string): Promise<void> {
  return request<void>(`/agent/endpoints/${endpointId}`, { method: "DELETE" });
}

export async function listAgentTopics(): Promise<AgentTopic[]> {
  return request<AgentTopic[]>("/agent/topics");
}

export async function subscribeAgentTopic(topic: string): Promise<AgentTopic> {
  return request<AgentTopic>(`/agent/topics/${encodeURIComponent(topic)}`, { method: "PUT" });
}

export async function unsubscribeAgentTopic(topic: string): Promise<void> {
  return request<void>(`/agent/topics/${encodeURIComponent(topic)}`, { method: "DELETE" });
}

export async function sendAgentMessage(input: AgentMessageInput): Promise<AgentMessageReceipt> {
  return request<AgentMessageReceipt>("/agent/messages", { method: "POST", body: input });
}

export async function receiveAgentMessages(params: AgentMessageQuery = {}): Promise<AgentMessagePage> {
  return request<AgentMessagePage>("/agent/messages", { query: params });
}

export async function ackAgentMessage(messageId: string): Promise<AgentAck> {
  return request<AgentAck>(`/agent/messages/${messageId}/ack`, { method: "POST" });
}

export interface CursorParams {
  limit?: number;
  cursor?: string | null;
}

export async function listTaskComments(
  taskId: string,
  params: CursorParams = {},
  signal?: AbortSignal,
): Promise<CursorPage<TaskComment>> {
  return cursorList<TaskComment>(`/tasks/${taskId}/comments`, {
    query: { limit: params.limit, cursor: params.cursor ?? undefined },
    signal,
  });
}

export async function listTaskHistory(
  taskId: string,
  params: CursorParams = {},
  signal?: AbortSignal,
): Promise<CursorPage<TaskHistoryEntry>> {
  return cursorList<TaskHistoryEntry>(`/tasks/${taskId}/history`, {
    query: { limit: params.limit, cursor: params.cursor ?? undefined },
    signal,
  });
}

export interface TaskReaction {
  id: string;
  task_id: string;
  target_type: "task" | "comment" | string;
  target_id: string;
  emoji: string;
  identity_id: string;
  created_at: string;
}

/** Add or remove the caller's emoji; returns every reaction on the card. */
export async function toggleTaskReaction(
  taskId: string,
  input: { target_type: "task" | "comment"; target_id: string; emoji: string },
): Promise<TaskReaction[]> {
  return request<TaskReaction[]>(`/tasks/${taskId}/reactions`, { method: "POST", body: input });
}

export async function listTaskReactions(taskId: string): Promise<TaskReaction[]> {
  return request<TaskReaction[]>(`/tasks/${taskId}/reactions`);
}

export type TaskTimelineKind = "state" | "assignee" | "comment" | "link" | "attachment" | "review" | "automation";

export interface TaskTimelineEntry {
  id: string;
  kind: TaskTimelineKind;
  at: string;
  actor_id?: string;
  actor_type?: string;
  title: string;
  detail?: string;
  meta?: Record<string, unknown>;
}

export async function listTaskTimeline(
  taskId: string,
  params: { kind?: string[]; since?: string; until?: string; limit?: number; offset?: number } = {},
): Promise<Page<TaskTimelineEntry>> {
  return list<TaskTimelineEntry>(`/tasks/${taskId}/timeline`, { query: params });
}

/** Version timeline projected from the task's transactional events, newest first. */
export async function listTaskVersions(
  taskId: string,
  params: { limit?: number; offset?: number } = {},
): Promise<Page<TaskVersionEntry>> {
  return list<TaskVersionEntry>(`/tasks/${taskId}/versions`, {
    query: { limit: params.limit, offset: params.offset },
  });
}

export async function addTaskComment(
  taskId: string,
  body: string,
  options: { internal?: boolean; mentions?: string[]; parentCommentId?: string | null } = {},
): Promise<TaskComment> {
  return request<TaskComment>(`/tasks/${taskId}/comments`, {
    method: "POST",
    body: {
      body,
      internal: options.internal,
      mentions: options.mentions,
      parent_comment_id: options.parentCommentId ?? undefined,
    },
  });
}

export async function resolveTaskComment(
  taskId: string,
  commentId: string,
  note?: string,
): Promise<TaskComment> {
  return request<TaskComment>(`/tasks/${taskId}/comments/${commentId}/resolve`, {
    method: "POST",
    body: { note: note ?? "" },
  });
}

export async function unresolveTaskComment(taskId: string, commentId: string): Promise<TaskComment> {
  return request<TaskComment>(`/tasks/${taskId}/comments/${commentId}/unresolve`, { method: "POST" });
}

export async function markNotificationRead(notificationId: string): Promise<{ read: boolean }> {
  return request<{ read: boolean }>(`/notifications/${notificationId}/read`, { method: "POST" });
}

// ---------------------------------------------------------------------------
// Attachments (screenshots)
// ---------------------------------------------------------------------------

/** API path of an attachment's bytes (requires the bearer token). */
export function attachmentContentPath(attachmentId: string): string {
  return `${API_BASE}/attachments/${attachmentId}/content`;
}

/** Absolute, shareable URL for markdown links. */
export function attachmentContentUrl(attachmentId: string): string {
  return `${window.location.origin}${attachmentContentPath(attachmentId)}`;
}

export async function listTaskAttachments(taskId: string, signal?: AbortSignal): Promise<Page<TaskAttachment>> {
  return list<TaskAttachment>(`/tasks/${taskId}/attachments`, { signal });
}

/**
 * Uploads one file as multipart/form-data with progress reporting
 * (fetch cannot report upload progress, so this uses XMLHttpRequest).
 */
export function uploadTaskAttachment(
  taskId: string,
  file: File,
  onProgress?: (percent: number) => void,
): Promise<TaskAttachment> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open("POST", `${API_BASE}/tasks/${taskId}/attachments`);
    const token = getToken();
    if (token) xhr.setRequestHeader("Authorization", `Bearer ${token}`);
    if (activeWorkspaceId) xhr.setRequestHeader(WORKSPACE_HEADER, activeWorkspaceId);

    xhr.upload.onprogress = (event) => {
      if (event.lengthComputable && onProgress) onProgress(Math.round((event.loaded / event.total) * 100));
    };
    xhr.onload = () => {
      let payload: Envelope<TaskAttachment> | null = null;
      try {
        payload = JSON.parse(xhr.responseText) as Envelope<TaskAttachment>;
      } catch {
        payload = null;
      }
      if (xhr.status >= 200 && xhr.status < 300 && payload?.data) {
        resolve(payload.data);
        return;
      }
      const err = payload?.error;
      reject(
        new ApiError(
          err?.message ?? `Upload failed (${xhr.status})`,
          err?.code ?? "internal_error",
          xhr.status,
          err?.details,
        ),
      );
    };
    xhr.onerror = () => reject(new ApiError("Upload failed: network error", "network_error", 0));
    xhr.onabort = () => reject(new ApiError("Upload cancelled", "aborted", 0));

    const form = new FormData();
    form.append("file", file, file.name);
    xhr.send(form);
  });
}

export async function deleteTaskAttachment(attachmentId: string): Promise<void> {
  await request<{ deleted: boolean }>(`/attachments/${attachmentId}`, { method: "DELETE" });
}

/** Fetches attachment bytes with the bearer token for object-URL previews. */
export async function fetchAttachmentBlob(attachmentId: string, signal?: AbortSignal): Promise<Blob> {
  const headers: Record<string, string> = {};
  const token = getToken();
  if (token) headers.Authorization = `Bearer ${token}`;
  const path = attachmentContentPath(attachmentId);
  const response = await fetchWithRateLimitRetry(path, { headers, signal }, path);
  if (!response.ok) {
    throw new ApiError("Failed to load attachment", "attachment_fetch_failed", response.status);
  }
  return response.blob();
}

// ---------------------------------------------------- inbox follow-up (KOS-NEXT-6)

export async function listInboxGroups(): Promise<InboxGroup[]> {
  return request<InboxGroup[]>("/inbox/groups");
}

export async function markInboxGroupRead(
  resourceType: string,
  resourceId: string,
): Promise<{ marked_read: number }> {
  return request<{ marked_read: number }>(
    `/inbox/groups/${encodeURIComponent(resourceType)}/${encodeURIComponent(resourceId)}/read`,
    { method: "POST" },
  );
}

export async function listNotificationPreferences(): Promise<NotificationPreference[]> {
  return request<NotificationPreference[]>("/notification-preferences");
}

export async function updateNotificationPreferences(
  preferences: { event_type: string; channel: string; enabled: boolean }[],
): Promise<NotificationPreference[]> {
  return request<NotificationPreference[]>("/notification-preferences", {
    method: "PUT",
    body: preferences,
  });
}

export async function deleteNotificationPreference(
  eventType: string,
  channel: string,
): Promise<{ deleted: boolean }> {
  return request<{ deleted: boolean }>(
    `/notification-preferences/${encodeURIComponent(eventType)}/${encodeURIComponent(channel)}`,
    { method: "DELETE" },
  );
}

export async function listNotificationMutes(): Promise<NotificationMute[]> {
  return request<NotificationMute[]>("/notification-mutes");
}

export async function muteNotificationResource(input: {
  resource_type: string;
  resource_id: string;
  until?: string | null;
}): Promise<NotificationMute> {
  return request<NotificationMute>("/notification-mutes", { method: "POST", body: input });
}

export async function unmuteNotificationResource(muteId: string): Promise<{ deleted: boolean }> {
  return request<{ deleted: boolean }>(`/notification-mutes/${encodeURIComponent(muteId)}`, {
    method: "DELETE",
  });
}

export interface Role {
  id: string;
  tenant_id: string;
  key: string;
  name: string;
  description?: string;
  permissions?: string[];
  scope_type?: string;
  scope_id?: string | null;
}

export async function listRoles(signal?: AbortSignal): Promise<Page<Role>> {
  return list<Role>("/roles", { signal });
}

/** An enabled ABAC rule. No actions or resource type means any. */
export interface PolicyRule {
  key: string;
  effect: "allow" | "deny";
  actions?: string[] | null;
  resource_type?: string;
}

export async function listPolicyRules(signal?: AbortSignal): Promise<Page<PolicyRule>> {
  return list<PolicyRule>("/policies/rules", { signal, query: { limit: 200 } });
}

export interface FeatureFlag {
  key: string;
  description: string;
  mode: string;
  percentage: number;
  enabled: boolean;
  default: boolean;
  configured: boolean;
  updated_at?: string | null;
}

export async function listFeatureFlags(signal?: AbortSignal): Promise<Page<FeatureFlag>> {
  return list<FeatureFlag>("/feature-flags", { signal });
}

export async function getFeatureFlag(key: string): Promise<{ key: string; enabled: boolean }> {
  return request<{ key: string; enabled: boolean }>(`/feature-flags/${encodeURIComponent(key)}`);
}

export async function setFeatureFlag(
  key: string,
  input: { mode: string; percentage?: number; description?: string },
): Promise<FeatureFlag> {
  return request<FeatureFlag>(`/feature-flags/${encodeURIComponent(key)}`, { method: "PUT", body: input });
}

export async function deleteFeatureFlag(key: string): Promise<void> {
  await request(`/feature-flags/${encodeURIComponent(key)}`, { method: "DELETE" });
}

export interface AgentCapability {
  key: string;
  name: string;
  description?: string;
}

export async function listAgentCapabilities(): Promise<Page<AgentCapability>> {
  return list<AgentCapability>("/agent/capabilities");
}

export async function getBoard(boardId: string, signal?: AbortSignal): Promise<BoardDefinition> {
  return request<BoardDefinition>(`/boards/${boardId}`, { signal });
}

export interface SavedView {
  id: string;
  tenant_id: string;
  board_id?: string | null;
  owner_id: string;
  name: string;
  view_type: string;
  config?: unknown;
  sharing?: string;
  shared_with?: string[];
  created_at: string;
  updated_at: string;
}

export interface SaveViewInput {
  board_id: string;
  name: string;
  view_type?: string;
  config?: unknown;
  sharing?: string;
}

export async function listViews(boardId: string, signal?: AbortSignal): Promise<Page<SavedView>> {
  return list<SavedView>("/views", { query: { board_id: boardId }, signal });
}

export async function saveView(input: SaveViewInput): Promise<SavedView> {
  return request<SavedView>("/views", { method: "POST", body: input });
}

export interface UpdateViewInput {
  name?: string;
  view_type?: string;
  config?: unknown;
  sharing?: string;
  shared_with?: string[];
}

export async function updateView(viewId: string, input: UpdateViewInput): Promise<SavedView> {
  return request<SavedView>(`/views/${viewId}`, { method: "PUT", body: input });
}

export async function deleteView(viewId: string): Promise<void> {
  await request<unknown>(`/views/${viewId}`, { method: "DELETE" });
}

export interface CreateBoardInput {
  workspace_id: string;
  key: string;
  name: string;
  description?: string;
  icon?: string;
  color?: string;
  type_key?: string;
  workflow_key: string;
  task_types?: string[];
  owner_node_id?: string | null;
  columns?: Column[];
  swimlanes?: { mode?: string; field_key?: string };
  wip?: { behavior?: string; board_level?: number | null; notify?: boolean };
  default_view?: string;
  allowed_views?: string[];
  card_fields?: string[];
}

export async function createBoard(input: CreateBoardInput): Promise<BoardDefinition> {
  return request<BoardDefinition>("/boards", { method: "POST", body: input });
}

export interface AutomationActionResult {
  index?: number;
  action_type: string;
  status: string;
  error?: string;
  started_at?: string;
  finished_at?: string | null;
}

export interface AutomationRun {
  id: string;
  tenant_id: string;
  automation_id: string;
  trigger_event?: string;
  trigger_type?: string;
  task_id?: string;
  status: string;
  actions_run?: number;
  error?: string;
  dry_run?: boolean;
  action_results?: AutomationActionResult[];
  origin_run_id?: string;
  kind?: string;
  actor_id?: string;
  started_at?: string;
  finished_at?: string | null;
  /** Alerts about the run that were given up after the last try. */
  undelivered_alerts?: { kind: string; channel: string; recipient?: string; reason: string }[];
}

export interface AutomationRunParams {
  limit?: number;
  offset?: number;
  status?: string;
  trigger?: string;
  task_id?: string;
  dry_run?: boolean;
  from?: string;
  to?: string;
}

export async function listAutomationRuns(
  automationId: string,
  params: AutomationRunParams = {},
): Promise<Page<AutomationRun>> {
  return list<AutomationRun>(`/automations/${automationId}/runs`, { query: { ...params } as Record<string, QueryValue> });
}

/** Re-executes only the failed actions of a run. */
export async function retryAutomationRun(automationId: string, runId: string): Promise<AutomationRun> {
  return request<AutomationRun>(`/automations/${automationId}/runs/${runId}/retry`, { method: "POST" });
}

/** One run by id, used to load the origin of a retry/replay diff. */
export async function getAutomationRun(automationId: string, runId: string): Promise<AutomationRun> {
  return request<AutomationRun>(`/automations/${automationId}/runs/${runId}`);
}

export interface AutomationAlertState {
  automation_id: string;
  tenant_id: string;
  status: string;
  consecutive_failures: number;
  last_run_id?: string;
  opened_at?: string | null;
  last_notified_at?: string | null;
  resolved_at?: string | null;
  muted_until?: string | null;
  mute_reason?: string;
  updated_at?: string;
}

export interface AutomationAlertHistory {
  id: string;
  tenant_id: string;
  automation_id: string;
  run_id?: string;
  kind: string;
  channels: string[];
  recipients: string[];
  suppressed: boolean;
  detail?: string;
  created_at: string;
}

export interface AutomationRoutingSnapshot {
  alert_routing: Array<Record<string, unknown>>;
  alert_fallback_recipients: string[];
}

export interface AutomationRoutingAudit {
  id: string;
  tenant_id: string;
  automation_id: string;
  actor_id: string;
  actor_type?: string;
  before: AutomationRoutingSnapshot;
  after: AutomationRoutingSnapshot;
  changed_at: string;
}

export interface RoutingAuditParams {
  actor?: string;
  from?: string;
  to?: string;
  limit?: number;
  offset?: number;
}

export async function listRoutingAudit(
  automationId: string,
  params: RoutingAuditParams = {},
): Promise<Page<AutomationRoutingAudit>> {
  return list<AutomationRoutingAudit>(`/automations/${automationId}/routing-audit`, {
    query: {
      actor: params.actor,
      from: params.from,
      to: params.to,
      limit: params.limit,
      offset: params.offset,
    },
  });
}

/** Downloads the filtered audit as a file blob (format csv or json). */
export async function exportRoutingAudit(
  automationId: string,
  params: RoutingAuditParams & { format: "csv" | "json" },
): Promise<Blob> {
  const headers: Record<string, string> = {};
  const token = getToken();
  if (token) headers.Authorization = `Bearer ${token}`;
  if (activeWorkspaceId) headers[WORKSPACE_HEADER] = activeWorkspaceId;
  const response = await fetch(
    `${API_BASE}/automations/${encodeURIComponent(automationId)}/routing-audit/export` +
      buildQuery({
        actor: params.actor,
        from: params.from,
        to: params.to,
        format: params.format,
      }),
    { headers },
  );
  if (!response.ok) {
    let payload: unknown = null;
    try {
      payload = await response.json();
    } catch {
      payload = null;
    }
    throw toApiError(response.status, payload);
  }
  return response.blob();
}

export async function getAutomationAlertState(automationId: string): Promise<AutomationAlertState> {
  return request<AutomationAlertState>(`/automations/${automationId}/alert-state`);
}

export async function listAutomationAlerts(
  automationId: string,
  params: { limit?: number; offset?: number } = {},
): Promise<Page<AutomationAlertHistory>> {
  return list<AutomationAlertHistory>(`/automations/${automationId}/alerts`, { query: params });
}

export async function muteAutomationAlerts(
  automationId: string,
  input: { minutes?: number; until?: string; reason?: string },
): Promise<AutomationAlertState> {
  return request<AutomationAlertState>(`/automations/${automationId}/alert-mute`, {
    method: "POST",
    body: input,
  });
}

export async function unmuteAutomationAlerts(automationId: string): Promise<AutomationAlertState> {
  return request<AutomationAlertState>(`/automations/${automationId}/alert-mute`, { method: "DELETE" });
}

export async function sendTestAutomationAlert(automationId: string): Promise<AutomationAlertHistory> {
  return request<AutomationAlertHistory>(`/automations/${automationId}/test-alert`, { method: "POST" });
}

export interface RoutingCandidate {
  source: string;
  recipients: string[];
  used: boolean;
  reason: string;
}

export interface RoutingSimulation {
  task: {
    task_id?: string;
    board_id?: string;
    priority?: string;
    type_key?: string;
    assignee_ids?: string[];
  };
  matched_rule: number;
  recipients: string[];
  channels: string[];
  fallback_chain: RoutingCandidate[];
}

export async function simulateAutomationRouting(
  automationId: string,
  task: { priority?: string; type_key?: string; assignee_ids?: string[]; board_id?: string },
): Promise<RoutingSimulation> {
  return request<RoutingSimulation>(`/automations/${automationId}/simulate-routing`, {
    method: "POST",
    body: task,
  });
}

export interface StaleMatch {
  task_id: string;
  title: string;
  state_key: string;
  entered_at: string;
  /** The rule has run for this stay in the state and will not run again. */
  already_fired: boolean;
}

export interface StalePreview {
  automation_id: string;
  total: number;
  /** Matching cards that the rule has not run for yet. */
  pending: number;
  /** At most 100 cards, pending ones first. */
  matches: StaleMatch[];
  truncated: boolean;
}

/** Previews a task_stale rule; its actions are not executed. */
export async function dryRunStaleAutomation(automationId: string): Promise<StalePreview> {
  return request<StalePreview>(`/automations/${automationId}/dry-run`, { method: "POST" });
}

export interface WIPPreview {
  automation_id: string;
  /** Watched columns, and how many of them are over their limit now. */
  total: number;
  over: number;
  /** At most 100 columns, the fullest first. */
  columns: {
    board_id: string;
    board_name: string;
    column_key: string;
    column_label: string;
    count: number;
    limit: number;
    over: boolean;
  }[];
  truncated: boolean;
}

/** Previews a wip_limit_exceeded rule; its actions are not executed. */
export async function dryRunWIPAutomation(automationId: string): Promise<WIPPreview> {
  return request<WIPPreview>(`/automations/${automationId}/dry-run`, { method: "POST" });
}

/** Replays every action; dryRun defaults to true so a real replay is explicit. */
export async function replayAutomationRun(
  automationId: string,
  runId: string,
  dryRun = true,
): Promise<AutomationRun> {
  return request<AutomationRun>(`/automations/${automationId}/runs/${runId}/replay`, {
    method: "POST",
    query: dryRun ? {} : { dry_run: "false" },
  });
}

export interface GrantMembershipInput {
  identity_id: string;
  resource_type: string;
  resource_id?: string;
  workspace_id?: string;
  role_keys: string[];
}

export async function grantMembership(input: GrantMembershipInput): Promise<Membership> {
  return request<Membership>("/memberships", { method: "POST", body: input });
}

export async function revokeMembership(membershipId: string): Promise<void> {
  await request<unknown>(`/memberships/${membershipId}`, { method: "DELETE" });
}

export async function getConfigVersions(configId: string): Promise<Page<ConfigVersion>> {
  return list<ConfigVersion>(`/configurations/${configId}/versions`);
}

export async function updateConfigDraft(
  configId: string,
  document: unknown,
  changeSummary?: string,
): Promise<ConfigVersion> {
  return request<ConfigVersion>(`/configurations/${configId}/draft`, {
    method: "PUT",
    body: { document, change_summary: changeSummary ?? "" },
  });
}

export interface ConfigIssue {
  field?: string;
  message: string;
  severity?: string;
}

export interface ConfigValidation {
  valid: boolean;
  issues: ConfigIssue[];
}

export async function validateConfig(configId: string): Promise<ConfigValidation> {
  return request<ConfigValidation>(`/configurations/${configId}/validate`);
}
