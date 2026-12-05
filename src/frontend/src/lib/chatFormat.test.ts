import assert from "node:assert/strict";
import test from "node:test";
import {
  parseInlineCode,
  parseMessageBlocks,
  sliceFormattedBlocks,
} from "./chatFormat";
import { parseMessageMentions } from "./chatStream";

test("parseMessageBlocks separates paragraphs, bullet/numbered lists, and fenced code blocks", () => {
  const input = [
    "فقرة تمهيدية مع @AlphaBot",
    "",
    "- البند الأول",
    "* البند الثاني مع `inline`",
    "",
    "1. الخطوة الأولى",
    "2. الخطوة الثانية",
    "",
    "```ts",
    "const x = '@AlphaBot';",
    "console.log('<script>alert(1)</script>');",
    "```",
  ].join("\n");

  const blocks = parseMessageBlocks(input);
  assert.deepEqual(blocks, [
    { type: "paragraph", text: "فقرة تمهيدية مع @AlphaBot" },
    {
      type: "list",
      ordered: false,
      items: ["البند الأول", "البند الثاني مع `inline`"],
    },
    {
      type: "list",
      ordered: true,
      items: ["الخطوة الأولى", "الخطوة الثانية"],
    },
    {
      type: "code_block",
      lang: "ts",
      code: "const x = '@AlphaBot';\nconsole.log('<script>alert(1)</script>');",
    },
  ]);
});

test("parseInlineCode keeps raw HTML strings literal and isolates code from @mentions", () => {
  const text =
    "افحص `<img src=x onerror=alert(1)>` ثم راسل @BetaBot ولا تغيّر `@BetaBot`";
  const parts = parseInlineCode(text);
  assert.deepEqual(parts, [
    { type: "text", value: "افحص " },
    { type: "code", value: "<img src=x onerror=alert(1)>" },
    { type: "text", value: " ثم راسل @BetaBot ولا تغيّر " },
    { type: "code", value: "@BetaBot" },
  ]);

  const members = [{ botId: "bot_2", name: "BetaBot", accentColor: "#A855F7" }];
  // Mentions are parsed only in text parts, never inside inline code
  const mentionNamesInText = parts
    .filter((p) => p.type === "text")
    .flatMap((p) => parseMessageMentions(p.value, members))
    .filter((s) => s.type === "mention")
    .map((s) => s.member.name);
  assert.deepEqual(mentionNamesInText, ["BetaBot"]);
});

test("sliceFormattedBlocks truncates multi-block long replies cleanly to 16 lines", () => {
  const lines = Array.from(
    { length: 22 },
    (_, i) => `${i + 1}. عنصر رقم ${i + 1}`,
  );
  const blocks = parseMessageBlocks(lines.join("\n"));
  const sliced = sliceFormattedBlocks(blocks, 16);
  assert.equal(sliced.length, 1);
  assert.equal(sliced[0].type, "list");
  if (sliced[0].type === "list") {
    assert.equal(sliced[0].items.length, 16);
    assert.equal(sliced[0].items[0], "عنصر رقم 1");
    assert.equal(sliced[0].items[15], "عنصر رقم 16");
  }
});

test("parseMessageBlocks closes unclosed code fence safely at end of message", () => {
  const blocks = parseMessageBlocks('```json\n{"ok": true}');
  assert.deepEqual(blocks, [
    { type: "code_block", lang: "json", code: '{"ok": true}' },
  ]);
});
