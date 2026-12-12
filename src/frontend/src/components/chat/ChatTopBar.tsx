import { DeleteGroupDialog } from "@/components/DeleteGroupDialog";
import {
  RevokeSessionsDialog,
  useAdminSessionActions,
} from "@/components/RevokeSessionsDialog";
import BotAvatar from "@/components/chat/BotAvatar";
import type { GroupControls } from "@/components/chat/useGroupControls";
import { GroupStatusBadge } from "@/components/ui/group-status-badge";
import { Tooltip } from "@/components/ui/tooltip";
import { useSkipTurn } from "@/hooks/useAdminQueries";
import { type GroupDetail, GroupStatus, TurnMode } from "@/lib/api";
import {
  accentClass,
  clampTurn,
  formatNumberAr,
  groupStatusLabelAr,
  isMemberOnline,
  turnModeLabelAr,
} from "@/lib/convert";
import { cn } from "@/lib/utils";
import { Link, useNavigate } from "@tanstack/react-router";
import {
  ArrowRight,
  Info,
  LogOut,
  type LucideIcon,
  MoreVertical,
  Pause,
  Play,
  Power,
  Search,
  ShieldOff,
  SkipForward,
  SlidersHorizontal,
  Trash2,
} from "lucide-react";
import { useEffect, useRef, useState } from "react";

interface ChatTopBarProps {
  detail: GroupDetail;
  controls: GroupControls;
  connected: boolean;
  searchOpen: boolean;
  searchActive: boolean;
  onToggleSearch: () => void;
  onOpenInfo: () => void;
  onOpenControls: () => void;
}

/** "الدور ٣ من ٢٠" — the turn counter, kept separate from the live state text. */
function turnLabelAr(detail: GroupDetail): string {
  const turn = clampTurn(detail.group.turnSeq, detail.group.maxTurns);
  return `الدور ${formatNumberAr(turn)} من ${formatNumberAr(detail.group.maxTurns)}`;
}

/** Turn progress as a percentage, clamped to the configured maximum. */
function turnPercent(detail: GroupDetail): number {
  const total = Number(detail.group.maxTurns);
  if (!Number.isFinite(total) || total <= 0) return 0;
  const turn = clampTurn(detail.group.turnSeq, detail.group.maxTurns);
  return Math.max(0, Math.min(100, Math.round((turn / total) * 100)));
}

interface NowState {
  text: string;
  /** Accent scope class of the member holding the turn, when there is one. */
  accentClass?: string;
  name?: string;
  tone: "live" | "waiting" | "muted";
}

/**
 * The single sentence that answers "whose turn is it, and what can I do next".
 * The turn counter is rendered separately, so it is not repeated here.
 */
function nowState(detail: GroupDetail): NowState {
  const { group, members } = detail;

  if (group.status === GroupStatus.running) {
    if (group.turnMode === TurnMode.parallel) {
      const pending = members.filter((m) => group.turnQueue.includes(m.botId));
      if (pending.length > 0) {
        return {
          text: `جولة متوازية: ${pending.map((m) => m.name).join("، ")} يكتبون الآن…`,
          tone: "live",
        };
      }
      return { text: "جولة متوازية قيد التنفيذ…", tone: "live" };
    }
    const current = members.find((m) => m.botId === group.currentTurnBotId);
    if (current) {
      return {
        text: "يكتب الآن…",
        name: current.name,
        accentClass: accentClass(current.accentColor, current.name),
        tone: "live",
      };
    }
    return { text: "جارٍ اختيار المتحدث التالي…", tone: "waiting" };
  }

  if (group.status === GroupStatus.waiting_for_leader) {
    return { text: "بانتظار رسالة القائد لبدء الجولة", tone: "waiting" };
  }
  if (group.status === GroupStatus.paused) {
    return {
      text: "متوقفة مؤقتاً — استأنف من الأعلى للمتابعة",
      tone: "waiting",
    };
  }
  return {
    text: `${groupStatusLabelAr(group.status)} — لا تستقبل رسائل جديدة`,
    tone: "muted",
  };
}

