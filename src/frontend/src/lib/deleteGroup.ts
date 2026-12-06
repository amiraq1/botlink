import type { GroupId, GroupSummary } from "@/lib/api";
import { groupKey, groupsKey } from "@/lib/queryKeys";

export interface DeleteGroupTarget {
  id: GroupId;
  name: string;
  memberCount: number;
  messageCount: number;
}

export interface DeleteGroupQueryClient {
  setQueryData: <T>(
    queryKey: readonly unknown[],
    updater: (prev: T | undefined) => T | undefined,
  ) => void;
  invalidateQueries: (filters: {
    queryKey: readonly unknown[];
  }) => Promise<void> | void;
}

export const DELETE_GROUP_ERROR_MESSAGE = "تعذّر حذف المجموعة. حاول مرة أخرى.";

/** Updates list cache immediately on success and invalidates both group and list queries. */
export function invalidateAfterDeleteGroup(
  queryClient: DeleteGroupQueryClient,
  groupId: GroupId,
): void {
  queryClient.setQueryData<GroupSummary[]>(groupsKey, (prev) =>
    prev ? prev.filter((group) => group.id !== groupId) : prev,
  );
  void queryClient.invalidateQueries({ queryKey: groupKey(groupId) });
  void queryClient.invalidateQueries({ queryKey: groupsKey });
}

export interface DeleteGroupConfirmState {
  target: DeleteGroupTarget | null;
  pending: boolean;
  inFlight: boolean;
}

/** Ensures deletion only runs after an explicit confirmation and never duplicates an in-flight request. */
export function canConfirmGroupDelete(
  state: DeleteGroupConfirmState,
): state is DeleteGroupConfirmState & { target: DeleteGroupTarget } {
  return state.target !== null && !state.pending && !state.inFlight;
}

export interface DeleteGroupControllerState {
  target: DeleteGroupTarget | null;
  pending: boolean;
  error: string | null;
}

/** Coordinates explicit confirmation, loading state, and error handling for DeleteGroupDialog. */
export function createDeleteGroupController(
  deleteFn: (groupId: GroupId) => Promise<void>,
  onSuccess?: (groupId: GroupId) => void,
) {
  let state: DeleteGroupControllerState = {
    target: null,
    pending: false,
    error: null,
  };
  let inFlight = false;

  return {
    getState: (): DeleteGroupControllerState => ({ ...state }),
    open: (target: DeleteGroupTarget) => {
      state = { target, pending: false, error: null };
    },
    cancel: () => {
      if (state.pending || inFlight) return;
      state = { target: null, pending: false, error: null };
    },
    confirm: async () => {
      const target = state.target;
      if (!target) return false;
      if (!canConfirmGroupDelete({ ...state, target, inFlight })) return false;
      const targetId = target.id;
      inFlight = true;
      state = { ...state, pending: true, error: null };
      try {
        await deleteFn(targetId);
        state = { target: null, pending: false, error: null };
        onSuccess?.(targetId);
        return true;
      } catch {
        state = {
          ...state,
          pending: false,
          error: DELETE_GROUP_ERROR_MESSAGE,
        };
        return false;
      } finally {
        inFlight = false;
      }
    },
  };
}
