import { type Message, MessageRole, TurnMode } from "@/lib/api";
import { dayKey, formatDayDividerAr, formatNumberAr } from "@/lib/convert";
import { isLongGap } from "@/lib/messageGap";

export const LONG_MESSAGE_LINE_LIMIT = 16;
const CHARS_PER_WRAPPED_LINE = 80;
const QUOTE_EXCERPT_CHARS = 80;

export interface MentionMember {
  botId: string;
  name: string;
  accentColor: string;
}

export type MessageSegment =
  | { type: "text"; value: string }
  | { type: "mention"; value: string; member: MentionMember };

export type StreamItem =
  | {
      kind: "date_divider";
      key: string;
      label: string;
    }
  | {
      kind: "round_divider";
      key: string;
      label: string;
    }
  | {
      kind: "message";
      key: string;
      message: Message;
      index: number;
      grouped: boolean;
    };

/** Counts explicit lines and conservative wrapped lines to decide if a reply exceeds 16 lines. */
export function countMessageLines(content: string): {
  lineCount: number;
  isLong: boolean;
} {
  const explicitLines = content.split(/\r\n|\r|\n/);
  const explicitCount = explicitLines.length;
  const wrappedCount = explicitLines.reduce(
    (sum, line) =>
      sum + Math.max(1, Math.ceil(line.length / CHARS_PER_WRAPPED_LINE)),
    0,
  );
  const lineCount = Math.max(explicitCount, wrappedCount);
  return {
    lineCount,
    isLong: lineCount > LONG_MESSAGE_LINE_LIMIT,
  };
}

function escapeRegex(value: string): string {
  return value.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

/** Splits message text into plain slices and known @bot mention chips without HTML injection. */
export function parseMessageMentions(
  content: string,
  members: readonly MentionMember[],
): MessageSegment[] {
  if (!content || members.length === 0) {
    return [{ type: "text", value: content }];
  }

  const byName = new Map<string, MentionMember>();
  for (const member of members) {
    const trimmed = member.name.trim();
    if (trimmed && !byName.has(trimmed)) {
      byName.set(trimmed, member);
    }
  }
  if (byName.size === 0) {
    return [{ type: "text", value: content }];
  }

  const sortedNames = Array.from(byName.keys()).sort(
    (a, b) => b.length - a.length,
  );
  const pattern = new RegExp(
    `@(${sortedNames.map(escapeRegex).join("|")})`,
    "g",
  );

  const segments: MessageSegment[] = [];
  let cursor = 0;

  for (
    let match = pattern.exec(content);
    match !== null;
    match = pattern.exec(content)
  ) {
    const start = match.index;
    const matchedText = match[0];
    const name = match[1];
    const end = start + matchedText.length;
    const prevChar = start > 0 ? content[start - 1] : "";
    const nextChar = end < content.length ? content[end] : "";

    if (
      (prevChar && /[\p{L}\p{N}_.-]/u.test(prevChar)) ||
      (nextChar && /[\p{L}\p{N}_]/u.test(nextChar))
    ) {
      continue;
    }

    const member = byName.get(name);
    if (!member) continue;

    if (start > cursor) {
      segments.push({ type: "text", value: content.slice(cursor, start) });
    }
    segments.push({ type: "mention", value: matchedText, member });
    cursor = end;
  }

  if (cursor < content.length) {
    segments.push({ type: "text", value: content.slice(cursor) });
  }

  return segments.length > 0 ? segments : [{ type: "text", value: content }];
}

/** Formats a compact @mention + excerpt string to insert into the leader composer. */
export function formatQuoteForComposer(
  message: Message,
  maxLength = QUOTE_EXCERPT_CHARS,
): string {
  const normalized = message.content.replace(/\s+/g, " ").trim();
  const chars = Array.from(normalized);
  const excerpt =
    chars.length > maxLength
      ? `${chars.slice(0, maxLength).join("")}…`
      : normalized;

  if (message.role === MessageRole.bot && message.senderBotId !== "system") {
    return excerpt
      ? `@${message.senderName} «${excerpt}» `
      : `@${message.senderName} `;
  }
  return excerpt ? `«${excerpt}» ` : "";
}

/**
 * Interleaves day/gap dividers and light round/mode dividers while marking
 * consecutive messages from the same sender as grouped.
 */
export function buildStreamItems(
  messages: readonly Message[],
  memberCount: number,
  turnMode?: TurnMode,
): StreamItem[] {
  const items: StreamItem[] = [];
  const step = Math.max(1, memberCount);
  const isParallel = turnMode === TurnMode.parallel;
  let previous: Message | undefined;
  let previousRound: number | undefined;

  messages.forEach((message, i) => {
    const newDay =
      !previous || dayKey(previous.createdAt) !== dayKey(message.createdAt);
    const longGap = isLongGap(previous?.createdAt, message.createdAt);
    let hadDivider = false;

    if (newDay || longGap) {
      items.push({
        kind: "date_divider",
        key: `divider-${message.id}`,
        label: formatDayDividerAr(message.createdAt),
      });
      hadDivider = true;
    }

    const isCurrentSystem = message.senderBotId === "system";
    const isPrevSystem = previous?.senderBotId === "system";
    const botRound =
      !isCurrentSystem &&
      message.role === MessageRole.bot &&
      typeof message.turnSeq === "number" &&
      message.turnSeq > 0
        ? isParallel
          ? message.turnSeq
          : Math.floor((message.turnSeq - 1) / step) + 1
        : undefined;

    if (
      isParallel &&
      !isCurrentSystem &&
      botRound !== undefined &&
      (previousRound === undefined ||
        botRound > previousRound ||
        (!isPrevSystem && previous?.role === MessageRole.leader))
    ) {
      items.push({
        kind: "round_divider",
        key: `round-${message.id}`,
        label: `الجولة المتوازية ${formatNumberAr(botRound)}`,
      });
      hadDivider = true;
    } else if (!hadDivider && previous && !isCurrentSystem) {
      let roundLabel: string | null = null;
      if (
        !isPrevSystem &&
        previous.role === MessageRole.bot &&
        message.role === MessageRole.leader
      ) {
        roundLabel = "توجيه القائد";
      } else if (
        !isPrevSystem &&
        previous.role === MessageRole.leader &&
        message.role === MessageRole.bot
      ) {
        roundLabel =
          typeof message.turnSeq === "number"
            ? `ردود الفريق · الدور ${formatNumberAr(message.turnSeq)}`
            : "ردود الفريق";
      } else if (
        botRound !== undefined &&
        previousRound !== undefined &&
        botRound > previousRound &&
        typeof message.turnSeq === "number"
      ) {
        roundLabel = `الجولة ${formatNumberAr(botRound)} · الدور ${formatNumberAr(message.turnSeq)}`;
      }

      if (roundLabel) {
        items.push({
          kind: "round_divider",
          key: `round-${message.id}`,
          label: roundLabel,
        });
        hadDivider = true;
      }
    }

    if (botRound !== undefined) {
      previousRound = botRound;
    }

    const grouped =
      !hadDivider &&
      previous !== undefined &&
      !isPrevSystem &&
      !isCurrentSystem &&
      previous.role === message.role &&
      (message.role === MessageRole.leader ||
        previous.senderBotId === message.senderBotId);

    items.push({
      kind: "message",
      key: `message-${message.id}`,
      message,
      index: i + 1,
      grouped,
    });
    previous = message;
  });

  return items;
}
