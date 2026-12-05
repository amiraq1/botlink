import assert from "node:assert/strict";
import test from "node:test";
import {
  type Group,
  type GroupDetail,
  GroupStatus,
  type MemberView,
  type Message,
  MessageRole,
  TurnMode,
} from "./api";
import {
  applyChatFilter,
  applyMentionAutocomplete,
  buildMarkdownFilename,
  filterMentionMembers,
  findMentionTrigger,
  formatConversationMarkdown,
  formatElapsedTimer,
  resolveNextSpeaker,
} from "./chatOps";

function makeMember(
  botId: string,
  name: string,
  overrides: Partial<MemberView> = {},
): MemberView {
  return {
    groupId: 1,
    botId,
    name,
    roleTitle: "Reviewer",
    accentColor: "#3B82F6",
    isMock: false,
    isManaged: false,
    agentToken: "",
    lastSeenAt: 0,
    online: true,
    ...overrides,
  };
}

function makeGroup(overrides: Partial<Group> = {}): Group {
  return {
    id: 1,
    name: "فريق التطوير",
    description: "وصف المجموعة",
    topic: "مراجعة المرحلة B",
    status: GroupStatus.running,
    turnMode: TurnMode.auto_round_robin,
    turnQueue: [],
    currentTurnBotId: "bot_1",
    turnSeq: 2,
    maxTurns: 10,
    mockDelaySec: 2,
    turnStartedAt: 1_700_000_000_000,
    createdAt: 1_700_000_000_000,
    updatedAt: 1_700_000_000_000,
    ...overrides,
  };
}

function makeMsg(overrides: Partial<Message> & { id: number }): Message {
  return {
    groupId: 1,
    senderBotId: "bot_1",
    senderName: "AlphaBot",
    senderColor: "#3B82F6",
    role: MessageRole.bot,
    content: "نص الرسالة",
    createdAt: 1_700_000_000_000 + overrides.id * 1000,
    ...overrides,
  };
}

test("resolveNextSpeaker reads turnQueue deterministically in leader_round", () => {
  const members = [
    makeMember("bot_1", "AlphaBot"),
    makeMember("bot_2", "BetaBot"),
    makeMember("bot_3", "GammaBot"),
  ];
  const group = makeGroup({
    turnMode: TurnMode.leader_round,
    currentTurnBotId: "bot_1",
    turnQueue: ["bot_missing", "bot_3", "bot_2"],
  });
  const next = resolveNextSpeaker(group, members);
  assert.equal(next?.member.botId, "bot_3");
  assert.equal(next?.certain, true);

  const emptyQueue = resolveNextSpeaker(
    makeGroup({ turnMode: TurnMode.leader_round, turnQueue: [] }),
    members,
  );
  assert.equal(emptyQueue, null);
});

test("resolveNextSpeaker skips offline bots in auto_round_robin and stops at final turn", () => {
  const members = [
    makeMember("bot_1", "AlphaBot", { online: true }),
    makeMember("bot_2", "BetaBot", { online: false, isMock: false }),
    makeMember("bot_3", "GammaBot", { online: false, isMock: true }),
  ];
  const next = resolveNextSpeaker(
    makeGroup({ currentTurnBotId: "bot_1", turnSeq: 3, maxTurns: 10 }),
    members,
  );
  assert.equal(next?.member.botId, "bot_3");
  assert.equal(next?.certain, true);

  const finalTurn = resolveNextSpeaker(
    makeGroup({ currentTurnBotId: "bot_1", turnSeq: 10, maxTurns: 10 }),
    members,
  );
  assert.equal(finalTurn, null);
});

test("resolveNextSpeaker advances sequentially in review mode regardless of online status", () => {
  const members = [
    makeMember("bot_1", "Writer", { online: true }),
    makeMember("bot_2", "Reviewer", { online: false }),
    makeMember("bot_3", "Approver", { online: false }),
  ];
  const fromWriter = resolveNextSpeaker(
    makeGroup({
      turnMode: TurnMode.review,
      currentTurnBotId: "bot_1",
      turnSeq: 2,
      maxTurns: 10,
    }),
    members,
  );
  assert.equal(fromWriter?.member.botId, "bot_2");
  assert.equal(fromWriter?.certain, true);

  const wrapped = resolveNextSpeaker(
    makeGroup({
      turnMode: TurnMode.review,
      currentTurnBotId: "bot_3",
      turnSeq: 4,
      maxTurns: 10,
    }),
    members,
  );
  assert.equal(wrapped?.member.botId, "bot_1");
  assert.equal(wrapped?.certain, true);
});

test("resolveNextSpeaker returns null in parallel mode", () => {
  const members = [
    makeMember("bot_1", "Alpha", { online: true }),
    makeMember("bot_2", "Beta", { online: true }),
  ];
  const next = resolveNextSpeaker(
    makeGroup({
      turnMode: TurnMode.parallel,
      currentTurnBotId: "bot_1",
      turnQueue: ["bot_1", "bot_2"],
      turnSeq: 1,
      maxTurns: 6,
    }),
    members,
  );
  assert.equal(next, null);
});

