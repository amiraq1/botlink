// Pure helpers for the built-in template picker. They keep the filter and the
// draft mapping out of the component so they can be tested directly.

import type { BotDraft } from "@/components/groups/botDraft";
import type { GroupTemplate, TemplatePersona } from "@/lib/api";
import { paletteColor } from "@/lib/convert";

export type TemplateFilter = "all" | "ar" | "en";

export const TEMPLATE_FILTERS: ReadonlyArray<{
  id: TemplateFilter;
  label: string;
}> = [
  { id: "all", label: "الكل" },
  { id: "ar", label: "عربي" },
  { id: "en", label: "English" },
];

/** Keep only the templates that match the quick language filter. */
export function filterTemplates(
  templates: GroupTemplate[],
  filter: TemplateFilter,
): GroupTemplate[] {
  if (filter === "all") return templates;
  return templates.filter((tpl) => tpl.locale === filter);
}

/** Arabic label for a template language badge. */
export function localeBadgeAr(locale: GroupTemplate["locale"]): string {
  return locale === "ar" ? "عربي" : "EN";
}

/** Turn one template persona into the editable member draft. */
export function personaToDraft(
  persona: TemplatePersona,
  index: number,
): BotDraft {
  return {
    key: `template-persona-${persona.slug}`,
    name: persona.name,
    roleTitle: persona.roleTitle,
    rolePrompt: [
      `Stance: ${persona.stance}`,
      `Style: ${persona.style}`,
      `Constraints: ${persona.constraints}`,
    ].join("\n"),
    accentColor: paletteColor(index),
    isMock: false,
    personaSlug: persona.slug,
    memberType: "bot",
  };
}

/** The full suggested roster for one template. */
export function templateToBots(template: GroupTemplate): BotDraft[] {
  return template.suggestedPersonas.map(personaToDraft);
}

/** A human member row a leader can add to a template group. */
export function humanMemberDraft(existing: BotDraft[], key: string): BotDraft {
  return {
    key,
    name: "عضو بشري",
    roleTitle: "قائد المجموعة",
    rolePrompt: "",
    accentColor: paletteColor(existing.length),
    isMock: false,
    memberType: "human",
  };
}

/** Compact Arabic summary of the policy values shown on a template card. */
export function policySummaryAr(template: GroupTemplate): string[] {
  const preset = template.policyPreset;
  const rows = [
    `الأدوار: ${preset.maxRounds}`,
    `عقوبة التكرار: ${Math.round(preset.repetitionThreshold * 100)}%`,
    preset.judgeEnabled ? "القاضي: مفعّل" : "القاضي: متوقف",
  ];
  if (preset.noProgressRounds > 0) {
    rows.push(`توقف بلا تقدم: ${preset.noProgressRounds} جولات`);
  }
  return rows;
}
