import {
  type Group,
  type GroupDetail,
  GroupStatus,
  type MemberView,
  type Message,
  type MessageId,
  MessageRole,
  TurnMode,
} from "@/lib/api";
import {
  clampTurn,
  formatClockAr,
  formatNumberAr,
  groupStatusLabelAr,
  isMemberInCooldown,
  isMemberOnline,
  turnModeLabelAr,
} from "@/lib/convert";

/* ------------------------------------------------------------------ */
/* Live turn timer & deterministic next-speaker queue resolution       */
/* ------------------------------------------------------------------ */

export interface NextSpeakerResult {
  member: MemberView;
  certain: boolean;
}

/**
 * Resolves the next bot expected to speak from the current Group + MemberView snapshot,
 * mirroring `internal/store/engine.go` (`popQueue` / `nextAutoSpeaker`).
 *
 * Returns null when the group is not running, on the final turn (`turnSeq >= maxTurns`),
 * or when `leader_round` has an empty queue (returning control to the leader).
 */
export function resolveNextSpeaker(
  group: Group,
  members: readonly MemberView[],
  nowMs = Date.now(),
): NextSpeakerResult | null {
  if (
    group.status !== GroupStatus.running ||
    members.length === 0 ||
    group.turnSeq >= group.maxTurns
  ) {
    return null;
  }

  const byId = new Map(members.map((m) => [m.botId, m]));

  if (group.turnMode === TurnMode.leader_round) {
    for (const queuedId of group.turnQueue) {
      const found = byId.get(queuedId);
      if (found) return { member: found, certain: true };
    }
    return null;
  }

  if (group.turnMode === TurnMode.parallel) {
    return null;
  }

  if (group.turnMode === TurnMode.review) {
    if (members.length < 2) return null;
    const currentId = group.currentTurnBotId ?? "";
    const currentIdx = currentId
      ? members.findIndex((m) => m.botId === currentId)
      : -1;
    const next = members[(currentIdx + 1) % members.length];
    return next ? { member: next, certain: true } : null;
  }

  // auto_round_robin: members arrive sorted by botNum from the Go store.
  if (members.length < 2) return null;
  const currentId = group.currentTurnBotId ?? "";
  const currentIdx = currentId
    ? members.findIndex((m) => m.botId === currentId)
    : -1;
  const start = currentIdx >= 0 ? (currentIdx + 1) % members.length : 0;

  const candidates: MemberView[] = [];
  let afterMember: MemberView | undefined;
  let anyHealthy = false;
  for (let k = 0; k < members.length; k += 1) {
    const candidate = members[(start + k) % members.length];
    if (candidate.botId === currentId) {
      afterMember = candidate;
      continue;
    }
    if (!isMemberInCooldown(candidate, nowMs)) {
      anyHealthy = true;
    }
    candidates.push(candidate);
  }
  if (candidates.length === 0) return null;
  if (
    !anyHealthy &&
    afterMember &&
    !isMemberInCooldown(afterMember, nowMs) &&
    isMemberOnline(afterMember)
  ) {
    return { member: afterMember, certain: afterMember.isMock };
  }

  const latencyTier = (m: MemberView) =>
    (m.responseCount ?? 0) > 0 && (m.avgLatencyMs ?? 0) > 0
      ? Math.floor((m.avgLatencyMs ?? 0) / 10_000)
      : 0;

  let best = candidates[0];
  for (let i = 1; i < candidates.length; i += 1) {
    const c = candidates[i];
    if (!anyHealthy) {
      if (isMemberOnline(c) !== isMemberOnline(best)) {
        if (isMemberOnline(c)) best = c;
      } else if ((c.cooldownUntil ?? 0) < (best.cooldownUntil ?? 0)) {
        best = c;
      }
      continue;
    }
    const cCool = isMemberInCooldown(c, nowMs);
    const bCool = isMemberInCooldown(best, nowMs);
    if (cCool !== bCool) {
      if (!cCool) best = c;
      continue;
    }
    const cOn = isMemberOnline(c);
    const bOn = isMemberOnline(best);
    if (cOn !== bOn) {
      if (cOn) best = c;
      continue;
    }
    if (latencyTier(c) < latencyTier(best)) {
      best = c;
    }
  }

  return {
    member: best,
    certain:
      isMemberOnline(best) && !isMemberInCooldown(best, nowMs)
        ? best.isMock
        : false,
  };
}

