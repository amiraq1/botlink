import { Badge } from "@/components/ui/badge";
import { Tooltip } from "@/components/ui/tooltip";
import { GroupStatus, type GroupSummary, TurnMode } from "@/lib/api";
import {
  type StatusTone,
  clampTurn,
  formatListTimeAr,
  formatNumberAr,
  groupStatusLabelAr,
  groupStatusTone,
  turnModeLabelAr,
} from "@/lib/convert";
import { cn } from "@/lib/utils";
import { Link } from "@tanstack/react-router";
import {
  Activity,
  ArrowLeft,
  AtSign,
  Bot,
  CheckCircle2,
  Clock,
  GitPullRequest,
  Layers,
  OctagonX,
  Pause,
  Repeat,
  Trash2,
  Users,
} from "lucide-react";
import { memo } from "react";

const TONE: Record<
  StatusTone,
  { tone: "success" | "warning" | "primary" | "muted"; pulse: boolean }
> = {
  live: { tone: "success", pulse: true },
  waiting: { tone: "warning", pulse: false },
  paused: { tone: "primary", pulse: false },
  ended: { tone: "muted", pulse: false },
};

const BAR: Record<StatusTone, string> = {
  live: "bg-success",
  waiting: "bg-warning",
  paused: "bg-primary",
  ended: "bg-muted-foreground/60",
};

const AVATAR_SLOTS = [1, 2, 3, 4, 5] as const;

function StatusIcon({ status }: { status: GroupStatus }) {
  switch (status) {
    case GroupStatus.running:
      return <Activity aria-hidden="true" className="size-3 shrink-0" />;
    case GroupStatus.waiting_for_leader:
      return <Clock aria-hidden="true" className="size-3 shrink-0" />;
    case GroupStatus.paused:
      return <Pause aria-hidden="true" className="size-3 shrink-0" />;
    case GroupStatus.completed:
      return <CheckCircle2 aria-hidden="true" className="size-3 shrink-0" />;
    case GroupStatus.stopped:
      return <OctagonX aria-hidden="true" className="size-3 shrink-0" />;
  }
}

/** Stacked bot avatar rings derived solely from GroupSummary.memberCount (--bot-1..10 by index mod 10). */
function MemberAvatarStack({ memberCount }: { memberCount: number }) {
  const count = Math.max(0, Math.floor(memberCount));
  const visible = Math.min(count, AVATAR_SLOTS.length);
  const extra = Math.max(0, count - visible);
  if (count === 0) return null;

  return (
    <div
      aria-hidden="true"
      className="flex shrink-0 items-center -space-x-2 rtl:space-x-reverse"
    >
      {AVATAR_SLOTS.slice(0, visible).map((slot) => (
        <span
          key={slot}
          className={cn(
            `accent-${((slot - 1) % 10) + 1}`,
            "flex size-7 items-center justify-center rounded-full border border-bot/60 bg-card text-bot ring-2 ring-card",
          )}
        >
          <span className="flex size-full items-center justify-center rounded-full bg-bot-soft">
            <Bot className="size-3.5" />
          </span>
        </span>
      ))}
      {extra > 0 ? (
        <span
          dir="ltr"
          className="flex size-7 items-center justify-center rounded-full border border-border bg-elevated font-mono text-2xs font-bold text-foreground-secondary ring-2 ring-card tabular"
        >
          +{formatNumberAr(extra)}
        </span>
      ) : null}
    </div>
  );
}

