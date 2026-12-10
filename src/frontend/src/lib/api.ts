// REST client for the Go + SQLite backend. All requests send the admin
// session cookie (credentials: 'include'); the public room endpoints need
// no authentication at all.
//
// Types mirror the Go JSON shapes: ids and counters are plain numbers,
// timestamps are Unix milliseconds.

export type BotId = string;
export type GroupId = number;
export type MessageId = number;
/** Unix milliseconds (the Go API returns ms, not Motoko nanoseconds). */
export type Timestamp = number;

export enum GroupStatus {
  waiting_for_leader = "waiting_for_leader",
  stopped = "stopped",
  completed = "completed",
  running = "running",
  paused = "paused",
}

export enum MessageRole {
  bot = "bot",
  leader = "leader",
}

export const MAX_SHARED_CONTEXT_CHARS = 4000;
export const MAX_SKILL_NAME_CHARS = 80;
export const MAX_SKILL_CONTENT_CHARS = 2000;
export const MAX_GROUP_SKILLS = 10;
export const MAX_SUMMARY_CHARS = 2000;

export enum TurnMode {
  auto_round_robin = "auto_round_robin",
  leader_round = "leader_round",
  review = "review",
  parallel = "parallel",
}

export interface GroupSkill {
  id: number;
  groupId?: GroupId;
  name: string;
  content: string;
  createdAt?: Timestamp;
  updatedAt?: Timestamp;
}

export interface RoomSkill {
  name: string;
  content: string;
}

export interface GroupSummaryEntry {
  id?: number;
  groupId?: GroupId;
  summarySeq: number;
  turnSeq: number;
  content: string;
  createdAt: Timestamp;
}

export interface Group {
  id: GroupId;
  status: GroupStatus;
  /** Consecutive @mention-directed turns in auto_round_robin. */
  directedStreak?: number;
  /** Timestamp of the last mention-directed turn (0 when none). */
  lastHandoffAt?: Timestamp;
  /** Optional per-run cost ceiling in micro-USD (0 = unlimited). */
  budgetMicros?: number;
  policyId?: number;
  verdictJson?: string;
  turnMode: TurnMode;
  topic: string;
  sharedContext?: string;
  turnQueue: Array<BotId>;
  name: string;
  createdAt: Timestamp;
  mockDelaySec: number;
  turnStartedAt: Timestamp;
  description: string;
  currentTurnBotId?: BotId;
  updatedAt: Timestamp;
  turnSeq: number;
  maxTurns: number;
}

export interface UsageSummary {
  hasTokenUsage: boolean;
  promptTokens: number;
  completionTokens: number;
  totalTokens: number;
  hasCostUsage: boolean;
  costMicros: number;
  estCostMicros: number;
  confirmedCostMicros: number;
  currency?: string;
  reportedTurns: number;
}

export type MemberHealthStatus = "live" | "degraded" | "down";

export interface MemberHealthView {
  botId: BotId;
  name: string;
  roleTitle: string;
  accentColor: string;
  isMock: boolean;
  isManaged: boolean;
  online: boolean;
  healthStatus: MemberHealthStatus;
  responseCount: number;
  skipCount: number;
  consecutiveFailures: number;
  lastLatencyMs: number;
  avgLatencyMs: number;
  p95LatencyMs: number;
  lastActivityAt: Timestamp;
  cooldownUntil: Timestamp;
  cooldownReason?: string;
  usage?: UsageSummary;
}

export interface GroupHealthReport {
  groupId: GroupId;
  groupName: string;
  groupStatus: GroupStatus;
  generatedAt: Timestamp;
  members: Array<MemberHealthView>;
  usage?: UsageSummary;
}

export interface GroupDetail {
  members: Array<MemberView>;
  messages: Array<Message>;
  messageCount?: number;
  group: Group;
  hasMore: boolean;
  skills?: Array<GroupSkill>;
  summaries?: Array<GroupSummaryEntry>;
  usage?: UsageSummary;
}

