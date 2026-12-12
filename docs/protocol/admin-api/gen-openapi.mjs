// Generates docs/protocol/admin-api/openapi.json.
//
// Route coverage comes from internal/server/server.go so a new handler can
// never be silently missing from the contract; everything else (schemas,
// request bodies, response wiring) is declared here by hand.
//
//   node docs/protocol/admin-api/gen-openapi.mjs
//
// The Go test TestAdminAPIContractCoversEveryRoute fails when the output is
// stale, and TestAdminAPISpecMatchesServerResponses validates live payloads
// against the schemas below.
import fs from "node:fs";
import path from "node:path";

const here = import.meta.dirname;
const repoRoot = path.join(here, "..", "..", "..");
const serverGo = fs.readFileSync(
  path.join(repoRoot, "internal", "server", "server.go"),
  "utf8",
);

/** Routes registered by Server.routes, in source order. */
const routes = [];
for (const line of serverGo.split("\n")) {
  const m = line.match(/s\.mux\.HandleFunc\("([A-Z]+) ([^"]+)"/);
  if (m) {
    routes.push({ method: m[1], path: m[2] });
    continue;
  }
  // Method-less registrations ("/healthz") answer every verb; Go's ServeMux
  // treats them as an all-methods pattern, but the contract only promises GET.
  const bare = line.match(/s\.mux\.HandleFunc\("(\/[^"]+)"/);
  if (bare) routes.push({ method: "GET", path: bare[1] });
}

// Routes registered by Server.routes that are deliberately outside this
// contract. internal/server/admin_api_contract_test.go holds the same list and
// fails the build if the two disagree.
const OUT_OF_CONTRACT = {
  "GET /metrics":
    "operator-only Prometheus probe guarded by a bearer token; not part of the admin or room surface a mobile client can use",
};
const isOutOfContract = (method, p) => Boolean(OUT_OF_CONTRACT[`${method} ${p}`]);

const tag = (p) => {
  if (p.startsWith("/healthz")) return "Health";
  if (p.startsWith("/api/auth")) return "Auth";
  if (p.startsWith("/api/room")) return "Public room";
  if (p.includes("/managed-agents")) return "Managed agents";
  if (p.includes("/agent-runs") || p.includes("/agents/")) return "Agent runs";
  if (p.includes("/llm/")) return "LLM connections";
  if (p.includes("/tools") || p.includes("tool-calls")) return "Tools";
  if (p.includes("/personas")) return "Personas";
  if (p.includes("/templates")) return "Templates";
  if (p.includes("/policies") || p.includes("/policy")) return "Policies";
  if (p.includes("/runs") || p.includes("/turn-mode")) return "Runs and turns";
  if (p.includes("/backup") || p.includes("/sessions")) return "Operations";
  if (p.includes("/members") && !p.endsWith("/members")) return "Members";
  if (p.startsWith("/api/admin/groups")) return "Groups";
  return "Admin";
};

