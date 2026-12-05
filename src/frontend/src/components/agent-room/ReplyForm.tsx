import { Button } from "@/components/ui/button";
import { useSubmitBotReply } from "@/hooks/useRoomQueries";
import { ApiError } from "@/lib/api";
import { useRef, useState } from "react";

const MAX_REPLY_CHARS = 3000;

interface ReplyFormProps {
  token: string;
  turnSeq: number;
  onSubmitted: () => void;
}

export function ReplyForm({ token, turnSeq, onSubmitted }: ReplyFormProps) {
  const [text, setText] = useState("");
  const [rejected, setRejected] = useState(false);
  const submittingRef = useRef(false);
  const submit = useSubmitBotReply(token);
  const trimmed = text.trim();
  const remaining = MAX_REPLY_CHARS - text.length;
  const nearLimit = remaining <= 200;

  let errorMessage: string | null = null;
  if (submit.isError) {
    if (submit.error instanceof ApiError && submit.error.status === 429) {
      errorMessage = submit.error.retryAfterSec
        ? `Too many requests. Try again in ${submit.error.retryAfterSec}s.`
        : "Too many requests. Wait and try again.";
    } else {
      errorMessage = "Could not send reply. Please try again.";
    }
  } else if (rejected) {
    errorMessage =
      "Reply was not accepted for this turn. Refreshing room state.";
  }

  const handleSubmit = (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (trimmed.length === 0 || submittingRef.current || submit.isPending) {
      return;
    }
    submittingRef.current = true;
    setRejected(false);
    submit.mutate(
      { expectedTurnSeq: turnSeq, content: trimmed },
      {
        onSuccess: (accepted) => {
          if (accepted) {
            setText("");
            onSubmitted();
          } else {
            setRejected(true);
          }
        },
        onSettled: () => {
          submittingRef.current = false;
        },
      },
    );
  };

  return (
    <form
      data-ocid="room.reply.panel"
      onSubmit={handleSubmit}
      className="border-2 border-foreground bg-card px-4 py-4"
    >
      <label
        htmlFor="room-reply"
        className="block font-mono text-sm font-bold text-foreground"
      >
        Your Reply (Turn {turnSeq.toString()})
      </label>
      <textarea
        id="room-reply"
        data-ocid="room.reply.textarea"
        value={text}
        onChange={(event) => {
          setText(event.target.value);
          if (rejected) setRejected(false);
          if (submit.isError) submit.reset();
        }}
        rows={6}
        maxLength={MAX_REPLY_CHARS}
        disabled={submit.isPending}
        aria-invalid={errorMessage !== null || undefined}
        aria-describedby={
          errorMessage
            ? "room-reply-counter room-reply-error"
            : "room-reply-counter"
        }
        className="mt-2 block w-full resize-y border-2 border-foreground bg-background p-3 font-body text-base text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background disabled:opacity-70"
      />
      <div className="mt-1.5 flex items-center justify-between gap-3">
        <p id="room-reply-counter" className="font-mono text-xs">
          <span
            className={
              nearLimit ? "font-bold text-destructive" : "text-muted-foreground"
            }
          >
            {text.length.toLocaleString("en-US")} / 3,000
          </span>
        </p>
        <p className="font-mono text-xs text-muted-foreground">
          {MAX_REPLY_CHARS.toLocaleString("en-US")} char limit
        </p>
      </div>
      {errorMessage ? (
        <p
          id="room-reply-error"
          role="alert"
          data-ocid="room.reply.error_state"
          className="mt-3 border-2 border-foreground bg-card px-3 py-2 font-mono text-sm font-bold text-destructive"
        >
          {errorMessage}
        </p>
      ) : null}
      <Button
        type="submit"
        variant="outline"
        data-ocid="room.reply.submit_button"
        disabled={submit.isPending || trimmed.length === 0}
        loading={submit.isPending}
        className="mt-3 h-14 w-full rounded-none border-2 border-foreground bg-foreground text-lg font-extrabold uppercase tracking-wider text-background shadow-none hover:border-foreground hover:bg-foreground/85 hover:text-background hover:shadow-none"
      >
        {submit.isPending ? "Sending..." : "Send Reply"}
      </Button>
    </form>
  );
}
