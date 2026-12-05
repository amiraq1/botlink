import BotAvatar from "@/components/chat/BotAvatar";
import type { GroupControls } from "@/components/chat/useGroupControls";
import { Badge } from "@/components/ui/badge";
import { useSkipTurn } from "@/hooks/useAdminQueries";
import { type GroupDetail, GroupStatus, TurnMode } from "@/lib/api";
import { formatElapsedTimer, resolveNextSpeaker } from "@/lib/chatOps";
import {
  accentClass,
  clampTurn,
  formatCooldownRemainingAr,
  formatNumberAr,
  groupStatusLabelAr,
  groupStatusTone,
  isMemberInCooldown,
  isMemberOnline,
  turnModeLabelAr,
} from "@/lib/convert";
import { cn } from "@/lib/utils";
import {
  CheckCircle2,
  Clock,
  Hourglass,
  Pause,
  PauseCircle,
  Play,
  Power,
  SkipForward,
} from "lucide-react";
import { type ReactNode, useEffect, useRef, useState } from "react";

const STATUS_BADGE_TONE = {
  live: "success",
  waiting: "warning",
  paused: "primary",
  ended: "muted",
} as const;

function TypingDots() {
  return (
    <span aria-hidden="true" className="inline-flex items-center gap-0.5">
      {[0, 150, 300].map((delay) => (
        <span
          key={delay}
          style={{ animationDelay: `${delay}ms` }}
          className="size-1 animate-bounce rounded-full bg-current motion-reduce:animate-none"
        />
      ))}
    </span>
  );
}

function StatusRow({
  icon,
  children,
  action,
  ocid,
  meta,
}: {
  icon: ReactNode;
  children: ReactNode;
  action?: ReactNode;
  ocid: string;
  meta: ReactNode;
}) {
  return (
    <output
      data-ocid={ocid}
      className="mx-auto flex min-h-11 w-full max-w-3xl flex-col gap-1.5 px-3 py-1.5 text-sm sm:flex-row sm:flex-wrap sm:items-center sm:justify-between sm:gap-x-3 md:px-6"
    >
      <div className="flex min-w-0 items-center gap-2 sm:flex-1">
        {icon}
        <div className="min-w-0 flex-1">{children}</div>
      </div>
      <div className="flex shrink-0 flex-wrap items-center justify-between gap-1.5 sm:justify-end sm:gap-2">
        {meta}
        {action}
      </div>
    </output>
  );
}

const QUICK_BTN =
  "inline-flex min-h-8 shrink-0 items-center gap-1 rounded-full border border-border bg-secondary/70 px-2.5 text-xs font-medium text-foreground-secondary transition-colors duration-fast hover:border-border-strong hover:bg-secondary hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/60 disabled:pointer-events-none disabled:opacity-45";

