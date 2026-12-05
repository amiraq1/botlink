import BotAvatar from "@/components/chat/BotAvatar";
import { useSendLeaderMessage } from "@/hooks/useAdminQueries";
import type { GroupDetail } from "@/lib/api";
import {
  QUICK_INTERVENTIONS,
  applyMentionAutocomplete,
  filterMentionMembers,
  findMentionTrigger,
} from "@/lib/chatOps";
import { accentClass, isMemberOnline } from "@/lib/convert";
import { cn } from "@/lib/utils";
import { ChevronDown, ChevronUp, SendHorizontal, Sparkles } from "lucide-react";
import {
  type FormEvent,
  type KeyboardEvent,
  forwardRef,
  useCallback,
  useImperativeHandle,
  useMemo,
  useRef,
  useState,
} from "react";

export interface ComposerHandle {
  insertQuote: (snippet: string) => void;
}

/**
 * Sticky composer: @mention chips, @ autocomplete listbox, optional quick-intervention
 * chips, text input, and round Send button. Disabled while sending or once ended.
 */
const Composer = forwardRef<
  ComposerHandle,
  {
    detail: GroupDetail;
    ended: boolean;
  }
>(function Composer({ detail, ended }, ref) {
  const [text, setText] = useState("");
  const [caretPos, setCaretPos] = useState(0);
  const [activeIndex, setActiveIndex] = useState(0);
  const [dismissedKey, setDismissedKey] = useState<string | null>(null);
  const [showQuick, setShowQuick] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  const sendingRef = useRef(false);
  const send = useSendLeaderMessage();

  const focusInputAt = useCallback((pos?: number) => {
    window.requestAnimationFrame(() => {
      const el = inputRef.current;
      if (!el) return;
      el.focus();
      const target = pos !== undefined ? pos : el.value.length;
      el.setSelectionRange(target, target);
      setCaretPos(target);
    });
  }, []);

  useImperativeHandle(
    ref,
    () => ({
      insertQuote: (snippet: string) => {
        if (ended || send.isPending || !snippet) return;
        setText((current) => {
          const trimmed = current.trimEnd();
          return trimmed ? `${trimmed} ${snippet}` : snippet;
        });
        focusInputAt();
      },
    }),
    [ended, focusInputAt, send.isPending],
  );

  const insertText = (snippet: string) => {
    if (ended || send.isPending || !snippet) return;
    setText((current) => {
      const spacer = current.length > 0 && !current.endsWith(" ") ? " " : "";
      return `${current}${spacer}${snippet}`;
    });
    focusInputAt();
  };

  const trigger = useMemo(
    () => (ended || send.isPending ? null : findMentionTrigger(text, caretPos)),
    [caretPos, ended, send.isPending, text],
  );

  const triggerKey = trigger ? `${trigger.start}:${trigger.query}` : null;
  const suggestions = useMemo(
    () => (trigger ? filterMentionMembers(detail.members, trigger.query) : []),
    [detail.members, trigger],
  );

  const autocompleteOpen =
    trigger !== null && suggestions.length > 0 && triggerKey !== dismissedKey;

  const clampedActiveIndex =
    suggestions.length > 0 ? Math.min(activeIndex, suggestions.length - 1) : 0;

  const selectSuggestion = (memberName: string) => {
    if (!trigger) return;
    const { nextText, nextCaret } = applyMentionAutocomplete(
      text,
      trigger,
      memberName,
    );
    setText(nextText);
    setDismissedKey(null);
    setActiveIndex(0);
    focusInputAt(nextCaret);
  };

  const handleInputKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (!autocompleteOpen) return;
    if (event.key === "ArrowDown") {
      event.preventDefault();
      setActiveIndex((prev) => (prev + 1) % suggestions.length);
    } else if (event.key === "ArrowUp") {
      event.preventDefault();
      setActiveIndex(
        (prev) => (prev - 1 + suggestions.length) % suggestions.length,
      );
    } else if (event.key === "Enter") {
      const selected = suggestions[clampedActiveIndex];
      if (selected) {
        event.preventDefault();
        selectSuggestion(selected.name);
      }
    } else if (event.key === "Escape") {
      event.preventDefault();
      setDismissedKey(triggerKey);
    }
  };

  const handleSubmit = (event: FormEvent) => {
    event.preventDefault();
    const captured = text.trim();
    if (!captured || ended || sendingRef.current || send.isPending) return;
    sendingRef.current = true;
    setError(null);
    setText("");
    setCaretPos(0);
    setDismissedKey(null);
    send.mutate(
      { groupId: detail.group.id, text: captured },
      {
        onSettled: () => {
          sendingRef.current = false;
        },
        onError: () => {
          setError("تعذر إرسال الرسالة. حاول مرة أخرى.");
          setText((current) => (current === "" ? captured : current));
        },
      },
    );
  };

  const canSend = !ended && text.trim().length > 0 && !send.isPending;

  return (
    <form
      onSubmit={handleSubmit}
      data-ocid="groupchat.composer"
      className="admin-composer sticky bottom-0 shrink-0 px-3 pt-2 md:px-6"
    >
      <div className="relative mx-auto flex w-full max-w-3xl flex-col gap-1.5">
        {detail.members.length > 0 ? (
          <div className="flex items-center gap-2">
            <div
              data-ocid="groupchat.mention_list"
              className="scrollbar-thin -mx-1 flex min-w-0 flex-1 flex-nowrap gap-1.5 overflow-x-auto px-1 pb-0.5 md:flex-wrap md:overflow-x-visible"
            >
              {detail.members.map((m, i) => (
                <button
                  key={m.botId}
                  type="button"
                  data-ocid={`groupchat.mention_chip.${i + 1}`}
                  onClick={() => insertText(`@${m.name} `)}
                  disabled={ended || send.isPending}
                  dir="auto"
                  className={cn(
                    accentClass(m.accentColor, m.name),
                    "mention-chip min-h-8 shrink-0 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/60 disabled:opacity-50",
                  )}
                >
                  <bdi dir="auto">@{m.name}</bdi>
                </button>
              ))}
            </div>
            <button
              type="button"
              data-ocid="groupchat.quick_interventions_toggle"
              aria-expanded={showQuick}
              onClick={() => setShowQuick((v) => !v)}
              className="inline-flex min-h-8 shrink-0 items-center gap-1 rounded-full border border-border bg-secondary/70 px-2.5 text-2xs font-semibold text-foreground-secondary transition-colors duration-fast hover:border-border-strong hover:bg-secondary hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/60"
            >
              <Sparkles aria-hidden="true" className="size-3 text-primary" />
              <span className="sr-only sm:not-sr-only">تدخلات سريعة</span>
              {showQuick ? (
                <ChevronUp aria-hidden="true" className="size-3" />
              ) : (
                <ChevronDown aria-hidden="true" className="size-3" />
              )}
            </button>
          </div>
        ) : null}

        {showQuick ? (
          <div
            data-ocid="groupchat.quick_interventions_list"
            className="scrollbar-thin -mx-1 flex flex-nowrap gap-1.5 overflow-x-auto px-1 pb-0.5 md:flex-wrap md:overflow-x-visible"
          >
            {QUICK_INTERVENTIONS.map((preset, i) => (
              <button
                key={preset.id}
                type="button"
                data-ocid={`groupchat.quick_intervention.${i + 1}`}
                onClick={() => insertText(preset.text)}
                disabled={ended || send.isPending}
                className="inline-flex min-h-8 shrink-0 items-center rounded-full border border-border-subtle bg-surface/80 px-2.5 text-2xs font-medium text-foreground-secondary transition-colors duration-fast hover:border-border-strong hover:bg-secondary hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/60 disabled:opacity-45"
              >
                {preset.label}
              </button>
            ))}
          </div>
        ) : null}

        {error ? (
          <p
            role="alert"
            data-ocid="groupchat.send_error_state"
            className="px-2 text-xs font-medium text-destructive"
          >
            {error}
          </p>
        ) : null}

        <div className="relative">
          {autocompleteOpen ? (
            <div
              id="composer-mention-listbox"
              // biome-ignore lint/a11y/useSemanticElements: ARIA combobox popup requires custom listbox for avatar options
              role="listbox"
              tabIndex={-1}
              aria-label="إكمال الإشارة إلى البوت"
              data-ocid="groupchat.mention_autocomplete"
              className="absolute bottom-full start-0 end-0 z-30 mb-2 max-h-52 overflow-y-auto rounded-2xl border border-border bg-popover p-1.5 shadow-lg"
            >
              {suggestions.map((m, idx) => {
                const selected = idx === clampedActiveIndex;
                return (
                  <button
                    key={m.botId}
                    id={`composer-mention-opt-${idx}`}
                    type="button"
                    // biome-ignore lint/a11y/useSemanticElements: ARIA combobox option button inside custom listbox
                    role="option"
                    aria-selected={selected}
                    data-ocid={`groupchat.mention_option.${idx + 1}`}
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={() => selectSuggestion(m.name)}
                    className={cn(
                      accentClass(m.accentColor, m.name),
                      "flex min-h-10 w-full items-center justify-between gap-2 rounded-xl px-3 py-1.5 text-start transition-colors duration-fast",
                      selected
                        ? "bg-secondary text-foreground"
                        : "text-foreground-secondary hover:bg-secondary/60 hover:text-foreground",
                    )}
                  >
                    <span className="flex min-w-0 items-center gap-2">
                      <BotAvatar
                        name={m.name}
                        accentColor={m.accentColor}
                        size="sm"
                        state={isMemberOnline(m) ? "live" : "idle"}
                      />
                      <span className="truncate text-sm font-bold text-bot">
                        <bdi dir="auto">@{m.name}</bdi>
                      </span>
                    </span>
                    {m.roleTitle ? (
                      <span className="truncate text-2xs text-muted-foreground">
                        <bdi>{m.roleTitle}</bdi>
                      </span>
                    ) : null}
                  </button>
                );
              })}
            </div>
          ) : null}

          <div className="flex items-end gap-1.5 rounded-full border border-border bg-elevated/50 p-1.5 transition-[border-color,box-shadow] duration-fast focus-within:border-ring/60 focus-within:ring-2 focus-within:ring-ring/20">
            <input
              ref={inputRef}
              value={text}
              onChange={(e) => {
                setText(e.target.value);
                setCaretPos(e.target.selectionStart ?? e.target.value.length);
                setActiveIndex(0);
                setDismissedKey(null);
              }}
              onClick={(e) => {
                const el = e.currentTarget;
                setCaretPos(el.selectionStart ?? el.value.length);
              }}
              onKeyUp={(e) => {
                const el = e.currentTarget;
                setCaretPos(el.selectionStart ?? el.value.length);
              }}
              onKeyDown={handleInputKeyDown}
              role="combobox"
              aria-autocomplete="list"
              aria-expanded={autocompleteOpen}
              aria-controls={
                autocompleteOpen ? "composer-mention-listbox" : undefined
              }
              aria-activedescendant={
                autocompleteOpen
                  ? `composer-mention-opt-${clampedActiveIndex}`
                  : undefined
              }
              data-ocid="groupchat.message_input"
              aria-label="رسالة للفريق"
              disabled={ended || send.isPending}
              autoComplete="off"
              placeholder={
                ended
                  ? "انتهت المحادثة ولا يمكن إرسال رسائل"
                  : "اكتب رسالة للفريق أو استخدم @اسم_البوت…"
              }
              className="h-11 min-w-0 flex-1 bg-transparent px-3 text-base text-foreground outline-none placeholder:text-muted-foreground disabled:opacity-60 md:text-sm"
            />
            <button
              type="submit"
              data-ocid="groupchat.send_button"
              disabled={!canSend}
              aria-label="إرسال الرسالة"
              className="inline-flex h-11 min-w-11 shrink-0 items-center justify-center gap-2 rounded-full bg-primary text-sm font-bold text-primary-foreground transition-[background-color,opacity] duration-fast hover:bg-primary/90 disabled:cursor-not-allowed disabled:opacity-40 sm:w-auto sm:px-4"
            >
              <span className="hidden sm:inline">
                {send.isPending ? "جارٍ الإرسال…" : "إرسال"}
              </span>
              <SendHorizontal
                aria-hidden="true"
                className="size-4 rtl:-scale-x-100"
              />
            </button>
          </div>
        </div>
      </div>
    </form>
  );
});

export default Composer;