const MENU_ITEM =
  "flex min-h-10 w-full items-center gap-2.5 rounded-xl px-3 py-2 text-start text-xs font-semibold transition-colors duration-fast focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/60 disabled:pointer-events-none disabled:opacity-40";

const ICON_BTN =
  "flex size-9 shrink-0 items-center justify-center rounded-full transition-colors duration-fast focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/60 disabled:pointer-events-none disabled:opacity-40 sm:size-10";

/** Header quick action: icon-only on phones, icon + label from `md` up. */
function QuickAction({
  ocid,
  label,
  icon: Icon,
  onClick,
  disabled,
  tone = "neutral",
  className,
  iconClassName,
}: {
  ocid: string;
  label: string;
  icon: LucideIcon;
  onClick: () => void;
  disabled?: boolean;
  tone?: "neutral" | "success";
  className?: string;
  iconClassName?: string;
}) {
  return (
    <Tooltip label={label} side="bottom" align="center">
      <button
        type="button"
        data-ocid={ocid}
        aria-label={label}
        onClick={onClick}
        disabled={disabled}
        className={cn(
          "inline-flex h-9 shrink-0 items-center justify-center gap-1.5 rounded-full border text-xs font-semibold transition-colors duration-fast focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/60 disabled:pointer-events-none disabled:opacity-40",
          "w-9 md:w-auto md:px-2.5",
          tone === "success"
            ? "border-success/40 bg-success/15 text-success hover:bg-success/25"
            : "border-border bg-secondary/60 text-foreground-secondary hover:border-border-strong hover:bg-secondary hover:text-foreground",
          className,
        )}
      >
        <Icon aria-hidden="true" className={cn("size-4", iconClassName)} />
        <span className="hidden md:inline">{label}</span>
      </button>
    </Tooltip>
  );
}