/** Live status strip above the composer: speaker avatar + timer, next-in-queue, and quick controls. */
export default function TurnStatusBar({
  detail,
  controls,
}: {
  detail: GroupDetail;
  controls: GroupControls;
}) {
  const skip = useSkipTurn();
  const skipLockRef = useRef(false);
  const { group, members } = detail;
  const current = members.find((m) => m.botId === group.currentTurnBotId);
  const turn = clampTurn(group.turnSeq, group.maxTurns);
  const badgeTone = STATUS_BADGE_TONE[groupStatusTone(group.status)];

  const [nowMs, setNowMs] = useState(() => Date.now());
  const hasCooldown = members.some((m) => (m.cooldownUntil ?? 0) > nowMs);
  const timerActive =
    (group.status === GroupStatus.running && group.turnStartedAt > 0) ||
    hasCooldown;

  useEffect(() => {
    if (!timerActive) return;
    setNowMs(Date.now());
    const id = window.setInterval(() => setNowMs(Date.now()), 1000);
    return () => window.clearInterval(id);
  }, [timerActive]);

  const nextSpeaker = resolveNextSpeaker(group, members, nowMs);
  const cooldownMembers = members.filter((m) => isMemberInCooldown(m, nowMs));
  const earliestCooldown = cooldownMembers.reduce<number | null>(
    (min, m) =>
      min === null || (m.cooldownUntil ?? 0) < min
        ? (m.cooldownUntil ?? 0)
        : min,
    null,
  );

  const elapsed =
    group.status === GroupStatus.running && group.turnStartedAt > 0
      ? formatElapsedTimer(group.turnStartedAt, nowMs)
      : "";

  const handleSkip = () => {
    if (skipLockRef.current || skip.isPending || controls.busy) return;
    skipLockRef.current = true;
    skip.mutate(group.id, {
      onSettled: () => {
        skipLockRef.current = false;
      },
    });
  };

  const meta = (
    <div className="flex flex-wrap items-center gap-1.5 text-2xs">
      <Badge
        data-ocid="groupchat.status_badge"
        tone={badgeTone}
        size="sm"
        dot
        pulse={group.status === GroupStatus.running}
      >
        {groupStatusLabelAr(group.status)}
      </Badge>
      <span
        data-ocid="groupchat.turn_counter"
        className="font-mono text-foreground-secondary tabular"
      >
        {formatNumberAr(turn)}/{formatNumberAr(group.maxTurns)}
      </span>
      <span aria-hidden="true" className="hidden text-border-strong sm:inline">
        ·
      </span>
      <span className="hidden text-muted-foreground sm:inline">
        {turnModeLabelAr(group.turnMode)}
      </span>
      {cooldownMembers.length > 0 && earliestCooldown !== null ? (
        <Badge
          data-ocid="groupchat.cooldown_badge"
          tone="warning"
          size="sm"
        >
          <Clock aria-hidden="true" className="size-3" />
          <span>
            تهدئة: <bdi>{cooldownMembers[0].name}</bdi>
            {cooldownMembers.length > 1
              ? ` +${formatNumberAr(cooldownMembers.length - 1)}`
              : ""}{" "}
            ({formatCooldownRemainingAr(earliestCooldown, nowMs)})
          </span>
        </Badge>
      ) : null}
    </div>
  );

  const pauseQuickButton = controls.canPause ? (
    <button
      type="button"
      data-ocid="groupchat.status_pause_button"
      onClick={controls.pause}
      disabled={controls.busy || skip.isPending}
      aria-label="إيقاف مؤقت"
      className={QUICK_BTN}
    >
      <Pause aria-hidden="true" className="size-3.5" />
      <span className="hidden sm:inline">إيقاف مؤقت</span>
    </button>
  ) : null;

  switch (group.status) {
    case GroupStatus.running: {
      const isParallel = group.turnMode === TurnMode.parallel;
      const pendingParallel = isParallel
        ? members.filter((m) => group.turnQueue.includes(m.botId))
        : [];
      const nextLabel =
        turn >= group.maxTurns ? (
          <span
            data-ocid="groupchat.next_speaker"
            className="text-2xs text-muted-foreground"
          >
            {isParallel ? "الجولة الأخيرة" : "الدور الأخير"}
          </span>
        ) : isParallel ? (
          <span
            data-ocid="groupchat.next_speaker"
            className="text-2xs text-muted-foreground"
          >
            التالي: جولة متوازية تالية
          </span>
        ) : nextSpeaker ? (
          <span
            data-ocid="groupchat.next_speaker"
            className={cn(
              accentClass(
                nextSpeaker.member.accentColor,
                nextSpeaker.member.name,
              ),
              "inline-flex items-center gap-1 text-2xs text-muted-foreground",
            )}
          >
            <span>التالي:</span>
            <span className="font-semibold text-bot">
              <bdi>{nextSpeaker.member.name}</bdi>
            </span>
          </span>
        ) : group.turnMode === TurnMode.leader_round ? (
          <span
            data-ocid="groupchat.next_speaker"
            className="text-2xs text-muted-foreground"
          >
            التالي: بانتظار القائد
          </span>
        ) : null;

      return (
        <div
          className="admin-statusbar shrink-0"
          data-ocid="groupchat.status_bar"
        >
          <StatusRow
            ocid="groupchat.turn_status"
            meta={meta}
            icon={
              isParallel ? (
                <div className="flex shrink-0 items-center -space-x-1.5 rtl:space-x-reverse">
                  {(pendingParallel.length > 0 ? pendingParallel : members)
                    .slice(0, 3)
                    .map((m) => (
                      <BotAvatar
                        key={m.botId}
                        name={m.name}
                        accentColor={m.accentColor}
                        size="sm"
                        state={isMemberOnline(m) ? "live" : "idle"}
                      />
                    ))}
                </div>
              ) : current ? (
                <BotAvatar
                  name={current.name}
                  accentColor={current.accentColor}
                  size="sm"
                  state={isMemberOnline(current) ? "live" : "idle"}
                />
              ) : (
                <span
                  aria-hidden="true"
                  className="size-2 shrink-0 animate-pulse rounded-full bg-success motion-reduce:animate-none"
                />
              )
            }
            action={
              <div className="flex items-center gap-1.5">
                {current || isParallel ? (
                  <button
                    type="button"
                    data-ocid="groupchat.skip_turn_button"
                    onClick={handleSkip}
                    disabled={skip.isPending || controls.busy}
                    className={QUICK_BTN}
                  >
                    <SkipForward
                      aria-hidden="true"
                      className="size-3.5 rtl:-scale-x-100"
                    />
                    {isParallel ? "تخطي الجولة" : "تخطي الدور"}
                  </button>
                ) : null}
                {pauseQuickButton}
              </div>
            }
          >
            <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5">
              {isParallel ? (
                <span className="inline-flex flex-wrap items-center gap-x-1.5 gap-y-0.5 text-foreground">
                  <span className="font-bold">جولة متوازية:</span>
                  <span className="text-muted-foreground">
                    بانتظار {formatNumberAr(pendingParallel.length)} من{" "}
                    {formatNumberAr(members.length)}
                  </span>
                  {pendingParallel.length > 0 ? (
                    <span className="inline-flex flex-wrap items-center gap-1 text-2xs text-foreground-secondary">
                      (
                      {pendingParallel.map((m, i) => (
                        <span
                          key={m.botId}
                          className={cn(
                            accentClass(m.accentColor, m.name),
                            "font-semibold text-bot",
                          )}
                        >
                          {i > 0 ? "، " : ""}
                          <bdi>{m.name}</bdi>
                        </span>
                      ))}
                      )
                    </span>
                  ) : null}
                  <span className="text-primary">
                    <TypingDots />
                  </span>
                </span>
              ) : current ? (
                <span
                  className={cn(
                    accentClass(current.accentColor, current.name),
                    "inline-flex items-center gap-1.5",
                  )}
                >
                  <span className="font-bold text-bot">
                    <bdi>{current.name}</bdi>
                  </span>
                  <span className="text-muted-foreground">يكتب الآن...</span>
                  <span className="text-bot">
                    <TypingDots />
                  </span>
                </span>
              ) : (
                <span className="text-muted-foreground">
                  جارٍ اختيار الدور التالي...
                </span>
              )}
              {elapsed ? (
                <span
                  data-ocid="groupchat.turn_timer"
                  className="inline-flex items-center gap-1 font-mono text-2xs text-foreground-secondary tabular"
                  title="مدة الانتظار منذ بدء الدور"
                >
                  <Clock
                    aria-hidden="true"
                    className="size-3 text-muted-foreground"
                  />
                  <span dir="ltr">{elapsed}</span>
                </span>
              ) : null}
              {nextLabel ? (
                <>
                  <span aria-hidden="true" className="text-border-strong">
                    ·
                  </span>
                  {nextLabel}
                </>
              ) : null}
            </div>
          </StatusRow>
          {skip.isError ? (
            <p
              role="alert"
              data-ocid="groupchat.skip_error_state"
              className="px-4 pb-2 text-center text-xs text-destructive"
            >
              تعذر تخطي الدور. حاول مرة أخرى.
            </p>
          ) : null}
        </div>
      );
    }
    case GroupStatus.waiting_for_leader:
      return (
        <div
          className="admin-statusbar shrink-0"
          data-ocid="groupchat.status_bar"
        >
          <StatusRow
            ocid="groupchat.turn_status"
            meta={meta}
            icon={
              <Hourglass
                aria-hidden="true"
                className="size-4 shrink-0 text-warning"
              />
            }
            action={pauseQuickButton}
          >
            <span className="text-muted-foreground">
              بانتظار توجيهك للمجموعة...
            </span>
          </StatusRow>
        </div>
      );
    case GroupStatus.paused:
      return (
        <div
          className="admin-statusbar shrink-0"
          data-ocid="groupchat.status_bar"
        >
          <StatusRow
            ocid="groupchat.turn_status"
            meta={meta}
            icon={
              <PauseCircle
                aria-hidden="true"
                className="size-4 shrink-0 text-warning"
              />
            }
            action={
              <button
                type="button"
                data-ocid="groupchat.status_resume_button"
                onClick={controls.resume}
                disabled={controls.busy}
                className="inline-flex min-h-8 shrink-0 items-center gap-1 rounded-full bg-primary px-3.5 text-xs font-semibold text-primary-foreground transition-opacity hover:opacity-90 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/60 disabled:opacity-50"
              >
                <Play aria-hidden="true" className="size-3.5" />
                استئناف
              </button>
            }
          >
            <span className="text-muted-foreground">المجموعة متوقفة مؤقتاً</span>
          </StatusRow>
        </div>
      );
    case GroupStatus.completed:
      return (
        <div
          className="admin-statusbar shrink-0"
          data-ocid="groupchat.status_bar"
        >
          <StatusRow
            ocid="groupchat.turn_status"
            meta={meta}
            icon={
              <CheckCircle2
                aria-hidden="true"
                className="size-4 shrink-0 text-success"
              />
            }
          >
            <span className="text-muted-foreground">
              اكتملت المحادثة ({formatNumberAr(turn)}/
              {formatNumberAr(group.maxTurns)} دور)
            </span>
          </StatusRow>
        </div>
      );
    case GroupStatus.stopped:
      return (
        <div
          className="admin-statusbar shrink-0"
          data-ocid="groupchat.status_bar"
        >
          <StatusRow
            ocid="groupchat.turn_status"
            meta={meta}
            icon={
              <Power
                aria-hidden="true"
                className="size-4 shrink-0 text-destructive"
              />
            }
          >
            <span className="text-muted-foreground">
              تم إيقاف المجموعة نهائياً
            </span>
          </StatusRow>
        </div>
      );
  }
}