/** Formats elapsed wait time since `turnStartedAt` as `mm:ss` (or `hh:mm:ss`). */
export function formatElapsedTimer(
  turnStartedAt: number,
  nowMs: number,
): string {
  if (!Number.isFinite(turnStartedAt) || turnStartedAt <= 0) return "";
  const totalSec = Math.max(0, Math.floor((nowMs - turnStartedAt) / 1000));
  const hours = Math.floor(totalSec / 3600);
  const mins = Math.floor((totalSec % 3600) / 60);
  const secs = totalSec % 60;
  const pad = (n: number) => String(n).padStart(2, "0");
  return hours > 0
    ? `${hours}:${pad(mins)}:${pad(secs)}`
    : `${pad(mins)}:${pad(secs)}`;
}

/* ------------------------------------------------------------------ */
/* In-chat search & sender filtering                                   */
/* ------------------------------------------------------------------ */

export type SenderFilter = "all" | "leader" | `bot:${string}`;

export interface ChatFilter {
  sender: SenderFilter;
  query: string;
}

export const EMPTY_CHAT_FILTER: ChatFilter = {
  sender: "all",
  query: "",
};

export function isChatFilterActive(filter: ChatFilter): boolean {
  return filter.sender !== "all" || filter.query.trim().length > 0;
}

export function matchesChatFilter(
  message: Message,
  filter: ChatFilter,
): boolean {
  if (filter.sender === "leader") {
    if (message.role !== MessageRole.leader) return false;
  } else if (filter.sender.startsWith("bot:")) {
    const botId = filter.sender.slice(4);
    if (
      message.role !== MessageRole.bot ||
      message.senderBotId === "system" ||
      message.senderBotId !== botId
    ) {
      return false;
    }
  }

  const needle = filter.query.trim().toLowerCase();
  if (!needle) return true;
  return message.content.toLowerCase().includes(needle);
}

/** Filters messages and returns the ordered matching message IDs when any filter is active. */
export function applyChatFilter(
  messages: readonly Message[],
  filter: ChatFilter,
): {
  filteredMessages: Message[];
  matchedIds: MessageId[];
} {
  if (!isChatFilterActive(filter)) {
    return {
      filteredMessages: messages as Message[],
      matchedIds: [],
    };
  }
  const filteredMessages: Message[] = [];
  const matchedIds: MessageId[] = [];
  for (const m of messages) {
    if (matchesChatFilter(m, filter)) {
      filteredMessages.push(m);
      matchedIds.push(m.id);
    }
  }
  return { filteredMessages, matchedIds };
}

/* ------------------------------------------------------------------ */
/* @mention autocomplete & quick-intervention presets                  */
/* ------------------------------------------------------------------ */

export interface MentionTrigger {
  start: number;
  end: number;
  query: string;
}

