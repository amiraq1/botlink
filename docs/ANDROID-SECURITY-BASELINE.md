# ANDROID-SECURITY-BASELINE

Minimum security requirements for the BOTLINK Android client. This is a
checklist with reasons, not a wishlist: each item is either enforced in code,
verified by a test, or explicitly deferred with a version.

Applies to `android/`. Written against the server behavior documented in
[`docs/protocol/admin-api/`](protocol/admin-api/README.md).

---

## 1. Threat model

What the client actually holds:

| Asset | Where it lives | Worst case if leaked |
| --- | --- | --- |
| `botlink_admin` session cookie | Tink-encrypted DataStore | Full admin control of the deployment until the session is revoked or expires (7 days) |
| `agentToken` per member (`MemberView.agentToken`) | Memory only, shown on screen | A bot credential: an attacker could post replies as that bot |
| Group transcripts and member role prompts | Room cache | Business content disclosure |
| The admin password | Never stored | — |

Who attacks it:

1. **Another app on the same device** reading world-readable files or
   intercepting traffic.
2. **A network attacker** on a hostile Wi-Fi network, if the deployment is not
   behind TLS.
3. **A stolen unlocked device.**
4. **A compromised dependency** exfiltrating data from the process.

What is out of scope: a rooted device with an attacker who has physical access
and time, and a malicious OS vendor. Those are not defensible at the app layer.

---

## 2. Transport

- [ ] **TLS required for anything that is not loopback or an explicit
      allowlist.** The server sets `Secure` on the session cookie only when it
      detects TLS or production. On plaintext, the cookie would travel in the
      clear. The client therefore refuses `http://` base URLs unless the host is
      `localhost`, `127.0.0.1`, `10.0.2.2` (emulator), or a LAN address the user
      typed into Settings behind an explicit confirmation dialog that names the
      risk.
- [ ] **No custom `TrustManager` and no `HostnameVerifier` override.** OkHttp's
      defaults plus Android's system trust store. A self-signed deployment must
      use a certificate the user installs at the OS level, not a bypass in the
      app.
- [ ] **No cleartext in `network_security_config.xml`** except a debug-only
      overlay for the emulator host.
- [ ] **Certificate pinning: deferred.** Pinning to a public CA breaks on
      rotation and would lock out self-hosted deployments, which is the normal
      BOTLINK topology. Revisit only for a hosted offering.

---

## 3. Session storage

- [ ] **Never persist the session cookie in plaintext.** `EncryptedSharedPreferences`
      is deprecated; use Google Tink `AEAD` with an `AndroidKeysetManager` keyset
      wrapped by an Android Keystore key. The keyset file is the only thing on
      disk; the key never leaves the Keystore.
- [ ] **Keystore key requires no user authentication in v1**, so the app can
      refresh silently. Document the trade-off: a device that is unlocked is a
      device that can open the app. Biometric gating is a v1.2 candidate.
- [ ] **Wipe on 401.** Any 401 from an admin endpoint deletes the stored cookie
      and the Room cache of transcripts, then routes to login. No retry.
- [ ] **Wipe on logout.** `POST /api/auth/logout` revokes server-side; the client
      clears local state regardless of the response.
- [ ] **Honour `event: unauthorized`.** An SSE `unauthorized` frame is a session
      revocation, not a transient error. Treat it identically to a 401.
- [ ] **No session material in `SharedPreferences` unencrypted, in
      `savedInstanceState`, or in `Intent` extras.**

---

## 4. Secrets in the client

- [ ] **`agentToken` is memory-only.** It may be held by the ViewModel for the
      screen that displays it and must not be written to Room, DataStore, logs,
      analytics, crash reports or clipboard-history-tracked fields. A "copy"
      action is allowed but must use `ClipDescription.EXTRA_IS_SENSITIVE`.
- [ ] **Never log a request or response body for `/api/admin/groups/{id}/members`
      or the rotate-token endpoint.** Redact `agentToken` in any generic logging
      interceptor by key name, not by endpoint.
- [ ] **The admin password is never stored**, not even encrypted. It exists only
      as the body of one login request.
- [ ] **Crash reporting must not include message content or prompts.** Configure
      the reporter to drop `Request`/`Response` bodies and custom keys holding
      text.

---

## 5. Logging and telemetry

- [ ] Logging interceptor enabled in debug builds only, and even there it
      redacts `password`, `agentToken`, `cookie` and `Authorization`.
- [ ] Release builds have no body logging. A unit test asserts the interceptor's
      redaction set covers those keys.
- [ ] Analytics, if added, record only: screen name, request outcome class,
      duration. Never group names, member names, message text or IDs that map to
      a deployment.
- [ ] **No third-party SDK that ships an advertising identifier.** No `AD_ID`
      permission.

---

## 6. WebView and external content

- [ ] **No WebView in v1.** Nothing in the client needs one. If a future feature
      requires it, that is a new decision with its own review.
