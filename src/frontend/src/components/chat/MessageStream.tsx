import BotAvatar from "@/components/chat/BotAvatar";
import GroupIntroCard from "@/components/chat/GroupIntroCard";
import MessageBubble from "@/components/chat/MessageBubble";
import { Button } from "@/components/ui/button";
import { EmptyState } from "@/components/ui/empty-state";
import {
  type GroupDetail,
  GroupStatus,
  type Message,
  type MessageId,
  TurnMode,
} from "@/lib/api";
import { buildStreamItems } from "@/lib/chatStream";
import { isMemberOnline } from "@/lib/convert";
import { ArrowDown, Info, MessageCircle, SearchX } from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";

const PIN_THRESHOLD_PX = 80;

function TypingBubble({
  name,
  accentColor,
  online,
}: {
  name: string;
  accentColor: string;
  online: boolean;
}) {
  return (
    <div className="msg-row flex animate-fade-in items-start gap-2.5">
      <BotAvatar
        name={name}
        accentColor={accentColor}
        size="md"
        state={online ? "live" : "idle"}
        className="mt-1"
      />
      <div className="flex flex-col gap-1">
        <span className="px-1 text-xs font-bold text-muted-foreground">
          <bdi>{name}</bdi>
        </span>
        <div className="bubble-bot bubble-tail flex items-center gap-1.5 px-4 py-3.5">
          <span aria-hidden="true" className="flex items-center gap-1">
            {[0, 150, 300].map((delay) => (
              <span
                key={delay}
                style={{ animationDelay: `${delay}ms` }}
                className="size-1.5 animate-typing-dot rounded-full bg-muted-foreground motion-reduce:animate-none"
              />
            ))}
          </span>
          <span className="sr-only">{name} يكتب الآن…</span>
        </div>
      </div>
    </div>
  );
}

