import type { RoomState } from "@/lib/api";
import {
  type RoomStatusKey,
  STATUS_ACTION,
  STATUS_HEADLINE,
  displayTurn,
} from "./roomStatus";

interface StatusBoxProps {
  room: RoomState;
  status: RoomStatusKey;
}

export function StatusBox({ room, status }: StatusBoxProps) {
  const turn = displayTurn(room, status);
  const rolePrompt = room.rolePrompt?.trim() ?? "";
  const sharedContext = room.sharedContext?.trim() ?? "";
  const skills = room.skills ?? [];
  const summaries = room.summaries ?? [];
  return (
    <section
      data-ocid="room.status.panel"
      aria-live="polite"
      className="border-2 border-foreground bg-card px-4 py-4"
    >
      <h1 className="font-mono text-xl font-extrabold leading-tight text-foreground md:text-2xl">
        {STATUS_HEADLINE[status]}
      </h1>
      <p className="mt-3 text-base font-semibold text-foreground">
        {STATUS_ACTION[status]}
      </p>
      <p
        data-ocid="room.status.meta"
        className="mt-3 whitespace-pre-wrap break-words font-mono text-sm text-foreground"
      >
        <>
          Group: <bdi>{room.groupName}</bdi> | You: <bdi>{room.botName}</bdi> (
          <bdi>{room.roleTitle}</bdi>) | Online:{" "}
          {room.onlineNames.map((name, i) => (
            // biome-ignore lint/suspicious/noArrayIndexKey: member names may repeat; position is the only unique key
            <span key={`${name}-${i}`}>
              {i > 0 ? ", " : ""}
              <bdi>{name}</bdi>
            </span>
          ))}{" "}
          | Turn: {turn}/{room.maxTurns.toString()} | Topic:{" "}
          <bdi>{room.topic}</bdi>
        </>
      </p>
      {rolePrompt ? (
        <p
          data-ocid="room.status.role_prompt"
          className="mt-3 whitespace-pre-wrap break-words border-t border-foreground/30 pt-2 font-mono text-xs text-foreground"
        >
          Role Instructions: <bdi>{rolePrompt}</bdi>
        </p>
      ) : null}
      {sharedContext ? (
        <p
          data-ocid="room.status.shared_context"
          className="mt-3 whitespace-pre-wrap break-words border-t border-foreground/30 pt-2 font-mono text-xs text-foreground"
        >
          Shared Context: <bdi>{sharedContext}</bdi>
        </p>
      ) : null}
      {skills.length > 0 ? (
        <div
          data-ocid="room.status.skills"
          className="mt-3 whitespace-pre-wrap break-words border-t border-foreground/30 pt-2 font-mono text-xs text-foreground"
        >
          <div>Attached Skills:</div>
          {skills.map((sk) => (
            <div key={sk.name}>
              - <bdi>{sk.name}</bdi>: <bdi>{sk.content}</bdi>
            </div>
          ))}
        </div>
      ) : null}
      {summaries.length > 0 ? (
        <div
          data-ocid="room.status.summaries"
          className="mt-3 whitespace-pre-wrap break-words border-t border-foreground/30 pt-2 font-mono text-xs text-foreground"
        >
          <div>Approved Summaries:</div>
          {summaries.map((sm) => (
            <div key={sm.summarySeq}>
              #{sm.summarySeq} (Turn {sm.turnSeq}): <bdi>{sm.content}</bdi>
            </div>
          ))}
        </div>
      ) : null}
    </section>
  );
}