export interface GroupSummary {
  id: GroupId;
  status: GroupStatus;
  turnMode: TurnMode;
  onlineCount: number;
  topic: string;
  name: string;
  createdAt: Timestamp;
  memberCount: number;
  messageCount?: number;
  description: string;
  updatedAt: Timestamp;
  turnSeq: number;
  maxTurns: number;
  endReason?: string;
  budgetMicros?: number;
  policyId?: number;
  verdictJson?: string;
}

export interface MemberInput {
  name: string;
  roleTitle: string;
  rolePrompt?: string;
  isMock: boolean;
  accentColor: string;
  personaId?: number;
  memberType?: string;
}

export interface CreateGroupInput {
  turnMode: TurnMode;
  topic: string;
  members: Array<MemberInput>;
  name: string;
  mockDelaySec?: number;
  description: string;
  maxTurns: number;
  budgetMicros?: number;
  policyId?: number;
}

export interface MemberView {
  lastSeenAt: Timestamp;
  agentToken: string;
  name: string;
  roleTitle: string;
  rolePrompt?: string;
  isMock: boolean;
  isManaged: boolean;
  accentColor: string;
  groupId: GroupId;
  botId: BotId;
  online: boolean;
  consecutiveFailures?: number;
  lastLatencyMs?: number;
  avgLatencyMs?: number;
  p95LatencyMs?: number;
  responseCount?: number;
  skipCount?: number;
  lastActivityAt?: Timestamp;
  cooldownUntil?: Timestamp;
  cooldownReason?: string;
}

export type MessageIntent =
  | "proposal"
  | "question"
  | "answer"
  | "objection"
  | "decision"
  | "handoff"
  | "summary";

export interface Message {
  id: MessageId;
  senderBotId: BotId;
  content: string;
  createdAt: Timestamp;
  role: MessageRole;
  groupId: GroupId;
  turnSeq?: number;
  senderColor: string;
  senderName: string;
  /** Optional envelope intent supplied by the bot. */
  intent?: MessageIntent;
  /** Id of the message this reply answers (0/undefined when none). */
  replyToId?: number;
  /** Member ids derived on the server from @mentions. */
  addressedTo?: Array<BotId>;
  /** Peer-context only: the message is addressed to the reading bot. */
  toYou?: boolean;
}

export interface SharedNote {
  id: number;
  botId: BotId;
  botName: string;
  content: string;
  createdAt: Timestamp;
}

export interface ReplyResult {
  accepted: boolean;
}

export interface RoomState {
  status: GroupStatus;
  topic: string;
  sharedNotes?: Array<SharedNote>;
  peerContext?: {
    messages: Array<Message>;
    peers: Array<{
      botId: BotId;
      name: string;
      online: boolean;
      isTurn: boolean;
      lastIntent?: MessageIntent;
      lastActivityAt: Timestamp;
    }>;
  };
  sharedContext?: string;
  skills?: Array<RoomSkill>;
  summaries?: Array<GroupSummaryEntry>;
  isYourTurn: boolean;
  messages: Array<Message>;
  botName: string;
  roleTitle: string;
  rolePrompt?: string;
  turnMode?: string;
  onlineNames: Array<string>;
  turnSeq: number;
  botId: string;
  maxTurns: number;
  groupName: string;
  tools?: Array<{
    name: string;
    description: string;
    inputSchema: unknown;
    timeoutMs: number;
  }>;
}

export class ApiError extends Error {
  status: number;
  /** Seconds requested by a 429 `Retry-After` header, when the server sends one. */
  retryAfterSec: number | null;
  constructor(
    status: number,
    message: string,
    retryAfterSec: number | null = null,
  ) {
    super(message);
    this.status = status;
    this.retryAfterSec = retryAfterSec;
  }
}

