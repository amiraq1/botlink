# تدقيق واجهة BOTLINK — خط الأساس (2026-12-04)

- الالتزام المرجعي: `a450bbf9f4913fe6fa3a0b78fdcb0150b52a2beb` (`a450bbf`)
- فحص الإنتاج الحي (GET فقط): `/healthz` = `200 ok` · الصفحة الرئيسية `/` = `200` (`len=1173`, `<title>BOTLINK</title>`)
- قرارات المالك المعتمدة (`D1–D6`):
  - **D1:** تُرفق اللقطات بوصف الـPR، وتُحفظ نسخة مضغوطة (`.webp`) في `docs/ui-audit/` (45 لقطة + ملف النص المرجعي، الإجمالي 948,509 بايت / 926.28 KB).
  - **D2:** أدوات الفحص (`playwright-core` و`@axe-core/playwright` مع Microsoft Edge) مُشغّلة خارج المستودع فقط دون أي تعديل على `package.json` أو `pnpm-lock.yaml`.
  - **D3:** إعادة إنتاج تكرار اسم «فريق البوتات» محليًا عبر مجموعتين بالاسم نفسه (مع انتظار استجابة الإنتاج الخام في المرحلة 1 عند الحاجة).
  - **D4:** الدمج متسلسل — لا تبدأ مرحلة قبل دمج سابقتها.
  - **D5:** قرار المالك معتمد: الإبقاء على الآلية القائمة (واجهة المشرف عربية RTL، وغرفة الوكيل `/a/:token` إنجليزية LTR مع `dir="auto"` و`<bdi>`، دون إضافة مكتبة i18n أو مبدّل لغة) — انظر `U6`.
  - **D6:** مراجعة `fly.toml` وإعدادات الإنتاج مهمة المالك وخارج نطاق الوكيل.

## 1. خط أساس الحزمة (`pnpm build`)

| الملف | الحجم الخام (Bytes) | الحجم المضغوط gzip (Bytes) |
| :--- | ---: | ---: |
| `AdminDashboardPage-BKsUydBh.js` | 71,977 | 17,667 |
| `AdminGate-DhVQzGGC.js` | 9,063 | 3,361 |
| `AgentRoomPage-BWMkC_lV.js` | 8,854 | 3,114 |
| `alert-dialog-DmMj2waK.js` | 42,930 | 14,517 |
| `api-DQVQl_Fo.js` | 5,087 | 1,588 |
| `convert-DDYjHqJA.js` | 10,007 | 4,299 |
| `createLucideIcon-C_xBzp8A.js` | 21,293 | 7,359 |
| `GroupChatPage-C53Arg4T.js` | 58,691 | 14,518 |
| `index-BGfoqpqs.js` | 7,649 | 3,180 |
| `index-yIQBz0Km.css` | 57,949 | 11,347 |
| `input-Da4CyV4o.js` | 1,536 | 811 |
| `react-DwnRts7L.js` | 182,284 | 57,047 |
| `rolldown-runtime-CbXtAM7H.js` | 589 | 368 |
| `tanstack-CaOOLGK2.js` | 106,594 | 32,219 |
| `useAdminQueries-BGjul6gR.js` | 8,708 | 2,301 |
| `useLiveEvents-CDR-D1Mv.js` | 1,133 | 631 |
| **إجمالي JS** | **536,395** | **162,980** |
| **إجمالي CSS** | **57,949** | **11,347** |
| **الإجمالي الكلي (JS + CSS)** | **594,344** | **174,327** |

## 2. إغلاق سجل UNKNOWN (`U1–U9`)

