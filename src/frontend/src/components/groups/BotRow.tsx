import { Switch } from "@/components/ui/switch";
import {
  BOT_ACCENT_PALETTE,
  accentClass,
  formatNumberAr,
  initialOf,
} from "@/lib/convert";
import { cn } from "@/lib/utils";
import { X } from "lucide-react";
import type { BotDraft } from "./botDraft";

interface BotRowProps {
  bot: BotDraft;
  position: number;
  canRemove: boolean;
  nameError?: string | null;
  onNameBlur?: () => void;
  onChange: (patch: Partial<Omit<BotDraft, "key">>) => void;
  onRemove: () => void;
}

const fieldClass =
  "h-10 w-full min-w-0 rounded-md border border-border bg-elevated/60 px-3 text-sm text-foreground outline-none transition-[border-color,box-shadow] duration-fast hover:border-border-strong placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-ring/35";

export default function BotRow({
  bot,
  position,
  canRemove,
  nameError = null,
  onNameBlur,
  onChange,
  onRemove,
}: BotRowProps) {
  const ocid = `groups.bot.${position}`;
  const nameErrId = `${bot.key}-name-error`;

  return (
    <li
      data-ocid={`${ocid}.row`}
      className={cn(
        "rounded-lg border border-border-subtle bg-surface/50 p-3",
        accentClass(bot.accentColor, bot.key),
      )}
    >
      <div className="mb-2 flex items-center justify-between gap-2">
        <span className="text-2xs font-semibold text-muted-foreground">
          عضو {formatNumberAr(position)}
        </span>
        {bot.isMock ? (
          <span className="rounded-full border border-border bg-secondary px-2 py-0.5 text-2xs font-medium text-foreground-secondary">
            شريك تجريبي
          </span>
        ) : null}
      </div>

      <div className="flex items-start gap-2.5">
        <span
          aria-hidden="true"
          className="mt-0.5 flex size-9 shrink-0 items-center justify-center rounded-full border border-bot/50 bg-bot-soft text-sm font-bold text-bot"
        >
          {initialOf(bot.name || "?")}
        </span>
        <div className="grid min-w-0 flex-1 gap-2 sm:grid-cols-2">
          <div>
            <input
              data-ocid={`${ocid}.name_input`}
              aria-label={`اسم البوت ${formatNumberAr(position)}`}
              aria-invalid={nameError ? true : undefined}
              aria-describedby={nameError ? nameErrId : undefined}
              value={bot.name}
              maxLength={40}
              placeholder="اسم البوت"
              onBlur={onNameBlur}
              onChange={(e) => onChange({ name: e.target.value })}
              className={cn(
                fieldClass,
                nameError &&
                  "border-destructive focus-visible:border-destructive focus-visible:ring-destructive/35",
              )}
            />
            {nameError ? (
              <p
                id={nameErrId}
                role="alert"
                data-ocid={`${ocid}.name_error`}
                className="mt-1 text-2xs font-medium text-destructive"
              >
                {nameError}
              </p>
            ) : null}
          </div>
          <input
            data-ocid={`${ocid}.role_input`}
            aria-label={`دور البوت ${formatNumberAr(position)}`}
            value={bot.roleTitle}
            maxLength={60}
            placeholder="المسمى الوظيفي"
            onChange={(e) => onChange({ roleTitle: e.target.value })}
            className={fieldClass}
          />
          <textarea
            data-ocid={`${ocid}.role_prompt_input`}
            aria-label={`تعليمات الدور للبوت ${formatNumberAr(position)}`}
            value={bot.rolePrompt}
            maxLength={1000}
            rows={2}
            placeholder="تعليمات الدور للبوت (اختياري)"
            onChange={(e) => onChange({ rolePrompt: e.target.value })}
            className="w-full min-w-0 resize-y rounded-md border border-border bg-elevated/60 px-3 py-2 text-xs text-foreground outline-none transition-[border-color,box-shadow] duration-fast hover:border-border-strong placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-ring/35 sm:col-span-2"
          />
        </div>
        <button
          type="button"
          data-ocid={`${ocid}.delete_button`}
          aria-label={`حذف البوت ${bot.name || formatNumberAr(position)}`}
          disabled={!canRemove}
          onClick={onRemove}
          className="flex size-10 shrink-0 items-center justify-center rounded-full text-muted-foreground transition-colors duration-fast hover:bg-destructive/15 hover:text-destructive focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/60 disabled:cursor-not-allowed disabled:opacity-40 disabled:hover:bg-transparent disabled:hover:text-muted-foreground"
        >
          <X aria-hidden="true" className="size-4" />
        </button>
      </div>

      <div className="mt-3 flex flex-wrap items-center justify-between gap-3 sm:ps-[2.9rem]">
        <fieldset className="flex min-w-0 flex-wrap items-center gap-1.5">
          <legend className="sr-only">لون البوت</legend>
          {BOT_ACCENT_PALETTE.map((hex, index) => {
            const selected =
              hex.toUpperCase() === bot.accentColor.toUpperCase();
            return (
              <button
                key={hex}
                type="button"
                data-ocid={`${ocid}.color_swatch.${index + 1}`}
                aria-label={`اللون ${formatNumberAr(index + 1)}`}
                aria-pressed={selected}
                onClick={() => onChange({ accentColor: hex })}
                className={cn(
                  `accent-${index + 1}`,
                  "size-6 rounded-full bg-bot transition-transform duration-fast ease-out hover:scale-110 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-card",
                  selected &&
                    "ring-2 ring-foreground ring-offset-2 ring-offset-card",
                )}
              />
            );
          })}
        </fieldset>
        <label
          htmlFor={`${bot.key}-mock`}
          className="flex min-h-11 cursor-pointer items-center gap-2.5 px-1 text-xs text-muted-foreground"
        >
          <Switch
            id={`${bot.key}-mock`}
            data-ocid={`${ocid}.mock_toggle`}
            checked={bot.isMock}
            onCheckedChange={(checked) => onChange({ isMock: checked })}
            aria-label={`بوت تجريبي ${bot.name || formatNumberAr(position)}`}
            className="h-6 w-8"
          />
          <span>بوت تجريبي</span>
        </label>
      </div>
    </li>
  );
}