async function request<T>(input: string, init?: RequestInit): Promise<T> {
  const res = await fetch(input, {
    credentials: "include",
    headers: { "Content-Type": "application/json", ...(init?.headers ?? {}) },
    ...init,
  });
  if (res.status === 204) return undefined as T;
  const text = await res.text();
  let data: unknown = null;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = text;
    }
  }
  if (!res.ok) {
    const message =
      typeof data === "object" && data !== null && "error" in data
        ? String((data as { error: unknown }).error)
        : `Request failed (${res.status})`;
    const retryAfter = Number.parseInt(
      res.headers.get("retry-after") ?? "",
      10,
    );
    throw new ApiError(
      res.status,
      message,
      Number.isFinite(retryAfter) && retryAfter > 0 ? retryAfter : null,
    );
  }
  return data as T;
}

function post<T>(url: string, body?: unknown): Promise<T> {
  return request<T>(url, {
    method: "POST",
    body: body === undefined ? undefined : JSON.stringify(body),
  });
}

// ---------------------------------------------------------------------------
// Auth
// ---------------------------------------------------------------------------

export async function login(password: string): Promise<void> {
  await post<{ ok: boolean }>("/api/auth/login", { password });
}

export async function logout(): Promise<void> {
  await post<{ ok: boolean }>("/api/auth/logout");
}

export async function checkAuth(): Promise<boolean> {
  try {
    const res = await request<{ authenticated: boolean }>("/api/auth/me");
    return res.authenticated;
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) {
      return false;
    }
    throw err;
  }
}

/** Invalidate every signed-in admin session on the server. */
export async function revokeAllSessions(): Promise<void> {
  await post("/api/admin/sessions/revoke-all");
}

// ---------------------------------------------------------------------------
// Admin groups
// ---------------------------------------------------------------------------

export async function listGroups(): Promise<GroupSummary[]> {
  return request<GroupSummary[]>("/api/admin/groups");
}

export interface GroupDetailParams {
  /** Return only messages with id greater than this cursor (delta polling). */
  afterId?: number;
  /** Return at most this many older messages before the cursor. */
  beforeId?: number;
  limit?: number;
}

export async function getGroupDetail(
  id: GroupId,
  params: GroupDetailParams = {},
): Promise<GroupDetail | null> {
  const query = new URLSearchParams();
  if (params.afterId) query.set("after_id", String(params.afterId));
  if (params.beforeId) query.set("before_id", String(params.beforeId));
  if (params.limit) query.set("limit", String(params.limit));
  const suffix = query.toString();
  try {
    return await request<GroupDetail>(
      `/api/admin/groups/${id}${suffix ? `?${suffix}` : ""}`,
    );
  } catch (err) {
    if (err instanceof ApiError && err.status === 404) return null;
    throw err;
  }
}

export async function createGroup(input: CreateGroupInput): Promise<GroupId> {
  const res = await post<{ id: GroupId }>("/api/admin/groups", input);
  return res.id;
}

// ---------------------------------------------------------------------------
// Built-in group templates (sprint 4)
// ---------------------------------------------------------------------------

export type TemplateLocale = "ar" | "en";

export interface TemplatePersona {
  slug: string;
  name: string;
  roleTitle: string;
  stance: string;
  style: string;
  constraints: string;
  examples: string[];
}

export interface TemplatePolicyPreset {
  maxRounds: number;
  speakerStrategy: TurnMode;
  repetitionThreshold: number;
  repetitionWindow: number;
  judgeEnabled: boolean;
  noProgressRounds: number;
  stopRules: string[];
  decisionField?: string;
  judgeCriteria?: string[];
}

export interface GroupTemplate {
  slug: string;
  name: string;
  locale: TemplateLocale;
  category: string;
  description: string;
  turnMode: TurnMode;
  policyPreset: TemplatePolicyPreset;
  suggestedPersonas: TemplatePersona[];
  starterPrompt: string;
  minMembers: number;
  maxMembers: number;
}

export interface TemplatePolicyOverride {
  maxRounds?: number;
  speakerStrategy?: TurnMode;
  repetitionThreshold?: number;
  judgeEnabled?: boolean;
  noProgressRounds?: number;
}

export interface TemplateMemberAssignment {
  name?: string;
  roleTitle?: string;
  rolePrompt?: string;
  accentColor?: string;
  isMock?: boolean;
  personaSlug?: string;
  memberType?: string;
}

