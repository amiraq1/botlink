import BotAvatar from "@/components/chat/BotAvatar";
import type { GroupDetail } from "@/lib/api";
import { formatNumberAr, isMemberOnline, turnModeLabelAr } from "@/lib/convert";
import { cn } from "@/lib/utils";
import { ChevronDown, Users } from "lucide-react";
import { useState } from "react";

/** Collapsible group intro card at the top of the message stream. */
export default function GroupIntroCard({ detail }: { detail: GroupDetail }) {
  const { group, members } = detail;
  const [collapsed, setCollapsed] = useState(false);
  const description =
    group.description.trim() ||
    group.topic.trim() ||
    `${group.name} • ${turnModeLabelAr(group.turnMode)}`;

  return (
    <section
      data-ocid="groupchat.intro_card"
      className="mx-auto w-full max-w-2xl"
    >
      <button
        type="button"
        data-ocid="groupchat.intro_toggle"
        aria-expanded={!collapsed}
        onClick={() => setCollapsed((prev) => !prev)}
        className="flex min-h-12 w-full items-center gap-3 rounded-2xl border border-border-subtle bg-surface/75 px-3.5 py-2.5 text-start transition-colors duration-fast hover:border-border hover:bg-surface focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/60"
      >
        {members.length > 0 ? (
          <div className="flex shrink-0 items-center -space-x-2.5 rtl:space-x-reverse">
            {members.slice(0, 3).map((m) => (
              <BotAvatar
                key={m.botId}
                name={m.name}
                accentColor={m.accentColor}
                size="sm"
                state={isMemberOnline(m) ? "idle" : "offline"}
              />
            ))}
          </div>
        ) : (
          <span className="flex size-9 shrink-0 items-center justify-center rounded-full border border-primary/40 bg-primary/10 text-primary">
            <Users aria-hidden="true" className="size-4" />
          </span>
        )}

        <div className="min-w-0 flex-1">
          {collapsed ? (
            <p className="truncate text-xs font-medium text-muted-foreground">
              {group.name} · {formatNumberAr(members.length)} أعضاء
            </p>
          ) : (
            <p className="line-clamp-2 text-xs leading-relaxed text-foreground-secondary">
              {description}
            </p>
          )}
        </div>

        <ChevronDown
          aria-hidden="true"
          className={cn(
            "size-4 shrink-0 text-muted-foreground transition-transform duration-fast",
            collapsed && "rotate-180",
          )}
        />
      </button>
    </section>
  );
}
