import { paletteColor } from "@/lib/convert";

export const MIN_BOTS = 2;
export const MAX_BOTS = 10;

export const DEFAULT_GROUP_NAME = "فريق البوتات";
export const DEFAULT_GROUP_DESCRIPTION =
  "مجموعة خاصة لتنسيق المهام وتطوير المشاريع";
export const DEFAULT_MAX_TURNS = 20;

/** Editable bot row in the create-group form. `key` is a stable client-side identity. */
export interface BotDraft {
  key: string;
  name: string;
  roleTitle: string;
  rolePrompt: string;
  accentColor: string;
  isMock: boolean;
  /** Built-in persona this row comes from (template mode only). */
  personaSlug?: string;
  /** "bot" (default) or "human" for a leader seat. */
  memberType?: "bot" | "human";
}

const PRESET: ReadonlyArray<Omit<BotDraft, "key" | "accentColor">> = [
  { name: "Muse", roleTitle: "المخطط الإبداعي", rolePrompt: "", isMock: false },
  {
    name: "Grok Bot",
    roleTitle: "المحلل الناقد",
    rolePrompt: "",
    isMock: false,
  },
  { name: "Cue", roleTitle: "منسق المهام", rolePrompt: "", isMock: false },
  {
    name: "MockPartner",
    roleTitle: "شريك تجريبي",
    rolePrompt: "",
    isMock: true,
  },
];

let counter = 0;
export function nextBotKey(): string {
  counter += 1;
  return `bot-draft-${counter}`;
}

/** Quick preset of four bots with distinct accents. */
export function presetBots(): BotDraft[] {
  return PRESET.map((bot, index) => ({
    ...bot,
    key: nextBotKey(),
    accentColor: paletteColor(index),
  }));
}

/** A fresh empty row using the first palette colour not yet in use. */
export function blankBot(existing: BotDraft[]): BotDraft {
  const used = new Set(existing.map((b) => b.accentColor.toUpperCase()));
  let index = 0;
  while (used.has(paletteColor(index).toUpperCase()) && index < MAX_BOTS) {
    index += 1;
  }
  return {
    key: nextBotKey(),
    name: "",
    roleTitle: "",
    rolePrompt: "",
    accentColor: paletteColor(index),
    isMock: false,
    memberType: "bot",
  };
}
