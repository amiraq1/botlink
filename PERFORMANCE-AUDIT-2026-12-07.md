# BOTLINK — Performance Audit (2026-12-07)

Round 2. Round 1 is recorded in [`docs/PERFORMANCE.md`](docs/PERFORMANCE.md) and is treated as the
baseline: lazy routes, chunk splitting, `minify: "oxc"`, gzip, immutable `/assets` caching,
ETag/304 on two API groups, SQLite PRAGMAs and indexes are **not** re-done here.

## خلاصة عربية

أكبر ثلاثة مكاسب في هذه الجولة:

1. **ضغط مسبق للملفات أثناء البناء** بدل ضغطها في كل طلب: بايتات أقل بنسبة 12% على كل مسار
   (‎−17 KB على غرفة الوكيل)، واستهلاك أقل لكل طلب (‎−89% تخصيصات، ‎−31% زمن في القياس المرجعي).
2. **عزل خطوط الإدارة**: غرفة `/a/$token` لم تعد تطلب خط Figtree (‎27,676 بايت)، وأصبحت خطوط
   العرض/المتن تُحمَّل فقط مع حزمة الإدارة.
3. **إعدادات React Query المناسبة لـ SSE**: إيقاف إعادة الجلب عند التركيز أثناء البث، وإيقاف
   الاستعلامات الدورية في تبويب مخفي (‎−24 طلباً في الدقيقة لكل مجموعة مفتوحة).

أيضاً: إصلاح حقيقي للخطوط — كان `.woff2` يُخدَم بـ `application/octet-stream` على أي مضيف بلا
`/etc/mime.types` (ويندوز)، و`nosniff` يمنع تحميله. وأضيف ETag وحماية CI لميزانية الحزمة.

---

## 1. How this was measured

Same machine for every number: Windows 11, i7-1255U, 12 threads, Go 1.27.4, Node 24.22.2,
pnpm 10.26.1, production Vite build.

Deterministic evidence is primary — byte counts, request counts, query plans, allocation volume.
Wall-clock numbers are **best-observed** and are labelled as such; this host is contended and the
round-1 report documents 2–10× variance between identical runs.

**Not measured (stated as a limitation, not a pass):**

- Lighthouse / PageSpeed Insights on mobile and desktop ×3, median. No Lighthouse install and no
  publicly reachable build were available in this environment, and adding Puppeteer to the repo to
  run it locally would have changed the dependency set. Reuse the commands in §7 on a staging host.
- Real-browser CLS / LCP traces. The one layout-affecting change (document `lang`/`dir`) was
  verified by reading the code path only (see §4).
- `go test -race` — not runnable on this Windows host (`cgo: C compiler "gcc" not found`). CI runs
  it on ubuntu; no concurrency code was touched in this round.

---

## 2. Before / after

### 2.1 Frontend bytes per cold route (gzip)

`before` = gzip level 1 over the pre-change import graph (what the Go server produced on the fly at
`gzip.BestSpeed`). `after` = gzip level 9 over the post-change graph (what
`scripts/precompress.mjs` writes and the server serves verbatim).

| Route (JS + the CSS it loads) | Before | After | Δ |
| --- | ---: | ---: | ---: |
| shared graph (`index` + runtime + react + tanstack + lucide + shared CSS) | 128,801 B | 112,372 B | **−12.8 %** |
| `/a/$token` (public agent room) | 140,764 B | 123,724 B | **−12.1 %** (−17,040 B) |
| `/admin/g/$id` (group chat) | 198,365 B | 174,247 B | **−12.2 %** (−24,118 B) |

Footnotes, so the rows are not read as a bigger win than they are:

- The `/a/$token` row counts JS + CSS only. The room also **stopped requesting** the Figtree face
  (27,676 B) that its reply textarea pulled in through `font-body`; that face now loads only with
  the admin chunk.
- The admin row includes the 708 B (279 B gzip) admin-only stylesheet, which used to be part of the
  shared CSS. The shared stylesheet itself went 66,392 B → 65,685 B raw, 12,412 B → 12,249 B gzip.