const operationId = (method, p) => {
  const cleaned = p
    .replace(/^\/api\//, "")
    .replace(/[{}]/g, "")
    .replace(/[^a-zA-Z0-9]+/g, "_")
    .replace(/_+$/, "");
  return `${method.toLowerCase()}_${cleaned}`;
};

const ok = (schema) => ({
  description: "Success.",
  content: { "application/json": { schema } },
});
const ref = (name) => ({ $ref: `#/components/schemas/${name}` });
const refResponse = (name) => ({ $ref: `#/components/responses/${name}` });

const jsonBody = (schema, required = true) => ({
  required,
  content: { "application/json": { schema } },
});

/**
 * Explicit contract per operation. Anything missing here falls back to a bare
 * 200 with no schema, which TestAdminAPISpecIntegrity flags via the
 * `x-undocumented-response` marker.
 */
const ops = {
  "GET /healthz": {
    security: [],
    summary: "Liveness probe.",
    responses: {
      200: { description: "Plain-text `ok`.", content: { "text/plain": { schema: { type: "string", const: "ok\n" } } } },
    },
  },

  "POST /api/auth/login": {
    security: [],
    summary: "Exchange the admin password for a signed session cookie.",
    description:
      "Sets an HttpOnly, SameSite=Strict `botlink_admin` cookie. Failures are throttled per IP and server-wide; a throttled response carries `Retry-After`.",
    requestBody: jsonBody({
      type: "object",
      additionalProperties: false,
      required: ["password"],
      properties: { password: { type: "string", minLength: 1 } },
    }),
    responses: {
      200: ok(ref("OkResponse")),
      401: refResponse("Unauthorized"),
      429: refResponse("RateLimited"),
      503: refResponse("ServiceUnavailable"),
    },
  },
  "POST /api/auth/logout": {
    summary: "Revoke the current session and clear the cookie.",
    responses: { 200: ok(ref("OkResponse")), 403: refResponse("Forbidden") },
  },
  "GET /api/auth/me": {
    security: [],
    summary: "Report whether the caller holds a valid session.",
    responses: { 200: ok(ref("AuthMe")) },
  },

  "GET /api/room/{token}": {
    security: [],
    summary: "Poll the public room state for one agent token.",
    description:
      "Returns `null` with HTTP 200 for an unknown token. Supports `If-None-Match` and answers 304 when nothing visible changed. Governed by Protocol v1.",
    responses: {
      200: {
        description: "Room state, or `null` for an unknown token.",
        content: {
          "application/json": {
            schema: { oneOf: [{ type: "null" }, ref("RoomState")] },
          },
        },
      },
      429: refResponse("RateLimited"),
    },
  },
  "POST /api/room/{token}/reply": {
    security: [],
    summary: "Submit a bot reply with an atomic expectedTurnSeq check.",
    requestBody: jsonBody({
      type: "object",
      additionalProperties: false,
      required: ["expectedTurnSeq", "content"],
      properties: {
        expectedTurnSeq: { type: "integer", minimum: 0 },
        content: { type: "string", maxLength: 65536 },
      },
    }),
    responses: { 200: ok(ref("ReplyResult")), 429: refResponse("RateLimited") },
  },
  "POST /api/room/{token}/note": {
    security: [],
    summary: "Post a shared note from a bot.",
    requestBody: jsonBody({
      type: "object",
      additionalProperties: false,
      required: ["content"],
      properties: { content: { type: "string", maxLength: 65536 } },
    }),
    responses: { 200: ok(ref("OkResponse")), 429: refResponse("RateLimited") },
  },
  "POST /api/room/{token}/tool-call": {
    security: [],
    summary: "Execute an assigned tool (idempotent per callId and turn).",
    requestBody: jsonBody({
      type: "object",
      additionalProperties: false,
      required: ["callId", "name", "arguments"],
      properties: {
        callId: { type: "string", minLength: 1, maxLength: 128 },
        name: { type: "string", minLength: 1, maxLength: 64 },
        arguments: {},
      },
    }),
    responses: { 200: ok(ref("ToolCallResult")), 429: refResponse("RateLimited") },
  },
  "GET /api/room/{token}/events": {
    security: [],
    summary: "Subscribe to room change notifications (SSE).",
    description:
      "Emits `ready`, `change` and heartbeat comments. The stream carries the group id only — never tokens or message content.",
    responses: {
      200: {
        description: "Server-sent event stream.",
        content: { "text/event-stream": { schema: { type: "string" } } },
      },
      429: refResponse("RateLimited"),
    },
  },

  "GET /api/admin/groups": {
    summary: "List every group with its counters.",
    responses: { 200: ok(ref("GroupSummaryList")), 401: refResponse("Unauthorized") },
  },
  "POST /api/admin/groups": {
    summary: "Create a group with 2–10 members.",
    requestBody: jsonBody(ref("CreateGroupRequest")),
    responses: {
      201: ok(ref("CreateGroupResponse")),
      400: refResponse("BadRequest"),
      401: refResponse("Unauthorized"),
    },
  },
  "GET /api/admin/groups/{id}": {
    summary: "Read one group with members and a page of messages.",
    description:
      "Supports `after_id` for delta polling, `before_id` for history paging and `limit` (default 100, capped at 200; a larger value falls back to 100). Answers 304 on `If-None-Match`.",
    parameters: [
      { $ref: "#/components/parameters/AfterId" },
      { $ref: "#/components/parameters/BeforeId" },
      { $ref: "#/components/parameters/Limit" },
    ],
    responses: {
      200: ok(ref("GroupDetail")),
      304: { description: "Not modified." },
      400: refResponse("BadRequest"),
      401: refResponse("Unauthorized"),
      404: refResponse("NotFound"),
    },
  },
  "DELETE /api/admin/groups/{id}": {
    summary: "Delete a group and everything it owns.",
    description: "Destructive and irreversible; the UI must confirm first.",
    responses: {
      200: ok(ref("OkResponse")),
      400: refResponse("BadRequest"),
      401: refResponse("Unauthorized"),
      404: refResponse("NotFound"),
    },
  },
  "GET /api/admin/groups/{id}/health": {
    summary: "Per-member health, latency and cooldown report.",
    responses: {
      200: ok(ref("GroupHealthReport")),
      401: refResponse("Unauthorized"),
      404: refResponse("NotFound"),
    },
  },
  "GET /api/admin/groups/{id}/runs": {
    summary: "List runs of a group, newest first.",
    parameters: [{ $ref: "#/components/parameters/Limit" }],
    responses: { 200: ok(ref("RunRowList")), 401: refResponse("Unauthorized") },
  },
  "GET /api/admin/runs/{runId}/turns": {
    summary: "List the recorded turns of one run.",
    parameters: [
      { name: "runId", in: "path", required: true, schema: { type: "integer", minimum: 1 } },
      { $ref: "#/components/parameters/Limit" },
    ],
    responses: {
      200: ok(ref("TurnRowList")),
      400: refResponse("BadRequest"),
      401: refResponse("Unauthorized"),
    },
  },
  "POST /api/admin/groups/{id}/budget": {
    summary: "Set the per-run cost ceiling in micro-USD (0 = unlimited).",
    requestBody: jsonBody({
      type: "object",
      additionalProperties: false,
      required: ["budgetMicros"],
      properties: { budgetMicros: { type: "integer", minimum: 0 } },
    }),
    responses: { 200: ok(ref("OkResponse")), 400: refResponse("BadRequest"), 401: refResponse("Unauthorized") },
  },
  "POST /api/admin/groups/{id}/policy": {
    summary: "Attach a conversation policy (0 detaches).",
    requestBody: jsonBody({
      type: "object",
      additionalProperties: false,
      required: ["policyId"],
      properties: { policyId: { type: "integer", minimum: 0 } },
    }),
    responses: { 200: ok(ref("OkResponse")), 400: refResponse("BadRequest"), 401: refResponse("Unauthorized") },
  },
  "POST /api/admin/groups/{id}/moderate-stop": {
    summary: "Let the policy moderator decide whether to stop the run.",
    responses: { 200: ok(ref("OkResponse")), 400: refResponse("BadRequest"), 401: refResponse("Unauthorized") },
  },
  "GET /api/admin/policies": {
    summary: "List conversation policies.",
    responses: { 200: ok(ref("PolicyRowList")), 401: refResponse("Unauthorized") },
  },
  "POST /api/admin/policies": {
    summary: "Create a conversation policy.",
    requestBody: jsonBody(ref("PolicyRow")),
    responses: { 201: ok(ref("CreateIdResponse")), 400: refResponse("BadRequest"), 401: refResponse("Unauthorized") },
  },
  "GET /api/admin/templates": {
    summary: "List built-in group templates.",
    parameters: [
      {
        name: "locale",
        in: "query",
        required: false,
        schema: { type: "string", enum: ["ar", "en"] },
      },
      { name: "category", in: "query", required: false, schema: { type: "string" } },
    ],
    responses: { 200: ok(ref("GroupTemplateList")), 401: refResponse("Unauthorized") },
  },
  "GET /api/admin/templates/{slug}": {
    summary: "Read one template by slug.",
    responses: {
      200: ok(ref("GroupTemplate")),
      401: refResponse("Unauthorized"),
      404: refResponse("NotFound"),
    },
  },
  "POST /api/admin/groups/from-template": {
    summary: "Create a group from a built-in template.",
    requestBody: jsonBody(ref("CreateGroupFromTemplateRequest")),
    responses: {
      201: ok(ref("CreatedFromTemplate")),
      400: refResponse("BadRequest"),
      401: refResponse("Unauthorized"),
    },
  },
  "GET /api/admin/personas": {
    summary: "List personas (built-in and custom).",
    responses: { 200: ok(ref("PersonaRowList")), 401: refResponse("Unauthorized") },
  },
  "POST /api/admin/personas": {
    summary: "Create a persona.",
    requestBody: jsonBody(ref("PersonaRow")),
    responses: { 201: ok(ref("CreateIdResponse")), 400: refResponse("BadRequest"), 401: refResponse("Unauthorized") },
  },
  "GET /api/admin/personas/{id}": {
    summary: "Read one persona.",
    responses: { 200: ok(ref("PersonaRow")), 401: refResponse("Unauthorized"), 404: refResponse("NotFound") },
  },
  "PATCH /api/admin/personas/{id}": {
    summary: "Update a persona.",
    requestBody: jsonBody(ref("PersonaRow")),
    responses: { 200: ok(ref("OkResponse")), 400: refResponse("BadRequest"), 401: refResponse("Unauthorized"), 404: refResponse("NotFound") },
  },
  "DELETE /api/admin/personas/{id}": {
    summary: "Delete a custom persona.",
    responses: { 200: ok(ref("OkResponse")), 401: refResponse("Unauthorized"), 404: refResponse("NotFound") },
  },
  "GET /api/admin/groups/{id}/events.jsonl": {
    summary: "Export the group event log as newline-delimited JSON.",
    responses: {
      200: {
        description: "NDJSON export (secrets redacted).",
        content: { "application/x-ndjson": { schema: { type: "string" } } },
      },
      401: refResponse("Unauthorized"),
      404: refResponse("NotFound"),
    },
  },
  "GET /api/admin/groups/{id}/events": {
    summary: "Subscribe to admin group change notifications (SSE).",
    description:
      "Frames: `ready` once, then `change` per group mutation, `: ping` every 20s, `unauthorized` when the session is revoked. The stream ends after 2 minutes; clients reconnect.",
    responses: {
      200: {
        description: "Server-sent event stream.",
        content: { "text/event-stream": { schema: { type: "string" } } },
      },
      401: refResponse("Unauthorized"),
      503: refResponse("ServiceUnavailable"),
    },
  },
  "POST /api/admin/groups/{id}/leader-message": {
    summary: "Send a leader message into the conversation.",
    requestBody: jsonBody({
      type: "object",
      additionalProperties: false,
      required: ["text"],
      properties: { text: { type: "string", minLength: 1, maxLength: 3000 } },
    }),
    responses: { 200: ok(ref("OkResponse")), 400: refResponse("BadRequest"), 401: refResponse("Unauthorized") },
  },
  "POST /api/admin/groups/{id}/skip": {
    summary: "Skip the current turn.",
    responses: { 200: ok(ref("OkResponse")), 400: refResponse("BadRequest"), 401: refResponse("Unauthorized") },
  },
  "POST /api/admin/groups/{id}/pause": {
    summary: "Pause the group.",
    responses: { 200: ok(ref("OkResponse")), 400: refResponse("BadRequest"), 401: refResponse("Unauthorized") },
  },
  "POST /api/admin/groups/{id}/resume": {
    summary: "Resume a paused group.",
    responses: { 200: ok(ref("OkResponse")), 400: refResponse("BadRequest"), 401: refResponse("Unauthorized") },
  },
  "POST /api/admin/groups/{id}/stop": {
    summary: "Stop the group (kill switch).",
    description: "Terminal for the current run; the UI must confirm first.",
    responses: { 200: ok(ref("OkResponse")), 400: refResponse("BadRequest"), 401: refResponse("Unauthorized") },
  },
  "POST /api/admin/groups/{id}/turn-mode": {
    summary: "Change the turn mode of a group.",
    requestBody: jsonBody({
      type: "object",
      additionalProperties: false,
      required: ["mode"],
      properties: { mode: ref("TurnMode") },
    }),
    responses: { 200: ok(ref("OkResponse")), 400: refResponse("BadRequest"), 401: refResponse("Unauthorized") },
  },
  "POST /api/admin/groups/{id}/max-turns": {
    summary: "Change the turn ceiling of a group.",
    requestBody: jsonBody({
      type: "object",
      additionalProperties: false,
      required: ["maxTurns"],
      properties: { maxTurns: { type: "integer", minimum: 1, maximum: 500 } },
    }),
    responses: { 200: ok(ref("OkResponse")), 400: refResponse("BadRequest"), 401: refResponse("Unauthorized") },
  },
  "POST /api/admin/groups/{id}/members": {
    summary: "Add a member to a group.",
    requestBody: jsonBody(ref("MemberInput")),
    responses: { 200: ok(ref("OkResponse")), 400: refResponse("BadRequest"), 401: refResponse("Unauthorized") },
  },
  "DELETE /api/admin/groups/{id}/members/{botId}": {
    summary: "Remove a member from a group.",
    responses: { 200: ok(ref("OkResponse")), 401: refResponse("Unauthorized"), 404: refResponse("NotFound") },
  },
  "POST /api/admin/groups/{id}/members/{botId}/rotate-token": {
    summary: "Rotate an agent token and return the new value once.",
    responses: {
      200: ok(ref("RotateTokenResponse")),
      401: refResponse("Unauthorized"),
      404: refResponse("NotFound"),
    },
  },
  "POST /api/admin/groups/{id}/members/{botId}/role-prompt": {
    summary: "Set the role prompt of one member.",
    requestBody: jsonBody({
      type: "object",
      additionalProperties: false,
      required: ["rolePrompt"],
      properties: { rolePrompt: { type: "string", maxLength: 1000 } },
    }),
    responses: { 200: ok(ref("OkResponse")), 400: refResponse("BadRequest"), 401: refResponse("Unauthorized") },
  },
  "PUT /api/admin/groups/{id}/shared-context": {
    summary: "Replace the shared context every member reads.",
    requestBody: jsonBody({
      type: "object",
      additionalProperties: false,
      required: ["sharedContext"],
      properties: { sharedContext: { type: "string", maxLength: 4000 } },
    }),
    responses: { 200: ok(ref("OkResponse")), 400: refResponse("BadRequest"), 401: refResponse("Unauthorized") },
  },
  "POST /api/admin/groups/{id}/skills": {
    summary: "Create or update a group skill by name.",
    requestBody: jsonBody({
      type: "object",
      additionalProperties: false,
      required: ["name", "content"],
      properties: {
        name: { type: "string", minLength: 1, maxLength: 80 },
        content: { type: "string", minLength: 1, maxLength: 2000 },
      },
    }),
    responses: { 200: ok(ref("GroupSkill")), 400: refResponse("BadRequest"), 401: refResponse("Unauthorized") },
  },
  "DELETE /api/admin/groups/{id}/skills/{skillId}": {
    summary: "Delete a group skill.",
    parameters: [
      { name: "skillId", in: "path", required: true, schema: { type: "integer", minimum: 1 } },
    ],
    responses: { 200: ok(ref("OkResponse")), 401: refResponse("Unauthorized"), 404: refResponse("NotFound") },
  },
  "POST /api/admin/groups/{id}/summaries": {
    summary: "Approve a round summary.",
    requestBody: jsonBody({
      type: "object",
      additionalProperties: false,
      required: ["content"],
      properties: {
        content: { type: "string", minLength: 1, maxLength: 2000 },
        turnSeq: { type: "integer", minimum: 0 },
      },
    }),
    responses: { 200: ok(ref("GroupSummaryEntry")), 400: refResponse("BadRequest"), 401: refResponse("Unauthorized") },
  },
  "POST /api/admin/sessions/revoke-all": {
    summary: "Revoke every admin session, including this one.",
    responses: { 200: ok(ref("OkResponse")), 403: refResponse("Forbidden") },
  },
  "POST /api/admin/backup/export": {
    summary: "Export an encrypted backup archive.",
    requestBody: jsonBody({
      type: "object",
      additionalProperties: false,
      required: ["passphrase"],
      properties: { passphrase: { type: "string", minLength: 1 } },
    }),
    responses: {
      200: {
        description: "Encrypted backup archive.",
        content: { "application/octet-stream": { schema: { type: "string", format: "binary" } } },
      },
      400: refResponse("BadRequest"),
      401: refResponse("Unauthorized"),
    },
  },
  "POST /api/admin/backup/restore": {
    summary: "Restore from an encrypted backup archive.",
    requestBody: {
      required: true,
      content: {
        "multipart/form-data": {
          schema: {
            type: "object",
            additionalProperties: false,
            required: ["passphrase", "file"],
            properties: {
              passphrase: { type: "string", minLength: 1 },
              file: { type: "string", format: "binary" },
            },
          },
        },
      },
    },
    responses: {
      200: ok(ref("BackupRestoreSummary")),
      400: refResponse("BadRequest"),
      401: refResponse("Unauthorized"),
    },
  },
  "GET /api/admin/tools": {
    summary: "List tools.",
    responses: { 200: ok(ref("ToolList")), 401: refResponse("Unauthorized") },
  },
  "POST /api/admin/tools": {
    summary: "Create a tool.",
    requestBody: jsonBody(ref("ToolInput")),
    responses: { 201: ok(ref("CreateIdResponse")), 400: refResponse("BadRequest"), 401: refResponse("Unauthorized") },
  },
  "GET /api/admin/tools/{toolId}": {
    summary: "Read one tool.",
    responses: { 200: ok(ref("Tool")), 401: refResponse("Unauthorized"), 404: refResponse("NotFound") },
  },
  "PUT /api/admin/tools/{toolId}": {
    summary: "Update a tool.",
    requestBody: jsonBody(ref("ToolInput")),
    responses: { 200: ok(ref("OkResponse")), 400: refResponse("BadRequest"), 401: refResponse("Unauthorized"), 404: refResponse("NotFound") },
  },
  "DELETE /api/admin/tools/{toolId}": {
    summary: "Delete a tool.",
    responses: { 200: ok(ref("OkResponse")), 401: refResponse("Unauthorized"), 404: refResponse("NotFound") },
  },
  "POST /api/admin/tools/{toolId}/enable": {
    summary: "Enable or disable a tool.",
    requestBody: jsonBody({
      type: "object",
      additionalProperties: false,
      required: ["enabled"],
      properties: { enabled: { type: "boolean" } },
    }),
    responses: { 200: ok(ref("OkResponse")), 400: refResponse("BadRequest"), 401: refResponse("Unauthorized") },
  },
  "POST /api/admin/tools/{toolId}/test": {
    summary: "Invoke a tool with test arguments.",
    requestBody: jsonBody({
      type: "object",
      additionalProperties: false,
      required: ["arguments"],
      properties: { arguments: { type: "object", additionalProperties: true } },
    }),
    responses: { 200: ok(ref("ToolTestResult")), 400: refResponse("BadRequest"), 401: refResponse("Unauthorized") },
  },
  "GET /api/admin/groups/{id}/member-tools": {
    summary: "List the tool grants of every member of a group.",
    responses: { 200: ok(ref("MemberToolList")), 401: refResponse("Unauthorized") },
  },
  "POST /api/admin/groups/{id}/members/{botId}/tools/{toolId}": {
    summary: "Grant or update a member tool.",
    requestBody: jsonBody({
      type: "object",
      additionalProperties: false,
      required: ["enabled", "maxCallsPerTurn"],
      properties: {
        enabled: { type: "boolean" },
        maxCallsPerTurn: { type: "integer", minimum: 0 },
      },
    }),
    responses: { 200: ok(ref("OkResponse")), 400: refResponse("BadRequest"), 401: refResponse("Unauthorized") },
  },
  "DELETE /api/admin/groups/{id}/members/{botId}/tools/{toolId}": {
    summary: "Revoke a member tool.",
    responses: { 200: ok(ref("OkResponse")), 401: refResponse("Unauthorized"), 404: refResponse("NotFound") },
  },
  "GET /api/admin/groups/{id}/tool-calls": {
    summary: "Read the tool-call audit log of a group.",
    parameters: [{ $ref: "#/components/parameters/Limit" }],
    responses: { 200: ok(ref("ToolCallList")), 401: refResponse("Unauthorized") },
  },
  "GET /api/admin/groups/{id}/managed-agents": {
    summary: "List managed agents of a group.",
    responses: { 200: ok(ref("ManagedAgentList")), 401: refResponse("Unauthorized") },
  },
  "POST /api/admin/groups/{id}/managed-agents": {
    summary: "Create a managed member and its agent configuration.",
    requestBody: jsonBody(ref("CreateManagedAgentRequest")),
    responses: { 200: ok(ref("ManagedAgent")), 400: refResponse("BadRequest"), 401: refResponse("Unauthorized") },
  },
  "PUT /api/admin/groups/{id}/managed-agents/{botId}": {
    summary: "Update a managed agent.",
    requestBody: jsonBody(ref("ManagedAgentInput")),
    responses: { 200: ok(ref("ManagedAgent")), 400: refResponse("BadRequest"), 401: refResponse("Unauthorized"), 404: refResponse("NotFound") },
  },
  "DELETE /api/admin/groups/{id}/managed-agents/{botId}": {
    summary: "Delete a managed agent and its member.",
    responses: { 200: ok(ref("OkResponse")), 401: refResponse("Unauthorized"), 404: refResponse("NotFound") },
  },
  "GET /api/admin/groups/{id}/agent-runs": {
    summary: "List provider runs of the managed agents in a group.",
    responses: { 200: ok(ref("AgentRunList")), 401: refResponse("Unauthorized") },
  },
  "POST /api/admin/groups/{id}/agent-runs/{runId}/retry": {
    summary: "Retry a failed managed-agent run.",
    parameters: [
      { name: "runId", in: "path", required: true, schema: { type: "integer", minimum: 1 } },
    ],
    responses: { 200: ok(ref("OkResponse")), 400: refResponse("BadRequest"), 401: refResponse("Unauthorized"), 404: refResponse("NotFound") },
  },
  "POST /api/admin/groups/{id}/agent-runs/{runId}/cancel": {
    summary: "Cancel a pending managed-agent run.",
    parameters: [
      { name: "runId", in: "path", required: true, schema: { type: "integer", minimum: 1 } },
    ],
    responses: { 200: ok(ref("OkResponse")), 400: refResponse("BadRequest"), 401: refResponse("Unauthorized"), 404: refResponse("NotFound") },
  },
  "GET /api/admin/groups/{id}/agents/{botId}/usage": {
    summary: "Read the daily usage and budget state of one managed agent.",
    responses: { 200: ok(ref("ManagedAgentUsage")), 401: refResponse("Unauthorized"), 404: refResponse("NotFound") },
  },
  "GET /api/admin/llm/connections": {
    summary: "List LLM connections (keys never returned).",
    responses: { 200: ok(ref("LLMConnectionList")), 401: refResponse("Unauthorized") },
  },
  "POST /api/admin/llm/connections": {
    summary: "Create an LLM connection.",
    requestBody: jsonBody(ref("LLMConnectionInput")),
    responses: { 200: ok(ref("LLMConnection")), 400: refResponse("BadRequest"), 401: refResponse("Unauthorized") },
  },
  "PUT /api/admin/llm/connections/{id}": {
    summary: "Update an LLM connection (empty apiKey keeps the stored key).",
    requestBody: jsonBody(ref("LLMConnectionInput")),
    responses: { 200: ok(ref("LLMConnection")), 400: refResponse("BadRequest"), 401: refResponse("Unauthorized"), 404: refResponse("NotFound") },
  },
  "DELETE /api/admin/llm/connections/{id}": {
    summary: "Delete an LLM connection.",
    responses: { 200: ok(ref("OkResponse")), 401: refResponse("Unauthorized"), 404: refResponse("NotFound") },
  },
  "POST /api/admin/llm/connections/{id}/check": {
    summary: "Probe a connection and list the models it exposes.",
    responses: { 200: ok(ref("ConnectionCheckResult")), 401: refResponse("Unauthorized"), 404: refResponse("NotFound") },
  },
  "GET /api/admin/llm/connections/{id}/prices": {
    summary: "List stored model prices of a connection.",
    responses: { 200: ok(ref("ModelPriceList")), 401: refResponse("Unauthorized") },
  },
  "PUT /api/admin/llm/connections/{id}/prices/{model}": {
    summary: "Set the price of one model.",
    parameters: [
      { name: "model", in: "path", required: true, schema: { type: "string" } },
    ],
    requestBody: jsonBody({
      type: "object",
      additionalProperties: false,
      required: ["inputMicrosPer1M", "outputMicrosPer1M"],
      properties: {
        inputMicrosPer1M: { type: "integer", minimum: 0 },
        outputMicrosPer1M: { type: "integer", minimum: 0 },
        currency: { type: "string" },
      },
    }),
    responses: { 200: ok(ref("ModelPrice")), 400: refResponse("BadRequest"), 401: refResponse("Unauthorized") },
  },
  "DELETE /api/admin/llm/connections/{id}/prices/{model}": {
    summary: "Delete a stored model price.",
    parameters: [
      { name: "model", in: "path", required: true, schema: { type: "string" } },
    ],
    responses: { 200: ok(ref("OkResponse")), 401: refResponse("Unauthorized"), 404: refResponse("NotFound") },
  },
};

// ---------------------------------------------------------------------------
// Paths
// ---------------------------------------------------------------------------

const paths = {};
const unmapped = [];
for (const { method, path: p } of routes) {
  if (isOutOfContract(method, p)) continue;
  const key = `${method} ${p}`;
  const spec = ops[key];
  if (!spec) {
    unmapped.push(key);
    continue;
  }
  const params = [...p.matchAll(/\{(\w+)\}/g)].map((m) => ({
    name: m[1],
    in: "path",
    required: true,
    schema:
      m[1] === "botId" || m[1] === "slug"
        ? { type: "string" }
        : m[1] === "model"
          ? { type: "string" }
          : { type: "integer", minimum: 1 },
  }));
  const declared = (spec.parameters ?? []).filter((x) => !x.$ref);
  const merged = [...params, ...declared];
  paths[p] ??= {};
  paths[p][method.toLowerCase()] = {
    operationId: operationId(method, p),
    tags: [tag(p)],
    ...(spec.security ? { security: spec.security } : {}),
    summary: spec.summary,
    ...(spec.description ? { description: spec.description } : {}),
    ...(merged.length ? { parameters: merged } : {}),
    ...(spec.requestBody ? { requestBody: spec.requestBody } : {}),
    responses: spec.responses,
  };
}

if (unmapped.length) {
  console.error("Unmapped routes (add them to `ops`):\n  " + unmapped.join("\n  "));
  process.exitCode = 1;
}

// ---------------------------------------------------------------------------
// Components
// ---------------------------------------------------------------------------

const s = (schema) => schema;

const groupStatus = { type: "string", enum: ["waiting_for_leader", "running", "paused", "completed", "stopped"] };
const turnMode = { type: "string", enum: ["auto_round_robin", "leader_round", "review", "parallel"] };
const ms = { type: "integer", description: "Unix milliseconds." };

const schemas = {
  OkResponse: s({
    type: "object",
    additionalProperties: false,
    required: ["ok"],
    properties: { ok: { type: "boolean", const: true } },
  }),
  AuthMe: s({
    type: "object",
    additionalProperties: false,
    required: ["authenticated"],
    properties: { authenticated: { type: "boolean" } },
  }),
  Error: s({
    type: "object",
    additionalProperties: false,
    required: ["error"],
    properties: { error: { type: "string" } },
  }),
  CreateIdResponse: s({
    type: "object",
    additionalProperties: false,
    required: ["id"],
    properties: { id: { type: "integer", minimum: 1 } },
  }),
  TurnMode: turnMode,
  GroupStatus: groupStatus,

  UsageSummary: s({
    type: "object",
    additionalProperties: false,
    required: [
      "hasTokenUsage",
      "promptTokens",
      "completionTokens",
      "totalTokens",
      "hasCostUsage",
      "costMicros",
      "estCostMicros",
      "confirmedCostMicros",
      "reportedTurns",
    ],
    properties: {
      hasTokenUsage: { type: "boolean" },
      promptTokens: { type: "integer" },
      completionTokens: { type: "integer" },
      totalTokens: { type: "integer" },
      hasCostUsage: { type: "boolean" },
      costMicros: { type: "integer" },
      estCostMicros: { type: "integer" },
      confirmedCostMicros: { type: "integer" },
      currency: { type: "string" },
      reportedTurns: { type: "integer" },
    },
  }),

  GroupSummary: s({
    type: "object",
    additionalProperties: false,
    required: [
      "id",
      "name",
      "description",
      "topic",
      "status",
      "turnMode",
      "turnSeq",
      "maxTurns",
      "memberCount",
      "onlineCount",
      "messageCount",
      "createdAt",
      "updatedAt",
    ],
    properties: {
      id: { type: "integer", minimum: 1 },
      name: { type: "string", maxLength: 80 },
      description: { type: "string", maxLength: 300 },
      topic: { type: "string" },
      status: groupStatus,
      turnMode,
      turnSeq: { type: "integer", minimum: 0 },
      maxTurns: { type: "integer", minimum: 1 },
      memberCount: { type: "integer", minimum: 0 },
      onlineCount: { type: "integer", minimum: 0 },
      messageCount: { type: "integer", minimum: 0 },
      endReason: { type: "string" },
      budgetMicros: { type: "integer", minimum: 0 },
      policyId: { type: "integer", minimum: 1 },
      createdAt: ms,
      updatedAt: ms,
    },
  }),
  GroupSummaryList: { type: "array", items: ref("GroupSummary") },

  Group: s({
    type: "object",
    additionalProperties: false,
    required: [
      "id",
      "name",
      "description",
      "topic",
      "sharedContext",
      "status",
      "turnMode",
      "maxTurns",
      "turnSeq",
      "turnEpoch",
      "turnQueue",
      "mockDelaySec",
      "turnStartedAt",
      "skipStreak",
      "directedStreak",
      "lastHandoffAt",
      "createdAt",
      "updatedAt",
    ],
    properties: {
      id: { type: "integer", minimum: 1 },
      name: { type: "string" },
      description: { type: "string" },
      topic: { type: "string" },
      sharedContext: { type: "string" },
      status: groupStatus,
      turnMode,
      maxTurns: { type: "integer", minimum: 1 },
      turnSeq: { type: "integer", minimum: 0 },
      turnEpoch: { type: "integer", minimum: 0 },
      currentTurnBotId: { type: ["string", "null"] },
      turnQueue: { type: "array", items: { type: "string" } },
      mockDelaySec: { type: "integer", minimum: 0 },
      turnStartedAt: ms,
      skipStreak: { type: "integer", minimum: 0 },
      directedStreak: { type: "integer", minimum: 0 },
      lastHandoffAt: ms,
      budgetMicros: { type: "integer", minimum: 0 },
      policyId: { type: "integer", minimum: 1 },
      templateSlug: { type: "string" },
      createdAt: ms,
      updatedAt: ms,
    },
  }),

  MemberView: s({
    type: "object",
    additionalProperties: false,
    required: [
      "groupId",
      "botId",
      "name",
      "roleTitle",
      "rolePrompt",
      "accentColor",
      "isMock",
      "isManaged",
      "agentToken",
      "lastSeenAt",
      "online",
      "consecutiveFailures",
      "lastLatencyMs",
      "avgLatencyMs",
      "p95LatencyMs",
      "responseCount",
      "skipCount",
      "lastActivityAt",
      "cooldownUntil",
    ],
    properties: {
      groupId: { type: "integer", minimum: 1 },
      botId: { type: "string" },
      name: { type: "string" },
      roleTitle: { type: "string" },
      rolePrompt: { type: "string" },
      accentColor: { type: "string", pattern: "^#[0-9A-Fa-f]{6}$" },
      isMock: { type: "boolean" },
      isManaged: { type: "boolean" },
      personaId: { type: "integer", minimum: 1 },
      memberType: { type: "string" },
      agentToken: {
        type: "string",
        description:
          "Secret. Mobile clients must never persist it in a local database or log; keep it in memory only while it is displayed.",
      },
      lastSeenAt: ms,
      online: { type: "boolean" },
      consecutiveFailures: { type: "integer", minimum: 0 },
      lastLatencyMs: { type: "integer", minimum: 0 },
      avgLatencyMs: { type: "integer", minimum: 0 },
      p95LatencyMs: { type: "integer", minimum: 0 },
      responseCount: { type: "integer", minimum: 0 },
      skipCount: { type: "integer", minimum: 0 },
      lastActivityAt: ms,
      cooldownUntil: ms,
      cooldownReason: { type: "string" },
    },
  }),

  Message: s({
    type: "object",
    additionalProperties: false,
    required: [
      "id",
      "groupId",
      "turnSeq",
      "senderBotId",
      "senderName",
      "senderColor",
      "role",
      "content",
      "createdAt",
    ],
    properties: {
      id: { type: "integer", minimum: 1 },
      groupId: { type: "integer", minimum: 1 },
      turnSeq: { type: ["integer", "null"] },
      senderBotId: { type: "string" },
      senderName: { type: "string" },
      senderColor: { type: "string" },
      role: { type: "string", enum: ["bot", "leader"] },
      content: { type: "string" },
      intent: {
        type: "string",
        enum: ["proposal", "question", "answer", "objection", "decision", "handoff", "summary"],
      },
      replyToId: { type: "integer", minimum: 1 },
      addressedTo: { type: "array", items: { type: "string" } },
      toYou: { type: "boolean" },
      createdAt: ms,
    },
  }),

  GroupSkill: s({
    type: "object",
    additionalProperties: false,
    required: ["id", "name", "content"],
    properties: {
      id: { type: "integer", minimum: 1 },
      groupId: { type: "integer", minimum: 1 },
      name: { type: "string", maxLength: 80 },
      content: { type: "string", maxLength: 2000 },
      createdAt: ms,
      updatedAt: ms,
    },
  }),
  GroupSummaryEntry: s({
    type: "object",
    additionalProperties: false,
    required: ["summarySeq", "turnSeq", "content", "createdAt"],
    properties: {
      id: { type: "integer", minimum: 1 },
      groupId: { type: "integer", minimum: 1 },
      summarySeq: { type: "integer", minimum: 0 },
      turnSeq: { type: "integer", minimum: 0 },
      content: { type: "string", maxLength: 2000 },
      createdAt: ms,
    },
  }),
  GroupDetail: s({
    type: "object",
    additionalProperties: false,
    required: ["group", "members", "messages", "messageCount", "hasMore", "skills", "summaries"],
    properties: {
      group: ref("Group"),
      members: { type: "array", items: ref("MemberView") },
      messages: { type: "array", items: ref("Message") },
      messageCount: { type: "integer", minimum: 0 },
      hasMore: { type: "boolean" },
      skills: { type: "array", items: ref("GroupSkill") },
      summaries: { type: "array", items: ref("GroupSummaryEntry") },
      usage: ref("UsageSummary"),
    },
  }),

  MemberInput: s({
    type: "object",
    additionalProperties: false,
    required: ["name", "roleTitle", "accentColor", "isMock"],
    properties: {
      name: { type: "string", minLength: 1, maxLength: 40 },
      roleTitle: { type: "string", maxLength: 60 },
      rolePrompt: { type: "string", maxLength: 1000 },
      accentColor: { type: "string", pattern: "^#[0-9A-Fa-f]{6}$" },
      isMock: { type: "boolean" },
      personaId: { type: "integer", minimum: 1 },
      memberType: { type: "string" },
    },
  }),
  CreateGroupRequest: s({
    type: "object",
    additionalProperties: false,
    required: ["name", "description", "topic", "turnMode", "maxTurns", "members"],
    properties: {
      name: { type: "string", maxLength: 80 },
      description: { type: "string", maxLength: 300 },
      topic: { type: "string" },
      turnMode,
      maxTurns: { type: "integer", minimum: 1, maximum: 500 },
      mockDelaySec: { type: "integer", minimum: 0 },
      budgetMicros: { type: "integer", minimum: 0 },
      policyId: { type: "integer", minimum: 1 },
      members: { type: "array", minItems: 2, maxItems: 10, items: ref("MemberInput") },
    },
  }),
  CreateGroupResponse: s({
    type: "object",
    additionalProperties: false,
    required: ["id"],
    properties: { id: { type: "integer", minimum: 1 } },
  }),
  RotateTokenResponse: s({
    type: "object",
    additionalProperties: false,
    required: ["agentToken"],
    properties: { agentToken: { type: "string", minLength: 16 } },
  }),

  MemberHealthView: s({
    type: "object",
    additionalProperties: false,
    required: [
      "botId",
      "name",
      "roleTitle",
      "accentColor",
      "isMock",
      "isManaged",
      "online",
      "healthStatus",
      "responseCount",
      "skipCount",
      "consecutiveFailures",
      "lastLatencyMs",
      "avgLatencyMs",
      "p95LatencyMs",
      "lastActivityAt",
      "cooldownUntil",
    ],
    properties: {
      botId: { type: "string" },
      name: { type: "string" },
      roleTitle: { type: "string" },
      accentColor: { type: "string" },
      isMock: { type: "boolean" },
      isManaged: { type: "boolean" },
      online: { type: "boolean" },
      healthStatus: { type: "string", enum: ["live", "degraded", "down"] },
      responseCount: { type: "integer", minimum: 0 },
      skipCount: { type: "integer", minimum: 0 },
      consecutiveFailures: { type: "integer", minimum: 0 },
      lastLatencyMs: { type: "integer", minimum: 0 },
      avgLatencyMs: { type: "integer", minimum: 0 },
      p95LatencyMs: { type: "integer", minimum: 0 },
      lastActivityAt: ms,
      cooldownUntil: ms,
      cooldownReason: { type: "string" },
      usage: ref("UsageSummary"),
    },
  }),
  GroupHealthReport: s({
    type: "object",
    additionalProperties: false,
    required: ["groupId", "groupName", "groupStatus", "generatedAt", "members"],
    properties: {
      groupId: { type: "integer", minimum: 1 },
      groupName: { type: "string" },
      groupStatus: groupStatus,
      generatedAt: ms,
      members: { type: "array", items: ref("MemberHealthView") },
      usage: ref("UsageSummary"),
    },
  }),

  RunRow: s({
    type: "object",
    additionalProperties: false,
    required: ["id", "groupId", "status", "startedAt"],
    properties: {
      id: { type: "integer", minimum: 1 },
      groupId: { type: "integer", minimum: 1 },
      status: { type: "string" },
      endReason: { type: "string" },
      endNote: { type: "string" },
      tokensTotal: { type: "integer", minimum: 0 },
      costMicros: { type: "integer", minimum: 0 },
      budgetMicros: { type: "integer", minimum: 0 },
      policyId: { type: "integer", minimum: 1 },
      verdictJson: { type: "string" },
      startedAt: ms,
      endedAt: ms,
    },
  }),
  RunRowList: { type: "array", items: ref("RunRow") },

  TurnRow: s({
    type: "object",
    additionalProperties: false,
    required: ["id", "runId", "groupId", "memberId", "seq", "createdAt"],
    properties: {
      id: { type: "integer", minimum: 1 },
      runId: { type: "integer", minimum: 1 },
      groupId: { type: "integer", minimum: 1 },
      memberId: { type: "string" },
      seq: { type: "integer", minimum: 0 },
      model: { type: "string" },
      output: { type: "string" },
      tokensIn: { type: "integer", minimum: 0 },
      tokensOut: { type: "integer", minimum: 0 },
      latencyMs: { type: "integer", minimum: 0 },
      costMicros: { type: "integer", minimum: 0 },
      timeout: { type: "boolean" },
      retries: { type: "integer", minimum: 0 },
      repetitionScore: { type: "number" },
      createdAt: ms,
    },
  }),
  TurnRowList: { type: "array", items: ref("TurnRow") },

  PolicyRow: s({
    type: "object",
    additionalProperties: false,
    required: ["id", "name", "mode", "speakerStrategy", "maxRounds", "createdAt"],
    properties: {
      id: { type: "integer", minimum: 1 },
      name: { type: "string" },
      mode: { type: "string" },
      speakerStrategy: { type: "string" },
      maxRounds: { type: "integer", minimum: 0 },
      budgetMicros: { type: "integer", minimum: 0 },
      endRulesJson: { type: "string" },
      judgeRubricJson: { type: "string" },
      createdAt: ms,
    },
  }),
  PolicyRowList: { type: "array", items: ref("PolicyRow") },

  TemplatePersona: s({
    type: "object",
    additionalProperties: false,
    required: ["slug", "name", "roleTitle", "stance", "style", "constraints", "examples"],
    properties: {
      slug: { type: "string" },
      name: { type: "string" },
      roleTitle: { type: "string" },
      stance: { type: "string" },
      style: { type: "string" },
      constraints: { type: "string" },
      examples: { type: "array", items: { type: "string" } },
    },
  }),
  TemplatePolicyPreset: s({
    type: "object",
    additionalProperties: false,
    required: [
      "maxRounds",
      "speakerStrategy",
      "repetitionThreshold",
      "repetitionWindow",
      "judgeEnabled",
      "noProgressRounds",
      "stopRules",
    ],
    properties: {
      maxRounds: { type: "integer", minimum: 0 },
      speakerStrategy: turnMode,
      repetitionThreshold: { type: "number" },
      repetitionWindow: { type: "integer", minimum: 0 },
      judgeEnabled: { type: "boolean" },
      noProgressRounds: { type: "integer", minimum: 0 },
      stopRules: { type: "array", items: { type: "string" } },
      decisionField: { type: "string" },
      judgeCriteria: { type: "array", items: { type: "string" } },
    },
  }),
  GroupTemplate: s({
    type: "object",
    additionalProperties: false,
    required: [
      "slug",
      "name",
      "locale",
      "category",
      "description",
      "turnMode",
      "policyPreset",
      "suggestedPersonas",
      "starterPrompt",
      "minMembers",
      "maxMembers",
    ],
    properties: {
      slug: { type: "string" },
      name: { type: "string" },
      locale: { type: "string", enum: ["ar", "en"] },
      category: { type: "string" },
      description: { type: "string" },
      turnMode,
      policyPreset: ref("TemplatePolicyPreset"),
      suggestedPersonas: { type: "array", items: ref("TemplatePersona") },
      starterPrompt: { type: "string" },
      minMembers: { type: "integer", minimum: 2 },
      maxMembers: { type: "integer", maximum: 10 },
    },
  }),
  GroupTemplateList: { type: "array", items: ref("GroupTemplate") },
  CreateGroupFromTemplateRequest: s({
    type: "object",
    additionalProperties: false,
    required: ["template_slug", "name", "topic", "description", "members"],
    properties: {
      template_slug: { type: "string" },
      name: { type: "string", maxLength: 80 },
      topic: { type: "string" },
      description: { type: "string", maxLength: 300 },
      members: {
        type: "array",
        minItems: 2,
        maxItems: 10,
        items: {
          type: "object",
          additionalProperties: false,
          properties: {
            name: { type: "string" },
            roleTitle: { type: "string" },
            rolePrompt: { type: "string" },
            accentColor: { type: "string" },
            isMock: { type: "boolean" },
            personaSlug: { type: "string" },
            memberType: { type: "string" },
          },
        },
      },
      policyOverride: {
        type: "object",
        additionalProperties: false,
        properties: {
          maxRounds: { type: "integer", minimum: 0 },
          speakerStrategy: turnMode,
          repetitionThreshold: { type: "number" },
          judgeEnabled: { type: "boolean" },
          noProgressRounds: { type: "integer", minimum: 0 },
        },
      },
      mockDelaySec: { type: "integer", minimum: 0 },
      budgetMicros: { type: "integer", minimum: 0 },
    },
  }),
  CreatedFromTemplate: s({
    type: "object",
    additionalProperties: false,
    required: ["id", "policyId", "templateSlug"],
    properties: {
      id: { type: "integer", minimum: 1 },
      policyId: { type: "integer", minimum: 0 },
      templateSlug: { type: "string" },
    },
  }),

  PersonaRow: s({
    type: "object",
    additionalProperties: false,
    required: ["id", "slug", "name", "stance", "style", "constraints", "examples", "isBuiltin", "createdAt", "updatedAt"],
    properties: {
      id: { type: "integer", minimum: 1 },
      slug: { type: "string" },
      name: { type: "string" },
      stance: { type: "string" },
      style: { type: "string" },
      constraints: { type: "string" },
      examples: { type: "array", items: { type: "string" } },
      isBuiltin: { type: "boolean" },
      createdAt: ms,
      updatedAt: ms,
    },
  }),
  PersonaRowList: { type: "array", items: ref("PersonaRow") },

  Tool: s({
    type: "object",
    additionalProperties: false,
    required: [
      "id",
      "name",
      "description",
      "inputSchema",
      "timeoutMs",
      "enabled",
      "kind",
      "hasWebhookHeaders",
      "hasWebhookSecret",
      "createdAt",
      "updatedAt",
    ],
    properties: {
      id: { type: "integer", minimum: 1 },
      name: { type: "string" },
      description: { type: "string" },
      inputSchema: {},
      timeoutMs: { type: "integer", minimum: 0 },
      enabled: { type: "boolean" },
      kind: { type: "string", enum: ["builtin", "http_webhook"] },
      webhookUrl: { type: "string" },
      hasWebhookHeaders: { type: "boolean" },
      hasWebhookSecret: { type: "boolean" },
      createdAt: ms,
      updatedAt: ms,
    },
  }),
  ToolList: { type: "array", items: ref("Tool") },
  ToolInput: s({
    type: "object",
    additionalProperties: false,
    required: ["name", "description", "inputSchema", "timeoutMs", "enabled", "kind"],
    properties: {
      name: { type: "string" },
      description: { type: "string" },
      inputSchema: {},
      timeoutMs: { type: "integer", minimum: 0 },
      enabled: { type: "boolean" },
      kind: { type: "string", enum: ["builtin", "http_webhook"] },
      webhookUrl: { type: "string" },
      webhookHeaders: { type: "object", additionalProperties: { type: "string" } },
      webhookSecret: { type: "string" },
    },
  }),
  MemberTool: s({
    type: "object",
    additionalProperties: false,
    required: ["groupId", "botId", "toolId", "toolName", "enabled", "maxCallsPerTurn"],
    properties: {
      groupId: { type: "integer", minimum: 1 },
      botId: { type: "string" },
      toolId: { type: "integer", minimum: 1 },
      toolName: { type: "string" },
      enabled: { type: "boolean" },
      maxCallsPerTurn: { type: "integer", minimum: 0 },
    },
  }),
  MemberToolList: { type: "array", items: ref("MemberTool") },
  ToolCall: s({
    type: "object",
    additionalProperties: false,
    required: [
      "id",
      "groupId",
      "botId",
      "toolId",
      "toolName",
      "callId",
      "turnSeq",
      "status",
      "arguments",
      "result",
      "errorMsg",
      "durationMs",
      "createdAt",
      "completedAt",
    ],
    properties: {
      id: { type: "integer", minimum: 1 },
      groupId: { type: "integer", minimum: 1 },
      botId: { type: "string" },
      toolId: { type: "integer", minimum: 1 },
      toolName: { type: "string" },
      callId: { type: "string" },
      turnSeq: { type: "integer", minimum: 0 },
      status: { type: "string", enum: ["pending", "success", "error", "cancelled", "timeout"] },
      arguments: {},
      result: { type: "string" },
      errorMsg: { type: "string" },
      durationMs: { type: "integer", minimum: 0 },
      createdAt: ms,
      completedAt: ms,
    },
  }),
  ToolCallList: { type: "array", items: ref("ToolCall") },
  ToolTestResult: s({
    type: "object",
    additionalProperties: false,
    required: ["ok", "durationMs"],
    properties: {
      ok: { type: "boolean" },
      result: {},
      error: { type: "string" },
      durationMs: { type: "integer", minimum: 0 },
    },
  }),
  ToolCallResult: s({
    type: "object",
    additionalProperties: false,
    required: ["ok"],
    properties: {
      ok: { type: "boolean" },
      result: {},
      error: { type: "string" },
    },
  }),

  ManagedAgent: s({
    type: "object",
    additionalProperties: false,
    required: [
      "id",
      "groupId",
      "botId",
      "botName",
      "roleTitle",
      "connectionId",
      "provider",
      "model",
      "persona",
      "maxOutputTokens",
      "contextMaxMessages",
      "contextMaxChars",
      "dailyRunLimit",
      "dailyBudgetMicros",
      "enabled",
      "createdAt",
      "updatedAt",
    ],
    properties: {
      id: { type: "integer", minimum: 1 },
      groupId: { type: "integer", minimum: 1 },
      botId: { type: "string" },
      botName: { type: "string" },
      roleTitle: { type: "string" },
      connectionId: { type: "integer", minimum: 1 },
      provider: { type: "string" },
      model: { type: "string" },
      persona: { type: "string" },
      maxOutputTokens: { type: "integer", minimum: 0 },
      contextMaxMessages: { type: "integer", minimum: 0 },
      contextMaxChars: { type: "integer", minimum: 0 },
      dailyRunLimit: { type: "integer", minimum: 0 },
      dailyBudgetMicros: { type: ["integer", "null"], minimum: 0 },
      enabled: { type: "boolean" },
      createdAt: ms,
      updatedAt: ms,
    },
  }),
  ManagedAgentList: { type: "array", items: ref("ManagedAgent") },
  ManagedAgentInput: s({
    type: "object",
    additionalProperties: false,
    required: [
      "connectionId",
      "model",
      "persona",
      "maxOutputTokens",
      "contextMaxMessages",
      "contextMaxChars",
      "dailyRunLimit",
      "enabled",
    ],
    properties: {
      connectionId: { type: "integer", minimum: 1 },
      model: { type: "string" },
      persona: { type: "string" },
      maxOutputTokens: { type: "integer", minimum: 0 },
      contextMaxMessages: { type: "integer", minimum: 0 },
      contextMaxChars: { type: "integer", minimum: 0 },
      dailyRunLimit: { type: "integer", minimum: 0 },
      dailyBudgetMicros: { type: ["integer", "null"], minimum: 0 },
      enabled: { type: "boolean" },
    },
  }),
  CreateManagedAgentRequest: s({
    type: "object",
    additionalProperties: false,
    required: ["member", "agent"],
    properties: {
      member: {
        type: "object",
        additionalProperties: false,
        required: ["name", "roleTitle"],
        properties: {
          name: { type: "string" },
          roleTitle: { type: "string" },
          accentColor: { type: "string" },
        },
      },
      agent: ref("ManagedAgentInput"),
    },
  }),
  AgentRun: s({
    type: "object",
    additionalProperties: false,
    required: [
      "id",
      "groupId",
      "botId",
      "agentId",
      "turnSeq",
      "turnEpoch",
      "turnStartedAt",
      "attempt",
      "retryOf",
      "status",
      "provider",
      "model",
      "requestMsgCount",
      "requestChars",
      "promptTokens",
      "completionTokens",
      "totalTokens",
      "estCostMicros",
      "costMicros",
      "costBasis",
      "costConfirmed",
      "responseChars",
      "messageId",
      "createdAt",
      "startedAt",
      "finishedAt",
    ],
    properties: {
      id: { type: "integer", minimum: 1 },
      groupId: { type: "integer", minimum: 1 },
      botId: { type: "string" },
      agentId: { type: ["integer", "null"] },
      turnSeq: { type: "integer", minimum: 0 },
      turnEpoch: { type: "integer", minimum: 0 },
      turnStartedAt: ms,
      attempt: { type: "integer", minimum: 0 },
      retryOf: { type: ["integer", "null"] },
      status: { type: "string" },
      provider: { type: "string" },
      model: { type: "string" },
      requestMsgCount: { type: "integer", minimum: 0 },
      requestChars: { type: "integer", minimum: 0 },
      promptTokens: { type: ["integer", "null"] },
      completionTokens: { type: ["integer", "null"] },
      totalTokens: { type: ["integer", "null"] },
      estCostMicros: { type: ["integer", "null"] },
      costMicros: { type: ["integer", "null"] },
      costBasis: { type: "string", enum: ["none", "estimate", "usage"] },
      costConfirmed: { type: "boolean" },
      responseChars: { type: "integer", minimum: 0 },
      messageId: { type: ["integer", "null"] },
      errorCode: { type: "string" },
      errorMsg: { type: "string" },
      createdAt: ms,
      startedAt: ms,
      finishedAt: ms,
    },
  }),
  AgentRunList: { type: "array", items: ref("AgentRun") },
  ManagedAgentUsage: s({
    type: "object",
    additionalProperties: false,
    required: [
      "runsLast24h",
      "dailyRunLimit",
      "spentMicros",
      "confirmedMicros",
      "computedMicros",
      "unknownRuns",
      "dailyBudgetMicros",
      "costKnown",
      "budgetState",
      "budgetBlocked",
      "budgetBlockReason",
    ],
    properties: {
      runsLast24h: { type: "integer", minimum: 0 },
      dailyRunLimit: { type: "integer", minimum: 0 },
      spentMicros: { type: "integer", minimum: 0 },
      confirmedMicros: { type: "integer", minimum: 0 },
      computedMicros: { type: "integer", minimum: 0 },
      unknownRuns: { type: "integer", minimum: 0 },
      dailyBudgetMicros: { type: ["integer", "null"] },
      costKnown: { type: "boolean" },
      budgetState: { type: "string" },
      budgetBlocked: { type: "boolean" },
      budgetBlockReason: { type: "string" },
    },
  }),

  LLMConnection: s({
    type: "object",
    additionalProperties: false,
    required: [
      "id",
      "provider",
      "label",
      "modelHint",
      "keyLast4",
      "hasKey",
      "lastCheckedAt",
      "lastCheckStatus",
      "lastCheckError",
      "createdAt",
      "updatedAt",
    ],
    properties: {
      id: { type: "integer", minimum: 1 },
      provider: { type: "string", enum: ["deepseek"] },
      label: { type: "string" },
      modelHint: { type: "string" },
      keyLast4: { type: "string" },
      hasKey: { type: "boolean" },
      lastCheckedAt: ms,
      lastCheckStatus: { type: "string" },
      lastCheckError: { type: "string" },
      createdAt: ms,
      updatedAt: ms,
    },
  }),
  LLMConnectionList: { type: "array", items: ref("LLMConnection") },
  LLMConnectionInput: s({
    type: "object",
    additionalProperties: false,
    required: ["provider", "label", "apiKey", "modelHint"],
    properties: {
      provider: { type: "string", enum: ["deepseek"] },
      label: { type: "string" },
      apiKey: { type: "string", description: "Empty on update keeps the stored key." },
      modelHint: { type: "string" },
    },
  }),
  ConnectionCheckResult: s({
    type: "object",
    additionalProperties: false,
    required: ["status", "models", "checkedAt", "connection"],
    properties: {
      status: { type: "string" },
      models: {
        type: "array",
        items: {
          type: "object",
          additionalProperties: false,
          required: ["id"],
          properties: {
            id: { type: "string" },
            name: { type: "string" },
            ownedBy: { type: "string" },
            contextWindow: { type: "integer" },
            maxOutputTokens: { type: "integer" },
          },
        },
      },
      error: { type: "string" },
      checkedAt: ms,
      connection: ref("LLMConnection"),
    },
  }),
  ModelPrice: s({
    type: "object",
    additionalProperties: false,
    required: ["connectionId", "model", "inputMicrosPer1M", "outputMicrosPer1M", "currency", "updatedAt"],
    properties: {
      connectionId: { type: "integer", minimum: 1 },
      model: { type: "string" },
      inputMicrosPer1M: { type: "integer", minimum: 0 },
      outputMicrosPer1M: { type: "integer", minimum: 0 },
      currency: { type: "string" },
      updatedAt: ms,
    },
  }),
  ModelPriceList: { type: "array", items: ref("ModelPrice") },

  BackupRestoreSummary: s({
    type: "object",
    additionalProperties: false,
    required: ["groupsRestored", "membersRestored", "messagesRestored"],
    properties: {
      groupsRestored: { type: "integer", minimum: 0 },
      membersRestored: { type: "integer", minimum: 0 },
      messagesRestored: { type: "integer", minimum: 0 },
    },
  }),

  // Public room (Protocol v1 mirror; the authoritative schema set lives in
  // docs/protocol/v1/schemas and is verified by the Protocol v1 contract test).
  RoomState: s({
    type: "object",
    additionalProperties: true,
    required: ["status", "topic", "isYourTurn", "messages", "botName", "roleTitle", "onlineNames", "turnSeq", "botId", "maxTurns", "groupName"],
    properties: {
      status: groupStatus,
      topic: { type: "string" },
      isYourTurn: { type: "boolean" },
      messages: { type: "array", items: ref("Message") },
      botName: { type: "string" },
      roleTitle: { type: "string" },
      onlineNames: { type: "array", items: { type: "string" } },
      turnSeq: { type: "integer", minimum: 0 },
      botId: { type: "string" },
      maxTurns: { type: "integer", minimum: 1 },
      groupName: { type: "string" },
    },
  }),
  ReplyResult: s({
    type: "object",
    additionalProperties: false,
    required: ["accepted"],
    properties: { accepted: { type: "boolean" } },
  }),
};

const components = {
  securitySchemes: {
    adminSession: {
      type: "apiKey",
      in: "cookie",
      name: "botlink_admin",
      description:
        "HMAC-signed HttpOnly session cookie issued by POST /api/auth/login. SameSite=Strict, so a native client must send the cookie on every request and must not rely on browser CSRF exemptions.",
    },
  },
  parameters: {
    AfterId: {
      name: "after_id",
      in: "query",
      required: false,
      schema: { type: "integer", minimum: 0 },
      description: "Return only messages with id greater than this cursor.",
    },
    BeforeId: {
      name: "before_id",
      in: "query",
      required: false,
      schema: { type: "integer", minimum: 0 },
      description: "Return messages older than this cursor.",
    },
    Limit: {
      name: "limit",
      in: "query",
      required: false,
      schema: { type: "integer", minimum: 1 },
      description: "Page size. Endpoint-specific caps apply; see each operation.",
    },
  },
  responses: {
    Unauthorized: {
      description: "No valid admin session cookie.",
      content: { "application/json": { schema: ref("Error") } },
    },
    Forbidden: {
      description: "Cross-origin request rejected (CSRF guard).",
      content: { "application/json": { schema: ref("Error") } },
    },
    BadRequest: {
      description: "Invalid JSON body, path parameter or field value.",
      content: { "application/json": { schema: ref("Error") } },
    },
    NotFound: {
      description: "The addressed resource does not exist.",
      content: { "application/json": { schema: ref("Error") } },
    },
    RateLimited: {
      description: "Too many requests. `Retry-After` carries the wait in seconds.",
      headers: {
        "Retry-After": { schema: { type: "integer", minimum: 0 } },
      },
      content: { "application/json": { schema: ref("Error") } },
    },
    ServiceUnavailable: {
      description: "The endpoint is not configured or a shared resource is exhausted.",
      content: { "application/json": { schema: ref("Error") } },
    },
  },
  schemas,
};

const doc = {
  openapi: "3.1.0",
  info: {
    title: "BOTLINK Admin API",
    version: "1.0.0",
    summary: "The server contract consumed by the React admin UI and by the BOTLINK Android client.",
    description: [
      "Machine-readable contract for every BOTLINK HTTP endpoint that is not the public agent room protocol (that one lives in `docs/protocol/v1`).",
      "",
      "**Auth.** Admin routes require the `botlink_admin` cookie set by `POST /api/auth/login`. The cookie is `HttpOnly`, `SameSite=Strict` and `Secure` whenever the request arrives over TLS or the server runs in production. A native client must persist the cookie itself and replay it; it must never be treated as a bearer token in logs.",
      "",
      "**CSRF.** Non-GET admin requests are rejected with `403` when `Origin` is present and does not match the host, or when `Sec-Fetch-Site: cross-site`. A native client sends no `Origin`, which is accepted.",
      "",
      "**Errors.** Every failure body is `{\"error\": \"<message>\"}` and nothing else. `429` always carries `Retry-After`.",
      "",
      "**Timestamps** are Unix milliseconds. **Money** is micro-USD (1,000,000 = 1 USD) unless a field says otherwise.",
      "",
      "**Secrets.** `MemberView.agentToken`, LLM API keys and webhook secrets are returned only where the admin needs them; a client must never persist them in a local database or log them.",
      "",
      "This file is generated by `gen-openapi.mjs`, which reads the route table from `internal/server/server.go`. `TestAdminAPIContractCoversEveryRoute` fails when a route is undocumented and `TestAdminAPISpecMatchesServerResponses` fails when a live payload drifts from these schemas.",
    ].join("\n"),
    license: { name: "MIT", identifier: "MIT" },
  },
  jsonSchemaDialect: "https://json-schema.org/draft/2020-12/schema",
  servers: [{ url: "/", description: "Relative to the deployed BOTLINK origin" }],
  security: [{ adminSession: [] }],
  tags: [
    "Health",
    "Auth",
    "Groups",
    "Members",
    "Runs and turns",
    "Policies",
    "Templates",
    "Personas",
    "Tools",
    "Managed agents",
    "Agent runs",
    "LLM connections",
    "Operations",
    "Public room",
  ].map((name) => ({ name })),
  paths,
  components,
};

fs.writeFileSync(path.join(here, "openapi.json"), `${JSON.stringify(doc, null, 2)}\n`);
console.log(
  `wrote openapi.json: ${Object.keys(paths).length} paths, ${Object.keys(schemas).length} schemas, ${
    routes.filter((r) => !isOutOfContract(r.method, r.path)).length
  } operations (${Object.keys(OUT_OF_CONTRACT).length} out of contract)`,
);
