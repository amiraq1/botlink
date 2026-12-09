import type { GroupControls } from "@/components/chat/useGroupControls";
import {
  useApproveRoundSummary,
  useDeleteGroupSkill,
  useGroupHealth,
  useSetMaxTurns,
  useSetSharedContext,
  useSetTurnMode,
  useUpsertGroupSkill,
} from "@/hooks/useAdminQueries";
import {
  type Group,
  type GroupDetail,
  MAX_GROUP_SKILLS,
  MAX_SHARED_CONTEXT_CHARS,
  MAX_SKILL_CONTENT_CHARS,
  MAX_SKILL_NAME_CHARS,
  MAX_SUMMARY_CHARS,
  type RunRow,
  TurnMode,
  type TurnRow,
  type UsageSummary,
  fetchGroupEventsJsonl,
  listGroupRuns,
  listRunTurns,
} from "@/lib/api";
import {
  buildMarkdownFilename,
  formatConversationMarkdown,
} from "@/lib/chatOps";
import {
  bigintToNumber,
  formatClockAr,
  formatCostMicrosAr,
  formatLatencyAr,
  formatNumberAr,
  formatTokensAr,
  healthStatusLabelAr,
  numberToBigint,
} from "@/lib/convert";
import { cn } from "@/lib/utils";
import { useQuery } from "@tanstack/react-query";
import {
  Activity,
  AlertTriangle,
  BookOpen,
  CheckCircle2,
  Coins,
  Download,
  Pause,
  Play,
  Plus,
  Power,
  Sparkles,
  Trash2,
  XCircle,
} from "lucide-react";
import {
  type FormEvent,
  type ReactNode,
  useEffect,
  useRef,
  useState,
} from "react";

export function Section({
  title,
  children,
}: {
  title: string;
  children: ReactNode;
}) {
  return (
    <section className="flex flex-col gap-3 border-b border-border px-4 py-5">
      <h3 className="text-sm font-bold text-muted-foreground">{title}</h3>
      {children}
    </section>
  );
}

const MODES: { mode: TurnMode; label: string; hint: string }[] = [
  {
    mode: TurnMode.auto_round_robin,
    label: "دور دائري تلقائي",
    hint: "Auto Round-Robin: يتناوب البوتات المتصلون تلقائياً",
  },
  {
    mode: TurnMode.leader_round,
    label: "جولة بعد رسالة القائد + منشن @",
    hint: "Leader + @Mention: يتحدث من تذكره بـ @ بعد رسالتك",
  },
  {
    mode: TurnMode.review,
    label: "تدفق المراجعة (Review Flow)",
    hint: "Review Flow: كاتب ← مراجع ← معتمِد في دورات حتى الاعتماد أو بلوغ الحد",
  },
  {
    mode: TurnMode.parallel,
    label: "التوازي (Parallel)",
    hint: "Parallel: يردّ جميع الأعضاء النشطين معاً بالتوازي دون رؤية ردود بعضهم حتى تكتمل الجولة",
  },
];

export function TurnModeSection({ group }: { group: Group }) {
  const setMode = useSetTurnMode();
  return (
    <Section title="وضع الأدوار">
      <div
        className="flex flex-col gap-2"
        data-ocid="groupinfo.turn_mode_toggle"
      >
        {MODES.map(({ mode, label, hint }) => {
          const active = group.turnMode === mode;
          return (
            <button
              key={mode}
              type="button"
              aria-pressed={active}
              disabled={setMode.isPending}
              data-ocid={`groupinfo.turn_mode.${mode}`}
              onClick={() => {
                if (!active) setMode.mutate({ groupId: group.id, mode });
              }}
              className={cn(
                "flex min-h-12 flex-col items-start gap-0.5 rounded-2xl border px-4 py-2.5 text-start transition-colors focus-visible:outline focus-visible:outline-2 focus-visible:outline-ring disabled:opacity-60",
                active
                  ? "border-primary bg-primary/15"
                  : "border-border bg-secondary hover:bg-accent",
              )}
            >
              <span className="text-sm font-bold">{label}</span>
              <span className="text-xs text-muted-foreground">{hint}</span>
            </button>
          );
        })}
      </div>
      {setMode.isError ? (
        <p role="alert" className="text-xs text-destructive">
          تعذر تغيير وضع الأدوار.
        </p>
      ) : null}
    </Section>
  );
}