/** Scrolling message list pinned to the newest message unless the admin scrolled up. */
export default function MessageStream({
  detail,
  messages,
  filterActive = false,
  searchQuery = "",
  activeMatchId = null,
  activeMatchTick = 0,
  onClearFilter,
  onOpenInfo,
  highlightedIds,
  canQuote = true,
  onQuote,
  onToggleHighlight,
}: {
  detail: GroupDetail;
  messages?: Message[];
  filterActive?: boolean;
  searchQuery?: string;
  activeMatchId?: MessageId | null;
  activeMatchTick?: number;
  onClearFilter?: () => void;
  onOpenInfo: () => void;
  highlightedIds?: ReadonlySet<MessageId>;
  canQuote?: boolean;
  onQuote?: (message: Message) => void;
  onToggleHighlight?: (messageId: MessageId) => void;
}) {
  const scrollRef = useRef<HTMLDivElement>(null);
  const pinned = useRef(true);
  const [showJump, setShowJump] = useState(false);

  const visibleMessages = messages ?? detail.messages;

  const scrollToEnd = useCallback((smooth: boolean) => {
    const el = scrollRef.current;
    if (!el) return;
    el.scrollTo({ top: el.scrollHeight, behavior: smooth ? "smooth" : "auto" });
  }, []);

  const handleScroll = () => {
    const el = scrollRef.current;
    if (!el) return;
    const atEnd =
      el.scrollHeight - el.scrollTop - el.clientHeight < PIN_THRESHOLD_PX;
    pinned.current = atEnd;
    setShowJump(!atEnd);
  };

  // Scroll only when the unfiltered list grows; only moves when pinned to the bottom.
  useEffect(() => {
    if (filterActive || visibleMessages.length === 0 || !pinned.current) return;
    scrollToEnd(false);
    const frame = window.requestAnimationFrame(() => {
      if (pinned.current) scrollToEnd(false);
    });
    const settle = window.setTimeout(() => {
      if (pinned.current) scrollToEnd(false);
    }, 120);
    return () => {
      window.cancelAnimationFrame(frame);
      window.clearTimeout(settle);
    };
  }, [filterActive, visibleMessages.length, scrollToEnd]);

  // Scroll the active search match into view whenever navigation moves.
  useEffect(() => {
    if (activeMatchId === null || activeMatchTick === 0) return;
    const container = scrollRef.current;
    if (!container) return;
    const target = container.querySelector<HTMLElement>(
      `[data-message-id="${activeMatchId}"]`,
    );
    if (!target) return;
    pinned.current = false;
    target.scrollIntoView({ block: "center", behavior: "smooth" });
  }, [activeMatchId, activeMatchTick]);

  const items = useMemo(
    () =>
      buildStreamItems(
        visibleMessages,
        detail.members.length,
        detail.group.turnMode,
      ),
    [visibleMessages, detail.members.length, detail.group.turnMode],
  );

  const memberMetaById = useMemo(
    () =>
      new Map(
        detail.members.map((m) => [
          m.botId,
          { roleTitle: m.roleTitle, online: isMemberOnline(m) },
        ]),
      ),
    [detail.members],
  );

  const mentionMembers = useMemo(
    () =>
      detail.members.map((m) => ({
        botId: m.botId,
        name: m.name,
        accentColor: m.accentColor,
      })),
    [detail.members],
  );

  const isParallelRunning =
    detail.group.status === GroupStatus.running &&
    detail.group.turnMode === TurnMode.parallel;

  const pendingParallel = isParallelRunning
    ? detail.members.filter((m) => detail.group.turnQueue.includes(m.botId))
    : [];

  const current =
    detail.group.status === GroupStatus.running && !isParallelRunning
      ? detail.members.find((m) => m.botId === detail.group.currentTurnBotId)
      : undefined;

  return (
    <div className="relative min-h-0 flex-1">
      <div
        ref={scrollRef}
        onScroll={handleScroll}
        data-ocid="groupchat.stream"
        role="log"
        aria-live="polite"
        aria-relevant="additions"
        aria-label="سجل المحادثة"
        className="scrollbar-thin h-full overflow-y-auto overscroll-contain"
      >
        <div className="mx-auto flex w-full max-w-3xl flex-col gap-3 px-3 py-4 md:px-6">
          {!filterActive ? <GroupIntroCard detail={detail} /> : null}
          {items.length === 0 ? (
            filterActive ? (
              <EmptyState
                ocid="groupchat.search_empty_state"
                icon={<SearchX />}
                title="لا توجد رسائل مطابقة"
                description="جرّب كلمة مفتاحية أخرى أو بدّل المرسل المحدد."
                className="mx-auto mt-4 w-full max-w-md"
                action={
                  onClearFilter ? (
                    <Button
                      type="button"
                      size="sm"
                      variant="secondary"
                      data-ocid="groupchat.search_empty_clear_button"
                      onClick={onClearFilter}
                    >
                      مسح الفلتر
                    </Button>
                  ) : null
                }
              />
            ) : (
              <EmptyState
                ocid="groupchat.empty_state"
                icon={<MessageCircle />}
                title="لا توجد رسائل بعد"
                description="اكتب رسالة للفريق من الأسفل لبدء المحادثة، أو افتح معلومات المجموعة لمشاركة روابط البوتات."
                className="mx-auto mt-4 w-full max-w-md"
                action={
                  <Button
                    type="button"
                    size="sm"
                    variant="secondary"
                    data-ocid="groupchat.empty_info_button"
                    onClick={onOpenInfo}
                  >
                    <Info aria-hidden="true" className="size-4" />
                    معلومات المجموعة والروابط
                  </Button>
                }
              />
            )
          ) : (
            items.map((item) => {
              if (item.kind === "date_divider") {
                return (
                  <div
                    key={item.key}
                    data-ocid="groupchat.date_divider"
                    className="flex items-center gap-3 py-1"
                  >
                    <span
                      aria-hidden="true"
                      className="h-px flex-1 bg-border-subtle"
                    />
                    <span className="shrink-0 text-2xs font-medium text-muted-foreground">
                      {item.label}
                    </span>
                    <span
                      aria-hidden="true"
                      className="h-px flex-1 bg-border-subtle"
                    />
                  </div>
                );
              }
              if (item.kind === "round_divider") {
                return (
                  <div
                    key={item.key}
                    data-ocid="groupchat.round_divider"
                    className="flex items-center gap-3 py-1"
                  >
                    <span
                      aria-hidden="true"
                      className="h-px flex-1 bg-border-subtle"
                    />
                    <span className="shrink-0 rounded-full border border-border-subtle bg-surface/80 px-2.5 py-0.5 font-mono text-2xs font-semibold text-foreground-secondary">
                      {item.label}
                    </span>
                    <span
                      aria-hidden="true"
                      className="h-px flex-1 bg-border-subtle"
                    />
                  </div>
                );
              }
              const senderMeta = memberMetaById.get(item.message.senderBotId);
              return (
                <MessageBubble
                  key={item.key}
                  message={item.message}
                  index={item.index}
                  grouped={item.grouped}
                  members={mentionMembers}
                  senderRoleTitle={senderMeta?.roleTitle}
                  senderOnline={senderMeta?.online ?? false}
                  highlighted={highlightedIds?.has(item.message.id) ?? false}
                  isSearchMatch={activeMatchId === item.message.id}
                  searchQuery={searchQuery}
                  canQuote={canQuote}
                  onQuote={onQuote}
                  onToggleHighlight={onToggleHighlight}
                />
              );
            })
          )}
          {!filterActive && isParallelRunning && pendingParallel.length > 0 ? (
            <div
              data-ocid="groupchat.parallel_pending"
              className="msg-row flex animate-fade-in flex-wrap items-center gap-2 rounded-2xl border border-border bg-secondary/60 px-3 py-2 text-xs text-muted-foreground"
            >
              <div className="flex shrink-0 items-center -space-x-1.5 rtl:space-x-reverse">
                {pendingParallel.slice(0, 4).map((m) => (
                  <BotAvatar
                    key={m.botId}
                    name={m.name}
                    accentColor={m.accentColor}
                    size="sm"
                    state={isMemberOnline(m) ? "live" : "idle"}
                  />
                ))}
              </div>
              <span className="min-w-0 flex-1 leading-relaxed">
                {pendingParallel.map((m, i) => (
                  <span key={m.botId} className="font-semibold text-foreground">
                    {i > 0 ? "، " : ""}
                    <bdi>{m.name}</bdi>
                  </span>
                ))}{" "}
                <span>يكتبون ردود الجولة بالتوازي…</span>
              </span>
            </div>
          ) : !filterActive && current ? (
            <TypingBubble
              name={current.name}
              accentColor={current.accentColor}
              online={isMemberOnline(current)}
            />
          ) : null}
        </div>
      </div>
      {showJump ? (
        <button
          type="button"
          data-ocid="groupchat.scroll_latest_button"
          aria-label="الانتقال إلى أحدث رسالة"
          onClick={() => {
            pinned.current = true;
            setShowJump(false);
            scrollToEnd(true);
          }}
          className="absolute bottom-3 start-3 flex size-10 items-center justify-center rounded-full border border-border bg-elevated text-foreground shadow-lg transition-colors duration-fast hover:bg-secondary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/60"
        >
          <ArrowDown aria-hidden="true" className="size-4" />
        </button>
      ) : null}
    </div>
  );
}