### 2.2 Static asset pipeline

| Measurement | Before | After |
| --- | ---: | ---: |
| Entry chunk over the wire (`index-*.js`, gzip client) | 3,490 B (level 1, chunked) | **3,320 B** (level 9, `Content-Length`) |
| Compression work per asset request (benchmark) | 231 µs, 102,325 B/op, 74 allocs/op | **159 µs, 10,893 B/op, 69 allocs/op** |
| `.woff2` `Content-Type` on a host without `/etc/mime.types` | `""` → sniffed `application/octet-stream` | **`font/woff2`** |
| `ETag` on `/assets/*` and the SPA shell | absent | `"<size>-<mtime>"`, `If-None-Match` → `304` |
| `Vary: Accept-Encoding` on precompressed assets | n/a | single header (deduplicated) |

Verified end-to-end against the real `dist` with `curl` (see §7): gzip client gets
`Content-Encoding: gzip` + `Content-Length`, identity client gets the raw 7,862 B file, `Range:
bytes=0-99` → `206` with 100 plain bytes, `If-None-Match` → `304` with 0 bytes, font →
`font/woff2` + one-year immutable cache.

The `.woff2` finding is a correctness bug, not only a perf one: `mime.TypeByExtension(".woff2")`
returns `""` on this Windows host, so the server sniffed the file and sent
`application/octet-stream`, which `X-Content-Type-Options: nosniff` makes the browser refuse. Self
-hosted fonts only ever loaded on hosts that had a system MIME table.

### 2.3 React Query behaviour (deterministic request counts)

| Scenario | Before | After |
| --- | ---: | ---: |
| Group chat open, SSE healthy, window regains focus | 1 group `GET` per focus | **0** |
| Group chat open, tab hidden, per minute | 24 polls (agent-runs 12 + health 6 + usage 6) | **0** |
| Same query remounted within 30 s | 1 `GET` | **0** (`staleTime`) |
| Groups list (no stream) regains focus | 1 `GET` | 1 `GET` (unchanged) |

Defaults live in `src/frontend/src/lib/queryClient.ts` and are covered by
`queryClient.test.ts`. Screens without a stream keep their focus refetch.

### 2.4 SQLite — plans at production size (no change required)

`TestQueryPlansUseIndexesAtScale` builds **50 groups × 5 members × 500 messages (25,000 messages)**
and runs `EXPLAIN QUERY PLAN` on the three hot reads. Measured plans:

```
list groups
  SCAN g
  SEARCH m USING INDEX idx_members_group_mock (group_id=?) LEFT-JOIN
  CORRELATED SCALAR SUBQUERY 1
  SEARCH msg USING COVERING INDEX idx_messages_group (group_id=?)
  USE TEMP B-TREE FOR ORDER BY

detail page (before cursor)
  SEARCH messages USING INDEX idx_messages_group (group_id=? AND id<?)

detail page (after cursor)
  SEARCH messages USING INDEX idx_messages_group (group_id=? AND id>?)

room recent messages
  CO-ROUTINE recent
  SEARCH messages USING INDEX idx_messages_group (group_id=?)
  SCAN recent            <-- the materialized 100-row subquery, not the table
  USE TEMP B-TREE FOR ORDER BY

message count
  SEARCH messages USING COVERING INDEX idx_messages_group (group_id=?)
```

No index was added: every access path is already an index search, the `SCAN g` is the 50-row
`groups` table, and `GROUP BY g.id` forces the temp B-tree for `ORDER BY g.updated_at`. Adding
indexes here would cost write amplification for zero read benefit, so nothing was changed. The test
now fails CI if a future query drops an index.

PRAGMAs, read-pool size (`clamp(NumCPU, 4, 16)`), `busy_timeout=5000`, `synchronous=NORMAL` and the
`MAX(id)` gate that makes `PruneOldMessages` do nothing on an idle tick were re-read and left as
found in round 1.

---

## 3. Implemented (ordered by measured gain ÷ cost)