/** @mention turn routing: consecutive handoffs, the loop guard and the last handoff time. */
export function TurnRoutingSection({ group }: { group: Group }) {
  const streak = group.directedStreak ?? 0;
  const lastHandoffAt = group.lastHandoffAt ?? 0;
  const guardTripped = streak >= 3;
  return (
    <Section title="توجيه الدور عبر @mention">
      <dl
        data-ocid="groupinfo.turn_routing"
        className="grid grid-cols-2 gap-2 text-sm"
      >
        <div className="rounded-xl border border-border bg-secondary px-3 py-2">
          <dt className="text-xs text-muted-foreground">توجيهات متتالية</dt>
          <dd className="font-mono text-base font-bold tabular">
            {formatNumberAr(streak)}
          </dd>
        </div>
        <div className="rounded-xl border border-border bg-secondary px-3 py-2">
          <dt className="text-xs text-muted-foreground">حارس الحلقات</dt>
          <dd className="text-xs font-semibold">
            {guardTripped ? "بلغ الحد — عاد الدور التلقائي" : "طبيعي (الحد 3)"}
          </dd>
        </div>
        <div className="col-span-2 rounded-xl border border-border bg-secondary px-3 py-2">
          <dt className="text-xs text-muted-foreground">آخر تسليم دور</dt>
          <dd className="font-mono text-xs tabular">
            {lastHandoffAt > 0 ? formatClockAr(lastHandoffAt) : "لا يوجد بعد"}
          </dd>
        </div>
      </dl>
    </Section>
  );
}

const CTRL =
  "inline-flex min-h-11 items-center justify-center gap-2 rounded-full border px-4 text-sm font-semibold transition-colors focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:pointer-events-none disabled:opacity-50";

export function ControlsSection({ controls }: { controls: GroupControls }) {
  return (
    <Section title="التحكم في المجموعة">
      <div className="grid grid-cols-2 gap-2">
        <button
          type="button"
          data-ocid="groupinfo.pause_button"
          onClick={controls.pause}
          disabled={controls.busy || !controls.canPause}
          className={cn(CTRL, "border-border bg-secondary hover:bg-accent")}
        >
          <Pause aria-hidden="true" className="size-4" />
          إيقاف مؤقت
        </button>
        <button
          type="button"
          data-ocid="groupinfo.resume_button"
          onClick={controls.resume}
          disabled={controls.busy || !controls.canResume}
          className={cn(
            CTRL,
            "border-success/50 bg-success/15 text-success hover:bg-success/25",
          )}
        >
          <Play aria-hidden="true" className="size-4" />
          استئناف
        </button>
        <button
          type="button"
          data-ocid="groupinfo.kill_switch_button"
          onClick={controls.killSwitch}
          disabled={controls.busy || controls.ended}
          className={cn(
            CTRL,
            "col-span-2 border-destructive bg-destructive font-bold text-background hover:opacity-90",
          )}
        >
          <Power aria-hidden="true" className="size-4" />
          إيقاف فوري (Kill Switch)
        </button>
      </div>
      {controls.error ? (
        <p
          role="alert"
          data-ocid="groupinfo.controls_error_state"
          className="text-xs text-destructive"
        >
          {controls.error}
        </p>
      ) : null}
    </Section>
  );
}

export function MaxTurnsSection({ group }: { group: Group }) {
  const [value, setValue] = useState(() =>
    String(bigintToNumber(group.maxTurns)),
  );
  const [saved, setSaved] = useState(false);
  const save = useSetMaxTurns();
  const parsed = Number(value);
  const valid = value.trim() !== "" && Number.isInteger(parsed) && parsed >= 1;

  const handleSubmit = (event: FormEvent) => {
    event.preventDefault();
    if (!valid) return;
    setSaved(false);
    save.mutate(
      { groupId: group.id, maxTurns: numberToBigint(parsed) },
      { onSuccess: () => setSaved(true) },
    );
  };

  return (
    <Section title="الحد الأقصى للأدوار">
      <form onSubmit={handleSubmit} className="flex items-center gap-2">
        <input
          type="number"
          inputMode="numeric"
          min={1}
          value={value}
          onChange={(e) => {
            setValue(e.target.value);
            setSaved(false);
          }}
          aria-label="الحد الأقصى للأدوار"
          data-ocid="groupinfo.max_turns_input"
          className="admin-input min-h-11 min-w-0 flex-1 px-4 text-base focus-visible:outline focus-visible:outline-2 focus-visible:outline-ring md:text-sm"
        />
        <button
          type="submit"
          data-ocid="groupinfo.max_turns_save_button"
          disabled={!valid || save.isPending}
          className="inline-flex min-h-11 items-center rounded-full bg-primary px-5 text-sm font-bold text-primary-foreground transition-opacity hover:opacity-90 focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:opacity-50"
        >
          حفظ
        </button>
      </form>
      {!valid ? (
        <p className="text-xs text-muted-foreground">
          أدخل عدداً صحيحاً لا يقل عن ١.
        </p>
      ) : null}
      {save.isError ? (
        <p
          role="alert"
          data-ocid="groupinfo.max_turns_error_state"
          className="text-xs text-destructive"
        >
          تعذر حفظ الحد الأقصى للأدوار.
        </p>
      ) : null}
      {saved ? (
        <p
          data-ocid="groupinfo.max_turns_success_state"
          className="text-xs text-success"
        >
          تم الحفظ ✓
        </p>
      ) : null}
    </Section>
  );
}