- [ ] **No rendered Markdown or HTML from message content.** The transcript is
      `Text`, matching the server's agent-room policy of plain text only. A
      message containing `<img onerror=…>` renders as literal characters.
- [ ] **Links open in the system browser**, never in-app, and never with the
      session cookie attached. Before opening, validate the scheme is `http` or
      `https`; reject `intent:`, `file:`, `javascript:` and anything else.
- [ ] **No `Intent` from untrusted content.** Message bodies cannot trigger
      navigation, sharing or deep links.

---

## 7. Component exposure

- [ ] `android:exported="false"` on every component except the launcher
      activity.
- [ ] No `ContentProvider` exported. Room stays internal.
- [ ] `android:allowBackup="false"` and `android:dataExtractionRules` excluding
      the encrypted session and the Room database, so `adb backup` and cloud
      backup cannot exfiltrate them.
- [ ] No `android:debuggable` in release; `isMinifyEnabled = true` with R8 and a
      kept-rules file reviewed when serialization classes change.
- [ ] No `android:usesCleartextTraffic="true"`.
- [ ] Permissions: `INTERNET` only in v1. `POST_NOTIFICATIONS` in v1.1 with FCM.
      No location, contacts, storage or phone state.

---

## 8. Input and output handling

- [ ] **Server errors are displayed verbatim**, but the client never
      interpolates them into a formatted string it then trusts. No HTML, no
      Markdown.
- [ ] **Bidi safety.** Every message body, group name and member name is wrapped
      in bidi isolation. A name or message containing RTL override characters
      (`U+202E`) must not be able to reorder surrounding UI text — this is a
      real spoofing vector in an Arabic-first UI.
- [ ] **Length caps mirror the server** so the client fails fast with a clear
      message instead of a 400: 3000 characters for a reply, 1000 for a role
      prompt, 4000 for shared context, 2000 for a skill body and for a summary.
- [ ] **Numbers and IDs** parsed with explicit radix and bounds; a negative or
      zero group id is rejected before the request.

---

## 9. Rate limits and abuse

The client must not become the abuse.

- [ ] **Respect `Retry-After`.** On 429, back off exactly as told, per endpoint.
      Never retry a 429 immediately.
- [ ] **SSE reconnect is proactive at ~110s** (stream lifetime is 2 minutes) with
      jitter, and backs off exponentially on failure up to 60s. Three consecutive
      failures switch to polling; polling is 5s while foregrounded and stops
      when the screen is not resumed.
- [ ] **Debounce `change`-triggered refetches** to at most one per 400ms.
- [ ] **No background polling in v1.** Live updates run only while the relevant
      screen is resumed.

---

## 10. Build and supply chain

- [ ] **Dependency versions pinned** in the Gradle version catalog; no dynamic
      versions (`1.+`).
- [ ] **Gradle dependency verification** with checksums
      (`gradle/verification-metadata.xml`) committed.
- [ ] **No dependency from an unverified repository.** `mavenCentral()` and
      `google()` only.
- [ ] **CI builds the release variant** and fails on a lint error of severity
      `Error` or above.
- [ ] **Signing key** in CI secrets, never in the repo. `keystore.properties` is
      gitignored; a test asserts it is absent from the packaged artifact.
- [ ] **Reproducible-enough builds:** `android.buildFeatures.buildConfig` values
      come from Gradle properties, not hardcoded, so a build records which
      server it targets.

---

## 11. Release checklist

Run before every published build.

- [ ] `./gradlew lint detekt ktlintCheck test` green.
- [ ] `./gradlew assembleRelease` produces an AAB; `debuggable` is false;
      `allowBackup` is false.
- [ ] Manual: sign in over TLS, verify the cookie is not readable via
      `adb shell run-as` in a debug build with the same storage code.
- [ ] Manual: revoke the session server-side, confirm the app signs out on the
      next action and does not retry.
- [ ] Manual: point the base URL at `http://` on a LAN address, confirm the
      warning dialog appears and requires explicit confirmation.
- [ ] Manual: send a message containing `U+202E` and a long English URL,
      confirm the Arabic layout is unchanged.
- [ ] Manual: with the app backgrounded for 5 minutes, confirm no polling
      traffic in server logs.
- [ ] Crash reporter inspected: no `agentToken`, no `cookie`, no message text in
      any captured event from a test session.
- [ ] Privacy policy and data-safety form in the Play Console match §5 and §7.

---

## 12. Deferred, with version

| Item | Version | Why deferred |
| --- | --- | --- |
| Certificate pinning | Not planned | Breaks on rotation; hostile to self-hosted deployments |
| Biometric gate on app open | v1.2 | Adds friction for a tool used in short bursts; revisit with user feedback |
| FCM push for stalled groups | v1.1 | Needs a server-side push sender and a device-token table — a server behavior change |
| Remote session revoke from the app | v1.2 | The endpoint exists; the UI is desktop-shaped today |
| Screenshot blocking on the token screen | v1.1 | `FLAG_SECURE` on the member-token sheet only; the rest of the app benefits from screenshots |
