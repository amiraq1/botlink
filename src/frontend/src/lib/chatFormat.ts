export type FormattedBlock =
  | { type: "paragraph"; text: string }
  | { type: "list"; ordered: boolean; items: string[] }
  | { type: "code_block"; lang: string; code: string };

export type InlinePart =
  | { type: "text"; value: string }
  | { type: "code"; value: string };

const FENCE_OPEN_RE = /^\s*```([^\s`]*)\s*$/;
const FENCE_CLOSE_RE = /^\s*```\s*$/;
const BULLET_RE = /^\s*[-*]\s+(.+)$/;
const NUMBERED_RE = /^\s*\d+[.)]\s+(.+)$/;

/**
 * Parses raw message text into safe structural blocks (paragraphs, lists, fenced
 * code blocks) without HTML parsing or external dependencies.
 */
export function parseMessageBlocks(content: string): FormattedBlock[] {
  if (!content) return [{ type: "paragraph", text: "" }];

  const lines = content.split(/\r\n|\r|\n/);
  const blocks: FormattedBlock[] = [];
  let paragraphLines: string[] = [];
  let listState: { ordered: boolean; items: string[] } | null = null;
  let codeState: { lang: string; lines: string[] } | null = null;

  const flushParagraph = () => {
    if (paragraphLines.length > 0) {
      blocks.push({ type: "paragraph", text: paragraphLines.join("\n") });
      paragraphLines = [];
    }
  };

  const flushList = () => {
    if (listState && listState.items.length > 0) {
      blocks.push({
        type: "list",
        ordered: listState.ordered,
        items: listState.items,
      });
      listState = null;
    }
  };

  for (const line of lines) {
    if (codeState) {
      if (FENCE_CLOSE_RE.test(line)) {
        blocks.push({
          type: "code_block",
          lang: codeState.lang,
          code: codeState.lines.join("\n"),
        });
        codeState = null;
      } else {
        codeState.lines.push(line);
      }
      continue;
    }

    const fenceMatch = FENCE_OPEN_RE.exec(line);
    if (fenceMatch) {
      flushParagraph();
      flushList();
      codeState = { lang: fenceMatch[1] || "", lines: [] };
      continue;
    }

    if (line.trim() === "") {
      flushParagraph();
      flushList();
      continue;
    }

    const bulletMatch = BULLET_RE.exec(line);
    if (bulletMatch) {
      flushParagraph();
      if (!listState || listState.ordered) {
        flushList();
        listState = { ordered: false, items: [] };
      }
      listState.items.push(bulletMatch[1]);
      continue;
    }

    const numberedMatch = NUMBERED_RE.exec(line);
    if (numberedMatch) {
      flushParagraph();
      if (!listState || !listState.ordered) {
        flushList();
        listState = { ordered: true, items: [] };
      }
      listState.items.push(numberedMatch[1]);
      continue;
    }

    flushList();
    paragraphLines.push(line);
  }

  if (codeState) {
    blocks.push({
      type: "code_block",
      lang: codeState.lang,
      code: codeState.lines.join("\n"),
    });
  }
  flushList();
  flushParagraph();

  return blocks.length > 0 ? blocks : [{ type: "paragraph", text: content }];
}

/** Splits an inline line/paragraph into plain text and `inline code` spans. */
export function parseInlineCode(text: string): InlinePart[] {
  if (!text.includes("`")) return [{ type: "text", value: text }];

  const parts: InlinePart[] = [];
  const pattern = /`([^`\n]+)`/g;
  let cursor = 0;

  for (
    let match = pattern.exec(text);
    match !== null;
    match = pattern.exec(text)
  ) {
    if (match.index > cursor) {
      parts.push({ type: "text", value: text.slice(cursor, match.index) });
    }
    parts.push({ type: "code", value: match[1] });
    cursor = match.index + match[0].length;
  }

  if (cursor < text.length) {
    parts.push({ type: "text", value: text.slice(cursor) });
  }

  return parts.length > 0 ? parts : [{ type: "text", value: text }];
}

/** Truncates parsed blocks cleanly to `maxLines` when a long reply is collapsed. */
export function sliceFormattedBlocks(
  blocks: readonly FormattedBlock[],
  maxLines: number,
): FormattedBlock[] {
  if (maxLines <= 0) return [];
  const result: FormattedBlock[] = [];
  let remaining = maxLines;

  for (const block of blocks) {
    if (remaining <= 0) break;

    if (block.type === "paragraph") {
      const lines = block.text.split("\n");
      if (lines.length <= remaining) {
        result.push(block);
        remaining -= lines.length;
      } else {
        result.push({
          type: "paragraph",
          text: lines.slice(0, remaining).join("\n"),
        });
        remaining = 0;
      }
      continue;
    }

    if (block.type === "list") {
      const takenItems: string[] = [];
      for (const item of block.items) {
        if (remaining <= 0) break;
        takenItems.push(item);
        remaining -= Math.max(1, item.split("\n").length);
      }
      if (takenItems.length > 0) {
        result.push({
          type: "list",
          ordered: block.ordered,
          items: takenItems,
        });
      }
      continue;
    }

    const codeLines = block.code.split("\n");
    const codeBudget = Math.max(1, remaining - 1);
    if (codeLines.length <= codeBudget) {
      result.push(block);
      remaining -= codeLines.length + 1;
    } else {
      result.push({
        type: "code_block",
        lang: block.lang,
        code: codeLines.slice(0, codeBudget).join("\n"),
      });
      remaining = 0;
    }
  }

  return result;
}