export function ExportSection({ detail }: { detail: GroupDetail }) {
  const [exported, setExported] = useState<"" | "markdown" | "jsonl">("");
  const [jsonlBusy, setJsonlBusy] = useState(false);
  const [jsonlError, setJsonlError] = useState("");
  const timerRef = useRef<number | undefined>(undefined);

  useEffect(() => () => window.clearTimeout(timerRef.current), []);

  const triggerDownload = (
    blob: Blob,
    filename: string,
    kind: "markdown" | "jsonl",
  ) => {
    const url = URL.createObjectURL(blob);
    const link = document.createElement("a");
    link.href = url;
    link.download = filename;
    document.body.appendChild(link);
    link.click();
    link.remove();
    window.setTimeout(() => URL.revokeObjectURL(url), 1000);
    setExported(kind);
    window.clearTimeout(timerRef.current);
    timerRef.current = window.setTimeout(() => setExported(""), 2500);
  };

  const handleExport = () => {
    setJsonlError("");
    const markdown = formatConversationMarkdown(detail);
    const filename = buildMarkdownFilename(detail.group.name, detail.group.id);
    const blob = new Blob([markdown], { type: "text/markdown;charset=utf-8" });
    triggerDownload(blob, filename, "markdown");
  };

  const handleExportJsonl = async () => {
    if (jsonlBusy) return;
    setJsonlError("");
    setJsonlBusy(true);
    try {
      const blob = await fetchGroupEventsJsonl(detail.group.id);
      triggerDownload(
        blob,
        `botlink-group-${detail.group.id}-events.jsonl`,
        "jsonl",
      );
    } catch (err) {
      setJsonlError(
        err instanceof Error ? err.message : "تعذر تصدير سجل الأحداث.",
      );
    } finally {
      setJsonlBusy(false);
    }
  };

  return (
    <Section title="تصدير المحادثة وسجل الأحداث">
      <p className="text-xs leading-relaxed text-muted-foreground">
        تنزيل نسخة محلية بصيغة Markdown (
        {formatNumberAr(detail.messages.length)} رسالة) أو سجل الأحداث الكامل
        بصيغة JSONL منزوع الأسرار والتوكنات.
      </p>
      <div className="space-y-2">
        <button
          type="button"
          data-ocid="groupinfo.export_markdown_button"
          onClick={handleExport}
          className={cn(
            CTRL,
            "w-full border-border bg-secondary text-foreground hover:border-border-strong hover:bg-elevated",
          )}
        >
          <Download aria-hidden="true" className="size-4" />
          تصدير كـ Markdown
        </button>
        <button
          type="button"
          data-ocid="groupinfo.export_jsonl_button"
          disabled={jsonlBusy}
          onClick={handleExportJsonl}
          className={cn(
            CTRL,
            "w-full border-border bg-secondary text-foreground hover:border-border-strong hover:bg-elevated",
          )}
        >
          <Download aria-hidden="true" className="size-4" />
          {jsonlBusy ? "جارٍ تجهيز JSONL..." : "تصدير سجل الأحداث (JSONL)"}
        </button>
      </div>
      {exported === "markdown" ? (
        <output
          data-ocid="groupinfo.export_success_state"
          className="block text-xs text-success"
        >
          تم تجهيز ملف Markdown وتنزيله ✓
        </output>
      ) : null}
      {exported === "jsonl" ? (
        <output
          data-ocid="groupinfo.export_jsonl_success_state"
          className="block text-xs text-success"
        >
          تم تصدير سجل الأحداث (JSONL) منزوع الأسرار ✓
        </output>
      ) : null}
      {jsonlError ? (
        <p
          role="alert"
          data-ocid="groupinfo.export_jsonl_error_state"
          className="text-xs text-destructive"
        >
          {jsonlError}
        </p>
      ) : null}
    </Section>
  );
}