| # | Change | Files | Evidence |
| --- | --- | --- | --- |
| 1 | Build-time gzip (level 9) + serve the sibling | `scripts/precompress.mjs`, `internal/server/static_assets.go`, `internal/server/server.go`, `src/frontend/package.json` | −12 % bytes per route; −89 % B/op and −31 % best-observed time per asset request; `BenchmarkStaticAssetPrecompressed` vs `BenchmarkStaticAssetOnTheFly` |
| 2 | Admin-only font stylesheet | `src/frontend/src/index.css`, `src/frontend/src/styles/fonts-admin.css`, `AdminGate.tsx` | room graph no longer references the faces; Figtree 27,676 B off the room |
| 3 | QueryClient defaults for SSE screens + no hidden-tab polling | `lib/queryClient.ts`, `main.tsx`, `hooks/useAdminQueries.ts` | table §2.3, `queryClient.test.ts` |
| 4 | Pinned content types for static assets | `internal/server/static_assets.go` | `TestStaticPinsFontAndImageContentTypes`; `.woff2` → `font/woff2` |
| 5 | Stat ETag + `If-None-Match` on static responses | `internal/server/static_assets.go` | `TestStaticServesPrecompressedGzipSibling`, `TestStaticSPAFallbackETag304` |
| 6 | Route-level bundle budget in CI | `scripts/check-bundle-size.mjs`, `package.json`, `.github/workflows/ci.yml` | `pnpm budget` prints 109.7 / 120.8 / 148.8 KiB and fails the build on growth |
| 7 | Query-plan regression test at 50×5×500 | `internal/store/query_plan_test.go` | §2.4 |
| 8 | `theme-color` meta | `src/frontend/index.html` | viewport was already correct; the page now declares its white surface |

Every item is a separate commit so it can be reverted alone. Security headers, CSP, rate limits,
`expectedTurnSeq` logic, sanitization, token hiding and SSE semantics were not touched.

---

## 4. Checked and already correct (no change)

- **`lang` / `dir` are dynamic.** `AdminGate.tsx` (`useAdminDocumentMode`) sets `dir="rtl"`
  `lang="ar"` plus the `.dark` class in `useLayoutEffect` before paint and restores the previous
  values on unmount, so the public room stays LTR. `index.html`'s `lang="en"` is the right default
  for that room. No CLS is introduced because the app is client-rendered and the attributes change
  before the first painted frame.
- **Fonts are already self-hosted** as woff2 with an Arabic-only `unicode-range` subset (no CDN, so
  the CSP is untouched). The defect was scope, not hosting: they were in the shared stylesheet.
- **Compression skip rules** (`SSE`, `HEAD`, `Range`, already-compressed assets) are still in force;
  the precompressed path only adds a branch in front of them.
- **`index.html` / SPA fallback `no-cache`** and the missing-hashed-asset `404` are unchanged and
  re-verified by `static_test.go` and `curl`.
- **Server timeouts** (15 s read/write, 10 s header, 60 s idle) stay: live SSE uses per-write
  `http.ResponseController` deadlines, so tightening them would break streams and nothing was
  measured to gain.
- **No unused dependencies.** `lucide-react` is imported by 33 modules (one shared
  `createLucideIcon` chunk, 7.4 KiB gzip); the four `@radix-ui/*` packages are all imported by
  `components/ui/*`. Nothing to remove.

---

## 5. Rejected (with the reason)

