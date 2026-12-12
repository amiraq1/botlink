/**
 * Remembers which group the admin opened most recently so the groups list can
 * mark it. Purely presentational, best-effort: private-mode or blocked storage
 * simply yields "no current group".
 */
const STORAGE_KEY = "botlink:lastGroupId";

function getStorage(): Storage | null {
  try {
    if (typeof window === "undefined") return null;
    return window.localStorage;
  } catch {
    return null;
  }
}

export function rememberLastGroupId(id: number): void {
  if (!Number.isFinite(id) || id <= 0) return;
  try {
    getStorage()?.setItem(STORAGE_KEY, String(id));
  } catch {
    // Storage may be full or blocked — the marker is not worth failing a render.
  }
}

export function readLastGroupId(): number | null {
  try {
    const raw = getStorage()?.getItem(STORAGE_KEY);
    if (!raw) return null;
    const parsed = Number.parseInt(raw, 10);
    return Number.isFinite(parsed) && parsed > 0 ? parsed : null;
  } catch {
    return null;
  }
}