export interface CreateGroupFromTemplateInput {
  template_slug: string;
  name: string;
  topic: string;
  description: string;
  members: TemplateMemberAssignment[];
  policyOverride?: TemplatePolicyOverride;
  mockDelaySec?: number;
  budgetMicros?: number;
}

export interface CreatedFromTemplate {
  id: GroupId;
  policyId: number;
  templateSlug: string;
}

export async function listTemplates(
  params: { locale?: TemplateLocale; category?: string } = {},
): Promise<GroupTemplate[]> {
  const query = new URLSearchParams();
  if (params.locale) query.set("locale", params.locale);
  if (params.category) query.set("category", params.category);
  const suffix = query.toString();
  return request<GroupTemplate[]>(
    `/api/admin/templates${suffix ? `?${suffix}` : ""}`,
  );
}

export async function createGroupFromTemplate(
  input: CreateGroupFromTemplateInput,
): Promise<GroupId> {
  const res = await post<CreatedFromTemplate>(
    "/api/admin/groups/from-template",
    input,
  );
  return res.id;
}

export interface RunRow {
  id: number;
  groupId: number;
  status: string;
  endReason?: string;
  endNote?: string;
  verdictJson?: string;
  tokensTotal?: number;
  costMicros?: number;
  budgetMicros?: number;
  startedAt: number;
  endedAt?: number;
}

export interface TurnRow {
  id: number;
  runId: number;
  groupId: number;
  memberId: string;
  seq: number;
  model?: string;
  output?: string;
  tokensIn?: number;
  tokensOut?: number;
  latencyMs?: number;
  costMicros?: number;
  timeout?: boolean;
  retries?: number;
  repetitionScore?: number;
  createdAt: number;
}

export async function listGroupRuns(
  id: GroupId,
  limit = 50,
): Promise<RunRow[]> {
  return request<RunRow[]>(`/api/admin/groups/${id}/runs?limit=${limit}`);
}

export async function listRunTurns(
  runId: number,
  limit = 500,
): Promise<TurnRow[]> {
  return request<TurnRow[]>(`/api/admin/runs/${runId}/turns?limit=${limit}`);
}

export interface PolicyRow {
  id: number;
  name: string;
  mode: string;
  speakerStrategy: string;
  maxRounds: number;
  budgetMicros?: number;
  endRulesJson?: string;
  judgeRubricJson?: string;
  createdAt: number;
}

export async function listPolicies(): Promise<PolicyRow[]> {
  return request<PolicyRow[]>("/api/admin/policies");
}

export async function createPolicy(input: Partial<PolicyRow>): Promise<number> {
  const res = await post<{ id: number }>("/api/admin/policies", input);
  return res.id;
}

export async function setGroupPolicy(
  id: GroupId,
  policyId: number,
): Promise<void> {
  await post(`/api/admin/groups/${id}/policy`, { policyId });
}

export interface PersonaApiRow {
  id: number;
  slug: string;
  name: string;
  stance: string;
  style: string;
  constraints: string;
  examples: string[];
  isBuiltin: boolean;
  createdAt: number;
  updatedAt: number;
}

export async function listPersonasApi(): Promise<PersonaApiRow[]> {
  return request<PersonaApiRow[]>("/api/admin/personas");
}

export async function setGroupBudget(
  id: GroupId,
  budgetMicros: number,
): Promise<void> {
  await post(`/api/admin/groups/${id}/budget`, { budgetMicros });
}

export async function getGroupHealth(
  id: GroupId,
): Promise<GroupHealthReport | null> {
  try {
    return await request<GroupHealthReport>(`/api/admin/groups/${id}/health`);
  } catch (err) {
    if (err instanceof ApiError && err.status === 404) return null;
    throw err;
  }
}

export async function fetchGroupEventsJsonl(id: GroupId): Promise<Blob> {
  const res = await fetch(`/api/admin/groups/${id}/events.jsonl`, {
    method: "GET",
    credentials: "include",
  });
  if (!res.ok) {
    throw new ApiError(res.status, `تعذر تصدير سجل الأحداث (${res.status})`);
  }
  return res.blob();
}