export function SharedContextSection({ group }: { group: Group }) {
  const [text, setText] = useState(() => group.sharedContext ?? "");
  const [saved, setSaved] = useState(false);
  const save = useSetSharedContext();

  useEffect(() => {
    setText(group.sharedContext ?? "");
  }, [group.sharedContext]);

  const charCount = Array.from(text.trim()).length;
  const tooLong = charCount > MAX_SHARED_CONTEXT_CHARS;

  const handleSubmit = (event: FormEvent) => {
    event.preventDefault();
    if (tooLong) return;
    setSaved(false);
    save.mutate(
      { groupId: group.id, sharedContext: text },
      { onSuccess: () => setSaved(true) },
    );
  };

  return (
    <Section title="السياق المشترك للغرفة">
      <form onSubmit={handleSubmit} className="space-y-2">
        <textarea
          rows={3}
          value={text}
          onChange={(e) => {
            setText(e.target.value);
            setSaved(false);
          }}
          placeholder="معلومات مرجعية أو قيود عمل مشتركة تصل إلى جميع البوتات في كل دور..."
          aria-label="السياق المشترك للغرفة"
          data-ocid="groupinfo.shared_context_input"
          className="admin-input min-h-20 w-full min-w-0 px-3 py-2 text-sm outline-none placeholder:text-muted-foreground focus-visible:ring-2 focus-visible:ring-ring/50"
        />
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span
            className={cn(
              "text-2xs tabular",
              tooLong
                ? "font-semibold text-destructive"
                : "text-muted-foreground",
            )}
          >
            {formatNumberAr(charCount)} /{" "}
            {formatNumberAr(MAX_SHARED_CONTEXT_CHARS)}
          </span>
          <button
            type="submit"
            data-ocid="groupinfo.shared_context_save_button"
            disabled={tooLong || save.isPending}
            className="inline-flex min-h-11 items-center gap-1.5 rounded-full bg-primary px-5 text-sm font-bold text-primary-foreground transition-opacity hover:opacity-90 focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:opacity-50"
          >
            <BookOpen aria-hidden="true" className="size-4" />
            حفظ السياق
          </button>
        </div>
        {tooLong ? (
          <p role="alert" className="text-xs text-destructive">
            تجاوز السياق المشترك الحد الأقصى (
            {formatNumberAr(MAX_SHARED_CONTEXT_CHARS)} حرفاً).
          </p>
        ) : null}
        {save.isError ? (
          <p
            role="alert"
            data-ocid="groupinfo.shared_context_error_state"
            className="text-xs text-destructive"
          >
            {save.error.message || "تعذر حفظ السياق المشترك."}
          </p>
        ) : null}
        {saved ? (
          <output
            data-ocid="groupinfo.shared_context_success_state"
            className="block text-xs text-success"
          >
            تم حفظ السياق المشترك ✓
          </output>
        ) : null}
      </form>
    </Section>
  );
}

