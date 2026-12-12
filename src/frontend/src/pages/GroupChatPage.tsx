import ChatTopBar from "@/components/chat/ChatTopBar";
import Composer, { type ComposerHandle } from "@/components/chat/Composer";
import ControlPanel from "@/components/chat/ControlPanel";
import GroupInfoSheet from "@/components/chat/GroupInfoSheet";
import { KillSwitchDialog } from "@/components/chat/KillSwitchDialog";
import MessageStream from "@/components/chat/MessageStream";
import { useGroupControls } from "@/components/chat/useGroupControls";
import { Button } from "@/components/ui/button";
import { EmptyState } from "@/components/ui/empty-state";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import { Skeleton } from "@/components/ui/skeleton";
import { useGroupDetail } from "@/hooks/useAdminQueries";
import { useGroupEvents } from "@/hooks/useLiveEvents";
import type { GroupDetail, Message, MessageId } from "@/lib/api";
import {
  type ChatFilter,
  EMPTY_CHAT_FILTER,
  type SenderFilter,
  applyChatFilter,
  isChatFilterActive,
} from "@/lib/chatOps";
import { formatQuoteForComposer } from "@/lib/chatStream";
import { formatNumberAr, parseGroupId } from "@/lib/convert";
import { rememberLastGroupId } from "@/lib/lastGroup";
import { cn } from "@/lib/utils";
import { Link } from "@tanstack/react-router";
import {
  AlertCircle,
  ChevronDown,
  ChevronUp,
  MessagesSquare,
  RefreshCw,
  RotateCcw,
  Search,
  X,
} from "lucide-react";
import {
  type ReactNode,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";

function NotFound() {
  return (
    <div
      data-ocid="groupchat.not_found_state"
      className="flex flex-1 items-center justify-center px-6"
    >
      <EmptyState
        icon={<MessagesSquare />}
        title="لم يتم العثور على المجموعة"
        description="ربما تم حذفها أو أن الرابط غير صحيح."
        action={
          <Button asChild>
            <Link to="/admin" data-ocid="groupchat.home_link">
              العودة إلى المجموعات
            </Link>
          </Button>
        }
      />
    </div>
  );
}

function LoadError({
  retrying,
  onRetry,
}: {
  retrying: boolean;
  onRetry: () => void;
}) {
  return (
    <div
      data-ocid="groupchat.error_state"
      className="flex flex-1 items-center justify-center px-6"
    >
      <EmptyState
        icon={<AlertCircle />}
        title="تعذر تحميل المحادثة"
        description="لم يستجب الخادم. تحقق من الاتصال ثم أعد المحاولة."
        action={
          <div className="flex flex-wrap items-center justify-center gap-2">
            <Button
              type="button"
              data-ocid="groupchat.retry_button"
              onClick={onRetry}
              loading={retrying}
            >
              <RefreshCw aria-hidden="true" className="size-4" />
              إعادة المحاولة
            </Button>
            <Button asChild variant="secondary">
              <Link to="/admin" data-ocid="groupchat.home_link">
                العودة إلى المجموعات
              </Link>
            </Button>
          </div>
        }
      />
    </div>
  );
}

function LoadingState() {
  return (
    <div
      data-ocid="groupchat.loading_state"
      aria-busy="true"
      className="flex flex-1 flex-col gap-4 p-4"
    >
      <Skeleton className="h-14 w-full rounded-lg" />
      <div className="mx-auto flex min-h-0 w-full max-w-3xl flex-1 flex-col gap-3">
        <Skeleton className="h-14 w-full rounded-2xl" />
        <Skeleton className="h-14 w-2/3 rounded-2xl" />
        <Skeleton className="h-14 w-1/2 self-end rounded-2xl" />
        <Skeleton className="h-14 w-3/5 rounded-2xl" />
      </div>
    </div>
  );
}

function ChatSearchBar({
  detail,
  filter,
  onChangeFilter,
  matchCount,
  activeIndex,
  onPrev,
  onNext,
  onClear,
  onClose,
}: {
  detail: GroupDetail;
  filter: ChatFilter;
  onChangeFilter: (next: ChatFilter) => void;
  matchCount: number;
  activeIndex: number;
  onPrev: () => void;
  onNext: () => void;
  onClear: () => void;
  onClose: () => void;
}) {
  const inputRef = useRef<HTMLInputElement>(null);
  const active = isChatFilterActive(filter);

  useEffect(() => {
    inputRef.current?.focus();
  }, []);

  const navBtn =
    "inline-flex min-h-9 min-w-9 items-center justify-center rounded-full border border-border bg-secondary/70 text-foreground-secondary transition-colors duration-fast hover:border-border-strong hover:bg-secondary hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/60 disabled:pointer-events-none disabled:opacity-40";

  return (
    <section
      aria-label="بحث وتصفية المحادثة"
      data-ocid="groupchat.search_bar"
      onKeyDown={(e) => {
        if (e.key === "Escape") onClose();
      }}
      className="shrink-0 border-b border-border bg-surface/85 px-3 py-2 md:px-6"
    >
      <div className="mx-auto flex w-full max-w-3xl flex-wrap items-center gap-2">
        <div className="relative flex min-w-[11rem] flex-1 items-center">
          <Search
            aria-hidden="true"
            className="pointer-events-none absolute start-3 size-4 text-muted-foreground"
          />
          <input
            ref={inputRef}
            type="search"
            value={filter.query}
            onChange={(e) =>
              onChangeFilter({ ...filter, query: e.target.value })
            }
            data-ocid="groupchat.search_input"
            aria-label="بحث بكلمة مفتاحية"
            placeholder="ابحث في الرسائل…"
            className="admin-input h-9 w-full ps-9 pe-3 text-sm outline-none focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-ring/60"
          />
        </div>

        <select
          value={filter.sender}
          onChange={(e) =>
            onChangeFilter({
              ...filter,
              sender: e.target.value as SenderFilter,
            })
          }
          data-ocid="groupchat.search_sender"
          aria-label="تصفية حسب المرسل"
          className="admin-input h-9 min-w-[8.5rem] px-3 text-xs font-medium outline-none focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-ring/60"
        >
          <option value="all">كل المرسلين</option>
          <option value="leader">القائد فقط</option>
          {detail.members.map((m) => (
            <option key={m.botId} value={`bot:${m.botId}`}>
              {m.name}
            </option>
          ))}
        </select>

        <div className="flex items-center gap-1.5">
          {active ? (
            <span
              data-ocid="groupchat.search_count"
              aria-live="polite"
              className="min-w-12 text-center font-mono text-xs text-foreground-secondary tabular"
            >
              {matchCount > 0
                ? `${formatNumberAr(activeIndex + 1)}/${formatNumberAr(matchCount)}`
                : "٠/٠"}
            </span>
          ) : null}

          <button
            type="button"
            data-ocid="groupchat.search_prev_button"
            onClick={onPrev}
            disabled={matchCount === 0}
            aria-label="النتيجة السابقة"
            className={navBtn}
          >
            <ChevronUp aria-hidden="true" className="size-4" />
          </button>
          <button
            type="button"
            data-ocid="groupchat.search_next_button"
            onClick={onNext}
            disabled={matchCount === 0}
            aria-label="النتيجة التالية"
            className={navBtn}
          >
            <ChevronDown aria-hidden="true" className="size-4" />
          </button>

          {active ? (
            <button
              type="button"
              data-ocid="groupchat.search_clear_button"
              onClick={() => {
                onClear();
                inputRef.current?.focus();
              }}
              aria-label="مسح الفلتر"
              className={cn(navBtn, "gap-1 px-2.5 text-xs font-semibold")}
            >
              <RotateCcw aria-hidden="true" className="size-3.5" />
              <span>مسح</span>
            </button>
          ) : null}

          <button
            type="button"
            data-ocid="groupchat.search_close_button"
            onClick={onClose}
            aria-label="إغلاق شريط البحث"
            className={navBtn}
          >
            <X aria-hidden="true" className="size-4" />
          </button>
        </div>
      </div>
    </section>
  );
}

function Chat({
  detail,
  live,
  syncError,
  retrying,
  onRetry,
}: {
  detail: GroupDetail;
  live: boolean;
  syncError: boolean;
  retrying: boolean;
  onRetry: () => void;
}) {
  const [infoOpen, setInfoOpen] = useState(false);
  const [controlsOpen, setControlsOpen] = useState(false);
  const [highlightedIds, setHighlightedIds] = useState<ReadonlySet<MessageId>>(
    () => new Set(),
  );
  const [searchOpen, setSearchOpen] = useState(false);
  const [filter, setFilter] = useState<ChatFilter>(EMPTY_CHAT_FILTER);
  const [activeMatchIndex, setActiveMatchIndex] = useState(0);
  const [activeMatchTick, setActiveMatchTick] = useState(0);
  const composerRef = useRef<ComposerHandle>(null);
  const controls = useGroupControls(detail.group.id, detail.group.status);
  const openInfo = () => setInfoOpen(true);

  const filterActive = isChatFilterActive(filter);
  const { filteredMessages, matchedIds } = useMemo(
    () => applyChatFilter(detail.messages, filter),
    [detail.messages, filter],
  );

  const clampedMatchIndex =
    matchedIds.length > 0
      ? Math.min(activeMatchIndex, matchedIds.length - 1)
      : 0;
  const activeMatchId =
    filterActive && matchedIds.length > 0
      ? matchedIds[clampedMatchIndex]
      : null;

  const handleChangeFilter = useCallback((next: ChatFilter) => {
    setFilter(next);
    setActiveMatchIndex(0);
    setActiveMatchTick((t) => (isChatFilterActive(next) ? t + 1 : t));
  }, []);

  const handleClearFilter = useCallback(() => {
    setFilter(EMPTY_CHAT_FILTER);
    setActiveMatchIndex(0);
  }, []);

  const handlePrevMatch = useCallback(() => {
    if (matchedIds.length === 0) return;
    setActiveMatchIndex(
      (idx) => (idx - 1 + matchedIds.length) % matchedIds.length,
    );
    setActiveMatchTick((t) => t + 1);
  }, [matchedIds.length]);

  const handleNextMatch = useCallback(() => {
    if (matchedIds.length === 0) return;
    setActiveMatchIndex((idx) => (idx + 1) % matchedIds.length);
    setActiveMatchTick((t) => t + 1);
  }, [matchedIds.length]);

  const handleQuote = useCallback((message: Message) => {
    composerRef.current?.insertQuote(formatQuoteForComposer(message));
  }, []);

  const handleToggleHighlight = useCallback((messageId: MessageId) => {
    setHighlightedIds((prev) => {
      const next = new Set(prev);
      if (next.has(messageId)) {
        next.delete(messageId);
      } else {
        next.add(messageId);
      }
      return next;
    });
  }, []);

  return (
    <>
      <ChatTopBar
        detail={detail}
        controls={controls}
        connected={live}
        searchOpen={searchOpen}
        searchActive={filterActive}
        onToggleSearch={() => setSearchOpen((open) => !open)}
        onOpenInfo={openInfo}
        onOpenControls={() => setControlsOpen(true)}
      />

      <main className="flex min-h-0 min-w-0 flex-1 flex-col">
        {searchOpen ? (
          <ChatSearchBar
            detail={detail}
            filter={filter}
            onChangeFilter={handleChangeFilter}
            matchCount={matchedIds.length}
            activeIndex={clampedMatchIndex}
            onPrev={handlePrevMatch}
            onNext={handleNextMatch}
            onClear={handleClearFilter}
            onClose={() => {
              setSearchOpen(false);
              handleClearFilter();
            }}
          />
        ) : null}

        <MessageStream
          detail={detail}
          messages={filteredMessages}
          filterActive={filterActive}
          searchQuery={filter.query}
          activeMatchId={activeMatchId}
          activeMatchTick={activeMatchTick}
          onClearFilter={handleClearFilter}
          onOpenInfo={openInfo}
          highlightedIds={highlightedIds}
          canQuote={!controls.ended}
          onQuote={handleQuote}
          onToggleHighlight={handleToggleHighlight}
        />

        {syncError ? (
          <div
            role="alert"
            data-ocid="groupchat.sync_error_state"
            className="flex flex-wrap items-center justify-between gap-2 border-t border-destructive/25 bg-destructive/10 px-4 py-2 text-xs font-medium text-foreground"
          >
            <span className="flex items-center gap-1.5 text-destructive">
              <AlertCircle aria-hidden="true" className="size-3.5 shrink-0" />
              تعذر تحديث المحادثة. قد لا تظهر أحدث الرسائل.
            </span>
            <Button
              type="button"
              size="sm"
              variant="secondary"
              data-ocid="groupchat.sync_retry_button"
              onClick={onRetry}
              loading={retrying}
            >
              <RefreshCw aria-hidden="true" className="size-3.5" />
              إعادة المحاولة
            </Button>
          </div>
        ) : null}

        {controls.error ? (
          <p
            role="alert"
            data-ocid="groupchat.action_error_state"
            className="border-t border-destructive/25 bg-destructive/10 px-4 py-2 text-center text-xs font-medium text-destructive"
          >
            {controls.error}
          </p>
        ) : null}

        <Composer ref={composerRef} detail={detail} ended={controls.ended} />
      </main>

      <GroupInfoSheet
        detail={detail}
        controls={controls}
        open={infoOpen}
        onOpenChange={setInfoOpen}
      />

      <Sheet open={controlsOpen} onOpenChange={setControlsOpen}>
        <SheetContent
          side="bottom"
          dir="rtl"
          data-ocid="groupchat.controls_sheet"
          className="flex max-h-[88dvh] flex-col gap-0 rounded-t-xl border-x border-border bg-card p-0 sm:mx-auto sm:max-w-xl"
        >
          <SheetHeader className="border-b border-border-subtle pe-12">
            <SheetTitle className="font-display text-base">
              التحكم في المجموعة
            </SheetTitle>
            <SheetDescription className="truncate">
              {detail.group.name}
            </SheetDescription>
          </SheetHeader>
          <ControlPanel
            detail={detail}
            controls={controls}
            className="flex min-h-0 flex-1 flex-col"
          />
        </SheetContent>
      </Sheet>

      <KillSwitchDialog controls={controls} />
    </>
  );
}

export default function GroupChatPage({ id }: { id: string }) {
  const groupId = parseGroupId(id);
  const live = useGroupEvents(groupId);
  const { data, isLoading, isError, refetch } = useGroupDetail(groupId, live);
  const [manualRetry, setManualRetry] = useState(false);

  // Marks this group in the list on the next visit; display-only, never blocking.
  useEffect(() => {
    if (groupId !== null) rememberLastGroupId(groupId);
  }, [groupId]);

  const handleRetry = () => {
    if (manualRetry) return;
    setManualRetry(true);
    void refetch().finally(() => setManualRetry(false));
  };

  let body: ReactNode;
  if (groupId === null) {
    body = <NotFound />;
  } else if (!data && isError) {
    body = <LoadError retrying={manualRetry} onRetry={handleRetry} />;
  } else if (!data && !isLoading) {
    body = <NotFound />;
  } else if (!data) {
    body = <LoadingState />;
  } else {
    body = (
      <Chat
        key={data.group.id}
        detail={data}
        live={live}
        syncError={isError}
        retrying={manualRetry}
        onRetry={handleRetry}
      />
    );
  }

  return (
    <div
      data-ocid="groupchat.page"
      dir="rtl"
      className="flex min-h-0 flex-1 flex-col"
    >
      {body}
    </div>
  );
}