/** Sticky Messenger-style header: identity, state, live turn and the routine controls. */
export default function ChatTopBar({
  detail,
  controls,
  connected,
  searchOpen,
  searchActive,
  onToggleSearch,
  onOpenInfo,
  onOpenControls,
}: ChatTopBarProps) {
  const { group, members } = detail;
  const onlineCount = members.filter(isMemberOnline).length;
  const skip = useSkipTurn();
  const skipLockRef = useRef(false);
  const session = useAdminSessionActions();
  const navigate = useNavigate();
  const [menuOpen, setMenuOpen] = useState(false);
  const [deleteOpen, setDeleteOpen] = useState(false);
  const menuWrapRef = useRef<HTMLDivElement>(null);

  const isParallel = group.turnMode === TurnMode.parallel;
  const canSkip =
    group.status === GroupStatus.running &&
    (Boolean(group.currentTurnBotId) || isParallel) &&
    !controls.busy &&
    !skip.isPending;

  const now = nowState(detail);
  const percent = turnPercent(detail);

  useEffect(() => {
    if (!menuOpen) return;
    const handlePointer = (event: MouseEvent) => {
      if (
        menuWrapRef.current &&
        !menuWrapRef.current.contains(event.target as Node)
      ) {
        setMenuOpen(false);
      }
    };
    const handleKey = (event: KeyboardEvent) => {
      if (event.key === "Escape") setMenuOpen(false);
    };
    document.addEventListener("mousedown", handlePointer);
    document.addEventListener("keydown", handleKey);
    return () => {
      document.removeEventListener("mousedown", handlePointer);
      document.removeEventListener("keydown", handleKey);
    };
  }, [menuOpen]);

  const handleSkipTurn = () => {
    if (!canSkip || skipLockRef.current) return;
    skipLockRef.current = true;
    setMenuOpen(false);
    skip.mutate(group.id, {
      onSettled: () => {
        skipLockRef.current = false;
      },
    });
  };

  return (
    <>
      <header
        data-ocid="groupchat.topbar"
        className="admin-topbar sticky top-0 z-20 flex shrink-0 flex-col"
      >
        <div className="mx-auto flex w-full max-w-3xl items-center gap-2 px-2.5 py-2 md:gap-3 md:px-4">
          <Tooltip label="العودة إلى المجموعات" side="bottom" align="start">
            <Link
              to="/admin"
              data-ocid="groupchat.back_button"
              aria-label="العودة إلى المجموعات"
              className={cn(ICON_BTN, "text-foreground hover:bg-secondary")}
            >
              <ArrowRight aria-hidden="true" className="size-5" />
            </Link>
          </Tooltip>

          <div className="hidden shrink-0 items-center -space-x-3 rtl:space-x-reverse sm:flex">
            {members.slice(0, 3).map((m) => (
              <BotAvatar
                key={m.botId}
                name={m.name}
                accentColor={m.accentColor}
                size="sm"
                state={isMemberOnline(m) ? "idle" : "offline"}
                className="size-7 sm:size-8"
              />
            ))}
          </div>

          <div className="min-w-0 flex-1">
            {/* flex + dir="auto" so a long Latin name ellipsizes at its own end,
                not at the RTL line start, while short names stay flush right. */}
            <h1 className="flex min-w-0 font-display text-base font-bold leading-tight text-foreground md:text-lg">
              <span className="truncate" dir="auto">
                {group.name}
              </span>
            </h1>
            <div className="mt-1 flex min-w-0 items-center gap-2">
              <GroupStatusBadge
                ocid="groupchat.status_badge"
                status={group.status}
                size="sm"
                className="shrink-0"
              />
              <span className="inline-flex min-w-0 items-center gap-1.5 text-2xs text-foreground-secondary">
                <span
                  aria-hidden="true"
                  className={cn(
                    "size-1.5 shrink-0 rounded-full",
                    connected ? "bg-success" : "bg-warning",
                  )}
                />
                <span className="truncate tabular">
                  {formatNumberAr(onlineCount)} من{" "}
                  {formatNumberAr(members.length)} متصلون
                </span>
              </span>
              <span
                aria-hidden="true"
                className="hidden h-3 w-px shrink-0 bg-border md:block"
              />
              <span className="hidden shrink-0 text-2xs text-muted-foreground md:inline">
                {turnModeLabelAr(group.turnMode)}
              </span>
            </div>
          </div>

          <div className="ms-auto flex shrink-0 items-center gap-1">
            {controls.canResume ? (
              <QuickAction
                ocid="groupchat.quick_resume_button"
                label="استئناف"
                icon={Play}
                tone="success"
                onClick={controls.resume}
                disabled={controls.busy}
              />
            ) : (
              <QuickAction
                ocid="groupchat.quick_pause_button"
                label="إيقاف مؤقت"
                icon={Pause}
                onClick={controls.pause}
                disabled={controls.busy || !controls.canPause}
              />
            )}

            <QuickAction
              ocid="groupchat.quick_skip_button"
              label={isParallel ? "تخطي الجولة" : "تخطي الدور"}
              icon={SkipForward}
              onClick={handleSkipTurn}
              disabled={!canSkip}
              className="hidden sm:inline-flex"
              iconClassName="rtl:-scale-x-100"
            />

            <Tooltip label="بحث في المحادثة" side="bottom" align="center">
              <button
                type="button"
                data-ocid="groupchat.search_toggle_button"
                onClick={onToggleSearch}
                aria-expanded={searchOpen}
                aria-label="بحث وتصفية في المحادثة"
                className={cn(
                  ICON_BTN,
                  searchOpen || searchActive
                    ? "bg-primary/15 text-primary"
                    : "text-foreground-secondary hover:bg-secondary hover:text-foreground",
                )}
              >
                <Search aria-hidden="true" className="size-5" />
              </button>
            </Tooltip>

            <div ref={menuWrapRef} className="relative">
              <Tooltip
                label="خيارات المجموعة والتحكم"
                side="bottom"
                align="end"
              >
                <button
                  type="button"
                  data-ocid="groupchat.more_menu_button"
                  aria-haspopup="menu"
                  aria-expanded={menuOpen}
                  aria-label="خيارات المجموعة والتحكم"
                  onClick={() => setMenuOpen((open) => !open)}
                  className={cn(
                    ICON_BTN,
                    menuOpen
                      ? "bg-secondary text-foreground"
                      : "text-foreground-secondary hover:bg-secondary hover:text-foreground",
                  )}
                >
                  <MoreVertical aria-hidden="true" className="size-5" />
                </button>
              </Tooltip>

              {menuOpen ? (
                <div
                  role="menu"
                  aria-label="قائمة خيارات المجموعة والتحكم"
                  data-ocid="groupchat.more_menu"
                  className="absolute end-0 top-full z-30 mt-1.5 w-64 rounded-2xl border border-border bg-popover p-1.5 shadow-lg"
                >
                  <button
                    type="button"
                    role="menuitem"
                    data-ocid="groupchat.menu_info"
                    onClick={() => {
                      setMenuOpen(false);
                      onOpenInfo();
                    }}
                    className={cn(
                      MENU_ITEM,
                      "text-foreground hover:bg-secondary",
                    )}
                  >
                    <Info aria-hidden="true" className="size-4 text-primary" />
                    معلومات المجموعة والأعضاء
                  </button>
                  <button
                    type="button"
                    role="menuitem"
                    data-ocid="groupchat.menu_controls"
                    onClick={() => {
                      setMenuOpen(false);
                      onOpenControls();
                    }}
                    className={cn(
                      MENU_ITEM,
                      "text-foreground hover:bg-secondary",
                    )}
                  >
                    <SlidersHorizontal
                      aria-hidden="true"
                      className="size-4 text-foreground-secondary"
                    />
                    إعدادات الأدوار والتحكم
                  </button>

                  <div className="my-1 h-px bg-border-subtle" />

                  {controls.canResume ? (
                    <button
                      type="button"
                      role="menuitem"
                      data-ocid="groupchat.menu_resume"
                      disabled={controls.busy}
                      onClick={() => {
                        setMenuOpen(false);
                        controls.resume();
                      }}
                      className={cn(
                        MENU_ITEM,
                        "text-success hover:bg-success/15",
                      )}
                    >
                      <Play aria-hidden="true" className="size-4" />
                      استئناف المحادثة
                    </button>
                  ) : (
                    <button
                      type="button"
                      role="menuitem"
                      data-ocid="groupchat.menu_pause"
                      disabled={controls.busy || !controls.canPause}
                      onClick={() => {
                        setMenuOpen(false);
                        controls.pause();
                      }}
                      className={cn(
                        MENU_ITEM,
                        "text-foreground hover:bg-secondary",
                      )}
                    >
                      <Pause
                        aria-hidden="true"
                        className="size-4 text-foreground-secondary"
                      />
                      إيقاف مؤقت
                    </button>
                  )}

                  <button
                    type="button"
                    role="menuitem"
                    data-ocid="groupchat.menu_skip"
                    disabled={!canSkip}
                    onClick={handleSkipTurn}
                    className={cn(
                      MENU_ITEM,
                      "text-foreground hover:bg-secondary",
                    )}
                  >
                    <SkipForward
                      aria-hidden="true"
                      className="size-4 text-foreground-secondary rtl:-scale-x-100"
                    />
                    {isParallel ? "تخطي الجولة الحالية" : "تخطي الدور الحالي"}
                  </button>

                  <div className="my-1.5 flex items-center gap-2 px-3">
                    <span className="text-2xs font-semibold uppercase text-muted-foreground">
                      إجراءات خطِرة
                    </span>
                    <span
                      aria-hidden="true"
                      className="h-px flex-1 bg-destructive/25"
                    />
                  </div>

                  <button
                    type="button"
                    role="menuitem"
                    data-ocid="groupchat.menu_stop"
                    disabled={controls.busy || controls.ended}
                    onClick={() => {
                      setMenuOpen(false);
                      controls.killSwitch();
                    }}
                    className={cn(
                      MENU_ITEM,
                      "text-destructive hover:bg-destructive/15",
                    )}
                  >
                    <Power aria-hidden="true" className="size-4" />
                    إيقاف فوري (Kill Switch)
                  </button>

                  <button
                    type="button"
                    role="menuitem"
                    data-ocid="groupchat.menu_delete"
                    onClick={() => {
                      setMenuOpen(false);
                      setDeleteOpen(true);
                    }}
                    className={cn(
                      MENU_ITEM,
                      "text-destructive hover:bg-destructive/15",
                    )}
                  >
                    <Trash2 aria-hidden="true" className="size-4" />
                    حذف المجموعة
                  </button>

                  <div className="my-1 h-px bg-border-subtle" />

                  <button
                    type="button"
                    role="menuitem"
                    data-ocid="groupchat.menu_revoke_all"
                    disabled={session.loggingOut || session.revoking}
                    onClick={() => {
                      setMenuOpen(false);
                      session.openRevokeDialog();
                    }}
                    className={cn(
                      MENU_ITEM,
                      "text-destructive hover:bg-destructive/15",
                    )}
                  >
                    <ShieldOff aria-hidden="true" className="size-4" />
                    إبطال كل الجلسات
                  </button>

                  <button
                    type="button"
                    role="menuitem"
                    data-ocid="groupchat.menu_logout"
                    disabled={session.loggingOut || session.revoking}
                    onClick={() => {
                      setMenuOpen(false);
                      void session.handleLogout();
                    }}
                    className={cn(
                      MENU_ITEM,
                      "text-muted-foreground hover:bg-secondary hover:text-foreground",
                    )}
                  >
                    <LogOut aria-hidden="true" className="size-4" />
                    تسجيل الخروج
                  </button>
                </div>
              ) : null}
            </div>
          </div>
        </div>

        {/* Live state: turn progress, then the current speaker or the next action. */}
        <output
          data-ocid="groupchat.status_line"
          aria-live="polite"
          className="block border-t border-border-subtle/70 bg-background/40"
        >
          <div className="mx-auto flex w-full max-w-3xl flex-wrap items-center gap-x-2 gap-y-1 px-3 py-1.5 text-2xs md:px-4">
            <span
              data-ocid="groupchat.turn_progress"
              className="relative inline-flex shrink-0 items-center overflow-hidden rounded-full border border-border bg-elevated/60 px-2 py-0.5 font-mono font-semibold text-foreground-secondary tabular"
            >
              <span
                aria-hidden="true"
                className="absolute inset-y-0 start-0 bg-primary/25"
                style={{ width: `${percent}%` }}
              />
              <span className="relative">{turnLabelAr(detail)}</span>
            </span>

            <span className="flex min-w-0 flex-1 items-center gap-1.5">
              <span
                aria-hidden="true"
                className={cn(
                  "size-1.5 shrink-0 rounded-full",
                  now.tone === "live"
                    ? "animate-pulse-dot bg-success"
                    : now.tone === "waiting"
                      ? "bg-warning"
                      : "bg-muted-foreground",
                )}
              />
              <span className="min-w-0 truncate text-foreground-secondary">
                {now.name ? (
                  <>
                    <bdi
                      className={cn(
                        "font-semibold",
                        now.accentClass,
                        "text-bot",
                      )}
                    >
                      {now.name}
                    </bdi>{" "}
                    {now.text}
                  </>
                ) : (
                  now.text
                )}
              </span>
            </span>
          </div>
        </output>

        {skip.isError ? (
          <p
            role="alert"
            data-ocid="groupchat.skip_error_state"
            className="border-t border-destructive/25 bg-destructive/10 px-3 py-1 text-center text-2xs font-medium text-destructive"
          >
            تعذر تخطي الدور. حاول مرة أخرى.
          </p>
        ) : null}
      </header>

      <RevokeSessionsDialog
        open={session.confirmOpen}
        onOpenChange={(open) => {
          if (!session.revoking) {
            session.setConfirmOpen(open);
            if (!open) session.setRevokeError(null);
          }
        }}
        pending={session.revoking}
        error={session.revokeError}
        onConfirm={(e) => void session.handleConfirmRevokeAll(e)}
      />

      <DeleteGroupDialog
        target={
          deleteOpen
            ? {
                id: group.id,
                name: group.name,
                memberCount: members.length,
                messageCount: detail.messageCount ?? detail.messages.length,
              }
            : null
        }
        onOpenChange={setDeleteOpen}
        onDeleted={() => {
          void navigate({ to: "/admin" });
        }}
      />
    </>
  );
}
