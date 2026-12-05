import BotAvatar from "@/components/chat/BotAvatar";
import { type Message, MessageRole } from "@/lib/api";
import { accentClass, formatClockAr } from "@/lib/convert";
import { cn } from "@/lib/utils";
import { memo } from "react";

/** One chat message: system pill, leader (end side), or bot (start side, accent avatar). */
function MessageBubble({
  message,
  index,
}: {
  message: Message;
  index: number;
}) {
  const isSystem = message.senderBotId === "system";
  const isLeader = message.role === MessageRole.leader;
  const time = (
    <time
      dateTime={new Date(message.createdAt).toISOString()}
      className="shrink-0 self-end pb-1 font-mono text-2xs text-muted-foreground tabular"
    >
      {formatClockAr(message.createdAt)}
    </time>
  );

  if (isSystem) {
    return (
      <div
        data-ocid={`groupchat.message.${index}`}
        className="msg-row flex animate-message-in justify-center py-1"
      >
        <div className="bubble-system flex max-w-[92%] flex-wrap items-center justify-center gap-x-2.5 gap-y-1 px-4 py-1.5 text-center text-xs md:max-w-[75%]">
          <p
            dir="auto"
            className="whitespace-pre-wrap break-words [overflow-wrap:anywhere]"
          >
            {message.content}
          </p>
          <time
            dateTime={new Date(message.createdAt).toISOString()}
            className="shrink-0 font-mono text-2xs text-muted-foreground/80 tabular"
          >
            {formatClockAr(message.createdAt)}
          </time>
        </div>
      </div>
    );
  }

  if (isLeader) {
    return (
      <div
        data-ocid={`groupchat.message.${index}`}
        className="msg-row flex animate-message-in justify-end gap-2"
      >
        <div className="flex min-w-0 max-w-[85%] flex-col items-start gap-1 md:max-w-[65%]">
          <span className="px-1 text-2xs font-bold text-primary">القائد</span>
          <div className="flex items-end gap-2">
            <div
              className="bubble-leader min-w-0 px-4 py-2.5 text-base leading-relaxed"
              style={{ borderStartEndRadius: 6 }}
            >
              <p
                dir="auto"
                className="whitespace-pre-wrap break-words [overflow-wrap:anywhere]"
              >
                {message.content}
              </p>
            </div>
            {time}
          </div>
        </div>
      </div>
    );
  }

  return (
    <div
      data-ocid={`groupchat.message.${index}`}
      className={cn(
        accentClass(message.senderColor, message.senderBotId),
        "msg-row flex animate-message-in items-start justify-start gap-2.5",
      )}
    >
      <BotAvatar
        name={message.senderName}
        accentColor={message.senderColor}
        size="md"
        className="mt-5"
      />
      <div className="flex min-w-0 max-w-[85%] flex-col gap-1 md:max-w-[65%]">
        <span className="px-1 text-2xs font-bold text-bot">
          <bdi>{message.senderName}</bdi>
        </span>
        <div className="flex items-end gap-2">
          <div className="bubble-bot bubble-tail min-w-0 px-4 py-2.5 text-base leading-relaxed">
            <p
              dir="auto"
              className="whitespace-pre-wrap break-words [overflow-wrap:anywhere]"
            >
              {message.content}
            </p>
          </div>
          {time}
        </div>
      </div>
    </div>
  );
}

export default memo(MessageBubble);
