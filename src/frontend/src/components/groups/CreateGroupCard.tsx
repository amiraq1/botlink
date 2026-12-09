import { Button } from "@/components/ui/button";
import { useCreateGroup } from "@/hooks/useAdminQueries";
import { type GroupId, TurnMode } from "@/lib/api";
import {
  formatNumberAr,
  numberToBigint,
  turnModeHintAr,
  turnModeLabelAr,
} from "@/lib/convert";
import { cn } from "@/lib/utils";
import { Link, useNavigate } from "@tanstack/react-router";
import {
  AlertCircle,
  AtSign,
  CheckCircle2,
  GitPullRequest,
  Layers,
  Plus,
  Repeat,
  Users,
} from "lucide-react";
import { type FormEvent, useEffect, useId, useRef, useState } from "react";
import BotsBuilder from "./BotsBuilder";
import {
  DEFAULT_GROUP_DESCRIPTION,
  DEFAULT_GROUP_NAME,
  DEFAULT_MAX_TURNS,
  MAX_BOTS,
  MIN_BOTS,
  presetBots,
} from "./botDraft";

const fieldClass =
  "admin-input h-11 w-full min-w-0 px-4 text-sm outline-none placeholder:text-muted-foreground focus-visible:ring-2 focus-visible:ring-ring/50";

const TURN_MODES = [
  { mode: TurnMode.auto_round_robin, icon: Repeat },
  { mode: TurnMode.leader_round, icon: AtSign },
  { mode: TurnMode.review, icon: GitPullRequest },
  { mode: TurnMode.parallel, icon: Layers },
] as const;

const MAX_TURNS_UPPER = 1000;

function SectionHeading({
  step,
  title,
  hint,
}: {
  step: number;
  title: string;
  hint?: string;
}) {
  return (
    <div className="flex items-start gap-3">
      <span className="mt-0.5 flex size-6 shrink-0 items-center justify-center rounded-full border border-primary/30 bg-primary/15 font-mono text-2xs font-bold text-primary">
        {step}
      </span>
      <div className="min-w-0">
        <h3 className="font-display text-sm font-bold text-foreground">
          {title}
        </h3>
        {hint ? (
          <p className="mt-0.5 text-xs text-muted-foreground">{hint}</p>
        ) : null}
      </div>
    </div>
  );
}

