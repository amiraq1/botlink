import BotAvatar from "@/components/chat/BotAvatar";
import { useSendLeaderMessage } from "@/hooks/useAdminQueries";
import type { GroupDetail } from "@/lib/api";
import {
  applyMentionAutocomplete,
  filterMentionMembers,
  findMentionTrigger,
} from "@/lib/chatOps";
import { accentClass, isMemberOnline } from "@/lib/convert";
import { cn } from "@/lib/utils";
import {
  Camera,
  FileText,
  Image as ImageIcon,
  Mic,
  Paperclip,
  SendHorizontal,
  Smile,
  X,
} from "lucide-react";
import {
  type ChangeEvent,
  type FormEvent,
  type KeyboardEvent,
  forwardRef,
  useCallback,
  useEffect,
  useImperativeHandle,
  useMemo,
  useRef,
  useState,
} from "react";

export interface ComposerHandle {
  insertQuote: (snippet: string) => void;
}

interface PendingAttachment {
  id: string;
  name: string;
  size: number;
  kind: "image" | "file";
}

const BUILT_IN_EMOJIS: readonly string[] = [
  "👍",
  "❤️",
  "😂",
  "🎉",
  "🔥",
  "👏",
  "✨",
  "💡",
  "🚀",
  "⚡",
  "🤔",
  "👀",
  "✅",
  "📊",
  "📝",
  "🔍",
  "🤝",
  "🙏",
  "💯",
  "⭐",
  "🎯",
  "📌",
  "💬",
  "🤖",
];