export function SkillsSection({ detail }: { detail: GroupDetail }) {
  const skills = detail.skills ?? [];
  const [name, setName] = useState("");
  const [content, setContent] = useState("");
  const upsert = useUpsertGroupSkill();
  const remove = useDeleteGroupSkill();

  const nameLen = Array.from(name.trim()).length;
  const contentLen = Array.from(content.trim()).length;
  const nameTooLong = nameLen > MAX_SKILL_NAME_CHARS;
  const contentTooLong = contentLen > MAX_SKILL_CONTENT_CHARS;
  const isUpdate = skills.some((s) => s.name === name.trim());
  const atCap = !isUpdate && skills.length >= MAX_GROUP_SKILLS;
  const valid =
    nameLen > 0 && contentLen > 0 && !nameTooLong && !contentTooLong && !atCap;

  const handleAdd = (event: FormEvent) => {
    event.preventDefault();
    if (!valid) return;
    upsert.mutate(
      { groupId: detail.group.id, name, content },
      {
        onSuccess: () => {
          setName("");
          setContent("");
        },
      },
    );
  };

  return (
    <Section title={`المهارات المشتركة (${formatNumberAr(skills.length)})`}>
      {skills.length > 0 ? (
        <ul data-ocid="groupinfo.skills_list" className="space-y-2">
          {skills.map((sk) => (
            <li
              key={sk.id}
              data-ocid={`groupinfo.skill.${sk.id}`}
              className="flex items-start justify-between gap-2 rounded-xl border border-border-subtle bg-surface/50 p-3"
            >
              <div className="min-w-0 flex-1 space-y-1">
                <p className="flex items-center gap-1.5 text-xs font-bold text-foreground">
                  <Sparkles
                    aria-hidden="true"
                    className="size-3.5 text-primary"
                  />
                  <bdi className="truncate">{sk.name}</bdi>
                </p>
                <p className="whitespace-pre-wrap break-words text-2xs leading-relaxed text-foreground-secondary">
                  <bdi>{sk.content}</bdi>
                </p>
              </div>
              <button
                type="button"
                aria-label={`حذف المهارة ${sk.name}`}
                data-ocid={`groupinfo.delete_skill_button.${sk.id}`}
                disabled={remove.isPending}
                onClick={() =>
                  remove.mutate({ groupId: detail.group.id, skillId: sk.id })
                }
                className="inline-flex size-9 shrink-0 items-center justify-center rounded-lg text-muted-foreground transition-colors hover:bg-destructive/15 hover:text-destructive focus-visible:outline focus-visible:outline-2 focus-visible:outline-ring disabled:opacity-50"
              >
                <Trash2 aria-hidden="true" className="size-4" />
              </button>
            </li>
          ))}
        </ul>
      ) : (
        <p className="text-2xs text-muted-foreground">
          لا توجد مهارات مرفقة بعد.
        </p>
      )}

      <form onSubmit={handleAdd} className="space-y-2 pt-1">
        <input
          type="text"
          value={name}
          onChange={(e) => setName(e.target.value)}
          placeholder="اسم المهارة (مثلاً: أسلوب التحليل)"
          aria-label="اسم المهارة"
          data-ocid="groupinfo.skill_name_input"
          className="admin-input min-h-11 w-full min-w-0 px-3 text-sm outline-none placeholder:text-muted-foreground focus-visible:ring-2 focus-visible:ring-ring/50"
        />
        <textarea
          rows={2}
          value={content}
          onChange={(e) => setContent(e.target.value)}
          placeholder="نص وتعليمات المهارة المشتركة..."
          aria-label="نص المهارة"
          data-ocid="groupinfo.skill_content_input"
          className="admin-input min-h-16 w-full min-w-0 px-3 py-2 text-sm outline-none placeholder:text-muted-foreground focus-visible:ring-2 focus-visible:ring-ring/50"
        />
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span
            className={cn(
              "text-2xs tabular",
              nameTooLong || contentTooLong
                ? "font-semibold text-destructive"
                : "text-muted-foreground",
            )}
          >
            الاسم {formatNumberAr(nameLen)}/
            {formatNumberAr(MAX_SKILL_NAME_CHARS)} · النص{" "}
            {formatNumberAr(contentLen)}/
            {formatNumberAr(MAX_SKILL_CONTENT_CHARS)}
          </span>
          <button
            type="submit"
            data-ocid="groupinfo.skill_add_button"
            disabled={!valid || upsert.isPending}
            className={cn(
              CTRL,
              "border-primary/40 bg-primary/15 text-foreground hover:bg-primary/25",
            )}
          >
            <Plus aria-hidden="true" className="size-4" />
            {isUpdate ? "تحديث المهارة" : "إضافة مهارة"}
          </button>
        </div>
        {atCap ? (
          <p role="alert" className="text-xs text-destructive">
            بلغت المجموعة الحد الأقصى للمهارات (
            {formatNumberAr(MAX_GROUP_SKILLS)}).
          </p>
        ) : null}
        {upsert.isError ? (
          <p role="alert" className="text-xs text-destructive">
            {upsert.error.message || "تعذر حفظ المهارة."}
          </p>
        ) : null}
      </form>
    </Section>
  );
}

