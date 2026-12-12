# BOTLINK Admin API — contract source of truth

This directory holds the machine-readable contract for every HTTP surface the
BOTLINK server exposes, except the ones listed under
[Out of contract](#out-of-contract).

| File | Purpose |
| --- | --- |
| `openapi.json` | OpenAPI 3.1.0 document. Generated — never hand-edited. |
| `gen-openapi.mjs` | Generator: route table from `internal/server/server.go` + hand-declared schemas. |
| `README.md` | This file. |

The contract exists so a second client (the native Android app in `android/`)
can be written without guessing a single request shape, response shape, status
code or error body. The Go test suite enforces that promise — see
[Enforcement](#enforcement).

## Regenerating

```bash
node docs/protocol/admin-api/gen-openapi.mjs
```

The script reads `internal/server/server.go`, scrapes every
`s.mux.HandleFunc("<pattern>"` registration, and looks each one up in its `ops`
map. A route with no entry is printed to stderr and the process exits non-zero,
so a new handler cannot be added without a contract decision.

Output goes to `openapi.json` in this directory. Commit it together with the
change that altered the surface.

## What the document covers

- **61 paths, 76 operations, 60 component schemas.**
- Tags: `Health`, `Auth`, `Public room`, `Groups`, `Members`, `Runs and turns`,
  `Policies`, `Templates`, `Personas`, `Tools`, `Managed agents`,
  `Agent runs`, `LLM connections`, `Operations`.
- Security: a single `adminSession` cookie scheme (HMAC-signed, `HttpOnly`,
  `SameSite=Strict`). `GET /healthz`, `POST /api/auth/login` and
  `GET /api/auth/me` declare `security: []`; the public room endpoints
  (`/api/room/{token}*`) are authorized by the unguessable path token instead
  of a session and also declare `security: []`.
- Shared responses: `Unauthorized` (401), `Forbidden` (403), `BadRequest`
  (400), `NotFound` (404), `RateLimited` (429, carries `Retry-After`),
  `ServiceUnavailable` (503).
- Errors are always exactly `{"error": "<message>"}` — one key, no code field.
  Clients must branch on the HTTP status, not on the message text.

### Values that are secrets

`MemberView.agentToken` and `RoomState` token material are credentials. A client
must keep them in memory only for the lifetime of the screen that shows them and
must never write them to logs, crash reports, analytics or disk.

## Out of contract

Two registered routes are deliberately excluded. Both are listed in
`outOfContractRoutes` in `internal/server/admin_api_contract_test.go` and in
`OUT_OF_CONTRACT` in `gen-openapi.mjs`, with a reason; the test fails if the two
lists disagree, and fails if an excluded route is also documented.

| Route | Why |
| --- | --- |
| `GET /` | Static frontend assets. The Android client is a separate binary and never fetches them. |
| `GET /metrics` | Operator-only Prometheus probe behind a bearer token. Not reachable by a normal client. |

## Enforcement

Four tests in `internal/server/admin_api_contract_test.go` keep the document
honest. They run as part of `go test ./...`, so they are part of the normal
build.

| Test | What it proves |
| --- | --- |
| `TestAdminAPIContractCoversEveryRoute` | Every registered route is documented, every documented operation is registered, and the hand-written `declaredAdminRoutes` mirror still matches a fresh scrape of `server.go`. This is the anti-drift gate. |
| `TestAdminAPISpecIntegrity` | The document is OpenAPI 3.1.0, has `info.title`/`version`/`description`, every local `$ref` resolves, every operation has an `operationId` and at least one documented response with a description, and the shared `securitySchemes`/`responses` components exist. |
| `TestAdminAPISpecMatchesServerResponses` | Boots a real server, creates a group with two members, drives a leader message, then validates **live** JSON for 25 request/response cases against the component schemas. Also asserts the error envelope has exactly one key. |
| `TestAdminAPIRateLimitContract` | Floods `POST /api/auth/login` until it returns 429 and asserts `Retry-After` is present and the body matches the `Error` schema. |

Mutation-tested: adding a `s.mux.HandleFunc("GET /api/admin/probe-drift", …)`
line to `server.go` makes `TestAdminAPIContractCoversEveryRoute` fail, which is
the intended behaviour.

## Changing the surface

1. Change the Go handler and register the route.
2. Add or edit the operation in `gen-openapi.mjs` (`ops["METHOD /path"]`) and,
   if the payload changed, the matching entry in `schemas`.
3. Add the route to `declaredAdminRoutes()` in the contract test if it is new.
4. Regenerate: `node docs/protocol/admin-api/gen-openapi.mjs`.
5. Add a live-payload case to `TestAdminAPISpecMatchesServerResponses` for any
   new response shape.
6. `go test ./internal/server/ -run TestAdminAPI`.
7. Commit the handler, the generator change, the regenerated `openapi.json` and
   the test together.

## Relation to Protocol v1

`docs/protocol/v1/` documents the **agent-facing** protocol: the endpoints a
running bot calls (`/api/room/*`) and the turn contract it follows. That is the
wire protocol between BOTLINK and an LLM agent.

This directory documents the **human-facing** admin and room API that the web
admin UI (`src/frontend/src/lib/api.ts`) and the future Android client call.
The two overlap only on `/api/room/{token}` and `/api/room/{token}/reply`, which
appear in both and are described here from the client's point of view.