/** Detects an active `@query` token immediately before `caret` for autocomplete. */
export function findMentionTrigger(
  text: string,
  caret: number,
): MentionTrigger | null {
  const pos = Math.max(0, Math.min(caret, text.length));
  const before = text.slice(0, pos);
  const atIndex = before.lastIndexOf("@");
  if (atIndex < 0) return null;

  if (atIndex > 0) {
    const prevChar = before[atIndex - 1];
    if (!/[\s(\[{"'،,;:]/.test(prevChar)) {
      return null;
    }
  }

  const query = before.slice(atIndex + 1);
  if (/[\r\n\t\s]/.test(query)) return null;
  return { start: atIndex, end: pos, query };
}

export function filterMentionMembers(
  members: readonly MemberView[],
  query: string,
): MemberView[] {
  const q = query.trim().toLowerCase();
  if (!q) return [...members];
  return members.filter((m) => m.name.toLowerCase().includes(q));
}

export function applyMentionAutocomplete(
  text: string,
  trigger: MentionTrigger,
  memberName: string,
): { nextText: string; nextCaret: number } {
  const prefix = text.slice(0, trigger.start);
  const suffix = text.slice(trigger.end);
  const needsSpace = suffix.length === 0 || !/^\s/.test(suffix);
  const inserted = needsSpace ? `@${memberName} ` : `@${memberName}`;
  const nextText = `${prefix}${inserted}${suffix}`;
  return {
    nextText,
    nextCaret: prefix.length + inserted.length + (needsSpace ? 0 : 1),
  };
}

export interface QuickIntervention {
  id: string;
  label: string;
  text: string;
}

export const QUICK_INTERVENTIONS: readonly QuickIntervention[] = [
  {
    id: "summarize",
    label: "لخّص النقاط المتفق عليها",
    text: "لخّصوا النقاط المتفق عليها حتى الآن في نقاط واضحة.",
  },
  {
    id: "conflicts",
    label: "اذكر الخلافات فقط",
    text: "اذكروا نقاط الخلاف الجوهرية فقط مع خلاصة كل رأي.",
  },
  {
    id: "decide",
    label: "انتقل للقرار النهائي",
    text: "انتقلوا الآن إلى القرار النهائي وخطة التنفيذ المقترحة.",
  },
  {
    id: "evidence",
    label: "اطلب مثالاً عملياً",
    text: "قدّموا مثالاً عملياً أو دليلاً محدداً يدعم هذا الطرح.",
  },
];

/* ------------------------------------------------------------------ */
/* Local Markdown export                                               */
/* ------------------------------------------------------------------ */

/** Builds a clean, ordered Markdown transcript of the group conversation. */
export function formatConversationMarkdown(
  detail: GroupDetail,
  exportedAt: Date = new Date(),
): string {
  const { group, members, messages } = detail;
  const lines: string[] = [];

  lines.push(`# ${group.name}`);
  lines.push("");
  if (group.topic.trim()) {
    lines.push(`- **الموضوع:** ${group.topic.trim()}`);
  }
  if (group.description.trim()) {
    lines.push(`- **الوصف:** ${group.description.trim()}`);
  }
  lines.push(`- **الحالة:** ${groupStatusLabelAr(group.status)}`);
  lines.push(`- **نمط الأدوار:** ${turnModeLabelAr(group.turnMode)}`);
  lines.push(
    `- **التقدم:** ${formatNumberAr(clampTurn(group.turnSeq, group.maxTurns))}/${formatNumberAr(group.maxTurns)}`,
  );
  lines.push(`- **تاريخ التصدير:** ${exportedAt.toISOString()}`);
  lines.push("");

  lines.push(`## الأعضاء (${formatNumberAr(members.length)})`);
  lines.push("");
  for (const m of members) {
    const kind = m.isMock ? "تجريبي" : m.isManaged ? "مُدار" : "خارجي";
    const role = m.roleTitle.trim() || "بدون دور محدد";
    lines.push(`- **${m.name}** — ${role} (${kind})`);
  }
  lines.push("");

  const ordered = [...messages].sort((a, b) => {
    const turnA = a.turnSeq ?? Number.MAX_SAFE_INTEGER;
    const turnB = b.turnSeq ?? Number.MAX_SAFE_INTEGER;
    if (a.createdAt !== b.createdAt) return a.createdAt - b.createdAt;
    if (turnA !== turnB) return turnA - turnB;
    return a.id - b.id;
  });

  lines.push(`## سجل المحادثة (${formatNumberAr(ordered.length)})`);
  lines.push("");

  if (ordered.length === 0) {
    lines.push("_لا توجد رسائل مسجلة._");
  } else {
    for (const msg of ordered) {
      const time = formatClockAr(msg.createdAt);
      if (msg.senderBotId === "system") {
        lines.push(`> *[نظام · ${time}]* ${msg.content}`);
        lines.push("");
      } else if (msg.role === MessageRole.leader) {
        lines.push(`### القائد · ${time}`);
        lines.push("");
        lines.push(msg.content);
        lines.push("");
      } else {
        const turnBadge =
          typeof msg.turnSeq === "number"
            ? ` (الدور ${formatNumberAr(msg.turnSeq)})`
            : "";
        lines.push(`### ${msg.senderName}${turnBadge} · ${time}`);
        lines.push("");
        lines.push(msg.content);
        lines.push("");
      }
    }
  }

  return lines.join("\n");
}

export function buildMarkdownFilename(
  groupName: string,
  groupId: number,
): string {
  const printable = Array.from(groupName.trim())
    .filter((ch) => ch.charCodeAt(0) >= 32)
    .join("");
  const slug = printable
    .replace(/[<>:"/\\|?*\u061f]+/g, "")
    .replace(/\s+/g, "-")
    .replace(/-+/g, "-")
    .replace(/^-|-$/g, "")
    .slice(0, 48);
  return `${slug || `group-${groupId}`}-transcript.md`;
}