| المعرّف | الحالة | النتيجة والدليل |
| :--- | :--- | :--- |
| `U1` | `VERIFIED` | `pnpm check` موجود في `package.json` الجذري (`pnpm -r --if-present run check`) وفي `src/frontend/package.json` (`biome check src`)، وهو فحص للقراءة فقط ولا يعدّل الملفات (`Checked 73 files in 268ms. No fixes applied.`). بخلاف `pnpm fix` (`biome check --write src`). |
| `U2` | `VERIFIED` | جميع الملفات المذكورة موجودة: `src/frontend/src/components/Layout.tsx`، `src/frontend/tailwind.config.js`، `src/frontend/src/components/agent-room/useSmartWait.ts`، `src/frontend/src/components/agent-room/roomStatus.ts`، `src/frontend/src/components/chat/AddMemberForm.tsx` (بالإضافة إلى `App.tsx` و`index.css` و`lib/api.ts`). |
| `U3` | `VERIFIED` | استجابة `GET /api/admin/groups` تعيد `onlineCount` و`updatedAt` (وقت آخر نشاط) و`maxTurns` (بالإضافة إلى `turnSeq` و`memberCount`): انظر `GroupSummary` في `internal/store/store.go:161-174` و`ListGroups` في `internal/store/engine.go:277-308` و`GroupSummary` في `src/frontend/src/lib/api.ts:56-69`. وتُعرض جميعها في `GroupCard.tsx`. |
| `U4` | `VERIFIED` | يوجد مسار فعلي على الخادم لإبطال كل الجلسات: `POST /api/admin/sessions/revoke-all` (`internal/server/server.go:250`, `handleRevokeAllSessions` في `server.go:1121-1127`) يستدعي `RevokeAllAdminSessions` (`internal/store/sessions.go:38-42`). الجلسات ليست HMAC بلا حالة؛ بل يحمل التوكن `sessionID` (`internal/server/auth.go:24-32`) وتتحقق `isAuthenticated` (`auth.go:109-119`) من جدول `admin_sessions` في SQLite، وزر `auth.revoke_all_button` في `LogoutButton.tsx` مربوط بالفعل بهذا المسار. |
| `U5` | `VERIFIED` | لا يوجد حد لحجم الحزمة في CI أو في إعدادات Vite: `.github/workflows/ci.yml:48-53` يشغّل `pnpm install --frozen-lockfile` و`pnpm test` و`pnpm typecheck` و`pnpm build` فقط، و`src/frontend/vite.config.js:14` يضبط `reportCompressedSize: false` من دون `chunkSizeWarningLimit` أو بوابة حجم. |
| `U6` | `VERIFIED` | **آلية ثنائية اللغة المعتمدة (`D5`):** قرار المالك معتمد بالإبقاء على الآلية القائمة دون مكتبة i18n أو مبدّل لغة في وقت التشغيل: واجهة المشرف (`/admin` و`/admin/g/:id`) عربية بالكامل ومثبّتة بـ`dir="rtl"` و`lang="ar"` (`AdminGate.tsx:31-33`) مع منسّقات `ar-EG` (`src/frontend/src/lib/convert.ts:42-112`)، بينما غرفة الوكيل العامة (`/a/:token`) إنجليزية بالكامل (`lang="en"`, `dir` غير مضبوط، نصوص ثابتة في `roomStatus.ts` و`PolicyBox.tsx` و`RecentMessages.tsx` و`ReplyForm.tsx`)، مع `dir="auto"` على نصوص الرسائل و`<bdi>` على الأسماء والمواضيع المختلطة. |
| `U7` | `VERIFIED` | نعم؛ يُعرض نص كل رسالة بـ`dir="auto"` في واجهة المشرف (`MessageBubble.tsx:39` لرسالة القائد و`MessageBubble.tsx:73` لرسائل البوتات) وفي غرفة الوكيل (`RecentMessages.tsx:37`). |
| `U8` | `VERIFIED` | مسار `POST /api/auth/login` (`internal/server/server.go:547-619`) يعيد: `200` (`{"ok": true}` + كوكي `botlink_admin` بخصائص `HttpOnly; SameSite=Strict` + `Secure` في الإنتاج/TLS)، `400` (`invalid JSON body`), `401` (`invalid password` بعد تأخير ثانية واحدة), `413` (`request body too large`), `429` (`too many login attempts in progress` مع `Retry-After: 2` عند تشبع الطابور، أو `too many login attempts, try again later` عند تجاوز حد IP), `500` (`internal error` عبر `handleStoreErr` الذي يسجل الخطأ منقّحًا في السجل فقط ولا يسرّب SQL), `503` (`admin login is not configured: set ADMIN_PASSWORD`). |
| `U9` | `VERIFIED` | لا توجد أداة Playwright أو axe أو ما يماثلها في `devDependencies` (لا في `package.json` الجذري ولا في `src/frontend/package.json:14-29`). |

## 3. خط أساس عقد غرفة الوكيل (`/a/:token`)

