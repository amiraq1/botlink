# RFC-ANDROID-001 — Native Android client for BOTLINK

| Field | Value |
| --- | --- |
| Status | Accepted |
| Date | 2026-12 |
| Owners | BOTLINK maintainers |
| Related | [ADR-ANDROID-001](ADR-ANDROID-001.md), [ANDROID-SECURITY-BASELINE](ANDROID-SECURITY-BASELINE.md), [Admin API contract](protocol/admin-api/README.md), [Agent Protocol v1](protocol/v1/README.md) |
| Branch | `android/00-rfc-and-api-contract` |

## 1. Summary

Add `BOTLINK Android`, a native Android client that drives the existing BOTLINK
server over HTTP. The Go server stays the single source of truth: no business
rule moves into the app, and the server is not forked. The client lives in
`android/` inside this monorepo so a server change and the client change that
follows it land in one reviewable unit.

The precondition for all of this is Phase 0: a complete, machine-checked
contract for the HTTP surface the client depends on. That work is done — see
[§5](#5-phase-0-contract-status) — and it is what makes the remaining phases
mechanical instead of speculative.

## 2. Motivation

The web admin UI (`src/frontend`) is the only client today. It is desktop-shaped:
a wide two-pane layout, hover affordances, a keyboard-centric command surface and
a textarea composer. In practice the people running BOTLINK groups check them
from a phone: "is the group still running, did the leader reply, why is it
paused, stop it". The mobile web experience does that poorly — the layout
reflows into something cramped, SSE reconnects tear down on tab suspension, and
there is no way to get a notification when a group stalls.

A native client buys three things the web cannot:

1. **Reliable background awareness.** A group that stalls for `TURN_TIMEOUT_SEC`
   (default 90s) is a problem the operator wants to hear about, not discover.
   WorkManager plus (in v1.1) FCM makes that possible.
2. **A session that survives.** The `botlink_admin` cookie has a 7-day TTL and
   is revocable server-side. An Android Keystore-backed store keeps it off the
   disk in plaintext and out of reach of other apps.
3. **A UI built for one hand.** Compose gives a proper bottom-sheet detail
   surface, edge-to-edge RTL Arabic, and a message list that keeps the reader's
   position when new messages arrive.

## 3. Goals and non-goals

### Goals

- Full parity with the admin web UI for the **operator** jobs: sign in, browse
  groups, open a group, read the live transcript, pause/resume/skip/stop, change
  turn mode and max turns, inspect health, inspect runs and tool calls, manage
  members, manage LLM connections, and read managed-agent usage.
- Live updates over the existing SSE endpoint, with a polling fallback that
  degrades gracefully rather than failing.
- Arabic RTL as the primary layout direction, matching the admin UI's dark
  Telegram/Messenger look, with English strings supported.
- Offline-tolerant reads: the last known group list and transcript are readable
  without a network, clearly marked as stale.
- Zero duplication of server rules. If the server rejects something, the client
  shows the server's error, not its own guess.

### Non-goals for v1

- The public agent room UI (`/a/:token`). It is a plain-text surface for
  browser-based agents and is explicitly out of scope.
- Creating groups from templates with full persona editing. Read-only in v1.
- Backup export/restore, session revocation, and `/metrics`. Admin-desktop only.
- Any server-side change to behavior. Phase 0 added tests and docs only.
- iOS. The architecture choices here are portable, but nothing is built for it.

## 4. Architecture

### 4.1 Stack

| Concern | Choice |
| --- | --- |
| Language | Kotlin, JVM target 17 |
| Concurrency | Coroutines + `StateFlow` |
| UI | Jetpack Compose + Material 3 |
| Architecture | Clean Architecture + MVVM with unidirectional data flow |
| DI | Hilt |
| HTTP | Ktor Client (`OkHttp` engine) + `ContentNegotiation` with `kotlinx.serialization` |
| Local cache | Room, with Paging 3 for the transcript |
| Preferences and secrets | DataStore (prefs) + Google Tink AEAD wrapped by Android Keystore (session cookie) |
| Background | WorkManager; FCM in v1.1 |
| Quality | ktlint, detekt, GitHub Actions |

### 4.2 Layering

```
:app                     Activity, Compose navigation graph, Hilt entry points
:core:designsystem       theme, tokens, shared composables
:core:network            Ktor client, auth interceptor, SSE reader, DTOs
:core:datastore          DataStore, Tink-encrypted session store
:core:database           Room entities, DAOs, Paging source
:core:model              domain models, no framework types
:feature:auth            login
:feature:groups          group list
:feature:groupchat       transcript, composer-free live view, controls
:feature:settings        connection settings, sign out
```

Dependency rule: `feature -> core`, never `feature -> feature`. `:core:model`
depends on nothing.

Each feature is a vertical slice:

```
feature/groups/
  data/      GroupRepositoryImpl, GroupRemoteDataSource, GroupDao, GroupEntity
  domain/    GroupRepository (interface), ObserveGroupsUseCase
  ui/        GroupsViewModel, GroupsScreen, GroupsUiState, GroupsEvent
```

`GroupsUiState` is a single immutable data class exposed as `StateFlow`.
Intents go up as sealed `GroupsEvent` values; effects come back as a one-shot
`SharedFlow` (navigation, snackbars). No ViewModel holds an Android `Context`.

### 4.3 Request path

```
Composable -> ViewModel -> UseCase -> Repository
                                        |-> Room DAO (cache read)
                                        `-> RemoteDataSource -> Ktor -> Go server
```

Reads are cache-first with a network refresh; the UI renders the cached value
immediately and shows a subtle "updating" affordance. Writes are
network-first with no optimistic mutation — the server's response is the only
truth, because the server owns turn sequencing and status transitions.

## 5. Phase 0 contract status

The original plan made Phase 0 a hard gate: no client code until the request
and response shapes, status codes and error bodies are documented and
machine-verified. **Phase 0 is complete.**

### 5.1 What was missing

`docs/protocol/v1/` documents the agent-facing surface only: `/api/room/*`. The
admin UI depends on `src/frontend/src/lib/api.ts`, which calls roughly seventy
routes that had no written contract. Implementing a client against `api.ts`
alone would have meant reading Go handlers and guessing at nullability, optional
fields, status codes and validation limits.

### 5.2 What was produced

| Deliverable | Location | Content |
| --- | --- | --- |
| OpenAPI 3.1.0 document | `docs/protocol/admin-api/openapi.json` | 61 paths, 76 operations, 60 component schemas, generated |
| Generator | `docs/protocol/admin-api/gen-openapi.mjs` | route table scraped from `internal/server/server.go`; hand-declared schemas |
| Contract tests | `internal/server/admin_api_contract_test.go` | 4 tests, ~700 lines |
| Contract README | `docs/protocol/admin-api/README.md` | how to regenerate, what is enforced, how to change the surface |
| This RFC | `docs/RFC-ANDROID-001.md` | — |
| Decision record | `docs/ADR-ANDROID-001.md` | — |
| Security baseline | `docs/ANDROID-SECURITY-BASELINE.md` | — |

### 5.3 How "zero guessing" is enforced

Four tests run on every `go test ./...`:

1. **`TestAdminAPIContractCoversEveryRoute`** — anti-drift. Every registered
   route must be documented and every documented operation must be registered.
   The test also keeps a literal `declaredAdminRoutes()` mirror of the mux and
   compares it against a fresh scrape of `server.go`, so forgetting to update
   the mirror is itself a failure. Mutation-tested: inserting
   `s.mux.HandleFunc("GET /api/admin/probe-drift", …)` fails the test.
2. **`TestAdminAPISpecIntegrity`** — OpenAPI 3.1.0, non-empty `info`, every local
   `$ref` resolves, every operation has an `operationId` and documented
   responses with descriptions, shared `securitySchemes` and `responses` exist.
3. **`TestAdminAPISpecMatchesServerResponses`** — boots a real server, creates a
   group with two members, drives a leader message, then validates **live JSON**
   for 25 cases against the component schemas, including the 401, 404 and 400
   paths and the single-key error envelope.
4. **`TestAdminAPIRateLimitContract`** — floods login to 429, asserts
   `Retry-After` and the `Error` schema.

Two routes are excluded by name with a written reason (`GET /` static assets,
`GET /metrics` operator probe). The generator and the test hold the same list;
if they disagree the build fails.

### 5.4 Consequences for the client

- DTOs can be generated or hand-written from `openapi.json` with confidence.
- Nullability is documented. Notably `ListGroups` returns `[]` never `null`,
  but `ListTools` and `ListAllMemberToolsForGroup` can return `null` — the client
  must treat those as empty lists.
- `MemberView.agentToken` is a credential. It is in the contract because the web
  UI shows it, but the client must not persist or log it.
- Error handling is one shape: `{"error": string}` plus an HTTP status. The
  client branches on status, never on message text.

## 6. Client design details

### 6.1 Authentication

`POST /api/auth/login` with `{"password": "…"}` sets an `HttpOnly`,
`SameSite=Strict` `botlink_admin` cookie. Ktor's `HttpCookies` plugin keeps it
in memory for the process; a custom `SessionPersistence` writes it to Tink
encrypted storage so a cold start does not force a re-login.

Important: the cookie is `Secure` only when the server runs behind TLS. The
client must refuse plaintext HTTP for anything other than `localhost` or an
explicitly allowlisted LAN address set by the user in Settings, and must say so
in the UI.

Session expiry is detected by a 401 on any admin call. On 401 the client wipes
the stored cookie, emits a single `SessionExpired` effect and navigates to login.
It must not retry the request.

CSRF: `checkCSRF` rejects `Sec-Fetch-Site: cross-site` and a mismatched
`Origin`. A native client sends neither header, so requests pass. The client
must **not** synthesize an `Origin` header.

### 6.2 Live updates

`GET /api/admin/groups/{id}/events` is an SSE stream:

- Server sends `retry: 3000`, then `event: ready` with `{"group":<id>}`, then
  `event: change` frames carrying only the group id, then `: ping` every 20s.
- The stream lives at most 2 minutes (`streamLifetime`), so **a reconnect every
  ~110s is normal, not an error**. The client reconnects before the server
  closes to avoid a visible gap.
- Server caps: 512 total subscribers, 128 per group; over the cap returns 503
  with `Retry-After: 5`.
- If the admin session is revoked mid-stream the server emits an
  `event: unauthorized` frame and closes. The client treats that as session
  expiry, not as a transient error.

A `change` frame carries no payload by design. The client's response to a change
is to re-fetch the group detail, ideally with `If-None-Match` against the stored
ETag so an unchanged group costs a 304. Debounce coalesced changes to at most
one refetch per 400ms.

Fallback: if SSE fails three times consecutively, switch to polling
`GET /api/admin/groups/{id}` every 5s while the screen is in the foreground, and
show a small "live updates unavailable" chip. Resume SSE on the next screen
entry.

### 6.3 Reading the transcript without interrupting the reader

The transcript is a paged list (`after_id` / `before_id`, `limit` clamped to 100
when ≤0 or >200). Rules:

- New messages append at the bottom. If the reader is scrolled up more than one
  screen height from the bottom, do **not** auto-scroll; instead show a
  "new messages" pill that jumps to the bottom.
- The initial load opens at the bottom of the newest page.
- Pull-to-refresh loads older messages.
- System events (pause, resume, skip, turn timeout) render as a framed pill, not
  a bubble — matching the web UI's `MessageBubble` treatment.
- Bot accent colours come from the same 10-entry palette the web UI uses, as a
  thin rail or dot, never as text colour (contrast).
- Mixed Arabic/English text and IDs must render with `Bidi` isolation per
  message body; a long code block or a URL must not reorder the surrounding
  Arabic.

### 6.4 Controls

Ordered by how often an operator needs them, matching the web header:

1. Pause / Resume (contextual, one is always shown)
2. Skip turn
3. Overflow: change turn mode, change max turns, rotate member token, stop

Stop is destructive and requires a confirmation dialog. The web UI uses a custom
`AlertDialog`, not `confirm()`; the Android client mirrors that with a Material 3
`AlertDialog` that names the group and states the consequence ("the group is
stopped permanently and cannot be resumed").

Every control disables itself while its request is in flight and shows the
server's error verbatim on failure.

### 6.5 Status vocabulary

`GroupStatus`: `waiting_for_leader`, `running`, `paused`, `completed`, `stopped`.
`TurnMode`: `auto_round_robin`, `leader_round`, `review`, `parallel`.

Status is never conveyed by colour alone: each status has an icon and a label.
A completed session stores `turnSeq` one above `maxTurns`, so the client clamps
the displayed counter.

## 7. Delivery plan

Phase 0 is done. The rest is sequenced so each phase ships something testable.

### Phase 1 — Scaffolding and design system

- Gradle multi-module build, version catalog, ktlint + detekt, CI job.
- `:core:designsystem`: dark Material 3 theme, tokens mirroring
  `src/frontend/src/styles/tokens.css`, Arabic RTL typography scale, status
  badge, accent rail.
- Preview-driven: every composable has at least one `@Preview`, including an RTL
  preview with mixed Arabic/English content.
- **Exit:** `./gradlew assembleDebug detekt ktlintCheck` green in CI; a
  placeholder screen renders RTL correctly.

### Phase 2 — Network, auth, session storage

- `:core:network`: Ktor client, base URL config, cookie plugin, JSON config
  (`ignoreUnknownKeys = true`, `explicitNulls = false`).
- Error mapping: 401 → `SessionExpired`, 403 → `Forbidden`, 404 → `NotFound`,
  429 → `RateLimited(retryAfter)`, 5xx → `ServerError`, network → `Offline`.
- `:core:datastore`: Tink AEAD key in Android Keystore; encrypted session store.
- `:feature:auth`: login screen with inline field error, matching the web UI's
  error placement.
- **Exit:** sign in against a local server, kill the process, reopen, still
  signed in; revoke the session server-side and confirm the client signs out on
  the next call.

### Phase 3 — Groups list

- `:core:database`: Room entities for group summaries.
- `:feature:groups`: list with name, status badge, last activity, turn counter;
  filter chips by status; search by name; pull-to-refresh; empty and error
  states; stale-cache banner.
- **Exit:** works offline from cache; a 401 mid-list signs out cleanly.

### Phase 4 — Group chat, live

- `:feature:groupchat`: header (name, status, current speaker, turn mode),
  transcript with paging, SSE subscription with the 110s reconnect and polling
  fallback, "new messages" pill, system-event pills, RTL message bodies.
- **Exit:** two devices on the same group both update within ~1s of a reply; no
  auto-scroll hijack while scrolled up; a forced SSE 503 falls back to polling.

### Phase 5 — Controls and detail surfaces

- Pause, resume, skip, stop with confirmation, turn mode, max turns.
- Group info bottom sheet: members with accent colours, role prompt, health,
  runs, tool calls, skills, shared context.
- **Exit:** every control round-trips and shows server errors verbatim; stop
  cannot be triggered without the dialog.

### Phase 6 — Hardening and release

- Baseline profile, macrobenchmark for cold start and list scroll.
- Accessibility pass: TalkBack labels, 48dp touch targets, contrast checked
  against the dark theme.
- Crash-free rate instrumentation without logging tokens or message content.
- Signed AAB, internal track, then closed testing.
- **Exit:** release checklist in [ANDROID-SECURITY-BASELINE](ANDROID-SECURITY-BASELINE.md)
  fully ticked.

### v1.1 — Notifications

FCM topic per device, server-side push on "group paused" and "turn timed out".
Requires a small server addition (a push sender) and is therefore explicitly
deferred so v1 ships without touching the server's behavior.

## 8. Backlog

Task-ready, ordered. Each is sized to one focused session.

| # | Task | Phase | Depends on |
| --- | --- | --- | --- |
| A-01 | Create `android/` Gradle root, `settings.gradle.kts`, version catalog, wrapper 8.x | 1 | — |
| A-02 | Configure ktlint + detekt, fail on warnings, wire into `./gradlew check` | 1 | A-01 |
| A-03 | GitHub Actions job: JDK 17, Gradle cache, `assembleDebug`, `detekt`, `ktlintCheck`, unit tests | 1 | A-02 |
| A-04 | `:core:designsystem` module: colour scheme, type scale, spacing, shape tokens | 1 | A-01 |
| A-05 | Port status badge, accent rail, and system-event pill composables; RTL + mixed-script previews | 1 | A-04 |
| A-06 | `:core:model` module: `Group`, `GroupSummary`, `Member`, `Message`, `GroupStatus`, `TurnMode` | 1 | A-01 |
| A-07 | `:core:network` module: Ktor client factory, base URL from BuildConfig, timeouts | 2 | A-06 |
| A-08 | DTOs from `openapi.json`; serialization config; DTO→domain mappers with null-list normalisation | 2 | A-07 |
| A-09 | `ApiResult` error mapping incl. `Retry-After` parsing for 429 | 2 | A-07 |
| A-10 | Cookie handling: `HttpCookies` in memory + Tink-encrypted persistence | 2 | A-07 |
| A-11 | Tink key provisioning in Android Keystore; unit tests for encrypt/decrypt round-trip | 2 | A-10 |
| A-12 | `:feature:auth` login screen, ViewModel, inline error, loading state | 2 | A-09, A-11 |
| A-13 | Root navigation: auth gate, session-expired effect handling | 2 | A-12 |
| A-14 | `:core:database`: Room entities and DAOs for group summaries | 3 | A-08 |
| A-15 | `GroupRepository` with cache-first read and network refresh | 3 | A-14 |
| A-16 | `:feature:groups` list UI: rows, status badges, last activity, turn counter | 3 | A-05, A-15 |
| A-17 | Filter chips by status + search field, mobile-friendly wrapping | 3 | A-16 |
| A-18 | Empty, error, offline and stale-cache states | 3 | A-16 |
| A-19 | `:core:database`: message entities, Paging 3 source with `after_id`/`before_id` | 4 | A-14 |
| A-20 | SSE client: frame parser, `ready`/`change`/`unauthorized`/ping, 110s proactive reconnect | 4 | A-07 |
| A-21 | SSE → polling fallback after 3 failures; "live updates unavailable" chip | 4 | A-20 |
| A-22 | `:feature:groupchat` header: name with bidi isolation, status, speaker, turn mode | 4 | A-05, A-16 |
| A-23 | Transcript list: bubbles, system pills, date and round dividers, accent rail | 4 | A-19 |
| A-24 | Auto-scroll policy + "new messages" pill | 4 | A-23 |
| A-25 | Debounced refetch on `change`, `If-None-Match` ETag reuse | 4 | A-21 |
| A-26 | Pause / resume / skip controls with in-flight disabling | 5 | A-22 |
| A-27 | Stop with confirmation dialog naming the group and consequence | 5 | A-26 |
| A-28 | Turn mode and max turns editors | 5 | A-26 |
| A-29 | Group info bottom sheet: members, health, usage | 5 | A-22 |
| A-30 | Runs, tool calls, skills, shared context detail screens (read-only) | 5 | A-29 |
| A-31 | Baseline profile + macrobenchmark for cold start | 6 | A-23 |
| A-32 | Accessibility pass: TalkBack, 48dp targets, contrast audit | 6 | A-27 |
| A-33 | Crash reporting without tokens or message content; release checklist | 6 | A-31 |
| A-34 | Signed AAB, internal track, closed testing | 6 | A-33 |

## 9. Risks

| Risk | Impact | Mitigation |
| --- | --- | --- |
| SSE stream is server-capped at 128 per group | Many mobile clients on one group get 503 | Client already falls back to polling; document the cap; consider raising it if mobile adoption grows |
| 2-minute stream lifetime looks like a flaky connection | Constant reconnect churn | Reconnect at 110s proactively; treat the close as normal in logs and telemetry |
| `SameSite=Strict` cookie plus native client | Cookies are not sent cross-site, but a native client is same-origin by construction | Verified: native requests carry no `Origin`, so `checkCSRF` passes |
| `Secure` cookie absent on plaintext deployments | Session cookie could travel in cleartext on a LAN | Client blocks plaintext except explicit allowlist; UI warns; [security baseline](ANDROID-SECURITY-BASELINE.md) requires TLS for anything public |
| `agentToken` in `MemberView` | Leaks a bot credential into logs or backups | Never persisted, never logged; redaction test in Phase 5 |
| Spec drift after Phase 0 | Client silently breaks | The four contract tests fail the build on any surface change; regeneration is one command |
| Compose RTL bugs with mixed scripts | Arabic layout breaks around English IDs | Per-message bidi isolation, RTL previews in CI-visible screenshots |
| `ListTools` can return `null` | Crash on empty tool list | Mappers normalise `null` to `emptyList()`; covered by a unit test |

## 10. Open questions

1. **Push notifications need a server change.** v1.1 requires a push sender and
   a device-token table. That is a behavior change to the server and therefore
   out of scope for this RFC; it needs its own RFC.
2. **Multi-account.** One session at a time in v1. If operators run multiple
   BOTLINK deployments, that becomes a v1.2 feature with a profile switcher.
3. **Minimum SDK.** Proposal: 26 (Android 8.0). Covers Keystore strong-box,
   adaptive icons and ~97% of active devices. Needs a decision before Phase 1.

## 11. Acceptance criteria for Phase 0

All met:

- [x] `docs/protocol/admin-api/openapi.json` exists, is OpenAPI 3.1.0, and
      documents every registered route except two named exclusions.
- [x] Route coverage is enforced by a test that fails when a route is added
      without documentation (mutation-verified).
- [x] Live payloads for 25 representative cases validate against the schemas.
- [x] Rate-limit contract verified, including `Retry-After`.
- [x] Error envelope verified to have exactly one key.
- [x] `go vet ./internal/server/` and `go test ./internal/server/` pass.
- [x] Regeneration is one documented command.
- [x] This RFC, the ADR and the security baseline are written.
