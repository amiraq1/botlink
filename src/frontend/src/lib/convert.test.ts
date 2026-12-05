import assert from "node:assert/strict";
import test from "node:test";
import { TurnMode } from "./api";
import {
  TOOL_CALL_PAYLOAD_TEMPLATE,
  buildAgentPrompt,
  buildToolCallPayloadExample,
  formatCooldownRemainingAr,
  formatCostMicrosAr,
  formatLatencyAr,
  formatTokensAr,
  healthStatusLabelAr,
  isMemberInCooldown,
  resolveMemberRoomAccess,
  turnModeHintAr,
  turnModeLabelAr,
} from "./convert";

test("buildAgentPrompt omits tool instructions when no tools are enabled", () => {
  const prompt = buildAgentPrompt("https://example.com/a/tok123", []);
  assert.ok(!prompt.includes("TOOLS AVAILABLE DURING YOUR TURN"));
  assert.ok(!prompt.includes("/tool-call"));
});

test("buildAgentPrompt tool-call example matches server JSON contract", () => {
  const prompt = buildAgentPrompt("https://example.com/a/tok123", [
    { name: "calculate", description: "Evaluate math" },
  ]);

  // Reject legacy broken field names
  assert.ok(!prompt.includes('"toolName"'));
  assert.ok(!prompt.includes('"input"'));

  // Must explain that expectedTurnSeq comes from current room state
  assert.match(prompt, /expectedTurnSeq.*current room state/i);

  // Prompt must include the exported canonical template verbatim
  assert.ok(prompt.includes(TOOL_CALL_PAYLOAD_TEMPLATE));

  const parsed = JSON.parse(
    buildToolCallPayloadExample(1, "calculate", "call-1"),
  ) as Record<string, unknown>;
  assert.deepEqual(Object.keys(parsed).sort(), [
    "arguments",
    "callId",
    "expectedTurnSeq",
    "tool",
  ]);
  assert.equal(parsed.expectedTurnSeq, 1);
  assert.equal(parsed.tool, "calculate");
  assert.equal(parsed.callId, "call-1");
  assert.deepEqual(parsed.arguments, {});
});

test("resolveMemberRoomAccess enforces authoritative isManaged and safe loading/error fallback", () => {
  // 1. Enabled managed agent (authoritative isManaged: true)
  assert.deepEqual(
    resolveMemberRoomAccess({
      botId: "bot_managed_enabled",
      agentToken: "",
      isManaged: true,
    }),
    {
      isManaged: true,
      statusUnknown: false,
      hasRoomLink: false,
      canRotateToken: false,
    },
  );

  // 2. Disabled managed agent (authoritative isManaged: true, even with legacy token)
  assert.deepEqual(
    resolveMemberRoomAccess({
      botId: "bot_managed_disabled",
      agentToken: "legacy-token-if-any",
      isManaged: true,
    }),
    {
      isManaged: true,
      statusUnknown: false,
      hasRoomLink: false,
      canRotateToken: false,
    },
  );

  // 3. Ordinary external member retains link, prompt, and token rotation
  assert.deepEqual(
    resolveMemberRoomAccess({
      botId: "bot_ext",
      agentToken: "tok_ext",
      isManaged: false,
    }),
    {
      isManaged: false,
      statusUnknown: false,
      hasRoomLink: true,
      canRotateToken: true,
    },
  );

  // 4. Managed member while secondary query is loading stays non-rotatable and managed
  assert.deepEqual(
    resolveMemberRoomAccess(
      { botId: "bot_managed_loading", agentToken: "", isManaged: true },
      { managedBotIds: new Set(), isLoading: true, isError: false },
    ),
    {
      isManaged: true,
      statusUnknown: false,
      hasRoomLink: false,
      canRotateToken: false,
    },
  );

  // 5. Managed member when secondary query fails stays non-rotatable and managed
  assert.deepEqual(
    resolveMemberRoomAccess(
      { botId: "bot_managed_err", agentToken: "", isManaged: true },
      { managedBotIds: new Set(), isLoading: false, isError: true },
    ),
    {
      isManaged: true,
      statusUnknown: false,
      hasRoomLink: false,
      canRotateToken: false,
    },
  );

  // 6. External member with missing public token hides empty /a/ link but keeps rotation recovery
  assert.deepEqual(
    resolveMemberRoomAccess(
      { botId: "bot_ext_empty", agentToken: "", isManaged: false },
      { managedBotIds: new Set(), isLoading: true, isError: false },
    ),
    {
      isManaged: false,
      statusUnknown: false,
      hasRoomLink: false,
      canRotateToken: true,
    },
  );

  // Defensive behavior if isManaged is unknown (undefined) during loading or API failure:
  // never expose rotation controls or room links until status is known.
  assert.deepEqual(
    resolveMemberRoomAccess(
      { botId: "bot_unknown", agentToken: "tok" },
      { managedBotIds: new Set(), isLoading: true, isError: false },
    ),
    {
      isManaged: false,
      statusUnknown: true,
      hasRoomLink: false,
      canRotateToken: false,
    },
  );
  assert.deepEqual(
    resolveMemberRoomAccess(
      { botId: "bot_unknown", agentToken: "" },
      { managedBotIds: new Set(), isLoading: false, isError: true },
    ),
    {
      isManaged: false,
      statusUnknown: true,
      hasRoomLink: false,
      canRotateToken: false,
    },
  );
});

test("turnModeLabelAr and turnModeHintAr cover review and parallel modes", () => {
  assert.equal(turnModeLabelAr(TurnMode.auto_round_robin), "دور تلقائي");
  assert.equal(turnModeLabelAr(TurnMode.leader_round), "جولة القائد");
  assert.equal(turnModeLabelAr(TurnMode.review), "تدفق المراجعة");
  assert.equal(turnModeLabelAr(TurnMode.parallel), "التوازي (Parallel)");
  assert.ok(turnModeHintAr(TurnMode.review).includes("مراجع"));
  assert.ok(turnModeHintAr(TurnMode.parallel).includes("بالتوازي"));
});

test("cooldown and latency helpers format Arabic status accurately", () => {
  const now = 100_000;
  assert.equal(isMemberInCooldown({ cooldownUntil: now + 5_000 }, now), true);
  assert.equal(isMemberInCooldown({ cooldownUntil: now }, now), false);
  assert.equal(formatCooldownRemainingAr(now + 45_000, now), "٤٥ث");
  assert.equal(formatCooldownRemainingAr(now + 125_000, now), "٢د ٥ث");
  assert.equal(formatLatencyAr(120), "١٢٠ م.ث");
});

test("health status and usage formatting helpers handle live, degraded, down, tokens and cost", () => {
  assert.equal(healthStatusLabelAr("live"), "حي");
  assert.equal(healthStatusLabelAr("degraded"), "متدهور");
  assert.equal(healthStatusLabelAr("down"), "ساقط");
  assert.equal(formatTokensAr(1250), "١٬٢٥٠ توكن");
  assert.equal(formatCostMicrosAr(1500, "USD"), "0.0015 USD");
  assert.equal(formatCostMicrosAr(250_000, "USD"), "0.25 USD");
});
