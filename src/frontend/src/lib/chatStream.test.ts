import assert from "node:assert/strict";
import test from "node:test";
import { type Message, MessageRole, TurnMode } from "./api";
import {
  LONG_MESSAGE_LINE_LIMIT,
  buildStreamItems,
  countMessageLines,
  formatQuoteForComposer,
  parseMessageMentions,
} from "./chatStream";

function makeMessage(overrides: Partial<Message> & { id: number }): Message {
  return {
    groupId: 1,
    senderBotId: "bot_1",
    senderName: "AlphaBot",
    senderColor: "#3B82F6",
    role: MessageRole.bot,
    content: "hello",
    createdAt: 1_700_000_000_000 + overrides.id * 1000,
    ...overrides,
  };
}

test("countMessageLines enforces 16-line threshold", () => {
  const sixteen = Array.from({ length: 16 }, (_, i) => `line ${i + 1}`).join(
    "\n",
  );
  assert.deepEqual(countMessageLines(sixteen), {
    lineCount: 16,
    isLong: false,
  });

  const seventeen = Array.from({ length: 17 }, (_, i) => `line ${i + 1}`).join(
    "\n",
  );
  assert.deepEqual(countMessageLines(seventeen), {
    lineCount: 17,
    isLong: true,
  });
  assert.equal(LONG_MESSAGE_LINE_LIMIT, 16);
});

test("parseMessageMentions highlights known bots without breaking emails or prefixes", () => {
  const members = [
    { botId: "bot_1", name: "Bot", accentColor: "#3B82F6" },
    { botId: "bot_2", name: "Bot Pro", accentColor: "#A855F7" },
  ];
  const segments = parseMessageMentions(
    "مرحبا @Bot Pro و @Bot، راسل user@Bot.com ولا تطابق @BotExtra",
    members,
  );
  assert.deepEqual(
    segments.map((s) =>
      s.type === "mention" ? `M:${s.member.botId}` : s.value,
    ),
    [
      "مرحبا ",
      "M:bot_2",
      " و ",
      "M:bot_1",
      "، راسل user@Bot.com ولا تطابق @BotExtra",
    ],
  );
});

test("buildStreamItems groups consecutive sender messages and inserts round/leader dividers", () => {
  const msgs: Message[] = [
    makeMessage({ id: 1, senderBotId: "bot_1", senderName: "A", turnSeq: 1 }),
    makeMessage({ id: 2, senderBotId: "bot_1", senderName: "A", turnSeq: 2 }),
    makeMessage({ id: 3, senderBotId: "bot_2", senderName: "B", turnSeq: 3 }),
    makeMessage({
      id: 4,
      senderBotId: "leader",
      senderName: "القائد",
      role: MessageRole.leader,
      turnSeq: undefined,
    }),
    makeMessage({
      id: 5,
      senderBotId: "leader",
      senderName: "القائد",
      role: MessageRole.leader,
      turnSeq: undefined,
    }),
    makeMessage({ id: 6, senderBotId: "bot_1", senderName: "A", turnSeq: 4 }),
  ];

  const items = buildStreamItems(msgs, 2);
  assert.equal(items[0].kind, "date_divider");
  assert.equal(items[1].kind, "message");
  assert.equal(items[1].kind === "message" && items[1].grouped, false);
  assert.equal(items[2].kind, "message");
  assert.equal(items[2].kind === "message" && items[2].grouped, true);
  // msg 3 jumps from round 1 (turns 1-2) to round 2 (turn 3) for 2 members
  assert.equal(items[3].kind, "round_divider");
  assert.equal(items[4].kind, "message");
  assert.equal(items[4].kind === "message" && items[4].grouped, false);
  // msg 4 switches from bot to leader
  assert.equal(items[5].kind, "round_divider");
  assert.equal(items[6].kind, "message");
  assert.equal(items[6].kind === "message" && items[6].grouped, false);
  // msg 5 is consecutive leader -> grouped
  assert.equal(items[7].kind, "message");
  assert.equal(items[7].kind === "message" && items[7].grouped, true);
  // msg 6 switches from leader back to bot
  assert.equal(items[8].kind, "round_divider");
  assert.equal(items[9].kind, "message");
  assert.equal(items[9].kind === "message" && items[9].grouped, false);
});

test("buildStreamItems groups parallel round messages under parallel round dividers", () => {
  const msgs: Message[] = [
    makeMessage({ id: 1, senderBotId: "bot_1", senderName: "A", turnSeq: 1 }),
    makeMessage({ id: 2, senderBotId: "bot_2", senderName: "B", turnSeq: 1 }),
    makeMessage({ id: 3, senderBotId: "bot_1", senderName: "A", turnSeq: 2 }),
  ];

  const items = buildStreamItems(msgs, 2, TurnMode.parallel);
  assert.equal(items[0].kind, "date_divider");
  assert.equal(items[1].kind, "round_divider");
  assert.equal(
    items[1].kind === "round_divider" && items[1].label,
    "الجولة المتوازية ١",
  );
  assert.equal(items[2].kind, "message");
  assert.equal(items[3].kind, "message");
  assert.equal(items[4].kind, "round_divider");
  assert.equal(
    items[4].kind === "round_divider" && items[4].label,
    "الجولة المتوازية ٢",
  );
  assert.equal(items[5].kind, "message");
});

test("formatQuoteForComposer inserts @bot and truncated excerpt", () => {
  const botMsg = makeMessage({
    id: 1,
    senderName: "BetaBot",
    content: "  سطر أول\nسطر ثاني   مهم جداً  ",
  });
  assert.equal(
    formatQuoteForComposer(botMsg),
    "@BetaBot «سطر أول سطر ثاني مهم جداً» ",
  );

  const longMsg = makeMessage({
    id: 2,
    senderName: "BetaBot",
    content: "أ".repeat(90),
  });
  assert.equal(formatQuoteForComposer(longMsg, 10), "@BetaBot «أأأأأأأأأأ…» ");
});
