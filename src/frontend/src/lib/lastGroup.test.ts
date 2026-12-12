import assert from "node:assert/strict";
import { test } from "node:test";

import { readLastGroupId, rememberLastGroupId } from "./lastGroup";

/** Minimal in-memory Storage stand-in for the node test runner. */
function installStorage(
  seed: Record<string, string> = {},
): Map<string, string> {
  const map = new Map(Object.entries(seed));
  const storage = {
    getItem: (key: string) => map.get(key) ?? null,
    setItem: (key: string, value: string) => {
      map.set(key, value);
    },
    removeItem: (key: string) => {
      map.delete(key);
    },
    clear: () => map.clear(),
    key: (index: number) => Array.from(map.keys())[index] ?? null,
    get length() {
      return map.size;
    },
  };
  Object.defineProperty(globalThis, "window", {
    value: { localStorage: storage },
    configurable: true,
    writable: true,
  });
  return map;
}

test("readLastGroupId returns null when nothing was stored", () => {
  installStorage();
  assert.equal(readLastGroupId(), null);
});

test("rememberLastGroupId round-trips a positive id", () => {
  const map = installStorage();
  rememberLastGroupId(42);
  assert.equal(map.get("botlink:lastGroupId"), "42");
  assert.equal(readLastGroupId(), 42);
});

test("readLastGroupId rejects non-numeric or non-positive values", () => {
  installStorage({ "botlink:lastGroupId": "abc" });
  assert.equal(readLastGroupId(), null);
  installStorage({ "botlink:lastGroupId": "0" });
  assert.equal(readLastGroupId(), null);
  installStorage({ "botlink:lastGroupId": "-3" });
  assert.equal(readLastGroupId(), null);
});

test("rememberLastGroupId ignores invalid ids", () => {
  const map = installStorage();
  rememberLastGroupId(Number.NaN);
  rememberLastGroupId(0);
  assert.equal(map.size, 0);
});

test("storage failures degrade to null instead of throwing", () => {
  Object.defineProperty(globalThis, "window", {
    value: {
      get localStorage(): Storage {
        throw new Error("blocked");
      },
    },
    configurable: true,
    writable: true,
  });
  assert.equal(readLastGroupId(), null);
  assert.doesNotThrow(() => rememberLastGroupId(7));
});
