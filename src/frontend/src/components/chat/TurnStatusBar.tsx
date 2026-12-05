import type { GroupControls } from "@/components/chat/useGroupControls";
import { Badge } from "@/components/ui/badge";
import { useSkipTurn } from "@/hooks/useAdminQueries";
import { type GroupDetail, GroupStatus } from "@/lib/api";
import {
  accentClass,
  clampTurn,
  formatNumberAr,
  groupStatusLabelAr,
  groupStatusTone,
  turnModeLabelAr,
} from "@/lib/convert";
import { cn } from "@/lib/utils";
import {
  CheckCircle2,
  Hourglass,
  PauseCircle,
  Power,
  SkipForward,
} from "lucide-react";
import type { ReactNode } from "react";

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
      className="mx-auto flex min-h-11 w-full max-w-3xl flex-wrap items-center justify-between gap-x-3 gap-y-1 px-3 py-1.5 text-sm md:px-6"
    >
      <div className="flex min-w-0 flex-1 items-center gap-2">
        {icon}
        <div className="min-w-0 truncate">{children}</div>
      </div>
      <div className="flex shrink-0 flex-wrap items-center gap-2">
        {meta}
        {action}
      </div>
    </output>
  );
}

/** Live status strip above the composer: turn n/max, active speaker, mode and status badge. */
export default function TurnStatusBar({
  detail,
  controls,
}: {
  detail: GroupDetail;
  controls: GroupControls;
}) {
  const skip = useSkipTurn();
  const { group, members } = detail;
  const current = members.find((m) => m.botId === group.currentTurnBotId);
  const turn = clampTurn(group.turnSeq, group.maxTurns);
  const badgeTone = STATUS_BADGE_TONE[groupStatusTone(group.status)];

  const meta = (
    <div className="flex items-center gap-1.5 text-2xs">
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
    </div>
  );

  switch (group.status) {
    case GroupStatus.running:
      return (
        <div
          className="admin-statusbar shrink-0"
          data-ocid="groupchat.status_bar"
        >
          <StatusRow
            ocid="groupchat.turn_status"
            meta={meta}
            icon={
              <span
                aria-hidden="true"
                className="size-2 shrink-0 animate-pulse rounded-full bg-success motion-reduce:animate-none"
              />
            }
            action={
              current ? (
                <button
                  type="button"
                  data-ocid="groupchat.skip_turn_button"
                  onClick={() => skip.mutate(group.id)}
                  disabled={skip.isPending}
                  className="inline-flex min-h-9 shrink-0 items-center gap-1.5 rounded-full px-3 text-xs font-medium text-muted-foreground transition-colors hover:bg-secondary hover:text-foreground focus-visible:outline focus-visible:outline-2 focus-visible:outline-ring disabled:opacity-50"
                >
                  <SkipForward
                    aria-hidden="true"
                    className="size-3.5 rtl:-scale-x-100"
                  />
                  تخطي الدور
                </button>
              ) : null
            }
          >
            {current ? (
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
                className="inline-flex min-h-9 shrink-0 items-center rounded-full bg-primary px-4 text-xs font-semibold text-primary-foreground transition-opacity hover:opacity-90 focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:opacity-50"
              >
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