export default function CreateGroupCard() {
  const uid = useId();
  const navigate = useNavigate();
  const createGroup = useCreateGroup();

  const [name, setName] = useState(DEFAULT_GROUP_NAME);
  const [description, setDescription] = useState(DEFAULT_GROUP_DESCRIPTION);
  const [topic, setTopic] = useState("");
  const [turnMode, setTurnMode] = useState<TurnMode>(TurnMode.auto_round_robin);
  const [maxTurns, setMaxTurns] = useState(String(DEFAULT_MAX_TURNS));
  const [budgetUsd, setBudgetUsd] = useState("");
  const [policyId, setPolicyId] = useState("");
  const [bots, setBots] = useState(presetBots);

  const [submitted, setSubmitted] = useState(false);
  const [touched, setTouched] = useState<{
    name?: boolean;
    maxTurns?: boolean;
    botNames?: Record<string, boolean>;
  }>({});
  const [createdId, setCreatedId] = useState<GroupId | null>(null);

  // Synchronous re-entry lock prevents rapid double-clicks from issuing two POSTs
  // before React re-renders the disabled submit state.
  const submittingRef = useRef(false);
  const nameInputRef = useRef<HTMLInputElement>(null);
  const turnsInputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (createdId === null) return;
    const timer = window.setTimeout(() => {
      void navigate({
        to: "/admin/g/$id",
        params: { id: createdId.toString() },
      });
    }, 550);
    return () => window.clearTimeout(timer);
  }, [createdId, navigate]);

  const parsedTurns = Number.parseInt(maxTurns, 10);
  const nameErrorRaw = name.trim() === "" ? "أدخل اسماً للمجموعة." : null;
  const maxTurnsErrorRaw =
    !Number.isFinite(parsedTurns) ||
    parsedTurns < 1 ||
    parsedTurns > MAX_TURNS_UPPER
      ? `الحد الأقصى للأدوار يجب أن يكون بين ١ و${formatNumberAr(MAX_TURNS_UPPER)}.`
      : null;
  const botsNameMissing = bots.some((b) => b.name.trim() === "");
  const botsCountInvalid = bots.length < MIN_BOTS || bots.length > MAX_BOTS;

  const showNameError = (submitted || touched.name) && nameErrorRaw !== null;
  const showTurnsError =
    (submitted || touched.maxTurns) && maxTurnsErrorRaw !== null;
  const formSummaryError =
    submitted &&
    (nameErrorRaw || maxTurnsErrorRaw || botsNameMissing || botsCountInvalid)
      ? (nameErrorRaw ??
        maxTurnsErrorRaw ??
        (botsCountInvalid
          ? `يجب أن تضم المجموعة من ${formatNumberAr(MIN_BOTS)} إلى ${formatNumberAr(MAX_BOTS)} بوتات.`
          : "لكل بوت اسم، أكمل الأسماء الفارغة أو احذف الصفوف."))
      : createGroup.isError
        ? "تعذر إنشاء المجموعة. تحقق من الاتصال وحاول مرة أخرى."
        : null;

  const nameErrorId = `${uid}-name-error`;
  const turnsErrorId = `${uid}-turns-error`;
  const isBusy = createGroup.isPending || createdId !== null;

  const handleSubmit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (submittingRef.current || isBusy) return;
    setSubmitted(true);

    if (nameErrorRaw) {
      nameInputRef.current?.focus();
      return;
    }
    if (maxTurnsErrorRaw) {
      turnsInputRef.current?.focus();
      return;
    }
    if (botsCountInvalid || botsNameMissing) {
      return;
    }

    submittingRef.current = true;
    createGroup.mutate(
      {
        name: name.trim(),
        description: description.trim(),
        topic: topic.trim(),
        turnMode,
        maxTurns: numberToBigint(parsedTurns),
        budgetMicros:
          budgetUsd.trim() === ""
            ? undefined
            : Math.round(Number(budgetUsd) * 1_000_000),
        policyId: policyId.trim() === "" ? undefined : Number(policyId),
        members: bots.map((b) => ({
          name: b.name.trim(),
          roleTitle: b.roleTitle.trim(),
          rolePrompt: b.rolePrompt.trim(),
          accentColor: b.accentColor,
          isMock: b.isMock,
        })),
      },
      {
        onSuccess: (id) => {
          setCreatedId(id);
        },
        onError: () => {
          submittingRef.current = false;
        },
      },
    );
  };

  return (
    <form
      id="create-group"
      data-ocid="groups.create_form"
      noValidate
      onSubmit={handleSubmit}
      className="admin-card scroll-mt-6 overflow-hidden"
    >
      <header className="flex items-start justify-between gap-3 border-b border-border-subtle bg-surface/40 px-5 py-4">
        <div>
          <h2 className="font-display text-base font-bold text-foreground">
            إنشاء مجموعة جديدة
          </h2>
          <p className="mt-0.5 text-xs text-muted-foreground">
            حدد البوتات وطريقة تبادل الأدوار ثم ابدأ المحادثة.
          </p>
        </div>
        <span className="flex size-9 shrink-0 items-center justify-center rounded-lg border border-primary/25 bg-primary/15 text-primary">
          <Users aria-hidden="true" className="size-4" />
        </span>
      </header>

      <div className="flex flex-col gap-5 p-5">
        <div className="space-y-3">
          <SectionHeading
            step={1}
            title="تفاصيل المجموعة"
            hint="اسم واضح وموضوع قصير يساعد البوتات على البقاء في السياق."
          />
          <div className="grid gap-3 sm:grid-cols-2">
            <div className="space-y-1.5">
              <label
                htmlFor={`${uid}-name`}
                className="block text-xs font-semibold text-foreground-secondary"
              >
                اسم المجموعة
              </label>
              <input
                ref={nameInputRef}
                id={`${uid}-name`}
                data-ocid="groups.name_input"
                value={name}
                maxLength={80}
                required
                aria-invalid={showNameError ? true : undefined}
                aria-describedby={showNameError ? nameErrorId : undefined}
                onBlur={() => setTouched((t) => ({ ...t, name: true }))}
                onChange={(e) => setName(e.target.value)}
                className={cn(
                  fieldClass,
                  showNameError &&
                    "border-destructive focus-visible:ring-destructive/40",
                )}
              />
              {showNameError ? (
                <p
                  id={nameErrorId}
                  role="alert"
                  data-ocid="groups.name_error"
                  className="text-2xs font-medium text-destructive"
                >
                  {nameErrorRaw}
                </p>
              ) : null}
            </div>
            <div className="space-y-1.5">
              <label
                htmlFor={`${uid}-topic`}
                className="block text-xs font-semibold text-foreground-secondary"
              >
                الموضوع
              </label>
              <input
                id={`${uid}-topic`}
                data-ocid="groups.topic_input"
                value={topic}
                maxLength={120}
                placeholder="مثال: إطلاق النسخة الأولى"
                onChange={(e) => setTopic(e.target.value)}
                className={fieldClass}
              />
            </div>
            <div className="space-y-1.5 sm:col-span-2">
              <label
                htmlFor={`${uid}-desc`}
                className="block text-xs font-semibold text-foreground-secondary"
              >
                الوصف
              </label>
              <textarea
                id={`${uid}-desc`}
                data-ocid="groups.description_input"
                value={description}
                rows={2}
                maxLength={300}
                onChange={(e) => setDescription(e.target.value)}
                className="admin-input w-full resize-none rounded-md px-4 py-2.5 text-sm outline-none placeholder:text-muted-foreground focus-visible:ring-2 focus-visible:ring-ring/50"
              />
            </div>
          </div>
        </div>

        <div className="h-px bg-border-subtle" />

        <fieldset className="space-y-3">
          <legend className="sr-only">نمط الأدوار</legend>
          <SectionHeading
            step={2}
            title="نمط الأدوار"
            hint="اختر كيف يتناوب البوتات على الكتابة."
          />
          <div className="grid gap-2 sm:grid-cols-2">
            {TURN_MODES.map(({ mode, icon: Icon }) => {
              const selected = turnMode === mode;
              return (
                <label
                  key={mode}
                  data-ocid={`groups.turn_mode.${mode}`}
                  className={cn(
                    "group relative flex cursor-pointer flex-col gap-2 rounded-lg border p-3 transition-[border-color,background-color,box-shadow] duration-fast ease-out",
                    selected
                      ? "border-primary/60 bg-primary/10 shadow-glow"
                      : "border-border bg-surface/50 hover:border-border-strong hover:bg-secondary",
                  )}
                >
                  <span className="flex items-center justify-between gap-2">
                    <Icon
                      aria-hidden="true"
                      className={cn(
                        "size-4",
                        selected ? "text-primary" : "text-muted-foreground",
                      )}
                    />
                    <input
                      type="radio"
                      name={`${uid}-turn-mode`}
                      value={mode}
                      checked={selected}
                      onChange={() => setTurnMode(mode)}
                      className="size-6 shrink-0 accent-[oklch(var(--primary))]"
                    />
                  </span>
                  <span className="block text-sm font-bold text-foreground">
                    {turnModeLabelAr(mode)}
                  </span>
                  <span className="block text-2xs leading-relaxed text-muted-foreground">
                    {turnModeHintAr(mode)}
                  </span>
                </label>
              );
            })}
          </div>
        </fieldset>

        <div className="space-y-1.5">
          <label
            htmlFor={`${uid}-turns`}
            className="block text-xs font-semibold text-foreground-secondary"
          >
            الحد الأقصى للأدوار
          </label>
          <input
            ref={turnsInputRef}
            id={`${uid}-turns`}
            data-ocid="groups.max_turns_input"
            type="number"
            inputMode="numeric"
            min={1}
            max={MAX_TURNS_UPPER}
            value={maxTurns}
            aria-invalid={showTurnsError ? true : undefined}
            aria-describedby={showTurnsError ? turnsErrorId : undefined}
            onBlur={() => setTouched((t) => ({ ...t, maxTurns: true }))}
            onChange={(e) => setMaxTurns(e.target.value)}
            className={cn(
              fieldClass,
              "max-w-32 text-center",
              showTurnsError &&
                "border-destructive focus-visible:ring-destructive/40",
            )}
            dir="ltr"
          />
          {showTurnsError ? (
            <p
              id={turnsErrorId}
              role="alert"
              data-ocid="groups.max_turns_error"
              className="text-2xs font-medium text-destructive"
            >
              {maxTurnsErrorRaw}
            </p>
          ) : null}
          <div className="space-y-1.5">
            <label
              htmlFor={`${uid}-budget`}
              className="block text-xs font-semibold text-foreground-secondary"
            >
              سقف الكلفة (USD) — اختياري
            </label>
            <input
              id={`${uid}-budget`}
              data-ocid="groups.budget_input"
              type="number"
              inputMode="decimal"
              min={0}
              step="0.01"
              value={budgetUsd}
              onChange={(e) => setBudgetUsd(e.target.value)}
              className={cn(fieldClass, "max-w-32 text-center")}
              dir="ltr"
              placeholder="0"
            />
            <p className="text-2xs text-muted-foreground">
              ٠ = بدون سقف. يتوقف التشغيل تلقائياً عند بلوغ السقف.
            </p>
          </div>
          <div className="space-y-1.5">
            <label
              htmlFor={`${uid}-policy`}
              className="block text-xs font-semibold text-foreground-secondary"
            >
              معرّف السياسة (اختياري)
            </label>
            <input
              id={`${uid}-policy`}
              data-ocid="groups.policy_input"
              type="number"
              inputMode="numeric"
              min={0}
              value={policyId}
              onChange={(e) => setPolicyId(e.target.value)}
              className={cn(fieldClass, "max-w-32 text-center")}
              dir="ltr"
              placeholder="0"
            />
          </div>
          <p className="text-2xs text-muted-foreground">
            تتوقف المجموعة تلقائياً عند بلوغ هذا العدد من الأدوار.
          </p>
        </div>

        <div className="h-px bg-border-subtle" />

        <SectionHeading
          step={3}
          title="أعضاء المجموعة"
          hint="من ٢ إلى ١٠ بوتات، لكل بوت اسم ودور ولون مميز."
        />
        <BotsBuilder
          bots={bots}
          onChange={setBots}
          showAllErrors={submitted}
          touchedNames={touched.botNames}
          onBlurBotName={(key) =>
            setTouched((t) => ({
              ...t,
              botNames: { ...(t.botNames ?? {}), [key]: true },
            }))
          }
        />

        {createdId !== null ? (
          <output
            data-ocid="groups.create_success_state"
            className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-success/40 bg-success/10 p-3 text-xs font-medium text-success"
          >
            <span className="flex items-center gap-2">
              <CheckCircle2 aria-hidden="true" className="size-4 shrink-0" />
              تم إنشاء المجموعة بنجاح! جارٍ فتح المحادثة…
            </span>
            <Link
              to="/admin/g/$id"
              params={{ id: createdId.toString() }}
              className="font-bold underline underline-offset-4"
            >
              فتح الآن
            </Link>
          </output>
        ) : formSummaryError ? (
          <div
            role="alert"
            data-ocid="groups.create_error_state"
            className="flex items-start gap-2 rounded-lg border border-destructive/40 bg-destructive/10 p-3 text-xs font-medium text-destructive"
          >
            <AlertCircle
              aria-hidden="true"
              className="mt-0.5 size-4 shrink-0"
            />
            <span>{formSummaryError}</span>
          </div>
        ) : null}
      </div>

      <footer className="border-t border-border-subtle bg-surface/40 p-4">
        <Button
          type="submit"
          size="lg"
          data-ocid="groups.submit_button"
          loading={createGroup.isPending}
          disabled={isBusy}
          className="w-full"
        >
          {createGroup.isPending ? (
            <span data-ocid="groups.create_loading_state">جارٍ الإنشاء…</span>
          ) : createdId !== null ? (
            <span>تم الإنشاء</span>
          ) : (
            <>
              <Plus aria-hidden="true" className="size-4" />
              إنشاء المجموعة
            </>
          )}
        </Button>
      </footer>
    </form>
  );
}