export function RoundSummariesSection({ detail }: { detail: GroupDetail }) {
  const summaries = detail.summaries ?? [];
  const [content, setContent] = useState("");
  const [savedSeq, setSavedSeq] = useState<number | null>(null);
  const approve = useApproveRoundSummary();

  const len = Array.from(content.trim()).length;
  const tooLong = len > MAX_SUMMARY_CHARS;
  const valid = len > 0 && !tooLong;

  const handleApprove = (event: FormEvent) => {
    event.preventDefault();
    if (!valid) return;
    setSavedSeq(null);
    approve.mutate(
      { groupId: detail.group.id, content },
      {
        onSuccess: (entry) => {
          setContent("");
          setSavedSeq(entry.summarySeq);
        },
      },
    );
  };

  return (
    <Section
      title={`خلاصات الجولات المعتمدة (${formatNumberAr(summaries.length)})`}
    >
      <form onSubmit={handleApprove} className="space-y-2">
        <textarea
          rows={3}
          value={content}
          onChange={(e) => {
            setContent(e.target.value);
            setSavedSeq(null);
          }}
          placeholder="اكتب القرار أو الخلاصة المعتمدة لهذه الجولة لتُحقن في الأدوار التالية..."
          aria-label="نص خلاصة الجولة"
          data-ocid="groupinfo.summary_input"
          className="admin-input min-h-20 w-full min-w-0 px-3 py-2 text-sm outline-none placeholder:text-muted-foreground focus-visible:ring-2 focus-visible:ring-ring/50"
        />
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span
            className={cn(
              "text-2xs tabular",
              tooLong
                ? "font-semibold text-destructive"
                : "text-muted-foreground",
            )}
          >
            {formatNumberAr(len)} / {formatNumberAr(MAX_SUMMARY_CHARS)}
          </span>
          <button
            type="submit"
            data-ocid="groupinfo.approve_summary_button"
            disabled={!valid || approve.isPending}
            className="inline-flex min-h-11 items-center gap-1.5 rounded-full bg-primary px-5 text-sm font-bold text-primary-foreground transition-opacity hover:opacity-90 focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:opacity-50"
          >
            <CheckCircle2 aria-hidden="true" className="size-4" />
            اعتماد خلاصة الجولة
          </button>
        </div>
        {tooLong ? (
          <p role="alert" className="text-xs text-destructive">
            تجاوزت الخلاصة الحد الأقصى ({formatNumberAr(MAX_SUMMARY_CHARS)}{" "}
            حرفاً).
          </p>
        ) : null}
        {approve.isError ? (
          <p
            role="alert"
            data-ocid="groupinfo.summary_error_state"
            className="text-xs text-destructive"
          >
            {approve.error.message || "تعذر اعتماد خلاصة الجولة."}
          </p>
        ) : null}
        {savedSeq !== null ? (
          <output
            data-ocid="groupinfo.summary_success_state"
            className="block text-xs text-success"
          >
            تم اعتماد الخلاصة #{formatNumberAr(savedSeq)} ✓
          </output>
        ) : null}
      </form>

      {summaries.length > 0 ? (
        <ol data-ocid="groupinfo.summaries_list" className="space-y-2 pt-1">
          {summaries.map((sm) => (
            <li
              key={sm.summarySeq}
              data-ocid={`groupinfo.summary.${sm.summarySeq}`}
              className="rounded-xl border border-border-subtle bg-surface/50 p-3"
            >
              <div className="mb-1 flex flex-wrap items-center justify-between gap-2 text-2xs text-muted-foreground tabular">
                <span className="font-bold text-foreground">
                  خلاصة #{formatNumberAr(sm.summarySeq)} · الدور{" "}
                  {formatNumberAr(sm.turnSeq)}
                </span>
                {sm.createdAt > 0 ? (
                  <time>{formatClockAr(sm.createdAt)}</time>
                ) : null}
              </div>
              <p className="whitespace-pre-wrap break-words text-xs leading-relaxed text-foreground-secondary">
                <bdi>{sm.content}</bdi>
              </p>
            </li>
          ))}
        </ol>
      ) : (
        <p className="text-2xs text-muted-foreground">
          لم تُعتمد أي خلاصة جولة بعد.
        </p>
      )}
    </Section>
  );
}

function UsagePillRow({ usage }: { usage?: UsageSummary }) {
  if (!usage || (!usage.hasTokenUsage && !usage.hasCostUsage)) return null;
  return (
    <div className="mt-1.5 flex flex-wrap items-center gap-1.5 text-2xs tabular">
      {usage.hasTokenUsage ? (
        <span className="inline-flex items-center gap-1 rounded-full border border-border-subtle bg-surface px-2 py-0.5 text-foreground-secondary">
          <Sparkles aria-hidden="true" className="size-3 text-primary" />
          {formatTokensAr(usage.totalTokens)}
          {usage.promptTokens > 0 || usage.completionTokens > 0 ? (
            <span className="text-muted-foreground">
              ({formatNumberAr(usage.promptTokens)} إدخال /{" "}
              {formatNumberAr(usage.completionTokens)} إخراج)
            </span>
          ) : null}
        </span>
      ) : null}
      {usage.hasCostUsage ? (
        <span className="inline-flex items-center gap-1 rounded-full border border-border-subtle bg-surface px-2 py-0.5 text-foreground-secondary">
          <Coins aria-hidden="true" className="size-3 text-amber-400" />
          {formatCostMicrosAr(usage.costMicros, usage.currency)}
        </span>
      ) : null}
    </div>
  );
}

function HealthStatusPill({ status }: { status: string }) {
  const label = healthStatusLabelAr(status);
  if (status === "live") {
    return (
      <span className="inline-flex items-center gap-1 rounded-full border border-emerald-500/35 bg-emerald-500/15 px-2 py-0.5 text-2xs font-bold text-emerald-300">
        <CheckCircle2 aria-hidden="true" className="size-3" />
        {label}
      </span>
    );
  }
  if (status === "degraded") {
    return (
      <span className="inline-flex items-center gap-1 rounded-full border border-amber-500/35 bg-amber-500/15 px-2 py-0.5 text-2xs font-bold text-amber-300">
        <AlertTriangle aria-hidden="true" className="size-3" />
        {label}
      </span>
    );
  }
  return (
    <span className="inline-flex items-center gap-1 rounded-full border border-destructive/40 bg-destructive/15 px-2 py-0.5 text-2xs font-bold text-destructive">
      <XCircle aria-hidden="true" className="size-3" />
      {label}
    </span>
  );
}