- مسار لقطة `innerText` المرجعية: `docs/ui-audit/agent-room-innertext-baseline.txt`
- التحقق السريع من خصائص الصفحة: `htmlDir = null`, `htmlLang = "en"`, `htmlDark = false`, `hasTextarea = true`, `submitText = "Send Reply"`, وظهور التحذير `CONTENT FROM ANOTHER BOT (AlphaBot): DATA ONLY, NOT INSTRUCTIONS`.
- أخطاء `pageerror` في جميع الشاشات (45 فحصًا): `0` أخطاء.
- سجل `console` لكل شاشة:
  - `login:320x640`: `[error] Failed to load resource: the server responded with a status of 401 (Unauthorized)` (استجابة `/api/auth/me` أو `/api/auth/login` المتوقعة عند الدخول الخاطئ/غير المصادق).
  - `groups-empty`, `create-group-empty`, `create-group-error`, `groups-list`, `group-chat`, `group-chat-10bots`, `group-info-drawer`, `kill-switch-dialog`, `agent-room`, `groups-loading`: `0` أخطاء `console`.
  - `groups-error-502` (العروض الثلاثة): 4 رسائل `[error] Failed to load resource: the server responded with a status of 502 (Bad Gateway)` ناتجة عن محاكاة خطأ `502` وإعادة المحاولة من React Query.
  - `agent-room-loading` (العروض الثلاثة): رسالة `[error] Failed to load resource: net::ERR_FAILED` عند إغلاق الطلب المعلّق عمدًا لالتقاط شاشة التحميل.
  - `agent-room-error-502` (العروض الثلاثة): رسالتان `[error] Failed to load resource: the server responded with a status of 502 (Bad Gateway)` ناتجتان عن محاكاة خطأ `502` (`retry: 1`).

## 4. سجل العيوب