| Candidate | Why it was rejected |
| --- | --- |
| Server-render the agent room's `STATUS:` headline | Duplicates the React status contract in a Go template (two sources of truth for a behaviour the tests pin), and the shell is already 513 B gzip while the state itself needs the same 4-query read. Gain not measurable without a lab run; risk is real. |
| Move compression to Caddy | Caddy is optional (https profile only). The binary must stay correct behind Railway, Fly and plain `docker run`. Precompression inside the image works in every deployment; a proxy-only optimisation would regress the default path. |
| `incremental_vacuum` / `auto_vacuum` | Cannot be measured without a production-sized database: `freelist_count` depends on real delete history, and changing `auto_vacuum` requires a full `VACUUM`. Guessing here could rewrite a live DB for no proven gain. |
| More `manualChunks` splitting (per-icon lucide, per-route CSS) | Current shared chunks are already cacheable and small (lucide 7.4 KiB gzip shared by every route); finer splitting fragments the long-lived cache and adds requests. No measured byte win. |
| Raise `staleTime` further / disable polling entirely | Would make a dropped SSE connection invisible to the user. 30 s + the existing 2.5 s/15 s fallback keeps recovery. |
| Drop `@radix-ui/react-switch` etc. | All four are imported; removing them would mean rebuilding the UI primitives. Zero bytes saved. |

---

## 6. Proposals that need an owner decision

1. **HTTP p95 in `/metrics`.** Per-bot reply latency already exposes p95; there is no
   request-latency histogram. Adding one costs a mutex or atomic per request on the hot path, so it
   should be shipped deliberately — and only after measuring that cost on the target host. Proposed
   shape: a fixed 8-bucket histogram keyed by route class (static, api, sse), exported next to the
   existing gauges.
2. **DB free-space report.** A one-off admin endpoint (or a `botlink dbstats` command) that prints
   `freelist_count × page_size` plus the file size, so the decision about `incremental_vacuum` is
   based on the owner's real database instead of a guess.
3. **`encode zstd gzip` in the sample Caddyfile** for the https profile. zstd saves another ~10–15 %
   on JS for supporting browsers, but only when Caddy is actually in front, and it must be paired
   with `Vary` so the precompressed gzip path is not double-encoded.
4. **Core Web Vitals collection on a staging deployment** (web-vitals → `/metrics` or a log line).
   Needed before claiming any LCP/CLS/INP improvement; this round only proves byte, request and
   allocation reductions.
5. **Lighthouse budget in CI** (Lighthouse CI against a built server on ubuntu) once the owner
   accepts the extra CI minutes.

---

## 7. Reproducing

```sh
# Byte graphs (fails on regression, also run in CI)
pnpm install
pnpm build            # vite build + scripts/precompress.mjs
pnpm budget

# Route bytes at gzip level 1 vs 9 (before/after shape)
node scratchpad/route-size.mjs   # local helper, git-ignored

# HTTP layer
gofmt -l cmd internal
go vet ./...
go test ./internal/server -run 'TestStatic' -count=1 -v
go test -bench='BenchmarkStatic' -benchmem -benchtime=300x -run=NoSuchTest ./internal/server

# Serve the real dist and inspect headers
go build -o /tmp/botlink ./cmd/server
BOTLINK_DEV=1 ADMIN_PASSWORD=local-audit-password PORT=18080 \
  FRONTEND_DIST_DIR=./src/frontend/dist /tmp/botlink &
A=$(ls src/frontend/dist/assets | grep '^index.*\.js$' | head -1)
curl -sI -H 'Accept-Encoding: gzip' "http://127.0.0.1:18080/assets/$A"
curl -sI "http://127.0.0.1:18080/assets/fonts/Figtree.woff2"
curl -s -o /dev/null -w '%{http_code} %{size_download}\n' -H 'Range: bytes=0-99' \
  "http://127.0.0.1:18080/assets/$A"

# SQLite plans at 50 groups × 5 members × 500 messages
go test ./internal/store -run TestQueryPlansUseIndexesAtScale -count=1 -v

# Store / handler benchmarks
go test -bench=. -benchmem -benchtime=20x -run=NoSuchTest ./internal/store ./internal/server

# Full gates
gofmt -l cmd internal && go vet ./... && go test ./...
pnpm typecheck && pnpm check && pnpm test && pnpm build && pnpm budget
```

### Known check caveat on this checkout

`pnpm check` (Biome) reports formatter errors for files this round did not touch, because the
Windows working copy has CRLF endings while the repository stores LF (`.gitattributes` only pins
`*.go`). `biome check --formatter-enabled=false` on the changed files is clean, and CI checks out
LF. This is an environment artefact, not a regression from this round.
