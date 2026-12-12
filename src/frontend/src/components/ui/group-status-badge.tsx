import { Badge } from "@/components/ui/badge";
import { GroupStatus } from "@/lib/api";
import {
  type StatusTone,
  groupStatusLabelAr,
  groupStatusTone,
} from "@/lib/convert";
import { Activity, CheckCircle2, Clock, OctagonX, Pause } from "lucide-react";

/**
 * One status language for the whole admin shell: the same icon, label and tone
 * on group cards, in the status filters and in the chat header. Colour is never
 * the only signal — every badge carries an icon and a text label.
 */
export const STATUS_BADGE_TONE: Record<
  StatusTone,
  "success" | "warning" | "primary" | "muted"
> = {
  live: "success",
  waiting: "warning",
  paused: "primary",
  ended: "muted",
};

/** Solid fill used for the status rail on cards and the progress bar. */
export const STATUS_RAIL: Record<StatusTone, string> = {
  live: "bg-success",
  waiting: "bg-warning",
  paused: "bg-primary",
  ended: "bg-muted-foreground/60",
};

export function GroupStatusIcon({
  status,
  className = "size-3",
}: {
  status: GroupStatus;
  className?: string;
}) {
  switch (status) {
    case GroupStatus.running:
      return <Activity aria-hidden="true" className={className} />;
    case GroupStatus.waiting_for_leader:
      return <Clock aria-hidden="true" className={className} />;
    case GroupStatus.paused:
      return <Pause aria-hidden="true" className={className} />;
    case GroupStatus.completed:
      return <CheckCircle2 aria-hidden="true" className={className} />;
    case GroupStatus.stopped:
      return <OctagonX aria-hidden="true" className={className} />;
  }
}

/** Compact status label: icon + Arabic label, tinted by the status tone. */
export function GroupStatusBadge({
  status,
  size = "default",
  className,
  ocid,
}: {
  status: GroupStatus;
  size?: "sm" | "default" | "lg";
  className?: string;
  ocid?: string;
}) {
  const tone = groupStatusTone(status);
  return (
    <Badge
      data-ocid={ocid}
      tone={STATUS_BADGE_TONE[tone]}
      size={size}
      dot={false}
      className={className}
    >
      <GroupStatusIcon status={status} className="size-3 shrink-0" />
      {groupStatusLabelAr(status)}
    </Badge>
  );
}