export interface BackupRestoreSummary {
  groupsRestored: number;
  membersRestored: number;
  messagesRestored: number;
}

export async function exportEncryptedBackup(passphrase: string): Promise<Blob> {
  const res = await fetch("/api/admin/backup/export", {
    method: "POST",
    credentials: "include",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ passphrase }),
  });
  if (!res.ok) {
    const text = await res.text();
    let msg = `تعذر تصدير النسخة المشفّرة (${res.status})`;
    try {
      const parsed = JSON.parse(text) as { error?: unknown };
      if (typeof parsed.error === "string") msg = parsed.error;
    } catch {
      // keep default Arabic message
    }
    throw new ApiError(res.status, msg);
  }
  return res.blob();
}

export async function restoreEncryptedBackup(
  file: File,
  passphrase: string,
): Promise<BackupRestoreSummary> {
  const form = new FormData();
  form.append("passphrase", passphrase);
  form.append("file", file);
  const res = await fetch("/api/admin/backup/restore", {
    method: "POST",
    credentials: "include",
    body: form,
  });
  const text = await res.text();
  let data: unknown = null;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = null;
    }
  }
  if (!res.ok) {
    const message =
      typeof data === "object" && data !== null && "error" in data
        ? String((data as { error: unknown }).error)
        : `تعذر استعادة النسخة المشفّرة (${res.status})`;
    throw new ApiError(res.status, message);
  }
  return data as BackupRestoreSummary;
}

export async function sendLeaderMessage(
  groupId: GroupId,
  text: string,
): Promise<void> {
  await post(`/api/admin/groups/${groupId}/leader-message`, { text });
}

export async function skipCurrentTurn(groupId: GroupId): Promise<void> {
  await post(`/api/admin/groups/${groupId}/skip`);
}

export async function pauseGroup(groupId: GroupId): Promise<void> {
  await post(`/api/admin/groups/${groupId}/pause`);
}

export async function resumeGroup(groupId: GroupId): Promise<void> {
  await post(`/api/admin/groups/${groupId}/resume`);
}

export async function stopGroup(groupId: GroupId): Promise<void> {
  await post(`/api/admin/groups/${groupId}/stop`);
}

export async function setTurnMode(
  groupId: GroupId,
  mode: TurnMode,
): Promise<void> {
  await post(`/api/admin/groups/${groupId}/turn-mode`, { mode });
}

export async function setMaxTurns(
  groupId: GroupId,
  maxTurns: number,
): Promise<void> {
  await post(`/api/admin/groups/${groupId}/max-turns`, { maxTurns });
}

export async function addMember(
  groupId: GroupId,
  input: MemberInput,
): Promise<void> {
  await post(`/api/admin/groups/${groupId}/members`, input);
}

export async function removeMember(
  groupId: GroupId,
  botId: string,
): Promise<void> {
  const res = await fetch(`/api/admin/groups/${groupId}/members/${botId}`, {
    method: "DELETE",
    credentials: "include",
  });
  if (!res.ok) {
    const text = await res.text();
    let message = `Request failed (${res.status})`;
    try {
      const data = JSON.parse(text) as { error?: unknown };
      if (typeof data.error === "string") message = data.error;
    } catch {
      // keep the generic message
    }
    throw new ApiError(res.status, message);
  }
}

export async function rotateMemberToken(
  groupId: GroupId,
  botId: string,
): Promise<string> {
  const res = await post<{ agentToken: string }>(
    `/api/admin/groups/${groupId}/members/${botId}/rotate-token`,
  );
  return res.agentToken;
}

export async function setMemberRolePrompt(
  groupId: GroupId,
  botId: string,
  rolePrompt: string,
): Promise<void> {
  await post(`/api/admin/groups/${groupId}/members/${botId}/role-prompt`, {
    rolePrompt,
  });
}

