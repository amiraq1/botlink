import assert from "node:assert/strict";
import test from "node:test";
import { botAvatarUrl, resolveBotRoleIconKind } from "./botAssets";

test("botAvatarUrl resolves known bots case-insensitively and falls back to null", () => {
  assert.equal(botAvatarUrl("Alpha"), "/assets/avatars/alpha.png");
  assert.equal(botAvatarUrl("  nabd "), "/assets/avatars/nabd.png");
  assert.equal(botAvatarUrl("CIKA"), "/assets/avatars/cika.png");
  assert.equal(botAvatarUrl("Muse"), "/assets/avatars/muse.png");
  assert.equal(botAvatarUrl("OtherBot"), null);
  assert.equal(botAvatarUrl(""), null);
});

test("resolveBotRoleIconKind maps roles and known bots deterministically", () => {
  assert.equal(resolveBotRoleIconKind("Alpha", "محلل بيانات"), "bot");
  assert.equal(
    resolveBotRoleIconKind("Nabd", "الأخبار والتحديثات"),
    "activity",
  );
  assert.equal(resolveBotRoleIconKind("Cika", "مطور برمجيات"), "code");
  assert.equal(resolveBotRoleIconKind("Muse", "أفكار وإبداع"), "sparkles");
  assert.equal(resolveBotRoleIconKind("Custom", "باحث مصادر"), "search");
  assert.equal(resolveBotRoleIconKind("Custom", "محرر محتوى"), "pen");
  assert.equal(resolveBotRoleIconKind("Nabd"), "activity");
  assert.equal(resolveBotRoleIconKind("Unknown"), "bot");
});
