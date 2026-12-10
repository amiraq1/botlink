import assert from "node:assert/strict";
import test from "node:test";
import type { GroupTemplate, TemplatePersona } from "./api";
import {
  filterTemplates,
  humanMemberDraft,
  localeBadgeAr,
  personaToDraft,
  policySummaryAr,
  templateToBots,
} from "./templates";

const persona = (
  slug: string,
  name: string,
  roleTitle: string,
): TemplatePersona => ({
  slug,
  name,
  roleTitle,
  stance: "stance",
  style: "style",
  constraints: "constraints",
  examples: [],
});

const template = (
  slug: string,
  locale: GroupTemplate["locale"],
  personaCount = 3,
): GroupTemplate => ({
  slug,
  name: slug,
  locale,
  category: "decision",
  description: "description",
  turnMode: "auto_round_robin" as GroupTemplate["turnMode"],
  policyPreset: {
    maxRounds: 9,
    speakerStrategy:
      "auto_round_robin" as GroupTemplate["policyPreset"]["speakerStrategy"],
    repetitionThreshold: 0.7,
    repetitionWindow: 3,
    judgeEnabled: true,
    noProgressRounds: 2,
    stopRules: ["max_rounds", "no_progress"],
    decisionField: "verdict_json",
    judgeCriteria: ["one", "two"],
  },
  suggestedPersonas: Array.from({ length: personaCount }, (_, i) =>
    persona(`p${i}`, `Persona ${i}`, `Role ${i}`),
  ),
  starterPrompt: "start",
  minMembers: 2,
  maxMembers: 5,
});

const arabic = template("arabic-majlis-decision", "ar");
const english = template("structured-debate", "en");

test("filterTemplates keeps only the selected language", () => {
  const list = [arabic, english];
  assert.equal(filterTemplates(list, "all").length, 2);
  assert.deepEqual(
    filterTemplates(list, "ar").map((tpl) => tpl.slug),
    ["arabic-majlis-decision"],
  );
  assert.deepEqual(
    filterTemplates(list, "en").map((tpl) => tpl.slug),
    ["structured-debate"],
  );
});

test("localeBadgeAr labels both languages", () => {
  assert.equal(localeBadgeAr("ar"), "عربي");
  assert.equal(localeBadgeAr("en"), "EN");
});

test("personaToDraft keeps the built-in persona slug and prompt", () => {
  const draft = personaToDraft(
    persona("review-security", "Security", "Security"),
    0,
  );
  assert.equal(draft.personaSlug, "review-security");
  assert.equal(draft.name, "Security");
  assert.equal(draft.roleTitle, "Security");
  assert.equal(draft.memberType, "bot");
  assert.equal(draft.isMock, false);
  assert.match(draft.rolePrompt, /Stance: stance/);
  assert.match(draft.rolePrompt, /Constraints: constraints/);
  assert.match(draft.accentColor, /^#[0-9A-F]{6}$/i);
});

test("templateToBots maps every suggested persona with a unique key", () => {
  const bots = templateToBots(arabic);
  assert.equal(bots.length, 3);
  assert.equal(new Set(bots.map((bot) => bot.key)).size, 3);
  assert.deepEqual(
    bots.map((bot) => bot.personaSlug),
    ["p0", "p1", "p2"],
  );
});

test("humanMemberDraft adds a human seat with a fresh key", () => {
  const existing = templateToBots(arabic);
  const human = humanMemberDraft(existing, "human-1");
  assert.equal(human.memberType, "human");
  assert.equal(human.key, "human-1");
  assert.equal(human.isMock, false);
  assert.ok(human.name.length > 0);
});

test("policySummaryAr reports rounds, repetition and the judge", () => {
  const rows = policySummaryAr(english);
  assert.equal(rows.length, 4);
  assert.match(rows[0], /9/);
  assert.match(rows[1], /70%/);
  assert.match(rows[2], /مفعّل/);
  assert.match(rows[3], /2/);
});
