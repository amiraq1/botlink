import { DeleteGroupDialog } from "@/components/DeleteGroupDialog";
import {
  RevokeSessionsDialog,
  useAdminSessionActions,
} from "@/components/RevokeSessionsDialog";
import BotAvatar from "@/components/chat/BotAvatar";
import type { GroupControls } from "@/components/chat/useGroupControls";
import { Tooltip } from "@/components/ui/tooltip";
import { useSkipTurn } from "@/hooks/useAdminQueries";
import { type GroupDetail, GroupStatus, TurnMode } from "@/lib/api";
import {
  clampTurn,
  formatNumberAr,
  groupStatusLabelAr,
  isMemberOnline,
} from "@/lib/convert";
import { cn } from "@/lib/utils";
import { Link, useNavigate } from "@tanstack/react-router";
import {
  ArrowRight,
  Info,
  LogOut,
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

function buildStatusLineText(detail: GroupDetail): string {
  const { group, members } = detail;
  const turn = clampTurn(group.turnSeq, group.maxTurns);
  const prefix = `الدور ${formatNumberAr(turn)}/${formatNumberAr(group.maxTurns)}`;

  if (group.status === GroupStatus.running) {
    if (group.turnMode === TurnMode.parallel) {
      const pending = members.filter((m) => group.turnQueue.includes(m.botId));
      if (pending.length > 0) {
        const names = pending.map((m) => m.name).join("، ");
        return `${prefix} • جولة متوازية (${names})`;
      }
      return `${prefix} • جولة متوازية قيد التنفيذ…`;
    }
    const current = members.find((m) => m.botId === group.currentTurnBotId);
    if (current) {
      return `${prefix} • ${current.name} يكتب الآن...`;
    }
    return `${prefix} • جارٍ اختيار المتحدث التالي…`;
  }

  return `${prefix} • ${groupStatusLabelAr(group.status)}`;
}

const MENU_ITEM =
  "flex min-h-10 w-full items-center gap-2.5 rounded-xl px-3 py-2 text-start text-xs font-semibold transition-colors duration-fast focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/60 disabled:pointer-events-none disabled:opacity-40";

/** Sticky Messenger-style header: back, stacked group avatar, title, presence, search & overflow menu. */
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
        <div className="flex items-center gap-2.5 px-2.5 py-2.5 md:px-4">
          <Tooltip label="العودة إلى المجموعات" side="bottom" align="start">
            <Link
              to="/admin"
              data-ocid="groupchat.back_button"
              aria-label="العودة إلى المجموعات"
              className="flex size-10 shrink-0 items-center justify-center rounded-full text-foreground transition-colors duration-fast hover:bg-secondary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/60"
            >
              <ArrowRight aria-hidden="true" className="size-5" />
            </Link>
          </Tooltip>

          <div className="flex shrink-0 items-center -space-x-3 rtl:space-x-reverse">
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
            <h1 className="truncate font-display text-base font-bold leading-tight text-foreground md:text-lg">
              {group.name}
            </h1>
            <p className="mt-0.5 flex min-w-0 items-center gap-1.5 text-2xs text-muted-foreground">
              <span
                aria-hidden="true"
                className={cn(
                  "size-2 shrink-0 rounded-full",
                  connected ? "bg-success" : "bg-warning",
                )}
              />
              <span className="min-w-0 truncate">
                {formatNumberAr(onlineCount)} أعضاء متصلون
              </span>
            </p>
          </div>

          <div className="ms-auto flex shrink-0 items-center gap-1">
            <Tooltip label="بحث في المحادثة" side="bottom" align="end">
              <button
                type="button"
                data-ocid="groupchat.search_toggle_button"
                onClick={onToggleSearch}
                aria-expanded={searchOpen}
                aria-label="بحث وتصفية في المحادثة"
                className={cn(
                  "flex size-10 shrink-0 items-center justify-center rounded-full transition-colors duration-fast focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/60",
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
                    "flex size-10 shrink-0 items-center justify-center rounded-full transition-colors duration-fast focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/60",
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

        <output
          data-ocid="groupchat.status_line"
          className="block truncate border-t border-border-subtle/70 bg-background/45 px-3 py-1 text-center text-2xs text-muted-foreground"
        >
          {buildStatusLineText(detail)}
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
