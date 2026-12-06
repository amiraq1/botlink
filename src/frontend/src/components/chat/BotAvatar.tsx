import { botAvatarUrl } from "@/lib/botAssets";
import { accentClass, initialOf } from "@/lib/convert";
import { cn } from "@/lib/utils";
import { useState } from "react";

interface BotAvatarProps {
  name: string;
  accentColor: string;
  size?: "sm" | "md" | "lg";
  /** Online members get the gently pulsing glow; offline members get a dimmed ring. */
  state?: "live" | "idle" | "offline";
  className?: string;
}

const SIZES = {
  sm: "size-8 text-2xs",
  md: "size-10 text-sm",
  lg: "size-14 text-lg",
} as const;

/**
 * Circular bot avatar tinted by its accent colour ring. Uses the bundled 3D
 * avatar portrait when registered in `botAvatarUrl`, and falls back cleanly to
 * the bot's initial letter when absent or on load failure.
 */
export default function BotAvatar({
  name,
  accentColor,
  size = "md",
  state = "idle",
  className,
}: BotAvatarProps) {
  const avatarSrc = botAvatarUrl(name);
  const [failedSrc, setFailedSrc] = useState<string | null>(null);
  const showImage = avatarSrc !== null && failedSrc !== avatarSrc;

  return (
    <span
      role="img"
      aria-label={name}
      className={cn(
        accentClass(accentColor, name),
        state === "offline" ? "avatar-ring-offline" : "avatar-ring",
        state === "live" && "avatar-ring-live",
        "flex shrink-0 items-center justify-center overflow-hidden bg-bot-soft font-bold text-bot",
        SIZES[size],
        className,
      )}
    >
      {showImage ? (
        <img
          src={avatarSrc}
          alt=""
          aria-hidden="true"
          onError={() => setFailedSrc(avatarSrc)}
          className="size-full rounded-full object-cover"
        />
      ) : (
        <span aria-hidden="true">{initialOf(name)}</span>
      )}
    </span>
  );
}