function formatFileSize(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return "";
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${Math.max(1, Math.round(bytes / 1024))} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

const ICON_BTN =
  "flex size-8 shrink-0 items-center justify-center rounded-full text-muted-foreground transition-colors duration-fast hover:bg-secondary hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/60 disabled:pointer-events-none disabled:opacity-40 sm:size-10";

/**
 * Sticky Messenger-style composer: attachment preview chips (local Stage-1 preview only),
 * @ autocomplete listbox while typing @, built-in emoji popover, input, and 6 action controls.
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
  const [emojiOpen, setEmojiOpen] = useState(false);
  const [micNoticeOpen, setMicNoticeOpen] = useState(false);
  const [attachments, setAttachments] = useState<PendingAttachment[]>([]);
  const [error, setError] = useState<string | null>(null);

  const inputRef = useRef<HTMLInputElement>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);
  const cameraInputRef = useRef<HTMLInputElement>(null);
  const emojiWrapRef = useRef<HTMLDivElement>(null);
  const attachmentSeqRef = useRef(0);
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

  useEffect(() => {
    if (!emojiOpen) return;
    const handlePointer = (event: MouseEvent) => {
      if (
        emojiWrapRef.current &&
        !emojiWrapRef.current.contains(event.target as Node)
      ) {
        setEmojiOpen(false);
      }
    };
    const handleKey = (event: globalThis.KeyboardEvent) => {
      if (event.key === "Escape") setEmojiOpen(false);
    };
    document.addEventListener("mousedown", handlePointer);
    document.addEventListener("keydown", handleKey);
    return () => {
      document.removeEventListener("mousedown", handlePointer);
      document.removeEventListener("keydown", handleKey);
    };
  }, [emojiOpen]);

  const insertEmoji = (emoji: string) => {
    if (ended || send.isPending) return;
    const pos = Math.max(0, Math.min(caretPos, text.length));
    const nextText = `${text.slice(0, pos)}${emoji}${text.slice(pos)}`;
    setText(nextText);
    setEmojiOpen(false);
    focusInputAt(pos + emoji.length);
  };

  const handleFilesSelected = (
    event: ChangeEvent<HTMLInputElement>,
    kind: "image" | "file",
  ) => {
    const picked = Array.from(event.target.files ?? []);
    event.target.value = "";
    if (picked.length === 0) return;
    setError(null);
    setAttachments((prev) => [
      ...prev,
      ...picked.map((f) => {
        attachmentSeqRef.current += 1;
        return {
          id: `${kind}-${attachmentSeqRef.current}`,
          name: f.name,
          size: f.size,
          kind,
        };
      }),
    ]);
  };

  const removeAttachment = (id: string) => {
    setAttachments((prev) => prev.filter((item) => item.id !== id));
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
    if (ended || sendingRef.current || send.isPending) return;
    const captured = text.trim();
    if (!captured) {
      if (attachments.length > 0) {
        setError("إرسال الملفات غير متاح بعد — اكتب رسالة نصية للإرسال.");
      }
      return;
    }
    sendingRef.current = true;
    setError(null);
    setEmojiOpen(false);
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
      className="admin-composer sticky bottom-0 shrink-0 px-2.5 pt-2 md:px-6"
    >
      <div className="relative mx-auto flex w-full max-w-3xl flex-col gap-1.5">
        {attachments.length > 0 ? (
          <div
            data-ocid="groupchat.attachment_list"
            className="flex flex-col gap-1 rounded-2xl border border-border bg-elevated/60 px-3 py-2"
          >
            <div className="flex flex-wrap gap-1.5">
              {attachments.map((file, i) => (
                <span
                  key={file.id}
                  data-ocid={`groupchat.attachment_chip.${i + 1}`}
                  className="inline-flex max-w-full items-center gap-1.5 rounded-full border border-border bg-secondary px-2.5 py-1 text-xs text-foreground"
                >
                  {file.kind === "image" ? (
                    <ImageIcon
                      aria-hidden="true"
                      className="size-3.5 shrink-0 text-primary"
                    />
                  ) : (
                    <FileText
                      aria-hidden="true"
                      className="size-3.5 shrink-0 text-primary"
                    />
                  )}
                  <bdi
                    dir="auto"
                    className="max-w-[11rem] truncate font-medium"
                  >
                    {file.name}
                  </bdi>
                  {file.size > 0 ? (
                    <span
                      dir="ltr"
                      className="font-mono text-2xs text-muted-foreground"
                    >
                      {formatFileSize(file.size)}
                    </span>
                  ) : null}
                  <button
                    type="button"
                    aria-label={`إزالة ${file.name}`}
                    onClick={() => removeAttachment(file.id)}
                    className="flex size-5 items-center justify-center rounded-full text-muted-foreground hover:bg-background/60 hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/60"
                  >
                    <X aria-hidden="true" className="size-3" />
                  </button>
                </span>
              ))}
            </div>
            <p className="text-2xs text-muted-foreground">
              معاينة محلية فقط — إرسال الملفات غير متاح بعد في هذه المرحلة.
            </p>
          </div>
        ) : null}

        {micNoticeOpen ? (
          <output
            data-ocid="groupchat.mic_notice"
            className="flex items-center justify-between gap-2 rounded-full border border-border bg-elevated/75 px-3 py-1.5 text-xs text-foreground-secondary"
          >
            <span>
              التسجيل الصوتي غير متاح بعد — اكتب رسالتك كنص في هذه المرحلة.
            </span>
            <button
              type="button"
              aria-label="إغلاق تنبيه التسجيل الصوتي"
              onClick={() => setMicNoticeOpen(false)}
              className="flex size-6 shrink-0 items-center justify-center rounded-full text-muted-foreground hover:bg-secondary hover:text-foreground"
            >
              <X aria-hidden="true" className="size-3.5" />
            </button>
          </output>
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

        <div ref={emojiWrapRef} className="relative">
          {autocompleteOpen ? (
            <div
              id="composer-mention-listbox"
              // biome-ignore lint/a11y/useSemanticElements: ARIA combobox popup requires custom listbox for avatar options
              role="listbox"
              tabIndex={-1}
              aria-label="إكمال الإشارة إلى البوت"
              data-ocid="groupchat.mention_autocomplete"
              className="scrollbar-thin absolute bottom-full start-0 end-0 z-30 mb-2 max-h-52 overflow-y-auto rounded-2xl border border-border bg-popover p-1.5 shadow-lg"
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

          {emojiOpen ? (
            // biome-ignore lint/a11y/useSemanticElements: a non-modal popover anchored above the input; a native <dialog> would add UA positioning and focus behaviour that changes the layout.
            <div
              role="dialog"
              aria-label="لوحة الرموز التعبيرية"
              data-ocid="groupchat.emoji_picker"
              className="absolute bottom-full start-0 z-30 mb-2 w-72 max-w-full rounded-2xl border border-border bg-popover p-2 shadow-lg"
            >
              <div className="grid grid-cols-6 gap-1">
                {BUILT_IN_EMOJIS.map((emoji) => (
                  <button
                    key={emoji}
                    type="button"
                    onClick={() => insertEmoji(emoji)}
                    className="flex size-10 items-center justify-center rounded-xl text-lg transition-colors duration-fast hover:bg-secondary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/60"
                  >
                    {emoji}
                  </button>
                ))}
              </div>
            </div>
          ) : null}

          <input
            ref={fileInputRef}
            type="file"
            multiple
            className="hidden"
            tabIndex={-1}
            aria-hidden="true"
            onChange={(e) => handleFilesSelected(e, "file")}
          />
          <input
            ref={cameraInputRef}
            type="file"
            accept="image/*"
            capture="environment"
            className="hidden"
            tabIndex={-1}
            aria-hidden="true"
            onChange={(e) => handleFilesSelected(e, "image")}
          />

          <div className="flex items-center gap-0.5 rounded-full border border-border bg-elevated/60 px-1.5 py-1 transition-[border-color,box-shadow] duration-fast focus-within:border-ring focus-within:ring-2 focus-within:ring-ring/60 sm:gap-1 sm:px-2">
            <button
              type="button"
              data-ocid="groupchat.attach_button"
              disabled={ended || send.isPending}
              onClick={() => fileInputRef.current?.click()}
              aria-label="إرفاق ملف"
              className={ICON_BTN}
            >
              <Paperclip aria-hidden="true" className="size-4 sm:size-5" />
            </button>

            <button
              type="button"
              data-ocid="groupchat.camera_button"
              disabled={ended || send.isPending}
              onClick={() => cameraInputRef.current?.click()}
              aria-label="التقاط أو اختيار صورة"
              className={ICON_BTN}
            >
              <Camera aria-hidden="true" className="size-4 sm:size-5" />
            </button>

            <button
              type="button"
              data-ocid="groupchat.emoji_button"
              disabled={ended || send.isPending}
              aria-expanded={emojiOpen}
              onClick={() => setEmojiOpen((open) => !open)}
              aria-label="إدراج رمز تعبيري"
              className={cn(
                ICON_BTN,
                emojiOpen && "bg-secondary text-foreground",
              )}
            >
              <Smile aria-hidden="true" className="size-4 sm:size-5" />
            </button>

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
                ended ? "انتهت المحادثة ولا يمكن إرسال رسائل" : "اكتب رسالتك..."
              }
              className="h-10 min-w-0 flex-1 bg-transparent px-1.5 text-base text-foreground outline-none placeholder:text-muted-foreground disabled:opacity-60 sm:h-11 sm:px-2 md:text-sm"
            />

            <button
              type="submit"
              data-ocid="groupchat.send_button"
              disabled={!canSend}
              aria-label="إرسال الرسالة"
              className="bg-composer-send inline-flex size-9 shrink-0 items-center justify-center rounded-full shadow-xs transition-[background-color,opacity] duration-fast focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/60 disabled:cursor-not-allowed disabled:opacity-65 sm:size-11"
            >
              <SendHorizontal
                aria-hidden="true"
                className="size-4 rtl:-scale-x-100 sm:size-5"
              />
            </button>

            <button
              type="button"
              data-ocid="groupchat.mic_button"
              disabled={ended || send.isPending}
              aria-pressed={micNoticeOpen}
              onClick={() => setMicNoticeOpen((open) => !open)}
              aria-label="تسجيل صوتي"
              className={cn(
                ICON_BTN,
                micNoticeOpen && "bg-secondary text-foreground",
              )}
            >
              <Mic aria-hidden="true" className="size-4 sm:size-5" />
            </button>
          </div>
        </div>
      </div>
    </form>
  );
});

export default Composer;