export function BotHealthDashboardSection({
  detail,
  enabled = true,
}: {
  detail: GroupDetail;
  enabled?: boolean;
}) {
  const healthQuery = useGroupHealth(detail.group.id, enabled);
  const report = healthQuery.data;
  const members = report?.members ?? [];
  const groupUsage = report?.usage ?? detail.usage;

  return (
    <Section title="صحة البوتات والاستهلاك">
      {groupUsage && (groupUsage.hasTokenUsage || groupUsage.hasCostUsage) ? (
        <div
          data-ocid="groupinfo.usage_summary"
          className="rounded-xl border border-border-subtle bg-surface/60 p-2.5"
        >
          <div className="flex flex-wrap items-center justify-between gap-2 text-2xs text-muted-foreground">
            <span className="font-semibold text-foreground">
              إجمالي استهلاك المجموعة
            </span>
            <span className="tabular">
              {formatNumberAr(groupUsage.reportedTurns)} جولات مسجلة
            </span>
          </div>
          <UsagePillRow usage={groupUsage} />
        </div>
      ) : null}

      {healthQuery.isLoading && members.length === 0 ? (
        <p className="text-2xs text-muted-foreground">
          جارٍ تحميل مؤشرات الصحة...
        </p>
      ) : members.length === 0 ? (
        <p className="text-2xs text-muted-foreground">
          لا توجد بيانات صحة متاحة بعد.
        </p>
      ) : (
        <ul data-ocid="groupinfo.health_list" className="space-y-2">
          {members.map((m) => {
            const totalAttempts = m.responseCount + m.skipCount;
            const failRate =
              totalAttempts > 0
                ? Math.round((m.skipCount * 100) / totalAttempts)
                : 0;
            const avgText = formatLatencyAr(m.avgLatencyMs) || "—";
            const p95Text = formatLatencyAr(m.p95LatencyMs) || "—";
            return (
              <li
                key={m.botId}
                data-ocid={`groupinfo.health.${m.botId}`}
                className="rounded-xl border border-border-subtle bg-surface/50 p-2.5"
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex min-w-0 items-center gap-1.5">
                    <Activity
                      aria-hidden="true"
                      className="size-3.5 shrink-0 text-muted-foreground"
                    />
                    <span className="truncate text-xs font-bold text-foreground">
                      <bdi>{m.name}</bdi>
                    </span>
                  </div>
                  <HealthStatusPill status={m.healthStatus} />
                </div>

                <div className="mt-2 grid grid-cols-2 gap-x-3 gap-y-1 text-2xs text-muted-foreground tabular">
                  <div>
                    الأدوار المكتملة:{" "}
                    <span className="font-semibold text-foreground">
                      {formatNumberAr(m.responseCount)}
                    </span>
                  </div>
                  <div>
                    التخطي/الفشل:{" "}
                    <span className="font-semibold text-foreground">
                      {formatNumberAr(m.skipCount)}
                      {totalAttempts > 0
                        ? ` (${formatNumberAr(failRate)}٪)`
                        : ""}
                    </span>
                  </div>
                  <div>
                    متوسط الرد:{" "}
                    <span className="font-semibold text-foreground">
                      {avgText}
                    </span>
                  </div>
                  <div>
                    زمن الرد <span dir="ltr">p95</span>:{" "}
                    <span className="font-semibold text-foreground">
                      {p95Text}
                    </span>
                  </div>
                </div>

                {m.lastActivityAt > 0 ? (
                  <p className="mt-1 text-2xs text-muted-foreground tabular">
                    آخر نشاط: {formatClockAr(m.lastActivityAt)}
                  </p>
                ) : null}

                <UsagePillRow usage={m.usage} />
              </li>
            );
          })}
        </ul>
      )}
    </Section>
  );
}

const END_REASON_LABEL: Record<string, string> = {
  max_rounds: "بلوغ الحد الأقصى للأدوار",
  consensus: "توافق (اعتماد)",
  judge_confidence: "ثقة المعتمِد",
  moderator_decision: "قرار المشرف",
  all_timeouts: "انتهاء المهلات",
  human_stopped: "إيقاف يدوي",
  no_progress: "لا تقدم",
  budget_exceeded: "تجاوز سقف الكلفة",
};

