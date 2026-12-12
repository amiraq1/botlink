import BotAvatar from "@/components/chat/BotAvatar";
import { writeClipboard } from "@/components/chat/CopyButton";
import { type Message, type MessageId, MessageRole } from "@/lib/api";
import { type BotRoleIconKind, resolveBotRoleIconKind } from "@/lib/botAssets";
import {
  type FormattedBlock,
  parseInlineCode,
  parseMessageBlocks,
  sliceFormattedBlocks,
} from "@/lib/chatFormat";
import {
  LONG_MESSAGE_LINE_LIMIT,
  type MentionMember,
  countMessageLines,
  parseMessageMentions,
} from "@/lib/chatStream";
import { accentClass, formatClockAr, formatNumberAr } from "@/lib/convert";
import { cn } from "@/lib/utils";
import {
  Activity,
  Bookmark,
  Bot,
  Check,
  CheckCheck,
  ChevronDown,
  ChevronUp,
  Code2,
  Copy,
  Info,
  PenLine,
  Reply,
  Search,
  Sparkles,
} from "lucide-react";
import {
  type ReactNode,
  memo,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";

const EMPTY_MEMBERS: readonly MentionMember[] = [];

const INTENT_LABELS_AR: Record<string, string> = {
  proposal: "اقتراح",
  question: "سؤال",
  answer: "إجابة",
  objection: "اعتراض",
  decision: "قرار",
  handoff: "تسليم دور",
  summary: "ملخص",
};

function IntentBadge({ intent }: { intent?: string }) {
  const label = intent ? INTENT_LABELS_AR[intent] : undefined;
  if (!label) return null;
  return (
    <span
      data-ocid="groupchat.message_intent"
      data-intent={intent}
      className="shrink-0 rounded-full border border-border bg-secondary px-1.5 py-0.5 text-2xs font-semibold text-muted-foreground"
    >
      {label}
    </span>
  );
}

/** "↩ يرد على" line that scrolls to the answered message. */
function ReplyToLine({ id, index }: { id: number; index: number }) {
  return (
    <button
      type="button"
      data-ocid={`groupchat.message_reply_to.${index}`}
      onClick={() => {
        const target = document.querySelector(
          `[data-message-id="${id}"]`,
        ) as HTMLElement | null;
        target?.scrollIntoView({ block: "nearest", behavior: "smooth" });
      }}
      className="mb-1 inline-flex max-w-full items-center gap-1 truncate rounded-md border border-border-subtle bg-background/60 px-1.5 py-0.5 text-2xs font-medium text-muted-foreground transition-colors hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/60"
    >
      <Reply aria-hidden="true" className="size-3 shrink-0" />
      <span className="truncate">يرد على #{formatNumberAr(id)}</span>
    </button>
  );
}

function BotRoleIcon({ kind }: { kind: BotRoleIconKind }) {
  const cls = "size-3.5 shrink-0 text-bot";
  switch (kind) {
    case "activity":
      return <Activity aria-hidden="true" className={cls} />;
    case "code":
      return <Code2 aria-hidden="true" className={cls} />;
    case "sparkles":
      return <Sparkles aria-hidden="true" className={cls} />;
    case "search":
      return <Search aria-hidden="true" className={cls} />;
    case "pen":
      return <PenLine aria-hidden="true" className={cls} />;
    default:
      return <Bot aria-hidden="true" className={cls} />;
  }
}

function highlightKeyword(
  text: string,
  query: string,
  inLeaderBubble: boolean,
  keyPrefix: string,
): ReactNode {
  const needle = query.trim();
  if (!needle) return text;
  const lower = text.toLowerCase();
  const needleLower = needle.toLowerCase();
  const parts: Array<string | ReactNode> = [];
  let cursor = 0;
  let matchIdx = lower.indexOf(needleLower, cursor);
  let partNum = 0;
  while (matchIdx !== -1) {
    if (matchIdx > cursor) {
      parts.push(text.slice(cursor, matchIdx));
    }
    const end = matchIdx + needle.length;
    parts.push(
      <mark
        key={`${keyPrefix}-m-${partNum++}`}
        className={cn(
          "rounded-sm px-0.5",
          inLeaderBubble
            ? "bg-background/90 font-semibold text-warning"
            : "bg-warning/30 text-foreground",
        )}
      >
        {text.slice(matchIdx, end)}
      </mark>,
    );
    cursor = end;
    matchIdx = lower.indexOf(needleLower, cursor);
  }
  if (parts.length === 0) return text;
  if (cursor < text.length) parts.push(text.slice(cursor));
  return parts;
}

function renderInlineContent(
  text: string,
  members: readonly MentionMember[],
  inLeaderBubble: boolean,
  searchQuery: string,
  keyPrefix: string,
): ReactNode {
  const inlineParts = parseInlineCode(text);
  let partOffset = 0;
  return inlineParts.map((part) => {
    const partPos = partOffset;
    partOffset += part.value.length;
    if (part.type === "code") {
      return (
        <code
          key={`${keyPrefix}-c-${partPos}`}
          dir="ltr"
          className={cn(
            "mx-0.5 inline-block max-w-full break-all rounded-md border px-1.5 py-0.5 font-mono text-[0.86em]",
            inLeaderBubble
              ? "border-border/60 bg-background/85 text-foreground"
              : "border-border bg-background/75 text-foreground",
          )}
        >
          {highlightKeyword(
            part.value,
            searchQuery,
            inLeaderBubble,
            `${keyPrefix}-c-${partPos}`,
          )}
        </code>
      );
    }

    const segments = parseMessageMentions(part.value, members);
    if (segments.length === 1 && segments[0].type === "text") {
      return highlightKeyword(
        part.value,
        searchQuery,
        inLeaderBubble,
        `${keyPrefix}-t-${partPos}`,
      );
    }

    let segOffset = 0;
    return segments.map((segment) => {
      const segPos = segOffset;
      segOffset += segment.value.length;
      return segment.type === "text" ? (
        highlightKeyword(
          segment.value,
          searchQuery,
          inLeaderBubble,
          `${keyPrefix}-t-${partPos}-${segPos}`,
        )
      ) : (
        <bdi
          key={`${keyPrefix}-m-${partPos}-${segPos}-${segment.member.botId}`}
          dir="auto"
          data-mention="true"
          className={cn(
            accentClass(segment.member.accentColor, segment.member.name),
            "mx-0.5 inline-flex items-center rounded-md border px-1.5 py-0.5 text-[0.9em] font-semibold leading-none text-bot",
            inLeaderBubble
              ? "border-[oklch(var(--bot-accent)/0.6)] bg-background/90"
              : "border-[oklch(var(--bot-accent)/0.5)] bg-background/80",
          )}
        >
          {highlightKeyword(
            segment.value,
            searchQuery,
            inLeaderBubble,
            `${keyPrefix}-mb-${partPos}-${segPos}`,
          )}
        </bdi>
      );
    });
  });
}

function CodeBlockView({
  lang,
  code,
  inLeaderBubble,
  searchQuery,
  keyPrefix,
}: {
  lang: string;
  code: string;
  inLeaderBubble: boolean;
  searchQuery: string;
  keyPrefix: string;
}) {
  const [copied, setCopied] = useState(false);
  const timerRef = useRef<number | undefined>(undefined);

  useEffect(() => () => window.clearTimeout(timerRef.current), []);

  const handleCopyCode = async () => {
    const ok = await writeClipboard(code);
    if (!ok) return;
    setCopied(true);
    window.clearTimeout(timerRef.current);
    timerRef.current = window.setTimeout(() => setCopied(false), 1800);
  };

  return (
    <div
      dir="ltr"
      data-ocid="groupchat.code_block"
      className={cn(
        "min-w-0 max-w-full overflow-hidden rounded-xl border text-start",
        inLeaderBubble
          ? "border-border/70 bg-background/90 text-foreground"
          : "border-border bg-background/80 text-foreground",
      )}
    >
      <div className="flex items-center justify-between gap-2 border-b border-border-subtle px-3 py-1">
        <span className="font-mono text-2xs font-semibold text-muted-foreground">
          {lang || "code"}
        </span>
        <button
          type="button"
          onClick={handleCopyCode}
          aria-label={copied ? "تم نسخ كتلة الكود" : "نسخ كتلة الكود"}
          className={cn(
            "inline-flex min-h-8 min-w-8 items-center justify-center gap-1 rounded-full px-2 text-2xs font-medium transition-colors duration-fast focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/60",
            copied
              ? "text-success"
              : "text-muted-foreground hover:bg-secondary hover:text-foreground",
          )}
        >
          {copied ? (
            <Check aria-hidden="true" className="size-3.5" />
          ) : (
            <Copy aria-hidden="true" className="size-3.5" />
          )}
          <span>{copied ? "تم النسخ" : "نسخ"}</span>
        </button>
      </div>
      <pre
        // biome-ignore lint/a11y/noNoninteractiveTabindex: scrollable code block needs keyboard focus for horizontal scrolling
        tabIndex={0}
        aria-label="كتلة كود برمجي قابلة للتمرير"
        className="scrollbar-thin max-w-full overflow-x-auto px-3 py-2.5 font-mono text-xs leading-relaxed text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/60"
      >
        <code>
          {highlightKeyword(
            code,
            searchQuery,
            inLeaderBubble,
            `${keyPrefix}-code`,
          )}
        </code>
      </pre>
    </div>
  );
}

function renderFormattedBlocks(
  blocks: readonly FormattedBlock[],
  members: readonly MentionMember[],
  inLeaderBubble: boolean,
  searchQuery: string,
  clampSingleParagraph: boolean,
) {
  let blockOffset = 0;
  return (
    <div className="min-w-0 max-w-full space-y-2">
      {blocks.map((block) => {
        const blockPos = blockOffset;
        if (block.type === "code_block") {
          blockOffset += block.code.length + 1;
          return (
            <CodeBlockView
              key={`cb-${blockPos}`}
              lang={block.lang}
              code={block.code}
              inLeaderBubble={inLeaderBubble}
              searchQuery={searchQuery}
              keyPrefix={`b-${blockPos}`}
            />
          );
        }

        if (block.type === "list") {
          const ListTag = block.ordered ? "ol" : "ul";
          let itemOffset = 0;
          blockOffset += block.items.join("\n").length + 1;
          return (
            <ListTag
              key={`list-${blockPos}`}
              dir="auto"
              className={cn(
                "space-y-1 ps-5",
                block.ordered ? "list-decimal" : "list-disc",
              )}
            >
              {block.items.map((item) => {
                const itemPos = itemOffset;
                itemOffset += item.length + 1;
                return (
                  <li
                    key={`li-${blockPos}-${itemPos}`}
                    className="break-words [overflow-wrap:anywhere]"
                  >
                    {renderInlineContent(
                      item,
                      members,
                      inLeaderBubble,
                      searchQuery,
                      `b-${blockPos}-i-${itemPos}`,
                    )}
                  </li>
                );
              })}
            </ListTag>
          );
        }

        blockOffset += block.text.length + 1;
        return (
          <p
            key={`p-${blockPos}`}
            dir="auto"
            className={cn(
              "whitespace-pre-wrap break-words [overflow-wrap:anywhere]",
              clampSingleParagraph && blockPos === 0 && "line-clamp-[16]",
            )}
          >
            {renderInlineContent(
              block.text,
              members,
              inLeaderBubble,
              searchQuery,
              `b-${blockPos}`,
            )}
          </p>
        );
      })}
    </div>
  );
}

function MessageActions({
  message,
  index,
  isLeader,
  highlighted,
  canQuote,
  onQuote,
  onToggleHighlight,
}: {
  message: Message;
  index: number;
  isLeader: boolean;
  highlighted: boolean;
  canQuote: boolean;
  onQuote?: (message: Message) => void;
  onToggleHighlight?: (messageId: MessageId) => void;
}) {
  const [copyState, setCopyState] = useState<"idle" | "copied" | "failed">(
    "idle",
  );
  const copyTimer = useRef<number | undefined>(undefined);

  useEffect(() => () => window.clearTimeout(copyTimer.current), []);

  const handleCopy = async () => {
    const ok = await writeClipboard(message.content);
    setCopyState(ok ? "copied" : "failed");
    window.clearTimeout(copyTimer.current);
    copyTimer.current = window.setTimeout(() => setCopyState("idle"), 1800);
  };

  const copyLabel =
    copyState === "copied"
      ? "تم نسخ نص الرسالة"
      : copyState === "failed"
        ? "تعذر نسخ نص الرسالة"
        : "نسخ نص الرسالة";

  const btnBase =
    "inline-flex min-h-8 min-w-8 items-center justify-center gap-1 rounded-full border border-transparent px-2 text-2xs font-medium text-muted-foreground transition-colors duration-fast hover:border-border hover:bg-secondary/80 hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/60";

  return (
    <div
      data-ocid={`groupchat.message_actions.${index}`}
      className="flex flex-wrap items-center gap-1 pt-0.5"
    >
      <button
        type="button"
        data-ocid={`groupchat.message_copy.${index}`}
        onClick={handleCopy}
        aria-label={copyLabel}
        title="نسخ نص الرسالة"
        className={cn(
          btnBase,
          copyState === "copied" &&
            "border-success/40 bg-success-soft text-success hover:border-success/50 hover:bg-success-soft hover:text-success",
          copyState === "failed" &&
            "border-destructive/40 bg-destructive-soft text-destructive",
        )}
      >
        {copyState === "copied" ? (
          <Check aria-hidden="true" className="size-3.5" />
        ) : (
          <Copy aria-hidden="true" className="size-3.5" />
        )}
        <span className="sr-only" aria-live="polite">
          {copyLabel}
        </span>
      </button>

      {onQuote ? (
        <button
          type="button"
          data-ocid={`groupchat.message_quote.${index}`}
          onClick={() => onQuote(message)}
          disabled={!canQuote}
          aria-label={
            isLeader
              ? "اقتباس ورد في حقل الكتابة"
              : `اقتباس ورد كقائد على ${message.senderName}`
          }
          className={cn(
            btnBase,
            "px-2.5 disabled:pointer-events-none disabled:opacity-40",
          )}
        >
          <Reply aria-hidden="true" className="size-3.5" />
          <span>اقتباس ورد</span>
        </button>
      ) : null}

      {onToggleHighlight ? (
        <button
          type="button"
          data-ocid={`groupchat.message_highlight.${index}`}
          aria-pressed={highlighted}
          aria-label={highlighted ? "مميّزة — إلغاء التمييز" : "تمييز نقطة مهمة"}
          onClick={() => onToggleHighlight(message.id)}
          className={cn(
            btnBase,
            highlighted &&
              "border-warning/50 bg-warning-soft px-2.5 text-warning hover:border-warning/70 hover:bg-warning-soft hover:text-warning",
          )}
        >
          <Bookmark
            aria-hidden="true"
            className={cn("size-3.5", highlighted && "fill-current")}
          />
          {highlighted ? <span>مميّزة</span> : null}
        </button>
      ) : null}
    </div>
  );
}

/** One chat message: system pill, leader (end side), or bot (start side, accent avatar). */
function MessageBubble({
  message,
  index,
  grouped = false,
  members = EMPTY_MEMBERS,
  senderRoleTitle,
  senderOnline = false,
  highlighted = false,
  isSearchMatch = false,
  searchQuery = "",
  canQuote = true,
  onQuote,
  onToggleHighlight,
}: {
  message: Message;
  index: number;
  grouped?: boolean;
  members?: readonly MentionMember[];
  senderRoleTitle?: string;
  senderOnline?: boolean;
  highlighted?: boolean;
  isSearchMatch?: boolean;
  searchQuery?: string;
  canQuote?: boolean;
  onQuote?: (message: Message) => void;
  onToggleHighlight?: (messageId: MessageId) => void;
}) {
  const isSystem = message.senderBotId === "system";
  const isLeader = message.role === MessageRole.leader;
  const rowRef = useRef<HTMLDivElement>(null);
  const [expanded, setExpanded] = useState(false);
  const roleIconKind = useMemo(
    () => resolveBotRoleIconKind(message.senderName, senderRoleTitle),
    [message.senderName, senderRoleTitle],
  );

  const { lineCount, isLong } = useMemo(
    () =>
      isSystem
        ? { lineCount: 1, isLong: false }
        : countMessageLines(message.content),
    [isSystem, message.content],
  );
  const collapsed = isLong && !expanded;

  const parsedBlocks = useMemo(
    () => (isSystem ? [] : parseMessageBlocks(message.content)),
    [isSystem, message.content],
  );

  const visibleBlocks = useMemo(() => {
    if (isSystem) return [];
    if (!collapsed) return parsedBlocks;
    return sliceFormattedBlocks(parsedBlocks, LONG_MESSAGE_LINE_LIMIT);
  }, [collapsed, isSystem, parsedBlocks]);

  const clampSingleParagraph =
    collapsed &&
    visibleBlocks.length === 1 &&
    visibleBlocks[0].type === "paragraph";

  const systemContent = useMemo(
    () =>
      isSystem
        ? renderInlineContent(
            message.content,
            members,
            false,
            searchQuery,
            "sys",
          )
        : null,
    [isSystem, members, message.content, searchQuery],
  );

  const handleToggleExpand = () => {
    const willCollapse = expanded;
    setExpanded((prev) => !prev);
    if (willCollapse) {
      window.requestAnimationFrame(() => {
        const row = rowRef.current;
        if (!row) return;
        const stream = row.closest('[data-ocid="groupchat.stream"]');
        if (!stream) return;
        const rowTop = row.getBoundingClientRect().top;
        const streamTop = stream.getBoundingClientRect().top;
        if (rowTop < streamTop) {
          row.scrollIntoView({ block: "nearest", behavior: "auto" });
        }
      });
    }
  };

  const time = (
    <time
      dateTime={new Date(message.createdAt).toISOString()}
      className="shrink-0 font-mono text-2xs text-muted-foreground tabular"
    >
      {formatClockAr(message.createdAt)}
    </time>
  );

  if (isSystem) {
    return (
      <div
        data-ocid={`groupchat.message.${index}`}
        data-message-id={message.id}
        className="msg-row flex animate-message-in justify-center py-1"
      >
        <div className="bubble-system flex max-w-[92%] flex-wrap items-center justify-center gap-x-2 gap-y-1 px-3.5 py-1.5 text-center text-xs md:max-w-[75%]">
          <Info
            aria-hidden="true"
            className="size-3.5 shrink-0 text-muted-foreground"
          />
          <p
            dir="auto"
            className="whitespace-pre-wrap break-words [overflow-wrap:anywhere]"
          >
            {systemContent}
          </p>
          <time
            dateTime={new Date(message.createdAt).toISOString()}
            className="shrink-0 font-mono text-2xs text-muted-foreground tabular"
          >
            {formatClockAr(message.createdAt)}
          </time>
        </div>
      </div>
    );
  }

  const expandButton = isLong ? (
    <button
      type="button"
      data-ocid={`groupchat.message_toggle.${index}`}
      aria-expanded={expanded}
      onClick={handleToggleExpand}
      className={cn(
        "mt-2 inline-flex min-h-8 items-center gap-1.5 rounded-full border px-3 py-1 text-xs font-semibold transition-colors duration-fast focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/60",
        isLeader
          ? "border-border/60 bg-background/85 text-foreground hover:bg-background"
          : "border-border bg-surface/85 text-foreground hover:bg-elevated",
      )}
    >
      {expanded ? (
        <>
          <ChevronUp aria-hidden="true" className="size-3.5" />
          طيّ الرد ({formatNumberAr(lineCount)} سطرًا)
        </>
      ) : (
        <>
          <ChevronDown aria-hidden="true" className="size-3.5" />
          عرض كامل الرد ({formatNumberAr(lineCount)} سطرًا)
        </>
      )}
    </button>
  ) : null;

  const highlightBadge = highlighted ? (
    <span className="inline-flex items-center gap-1 rounded-full bg-warning-soft px-2 py-0.5 text-2xs font-semibold text-warning">
      <Bookmark aria-hidden="true" className="size-3 fill-current" />
      نقطة مميّزة
    </span>
  ) : null;

  if (isLeader) {
    return (
      <div
        ref={rowRef}
        data-ocid={`groupchat.message.${index}`}
        data-message-id={message.id}
        data-grouped={grouped ? "true" : undefined}
        data-highlighted={highlighted ? "true" : undefined}
        data-search-match={isSearchMatch ? "true" : undefined}
        className={cn(
          "msg-row group/msg flex animate-message-in justify-end gap-2",
          grouped && "-mt-2",
        )}
      >
        <div className="flex min-w-0 max-w-[85%] flex-col items-end gap-1 md:max-w-[68%]">
          <div
            className={cn(
              "bubble-leader min-w-0 max-w-full px-4 py-2.5 text-base leading-relaxed transition-shadow duration-fast",
              highlighted &&
                "ring-2 ring-warning/80 ring-offset-2 ring-offset-background",
              !highlighted &&
                isSearchMatch &&
                "ring-2 ring-primary/80 ring-offset-2 ring-offset-background",
            )}
            style={grouped ? undefined : { borderStartEndRadius: 6 }}
          >
            <div className="mb-1 flex items-center justify-between gap-4">
              {!grouped ? (
                <span className="text-xs font-bold text-primary-foreground/95">
                  القائد
                </span>
              ) : (
                <span />
              )}
              <time
                dateTime={new Date(message.createdAt).toISOString()}
                className="shrink-0 font-mono text-2xs text-primary-foreground/75 tabular"
              >
                {formatClockAr(message.createdAt)}
              </time>
            </div>
            {renderFormattedBlocks(
              visibleBlocks,
              members,
              true,
              searchQuery,
              clampSingleParagraph,
            )}
            {expandButton}
            <div className="mt-1 flex items-center justify-between gap-2">
              {highlightBadge ?? <span />}
              <CheckCheck
                aria-hidden="true"
                className="size-3.5 shrink-0 text-primary-foreground/85"
              />
            </div>
          </div>
          <div className="max-h-0 overflow-hidden opacity-0 transition-opacity duration-fast group-hover/msg:max-h-12 group-hover/msg:opacity-100 group-focus-within/msg:max-h-12 group-focus-within/msg:opacity-100">
            <MessageActions
              message={message}
              index={index}
              isLeader
              highlighted={highlighted}
              canQuote={canQuote}
              onQuote={onQuote}
              onToggleHighlight={onToggleHighlight}
            />
          </div>
        </div>
      </div>
    );
  }

  return (
    <div
      ref={rowRef}
      data-ocid={`groupchat.message.${index}`}
      data-message-id={message.id}
      data-grouped={grouped ? "true" : undefined}
      data-highlighted={highlighted ? "true" : undefined}
      data-search-match={isSearchMatch ? "true" : undefined}
      className={cn(
        accentClass(message.senderColor, message.senderBotId),
        "msg-row group/msg flex animate-message-in items-start justify-start gap-2.5",
        grouped && "-mt-2",
      )}
    >
      {grouped ? (
        <span aria-hidden="true" className="w-10 shrink-0" />
      ) : (
        <BotAvatar
          name={message.senderName}
          accentColor={message.senderColor}
          size="md"
          state={senderOnline ? "live" : "idle"}
          className="mt-1"
        />
      )}
      <div className="flex min-w-0 max-w-[85%] flex-col gap-1 md:max-w-[68%]">
        <div
          className={cn(
            "bubble-bot bubble-bot-accent min-w-0 max-w-full px-4 py-2.5 text-base leading-relaxed transition-shadow duration-fast",
            !grouped && "bubble-tail",
            highlighted &&
              "ring-2 ring-warning/80 ring-offset-2 ring-offset-background",
            !highlighted &&
              isSearchMatch &&
              "ring-2 ring-primary/80 ring-offset-2 ring-offset-background",
          )}
        >
          <div className="mb-1 flex items-center justify-between gap-4">
            {!grouped ? (
              <span className="inline-flex min-w-0 items-center gap-1.5 text-xs font-bold text-bot">
                <bdi className="truncate">{message.senderName}</bdi>
                <BotRoleIcon kind={roleIconKind} />
                <IntentBadge intent={message.intent} />
              </span>
            ) : (
              <span />
            )}
            {time}
          </div>
          {message.replyToId ? (
            <ReplyToLine id={message.replyToId} index={index} />
          ) : null}
          {renderFormattedBlocks(
            visibleBlocks,
            members,
            false,
            searchQuery,
            clampSingleParagraph,
          )}
          {expandButton}
          <div className="mt-1 flex items-center justify-between gap-2">
            {highlightBadge ?? <span />}
            <CheckCheck
              aria-hidden="true"
              className="size-3.5 shrink-0 text-bot"
            />
          </div>
        </div>
        <div className="max-h-0 overflow-hidden opacity-0 transition-opacity duration-fast group-hover/msg:max-h-12 group-hover/msg:opacity-100 group-focus-within/msg:max-h-12 group-focus-within/msg:opacity-100">
          <MessageActions
            message={message}
            index={index}
            isLeader={false}
            highlighted={highlighted}
            canQuote={canQuote}
            onQuote={onQuote}
            onToggleHighlight={onToggleHighlight}
          />
        </div>
      </div>
    </div>
  );
}

export default memo(MessageBubble);