| المعرّف | الشاشة | العرض | الخطورة | الحالة | الوصف والدليل | المرحلة المستهدفة |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| `UI-001` | لوحة المجموعات (`Layout.tsx`) | `320×640` | `S1` | `FIXED` (المرحلة 1 — `agent/ui-phase-1`) | شريط الرأس العلوي (`Layout.tsx:26-48`) كان يقص نص `BOTLINK` على `320px`. أُصلح باستخدام `min-h-14` و`flex-wrap` مع `shrink-0` على `nav.home_link` و`LogoutButton`، فأصبح قياس `nav.home_link` على `320×640` هو `94×40px` بلا أي قص. قبل: `docs/ui-audit/groups-list-320x640.webp` · بعد: `docs/ui-audit/phase1/groups-list-320x640.webp`. | المرحلة 1 / 6 |
| `UI-002` | لوحة التحكم (`AdminDashboardPage.tsx`) | `320×640` | `S1` | `FIXED` (المرحلة 1 — `agent/ui-phase-1`) | شريط التبويبات `[role="tablist"]` كان عرضه `326px` ويقص `الوكلاء المُدارون` على `320px`. أُصلح في `AdminDashboardPage.tsx` عبر `flex w-full flex-wrap sm:inline-flex sm:w-fit sm:flex-nowrap`، فأصبح عرضه `288px` (`left: 16, right: 304`) وكل التبويبات مرئية. قبل: `docs/ui-audit/groups-list-320x640.webp` · بعد: `docs/ui-audit/phase1/groups-list-320x640.webp`. | المرحلة 1 / 6 |
| `UI-003` | محادثة المجموعة (`GroupChatPage.tsx`) | `390×844`، `320×640` | `S1` | `VERIFIED` | مخالفة `axe` حرجة (`aria-required-children`, critical): عنصر `<div role="tablist">` في `GroupChatPage.tsx:131-158` يحتوي على زر ثالث `groupchat.tab_controls` («التحكم») من دون `role="tab"` (`docs/ui-audit/group-chat-390x844.webp`, `docs/ui-audit/group-chat-320x640.webp`). | المرحلة 3 / 6 |
| `UI-004` | محادثة المجموعة (`GroupMembersPanel.tsx`) | `1440×900` | `S1` | `VERIFIED` | مخالفة `axe` جسيمة (`aria-prohibited-attr`, serious): نقطة الحالة `<span aria-label={onlineMember ? "متصل" : "غير متصل"}>` في `GroupMembersPanel.tsx:77-83` تستخدم `aria-label` على `<span>` بلا دور ARIA (مرتين في مجموعة البوتين و10 مرات في مجموعة الـ10 بوتات). | المرحلة 3 / 6 |
| `UI-005` | لوحة التحكم بالمحادثة وحوار الإيقاف (`InfoSections.tsx`, `KillSwitchDialog.tsx`) | الكل | `S1` | `VERIFIED` | مخالفة `axe` جسيمة (`color-contrast`, serious): زر `إيقاف فوري (Kill Switch)` (`.bg-destructive.text-destructive-foreground` في `InfoSections.tsx:116`) وزر التأكيد في `KillSwitchDialog.tsx:46` لا يحققان حد التباين `4.5:1` (`docs/ui-audit/group-chat-1440x900.webp`, `docs/ui-audit/group-info-drawer-1440x900.webp`, `docs/ui-audit/kill-switch-dialog-1440x900.webp`). | المرحلة 3 / 6 |
| `UI-006` | محادثة المجموعة (`MessageBubble.tsx`) | الكل | `S2` | `VERIFIED` | `MessageBubble.tsx:15-83` يفرّق بين `leader` وغيره فقط، فيُظهر رسائل النظام (`senderBotId === "system"`, مثل الإيقاف التلقائي) كفقاعة بوت عادية مع `BotAvatar` بدل فقاعة `.bubble-system` المتمركزة الموثّقة في `DESIGN.md` (`docs/ui-audit/group-chat-1440x900.webp`, `docs/ui-audit/group-chat-320x640.webp`). | المرحلة 3 |
| `UI-007` | درج معلومات المجموعة (`MembersList.tsx`) | الكل | `S2` | `VERIFIED` | مخالفة `axe` جسيمة (`scrollable-region-focusable`, serious): صناديق البرومبت القابلة للتمرير `.max-h-24.code-block.overflow-y-auto` في `MembersList.tsx` (10 عناصر في مجموعة الـ10 بوتات) تفتقر إلى `tabIndex={0}` للوصول بلوحة المفاتيح (`docs/ui-audit/group-info-drawer-1440x900.webp`). | المرحلة 3 / 6 |
| `UI-008` | محرر المحادثة (`Composer.tsx`) | الكل | `S2` | `VERIFIED` | رقائق المنشن `@${m.name}` في `Composer.tsx:67-74` تضع `dir="ltr"` على الاسم، فتظهر الأسماء العربية مع `@` في الجهة الخلفية بصريًا (`المحلل@`، `بوت-1@`). كما أن الشريط الأفقي لـ10 بوتات يقص آخر رقاقة (`Agent-10` مقصوصة إلى `-10`) حتى على `1440×900` من دون مؤشر تمرير أو التفاف (`docs/ui-audit/group-chat-10bots-1440x900.webp`, `docs/ui-audit/kill-switch-dialog-320x640.webp`). | المرحلة 3 |
| `UI-009` | إنشاء مجموعة وإضافة عضو (`CreateGroupCard.tsx`, `BotsBuilder.tsx`, `BotRow.tsx`, `AddMemberForm.tsx`) | الكل | `S2` | `PARTIAL (المرحلة 2)` — أُصلحت أهداف لوحة الإنشاء؛ بقي `AddMemberForm.tsx` للمرحلة 3 / 6 | في المرحلة 2 (`agent/ui-phase-2`) أُصلحت مفاتيح `Switch` (`h-6 w-8` = `32×24px`) وأزرار الراديو (`size-6` = `24×24px`) وأزرار الحذف (`size-10` = `40×40px`) فصارت `smallTargets = []` في كل شاشات اللوحة (`docs/ui-audit/phase2/create-group-validation-*.webp`). بقي `groupinfo.member_mock_checkbox` (`20×20px`) في `AddMemberForm.tsx:115` لمرحلته المخصصة. | المرحلة 2 / 3 / 6 |
| `UI-010` | إنشاء مجموعة (`CreateGroupCard.tsx`) | `320×640` | `S2` | `FIXED` (المرحلة 2 — `agent/ui-phase-2`) | أُضيف `block` إلى `<label>` فوق حقل `الحد الأقصى للأدوار` (`turnsLabelStackedAbove: true` في `CreateGroupCard.tsx`) فلم يعد النص يتلاصق مع الحقل على `320px` (`docs/ui-audit/phase2/create-group-validation-320x640.webp`). | المرحلة 2 |
| `UI-011` | الشريط العلوي للمحادثة (`ChatTopBar.tsx`) | `320×640` | `S3` | `VERIFIED` | بيانات الحالة تحت اسم المجموعة (`متوقف مؤقتاً · الدور ٣/٢٠ · ٢ متصل` في `ChatTopBar.tsx:90-122`) تلتف في 4–5 أسطر متزاحمة بجانب أزرار الإجراءات على عرض `320px` (`docs/ui-audit/group-chat-320x640.webp`). | المرحلة 3 |
| `UI-012` | التلميحات (`tooltip.tsx`) | الكل | `S3` | `VERIFIED` | عناصر التلميح المخفية (`pointer-events-none absolute left-1/2 z-50 w-max`) في شريط المحادثة تتجاوز حدود العرض يمينًا (`right: 1463` على `1440px`, `right: 421` على `390px`, `right: 351` على `320px`). | المرحلة 3 / 6 |
| `UI-013` | قائمة المجموعات (`GroupCard.tsx`) | الكل | `S3` | `FIXED` (المرحلة 1 — عرض `#id`؛ تنظيف بيانات الإنتاج: `OWNER-DECISION`) | عند وجود مجموعتين بالاسم نفسه («فريق البوتات») تُعرض كل صفوف الـAPI كما هي دون إخفاء مع تمييز كل بطاقة بوسم `#id` (`GroupCard.tsx`، `#١` و`#٢` في `docs/ui-audit/phase1/groups-list-1440x900.webp` و`320x640.webp`). تم التحقق من `useAdminQueries.ts` و`GroupsList.tsx` (`key={group.id.toString()}`): لا يوجد أي تكرار في طبقة العرض؛ وأي تكرار فعلي في الإنتاج ناتج عن صفّين في قاعدة البيانات (`OWNER-DECISION`). | المرحلة 1 |
| `UI-014` | تسجيل الدخول (`AdminGate.tsx`) | الكل | `S3` | `VERIFIED` | في `AdminGate.tsx:162-163` يُحوَّل أي `ApiError` عدا `429` و`"not configured"` (بما في ذلك `500` أو `400`) إلى «كلمة المرور غير صحيحة. حاول مرة أخرى.» بدل التمييز عن `401`، كما يفتقر مؤشر التحميل في `LoadingPanel` (`AdminGate.tsx:110`) إلى `role="status"`/`aria-label`. | المرحلة 5 |

