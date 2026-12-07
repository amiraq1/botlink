import { QueryClient } from "@tanstack/react-query";

/**
 * Query defaults for an app whose screens are refreshed by SSE plus explicit
 * invalidations.
 *
 * - `staleTime: 30s` stops a remount or a focus change from refetching data the
 *   component just received; SSE and mutation invalidation still bypass it.
 * - `refetchOnWindowFocus: false` because the live screens already react to
 *   `change` events, so switching tabs no longer costs a duplicate round trip.
 *   Screens with no stream opt back in explicitly (see useGroups).
 * - `gcTime` stays at TanStack's 5-minute default so leaving a group chat and
 *   coming back reuses the cached detail.
 */
export const queryDefaults = {
  staleTime: 30_000,
  gcTime: 5 * 60_000,
  refetchOnWindowFocus: false,
} as const;

export function createQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: {
      queries: { ...queryDefaults },
      mutations: { retry: 0 },
    },
  });
}