test("resolveNextSpeaker avoids cooldown members and prefers healthier faster peers in auto_round_robin", () => {
  const now = 100_000;
  const members = [
    makeMember("bot_1", "Alpha", { online: true }),
    makeMember("bot_2", "Cooling", {
      online: true,
      consecutiveFailures: 2,
      cooldownUntil: now + 60_000,
    }),
    makeMember("bot_3", "Slow", {
      online: true,
      avgLatencyMs: 15_000,
      responseCount: 2,
    }),
    makeMember("bot_4", "Fast", {
      online: true,
      avgLatencyMs: 40,
      responseCount: 2,
    }),
  ];

  const picked = resolveNextSpeaker(
    makeGroup({
      turnMode: TurnMode.auto_round_robin,
      currentTurnBotId: "bot_1",
      turnSeq: 2,
      maxTurns: 10,
    }),
    members,
    now,
  );
  assert.equal(picked?.member.botId, "bot_4");

  // Once cooldown expires (> now), bot_2 is eligible again in circular order after bot_1.
  const afterExpiry = resolveNextSpeaker(
    makeGroup({
      turnMode: TurnMode.auto_round_robin,
      currentTurnBotId: "bot_1",
      turnSeq: 3,
      maxTurns: 10,
    }),
    members,
    now + 70_000,
  );
  assert.equal(afterExpiry?.member.botId, "bot_2");
});

test("formatElapsedTimer formats mm:ss and hh:mm:ss cleanly", () => {
  const start = 1_700_000_000_000;
  assert.equal(formatElapsedTimer(start, start + 15_000), "00:15");
  assert.equal(formatElapsedTimer(start, start + 125_000), "02:05");
  assert.equal(formatElapsedTimer(start, start + 3_665_000), "1:01:05");
  assert.equal(formatElapsedTimer(0, start), "");
});

test("applyChatFilter filters by bot, leader, and keyword", () => {
  const msgs = [
    makeMsg({ id: 1, senderBotId: "bot_1", content: "اختبار التباين" }),
    makeMsg({
      id: 2,
      senderBotId: "leader",
      senderName: "القائد",
      role: MessageRole.leader,
      content: "أولوية التباين عالية",
    }),
    makeMsg({
      id: 3,
      senderBotId: "bot_2",
      senderName: "BetaBot",
      content: "الأداء ممتاز",
    }),
  ];

  const byBot = applyChatFilter(msgs, { sender: "bot:bot_1", query: "" });
  assert.deepEqual(byBot.matchedIds, [1]);

  const byLeader = applyChatFilter(msgs, { sender: "leader", query: "" });
  assert.deepEqual(byLeader.matchedIds, [2]);

  const byKeyword = applyChatFilter(msgs, { sender: "all", query: "التباين" });
  assert.deepEqual(byKeyword.matchedIds, [1, 2]);
});

test("mention autocomplete detects @query, filters members, and inserts cleanly", () => {
  const members = [
    makeMember("bot_1", "AlphaBot"),
    makeMember("bot_2", "BetaBot"),
  ];
  const trigger = findMentionTrigger("مرحباً @al", 10);
  assert.deepEqual(trigger, { start: 7, end: 10, query: "al" });
  assert.equal(findMentionTrigger("user@al", 7), null);

  const filtered = filterMentionMembers(members, trigger?.query ?? "");
  assert.deepEqual(
    filtered.map((m) => m.name),
    ["AlphaBot"],
  );

  const applied = applyMentionAutocomplete(
    "مرحباً @al نكمل",
    trigger!,
    "AlphaBot",
  );
  assert.equal(applied.nextText, "مرحباً @AlphaBot نكمل");
  assert.equal(applied.nextCaret, 17);
});

test("formatConversationMarkdown produces structured transcript with title, members, and ordered turns", () => {
  const detail: GroupDetail = {
    group: makeGroup({ name: "مجموعة الاختبار", turnSeq: 2, maxTurns: 10 }),
    members: [
      makeMember("bot_1", "AlphaBot", { roleTitle: "مهندس" }),
      makeMember("bot_2", "BetaBot", { isMock: true }),
    ],
    messages: [
      makeMsg({
        id: 2,
        senderBotId: "bot_1",
        senderName: "AlphaBot",
        turnSeq: 1,
        content: "رد البوت",
        createdAt: 1_700_000_002_000,
      }),
      makeMsg({
        id: 1,
        senderBotId: "leader",
        senderName: "القائد",
        role: MessageRole.leader,
        content: "توجيه البداية",
        createdAt: 1_700_000_001_000,
      }),
      makeMsg({
        id: 3,
        senderBotId: "system",
        senderName: "النظام",
        content: "تم الاستئناف",
        createdAt: 1_700_000_003_000,
      }),
    ],
    hasMore: false,
  };

  const md = formatConversationMarkdown(
    detail,
    new Date("2026-12-05T09:00:00.000Z"),
  );
  assert.match(md, /^# مجموعة الاختبار/m);
  assert.match(md, /\*\*AlphaBot\*\* — مهندس/);
  assert.match(md, /### القائد · /);
  assert.match(md, /### AlphaBot \(الدور ١\) · /);
  assert.match(md, /> \*\[نظام · /);
  assert.ok(md.indexOf("توجيه البداية") < md.indexOf("رد البوت"));
  assert.equal(
    buildMarkdownFilename("فريق / التطوير؟", 5),
    "فريق-التطوير-transcript.md",
  );
});