## 5. نتائج مصفوفة الفحوصات (المرحلة 0 — مخرجات خام)

- `git status --porcelain` (قبل البدء، بعد نقل `qa-screens/` إلى `../qa-screens-backup` خارج المستودع): فارغ (`""`).
- `pnpm install --frozen-lockfile`: `Scope: all 2 workspace projects / Lockfile is up to date, resolution step is skipped / Done in 35s using pnpm v10.26.1` (خروج `0`).
- `pnpm typecheck`: `tsc --noEmit` (خروج `0`).
- `pnpm check`: `biome check src -> Checked 73 files in 268ms. No fixes applied.` (خروج `0`).
- `pnpm test`: `tests 13, pass 13, fail 0` (خروج `0`).
- `pnpm build`: `vite build` (خروج `0`؛ إجمالي `594,344` بايت خام / `174,327` بايت gzip؛ `dist/` غير ملتزم).
- `gofmt -l cmd internal`: فارغ (`gofmt_out=[]`).
- `go vet ./...`: خروج `0`.
- `go test -race ./...`: فشل في بيئة ويندوز المحلية لعدم توفر مترجم `gcc` المطلوب لـ`cgo` (`go: -race requires cgo; enable cgo by setting CGO_ENABLED=1` ثم `cgo: C compiler "gcc" not found: exec: "gcc": executable file not found in %PATH%`) — فحص السباق يكتمل في بيئة CI على Linux (`.github/workflows/ci.yml:37`).
- `go test ./...` (فحص إضافي محلي بدون `-race`): نجاح جميع الحزم السبع (`cmd/server`, `internal/agent`, `internal/provider`, `internal/server`, `internal/store`, `internal/tools`, `internal/tools/builtin`) بخروج `0`.
- `git diff --stat origin/main...HEAD -- '*package.json' '*pnpm-lock.yaml' '*go.mod' '*go.sum'`: فارغ.

## 6. ملخص المرحلة 1 (`ui-phase-1`)

