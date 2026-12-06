export type BotRoleIconKind =
  | "bot"
  | "activity"
  | "code"
  | "sparkles"
  | "search"
  | "pen";

const BOT_AVATAR_MAP: Readonly<Record<string, string>> = {
  alpha: "/assets/avatars/alpha.png",
  nabd: "/assets/avatars/nabd.png",
  cika: "/assets/avatars/cika.png",
  muse: "/assets/avatars/muse.png",
};

/**
 * Returns the static avatar image path for known bots, or null so callers
 * fall back to `initialOf(name)`.
 */
export function botAvatarUrl(name: string): string | null {
  const key = name.trim().toLowerCase();
  return key ? (BOT_AVATAR_MAP[key] ?? null) : null;
}

const DEFAULT_ROLE_BY_NAME: Readonly<Record<string, BotRoleIconKind>> = {
  alpha: "bot",
  nabd: "activity",
  cika: "code",
  muse: "sparkles",
};

/**
 * Resolves a small role-indicator icon kind from a bot's role title (or name
 * fallback) so each member stays visually distinguishable in message headers.
 */
export function resolveBotRoleIconKind(
  name: string,
  roleTitle?: string,
): BotRoleIconKind {
  const role = (roleTitle ?? "").trim().toLowerCase();
  if (role) {
    if (/(كود|برمج|مطور|تقن|code|dev|eng)/.test(role)) return "code";
    if (/(أخبار|تحديث|نبض|رصد|مراقب|news|pulse|monitor|update)/.test(role))
      return "activity";
    if (/(إبداع|أفكار|فكر|تصميم|ابتكار|idea|creative|muse|spark)/.test(role))
      return "sparkles";
    if (/(بحث|تحقيق|مصادر|search|research|audit)/.test(role)) return "search";
    if (/(تحرير|كاتب|كتابة|محتوى|صياغ|write|editor|content)/.test(role))
      return "pen";
  }

  const key = name.trim().toLowerCase();
  return DEFAULT_ROLE_BY_NAME[key] ?? "bot";
}
