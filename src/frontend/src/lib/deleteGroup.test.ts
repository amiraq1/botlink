import assert from "node:assert/strict";
import test from "node:test";
import { DeleteGroupSummaryCard } from "@/components/DeleteGroupDialog";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import {
  ApiError,
  GroupStatus,
  type GroupSummary,
  TurnMode,
  deleteGroup,
} from "./api";
import {
  DELETE_GROUP_ERROR_MESSAGE,
  type DeleteGroupQueryClient,
  type DeleteGroupTarget,
  canConfirmGroupDelete,
  createDeleteGroupController,
  invalidateAfterDeleteGroup,
} from "./deleteGroup";
import { groupKey, groupsKey } from "./queryKeys";

function summary(id: number, name: string): GroupSummary {
  return {
    id,
    name,
    description: "",
    topic: "Topic",
    status: GroupStatus.running,
    turnMode: TurnMode.auto_round_robin,
    onlineCount: 2,
    memberCount: 2,
    messageCount: 4,
    createdAt: 1000,
    updatedAt: 2000,
    turnSeq: 1,
    maxTurns: 20,
  };
}

test("invalidateAfterDeleteGroup removes deleted group from list cache and invalidates group & groups queries", () => {
  let cachedList: GroupSummary[] | undefined = [
    summary(10, "First"),
    summary(20, "Second"),
  ];
  const invalidated: Array<readonly unknown[]> = [];

  const mockClient: DeleteGroupQueryClient = {
    setQueryData(key, updater) {
      assert.deepEqual(key, groupsKey);
      cachedList = updater(cachedList as never) as GroupSummary[] | undefined;
    },
    invalidateQueries({ queryKey }) {
      invalidated.push(queryKey);
    },
  };

  invalidateAfterDeleteGroup(mockClient, 10);

  assert.deepEqual(
    cachedList?.map((g) => g.id),
    [20],
  );
  assert.deepEqual(invalidated, [groupKey(10), groupsKey]);
});

test("deleteGroup calls DELETE /api/admin/groups/{id} and surfaces ApiError on failure", async () => {
  const originalFetch = globalThis.fetch;
  const calls: Array<{ input: string; method: string | undefined }> = [];
  try {
    globalThis.fetch = (async (input, init) => {
      calls.push({ input: String(input), method: init?.method });
      return new Response(JSON.stringify({ ok: true }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    }) as typeof fetch;

    await deleteGroup(42);
    assert.deepEqual(calls, [
      { input: "/api/admin/groups/42", method: "DELETE" },
    ]);

    globalThis.fetch = (async () =>
      new Response(JSON.stringify({ error: "not found" }), {
        status: 404,
        headers: { "Content-Type": "application/json" },
      })) as typeof fetch;

    await assert.rejects(
      () => deleteGroup(42),
      (err: unknown) => err instanceof ApiError && err.status === 404,
    );
  } finally {
    globalThis.fetch = originalFetch;
  }
});

test("delete confirmation dialog never deletes without explicit confirm and disables confirm while pending", async () => {
  const target: DeleteGroupTarget = {
    id: 7,
    name: "فريق التصميم",
    memberCount: 3,
    messageCount: 12,
  };

  let resolveDelete!: () => void;
  let calls = 0;
  let deletedId: number | null = null;

  const ctrl = createDeleteGroupController(
    async () => {
      calls += 1;
      await new Promise<void>((resolve) => {
        resolveDelete = resolve;
      });
    },
    (id) => {
      deletedId = id;
    },
  );

  // Confirm before opening is a no-op.
  assert.equal(await ctrl.confirm(), false);
  assert.equal(calls, 0);

  // Opening the dialog never triggers deletion automatically.
  ctrl.open(target);
  assert.equal(calls, 0);
  assert.equal(ctrl.getState().target?.id, 7);
  assert.equal(ctrl.getState().pending, false);

  // Cancelling closes without calling delete.
  ctrl.cancel();
  assert.equal(calls, 0);
  assert.equal(ctrl.getState().target, null);

  // Re-open and confirm: enters pending state and blocks duplicate confirms while in flight.
  ctrl.open(target);
  const inFlightPromise = ctrl.confirm();
  assert.equal(calls, 1);
  assert.equal(ctrl.getState().pending, true);
  assert.equal(
    canConfirmGroupDelete({ target, pending: true, inFlight: false }),
    false,
  );
  assert.equal(
    canConfirmGroupDelete({ target, pending: false, inFlight: true }),
    false,
  );
  assert.equal(await ctrl.confirm(), false);
  assert.equal(calls, 1);

  // Cancel while request is pending is ignored.
  ctrl.cancel();
  assert.equal(ctrl.getState().target?.id, 7);

  resolveDelete();
  assert.equal(await inFlightPromise, true);
  assert.equal(deletedId, 7);
  assert.equal(ctrl.getState().target, null);
  assert.equal(ctrl.getState().pending, false);
});

test("delete confirmation controller keeps target open and surfaces Arabic error on failure", async () => {
  const target: DeleteGroupTarget = {
    id: 9,
    name: "Alpha Team",
    memberCount: 2,
    messageCount: 5,
  };
  let succeeded = false;
  const ctrl = createDeleteGroupController(
    async () => {
      throw new Error("network error");
    },
    () => {
      succeeded = true;
    },
  );

  ctrl.open(target);
  const ok = await ctrl.confirm();
  assert.equal(ok, false);
  assert.equal(succeeded, false);
  assert.equal(ctrl.getState().target?.id, 9);
  assert.equal(ctrl.getState().pending, false);
  assert.equal(ctrl.getState().error, DELETE_GROUP_ERROR_MESSAGE);
});

test("DeleteGroupSummaryCard renders bilingual group name in bdi along with member and message counts", () => {
  const html = renderToStaticMarkup(
    createElement(DeleteGroupSummaryCard, {
      target: {
        id: 1,
        name: "فريق Alpha",
        memberCount: 3,
        messageCount: 14,
      },
    }),
  );
  assert.match(html, /<bdi dir="auto">فريق Alpha<\/bdi>/);
  assert.match(html, /أعضاء/);
  assert.match(html, /رسالة/);
});