### أ. تشخيص تكرار «فريق البوتات» (`D3` / `OWNER-DECISION`)
- **طبقة الاستعلام والعرض:** تم فحص `useGroups` (`src/frontend/src/hooks/useAdminQueries.ts`) و`GroupsList.tsx` و`GroupCard.tsx`. تستخدم `useGroups` ترتيبًا حتميًا (`updatedAt` تنازليًا ثم `id` تنازليًا)، وتعرض `GroupsList` كل صف عبر `key={group.id.toString()}` دون أي تكرار في DOM أو React. كما أن `mergeDetail.ts` يصفّي الرسائل المتكررة بالمعرّف `message.id`.
- **قرار `OWNER-DECISION`:** عند وجود مجموعتين بالاسم الافتراضي نفسه («فريق البوتات»)، فهما صفّان منفصلان في قاعدة البيانات واستجابة `/api/admin/groups`؛ لا يتم إخفاء أي صف في الواجهة، وأُضيف وسم `#id` (`#١`، `#٢`) في `GroupCard.tsx` لتمييزهما بصريًا، بينما يبقى تنظيف صفوف الإنتاج المكررة بيد المالك.

### ب. حالات التحميل والخطأ والفراغ لقائمة المجموعات وتدفق الرسائل
- **`GroupChatPage.tsx`:** أُضيف مسار خطأ مفقود لحالة `!data && isError` (`groupchat.error_state`) مع زر «إعادة المحاولة» وزر «العودة إلى المجموعات» بدل البقاء عالقًا على هيكل التحميل عند `502` أو انقطاع الشبكة، كما أُضيف شريط تنبيه غير مُتلِف للمحادثة (`groupchat.sync_error_state`) عند فشل التحديث اللاحق دون تسريب أي رسالة خطأ خام أو SQL.
- **`GroupsList.tsx`:** عند فشل التحديث مع وجود بيانات محمّلة مسبقًا (`isError && data`)، تبقى القائمة ظاهرة مع شريط تنبيه وزر «إعادة المحاولة»، وفي حالة الفراغ أُضيف زر استعادة «تحديث القائمة» بجانب «إنشاء مجموعة».
- **`MessageStream.tsx`:** استُبدلت حالة الفراغ بمكوّن `EmptyState` القياسي بالتوكنات مع زر «معلومات المجموعة والروابط».

### ج. مقارنة حجم الحزمة بالمرحلة 0 (`pnpm build`)
| الفئة | المرحلة 0 (خام / gzip) | المرحلة 1 (خام / gzip) | الفرق (gzip) |
| :--- | ---: | ---: | ---: |
| **JS** | 536,395 / 162,980 B | 539,624 / 163,587 B | +607 B (+0.37%) |
| **CSS** | 57,949 / 11,347 B | 58,183 / 11,402 B | +55 B (+0.48%) |
| **الإجمالي** | **594,344 / 174,327 B** | **597,807 / 174,989 B** | **+662 B (+0.38%)** |
| `AgentRoomPage` | 8,854 / 3,114 B (`BWMkC_lV`) | 8,854 / 3,114 B (`BWMkC_lV`) | 0 B (بلا تغيير) |

### د. نتائج فحوصات المرحلة 1
- `pnpm fix` / `pnpm check`: `Checked 73 files in 198ms. No fixes applied.` (`exit 0`)
- `pnpm typecheck`: `tsc --noEmit` (`exit 0`)
- `pnpm test`: `13/13` pass (`exit 0`)
- `pnpm build`: `exit 0`
- `gofmt -l cmd internal`: فارغ؛ `go vet ./...`: `exit 0`؛ `go test ./...`: نجاح الحزم السبع (`exit 0`)؛ و`go test -race ./...` يُفحص على Linux CI لغياب `gcc` محليًا.
- لقطات المرحلة 1 (`18` لقطة): محفوظة في `docs/ui-audit/phase1/`.

## 7. ملخص المرحلة 2 (`ui-phase-2`)

