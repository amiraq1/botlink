import {
  usePauseGroup,
  useResumeGroup,
  useStopGroup,
} from "@/hooks/useAdminQueries";
import { GroupStatus } from "@/lib/api";
import { isGroupEnded } from "@/lib/convert";
import { useRef, useState } from "react";

/** Pause / resume / kill-switch actions shared by the top bar, status bar, and info drawer. */
export function useGroupControls(groupId: number, status: GroupStatus) {
  const pause = usePauseGroup();
  const resume = useResumeGroup();
  const stop = useStopGroup();
  const [killDialogOpen, setKillDialogOpen] = useState(false);
  const actionLockRef = useRef(false);

  const ended = isGroupEnded(status);
  const canPause =
    status === GroupStatus.running || status === GroupStatus.waiting_for_leader;
  const canResume = status === GroupStatus.paused;
  const busy = pause.isPending || resume.isPending || stop.isPending;

  const requestKill = () => {
    if (ended) return;
    setKillDialogOpen(true);
  };

  const confirmKill = () => {
    setKillDialogOpen(false);
    stop.mutate(groupId);
  };

  const cancelKill = () => {
    setKillDialogOpen(false);
  };

  const handlePause = () => {
    if (!canPause || busy || actionLockRef.current) return;
    actionLockRef.current = true;
    pause.mutate(groupId, {
      onSettled: () => {
        actionLockRef.current = false;
      },
    });
  };

  const handleResume = () => {
    if (!canResume || busy || actionLockRef.current) return;
    actionLockRef.current = true;
    resume.mutate(groupId, {
      onSettled: () => {
        actionLockRef.current = false;
      },
    });
  };

  const error = pause.error ?? resume.error ?? stop.error;

  return {
    ended,
    canPause,
    canResume,
    busy,
    pause: handlePause,
    resume: handleResume,
    killSwitch: requestKill,
    killDialogOpen,
    setKillDialogOpen,
    confirmKill,
    cancelKill,
    error: error ? "تعذر تنفيذ الإجراء. حاول مرة أخرى." : null,
  };
}

export type GroupControls = ReturnType<typeof useGroupControls>;