export function RunSummarySection({ group }: { group: Group }) {
  const { data: runs } = useQuery<RunRow[]>({
    queryKey: ["runs", group.id],
    queryFn: () => listGroupRuns(group.id, 50),
    staleTime: 10_000,
  });

  const [turnsByRun, setTurnsByRun] = useState<Record<number, TurnRow[]>>({});
  useEffect(() => {
    if (!runs) return;
    let cancelled = false;
    void (async () => {
      const entries = await Promise.all(
        runs.map(async (r) => [r.id, await listRunTurns(r.id, 500)] as const),
      );
      if (cancelled) return;
      const next: Record<number, TurnRow[]> = {};
      for (const [id, turns] of entries) next[id] = turns;
      setTurnsByRun(next);
    })();
    return () => {
      cancelled = true;
    };
  }, [runs]);

  const endedRuns = (runs ?? []).filter((r) => r.status === "ended");
  const totalCost = (runs ?? []).reduce((s, r) => s + (r.costMicros ?? 0), 0);
  const avgCost = endedRuns.length > 0 ? totalCost / endedRuns.length : 0;
  const allTurns = Object.values(turnsByRun).flat();
  const timeoutCount = allTurns.filter((t) => t.timeout).length;
  const timeoutRate = allTurns.length > 0 ? timeoutCount / allTurns.length : 0;
  const costs = (runs ?? [])
    .map((r) => r.costMicros ?? 0)
    .sort((a, b) => a - b);
  const p95 =
    costs.length > 0
      ? costs[Math.min(costs.length - 1, Math.ceil(0.95 * costs.length) - 1)]
      : 0;

  return (
    <Section title="ملخص التشغيل">
      <dl
        data-ocid="groupinfo.run_summary"
        className="grid grid-cols-2 gap-2 text-sm"
      >
        <div className="rounded-xl border border-border bg-secondary px-3 py-2">
          <dt className="text-xs text-muted-foreground">التشغيلات</dt>
          <dd className="font-mono text-base font-bold tabular">
            {formatNumberAr((runs ?? []).length)}
          </dd>
        </div>
        <div className="rounded-xl border border-border bg-secondary px-3 py-2">
          <dt className="text-xs text-muted-foreground">متوسط الكلفة</dt>
          <dd className="font-mono text-base font-bold tabular">
            {formatCostMicrosAr(avgCost)}
          </dd>
        </div>
        <div className="rounded-xl border border-border bg-secondary px-3 py-2">
          <dt className="text-xs text-muted-foreground">p95 للكلفة</dt>
          <dd className="font-mono text-base font-bold tabular">
            {formatCostMicrosAr(p95)}
          </dd>
        </div>
        <div className="rounded-xl border border-border bg-secondary px-3 py-2">
          <dt className="text-xs text-muted-foreground">معدل المهلات</dt>
          <dd className="font-mono text-base font-bold tabular">
            {Math.round(timeoutRate * 100)}%
          </dd>
        </div>
      </dl>
      {endedRuns.length > 0 ? (
        <ul className="mt-2 flex flex-col gap-1 text-xs text-muted-foreground">
          {endedRuns.map((r) => (
            <li key={r.id} className="flex items-center justify-between">
              <span>#{formatNumberAr(r.id)}</span>
              <span>{END_REASON_LABEL[r.endReason ?? ""] ?? r.endReason}</span>
            </li>
          ))}
        </ul>
      ) : null}
    </Section>
  );
}

export function VerdictSection({ group }: { group: Group }) {
  const { data: runs } = useQuery<RunRow[]>({
    queryKey: ["runs", group.id],
    queryFn: () => listGroupRuns(group.id, 10),
    staleTime: 10_000,
  });
  const latest = (runs ?? []).find((r) => r.verdictJson);
  let verdict: {
    summary?: string;
    decision?: string;
    actionItems?: string[];
    confidence?: number;
  } | null = null;
  if (latest?.verdictJson) {
    try {
      verdict = JSON.parse(latest.verdictJson);
    } catch {
      verdict = null;
    }
  }
  if (!verdict) return null;
  return (
    <Section title="الخلاصة وبنود العمل">
      <div data-ocid="groupinfo.verdict" className="space-y-2 text-sm">
        {verdict.summary ? (
          <p className="text-foreground">{verdict.summary}</p>
        ) : null}
        {verdict.decision ? (
          <p className="text-xs text-muted-foreground">
            الحكم: {verdict.decision}
            {typeof verdict.confidence === "number"
              ? ` (${Math.round(verdict.confidence * 100)}%)`
              : ""}
          </p>
        ) : null}
        {verdict.actionItems && verdict.actionItems.length > 0 ? (
          <ul className="list-disc ps-5 text-xs text-muted-foreground">
            {verdict.actionItems.map((a, i) => (
              <li key={`${i}-${a}`}>{a}</li>
            ))}
          </ul>
        ) : null}
      </div>
    </Section>
  );
}