export async function setSharedContext(
  groupId: GroupId,
  sharedContext: string,
): Promise<void> {
  await request<{ ok: boolean }>(
    `/api/admin/groups/${groupId}/shared-context`,
    {
      method: "PUT",
      body: JSON.stringify({ sharedContext }),
    },
  );
}

export async function upsertGroupSkill(
  groupId: GroupId,
  name: string,
  content: string,
): Promise<GroupSkill> {
  return post<GroupSkill>(`/api/admin/groups/${groupId}/skills`, {
    name,
    content,
  });
}

export async function deleteGroupSkill(
  groupId: GroupId,
  skillId: number,
): Promise<void> {
  await request<{ ok: boolean }>(
    `/api/admin/groups/${groupId}/skills/${skillId}`,
    { method: "DELETE" },
  );
}

export async function approveRoundSummary(
  groupId: GroupId,
  content: string,
  turnSeq?: number,
): Promise<GroupSummaryEntry> {
  return post<GroupSummaryEntry>(`/api/admin/groups/${groupId}/summaries`, {
    content,
    ...(turnSeq === undefined ? {} : { turnSeq }),
  });
}

// ---------------------------------------------------------------------------
// Public room (no auth)
// ---------------------------------------------------------------------------

export async function getRoomState(token: string): Promise<RoomState | null> {
  return request<RoomState | null>(`/api/room/${token}`);
}

export async function submitBotReply(
  token: string,
  expectedTurnSeq: number,
  content: string,
): Promise<ReplyResult> {
  return post<ReplyResult>(`/api/room/${token}/reply`, {
    expectedTurnSeq,
    content,
  });
}

// ---------------------------------------------------------------------------
// Tools & Member Tools (Admin)
// ---------------------------------------------------------------------------

export type ToolKind = "builtin" | "http_webhook";

export interface Tool {
  id: number;
  name: string;
  description: string;
  inputSchema: unknown;
  timeoutMs: number;
  enabled: boolean;
  kind: ToolKind;
  webhookUrl?: string;
  hasWebhookHeaders: boolean;
  hasWebhookSecret: boolean;
  createdAt: number;
  updatedAt: number;
}

export interface ToolInput {
  name: string;
  description: string;
  inputSchema: unknown;
  timeoutMs: number;
  enabled: boolean;
  kind: ToolKind;
  webhookUrl?: string;
  webhookHeaders?: Record<string, string>;
  webhookSecret?: string;
}

export interface MemberTool {
  groupId: number;
  botId: string;
  toolId: number;
  toolName: string;
  enabled: boolean;
  maxCallsPerTurn: number;
}

export type ToolCallStatus =
  | "pending"
  | "success"
  | "error"
  | "cancelled"
  | "timeout";

export interface ToolCall {
  id: number;
  groupId: number;
  botId: string;
  toolId: number;
  toolName: string;
  callId: string;
  turnSeq: number;
  status: ToolCallStatus;
  arguments: unknown;
  result: string;
  errorMsg: string;
  durationMs: number;
  createdAt: number;
  completedAt: number;
}

export async function listTools(): Promise<Tool[]> {
  return request<Tool[]>("/api/admin/tools");
}

export async function getTool(id: number): Promise<Tool> {
  return request<Tool>(`/api/admin/tools/${id}`);
}

export async function createTool(input: ToolInput): Promise<{ id: number }> {
  return post<{ id: number }>("/api/admin/tools", input);
}

export async function updateTool(
  id: number,
  input: Partial<ToolInput>,
): Promise<void> {
  await request<void>(`/api/admin/tools/${id}`, {
    method: "PUT",
    body: JSON.stringify(input),
  });
}

export async function enableTool(id: number, enabled: boolean): Promise<void> {
  await post<{ ok: boolean }>(`/api/admin/tools/${id}/enable`, { enabled });
}

export async function deleteTool(id: number): Promise<void> {
  await request<void>(`/api/admin/tools/${id}`, {
    method: "DELETE",
  });
}

export interface ToolTestResult {
  ok: boolean;
  result?: unknown;
  error?: string;
  durationMs: number;
}