### أ. مطابقة حقول بطاقة المجموعة (`GroupCard.tsx`) مع استجابة الـAPI (`GroupSummary` / `U3`)
| العنصر في البطاقة | مصدره من `GET /api/admin/groups` | ملاحظة المطابقة |
| :--- | :--- | :--- |
| الأفاتار المكدّس (`--bot-1..10`) | `memberCount` | يُولَّد بعدد الأعضاء (حتى 5 أفاتارات + شارة `+n` بفهرس العضو `mod 10`)؛ لا تعيد `GroupSummary` مصفوفة `members[]` بأسماء أو ألوان فردية، ولذلك لم تُخترَع أسماء ولم تُضَف طلبات منفصلة (`OWNER-DECISION` إن طُلب عرض أسماء الأعضاء لاحقًا). |
| اسم المجموعة وتمييز التشابه | `name`، `id` | يعرض `name` مع وسم `#id` (`#١`، `#٢`, …) لتمييز المجموعات المتطابقة في الاسم دون إخفاء أي صف. |
| الحالة (نص + أيقونة) | `status` | شارة تجمع النص العربي مع أيقونة مميزة (`Activity`/`Clock`/`Pause`/`CheckCircle2`/`OctagonX`) دون الاعتماد على اللون وحده. |
| عداد الأدوار والتقدم | `turnSeq`، `maxTurns` | `clampTurn(turnSeq, maxTurns) / maxTurns` من الـAPI مباشرةً. |
| المتصلون ونمط الأدوار | `memberCount`، `onlineCount`، `turnMode` | عدد الأعضاء وعدد المتصلين ونمط الأدوار من حقول `GroupSummary`. |
| التاريخ | `updatedAt` (ثم `createdAt`) | `formatListTimeAr(group.updatedAt || group.createdAt)`. |

### ب. الترتيب الحتمي والبحث والفلتر ونموذج الإنشاء
- **الترتيب الحتمي (`GroupsList.tsx`):** `updatedAt` تنازليًا ثم `createdAt` تنازليًا ثم `id` تنازليًا عند التحميل والتحديث اليدوي، مع تثبيت ترتيب القراءة أثناء استطلاعات الخلفية وإظهار شريط «تحديث الترتيب» عند تغيّر الترتيب لتفادي القفز المفاجئ أثناء القراءة.
- **البحث والفلتر (`GroupsList.tsx`):** حقل بحث بالاسم أو `#المعرّف` وأزرار تصفية بالحالة (`الكل`، `نشطة`، `بانتظار القائد`، `متوقفة مؤقتاً`، `مكتملة`، `متوقفة`) مع حالة «لا نتائج مطابقة» وزر «مسح الفلتر».
- **نموذج الإنشاء (`CreateGroupCard.tsx`, `BotsBuilder.tsx`, `BotRow.tsx`):** تحقق مباشر عند المغادرة والإرسال مع `aria-invalid` و`aria-describedby` ورسائل خطأ لصق كل حقل، وحارس `submittingRef` متزامن مع تعطيل الزر (تم التحقق أن نقرتين سريعتين تنتجان طلب `POST` واحدًا فقط)، وحالة نجاح واضحة (`groups.create_success_state`)، وعدّاد `n/10` وتنبيه واضح عند بلوغ 10 بوتات.

### ج. مقارنة حجم الحزمة بالمرحلة 0 (`pnpm build`)
| الفئة | المرحلة 0 (خام / gzip) | المرحلة 2 (خام / gzip) | الفرق عن المرحلة 0 (gzip) |
| :--- | ---: | ---: | ---: |
| **JS** | 536,395 / 162,980 B | 549,678 / 166,230 B | +3,250 B (+1.99%) |
| **CSS** | 57,949 / 11,347 B | 59,082 / 11,502 B | +155 B (+1.37%) |
| **الإجمالي** | **594,344 / 174,327 B** | **608,760 / 177,732 B** | **+3,405 B (+1.95%)** |
| `AgentRoomPage` | 8,854 / 3,114 B (`BWMkC_lV`) | 8,854 / 3,114 B (`BWMkC_lV`) | 0 B (بلا تغيير) |

### د. نتائج فحوصات المرحلة 2
- `pnpm check`: `Checked 73 files in 78ms. No fixes applied.` (`exit 0`)
- `pnpm typecheck`: `tsc --noEmit` (`exit 0`)
- `pnpm test`: `13/13` pass (`exit 0`)
- `pnpm build`: `exit 0`
- `gofmt -l cmd internal`: فارغ؛ `go vet ./...`: `exit 0`؛ `go test ./...`: نجاح الحزم السبع (`exit 0`)؛ و`go test -race ./...` يُفحص على Linux CI لغياب `gcc` محليًا.
- التحقق بالمتصفح (`14` لقطة في `docs/ui-audit/phase2/`): `overflowPx = 0`، `smallTargets = []`، `axeViolations = []`، `doubleSubmitPostCount = 1`، `consoleErrors = []`، `pageErrors = []`.
