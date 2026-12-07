import assert from "node:assert/strict";
import test from "node:test";
import { createQueryClient, queryDefaults } from "./queryClient";

test("query defaults keep cached data fresh without focus refetches", () => {
  assert.equal(queryDefaults.staleTime, 30_000);
  assert.equal(queryDefaults.refetchOnWindowFocus, false);
  assert.equal(queryDefaults.gcTime, 5 * 60_000);
});

test("createQueryClient applies the defaults to every query", () => {
  const client = createQueryClient();
  const options = client.getDefaultOptions().queries;
  assert.equal(options?.staleTime, 30_000);
  assert.equal(options?.refetchOnWindowFocus, false);
  assert.equal(client.getDefaultOptions().mutations?.retry, 0);
});