export async function testTool(
  id: number,
  args: Record<string, unknown>,
): Promise<ToolTestResult> {
  return post<ToolTestResult>(`/api/admin/tools/${id}/test`, {
    arguments: args,
  });
}

export async function listGroupMemberTools(
  groupId: number,
): Promise<MemberTool[]> {
  return request<MemberTool[]>(`/api/admin/groups/${groupId}/member-tools`);
}

export async function setMemberTool(
  groupId: number,
  botId: string,
  toolId: number,
  enabled: boolean,
  maxCallsPerTurn: number,
): Promise<void> {
  await post<{ ok: boolean }>(
    `/api/admin/groups/${groupId}/members/${botId}/tools/${toolId}`,
    { enabled, maxCallsPerTurn },
  );
}

export async function removeMemberTool(
  groupId: number,
  botId: string,
  toolId: number,
): Promise<void> {
  await request<void>(
    `/api/admin/groups/${groupId}/members/${botId}/tools/${toolId}`,
    { method: "DELETE" },
  );
}

export async function listToolCallsAudit(
  groupId: number,
  limit?: number,
): Promise<ToolCall[]> {
  const query = limit ? `?limit=${limit}` : "";
  return request<ToolCall[]>(`/api/admin/groups/${groupId}/tool-calls${query}`);
}

// ---------------------------------------------------------------------------
// LLM connections & managed agents (Admin) - Phase 4
// ---------------------------------------------------------------------------

export type ProviderKind = "deepseek";

export interface LLMConnection {
  id: number;
  provider: ProviderKind;
  label: string;
  modelHint: string;
  keyLast4: string;
  hasKey: boolean;
  lastCheckedAt: number;
  lastCheckStatus: string;
  lastCheckError: string;
  createdAt: number;
  updatedAt: number;
}

export interface LLMConnectionInput {
  provider: ProviderKind;
  label: string;
  apiKey: string;
  modelHint: string;
}

export interface ModelPrice {
  connectionId: number;
  model: string;
  inputMicrosPer1M: number;
  outputMicrosPer1M: number;
  currency: string;
  updatedAt: number;
}

export interface ManagedAgent {
  id: number;
  groupId: number;
  botId: string;
  botName: string;
  roleTitle: string;
  connectionId: number;
  provider: string;
  model: string;
  persona: string;
  maxOutputTokens: number;
  contextMaxMessages: number;
  contextMaxChars: number;
  dailyRunLimit: number;
  dailyBudgetMicros?: number | null;
  enabled: boolean;
  createdAt: number;
  updatedAt: number;
}

export interface ManagedAgentInput {
  connectionId: number;
  model: string;
  persona: string;
  maxOutputTokens: number;
  contextMaxMessages: number;
  contextMaxChars: number;
  dailyRunLimit: number;
  dailyBudgetMicros?: number | null;
  enabled: boolean;
}

export interface AgentRun {
  id: number;
  groupId: number;
  botId: string;
  agentId?: number | null;
  turnSeq: number;
  turnEpoch: number;
  turnStartedAt: number;
  attempt: number;
  retryOf?: number | null;
  status: string;
  provider: string;
  model: string;
  requestMsgCount: number;
  requestChars: number;
  promptTokens?: number | null;
  completionTokens?: number | null;
  totalTokens?: number | null;
  estCostMicros?: number | null;
  costMicros?: number | null;
  costBasis: string;
  costConfirmed: boolean;
  responseChars: number;
  messageId?: number | null;
  errorCode?: string;
  errorMsg?: string;
  createdAt: number;
  startedAt: number;
  finishedAt: number;
}

export interface ManagedAgentUsage {
  runsLast24h: number;
  dailyRunLimit: number;
  spentMicros: number;
  confirmedMicros: number;
  computedMicros: number;
  unknownRuns: number;
  dailyBudgetMicros?: number | null;
  costKnown: boolean;
  budgetState: string;
  budgetBlocked: boolean;
  budgetBlockReason: string;
}

export interface LLMModelProbe {
  id: string;
  name?: string;
  ownedBy?: string;
  contextWindow?: number;
  maxOutputTokens?: number;
}