function GroupCard({
  group,
  position,
  onDelete,
}: {
  group: GroupSummary;
  position: number;
  onDelete?: (group: GroupSummary) => void;
}) {
  const statusTone = groupStatusTone(group.status);
  const meta = TONE[statusTone];
  const ocid = `groups.item.${position}`;
  const turn = clampTurn(group.turnSeq, group.maxTurns);
  const total = Number(group.maxTurns);
  const pct = total > 0 ? Math.min(100, Math.round((turn / total) * 100)) : 0;
  const ModeIcon =
    group.turnMode === TurnMode.leader_round
      ? AtSign
      : group.turnMode === TurnMode.review
        ? GitPullRequest
        : group.turnMode === TurnMode.parallel
          ? Layers
          : Repeat;

  return (
    <li
      data-ocid={ocid}
      className={cn(
        "admin-card group relative flex flex-col gap-3 p-4",
        "transition-[border-color,box-shadow,transform] duration-base ease-out",
        "hover:-translate-y-0.5 hover:border-border-strong hover:shadow-md",
        "focus-within:border-ring/60",
      )}
    >
      <div className="flex items-start justify-between gap-3">
        <div className="flex min-w-0 flex-1 items-start gap-3">
          <MemberAvatarStack memberCount={group.memberCount} />
          <div className="min-w-0 flex-1">
            <div className="flex min-w-0 items-baseline gap-2">
              <h3 className="min-w-0 max-w-full font-display text-base font-bold leading-snug text-foreground">
                <Link
                  to="/admin/g/$id"
                  params={{ id: group.id.toString() }}
                  data-ocid={`${ocid}.open_link`}
                  className="inline-flex min-h-6 max-w-full min-w-0 items-center rounded-sm outline-none after:absolute after:inset-0 after:rounded-lg after:content-[''] focus-visible:after:ring-2 focus-visible:after:ring-ring/60"
                >
                  <span className="truncate">{group.name}</span>
                </Link>
              </h3>
              <span
                data-ocid={`${ocid}.id_tag`}
                dir="ltr"
                className="shrink-0 font-mono text-2xs text-muted-foreground tabular"
              >
                #{formatNumberAr(group.id)}
              </span>
            </div>
            <p className="mt-0.5 truncate text-xs text-muted-foreground">
              {group.topic || group.description || "بدون موضوع"}
            </p>
          </div>
        </div>
        <Badge
          data-ocid={`${ocid}.status_badge`}
          tone={meta.tone}
          dot
          pulse={meta.pulse}
        >
          <StatusIcon status={group.status} />
          {groupStatusLabelAr(group.status)}
        </Badge>
      </div>

      <div className="space-y-1.5">
        <div className="flex items-baseline justify-between gap-2 text-2xs">
          <span className="font-medium text-muted-foreground">
            تقدم الأدوار
          </span>
          <span className="tabular font-mono text-foreground-secondary">
            {formatNumberAr(turn)}
            <span className="text-muted-foreground">
              {" / "}
              {formatNumberAr(total)}
            </span>
          </span>
        </div>
        <div
          role="progressbar"
          tabIndex={0}
          aria-valuemin={0}
          aria-valuemax={total}
          aria-valuenow={turn}
          aria-label={`تقدم الأدوار ${turnProgressText(turn, total)}`}
          className="-my-1.5 flex h-6 items-center rounded-full focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/60"
        >
          <div className="h-1.5 w-full overflow-hidden rounded-full bg-elevated">
            <div
              className={cn(
                "h-full rounded-full transition-[width] duration-slow ease-out",
                BAR[statusTone],
              )}
              style={{ width: `${pct}%` }}
            />
          </div>
        </div>
      </div>

      <dl className="flex flex-wrap items-center gap-x-3.5 gap-y-1.5 text-2xs text-muted-foreground">
        <div className="flex items-center gap-1.5">
          <Users aria-hidden="true" className="size-3.5" />
          <dt className="sr-only">الأعضاء</dt>
          <dd>
            {formatNumberAr(group.memberCount)} أعضاء ·{" "}
            <span className="text-success">
              {formatNumberAr(group.onlineCount)} متصل
            </span>
          </dd>
        </div>
        <span aria-hidden="true" className="text-border-strong">
          |
        </span>
        <div className="flex items-center gap-1.5">
          <ModeIcon aria-hidden="true" className="size-3.5" />
          <dt className="sr-only">نمط الأدوار</dt>
          <dd>{turnModeLabelAr(group.turnMode)}</dd>
        </div>
        {group.endReason ? (
          <div className="flex items-center gap-1.5">
            <CheckCircle2 aria-hidden="true" className="size-3.5" />
            <dt className="sr-only">سبب الإنهاء</dt>
            <dd>{endReasonLabelAr(group.endReason)}</dd>
          </div>
        ) : null}
      </dl>

      <div className="mt-auto flex items-center justify-between gap-3 border-t border-border-subtle pt-3">
        <span className="text-2xs text-muted-foreground">
          آخر نشاط {formatListTimeAr(group.updatedAt || group.createdAt)}
        </span>
        <div className="flex items-center gap-2">
          {onDelete ? (
            <Tooltip label="حذف المجموعة" side="top" align="end">
              <button
                type="button"
                data-ocid={`${ocid}.delete_button`}
                aria-label={`حذف المجموعة ${group.name}`}
                onClick={() => onDelete(group)}
                className="relative z-10 flex size-9 shrink-0 items-center justify-center rounded-full border border-border-subtle bg-secondary/70 text-muted-foreground transition-colors duration-fast hover:border-destructive/50 hover:bg-destructive/15 hover:text-destructive focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/60"
              >
                <Trash2 aria-hidden="true" className="size-4" />
              </button>
            </Tooltip>
          ) : null}
          <span
            data-ocid={`${ocid}.open_button`}
            aria-hidden="true"
            className="inline-flex h-9 items-center gap-1.5 rounded-full bg-secondary px-3.5 text-xs font-semibold text-foreground transition-colors group-hover:bg-primary group-hover:text-primary-foreground"
          >
            فتح المحادثة
            <ArrowLeft aria-hidden="true" className="size-3.5" />
          </span>
        </div>
      </div>
    </li>
  );
}

function endReasonLabelAr(reason: string): string {
  switch (reason) {
    case "max_rounds":
      return "بلوغ الحد الأقصى للأدوار";
    case "consensus":
      return "توافق (اعتماد)";
    case "judge_confidence":
      return "ثقة المعتمِد";
    case "moderator_decision":
      return "قرار المشرف";
    case "all_timeouts":
      return "انتهاء المهلات";
    case "human_stopped":
      return "إيقاف يدوي";
    case "no_progress":
      return "لا تقدم";
    case "budget_exceeded":
      return "تجاوز سقف الكلفة";
    default:
      return reason;
  }
}

function turnProgressText(turn: number, total: number): string {
  return `الدور ${formatNumberAr(turn)} من ${formatNumberAr(total)}`;
}

export default memo(GroupCard);