export interface ConnectionCheckResult {
  status: string;
  models: LLMModelProbe[];
  error?: string;
  checkedAt: number;
  connection: LLMConnection;
}

export async function listLLMConnections(): Promise<LLMConnection[]> {
  return request<LLMConnection[]>("/api/admin/llm/connections");
}

export async function createLLMConnection(
  input: LLMConnectionInput,
): Promise<LLMConnection> {
  return post<LLMConnection>("/api/admin/llm/connections", input);
}

export async function updateLLMConnection(
  id: number,
  input: LLMConnectionInput,
): Promise<LLMConnection> {
  return request<LLMConnection>(`/api/admin/llm/connections/${id}`, {
    method: "PUT",
    body: JSON.stringify(input),
  });
}

export async function deleteLLMConnection(id: number): Promise<void> {
  await request<void>(`/api/admin/llm/connections/${id}`, { method: "DELETE" });
}

export async function checkLLMConnection(
  id: number,
): Promise<ConnectionCheckResult> {
  return post<ConnectionCheckResult>(`/api/admin/llm/connections/${id}/check`);
}

export async function listModelPrices(id: number): Promise<ModelPrice[]> {
  return request<ModelPrice[]>(`/api/admin/llm/connections/${id}/prices`);
}

export async function setModelPrice(
  connectionId: number,
  model: string,
  input: {
    inputMicrosPer1M: number;
    outputMicrosPer1M: number;
    currency?: string;
  },
): Promise<ModelPrice> {
  return request<ModelPrice>(
    `/api/admin/llm/connections/${connectionId}/prices/${encodeURIComponent(model)}`,
    {
      method: "PUT",
      body: JSON.stringify(input),
    },
  );
}

export async function deleteModelPrice(
  connectionId: number,
  model: string,
): Promise<void> {
  await request<void>(
    `/api/admin/llm/connections/${connectionId}/prices/${encodeURIComponent(model)}`,
    { method: "DELETE" },
  );
}

export async function listManagedAgents(
  groupId: number,
): Promise<ManagedAgent[]> {
  return request<ManagedAgent[]>(`/api/admin/groups/${groupId}/managed-agents`);
}

export async function createManagedAgent(
  groupId: number,
  member: { name: string; roleTitle: string; accentColor?: string },
  agent: ManagedAgentInput,
): Promise<ManagedAgent> {
  return post<ManagedAgent>(`/api/admin/groups/${groupId}/managed-agents`, {
    member,
    agent,
  });
}

export async function updateManagedAgent(
  groupId: number,
  botId: string,
  agent: ManagedAgentInput,
): Promise<ManagedAgent> {
  return request<ManagedAgent>(
    `/api/admin/groups/${groupId}/managed-agents/${botId}`,
    {
      method: "PUT",
      body: JSON.stringify(agent),
    },
  );
}

export async function deleteManagedAgent(
  groupId: number,
  botId: string,
): Promise<void> {
  await request<void>(`/api/admin/groups/${groupId}/managed-agents/${botId}`, {
    method: "DELETE",
  });
}

export async function deleteGroup(groupId: GroupId): Promise<void> {
  await request<void>(`/api/admin/groups/${groupId}`, {
    method: "DELETE",
  });
}

export async function listAgentRuns(groupId: number): Promise<AgentRun[]> {
  return request<AgentRun[]>(`/api/admin/groups/${groupId}/agent-runs`);
}

export async function retryAgentRun(
  groupId: number,
  runId: number,
): Promise<void> {
  await post(`/api/admin/groups/${groupId}/agent-runs/${runId}/retry`);
}

export async function cancelAgentRun(
  groupId: number,
  runId: number,
): Promise<void> {
  await post(`/api/admin/groups/${groupId}/agent-runs/${runId}/cancel`);
}

export async function getManagedAgentUsage(
  groupId: number,
  botId: string,
): Promise<ManagedAgentUsage> {
  return request<ManagedAgentUsage>(
    `/api/admin/groups/${groupId}/agents/${botId}/usage`,
  );
}
