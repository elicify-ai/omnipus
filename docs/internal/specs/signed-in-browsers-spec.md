Status: Draft

ADR: none — no open design decision. The founder answered #1096 Q1 to Q4 (all A), S-Q9 A, S-Q14 A, and on 2026-12-03 Q112 A (was FQ-3) and Q113 B (was FQ-4) (`omnipus-coordination/decisions/2026-12-03-founder-answers-q100-q120.md`). The shapes below are architect decisions. One founder question is pending: FQ-5, built on A (C-1 Migration).

# Feature Specification: Signed-in browsers (#1096)

**Created**: 2026-11-20 (moved out of `settings-redesign-spec.md` in its round-1 fix)
**Revised**: 2026-12-03, grill round 1 correction (`/workspace/logs/epic-1519/signin-1096/grill-r1-report.md`); fix log at the end ("Grill round-1 correction log"). Revised again 2026-12-03, grill round 2 correction (`/workspace/logs/epic-1519/signin-1096/grill-r2-report.md`) and the Chief Architect's storage ruling of 11:03Z (`omnipus-coordination/decisions/2026-12-03-ca-1096-signins-own-file.md`, `d2b0df8`: sign-ins move out of `config.json` into their own file); fix log at the end ("Grill round-2 correction log"). Revised a third time 2026-12-03, grill round 3 correction (`/workspace/logs/epic-1519/signin-1096/grill-r3-report.md`); fix log "Grill round-3 correction log". Revised a fourth time 2026-12-03 for the Chief Architect's checkpoint 1 ("fits, with these changes"; `omnipus-coordination/decisions/2026-12-03-ca-1096-checkpoint1.md`, `54dcdb7`) and grill round 4 (`/workspace/logs/epic-1519/signin-1096/grill-r4-report.md`); log "Chief Architect checkpoint-1 log".
**CA checkpoint 1 applied**: `50fffc0ee` (Chief Architect checkpoint 1, "fits, with these changes"; log at the end).
**Input**: the [#1096] block of `docs/internal/specs/settings-redesign-spec.md` at `1d8e31042c`; its round-1 review (Git `9ba8b3bcdb`, findings CRIT-001, MAJ-011, MAJ-015, MAJ-016, MAJ-017, MAJ-018, MIN-002 and review questions Q3, Q4); founder answers #1096 Q1 to Q4 A, S-Q9 A, S-Q14 A (`/workspace/omnipus-coordination/handoffs/founder-questions-20261119/team-b-open-questions.md`), Q112 A and Q113 B (above); the wireframe's Sign-in section (`/workspace/omnipus-coordination/handoffs/ui-redesign/settings-wireframe/app.js::signin`); the backend sizing `/workspace/logs/settings-1519/sizing.md`; the parallel map `/workspace/logs/epic-1519/signin-1096/parallel-map.md`.
**Code baseline**: release `f5fa94e1d7` (grill round 1 cut). Every `file::symbol` below was read at that commit; the round-2 rows were re-read at `144df6a35` (same code: that branch changes only specs).
**Epic**: #1096, carried inside the Settings package #1519 (Team B, one landing with #1519; target Fri 11 Dec). There is no separate #1096 landing.
**Scope decision**: on 2026-12-03 the work came back into #1519 as its lane C (parallel map above). This spec owns the Sign-in section, the session set and its endpoints, and the changes to the Settings section list, search and old links that showing Sign-in needs ("Changes to the Settings package" below). The Settings section list gains Sign-in (Security group, after Programs); `?tab=signin` and the old `?tab=devices` link open it. Device pairing stays hidden (epic #2055, founder Q114 to Q117).
**Numbering**: user stories, requirements, datasets and hands-on rows keep their Settings-spec numbers (US-7, US-8, FR-074, FR-076 to FR-091, D-5 to D-7, G-19 to G-24) so earlier references stay valid. New items start at FR-092, D-14 and G-27; the grill-round-1 correction adds FR-099 to FR-104, D-16, D-17 and G-28 (its G-29 was removed at Chief Architect checkpoint 1).
**Riders**: #689 (closed by this work), #1595, #1146, #598. Owners per lane in "Riders" below. The Chief Architect confirmed on 2026-12-03 at 09:54Z the riders #689, #1595 and #1146 (lane C frontend for #1146) and #598 as test-fixture isolation only, together with the parallel map; both lane C backend and frontend start now, and the contract commit is due 18:00Z on 2026-12-03 (R2-MIN-004).
**Agent tool field table**: no agent-managed object changes. The browser sign-in is server-owned credential state, not something an agent may set: `id`, `hash`, `issued_at`, `legacy` and `label`/`device_kind` are derived by the server, and last use exists only in memory; the sign-ins are not in `config.json` at all, so `set_config` cannot reach them, and agent file tools cannot reach their own file (`fspolicy.SecretEntriesAlways`, FR-100); `set_config` also keeps refusing `gateway.users` (`pkg/sysagent/tools/config.go::validateConfigKey`, pinned by `pkg/sysagent/tools/config_blocklist_test.go::TestValidateConfigKey_NamedEscalationsRefused`). No tool reads the list. The field-by-field table is in the grill report ("Agent-tool field table") and holds unchanged.

---

## Overview

Today one person can be signed in on one browser only: signing in on a phone signs the laptop out (#689, #1595). This package lets one person stay signed in on up to 10 browsers at once. Settings → Sign-in lists them with their last use, marks this browser, and lets the person end any other browser or all other browsers at once. Signing in on an 11th browser ends the one used longest ago. Last use is kept in memory only (founder Q113 B): after Omnipus restarts, browsers not used since the restart go first, earliest sign-in first, and the screen and docs say so. "Sign out" in the account menu ends this browser only. In local sign-in mode, changing the password ends every sign-in and every app token, as it does today.

Ending a browser's sign-in ends everything that sign-in can still do: its requests, its live connections, and the temporary preview links it opened (Library, mail and attachment previews). Content already downloaded to that browser cannot be taken back; the docs say so.

---

## Existing Codebase Context

GitNexus MCP tools were not connected; every fact comes from Grep and Read at `c2f8f8e735`, rechecked at `f5fa94e1d7` for the rows the grill flagged (MIN-007). Risk levels are **Inferred**; backend-lead runs `impact` before editing.

### Symbols Involved

| Symbol | Role | Context |
|---|---|---|
| `pkg/gateway/rest_auth.go::HandleLogin`, `::HandleLogout`, `::HandleChangePassword` | modifies | Single `session_token_hash` slot: overwritten on login, cleared on logout; password change clears `tokens`, `token_hash` and `session_token_hash` |
| `pkg/gateway/middleware/session_cookie.go::ResolveUserFromCookie`, `::IssueSessionCookie`, `::MintSessionToken`, `::SessionCookieMaxAge`, `::IsCrossSiteSubresourceRequest` | modifies / keeps | One bcrypt compare per user; 24-hour cookie; cross-site subresource reads refused before any compare |
| `pkg/gateway/middleware/planted_cookie.go::genuineSessionResend`, `::plantedResendMaxComparisons` | modifies | ADR-094 FR-015 guard: verifies distinct candidates (at most 4 compares), refuses ambiguity, keeps original expiry |
| `pkg/gateway/middleware/csrf.go::CSRFMiddleware` | keeps | Skips the double-submit check for any request with `Authorization: Bearer` |
| `pkg/gateway/preview_token.go::PreviewSessionKey`, `::PreviewTokenStore.InvalidateSession`, `::Mint` | modifies | Preview grants are keyed by a digest of the **whole raw credential**; `HandleLogout` revokes the caller's own grants only |
| `pkg/gateway/rest_library_preview.go::revokePreviewTokensForSession`, `pkg/gateway/mail_preview_token.go::mailPreviewTokenStore.invalidateSession`, `pkg/gateway/rest_mail_attachment.go::mailAttachmentGrantStore.revokeSession` | modifies | The three grant kinds revoked at logout today (called from `rest_auth.go::HandleLogout`) |
| `pkg/fileutil/file.go::WriteFileAtomic` | reuses | Temporary file in the same folder, then rename; a failed write leaves the target and its modification time unchanged. The session file uses it (C-1 Storage) |
| `pkg/config/config.go::LoadConfig` and the whole-file `config.json` writers (`::SaveConfig`, `pkg/gateway/rest_config.go::writeRefusableConfigJSONLocked`, `pkg/config/searxng_cleanup.go::scrubSearXNGConfig`, `pkg/config/web_search_roles.go::writeMigratedConfig` and others) | unaffected | Grill R2-CRIT-001 showed that a whole-file writer working from an earlier read can write back a removed sign-in. Since the Chief Architect's ruling of 11:03Z the sign-ins are not in `config.json`, so none of these writers can touch them; the general "writers overwrite each other" problem stays outside this package (C-1 Storage) |
| `pkg/fspolicy/secretset.go::SecretEntriesAlways` | modifies | The files agent tools can never read or write (`config.json`, `credentials.json`, …); `browser_sessions.json` joins it (FR-100) |
| `pkg/gateway/websocket.go::refuseWSAuth`, `::sendGenWSFrame`, `::writeCloseAuthFailedWithReason` | reuses (handshake only) | Direct writes on the connection, "used before the send goroutine starts"; write deadline `::wsWriteWait` = 10 s. Right for refusing a socket at upgrade, wrong for an established one (R2-CRIT-002) |
| `pkg/gateway/websocket_pump.go::WSHandler.writePump`, `pkg/gateway/websocket.go::wsConn` (`sendCh`, `closeReq`, `close`), `pkg/gateway/ws_conn_queue.go::wsConn.closeCatchUp` | modifies | The chat socket's only writer. `closeCatchUp` already asks the writer, through the one-slot `closeReq`, to send a close frame ahead of queued frames without blocking the caller; a nil on `sendCh` is the ping sentinel. `wsConn.close` closes `doneCh` only, not the network connection |
| `pkg/gateway/browser_ws.go::BrowserWSHandler.writePump`, `::browserWSConn` (`sendCh` of `browserOutboundFrame`, capacity `browserWSSendCap` = 64; `close`), `::readLoop` | modifies | The live-browser socket's only writer; `browserWSConn.close` closes the network connection, which ends `readLoop` and detaches the WebRTC viewer |
| `src/lib/ws.ts::WsConnection._handleClose` | reuses | The chat client sends close 1008 to `forceLogout` |
| `src/lib/browserLiveWs.ts::BrowserLiveWsConnection._createSocket` (`onclose`) | modifies | On 1008 it only reports "Authentication failed for the live browser view. Reload and try again." and stops; it does **not** call `forceLogout` (R2-MAJ-002; the round-1 text said it did, which was wrong) |
| `src/lib/authLogout.ts::forceLogout`, `::isForceLoggingOut`, `::LOGOUT_REASON_MESSAGE`; `src/store/auth.ts::onSignOut`; `src/lib/bound-send.ts` (`onSignOut` → `resetDraftsForSignOut`) | modifies | Forced sign-out copy guesses a cause ("possibly because you signed in elsewhere"); sign-out clears drafts silently; the redirect sets the hash to `/login` (no page reload) with no return place (#1146, FR-097) |
| `src/lib/queryClient.ts::handleAuthError`, `::_recheckSessionValidity`; `src/components/shared/QueryErrorState.tsx::QueryErrorState` | modifies | A 401 starts a fresh validity check and awaits it before `forceLogout`; during that wait `isForceLoggingOut()` is false, so an error state can paint (R2-MAJ-004). `_recheckSessionValidity` has no deadline |
| `src/routes/-loginReturn.ts::captureLoginReturn`, `::consumeLoginReturn`, `::safeAppPath`; `src/routes/login.tsx` | reuses | The existing return-place helpers (session storage, same-origin app paths only); the login screen already consumes them (R2-OBS-001) |
| `src/components/layout/Sidebar.tsx::handleLogout` | modifies | Manual Sign out: calls `logout()`, logs a failure, then always clears local state and navigates to sign-in, with nothing shown about the result (R2-MAJ-003) |
| `src/lib/api/http.ts::performRequest`; `src/components/ui/confirm-dialog.tsx::ConfirmDialog` | reuses | No request timeout today; `ConfirmDialog` calls `onOpenChange(false)` on Escape even while `pending` (its Cancel button is disabled while pending) (R2-MAJ-006) |
| `src/components/settings/settingsSections.ts::SETTINGS_SECTIONS`, `::SETTINGS_SEARCH_INDEX`; `src/components/settings/SettingsSectionBody.tsx::SettingsSectionBody`; `src/components/ui/confirm-dialog.tsx::ConfirmDialog` | modifies / reuses | Sign-in is hidden today: no section entry, no body case, `signin`/`devices` fall back to Providers, search says "Signed-in browsers are not in Settings yet." |
| `pkg/gateway/rest_auth.go::appendUserToken`, `pkg/config/config.go::MaxUserTokens` | keeps | Every `POST /auth/login` also mints a bearer token; the 11th evicts the oldest bearer token (MAJ-009, FR-087) |
| `pkg/gateway/auth_mode.go::localAuthMode`, `::platformAuthMode` | keeps | Change-password exists only in local mode; platform mode delegates sign-in to a provider registered from outside this repository |
| `pkg/config/config.go::UserConfig` (`SessionTokenHash`, `SessionIssuedAt`, `Tokens`, `MaxUserTokens = 10`) | reads (migration only) | Bearer tokens are already a capped set. The old single-slot fields are read once by the migration and otherwise ignored; this package does not change the type |
| `pkg/gateway/websocket.go::WSHandler.ServeHTTP`, `::authenticateWS`; `pkg/gateway/browser_ws.go` (cookie read; `readLoop` calls `detachWebRTCViewer`) | modifies | Authenticate at upgrade, then register separately; no registry by sign-in; nothing closes a socket when its sign-in ends |
| `pkg/gateway/signin_provider.go::restAPIHost.IssueSession`, `::WriteSessionToken` | modifies | Platform-mode sign-in and the desktop claim route |
| `pkg/gateway/middleware/person_session.go::RequirePersonSession` | reuses | Refuses CLI token, dev bypass and non-account identities with 403 |
| `pkg/config/config.go` file size | constraint | 2,970 lines at `f5fa94e1d7`, not grandfathered; the fail limit is 3,000. The session store goes in a new file (`pkg/config/browser_sessions.go` or its own package file, lane C backend's choice); `config.go` gains nothing |
| Tests that exist for the touched seams | reuses | `pkg/gateway/signin_provider_test.go` and `pkg/gateway/auth_mode_test.go` (platform seam with a fake provider; the old `rest_platform_auth` tests left this repository with the provider), `pkg/gateway/rest_onboarding_cookie_test.go`, `pkg/gateway/middleware/planted_cookie_resend_test.go`, `pkg/gateway/middleware/planted_cookie_fix3_test.go`, `pkg/gateway/middleware/planted_cookie_fix6_test.go`, `pkg/gateway/middleware/session_cookie_test.go` (R2-MIN-003: there is no `planted_cookie_test.go`) |

### Impact Assessment

| Symbol Modified | Risk Level | d=1 Dependents | d=2 Dependents |
|---|---|---|---|
| `middleware.ResolveUserFromCookie` | **HIGH** (Inferred) | `auth.go` cookie path, `rest_auth.go::withOptionalAuth`, `websocket.go::authenticateWS`, `browser_ws.go`, `signin_provider.go::ResolveSessionUser`, `session_cookie.go` itself | every authenticated REST route, both WebSockets, platform sign-in |
| `middleware.genuineSessionResend` | **HIGH** (Inferred) | `PlantedCookieGuard` | every request with a duplicated reserved cookie |
| `PreviewSessionKey` | **HIGH** (Inferred) | Library, mail and attachment preview minting and revocation | every preview link a browser opens |
| `HandleLogin` / `IssueSessionCookie` | MEDIUM | `/auth/login`, `/onboarding/complete`, platform callback | onboarding and sign-in flows |
| WebSocket registration | MEDIUM | chat and live-browser sockets | live chat, live browser view |

The three **HIGH** rows need security-lead sign-off on this spec before GREEN starts. The new protected-file entry (`pkg/fspolicy`) is a security focus area too.

---

## Contract Changes (contract-first — Hard Constraint #8)

Every new or changed shape goes into `contracts/` before any Go or TypeScript; backend-lead edits and regenerates with `scripts/gen-contracts.sh`.

### C-1 Signed-in browsers

**Decision.** The browser sign-in becomes a capped set, mirroring the bearer-token set (`UserConfig.Tokens`, `MaxUserTokens = 10`), as #689 proposes. Three endpoints under `/auth/browser-sessions` expose it, behind `withAuth` + `middleware.RequirePersonSession` (CLI token, dev bypass and the legacy env token get 403 `person_session_required`), in both local and platform auth modes. Every non-2xx answer uses the existing `ErrorResponse` envelope and, where one exists, the existing common response (`#/components/responses/...`); no handler writes its own error shape.

| Schema / contract item | New / Changed | File | Notes |
|---|---|---|---|
| `BrowserSession` | new | `contracts/components/schemas/BrowserSession.yaml` | One signed-in browser. Never the secret or its hash |
| `BrowserSessionList` | new | `contracts/components/schemas/BrowserSessionList.yaml` | Response of `GET /auth/browser-sessions` |
| `BrowserSessionsSignOutOthersResponse` | new | `contracts/components/schemas/BrowserSessionsSignOutOthersResponse.yaml` | Response of `POST /auth/browser-sessions/sign-out-others` |
| `ErrorResponse.code` description | changed (text only) | `contracts/components/schemas/ErrorResponse.yaml` | Names the three new codes: `browser_session_not_found`, `browser_session_is_current`, `browser_session_required` |
| `/auth/logout` | changed | `contracts/openapi.yaml` | Ends this browser's sign-in and its preview links only (Q2 A); adds an uncoded 500 answer for a removal that could not be saved (below) |
| `/auth/change-password` description | changed | `contracts/openapi.yaml` | States today's behaviour: every browser sign-in and every app token ends (local mode only; the route exists only there) |
| `info.description` and `channels.browser.description` | changed (text only) | `contracts/asyncapi.yaml` | Today's texts say the SPA authenticates with an auth frame, and the browser channel says its first message must authenticate. Corrected in both places: a browser authenticates both sockets (`/api/v1/chat/ws` and the live-browser socket) with its session cookie at upgrade, an auth frame is the fallback for non-cookie clients; a sign-in refused at upgrade gets an `error` frame followed by close code 1008 (policy violation); when the sign-in of an open socket ends, the server closes the socket within 15 s, sending the `error` frame and 1008 when the connection still carries data (a broken connection may only drop); the SPA goes to the sign-in screen on 1008. No new frame (R2-MIN-003) |

Proposed `BrowserSession.yaml`:

```yaml
title: BrowserSession
type: object
description: >
  One browser signed in to the caller's account (#1096). Carries no secret:
  the id is the non-secret routing prefix of the session cookie, never the
  cookie value or its hash. label and device_kind are derived from the
  User-Agent header and are informational only — a client can send any
  User-Agent.
additionalProperties: false
required: [id, label, device_kind, signed_in_at, expires_at, current]
properties:
  id:
    type: string
    pattern: '^[A-Za-z0-9_-]{16}$'
    description: Non-secret sign-in id (96 bits, base64url). Stable for the life of the sign-in. Not proof of anything on its own.
  label:
    type: string
    minLength: 1
    maxLength: 64
    description: Browser and operating system, e.g. "Chrome on macOS". "Unknown browser" when not recognised (Dataset D-16).
    example: Chrome on macOS
  device_kind:
    type: string
    enum: [desktop, phone, tablet, unknown]
    description: Picks the row icon only.
  signed_in_at:
    type: string
    format: date-time
  last_used_at:
    type: string
    format: date-time
    description: >
      Last use of this sign-in since the gateway last started: its creation
      (a sign-in made since the start counts as used at that moment) or its
      latest authenticated request. Kept in memory only (founder Q113 B).
      Absent when the sign-in was made before the gateway started and has not
      been used since; such sign-ins are ended first by an 11th sign-in,
      earliest signed_in_at first (FR-091).
  expires_at:
    type: string
    format: date-time
    description: signed_in_at plus the sign-in lifetime (24 hours, SessionCookieMaxAge; founder Q112 A).
  current:
    type: boolean
    description: True only for the browser sign-in the request itself was authenticated with. Always false for a bearer-authenticated request.
```

Proposed `BrowserSessionList.yaml`:

```yaml
title: BrowserSessionList
type: object
additionalProperties: false
required: [sessions, max_sessions]
properties:
  sessions:
    type: array
    maxItems: 10
    items: { $ref: './BrowserSession.yaml' }
    description: >
      Every live sign-in. Ended and expired ones are never listed, also
      when the removal of an ended one could not be saved yet. Order: the
      current sign-in first; then the rest by last_used_at, newest first, rows
      without last_used_at after rows with it; ties by signed_in_at, newest
      first; full ties by id.
  max_sessions:
    type: integer
    minimum: 10
    maximum: 10
    description: How many browsers may be signed in at once (founder #1096 Q1 A).
```

Proposed `BrowserSessionsSignOutOthersResponse.yaml`:

```yaml
title: BrowserSessionsSignOutOthersResponse
type: object
additionalProperties: false
required: [ended]
properties:
  ended:
    type: integer
    minimum: 0
    maximum: 9
    description: >
      Number of other browser sign-ins whose removal this call saved,
      including ones ended earlier whose removal had not been saved.
```

Proposed `openapi.yaml` paths (`security: [BearerAuth: []]` like the other authenticated auth routes; every error body is `ErrorResponse`):

```yaml
/auth/browser-sessions:
  get:
    operationId: listBrowserSessions
    summary: List the browsers signed in to this account (#1096)
    responses:
      '200': { content: { application/json: { schema: { $ref: '#/components/schemas/BrowserSessionList' } } } }
      '401': { $ref: '#/components/responses/401Unauthorized' }   # also a cookie on a cross-site subresource request (FR-094)
      '403': { $ref: '#/components/responses/403Forbidden' }      # code person_session_required
      '500': { $ref: '#/components/responses/500InternalServerError' }
/auth/browser-sessions/{id}:
  delete:
    operationId: endBrowserSession
    summary: End one other browser's sign-in (#1096)
    parameters: [{ name: id, in: path, required: true, schema: { type: string } }]   # no pattern here: a malformed id must reach the handler and get the same 404
    responses:
      '204': { description: Ended and its removal saved. Its requests, live connections and preview links stop working. }
      '401': { $ref: '#/components/responses/401Unauthorized' }
      '403': { $ref: '#/components/responses/403Forbidden' }      # person_session_required, or today's CSRF refusal (missing or mismatched X-CSRF-Token)
      '404': { $ref: '#/components/responses/404NotFound' }       # code browser_session_not_found; one fixed body for unknown, malformed, removed or expired ids
      '409': { $ref: '#/components/responses/409Conflict' }       # code browser_session_is_current; use POST /auth/logout
      '500': { $ref: '#/components/responses/500InternalServerError' }  # uncoded; when the removal could not be saved the sign-in is still ended and refused (body below)
/auth/browser-sessions/sign-out-others:
  post:
    operationId: signOutOtherBrowsers
    summary: End every browser sign-in except the caller's own (#1096)
    responses:
      '200': { content: { application/json: { schema: { $ref: '#/components/schemas/BrowserSessionsSignOutOthersResponse' } } } }
      '401': { $ref: '#/components/responses/401Unauthorized' }
      '403': { $ref: '#/components/responses/403Forbidden' }      # person_session_required, or today's CSRF refusal
      '409': { $ref: '#/components/responses/409Conflict' }       # code browser_session_required: not authenticated by a browser sign-in (e.g. a bearer token)
      '500': { $ref: '#/components/responses/500InternalServerError' }  # uncoded; when the removals could not be saved the sign-ins are still ended and refused (body below)
/auth/logout:   # existing path; new answer only
  post:
    responses:
      '500': { $ref: '#/components/responses/500InternalServerError' }  # uncoded: this browser is signed out (cookies cleared, sign-in refused) but its removal could not be saved (body below)
```

Fixed error bodies (exact, so tests can compare whole bodies):

| Code | Status | `error` text | `details` |
|---|---|---|---|
| `browser_session_not_found` | 404 | `no signed-in browser with this id` | none |
| `browser_session_is_current` | 409 | `this is the browser you are using; use sign out instead` | none |
| `browser_session_required` | 409 | `only a signed-in browser can sign out other browsers` | none |
| `person_session_required` | 403 | today's text (`middleware.writePersonSessionRefusal`) | none |

A removal that could not be saved (End, sign-out-others, logout) answers today's uncoded 500 (`jsonErr`), body exactly `{"error":"Signed out, but the change could not be saved"}`, with no `code` and no `details` (Chief Architect checkpoint 1).

No rate limiter is added to these routes; none answers 429 today, so none is listed. A network timeout or lost response is a client-side "result unknown", never an HTTP answer (UI table, FR-099).

#### Storage (not on the wire; stated so the contract has one meaning)

**Own file (Chief Architect ruling 2026-12-03 11:03Z, `omnipus-coordination/decisions/2026-12-03-ca-1096-signins-own-file.md`).** The sign-ins do not live in `config.json`. They live in their own file, `$OMNIPUS_HOME/browser_sessions.json`, next to `config.json`. Reason: grill round 2 (R2-CRIT-001) showed that a whole-file `config.json` writer working from an earlier read (the config watcher's SearXNG repair, the web-search role migration, `config.SaveConfig` from a stale copy) can write a removed sign-in back, which then works again after a restart. Sign-ins change on every sign-in and sign-out; they are runtime state, not settings. In their own file no other writer can touch them.

- **One reader and writer.** Only the session store (a new file in `pkg/config` or its own package file, lane C backend's choice, with its gateway handlers) reads and writes `browser_sessions.json`. It never writes `config.json`. No other code opens the file.
- **How it is written.** File mode 0600; every write is a whole-file `fileutil.WriteFileAtomic` (temporary file in the same folder, then rename); one lock (the session registry lock below) is held over every write, so writes are serialised and each starts from the store's current in-memory set, never from an earlier read.
- **When it is read.** Once, at gateway start. The file is not watched; a hand edit while the gateway runs is not seen until the next start. Whoever can write `$OMNIPUS_HOME` can already change every sign-in; that is outside this package.
- **Missing or unreadable.** A missing file means "not migrated yet" (Migration below); deleting it by hand makes the next start migrate again from the old fields, which can bring back an unexpired old single sign-in even after it was ended. Deleting the file is therefore not a way to sign browsers out; Sign out other browsers or a password change is. A file that exists but cannot be read or parsed is logged (path and error kind only, no content) and treated as an empty set: every browser has to sign in again, and the migration does **not** run, so the old single-slot fields can never come back. The next write replaces the file.
- **Not settings.** `GET /config`, `PUT /config`, the config watcher, Settings export and import, and `set_config` never see the file. Agent file tools can neither read nor write it: it joins `pkg/fspolicy/secretset.go::SecretEntriesAlways` like `config.json` and `credentials.json` (FR-100).
- **A removed user.** Entries of a user who no longer exists in `config.json` are refused at authentication and pruned at the store's next write.

File shape: `{"version": 1, "users": {"<username>": [<entry>, …]}}`, with `additionalProperties` refused on read. Each entry has five required properties and one optional property, and no others:

| Field | Required | Meaning |
|---|---|---|
| `id` | yes | 16-character base64url id, assigned once (at sign-in or at migration) and never changed |
| `hash` | yes | bcrypt over the secret part of the cookie only |
| `issued_at` | yes | sign-in time; the 24-hour lifetime counts from it; never renewed |
| `label` | yes | derived from the User-Agent (FR-076, Dataset D-16) |
| `device_kind` | yes | derived from the User-Agent (FR-076, Dataset D-16) |
| `legacy` | no | `true` only for the one entry migrated from today's single slot; absent otherwise (FR-096) |

Last use is not stored (founder Q113 B). The cookie value becomes `<id>.<secret>` (the 43-character secret `MintSessionToken` already makes). An ordinary request costs one bcrypt compare (FR-077). A legacy cookie (no `<id>.` prefix) is compared only with the entry marked `legacy: true`.

**One browser identity.** The sign-in `id` is the single identity that binds the cookie, the live-connection registry, every preview grant the browser mints, and the audit entries. The server never stores the plaintext cookie. A preview grant minted by a cookie-authenticated request is keyed by `browser:<id>`, not by a digest of the raw cookie (`PreviewSessionKey` changes for cookie requests; bearer requests keep today's key). The key comes from the credential that actually authenticated the request: on a request authenticated by a bearer token, an accompanying cookie never chooses the key (FR-081). Ending a sign-in revokes everything keyed by that identity (FR-092).

**Ending is ordered.** The session registry (in memory, one lock) is the authority on whether an id may be used. Lock order is always: session registry lock, then `configMu` (only inside local sign-in and password change, for their `config.json` write), then a grant store's or socket registry's own lock. No code that holds `configMu` takes the registry lock, and no socket is written while the registry lock is held. Authentication does not wait for the lock: it reads the set the lock last published (an immutable copy, replaced under the lock at every change) and runs its bcrypt compare outside any lock. Last use is a per-entry atomic value held in memory only: a request stores it without the registry lock, it is never written to the file, and an eviction reads a snapshot of it while holding the lock (FR-091).

1. *End, sign-out-others, Sign out and password change* do, under the registry lock: mark the ids ended (publish the set; refused from now on — this is the moment of ending), revoke their preview grants in all three stores, take their socket handles out of the socket registry and *close* each (item 5; non-blocking, no socket I/O); then write the file without the ids; then release the lock.
   - Write saved → done: 204 / 200 / logout's 204.
   - Write failed → End, sign-out-others and Sign out answer today's uncoded 500 `{"error":"Signed out, but the change could not be saved"}` (Sign out still clears this browser's cookies), an ERROR is logged (account and ids only; no hash, no cookie), and the ids stay ended and refused in memory (a password change goes on as item 2 says). They are not listed, and End of one answers the one 404 body. Every write of the file starts from the in-memory set, which no longer holds them, so the next successful write of any cause saves the removal; there is no separate retry.
   - **Accepted risk** (Chief Architect checkpoint 1): a failing disk plus a gateway restart before any successful write brings an unexpired ended sign-in back (it is still in the file) until its 24 hours end. The docs say so (FR-099, DOC-009); nothing promises crash-safe revocation when no write succeeded. An entry past its 24 hours is refused by its `issued_at` after any restart, and its leftover is pruned by the next write.
2. *Password change and sign-in share the registry lock* (R3-CRIT-001). Local sign-in (`HandleLogin`) holds the registry lock for its whole operation: check the password, then write the bearer token to `config.json` (taking `configMu` inside), then write the new sign-in to the file and publish it. A password change holds it for its whole operation: check the current password (wrong → 401 "current password is incorrect" as today, nothing changed), then end every sign-in of the account as in item 1, then write the new password hash and the cleared app tokens to `config.json`. So a sign-in that started before the change is finished and in the set when the change ends every sign-in; one that starts after waits for the lock and checks the new password. If the file write fails, the ended sign-ins stay refused in memory as in item 1 (ERROR logged, accepted risk) and the password still changes. If the `config.json` write fails, the answer is 500 as today, the password and app tokens are unchanged, and every browser is signed out; the person signs in with the old password.
   - **A failed write of a sign-in leaves no half state** (grill R4-MAJ-003). When the `config.json` write or the sign-in file write of a sign-in fails, memory, `config.json` and `browser_sessions.json` all keep their previous state, the answer is 500 as a failed sign-in is today, and no existing app token is lost (the bearer-token cap may evict an old token only as part of a sign-in that is saved). The backend developer picks the write order that guarantees this.
3. *Eviction by an 11th sign-in* writes first: the new sign-in and the removal of the evicted one are one write of the file, inside the sign-in's locked operation. Only when it is saved is the evicted id marked ended, its grants revoked and its sockets closed. A failed write changes nothing: the sign-in answers 500 as a failed sign-in does today.
4. *Expiry* needs no write: an entry is refused from `issued_at + 24 h` whatever the file says. The next write prunes it. Open sockets of an expired sign-in are found by a check at least once a second. The check reads the published set (never the registry lock) and closes each socket through the socket registry's own lock as in item 5, so it never waits behind a file write; the sockets are closed within 15 s of `issued_at + 24 h` (detection and closing together).
5. *Closing a socket.* Refusal at the handshake and closing an established socket are two paths.
   - **Handshake.** A socket of an ended or expired sign-in that is not yet registered (a reconnect, or a registration refused by item 6) is upgraded and refused through `websocket.go::refuseWSAuth`: the generated `ErrorFrame` (`type: error`, `message`) and close 1008, written directly, because no writer goroutine runs yet. That is the only use of the direct writers.
   - **Established socket.** *Close* only puts a one-time terminal request, carrying the moment of ending, into a one-slot channel that the socket's own writer goroutine reads with priority over queued frames (the pattern `wsConn.closeCatchUp` already uses for 4008 through `closeReq`). It neither blocks nor writes, and it sets no deadline from outside the writer. A write already in progress ends within the writer's existing per-write deadline, `websocket.go::wsWriteWait` (10 s), so the writer reaches the request in time. The writer then writes the same generated `ErrorFrame` shape as the handshake (`type: error`, `message` "This browser's sign-in has ended.") and close 1008 (reason "sign-in ended"), with its usual per-write deadline but never later than 15 s after the moment of ending, then closes the network connection and exits. No timer is involved.
   - The chat socket uses `WSHandler.writePump` (its terminal request goes beside `closeReq`; the nil ping sentinel on `sendCh` is not reused; on exit it closes the network connection, which today's `wsConn.close` does not do). The live-browser socket uses `BrowserWSHandler.writePump` (a terminal request of its own, not a frame on the 64-slot `sendCh`); `browserWSConn.close` closes the connection, which ends `readLoop` and detaches the WebRTC viewer as today.
   - **Promise.** Within 15 s of the moment of ending (item 1; the 10-second write wait plus the expiry check's 1 s, with margin), the server has closed every socket of that sign-in, however slow the file write is. The `ErrorFrame` and 1008 reach the browser when the connection still carries data; on a stalled or broken connection the browser sees only a dropped connection (1006), reconnects, is refused at the handshake with 1008, and goes to the sign-in screen. Delivery of 1008 on the first connection is best effort; closing is not.
   - An agent's running turn does not depend on the socket and continues (ADR-082).
6. *Requests in flight.* An ordinary REST request is checked once, at authentication: one that authenticated before the end may finish (as any in-flight request does today); one that authenticates after is refused. A socket registration or preview mint that authenticated before the end checks the published set again while holding the socket registry's or grant store's own lock, before it registers or publishes anything, and is refused if the id is ended (FR-095). Because the end publishes the set before it takes that lock, a socket is either registered before the end (and then among the closed ones) or refused; there is no third case.

#### Migration (Q4 A)

At gateway start, when `browser_sessions.json` does not exist, the session store reads the old `session_token_hash` and `session_issued_at` of each user from `config.json` once. An existing hash becomes one entry with `legacy: true`, `label` "Unknown browser" and `device_kind` `unknown`, and the store writes the new file. Its values are computed so that every start computes the same ones until the file is saved:

- `id` = the first 16 characters of the base64url SHA-256 of the fixed prefix `omnipus-legacy-sign-in:` followed by the stored bcrypt hash. It is stable for the same stored hash and reveals nothing usable (the hash is never served).
- `issued_at` = the old `session_issued_at`, so the entry keeps its fixed expiry. An old hash **without** `session_issued_at` (a sign-in made by a build older than 2026-11-11, when the field was added) is not migrated: it is refused like an expired sign-in (Chief Architect 12:31Z).

Once `browser_sessions.json` exists, the store never reads the old fields again. It does not remove them: it never writes `config.json`. They hold the hash of a cookie that expires within 24 hours; whoever next reworks the user configuration type may delete them (no cross-lane work now).

If the write of the new file fails, the gateway logs a sanitised error (no hash, no cookie), keeps serving with the computed entry in memory, and saves it with the next successful write of the set, by any cause (every write starts from the in-memory set); there is no separate retry. If the gateway restarts before any successful write, the file is still missing and the migration runs again with the same derived id and issue time. Nobody is signed out by the update. From the first successful write on, the entry is an ordinary stored entry with its marker, so later starts never repeat the migration or renew its issue time.

**FQ-5: founder question pending, built on A** (Chief Architect 12:35Z; the PM asks). A: an old sign-in without a recorded time is refused, so the small group updating straight from a build older than 11 November 2026 signs in once more. B: keep it working with the rare, unbounded extension of the 24 hours; B brings back one rule (the missing time taken from the `config.json` modification time) and its test.

The legacy entry ends like any other: by End, eviction, Sign out, password change, or 24 hours after its `issued_at`.

#### Threat model (for the security-lead pass)

Realistic risks get a requirement; exotic ones are parked.

| # | Risk | Realistic? | Requirement |
|---|---|---|---|
| T1 | A stolen or forgotten sign-in keeps working after the person ends it, through an open live connection | Yes | FR-084: every end cause makes the server close the sign-in's sockets within 15 s of the moment of ending, through a priority terminal request to each socket's own writer, before the file write (C-1 "Ending is ordered" item 5); FR-095: no new socket is admitted after the end |
| T1b | An ended browser keeps reading through preview links it opened before (Library documents, mail, attachments) | Yes (review CRIT-001) | FR-092: every end cause revokes that browser's preview grants; mints racing the end are refused |
| T2 | A replayed cookie works after 24 h because only the browser drops it | Yes | FR-079: the server refuses a sign-in 24 hours old or older |
| T3 | A planted duplicate cookie (ADR-094 FR-015) defeats recovery or gets re-sent | Yes | FR-086 and FR-093: recovery verifies candidates by secret within its own budget; the id is never trusted |
| T4 | CPU exhaustion from many bcrypt compares per request | Yes | FR-077: one compare for an ordinary request; FR-093: recovery capped at 4 |
| T5 | A cross-site request ends sign-ins | Yes | FR-081: cookie-authenticated mutations need the double-submit CSRF header; a bearer request never acts as a browser sign-in |
| T5b | A framed cross-site preview reads with the new cookie format | Yes (review MAJ-018) | FR-094: the Fetch Metadata cross-site subresource refusal stays in front of every new and legacy cookie path |
| T6 | An attacker holding one stolen sign-in ends the owner's other browsers | Accepted | The owner signs in again and chooses Sign out other browsers, which ends the stolen sign-in (FR-082). Local mode: the owner then changes the password, which ends every sign-in and app token (FR-083) and stops the attacker signing in again. Platform mode (desktop, hosted): there is no password in the gateway; the owner secures the omnipus.ai account with the provider. Whether an omnipus.ai password change ends gateway sign-ins is **Unknown** (provider code is outside this repository), so the docs do not promise it (FR-101, DOC-009). Every end is audited (FR-088) |
| T11 | A failed save makes an ended sign-in come back after a restart | Accepted (Chief Architect checkpoint 1) | C-1 "Ending is ordered": the id is refused at once in memory, the answer is a 500 and an ERROR log, and the next successful write of any cause saves the removal; a failing disk plus a restart before any save brings it back until its 24 hours end, and the docs say so (FR-099) |
| T11b | Another writer brings a removed sign-in back (grill R2-CRIT-001: a `config.json` writer working from an earlier read) | Yes | C-1 Storage: the sign-ins live in their own file with one reader and writer; no `config.json` writer can touch them (FR-100) |
| T12 | An agent tool reads the sign-in hashes or writes a sign-in of its own into the file | Yes | FR-100: `browser_sessions.json` is in `fspolicy.SecretEntriesAlways`; no agent tool reaches it |
| T7 | Probing ids to learn which sign-ins exist | Yes, low | FR-082: one indistinguishable 404 |
| T8 | The list leaks where and how the person works | Yes, low | FR-076: label and device kind only; no IP address, no raw User-Agent |
| T9 | Concurrent sign-ins push the set past 10 | Yes | FR-078: the cap is enforced under the registry lock, inside the one serialised write of the sign-in file |
| T10 | No record of who ended what | Yes | FR-088 |

Parked (exotic): timing differences between "unknown id" and "known id, wrong secret"; a forged User-Agent mislabelling a row (the label is informational, documented); binding a sign-in to an IP address or device fingerprint; a clock that jumps backwards (behaviour stated in D-6 row 6); more than one human account (`GatewayConfig.Users` "holds at most one entry"); content already downloaded before an end.

---

## API and Data

| Endpoint | New / Changed | Request / Response |
|---|---|---|
| `GET /auth/browser-sessions` | new | `BrowserSessionList`; 401 / 403 / 500 |
| `DELETE /auth/browser-sessions/{id}` | new | 204 / 401 / 403 / 404 / 409 / 500 (C-1 response matrix) |
| `POST /auth/browser-sessions/sign-out-others` | new | `BrowserSessionsSignOutOthersResponse`; 401 / 403 / 409 / 500 |
| `POST /auth/login`, `/onboarding/complete`, platform sign-in callback | behaviour | add a sign-in to the set instead of overwriting the slot. `POST /auth/login` keeps minting a bearer token too (capped at 10, FR-087) |
| `POST /auth/logout` | behaviour | ends the caller's own browser sign-in and its preview grants, and revokes the presented bearer token as today; new uncoded 500 when this browser's removal could not be saved |
| `POST /auth/change-password` (local mode only) | behaviour (stated) | ends every browser sign-in and every app token (today's `HandleChangePassword`) |
| Library, mail and attachment preview mint routes | behaviour | grants minted by a browser sign-in are keyed by its id |
| Stored: `$OMNIPUS_HOME/browser_sessions.json` | new | its own file, not `config.json`; five required properties plus optional `legacy` per entry (C-1 Storage); never served by any route (FR-089) |

---
## User Stories & Acceptance Criteria

### User Story 7 — Stay signed in on several browsers (Priority: P1)

A person wants to use Omnipus on a laptop and a phone at the same time. Today signing in on one signs the other out (#689, #1595). Up to 10 browsers may be signed in at once; an 11th sign-in ends the one used longest ago (Q1 A, S-Q14 A); last use is kept in memory only, so after a restart browsers not used since then go first, earliest sign-in first (Q113 B). Sign out ends this browser only (Q2 A). In local sign-in mode, changing the password ends every sign-in and every app token, as today. Nobody is signed out by the update (Q4 A).

**Why this priority**: founder-set P1 (#1096 epic); it removes a daily annoyance and a test-script hazard.

**Independent Test**: sign in from up to 11 separate browsers or cookie jars and check which remain signed in after each step.

**Acceptance Scenarios**:

1. **Given** browser A is signed in, **When** the same person signs in on browser B, **Then** both A and B stay signed in.
2. **Given** 10 browsers are signed in, **When** an 11th signs in, **Then** the one used longest ago is signed out and the other nine stay signed in.
3. **Given** browsers A and B are signed in, **When** the person chooses Sign out on A, **Then** A is signed out and B stays signed in.
4. **Given** a local-mode install, browsers A and B are signed in and a script holds an app token, **When** the person changes the password on A, **Then** A, B and the script are all signed out.
5. **Given** a person signed in before the update, **When** the update is installed and they continue working, **Then** they stay signed in.
6. **Given** a sign-in made 24 hours ago or earlier, **When** a request is made with it, **Then** it is refused.
7. **Given** browser B has a chat open with a live connection, **When** its sign-in is ended from browser A, **Then** B's live connection closes within 15 seconds and its next action leads to the sign-in screen.
8. **Given** a page planted a second cookie with the sign-in cookie's name, **When** the next request arrives, **Then** the sign-in protection still answers as it does today (clears the planted cookie, re-sends the genuine one, refuses changes).
9. **Given** browser B opened a document, mail or attachment preview, **When** B's sign-in ends in any way, **Then** that preview link stops working, while other browsers' previews keep working.
10. **Given** 10 browsers are signed in and the gateway restarted, browser A (signed in at 09:00) was not used since the restart and browser B (signed in at 08:00) was used after the restart, **When** an 11th browser signs in, **Then** A is signed out, because a browser not used since the restart goes first, earliest sign-in first (Q113 B).
11. **Given** End of browser B could not be saved, **When** the person looks at the list and B makes a request, **Then** the End showed an error, B is not listed and is refused, and the next successful save removes B for good; only a restart before any save could let B in again (the accepted risk).

### User Story 8 — See and end signed-in browsers (Priority: P1)

A person who lost a phone, or used a shared computer, wants to see where they are signed in and end the ones they no longer use (Q3 A, S-Q9 A).

**Why this priority**: the list and the End button are what make multi-browser sign-in safe.

**Independent Test**: with three browsers signed in, open Settings → Sign-in on one of them; end one, then sign out the rest.

**Acceptance Scenarios**:

1. **Given** three browsers are signed in, **When** Sign-in opens on one of them, **Then** three rows show browser and system, and last use; this browser is marked "This browser" and has no End button.
2. **Given** that list, **When** the person ends another browser and confirms, **Then** that row disappears and that browser is signed out.
3. **Given** that list, **When** the person chooses Sign out other browsers and confirms, **Then** only this browser remains, and the confirmation said "You stay signed in here".
4. **Given** only this browser is signed in, **When** Sign-in opens, **Then** this browser's row shows and below it "No other browsers are signed in".
5. **Given** a row whose browser was already signed out elsewhere, **When** the person ends it, **Then** the row goes away and the section says "That browser was already signed out."
6. **Given** the list cannot be loaded, **When** Sign-in opens, **Then** an error notice says the signed-in browsers could not be loaded and offers Retry.
7. **Given** a script using the command-line token, **When** it asks for the list, **Then** it is refused, because only a signed-in person may see or end sign-ins.
8. **Given** the person ends a browser and no answer arrives, **When** the request fails without an answer or reaches its 15-second limit, **Then** the section reloads the list and then says that no answer was received, and whether the list could be refreshed.
9. **Given** the person chooses Sign out in the account menu, **When** the server answers that the sign-out could not be saved, or no answer is received, **Then** the sign-in screen says so and tells the person how to make sure (FR-105).

### Edge Cases

- **The browser marked "This browser" is ended by another browser.** Its next request is refused and the page goes to the sign-in screen with no error page in between. Unsent messages are not kept and the notice says how many; a message whose delivery is unknown is named as such; after signing in again the person is back on the same chat (#1146, FR-097).
- **The gateway restarts.** Every live sign-in stays valid. Last use starts empty; rows show "Not used since the server restarted" until used, and those go first on eviction, earliest sign-in first (FR-091, Q113 B).
- **A save of an ended sign-in fails.** The action answers with an error; the sign-in is refused at once and no longer listed; the next successful save removes it; a restart before any successful save would let it work again, unless its 24 hours have passed (accepted risk, FR-099).
- **The sign-in file is unreadable at start.** Every browser has to sign in again; the old single-slot sign-in is never revived (FR-100).
- **Two sign-ins arrive at the same moment with 10 already live.** One sign-in is ended per new sign-in, and the set never holds more than 10.
- **The desktop app's claim step** gives the app the same sign-in as the system browser that completed it; the list shows it once.
- **A request carries both a session cookie and a bearer token.** It is a bearer request: no current browser sign-in, no CSRF check (as today), and it cannot use Sign out other browsers (409).
- **A preview link was opened in browser B before B was ended.** The link stops working; what B already downloaded stays on B.

## User Journey

1. The person opens Settings → Sign-in from the account menu, from Settings search ("browsers", "signed in", "sign out other browsers"), from a bookmark (`?tab=signin`) or from an old link (`?tab=devices`).
2. The section loads the list. This browser is first and marked "This browser"; the others show their browser, system, sign-in time and last use.
3. The person picks a row by its label and presses End, or presses "Sign out other browsers…".
4. A confirmation names what ends and that this browser stays signed in. Confirming acts **at once**: End and Sign out other browsers are immediate actions, not Settings drafts; the Save bar never shows them and Discard never undoes them.
5. The result shows inline in the section (UI tables below): done, already gone, an error answer, or could not tell. The list reloads after every action, success or not.
6. The ended browser's next request or live connection leads it to the sign-in screen with a neutral notice; after signing in again it returns to the place it was on (FR-097).

## UI Screens and States

The section is one card list. All copy below is exact; `<label>` is the row's label, escaped as text. Reasons in error lines are only the two observed kinds: "no answer was received from the server" (no HTTP answer: a network failure or the 15-second limit of FR-106) or "the server answered with an error" (an HTTP error without a known code). No status code, path or internal text appears. A missing answer never claims the action did or did not happen (R2-MIN-002).

| State | What shows | Actions available | Moves to |
|---|---|---|---|
| S1 Initial load | Spinner "Loading Sign-in…" and three Skeleton rows; `aria-busy` on the list | none | S2, S3 |
| S2 Loaded | Rows (current first); the limit line "Up to 10 browsers stay signed in at once. Signing in on an 11th ends the one used longest ago. After the server restarts, browsers not used since then are ended first, earliest sign-in first."; "Sign out other browsers…" when at least one other row exists | End per other row; Sign out other browsers… | S4, S5, S6 |
| S2a Only this browser | This browser's row, then Empty "No other browsers are signed in"; no bulk button | none | S5 (reload) |
| S3 Initial load failed | Callout (error): "Signed-in browsers could not be loaded: <reason>." | Retry | S1 |
| S4 Action pending (single or bulk) | The confirmation's button shows its pending state (`ConfirmDialog` pending) with "Ending…" or "Signing out…"; every other End and the bulk button are disabled; the target is held by id, so rows re-ordering cannot change it | none: Escape and Cancel do nothing while pending. The request has a 15-second limit (FR-106); at the limit it counts as "no answer", the dialog closes and the section reconciles | S5 |
| S5 Reload after action, or Retry | Rows stay visible while reloading; after an action with no answer, Spinner "Checking the list…" above the rows | as S2 | S6, S5a |
| S5a Reload failed, stale rows kept | Callout (warning) above the rows: "The list could not be refreshed: <reason>. It may be out of date." | Retry; End and bulk stay enabled (the server decides; a gone row answers 404) | S5 |
| S6 Outcome (inline, polite live region, one announcement after the reload finished, no toast) | see the outcome table below | as S2 | S2 |

| Outcome | Inline text | Row result |
|---|---|---|
| End: 204 | "<label> is signed out." | row gone after reload |
| End: 404 | "That browser was already signed out." | row gone after reload |
| End: 500 (also the uncoded "Signed out, but the change could not be saved"), or another error answer | "Ending <label> answered with an error. The list below shows the current state." | whatever the reload shows |
| End: no answer, list refreshed | "No answer was received for ending <label>. The list below has been refreshed." | whatever the reload shows |
| End: no answer, refresh failed | "No answer was received for ending <label>, and the list could not be refreshed. It may be out of date." | rows kept; the S5a warning shows without a second announcement |
| Bulk: 200 `{ended: n}` | n = 1: "1 other browser is signed out."; n > 1: "<n> other browsers are signed out."; n = 0: "No other browsers were signed in." | only this row after reload |
| Bulk: 500 (also the uncoded "Signed out, but the change could not be saved"), or another error answer | "Signing out other browsers answered with an error. The list below shows the current state." | whatever the reload shows |
| Bulk: no answer, list refreshed | "No answer was received for signing out other browsers. The list below has been refreshed." | per reload |
| Bulk: no answer, refresh failed | "No answer was received for signing out other browsers, and the list could not be refreshed. It may be out of date." | rows kept; S5a without a second announcement |
| Any action: 401 (this browser's own sign-in ended meanwhile) | none here; the app goes to the sign-in screen (FR-097) | — |

Row anatomy: device icon (from `device_kind`), label, "Signed in <relative time>", and either "Last used <relative time>" or, when `last_used_at` is absent, "Not used since the server restarted". The current row adds the "This browser" badge (icon and word) and has no End button.

Manual Sign out (account menu, `Sidebar.tsx::handleLogout`; FR-105). It waits for the logout answer for at most 15 seconds (FR-106), then always clears local state and goes to the sign-in screen, as today. The sign-in screen shows one notice (Callout, polite) for the result:

| Logout result | Notice on the sign-in screen |
|---|---|
| 204 | none (today's behaviour) |
| 500 (also the uncoded "Signed out, but the change could not be saved") or another error answer | "The server answered with an error, so this browser's sign-in may still work. To end it for sure, sign in and choose Sign out other browsers in Settings → Sign-in." |
| no answer (network failure or the 15-second limit) | "No answer was received from the server, so this browser's sign-in may still work. To end it for sure, sign in and choose Sign out other browsers in Settings → Sign-in." |

The recovery never needs the ended sign-in: signing in again makes a new sign-in, and Sign out other browsers ends the old one. While the manual sign-out waits for its answer, a 1008 close or a 401 on this browser does not start `forceLogout`'s own notice; the manual result decides the notice. The notice is carried across the redirect as a result code only (no text, no message content), in memory and, where available, in session storage (FR-104).

Confirmations use the existing `ConfirmDialog` (destructive variant):
- End: title "End this browser's sign-in?", body "<label> will be signed out. You stay signed in here.", buttons "Cancel" and "End sign-in".
- Bulk: title "Sign out other browsers?", body "Every browser except this one will be signed out. You stay signed in here.", buttons "Cancel" and "Sign out other browsers".

The wireframe's sample row "Last used 3 days ago" (`app.js:286`) cannot occur while a sign-in lasts 24 hours (founder Q112 A). Fixtures and screenshots use times inside 24 hours, for example "Last used 5 hours ago"; no implementation copies the wireframe sample.

## Accessibility and Keyboard

The Settings spec's rules apply (one focus ring, dialog stacking, 44 × 44 px targets, narrow-screen reflow, reduced motion). In addition:
- Each End button's accessible name is "End <label>" ("End Safari on iPadOS"); "This browser" carries an icon and the word, not colour only.
- When no request is pending, Cancel or Escape closes a confirmation and returns focus to the button that opened it. While a request is pending, Escape and Cancel do nothing: Cancel is disabled by `ConfirmDialog`, and the Sign-in section ignores `onOpenChange(false)` while its request is pending (the shared component is not changed). The wait ends after at most 15 seconds (FR-106); the dialog then closes and focus follows the completed-action rule below.
- Each outcome in the outcome table is announced once through the section's polite live region (`role="status"`); a Callout that needs action uses its own alert semantics. No toast.
- After a completed End, focus moves to the End button of the row that now sits where the removed row was, else the previous row's End, else "Sign out other browsers…" if shown, else the section heading (focusable with `tabIndex={-1}`). After a bulk sign-out, or when the target row is gone after a 404, focus goes to the section heading. A disabled control never receives focus.
- When the opener row disappears because the list reloaded while its dialog was open, the dialog stays until answered; afterwards focus follows the rule above.

## Design-System Components

Catalogued only: `Card` rows (the catalog has no `Item`), `Badge`, `Button`, `ConfirmDialog` (End and bulk confirmations; it carries the destructive and pending states), `Empty`, `Callout`, `Skeleton`, `Spinner`. No new kit component.

## Changes to the Settings package (same #1519 landing)

Showing Sign-in reverses the "Sign-in is hidden in this package" rules of `docs/internal/specs/settings-redesign-spec.md`. When lane C lands in #1519, these clauses of that spec are superseded by this one (team-lead records the amendment in the parent spec; this correction does not edit it):

| Parent clause | Becomes |
|---|---|
| FR-001 and US-1 AS1: 12 sections, "Sign-in is hidden in this package" | 13 sections; the Security group is Protection, Sandbox & network, Keys & secrets, Programs, Sign-in |
| FR-003, D-3 rows 9 and 17: `?tab=signin` and `?tab=devices` open Providers | both open Sign-in, no error; a differently cased value keeps the unknown-value rule |
| FR-007, D-13 row 10: "Signed-in browsers are not in Settings yet." | the search entries "Signed-in browsers" and "Sign out other browsers" open Sign-in; the note is removed. The device-pairing notice "Device pairing is not available in Settings at the moment." stays |
| FR-055: no Sign-in section | the Sign-in part is removed; no device-pairing control appears, even with `sandbox.experimental.device_pairing_enabled` true (epic #2055) |
| scenario "Sign-in is hidden in this package" and its tests (`settingsRoute.legacyTabs.test`, `settingsSearch.test` D-13 row 10, `settingsMap.test`) | rewritten to the rows above |

Code that carries it (lane C-FE): `settingsSections.ts::SETTINGS_SECTIONS` gains `{ id: 'signin', label: 'Sign-in', group: 1 }` after `programs`, description "Browsers signed in to your account. End one you no longer use."; the `devices` alias maps to `signin`; `SETTINGS_SEARCH_INDEX` replaces the noted entry with `S('signin', 'Signed-in browsers', 'Browsers signed in to your account.')` and adds `S('signin', 'Sign out other browsers', 'End every sign-in except this browser.')`; `SettingsSectionBody.tsx::SettingsSectionBody` gains `case 'signin'` rendering the new `SignInSection`. Not touched: `src/components/settings/DataSection.tsx`, spec FR-061 and `DataSection.backup-removal-1919.test.tsx` (Team A; Chief Architect ruling 08:29Z, #1094 point 10).

## Security and User Promises

- Focus areas (security-lead review regardless of size): gateway auth and sign-ins (`rest_auth.go`, `middleware/session_cookie.go`, `planted_cookie.go`, `csrf.go`), WebSocket authentication, preview grants.
- `docs/security.md` promises that logout revokes temporary previews and that mail is fetched fresh per request (`docs/security.md::Mail metadata and temporary previews`). This package extends the promise to every way a sign-in ends (DOC-009).
- Threat model: C-1 (T1 to T11).
- Ending a sign-in is promised as "refused at once"; it is promised to survive a restart only once its removal is saved, and the screen says when it is not (FR-099, FR-105).
- The sign-in file is protected from agent tools like `config.json` and `credentials.json` (FR-100).
- Recovery promises follow the auth mode (FR-101).

---

## Behavioral Contract

Primary flows:
- When a person signs in, the system keeps their other browser sign-ins, up to 10 in total.
- When an 11th browser signs in, the system ends the sign-in used longest ago.
- When a sign-in is ended, the system refuses that browser's next request, closes its live connections within 15 seconds (the closing message itself may not arrive on a broken connection), and stops its preview links.
- When the person chooses Sign out, the system ends this browser only.
- When the password changes (local mode), the system ends every browser sign-in and every app token.
- When the removal of an ended sign-in cannot be saved, the system keeps refusing it, answers with an error, and saves the removal with its next successful write.

Error flows:
- When a sign-in id is unknown, malformed, already ended or expired, the system gives one "not found" answer.
- When someone asks to end the sign-in they are using, the system refuses and points to Sign out.
- When a request carries a bearer token, the system never treats it as a browser sign-in.
- When a cross-site page makes a subresource request with the cookie, the system ignores the cookie before checking it: 401 on authenticated routes, anonymous on optional-auth routes.
- When an ended browser's live connection is refused, the client sees close code 1008 and goes to the sign-in screen; an ordinary network drop does not sign it out.

Boundary conditions:
- When exactly 10 browsers are signed in, the system ends none; the 11th sign-in ends exactly one.
- When a sign-in is exactly 24 hours old, the system refuses it.

## Explicit Non-Behaviors & Safeguards

### Qualitative Prohibitions

- The system must not offer "Sign out everywhere"; Sign out ends this browser only (Q2 A).
- The system must not store or show a browser's IP address or raw User-Agent (T8).
- The system must not end app (bearer) tokens when browsers are ended or signed out; only a password change does, as today.
- The system must not trust the public id as proof of a sign-in; only the secret proves it.
- The system must not store the plaintext cookie anywhere, including as a preview-grant key.
- The system must not stop an agent's running turn because a browser's socket closed (ADR-082).
- The UI must say "browser" and "sign-in", never "session" alone (FR-074), because "Clear all sessions" in Data & retention means chat sessions.
- The system must not answer 204 or 200 when the removal of an ended sign-in was not saved, and the UI must not say a sign-out is done when the server answered with an error (FR-099).
- The forced sign-in notice must not guess a cause ("possibly because you signed in elsewhere", "expired") and must not say "Please" (FR-097).
- The UI must not label a message whose delivery is unknown as "not sent" (FR-097).
- The UI must not say an action happened, or did not happen, when no answer was received, and must not say "the server could not be reached" for a request that only got no answer in time (FR-106, R2-MIN-002).
- The session store must not write `config.json`, and no other code may read or write `browser_sessions.json` (FR-100).
- A revocation path must not write to an established socket directly, and must not hold the session registry lock while any socket is written (FR-084).
- The docs must not promise that an omnipus.ai password change ends gateway sign-ins (FR-101).

### Machine-Verifiable Constraints

**Error Codes / Messages**:
- The full response matrix and fixed error bodies are in C-1. Summary: `GET /auth/browser-sessions` → 200 `BrowserSessionList`; CLI token, dev bypass or legacy env token → 403 `person_session_required`; none → 401.
- `DELETE /auth/browser-sessions/{id}` → 204 for another live sign-in whose removal is saved; 404 `browser_session_not_found` (one fixed body) for unknown, malformed, removed or expired; 409 `browser_session_is_current` for the caller's own; uncoded 500 `{"error":"Signed out, but the change could not be saved"}` when the removal could not be saved (the sign-in is still ended).
- `POST /auth/browser-sessions/sign-out-others` → 200 `{ended: n}`; 409 `browser_session_required` when the request is not authenticated by a browser sign-in; the same uncoded 500 when the removals could not be saved.
- `POST /auth/logout` → 204 as today; the same uncoded 500 when this browser's removal could not be saved (cookies still cleared).
- A request whose sign-in was issued 24 h ago or earlier → 401 on authenticated routes; anonymous on optional-auth routes.
- A preview, mail or attachment link minted by an ended sign-in → the same refusal an unknown preview token gets today.

**Performance Bounds**:
- An ordinary request with one session cookie MUST cost at most 1 bcrypt comparison, for new and legacy cookies.
- The duplicate-cookie recovery path MUST cost at most `plantedResendMaxComparisons` (4) comparisons per request.
- After a sign-in ends, the server MUST have closed its WebSocket connections within 15 s of the moment of ending (for expiry: of `issued_at + 24 h`), whatever the file write does; the 1008 frame is best effort on a broken connection.
- No WebSocket write MAY happen while the session registry lock is held, and none outside the socket's own writer goroutine after registration. A socket's writer and reader goroutines MUST NOT hold or acquire the session registry lock; the expiry check MUST NOT hold it while closing sockets.
- Every Sign-in section request and the manual logout request MUST give up after 15 s on the client (FR-106); the validity recheck after a 401 after 5 s (FR-097).
- Last use MUST NOT cause any file write (Q113 B) and MUST NOT take the registry lock on the request path; it is a per-entry atomic value in memory only.
- A failed write of a sign-in MUST leave memory, `config.json`, `browser_sessions.json` and every existing app token as they were (C-1 item 2).

**Scope Boundaries**:
- The system MUST NOT change the sign-in lifetime of 24 hours (founder Q112 A).
- The system MUST NOT stop minting a bearer token on `POST /auth/login` or change `MaxUserTokens` (MAJ-009; a separate decision).
- The system MUST NOT add an agent tool or a `set_config` path for sign-ins.

## Integration Boundaries

### Gateway REST API (SPA ↔ gateway)
- **Data in / out**: the three endpoints; login, logout, change-password, onboarding and platform sign-in. Every client request of the Sign-in section and of manual Sign out has a 15-second limit (FR-106).
- **Contract**: `contracts/openapi.yaml` and the three schemas.
- **On failure**: the Sign-in section's states S3, S5a and the outcome table (UI Screens and States).

### Gateway WebSockets (chat, live browser)
- **Data in / out**: no new frames. When the sign-in of an open socket ends, the socket's own writer sends the generated `ErrorFrame` (`type`, `message`) and close code 1008 (policy violation), within 15 s of the moment of ending (the writer's existing 10-second write wait, `wsWriteWait`, bounds a write in progress; C-1 "Ending is ordered" item 5), on the chat socket and the live-browser socket alike; registration re-checks the sign-in under the registry lock. A socket that is not yet registered, and every reconnect of an ended sign-in, is upgraded and refused through `websocket.go::refuseWSAuth` (1008), never with an HTTP 401 before the upgrade.
- **Contract**: `contracts/asyncapi.yaml` `info.description` and `channels.browser.description` corrected (C-1 table); no frame or channel change.
- **On failure**: the chat client already routes 1008 to `forceLogout` (`src/lib/ws.ts::WsConnection._handleClose`). The live-browser client does not today: lane C frontend changes `src/lib/browserLiveWs.ts::BrowserLiveWsConnection._createSocket` so that 1008 calls `forceLogout` and the preceding `error` frame paints no error message (R2-MAJ-002). An ordinary transport close (for example 1006) keeps reconnecting in both clients and never signs the person out; after an end, that reconnect is refused with 1008 and so reaches the sign-in screen (FR-084, FR-097).

### Preview grants (Library, mail, attachments)
- **Data in / out**: grants keyed by `browser:<id>` for cookie requests.
- **On failure**: a revoked grant answers like an unknown token.

## Ambiguity Warnings

| # | What's Ambiguous | Likely Agent Assumption | Question to Resolve |
|---|---|---|---|
| 1 | Which browsers and systems the label recognises | Pull in a User-Agent parsing library | No new dependency: the fixed rules and fixtures of Dataset D-16; anything else "Unknown browser" |
| 2 | Which credential wins when a request has both a cookie and a bearer header | The cookie | The bearer: CSRF already skips such requests, so they must not act as a browser sign-in |
| 3 | Whether last use survives a restart | Flush it to disk | No: memory only (founder Q113 B); after a restart unused sign-ins go first, earliest sign-in first (FR-091) |
| 6 | Where sign-ins are stored | Under `gateway.users[]` in `config.json`, as the round-1 text said | Their own file `browser_sessions.json` (FR-100, Chief Architect ruling 11:03Z) |
| 7 | How to close an ended socket | Call `refuseWSAuth` from the revocation path | Only through the socket's own writer, by a priority terminal request; the existing 10-second write wait is the bound, so closed within 15 s (FR-084, C-1 item 5) |
| 5 | What a failed save of an end means | Answer 404 on retry, or roll the end back | Neither: refused at once in memory, plain 500 and an ERROR log, saved by the next successful write; a restart before that is an accepted risk (C-1, FR-099) |
| 4 | Exact error and notice text | Invent wording | Use this spec's text; frontend-lead applies omnipus-voice |

---

## BDD Scenarios

Expected values come from this spec, the contract and the founder answers — never from today's implementation.

### Feature: Several browsers signed in (User Story 7)

#### Scenario: Signing in on a second browser keeps the first
**Traces to**: User Story 7, Acceptance Scenario 1
**Category**: Happy Path
- **Given** browser A is signed in
- **When** the same person signs in on browser B
- **Then** an authenticated request from A answers 200 and one from B answers 200

#### Scenario Outline: The 11th sign-in ends the one used longest ago
**Traces to**: User Story 7, Acceptance Scenario 2
**Category**: Edge Case
- **Given** `<live>` live sign-ins with the last-use times in `<state>`
- **When** a new browser signs in
- **Then** `<ended>` is signed out and the set holds `<after>` sign-ins

**Examples**: Dataset D-5.

#### Scenario: Sign out ends only this browser
**Traces to**: User Story 7, Acceptance Scenario 3
**Category**: Happy Path
- **Given** browsers A and B signed in
- **When** A sends `POST /auth/logout`
- **Then** A's next authenticated request answers 401 and B's answers 200

#### Scenario: A password change ends every sign-in
**Traces to**: User Story 7, Acceptance Scenario 4
**Category**: Happy Path
- **Given** a local-mode install, browsers A and B signed in, and a script holding an app token from `POST /auth/login`
- **When** A changes the password
- **Then** authenticated requests from A, B and the script all answer 401
- **And** when instead the write of the sign-in file fails, the password still changes, A, B and the script answer 401, and A's and B's entries stay in the file until the next successful write (C-1 item 1, accepted risk); when the `config.json` write fails, the answer is 500, A and B answer 401, and the script and the old password still work; with a wrong current password nothing changes and all three still answer 200 (C-1 "Ending is ordered" item 2)

#### Scenario Outline: A sign-in racing a password change never survives it
**Traces to**: User Story 7, Acceptance Scenario 4
**Category**: Edge Case
- **Given** a local-mode install with browser A signed in, and browser C signing in with the old password at the same time as A changes the password (test barriers)
- **When** `<order>`
- **Then** `<result>`, and after the change no browser sign-in made with the old password answers 200

**Examples**:

| order | result |
|---|---|
| C's sign-in holds the registry lock first; the password change waits, then runs | C's sign-in answered 200 and was then ended by the change; C's cookie answers 401 |
| the password change holds the lock first; C's sign-in waits, then checks the password | C's sign-in answers 401 (wrong password); no entry for C exists |

#### Scenario: The sign-in from before the update keeps working
**Traces to**: User Story 7, Acceptance Scenario 5
**Category**: Happy Path
- **Given** a `config.json` with one `session_token_hash` and `session_issued_at` 2 hours ago, and a browser holding the matching cookie (no id prefix)
- **When** the updated gateway starts and the browser makes a request
- **Then** the request answers 200, the list shows one sign-in marked current with the browser's label, and `browser_sessions.json` exists (mode 0600) with one entry marked `legacy: true`; `config.json` is byte-for-byte unchanged

#### Scenario Outline: A sign-in older than its lifetime is refused
**Traces to**: User Story 7, Acceptance Scenario 6
**Category**: Edge Case
- **Given** a sign-in issued `<age>` ago
- **When** a request is made with its cookie
- **Then** an authenticated route answers `<status>`

**Examples**: Dataset D-6.

#### Scenario: Ending a sign-in closes its live connection
**Traces to**: User Story 7, Acceptance Scenario 7
**Category**: Happy Path
- **Given** browser B with an open chat WebSocket authenticated by its cookie, driven by the real client (`WsConnection`)
- **When** browser A ends B's sign-in
- **Then** within 15 s B's socket receives an `error` frame and close code 1008, B's client calls `forceLogout` and shows the sign-in screen, and B's reconnect is upgraded and refused with 1008 again
- **And** (control) when instead B's socket is dropped by the network with no close frame (1006) while B's sign-in is live, B reconnects and stays signed in

#### Scenario: The live-browser client alone goes to sign-in on 1008
**Traces to**: User Story 7, Acceptance Scenario 7
**Category**: Error Path
- **Given** browser B with only the live-browser panel open, driven by the real `BrowserLiveWsConnection`, and no chat socket and no HTTP request in flight
- **When** the server sends the `error` frame and closes with 1008
- **Then** the client calls `forceLogout`, B shows the sign-in screen, and the text "Authentication failed for the live browser view" never renders
- **And** (control) a close with 1006 leaves B signed in and the client reconnecting as today (R2-MAJ-002)

#### Scenario Outline: An established socket is closed through its own writer, within 15 s
**Traces to**: User Story 7, Acceptance Scenario 7
**Category**: Edge Case
- **Given** browser B with `<socket state>`
- **When** A ends B (time zero is the moment B's id is marked ended)
- **Then** `<result>`, no write to B's connection happened outside its writer goroutine (race detector on, `-race -count=3`), and the socket-I/O goroutine does not hold or acquire the session registry lock (lock hooks record every registry-lock acquisition with its goroutine)

**Examples**:

| socket state | result |
|---|---|
| a chat socket streaming an agent reply | the `error` frame and 1008 arrive after the frame being written; the connection is closed by 15 s; the agent's turn finishes |
| a chat socket whose peer stopped reading (writer blocked on a full connection) | the blocked write fails at its existing 10-second write deadline (`wsWriteWait`) and the writer closes the connection by 15 s; the client sees 1006, reconnects, and is refused with 1008 at the handshake |
| a chat socket, with the file write held at a test barrier for 30 s (FR-099 seam) | the connection is closed by 15 s while the write is still held; the End answers only after the write |
| a chat socket with a ping in progress | the ping completes or fails, then the terminal frames follow; closed by 15 s |
| three chat sockets and two live-browser sockets of B | all five closed by 15 s; a socket of browser A stays open |
| a live-browser socket with a full 64-frame send buffer | the terminal request is not a buffer frame and still goes first; closed by 15 s; the WebRTC viewer is detached |

#### Scenario Outline: Every way a sign-in ends closes its live connections
**Traces to**: User Story 7, Acceptance Scenario 7
**Category**: Edge Case
- **Given** browser B with an open chat WebSocket and an open live-browser WebSocket
- **When** B's sign-in ends by `<cause>`
- **Then** the server closes both sockets within 15 s, each with the `error` frame and close code 1008 sent by its own writer, and the live-browser viewer is detached

**Examples**:

| cause |
|---|
| End from browser A |
| Sign out other browsers from A |
| Sign out on B |
| password change on A |
| eviction by an 11th sign-in |
| expiry at 24 h |

#### Scenario: The planted-cookie protection still works with several sign-ins
**Traces to**: User Story 7, Acceptance Scenario 8
**Category**: Edge Case
- **Given** browsers A and B signed in, and a request from A carrying A's cookie plus a planted second `omnipus-session` cookie
- **When** the request reaches the gateway
- **Then** the clear set is sent, A's genuine cookie is re-sent with A's original expiry, a state-changing request answers `planted_cookie_cleared`, and B is unaffected

#### Scenario: One password-strength check per request
**Traces to**: User Story 7, Acceptance Scenario 1
**Category**: Edge Case
- **Given** 10 live sign-ins and a request carrying the 10th's cookie
- **When** the request is authenticated
- **Then** exactly 1 bcrypt comparison ran (counted through the compare hook `config.SetCompareHashAndPasswordForTest`)

#### Scenario: Simultaneous sign-ins never exceed the cap
**Traces to**: User Story 7, Acceptance Scenario 2
**Category**: Edge Case
- **Given** 10 live sign-ins S1 to S10 last used at 08:01 to 08:10 (controlled clock), and the clock at 09:00
- **When** 5 sign-ins N1 to N5 arrive at the same time (released together from a test barrier), and no cookie request is made with any of them
- **Then** all 5 answer 200, the set in memory and in `browser_sessions.json` holds exactly N1 to N5 and S6 to S10, and S1 to S5 are refused, because each new sign-in counts as used when it is made (FR-091, R2-MAJ-008)

#### Scenario: A use racing an eviction is ordered by the eviction snapshot
**Traces to**: User Story 7, Acceptance Scenario 2
**Category**: Edge Case
- **Given** 10 live sign-ins where S1 is the one used longest ago, and S1's request is paused at a test barrier just before it stores its last use
- **When** an 11th sign-in runs to completion, and then S1's request resumes
- **Then** S1 was evicted (the eviction's snapshot did not see the use), S1's late store changes nothing, and S1's next request answers 401; in the reverse order (S1's use stored before the 11th sign-in takes its snapshot under the registry lock) S2 is evicted instead
- **And** storing the use never takes the registry lock (lock hooks record no acquisition on the request path)

#### Scenario: A platform-mode sign-in joins the set
**Traces to**: User Story 7, Acceptance Scenario 1
**Category**: Alternate Path
- **Given** a platform-mode gateway with a test provider registered through the real seam (`signin_provider.go::Host`), and browser A signed in through it
- **When** the provider signs in browser B through `Host.IssueSession`, and then re-sends B's sign-in on a second response through `Host.WriteSessionToken` (the claim step)
- **Then** both A and B answer 200, the set holds exactly two entries, B's re-sent cookie keeps B's original expiry, and no third entry exists
- **Note**: this proves the engine side only. The real provider and desktop claim are outside this repository; hands-on row G-28 covers them (FR-101)

#### Scenario: App tokens are not touched
**Traces to**: User Story 7, Acceptance Scenario 3
**Category**: Edge Case
- **Given** a script holding a bearer token from a REST sign-in, and browsers A and B
- **When** A chooses Sign out other browsers
- **Then** the script's bearer request still answers 200

#### Scenario: The configuration read never shows sign-ins
**Traces to**: User Story 7, Acceptance Scenario 1
**Category**: Error Path
- **Given** two live sign-ins (one legacy, so `config.json` still holds the old `session_token_hash`), and two stored bearer tokens
- **When** `GET /config` is called
- **Then** the response contains no `sessions`, `session_token_hash` or `hash` key under any user, and no string matching a bcrypt hash (`^\$2[aby]\$`)

#### Scenario: Sign-in events are audited
**Traces to**: User Story 7, Acceptance Scenarios 2, 3
**Category**: Alternate Path
- **Given** an empty audit log and a configured auditor
- **When** a person signs in, ends another browser, signs out two other browsers, signs out, an 11th sign-in evicts one, one sign-in expires, one End's save fails, and (local mode) the password changes with two browsers signed in
- **Then** the log holds exactly: one `browser_sign_in.created` per sign-in, one `browser_sign_in.ended` per ended id with its cause (`end`, `sign_out_others`, `sign_out`, `eviction`, `expiry`, `password_change`) — two for the bulk call and two for the password change — and for the failed save one `browser_sign_in.ended` with `saved: false`; each names the account and the sign-in id; none holds a cookie value or hash
- **And** with no auditor configured the same steps write nothing and answer the same

#### Scenario: A gateway restart keeps every sign-in
**Traces to**: User Story 7, Acceptance Scenario 5
**Category**: Edge Case
- **Given** browsers A and B signed in, B last used 1 minute ago
- **When** the gateway restarts and A opens the list before B makes a request
- **Then** A and B both answer 200; B's row has no `last_used_at` ("Not used since the server restarted"); A's row has a `last_used_at` from the list request itself; `browser_sessions.json` holds no `last_used_at` property
- **And** after B makes a request, B's row has a `last_used_at` at that request's time

### Feature: Signed-in browsers list (User Story 8)

#### Scenario: The list shows every signed-in browser
**Traces to**: User Story 8, Acceptance Scenario 1
**Category**: Happy Path
- **Given** sign-ins from "Chrome on macOS" (this browser), "Safari on iPadOS" (used 2 hours ago) and "Firefox on Linux" (used 5 hours ago)
- **When** Sign-in opens in Chrome
- **Then** three rows show in that order; the first carries "This browser" and no End button; the others carry End
- **And** the line "Up to 10 browsers stay signed in at once. Signing in on an 11th ends the one used longest ago. After the server restarts, browsers not used since then are ended first, earliest sign-in first." shows
- **And** the response carries only the `BrowserSession` properties (no hash, address or raw User-Agent), and a label containing markup renders as text

#### Scenario: Ending another browser
**Traces to**: User Story 8, Acceptance Scenario 2
**Category**: Happy Path
- **Given** the list from the previous scenario
- **When** the person presses "End Safari on iPadOS" and confirms "End sign-in"
- **Then** that row is gone, and Safari's next request answers 401

#### Scenario: Signing out every other browser
**Traces to**: User Story 8, Acceptance Scenario 3
**Category**: Happy Path
- **Given** three sign-ins with Chrome current
- **When** the person chooses "Sign out other browsers…" and confirms
- **Then** the confirm said "You stay signed in here", the answer was `{"ended": 2}`, only Chrome's row remains, and Chrome stays signed in

#### Scenario: Only this browser is signed in
**Traces to**: User Story 8, Acceptance Scenario 4
**Category**: Alternate Path
- **Given** one sign-in
- **When** Sign-in opens
- **Then** this browser's row shows and below it the Empty state "No other browsers are signed in"

#### Scenario: Ending a browser that is already gone
**Traces to**: User Story 8, Acceptance Scenario 5
**Category**: Error Path
- **Given** the list shows Safari, which was meanwhile ended from another browser and its removal saved
- **When** the person ends Safari
- **Then** the server answered 404 `browser_session_not_found`, the list reloads without Safari, the section says "That browser was already signed out.", and focus is on the section heading

#### Scenario: An End whose save fails is refused at once and saved by the next write
**Traces to**: User Story 7, Acceptance Scenario 11
**Category**: Error Path
- **Given** browsers A and B signed in, and the sign-in file write made to fail through the write-failure seam (FR-099)
- **When** A ends B
- **Then** the answer is 500 with body exactly `{"error":"Signed out, but the change could not be saved"}` (no `code`); one ERROR is logged naming the failed save, with no hash and no cookie; B's next request answers 401; B's socket closes and B's previews are refused; `browser_sessions.json` still holds B's entry; the list does not show B; the section shows the error-answer text
- **When** A ends B again while the write still fails
- **Then** the answer is the one 404 body (B is no longer in the set)
- **When** the seam is cleared and a new browser C signs in
- **Then** `browser_sessions.json` holds A and C and no longer holds B, and after a gateway restart B's old cookie answers 401
- **And** (the accepted risk, stated honestly) when instead the gateway restarts while the write still fails and before any successful write, B's old cookie answers 200 until its 24 hours end; after its 24 hours it answers 401

#### Scenario: Sign out other browsers and Sign out with a failed save
**Traces to**: User Story 7, Acceptance Scenarios 3 and 11
**Category**: Error Path
- **Given** browsers A, B and C signed in and the write seam failing
- **When** A signs out other browsers
- **Then** the answer is the uncoded 500 body above, one ERROR is logged, B and C are refused at once and are not listed, and a second sign-out-others answers 200 `{ended: 0}`
- **And** when A then signs out with the seam failing, the answer is the same 500, both cookies are cleared in the response, A's old cookie answers 401, and the sign-in screen shows the error-answer notice
- **And** when the seam is cleared and a browser D signs in, `browser_sessions.json` holds only D

#### Scenario: A failed save of a new sign-in changes nothing
**Traces to**: User Story 7, Acceptance Scenarios 1 and 4
**Category**: Error Path
- **Given** a local-mode install with 10 browser sign-ins and 10 app tokens from `POST /auth/login` (both caps reached), and in turn each of the two writes of a sign-in made to fail (the sign-in file through the write-failure seam; `config.json` through a read-only test home)
- **When** an 11th browser signs in with the right password
- **Then** the answer is 500 as a failed sign-in is today; all 10 browser sign-ins and all 10 app tokens still answer 200; `config.json` and `browser_sessions.json` are byte-for-byte unchanged; no new sign-in or token works (grill R4-MAJ-003)

#### Scenario Outline: No config.json writer can bring a removed sign-in back
**Traces to**: User Story 7, Acceptance Scenario 11
**Category**: Edge Case
- **Given** browsers A and B signed in, and `config.json` holding a field that `<writer>` rewrites
- **When** `<writer>` has read `config.json` and is paused at a test barrier before it writes; A ends B and gets 204; the writer then completes; the gateway restarts
- **Then** B's old cookie answers 401, `browser_sessions.json` does not hold B, and the writer's own change is in `config.json` (the writer really ran)
- **And** in the reverse order (the writer completes first, then A ends B) the result is the same

**Examples**:

| writer |
|---|
| the config watcher's reload with the SearXNG repair (`gateway_reload.go::setupConfigWatcherPolling` → `config.go::loadConfigInternal` → `searxng_cleanup.go::scrubSearXNGConfig`) |
| the reload's web-search role migration (`gateway_reload.go::executeReload` → `web_search_roles.go::MigrateWebSearchRoles`) |
| a struct-based save (`config.SaveConfig` from an in-memory copy loaded before the end) |
| a Settings save (`PUT /config`) |

#### Scenario: Agent tools cannot reach the sign-in file
**Traces to**: User Story 7, Acceptance Scenario 1
**Category**: Error Path
- **Given** an agent with file tools allowed on its workspace, and `$OMNIPUS_HOME/browser_sessions.json` with two entries
- **When** the agent reads the file, writes it, or lists `$OMNIPUS_HOME` through any file or shell tool path covered by `fspolicy`
- **Then** every read and write is refused as for `credentials.json`, and the file is byte-for-byte unchanged (FR-100)

#### Scenario: An unreadable sign-in file signs everybody out and never revives the old slot
**Traces to**: User Story 7, Acceptance Scenario 5
**Category**: Error Path
- **Given** `config.json` still holding an old `session_token_hash` with `session_issued_at` 1 hour ago, and `browser_sessions.json` present but not valid JSON
- **When** the gateway starts and the old browser and browser A make requests
- **Then** both answer 401, one error is logged naming the unreadable sign-in file and holding no file content, and no legacy entry exists
- **And** after A signs in again, `browser_sessions.json` is valid and holds only A's new entry
- **And** (R3-MAJ-003, stated honestly) when instead the file is deleted after the legacy sign-in was ended and its removal saved, and the gateway restarts within 24 hours of the old `session_issued_at`, the migration runs again and the old browser's cookie answers 200 — the documented reason deletion is not a way to sign out; after those 24 hours it answers 401

#### Scenario: The list cannot be loaded
**Traces to**: User Story 8, Acceptance Scenario 6
**Category**: Error Path
- **Given** `GET /auth/browser-sessions` answers 500
- **When** Sign-in opens
- **Then** the Callout says "Signed-in browsers could not be loaded: the server answered with an error." with Retry, and Retry loads the list again
- **And** with no answer at all (network failure, or no answer within 15 seconds) it says "Signed-in browsers could not be loaded: no answer was received from the server."
- **And** when a reload after an action fails, the rows stay and the warning "The list could not be refreshed: … It may be out of date." shows above them

#### Scenario Outline: Each action shows its outcome inline
**Traces to**: User Story 8, Acceptance Scenarios 2, 3, 5, 8
**Category**: Error Path
- **Given** the list with Safari and Firefox and Chrome current
- **When** the person confirms `<action>` and the server gives `<answer>`
- **Then** the section's live region announces exactly `<text>` once, and the list reloads

**Examples**: Dataset D-17.

#### Scenario: A pending action cannot be sent twice
**Traces to**: User Story 8, Acceptance Scenario 2
**Category**: Edge Case
- **Given** the End confirmation for Safari is confirmed and the server has not answered
- **When** the person presses the confirm button again, another End, Sign out other browsers, Cancel or Escape
- **Then** no second request is sent, the dialog stays open, and the request targets Safari's id even if the list reloads and reorders meanwhile
- **When** 15 seconds pass with no answer (controlled clock)
- **Then** the request is abandoned on the client, the dialog closes, "Checking the list…" shows, the list reloads, and the "no answer" outcome of the D-17 row for the reload result is announced once; focus follows the completed-action rule
- **And** an answer that arrives after the limit changes nothing on the screen; the next reload shows the server's state
- **And** (R3-MAJ-002) when the End answers a CSRF 403 and the recovery `/state` fetch never answers, the whole operation still ends at 15 seconds, no retry is sent afterwards, and the dialog closes; the same holds for manual Sign out
- **And** when the reconciliation reload after a no-answer action also gets no answer within 15 seconds, the section shows the S5a warning and does not reload again on its own
- **And** (control) with no request pending, Escape closes the dialog and focus returns to "End Safari on iPadOS"

#### Scenario Outline: Manual Sign out tells the person what happened
**Traces to**: User Story 8, Acceptance Scenario 9
**Category**: Error Path
- **Given** browser A signed in with an open chat socket, and the manual Sign out sent from the account menu
- **When** `<order>`
- **Then** A shows the sign-in screen with the notice `<notice>` (exact text in "UI Screens and States", manual Sign out table) and no forced-sign-out notice

**Examples**:

| order | notice |
|---|---|
| logout answers 204, then the socket closes with 1008 | none |
| the socket closes with 1008 first, then logout answers 204 | none |
| logout answers the uncoded 500 "Signed out, but the change could not be saved", then the socket closes with 1008 | the error-answer notice |
| the socket closes with 1008 first, then logout answers that 500 | the error-answer notice |
| no logout answer within 15 seconds (the socket stays open) | the no-answer notice |
| logout answers that 500 with browser storage unavailable | the error-answer notice (kept in memory across the hash redirect) |

#### Scenario: A 401 under recheck paints no error before sign-in
**Traces to**: User Story 7, Acceptance Scenario 7
**Category**: Error Path
- **Given** browser B on a workspace page with no socket open, and the sign-in validity check held unresolved by the test
- **When** a workspace query answers 401 and the page renders while the check is still open
- **Then** no "Failed to load workspace", "Something went wrong loading this page" or Retry renders; the affected areas show their loading presentation
- **When** the check completes as unauthorized
- **Then** B goes to the sign-in screen
- **And** (controls) when the check completes as valid, the query's own error shows as today (a resource-specific 401 does not sign out); when it completes as transient, the error shows and B stays signed in; when it does not complete within 5 seconds, it counts as transient (FR-097)

#### Scenario Outline: Only a signed-in person may use the browser list
**Traces to**: User Story 8, Acceptance Scenario 7
**Category**: Error Path
- **Given** a caller authenticated by `<credential>`, and another live sign-in X
- **When** it calls `<endpoint>` (with a valid CSRF pair when it uses a cookie)
- **Then** the answer is `<status>`, and on a refusal no sign-in, grant or socket changed

**Examples** (each credential row runs against all three endpoints: `GET /auth/browser-sessions`, `DELETE /auth/browser-sessions/{X}`, `POST /auth/browser-sessions/sign-out-others`):

| credential | GET | DELETE X | sign-out-others |
|---|---|---|---|
| browser sign-in of the account | 200 | 204 | 200 |
| bearer token from `POST /auth/login` | 200 (no row current) | 204 | 409 `browser_session_required` |
| invalid bearer plus a valid cookie | 401 (mandatory auth never falls back to the cookie) | 401 | 401 |
| CLI token | 403 `person_session_required` | 403 | 403 |
| dev bypass on | 403 `person_session_required` | 403 | 403 |
| legacy `OMNIPUS_BEARER_TOKEN` with no account | 403 `person_session_required` | 403 | 403 |
| none | 401 | 401 | 401 |

#### Scenario Outline: Ending one sign-in by id
**Traces to**: User Story 8, Acceptance Scenario 2
**Category**: Error Path
- **Given** a signed-in browser with live sign-ins as in `<state>`
- **When** it sends `DELETE /auth/browser-sessions/<id>`
- **Then** the answer is `<status>` and `<effect>`

**Examples**: Dataset D-7.

#### Scenario: Sign out other browsers needs a browser sign-in
**Traces to**: User Story 8, Acceptance Scenario 3
**Category**: Error Path
- **Given** a caller authenticated only by a bearer token from `POST /auth/login`
- **When** it sends `POST /auth/browser-sessions/sign-out-others`
- **Then** the answer is 409 and no sign-in ended

#### Scenario Outline: Ending a sign-in without the CSRF header is refused
**Traces to**: User Story 8, Acceptance Scenario 2
**Category**: Edge Case
- **Given** a signed-in browser and another live sign-in X
- **When** it sends `<request>` with `<csrf>`
- **Then** the answer is today's CSRF 403 and every sign-in is still live

**Examples**: `DELETE /auth/browser-sessions/{X}` and `POST /auth/browser-sessions/sign-out-others`, each with (a) no `X-CSRF-Token` header and (b) a header that does not match the cookie.

#### Scenario: End buttons are named for their browser
**Traces to**: User Story 8, Acceptance Scenario 1
**Category**: Edge Case
- **Given** the list with "Safari on iPadOS"
- **When** a screen reader reads the row's button
- **Then** its accessible name is "End Safari on iPadOS"

### Feature: Ending a sign-in ends everything it can do (round-1 additions)

#### Scenario Outline: Every way a sign-in ends revokes its preview links
**Traces to**: User Story 7, Acceptance Scenario 9
**Category**: Happy Path
- **Given** browsers A and B signed in, and B has minted a Library document preview, a mail preview and an attachment preview, and A has minted one Library preview
- **When** B's sign-in ends by `<cause>`
- **Then** a fresh request to each of B's three preview links is refused exactly as an unknown preview token is refused today
- **And** A's Library preview still serves its document (positive control)

**Examples**:

| cause |
|---|
| End from browser A |
| Sign out other browsers from A |
| Sign out on B |
| password change on A (local mode; here the positive control is inverted: A's preview is refused too, because every sign-in ends) |
| eviction by an 11th sign-in |
| expiry at 24 h (controlled clock) |

#### Scenario: A preview mint racing the end is refused
**Traces to**: User Story 7, Acceptance Scenario 9
**Category**: Edge Case
- **Given** B's preview-mint request has passed authentication and is paused at a test barrier before it publishes the grant
- **When** A ends B, and the paused mint resumes
- **Then** the mint answers 401, no grant for B exists in any of the three stores, and B's preview link (if one was returned) is refused

#### Scenario: A socket registration racing the end is refused
**Traces to**: User Story 7, Acceptance Scenario 7
**Category**: Edge Case
- **Given** B's chat WebSocket upgrade has passed authentication and is paused at a test barrier before registration
- **When** A ends B, and the paused upgrade resumes
- **Then** the socket is closed at once without being registered, no message is delivered on it, and the same holds for a live-browser socket

#### Scenario: Expiry closes an idle socket without a new request
**Traces to**: User Story 7, Acceptance Scenario 6
**Category**: Edge Case
- **Given** B's sign-in issued 23 h 59 m 58 s ago (controlled clock) and B's chat socket open and idle
- **When** the clock passes 24 h 0 m 0 s and B sends nothing
- **Then** the socket is closed within 15 s of the 24-hour mark (detection and closing together)
- **And** the same holds when the 24-hour mark falls just after an expiry check, when B's writer is blocked on a peer that stopped reading, and when a sign-in file write is held at a test barrier while the check runs (the check never waits for the registry lock)

#### Scenario: An agent's running turn continues when its viewer is ended
**Traces to**: User Story 7, Acceptance Scenario 7
**Category**: Edge Case
- **Given** browser B watches a chat whose agent is mid-turn
- **When** A ends B
- **Then** B's socket closes, the turn completes, and A sees the finished reply

#### Scenario Outline: Duplicate-cookie recovery verifies by secret, within its budget
**Traces to**: User Story 7, Acceptance Scenario 8
**Category**: Edge Case
- **Given** a same-origin request carrying `<cookies>` in that order
- **When** the planted-cookie guard runs
- **Then** the result is `<result>`, at most `<compares>` bcrypt comparisons ran (fewer is fine when the guard refuses before verifying), the cleared and re-sent `Set-Cookie` headers are exactly as listed, and a re-sent cookie carries its own original expiry

**Examples**: Dataset D-14.

#### Scenario Outline: The cross-site read defense covers new and legacy cookies
**Traces to**: User Story 7, Acceptance Scenario 8
**Category**: Error Path
- **Given** a `<cookie>` cookie of a live sign-in
- **When** a request arrives with `<fetch metadata>` on `<route kind>`
- **Then** it is `<result>`, no bcrypt comparison ran for the refused rows, and no cookie is re-sent

**Examples**: Dataset D-15.

#### Scenario: A request with a bearer token never acts as a browser sign-in
**Traces to**: User Story 8, Acceptance Scenario 3
**Category**: Edge Case
- **Given** browser A's valid cookie and a valid bearer token of the same account in one request, with no CSRF header
- **When** it sends `POST /auth/browser-sessions/sign-out-others`
- **Then** the answer is 409 and no sign-in ended; `GET /auth/browser-sessions` with the same credentials marks no row current

#### Scenario: The legacy sign-in survives saves and restarts
**Traces to**: User Story 7, Acceptance Scenario 5
**Category**: Edge Case
- **Given** a migrated legacy entry from a `config.json` with `session_issued_at` 2 hours ago, and the old browser holding its unprefixed cookie
- **When** a second browser signs in, an unrelated Gateway setting is saved, and the gateway restarts twice
- **Then** the old cookie still answers 200 after each step, `browser_sessions.json` holds exactly one entry with `legacy: true` and an unchanged `id` and `issued_at`, the migration did not run again (no second read of the old fields is logged), and the cookie is refused once 24 hours from the original issue have passed

#### Scenario: A legacy entry with no issue time is not carried over
**Traces to**: User Story 7, Acceptance Scenario 5
**Category**: Edge Case
- **Given** a `config.json` with `session_token_hash` and no `session_issued_at`, and a browser holding the matching unprefixed cookie
- **When** the gateway starts and the browser makes a request
- **Then** the request answers 401 as for an expired sign-in, no entry with `legacy: true` exists, and `config.json` is unchanged
- **And** (control) with `session_issued_at` 2 hours ago the same request answers 200 and the entry keeps that `issued_at`

#### Scenario: A failed migration write signs nobody out
**Traces to**: User Story 7, Acceptance Scenario 5
**Category**: Error Path
- **Given** a legacy `config.json` with `session_issued_at` 2 h ago, and the write seam (FR-099) set to fail
- **When** the gateway starts and the old browser makes a request
- **Then** the seam recorded one attempted write of `browser_sessions.json` that failed (the instrument saw the failure); no `browser_sessions.json` exists; `config.json` is byte-for-byte unchanged; the request answers 200; one error is logged naming the failed migration save, holding no hash and no cookie
- **And** after the seam is cleared, the next successful write of the set (a new browser B signs in) writes `browser_sessions.json` with the legacy entry and B's entry, the legacy entry with the original `issued_at` and the derived `id`; `config.json` is still unchanged
- **And** (control) with the seam not set, the first start writes the file at once

#### Scenario: Ending the legacy sign-in
**Traces to**: User Story 8, Acceptance Scenario 2
**Category**: Alternate Path
- **Given** the migrated legacy entry and a new browser A
- **When** A ends the legacy entry
- **Then** the old browser's unprefixed cookie is refused, and no entry with `legacy: true` remains

#### Scenario Outline: After a restart, unused sign-ins go first, earliest sign-in first
**Traces to**: User Story 7, Acceptance Scenario 10
**Category**: Edge Case
- **Given** 10 live sign-ins and the gateway restarted at 12:00 (controlled clock)
- **When** `<use after restart>` and then an 11th browser signs in
- **Then** `<ended>` is signed out and no `last_used_at` was ever written to `browser_sessions.json`

**Examples**: Dataset D-5 rows 8, 10 and 11.

#### Scenario Outline: An ended browser goes straight to sign-in and says what was not sent
**Traces to**: User Story 7, Acceptance Scenario 7
**Category**: Error Path
- **Given** browser B on chat X with `<unsent state>`
- **When** A ends B and B's next request or socket is refused
- **Then** B shows the sign-in screen with no error page or "Failed to load workspace" text rendered in between, the notice reads `<notice>`, and after B signs in again it is on chat X

**Examples**:

| unsent state | notice |
|---|---|
| nothing unsent | "You were signed out of this browser. Sign in to continue." |
| typed text in the composer | "You were signed out of this browser. 1 message you had not sent was not kept. Sign in to continue." |
| one queued and one failed message | "You were signed out of this browser. 2 messages you had not sent were not kept. Sign in to continue." |
| one message sent but not yet confirmed by the server | "You were signed out of this browser. 1 message may not have been sent; check the chat before sending it again. Sign in to continue." |
| typed text and one unconfirmed message | "You were signed out of this browser. 1 message you had not sent was not kept. 1 message may not have been sent; check the chat before sending it again. Sign in to continue." |
| typed text, one queued and one unconfirmed message, browser storage unavailable (private mode) | the same counts as with storage ("2 messages you had not sent were not kept. 1 message may not have been sent; …"), kept in memory across the hash redirect, and after B signs in again it is on chat X |
| the same, storage unavailable, and the person reloads the page by hand before signing in | nothing survives a reload without storage: the sign-in screen opens with no notice and returns to the home page. This is the one documented limit (DOC-009); the notice with the counts was already shown once before the reload |

#### Scenario: A REST driver's cookie sign-in survives a browser sign-in, and the other way round
**Traces to**: User Story 7, Acceptance Scenario 1
**Category**: Edge Case
- **Given** a REST driver that signed in by `POST /auth/login` and keeps its session and CSRF cookies in its own cookie jar (the #1595 setup)
- **When** the same person signs in on a browser (a second, separate cookie jar), and then the driver signs in again
- **Then** after each step both the driver's cookie request and the browser's request answer 200 (#1595)

#### Scenario: An app token survives a browser sign-in below the token cap, and the cap still holds
**Traces to**: User Story 7, Acceptance Scenario 1
**Category**: Edge Case
- **Given** a script holding a bearer token from `POST /auth/login`, with `<stored>` bearer tokens stored in total
- **When** the same person signs in on a browser through `POST /auth/login`
- **Then** the script's next bearer request answers `<status>`

**Examples**:

| stored | status | note |
|---|---|---|
| 1 | 200 | below the cap |
| 9 | 200 | the login brings it to 10 |
| 10, the script's the oldest | 401 | today's `MaxUserTokens` cap evicts the oldest bearer token (`rest_auth.go::appendUserToken`); unchanged by this package |

#### Scenario: Eleven sign-ins in one test do not trip a shared limiter
**Traces to**: User Story 7, Acceptance Scenario 2
**Category**: Edge Case
- **Given** the package login limiter used up by an earlier step in the same test binary, and a check that a further wrong-password sign-in answers 429 (the poisoned state is real)
- **When** a new test starts through the fixture and signs in 11 times with the right password
- **Then** none answers 429, because the fixture reset every package limiter (`globalLoginLimiter` and its siblings) before the test's first request (#598, FR-098)
- **And** the existing limiter tests still see 429 after 5 failures (production limits unchanged)

---

## Test-Driven Development Plan

### Test Hierarchy

| Level | Scope | Purpose |
|---|---|---|
| Unit (Go) | session set (add, cap, eviction by the FR-091 key, expiry, migration with derived id and time, legacy marker, failed writes keeping the previous state, last use as an atomic value read by an eviction snapshot), label rules (D-16), recovery budget | rules in isolation, with a controlled clock and the bcrypt compare counter (`config.SetCompareHashAndPasswordForTest`; it is package-global, so tests using it never run in parallel and restore it in `t.Cleanup`) |
| Integration (Go, `httptest` against the gateway's real route table) | the three routes and their full response matrix; login, logout, change-password, onboarding, the platform seam; preview, mail and attachment grant revocation; WebSocket close (1008) and admission; planted-cookie and cross-site guards; `GET /config`; failed saves through the write-failure seam (FR-099) and restarts (a new gateway on the same home folder) | the server contract end to end, with test barriers for the race cases (no sleeps as the only oracle) |
| Unit (Vitest + Testing Library) | Sign-in section states and outcomes (D-17); Settings list, search and old links; forced sign-out notice and return place; 1008 versus 1006 in both socket clients | screen states with a mocked API |
| E2E (Playwright, one targeted spec file) | rows marked "stable" | the whole journey in real browsers against a real gateway, including B reaching the sign-in screen after A ends it |
| Gates before hand-back | `heavy npm run typecheck`, `heavy npm run lint:design-system-locks`, `scripts/gen-contracts.sh` then `git diff --exit-code` on the generated folders | type, design-system and contract-drift evidence, saved with exit codes |

### Hands-on UAT rows (written at spec time)

The hands-on test runs on the exact #1519 cut commit (it touches gateway WebSocket handlers), by a tester and an independent validator on their own instances, accounts and browsers. Agent-driven steps use the founder-consented UAT model, and the cost goes in the evidence file (standing rule 6).

| Row | Acceptance criterion | Steps | Expected result | Affected area | Validator critical path | Automation candidate |
|---|---|---|---|---|---|---|
| G-19 | US-7 AS1–AS3 | Sign in on browsers A and B (separate profiles); sign out on A. Then the #1595 setup: a REST driver signs in and keeps its cookie jar; sign in on a browser; the driver signs in again | A and B both work; after Sign out only B works; the driver and the browser both stay signed in after each step | sign-in | A + B | stable |
| G-20 | US-7 AS2 | Sign in 10 times (separate cookie jars J1 to J10, one minute apart), then use J1, J2, J4 to J10 once each in that order; sign in an 11th time | J3 (the one used longest ago) is signed out; the other 10 remain | eviction | 11 jars by script | stable (scripted jars) |
| G-21 | US-7 AS5 | Sign in on the old release; update the binary to the cut; sign in on a second browser; save a Gateway setting; restart twice; continue on the old browser | still signed in after every step; list shows the old browser once | migration | same | reason not yet: needs two builds; keep manual |
| G-22 | US-7 AS7, FR-097, FR-105 | B on a chat with typed text, one queued message and one message just sent, and the live-browser panel open; end B from A. Then on A choose Sign out from the account menu | B's socket closes ≤ 15 s; no error page shows; B lands on sign-in with the D-17-style notice naming what was not kept and what may not have been sent; after signing in, B is on the same chat; the agent's running turn in that chat finishes; no "Authentication failed for the live browser view" shows; A's manual Sign out shows no notice (saved) | live connections | same | stable |
| G-23 | US-8 AS1–AS8 | Three browsers; reach Sign-in from the account menu, from search ("browsers") and from `?tab=devices`; End one; Sign out others; End an already-ended row (stale tab); keyboard only and at phone width | per scenarios and the outcome table; focus lands as the Accessibility rules say | Sign-in section | End + Sign out others | stable |
| G-24 | US-7 AS4 | Local mode: two browsers and a script with an app token; change password on A | both browsers and the script are signed out | password change | same | stable |
| G-27 | US-7 AS9 | B opens a Library document preview, a mail preview and a mail attachment preview; copy the links; end B from A; open the links in B and in a private window | all refused; A's own preview still opens | preview revocation | same | stable |
| G-28 | US-7 AS1, FR-101 | Desktop build of the cut with the real omnipus.ai provider: sign in on browser A, then complete the desktop sign-in and claim | A and the desktop app both stay signed in; the list shows the desktop sign-in once | platform sign-in | same | reason not yet: needs the provider build. If no desktop build of the cut exists, the row is reported "not run" and the platform claim stays Unverified in the landing evidence |

### Test Implementation Order

| Order | Test Name | Level | Traces to BDD Scenario | Description |
|---|---|---|---|---|
| 1 | TestBrowserSessions_SecondSignInKeepsFirst | Integration (Go) | Signing in on a second browser keeps the first | the set exists |
| 2 | TestBrowserSessions_EvictsLeastRecentlyUsed | Unit (Go) | The 11th sign-in ends the one used longest ago; Simultaneous sign-ins never exceed the cap | D-5 rows 1–7, 9 |
| 3 | TestBrowserSessions_RestartEvictionOrder | Unit (Go) | After a restart, unused sign-ins go first; A gateway restart keeps every sign-in | D-5 rows 8, 10, 11 |
| 4 | TestBrowserSessions_ExpiryEnforcedServerSide | Unit + Integration (Go) | A sign-in older than its lifetime is refused | D-6, through mandatory and optional auth |
| 5 | TestBrowserSessions_OneBcryptPerRequest | Unit (Go) | One password-strength check per request | compare counter; D-6 rows 7, 8, 10–13 |
| 6 | TestPlantedCookieGuard_WithSessionSet | Integration (Go) | Duplicate-cookie recovery verifies by secret | D-14, ADR-094 FR-015 |
| 7 | TestSessionCookie_CrossSiteSubresourceRefused | Integration (Go) | The cross-site read defense covers new and legacy cookies | D-15 |
| 8 | TestBrowserSessions_LegacyMigration (subtests: keeps sign-in, survives saves and restarts, no issue time not carried over, write failure, end legacy) | Integration (Go) | legacy scenarios | Q4 A, FR-085, FR-096; write-failure seam |
| 9 | TestBrowserSessions_ListEndSignOutOthers | Integration (Go) | list / End / sign-out-others scenarios, D-7; An End whose save fails is refused at once and saved by the next write; Sign out other browsers and Sign out with a failed save | three routes, exact error bodies; failed saves through the seam (D-7 rows 12–14), ERROR log, restart with the write still failing (the accepted risk) |
| 10 | TestBrowserSessions_ConfigWritersCannotRestore | Integration (Go) | No config.json writer can bring a removed sign-in back; An unreadable sign-in file signs everybody out | FR-100, R2-CRIT-001: real loader and repair paths with barriers, both orders, restart |
| 11 | TestBrowserSessions_PersonOnly | Integration (Go) | Only a signed-in person may use the browser list | matrix over all three endpoints |
| 12 | TestBrowserSessions_BearerNeverActsAsBrowser | Integration (Go) | A request with a bearer token never acts as a browser sign-in | FR-081, including preview-grant ownership |
| 13 | TestBrowserSessions_EndClosesWebSockets | Integration (Go, `-race -count=3`) | Every way a sign-in ends closes its live connections; An established socket is closed through its own writer; Expiry closes an idle socket; An agent's running turn continues | six causes; `ErrorFrame` shape (`type`, `message`) and 1008 through the writer; blocked writer released by its existing 10-second write wait; file write held at a barrier, also during an expiry check; worst-phase expiry with a blocked writer; lock hooks: no registry-lock acquisition on socket-I/O goroutines or the request path; full live-browser buffer; five sockets; no socket I/O under the registry lock; actual server-side close asserted; viewer cleanup |
| 14 | TestBrowserSessions_AdmissionAfterEndRefused | Integration (Go) | A socket registration racing the end is refused | barrier |
| 15 | TestBrowserSessions_EndRevokesPreviewGrants | Integration (Go) | Every way a sign-in ends revokes its preview links; A preview mint racing the end is refused | three stores, six causes |
| 16 | TestLogout_EndsOnlyThisBrowser / TestChangePassword_EndsAllBrowsersAndTokens | Integration (Go) | Sign out / password change scenarios | Q2 A; local mode |
| 17 | TestBrowserSessions_PlatformSeam | Integration (Go) | A platform-mode sign-in joins the set | test provider through `Host`; engine side only |
| 18 | TestGetConfig_NeverServesSessions | Integration (Go) | The configuration read never shows sign-ins | T8, with stored bearer tokens |
| 19 | TestBrowserSessions_Audit | Integration (Go) | Sign-in events are audited | FR-088, every event, auditor absent |
| 20 | TestLogin_REST1595CookieJars / TestLogin_BearerSurvivesBelowCap / TestLogin_FailedSaveKeepsState | Integration (Go) | A REST driver's cookie sign-in survives…; An app token survives a browser sign-in below the token cap; A failed save of a new sign-in changes nothing | #1595; R4-MAJ-003: each of the two writes failing, both caps reached |
| 21 | TestAuthLimiters_IsolatedPerTest | Unit (Go) | Eleven sign-ins in one test do not trip a shared limiter | #598 |
| 22 | TestBrowserSessions_UserAgentLabels | Unit (Go) | The list shows every signed-in browser | D-16 |
| 23 | TestBrowserSessions_RouteTable | Integration (Go) | Only a signed-in person may use the browser list | the three routes are registered with `withAuth` + `RequirePersonSession` in local and platform mode |
| 24 | TestSecretSet_BrowserSessionsFile (in `pkg/fspolicy`) and the existing agent file-tool denial tests (extended) | Unit + Integration (Go) | Agent tools cannot reach the sign-in file | FR-100: read, write and listing refused like `credentials.json` |
| 25 | signInSection.test (through the real `http.ts` request wrapper, fetch mocked) | Unit (Vitest, fake timers) | list scenarios; Each action shows its outcome inline; A pending action cannot be sent twice; End buttons are named | D-17, focus and live-region rules, the 15-second limit over the whole operation (CSRF 403 then a stalled `/state`), no retry after the limit, late answers, one reconciliation reload only, Escape while pending and idle |
| 26 | settingsRoute.legacyTabs.test, settingsSearch.test, settingsMap.test (changed) | Unit (Vitest) | Changes to the Settings package | FR-103 |
| 27 | forcedSignOut.test | Unit (Vitest) | An ended browser goes straight to sign-in and says what was not sent; The live-browser client alone goes to sign-in on 1008 | FR-097, FR-104; `ws.ts` and `browserLiveWs.ts` each alone, 1008 versus 1006; storage denied crossed with each unsent state |
| 28 | signed-in-browsers.spec.ts | E2E (Playwright) | rows marked stable | targeted file only |
| 29 | manualSignOut.test (through the real `http.ts` request wrapper) | Unit (Vitest, fake timers) | Manual Sign out tells the person what happened | FR-105, FR-106; the six orderings; storage denied; CSRF 403 then a stalled `/state` |
| 30 | authRecheck.test (with `queryClient.handleAuthError` and `QueryErrorState`) | Unit (Vitest) | A 401 under recheck paints no error before sign-in | FR-097; held, unauthorized, valid, transient and 5-second outcomes |
| 31 | TestBrowserSessions_MintCountsAsUse | Unit (Go) | Simultaneous sign-ins never exceed the cap; A use racing an eviction is ordered by the eviction snapshot | FR-091, D-5 rows 12, 13; barrier |
| 32 | TestChangePassword_RacesSignIn | Integration (Go) | A password change ends every sign-in (failure variants); A sign-in racing a password change never survives it | C-1 item 2: both orders with barriers; wrong current password; file write fails; `config.json` write fails |

### Test Datasets

#### Dataset D-5: Cap and eviction

| # | Input | Boundary Type | Expected Output | Traces to | Notes |
|---|---|---|---|---|---|
| 1 | 0 live, new sign-in | Empty | 1 live, none ended | BDD Scenario: The 11th sign-in ends the one used longest ago | |
| 2 | 9 live, new sign-in | Max − 1 | 10 live, none ended | same | |
| 3 | 10 live, last uses t1 < t2 < … < t10, new sign-in | Max + 1 | the t1 sign-in ended; 10 live | same | S-Q14 A |
| 4 | 10 live, t3 oldest use though signed in latest | Order by use, not by age | the t3 sign-in ended | same | "used longest ago", not "oldest" |
| 5 | 10 live, two share the oldest last use, different sign-in times | Tie | of those two, the one signed in earlier ended | same | FR-078 tie rule |
| 6 | 10 stored, 2 of them expired (8 live), new sign-in | Expired present | the 2 expired pruned, none live ended; 9 stored | same | expiry before eviction |
| 7 | 10 live, current browser is the least used | Self | that sign-in is ended | same | no exemption |
| 8 | restart at 12:00; A in at 09:00 (used 11:55 before the restart), B in at 10:00, eight others in between 10:30 and 11:40; nobody used after the restart; 11th sign-in | Restart, no use | A ended (earliest sign-in among those not used since the restart) | BDD Scenario Outline: After a restart, unused sign-ins go first | Q113 B: pre-restart use is forgotten |
| 9 | 10 live, two share last use and sign-in time | Full tie | the one with the lexically smaller id ended | BDD Scenario: The 11th sign-in ends the one used longest ago | deterministic choice for the test |
| 10 | as row 8, then A used at 12:05; 11th sign-in at 12:10 | Restart, partly used | B ended (A was used since the restart) | BDD Scenario Outline: After a restart, unused sign-ins go first | |
| 11 | as row 8, then all ten used at 12:01 … 12:10 in sign-in order; 11th sign-in at 12:11 | Restart, all used | the one used at 12:01 ended | same | back to plain "used longest ago" |
| 12 | 10 live used at 08:01 … 08:10; N1 signs in at 09:00 and makes no request; N2 signs in at 09:01 | New sign-in counts as used | the 08:02 sign-in ended by N2 (the 08:01 one was ended by N1); N1 stays | BDD Scenario: Simultaneous sign-ins never exceed the cap | R2-MAJ-008 |
| 13 | restart at 12:00, nobody used since; N1 signs in at 12:05 (no request); 11th-after-that sign-in at 12:06 | New sign-in after a restart | the earliest-signed-in of the ten unused ones ended; N1 stays (it counts as used at 12:05) | BDD Scenario Outline: After a restart, unused sign-ins go first | |

#### Dataset D-6: Sign-in lifetime (24 h) and cookie forms

| # | Input (age at request) | Boundary Type | Expected Output | Traces to | Notes |
|---|---|---|---|---|---|
| 1 | 0 s | Min | 200 | BDD Scenario: A sign-in older than its lifetime is refused | |
| 2 | 23 h 59 m 59 s | Max − 1 s | 200 | same | |
| 3 | 24 h 0 m 0 s | Max | 401 on a mandatory route; anonymous on an optional-auth route | same | exactly 24 hours old is refused |
| 4 | 3 days | Far past | 401 | same | wireframe sample row impossible (Q112 A) |
| 5 | old hash with no `session_issued_at` | Missing field | not migrated; 401 like an expired sign-in; with `session_issued_at`: `issued_at` kept, `id` = first 16 chars of base64url(SHA-256(`omnipus-legacy-sign-in:` + hash)), 401 from that time + 24 h | BDD Scenario: A legacy entry with no issue time is not carried over | Chief Architect 12:31Z: no file-time derivation |
| 6 | issued 1 h in the future (clock went back) | Clock skew | 200; expires at issued + 24 h | same | parked risk, behaviour stated |
| 7 | valid id, wrong secret | Wrong secret | 401, 1 compare, nothing re-sent | same | |
| 8 | `notacookie` (no dot, not legacy) | Malformed | 401, zero compares when no legacy entry exists | same | |
| 9 | 23 h 59 m 59 s at auth start, 24 h at registration (barrier) | Expiry during auth | socket refused at registration | BDD Scenario: A socket registration racing the end is refused | FR-095 |
| 10 | `.<secret>` (empty id) or `<id>.` (empty secret) | Empty part | 401, zero compares | BDD Scenario: One password-strength check per request | |
| 11 | id of 15 or 17 characters, or with a character outside `[A-Za-z0-9_-]` | Wrong id shape | 401, zero compares | same | |
| 12 | `<id>.<secret>.<more>` | Extra separator | 401, zero compares | same | |
| 13 | well-formed unknown id | Unknown id | 401, zero compares | same | the id is only a lookup key |

#### Dataset D-7: `DELETE /auth/browser-sessions/{id}`

| # | Input | Boundary Type | Expected Output | Traces to | Notes |
|---|---|---|---|---|---|
| 1 | id of another live sign-in | Happy | 204; that sign-in refused next; removed from disk | BDD Scenario Outline: Ending one sign-in by id | |
| 2 | id of the caller's own sign-in | Self | 409 `browser_session_is_current` (exact C-1 body); nothing ended | same | use Sign out |
| 3 | well-formed unknown id | Unknown | 404, body exactly `{"error":"no signed-in browser with this id","code":"browser_session_not_found"}` | same | |
| 4 | id ended a moment ago and its removal saved | Already ended | 404, same body as row 3 | same | |
| 5 | id of an expired sign-in | Expired | 404, same body as row 3 | same | |
| 6 | `abc` (fails the pattern) | Malformed | 404, same body as row 3 | same | T7 |
| 7 | 16 chars with `/` encoded | Special chars | 404, same body as row 3 | same | no path traversal |
| 8 | id of another live sign-in, caller is a bearer token only | Bearer caller | 204 | same | no current sign-in to protect; no CSRF (bearer) |
| 9 | cookie caller, no `X-CSRF-Token` | Missing CSRF | today's CSRF 403; sign-in still live | BDD Scenario Outline: Ending a sign-in without the CSRF header is refused | |
| 10 | cookie caller, mismatched `X-CSRF-Token` | Wrong CSRF | today's CSRF 403; sign-in still live | same | |
| 11 | cookie + bearer of the same account, no CSRF | Mixed | 204 for another id (treated as bearer); 409 never, since no current browser | BDD Scenario: A request with a bearer token never acts as a browser sign-in | |
| 12 | id of another live sign-in, write seam failing | Save fails | 500, body exactly `{"error":"Signed out, but the change could not be saved"}`; sign-in refused at once; not listed; entry still on disk; one ERROR logged | BDD Scenario: An End whose save fails is refused at once and saved by the next write | CRIT-001; Chief Architect checkpoint 1 |
| 13 | id from row 12, seam still failing | Ended again | 404, same body as row 3 (no longer in the set) | same | |
| 14 | row 12, then the seam cleared and a new sign-in made | Next write | the ended entry is gone from disk; 401 after a restart | same | no separate retry |

#### Dataset D-14: Duplicate-cookie recovery (`genuineSessionResend` over the set)

`idA` and `idB` are ids of live sign-ins of the account, created by the test before the request (R2 grill note: an unknown id would make the rows prove nothing about lookup).

| # | Input (cookies, in header order) | Boundary Type | Expected Output | Traces to | Notes |
|---|---|---|---|---|---|
| 1 | genuine `<idA>.<sA>` then planted `<idA>.<x>` | Same id, plant second | clear set sent; genuine re-sent with its original expiry; mutation answers `planted_cookie_cleared`; ≤ 2 compares | BDD Scenario Outline: Duplicate-cookie recovery verifies by secret, within its budget | |
| 2 | planted `<idA>.<x>` then genuine `<idA>.<sA>` | Same id, plant first | same as row 1 | same | order must not matter |
| 3 | `<idA>.<sA>` and `<idB>.<sB>`, both valid | Two valid | clear only; nothing re-sent | same | ambiguity refused (ADR-094) |
| 4 | legacy unprefixed genuine + planted `<idA>.<x>` | Legacy plus new | legacy re-sent; ≤ 2 compares | same | |
| 5 | 5 distinct candidates, genuine last | Over budget | clear only; nothing re-sent; ≤ 4 compares (0 is correct when the guard counts the work first and refuses, as `genuineSessionResend` does today) | same | `plantedResendMaxComparisons`; grill MIN-006 |
| 5b | 4 distinct candidates, genuine last, instrumented | At budget | genuine re-sent; exactly 4 compares ran | same | proves the bound when verification really runs |
| 6 | genuine A and a second valid B, where A expires between the two compares (controlled clock) | Expiry during verify | an expired candidate counts as not valid at the decision point: only B is valid, so B is re-sent with B's original expiry | same | explicit ambiguity rule |
| 6b | genuine whose sign-in expires between the compares, no other valid candidate | Expiry, single | clear only; nothing re-sent | same | |
| 7 | two copies of the same genuine value | Exact duplicate | today's rule: treated as one candidate | same | unchanged |

#### Dataset D-15: Cross-site and same-site requests with the cookie

The guard keys on `Sec-Fetch-Site: cross-site` together with a `Sec-Fetch-Dest` in `middleware.crossSiteSubresourceDests` (image, style, script, font, audio, video, track, object, embed, iframe, frame). It stays exactly as it is; the rows below drive it with the headers it reads. "Refused" means: the cookie is not evaluated (zero bcrypt compares), no cookie is re-sent, and the request continues as if it had no cookie.

| # | Input (cookie, Fetch Metadata, route kind) | Boundary Type | Expected Output | Traces to | Notes |
|---|---|---|---|---|---|
| 1 | new cookie; `Sec-Fetch-Site: cross-site`, `Sec-Fetch-Dest: image`; mandatory-auth GET | Cross-site image | refused → 401 | BDD Scenario Outline: The cross-site read defense covers new and legacy cookies | |
| 2 | new cookie; cross-site, `Sec-Fetch-Dest: script`; mandatory-auth GET | Cross-site script | refused → 401 | same | |
| 3 | new cookie; cross-site, `Sec-Fetch-Dest: iframe`, then `frame`; mandatory-auth GET | Framed | refused → 401 | same | the WebKit case (ADR-067 D15.8) |
| 4 | legacy cookie; cross-site, `Sec-Fetch-Dest: image` | Cross-site legacy | refused → 401 | same | |
| 5 | new cookie; cross-site, `Sec-Fetch-Dest: image`; optional-auth route | Optional auth | refused → served as anonymous | same | |
| 6 | new cookie plus planted duplicate; cross-site, `Sec-Fetch-Dest: image`; a mandatory-auth GET through the real route and `PlantedCookieGuard` | Cross-site recovery | the clear set is sent (today's `PlantedCookieGuard` appends it before `genuineSessionResend`), zero bcrypt comparisons, no re-send; the route answers today's planted-cookie refusal (401 `planted_cookie_cleared`) | same | R2-MAJ-007: today's behaviour, unchanged; ordinary single-cookie cross-site rows 1–5 stay separate |
| 7 | new cookie; `Sec-Fetch-Site: same-origin`, `Sec-Fetch-Dest: empty` | Positive control | 200 | same | the check can pass |
| 8 | new cookie; cross-site, `Sec-Fetch-Dest: document`, `Sec-Fetch-Mode: navigate`, top-level GET of the SPA page (`/`) | Top-level navigation | not refused by this guard (today's behaviour) | same | a route that permits navigation, not an API path |
| 9 | new cookie; cross-site, `Sec-Fetch-Dest: empty` (fetch) | Cross-site fetch | not refused by this guard; SameSite=Strict and CSRF stand | same | unchanged |
| 10 | new cookie, no Fetch Metadata headers | Old browser | today's behaviour (SameSite=Strict stands) | same | |

#### Dataset D-16: Browser label and device kind

Rules, in order; the first match wins. Only the first 512 bytes of `User-Agent` are read; the header is never stored or logged.
- Browser: `Edg/` → Edge; `OPR/` → Opera; `Firefox/` or `FxiOS/` → Firefox; `Chrome/` or `CriOS/` → Chrome; `Safari/` with `Version/` → Safari; else unknown.
- System: `iPad` → iPadOS; `iPhone` → iOS; `Android` → Android; `CrOS` → ChromeOS; `Windows NT` → Windows; `Macintosh` → macOS; `Linux` → Linux; else unknown.
- Device kind: `iPad`, or `Android` without `Mobile` → tablet; `iPhone`, or `Android` with `Mobile` → phone; Windows, macOS, Linux, ChromeOS → desktop; else unknown.
- Label: "<browser> on <system>"; browser known and system unknown → "<browser>"; browser unknown → "Unknown browser".

| # | User-Agent (relevant tokens) | Expected label | Expected device_kind | Notes |
|---|---|---|---|---|
| 1 | `Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36` | Chrome on macOS | desktop | Chrome also carries `Safari/` |
| 2 | `(Windows NT 10.0; Win64; x64) … Chrome/120.0.0.0 Safari/537.36 Edg/120.0.0.0` | Edge on Windows | desktop | Edge before Chrome |
| 3 | `(X11; Linux x86_64; rv:121.0) Gecko/20100101 Firefox/121.0` | Firefox on Linux | desktop | |
| 4 | `(iPad; CPU OS 17_1 like Mac OS X) … Version/17.1 Mobile/15E148 Safari/604.1` | Safari on iPadOS | tablet | |
| 5 | `(iPhone; CPU iPhone OS 17_1 like Mac OS X) … CriOS/120.0 Mobile/15E148 Safari/604.1` | Chrome on iOS | phone | CriOS before Safari |
| 6 | `(Linux; Android 14; Pixel 8) … Chrome/120.0 Mobile Safari/537.36` | Chrome on Android | phone | Android before Linux |
| 7 | `(Linux; Android 14; SM-X710) … Chrome/120.0 Safari/537.36` | Chrome on Android | tablet | no `Mobile` |
| 8 | `(X11; CrOS x86_64 15633.69.0) … Chrome/120.0 Safari/537.36` | Chrome on ChromeOS | desktop | |
| 9 | `(Windows NT 10.0; Win64; x64) … Chrome/120.0 Safari/537.36 OPR/105.0` | Opera on Windows | desktop | |
| 10 | `(Macintosh; Intel Mac OS X 10_15_7) … Version/17.1 Safari/605.1.15` | Safari on macOS | desktop | an iPad in desktop mode also lands here; the label is informational |
| 11 | `curl/8.4.0` | Unknown browser | unknown | |
| 12 | empty or missing header | Unknown browser | unknown | |
| 13 | `Chrome/120 <script>` | Chrome | unknown | rendered as text, never as markup |
| 14 | 10 KB of `A` | Unknown browser | unknown | only 512 bytes read |
| 14a | row 1's header with padding inserted after `(Macintosh; …)` so that `Chrome/` occupies bytes 506 to 512 (the last byte read) | Chrome on macOS | desktop | token wholly inside the first 512 bytes |
| 14b | the same with one more padding byte, so `Chrome/` crosses byte 512 (and `Safari/` lies beyond it) | Unknown browser | desktop | a token cut at the boundary is not recognised; the system is still read |
| 15 | migrated legacy entry before its first request; then a request with row 1's header | Unknown browser, then Chrome on macOS | unknown, then desktop | the derived values are kept in memory and stored with the next write of the set |

#### Dataset D-17: Sign-in section outcomes

| # | Action | Server answer | Live-region text (exact) | List after |
|---|---|---|---|---|
| 1 | End Safari on iPadOS | 204 | "Safari on iPadOS is signed out." | reloaded, Safari gone |
| 2 | End Safari on iPadOS | 404 `browser_session_not_found` | "That browser was already signed out." | reloaded, Safari gone |
| 3 | End Safari on iPadOS | 500 without code, `Signed out, but the change could not be saved` | "Ending Safari on iPadOS answered with an error. The list below shows the current state." | reloaded, Safari gone (refused in memory) |
| 4 | End Safari on iPadOS | 500 without code, another error | same text as row 3 | reloaded, unchanged |
| 5 | End Safari on iPadOS | network failure; reload works | "No answer was received for ending Safari on iPadOS. The list below has been refreshed." | reloaded |
| 5a | End Safari on iPadOS | no answer within 15 s; reload works | same text as row 5 | reloaded |
| 5b | End Safari on iPadOS | network failure; reload fails too | "No answer was received for ending Safari on iPadOS, and the list could not be refreshed. It may be out of date." | rows kept; S5a warning, not announced again |
| 6 | Sign out other browsers | 200 `{ended: 2}` | "2 other browsers are signed out." | only Chrome |
| 7 | Sign out other browsers | 200 `{ended: 1}` | "1 other browser is signed out." | only Chrome |
| 8 | Sign out other browsers | 200 `{ended: 0}` | "No other browsers were signed in." | only Chrome |
| 9 | Sign out other browsers | 500 without code, `Signed out, but the change could not be saved` | "Signing out other browsers answered with an error. The list below shows the current state." | reloaded, only Chrome |
| 9a | Sign out other browsers | 500 without code, another error | same text as row 9 | reloaded, unchanged |
| 10 | Sign out other browsers | network failure; reload works | "No answer was received for signing out other browsers. The list below has been refreshed." | reloaded |
| 10a | Sign out other browsers | network failure; reload fails | "No answer was received for signing out other browsers, and the list could not be refreshed. It may be out of date." | rows kept; S5a warning |
| 12 | any action | 401 | nothing here; the app goes to the sign-in screen | — |

### Regression Test Requirements

| Existing Behaviour | Existing Test | New Regression Test Needed | Notes |
|---|---|---|---|
| Login rate limit 5 failures / 15 min | existing `rest_auth` limiter tests | No — must stay green with per-test limiters | #598 |
| Bearer tokens capped at 10; logout revokes the presented one | existing SEC-1 tests | No | the cap boundary is also pinned by order 20 |
| Password change clears `tokens` and `token_hash` | existing change-password tests | Yes — also asserts every browser sign-in ends | local mode |
| Logout revokes the caller's Library, mail and attachment grants | existing logout preview tests (ADR-067 FR-003d) | Yes — re-keyed by sign-in id; still green | |
| Onboarding issues a session cookie | `pkg/gateway/rest_onboarding_cookie_test.go` | Yes — assert an entry in `browser_sessions.json` instead of `session_token_hash` in `config.json` | oracle changes by design; platform-mode onboarding keeps its existing sign-in and adds none |
| Platform sign-in seam | `pkg/gateway/signin_provider_test.go`, `pkg/gateway/auth_mode_test.go` | Yes — order 17; the real provider flow is G-28 | the old `rest_platform_auth` tests are no longer in this repository |
| Planted-cookie guard | ADR-094 FR-015 tests in `pkg/gateway/middleware/planted_cookie_resend_test.go`, `planted_cookie_fix3_test.go`, `planted_cookie_fix6_test.go` | Yes — D-14, D-15 row 6 | HIGH |
| Cross-site subresource refusal | `pkg/gateway/middleware/session_cookie_test.go` | Yes — D-15 | HIGH |
| Live-browser socket close detaches the WebRTC viewer | `browser_ws` tests | No — new end path must reach `readLoop` cleanup; covered by order 13 | |
| The chat client routes 1008 to `forceLogout` and reconnects on other closes | existing `ws` client tests | Yes — order 27; the live-browser client gains the 1008 route (it has none today) | R2-MAJ-002 |
| Catch-up close 4008 through `closeReq` | existing `websocket_pump` tests | No — must stay green beside the new terminal request | |
| `config.json` writers and the config watcher | existing config and reload tests | No — they no longer see sign-ins; order 10 proves they cannot restore one | R2-CRIT-001 |
| Settings hides Sign-in | `settingsRoute.legacyTabs.test`, `settingsSearch.test` D-13 row 10, `settingsMap.test` | Changed — order 26 | FR-103 |

---

## Functional Requirements

- **FR-074**: The Sign-in section and its dialogs MUST say "browser" and "sign-in", never "session" alone: the End confirm button reads "End sign-in", its title "End this browser's sign-in?", and the bulk confirm "Sign out other browsers" (review MIN-002). Both confirmations use `ConfirmDialog`.
- **FR-076**: Each sign-in MUST store only the C-1 Storage properties (five required, `legacy` optional). `label` and `device_kind` come from the D-16 rules, set at sign-in; for the legacy entry they are derived at its first request after migration, held in memory, and stored with the next write of the set. No IP address, no raw User-Agent and no last use may be stored; the raw User-Agent is never logged or served.
- **FR-077**: The cookie value MUST be `<id>.<secret>`, `id` matching `^[A-Za-z0-9_-]{16}$`. An ordinary request with one session cookie MUST cost at most one bcrypt comparison (lookup by id, then compare the secret); a legacy cookie (no id prefix) is compared only with the entry marked `legacy: true`; a cookie of neither form, an unknown id, or an empty part costs no comparison (D-6 rows 8, 10–13).
- **FR-078**: At most 10 sign-ins per account. A new sign-in MUST first prune expired entries, then, if 10 remain, end the one that comes first in the FR-091 eviction order, all under the registry lock inside one write of the sign-in file, so concurrent sign-ins never exceed 10 (D-5). A failed write of a sign-in MUST leave no half state: memory, `config.json`, `browser_sessions.json` and every existing app token stay as they were, and the answer is 500 (C-1 item 2, R4-MAJ-003).
- **FR-079**: The server MUST refuse a sign-in whose age is 24 hours or more, whatever the browser sends (D-6): 401 on authenticated routes, anonymous on optional-auth routes.
- **FR-080**: The three endpoints MUST exist as in C-1, registered in the route table in local and platform mode behind `withAuth` and `middleware.RequirePersonSession` (CLI token, dev bypass, legacy env token → 403 `person_session_required`; none → 401), with the C-1 response matrix and fixed bodies. The list order is the one in `BrowserSessionList`; `current` is true only for the caller's own browser sign-in.
- **FR-081**: The CSRF rule follows the credential that authenticated the request. A cookie-authenticated DELETE or POST MUST carry the matching double-submit `X-CSRF-Token` (missing or mismatched → today's 403, nothing ended). A request with `Authorization: Bearer` is a bearer request (CSRF-exempt, as `CSRFMiddleware` does today) and MUST NOT be treated as any browser sign-in, even when it also carries a cookie: `current` is false everywhere, `sign-out-others` answers 409 `browser_session_required`, and a preview grant it mints is keyed by the bearer credential, never by the accompanying cookie. An invalid bearer token is refused (401) on mandatory-auth routes and never falls back to the cookie. The cookie stays `HttpOnly`, `SameSite=Strict`, and `Secure` over HTTPS.
- **FR-082**: `DELETE /auth/browser-sessions/{id}` MUST answer the one fixed 404 body for unknown, malformed, removed and expired ids; 409 `browser_session_is_current` for the caller's own sign-in; 204 when the removal is saved; the uncoded 500 of FR-099 when it is not. `sign-out-others` answers 409 `browser_session_required` when the request is not authenticated by a browser sign-in, 200 `{ended: n}` when saved, else the same uncoded 500.
- **FR-083**: In local mode, a password change MUST end every browser sign-in of the account, the changing browser included, and keep clearing every app token as `HandleChangePassword` does today. It holds the session registry lock for its whole operation, as local sign-in does (C-1 "Ending is ordered", item 2): a wrong current password changes nothing; then every sign-in is ended in memory (item 1), the file is written, and the new password and cleared app tokens are written to `config.json`. After a successful password change no browser sign-in made with the old password works, whichever of a concurrent sign-in and the change started first (R3-CRIT-001).
- **FR-084**: Every end cause (End, sign-out-others, Sign out, password change, eviction, expiry) MUST make the server close that sign-in's chat and live-browser WebSockets within 15 seconds of the moment of ending, as C-1 "Ending is ordered" item 5 sets out: *close* only puts a priority terminal request to the socket's own writer (no socket I/O, no deadline set from outside, no timer); a write in progress ends within the existing 10-second write wait (`wsWriteWait`); the writer sends the generated `ErrorFrame` (`type`, `message`) and close 1008, never later than 15 s after the moment of ending, and closes the connection. The file write comes after and cannot delay it. For expiry the 15 seconds count from `issued_at + 24 h`: a check at least once a second reads the published set and closes through the socket registry's own lock, never under the session registry lock. The socket-I/O goroutines never hold or acquire the session registry lock. Delivery of the 1008 frame is best effort on a stalled or broken connection; closing is not. `websocket.go::refuseWSAuth` stays the handshake-only refusal: a socket not yet registered and every reconnect of an ended sign-in are upgraded and refused with 1008, never with an HTTP 401 before the upgrade. Closing the live-browser connection ends `browser_ws.go::readLoop`, which detaches the WebRTC viewer. An agent's running turn is not stopped (ADR-082). Both SPA clients MUST send 1008 to `forceLogout`: the chat client does today; lane C frontend adds it to `browserLiveWs.ts::BrowserLiveWsConnection._createSocket`, without painting the preceding error frame (R2-MAJ-002).
- **FR-085**: At the first gateway start after the update, when `browser_sessions.json` does not exist, an existing `session_token_hash` in `config.json` MUST become one entry with `legacy: true`, the derived `id` and its recorded `session_issued_at` (C-1 Migration), written to the new file; an old hash without `session_issued_at` is not migrated and is refused like an expired sign-in (founder question FQ-5 pending, built on A); `config.json` is not changed; nobody is signed out by the update (Q4 A).
- **FR-086**: The planted-cookie guard (`middleware/planted_cookie.go::genuineSessionResend`, ADR-094 FR-015) MUST keep its behaviour over the set: verify distinct candidates by their secrets, never by the id; treat a candidate whose sign-in has expired at the decision point as not valid; re-send only the single verified genuine cookie with its own original expiry; send the clear set only (no re-send) when none or more than one verifies (D-14). It stays within `plantedResendMaxComparisons` (4) comparisons per request, separate from the one-comparison budget of FR-077; on budget exhaustion it sends the clear set only, and refusing before any comparison is allowed (was FR-093).
- **FR-087**: `POST /auth/logout` MUST end only the caller's browser sign-in and its preview grants, and keep revoking the presented bearer token as today. Ending browsers MUST NOT touch app (bearer) tokens. `POST /auth/login` keeps minting a bearer token, capped at `MaxUserTokens` (10) with the oldest evicted, unchanged; so an app token survives browser sign-ins only while fewer than 10 newer bearer tokens are minted (the token-cap rows of the #1595 scenarios). A platform-mode sign-in joins the set like a local one through `Host.IssueSession`; the desktop claim step re-sends the same sign-in through `Host.WriteSessionToken` and adds no entry. Recovery promises follow the auth mode (was FR-101): local mode — changing the password ends every sign-in and app token; platform mode (desktop, hosted) — the person signs in again, uses Sign out other browsers and secures the omnipus.ai account with the provider; the docs MUST NOT promise that an omnipus.ai password change ends gateway sign-ins. The engine side is proven by order 17; the real provider and desktop claim by G-28 or reported as not run.
- **FR-088**: Through the existing auditor (`a.auditor`; when none is configured nothing is written and nothing fails; a failed audit write is logged, never returned), the gateway MUST write `browser_sign_in.created` at every sign-in and `browser_sign_in.ended` once per ended sign-in id with its cause (`end`, `sign_out_others`, `sign_out`, `password_change`, `eviction`, `expiry`) and `saved` (true or false). Each entry names the account and the sign-in id; none contains a cookie value, hash or raw User-Agent.
- **FR-089**: merged into FR-100 (2026-12-03, round-3 simplification: the own file makes it part of the storage rule).
- **FR-090**: The Sign-in section MUST implement the states, outcome texts, row anatomy and confirmations of "UI Screens and States" exactly, including the stale-list warning, the pending state that blocks a second send, the no-other-browsers state with no bulk button, and the limit line with its restart sentence.
- **FR-091**: Last use MUST be kept in memory only, never written to any file (founder Q113 B). It is set when a sign-in is created (issuance counts as use) and updated on every authenticated request of that sign-in, as a per-entry atomic value stored without the registry lock; an eviction reads a snapshot of these values while holding the registry lock, so a use stored before the snapshot counts and one stored after it does not. After a gateway start every sign-in made before the start has no last use until its first request. Eviction order (first ended first): sign-ins with no last use since the start, by `issued_at` ascending; then sign-ins with a last use, by last use ascending; ties by `issued_at` ascending, then by id. The limit line and DOC-009 say: "After the server restarts, browsers not used since then are ended first, earliest sign-in first."
- **FR-092**: Every preview, mail-preview and attachment grant minted by a cookie-authenticated request MUST be keyed by that sign-in's id (`browser:<id>`); every end cause MUST revoke all three kinds for that id and none for other ids; a fresh request with a revoked grant MUST be refused as an unknown grant is today.
- **FR-093**: merged into FR-086 (2026-12-03, round-3 simplification).
- **FR-094**: The Fetch Metadata cross-site subresource refusal (`IsCrossSiteSubresourceRequest`, unchanged) MUST run before any cookie verification for new and legacy cookies, on mandatory- and optional-auth routes and in recovery; a refused request is answered as having no cookie (401 on mandatory, anonymous on optional), causes no mutation, no bcrypt comparison and no cookie re-send (D-15).
- **FR-095**: Ending a sign-in MUST follow C-1 "Ending is ordered": lock order registry, then `configMu` (sign-in and password change only), then a grant store's or socket registry's own lock; local sign-in and password change hold the registry lock for their whole operation (item 2); a socket registration or preview mint that authenticated before the end checks the published set again under the socket registry's or grant store's own lock before it registers or publishes, and is refused if the id is ended (item 6); an ordinary request is checked once, at authentication, without waiting for the registry lock.
- **FR-096**: The legacy entry MUST be marked with `legacy: true`, keep its derived id and its recorded `issued_at` across saves, failed starts and restarts, accept only the unprefixed cookie, and end like any entry; a failed migration write MUST NOT sign anybody out, and the entry is saved by the next successful write of the set, as in C-1 Migration. An old hash without `session_issued_at` is never migrated (FR-085).
- **FR-097**: When a browser's sign-in has ended, its next refused request (401) or refused socket (1008) MUST take it straight to the sign-in screen through `forceLogout`, with no error page, "Something went wrong loading this page" or "Failed to load workspace" rendered in between. Two windows are covered: (a) once `forceLogout` runs, `RouteErrorFallback`, `WorkspaceTabContainer`, `AgentProfile` and `QueryErrorState` check `isForceLoggingOut()` before painting an error; (b) while `queryClient.ts::handleAuthError` waits for its validity recheck, the app is in a bounded "checking sign-in" state (a second flag beside `isForceLoggingOut`, set before the recheck starts and cleared when it ends), and the same components show their loading presentation instead of an error. The recheck gets a 5-second limit; at the limit it counts as `transient`. Only an `unauthorized` verdict signs out; `ok` and `transient` leave the query's own error to show, as today (resource-specific 401s and recoverable planted-cookie refusals never sign out). Unsent text, queued and failed messages are not kept (the ended browser may be the lost one); the notice counts them. A message sent but not yet confirmed is named "may not have been sent", never "not sent". Notice text: "You were signed out of this browser." followed by the count sentences of the #1146 scenario and "Sign in to continue." The old texts "You've been signed out — this session ended, possibly because you signed in elsewhere." and "Your session expired. Please sign in again." are removed; both forced-logout reasons use the neutral text. Only counts, never message text, are kept across the redirect.
- **FR-098**: Each Go test that exercises auth routes MUST get fresh rate limiters through a test fixture that resets every package-level limiter (`globalLoginLimiter` and its siblings) before the test's first request and again in `t.Cleanup`; tests using the fixture or the compare hook do not run in parallel; production limiters stay as they are (#598, fixture isolation chosen over moving the limiters).
- **FR-099**: When the removal of an ended sign-in cannot be saved (End, sign-out-others, Sign out, password change), the sign-in MUST stay refused in memory and not be listed, an ERROR MUST be logged (account and ids; no hash, no cookie), and End, sign-out-others and Sign out MUST answer today's uncoded 500 `{"error":"Signed out, but the change could not be saved"}` (Chief Architect checkpoint 1). End of that id afterwards answers the one 404 body. Every write of the sign-in file starts from the in-memory set, so the next successful write of any cause saves the removal; there is no separate retry. Accepted risk: a failing disk plus a gateway restart before any successful write brings that sign-in back until its 24 hours end; DOC-009 says so. A write that reached disk counts as done. Test seam (was FR-102): a test-only hook, following the existing `Set…ForTest` pattern (`rest_channels_outbound_guard.go::SetOutboundGuardTransformForTest`), makes the write of `browser_sessions.json` fail and records each attempted write, leaving `config.json` writes alone; a second hook holds a write at a barrier (order 13). No production path sets them.
- **FR-100**: The sign-ins MUST live in their own file, `$OMNIPUS_HOME/browser_sessions.json` (mode 0600, whole-file `fileutil.WriteFileAtomic`, every write under the one session registry lock and built from the store's current in-memory set), never in `config.json` (Chief Architect ruling 2026-12-03 11:03Z). The session store is its only reader and writer and never writes `config.json`. A missing file means "not migrated yet"; an unreadable or invalid one is logged and treated as an empty set, and never re-runs the migration. The file joins `pkg/fspolicy/secretset.go::SecretEntriesAlways`, so no agent file or shell tool can read, write or list it. No `config.json` writer, the config watcher, `GET /config`, `PUT /config`, Settings export or import, or `set_config` reads or writes it. `GET /config` never serves `session_token_hash` or any bcrypt hash (bearer-token hashes included) under any user; `gateway.users` stays in `blockedPaths` for writes and `set_config` keeps refusing it (was FR-089). Owner: lane C backend alone; lane A changes nothing.
- **FR-101**: merged into FR-087 (2026-12-03, round-3 simplification).
- **FR-102**: merged into FR-099 (2026-12-03, round-3 simplification).
- **FR-103**: The Settings section list, search and old links MUST show Sign-in as in "Changes to the Settings package", in the same #1519 landing; device pairing stays hidden.
- **FR-104**: `forceLogout` MUST remember the current in-app location through the existing `src/routes/-loginReturn.ts::captureLoginReturn` (same-origin app paths only, `safeAppPath` rules), and the sign-in screen returns there through `::consumeLoginReturn`, which `src/routes/login.tsx` already uses (R2-OBS-001); no second mechanism. The counts of FR-097 and the manual Sign-out result of FR-105 are kept as numbers and a result code only, in a module-level memory slot that survives the hash redirect (no page load happens) and, where available, in session storage. When session storage is unavailable, the location and counts still come from memory; only a page reload by hand before signing in loses them, and then the sign-in screen shows no notice and returns to the home page (documented in DOC-009).
- **FR-105**: Manual Sign out (`Sidebar.tsx::handleLogout`) MUST wait for the logout answer (at most the FR-106 limit), then clear local state and go to the sign-in screen as today, and show the notice of the "Manual Sign out" table in "UI Screens and States" for its result: none on 204; the error notice on any error answer (including the uncoded 500 of a removal that could not be saved); the no-answer notice when no answer came. While it waits, a 1008 close or a 401 on this browser does not start `forceLogout`'s own notice. The recovery it names never needs the ended sign-in (R2-MAJ-003).
- **FR-106**: Each operation the Sign-in section starts (list, End, Sign out other browsers) and the manual logout MUST end on the client within 15 seconds, counting everything the operation does: the request, the existing CSRF recovery (`http.ts::withCsrfRetry`: its `/state` fetch and the retried request) and any retry. One `AbortSignal` with a 15-second limit is passed to the request, and `withCsrfRetry` forwards it to its recovery fetch and to the retry (today it takes none); after the limit nothing is retried or replayed. Giving up counts as "no answer": the screen never says the action happened or did not happen. After an action with no answer, the section reloads the list once; that reload has the same limit, and if it fails the section shows S5a and does not reload again on its own. A failed first load shows S3. An answer that arrives after the limit is ignored. While a confirmation's request is pending, Escape and Cancel do nothing; the pending state ends at the answer or at the limit (R2-MAJ-006, R3-MAJ-002).

---

## Riders

| Issue | Title (short) | How this package handles it | Acceptance | Test (owner) | Build owner | Docs |
|---|---|---|---|---|---|---|
| #689 | Web login is single-slot | Closed by this package | FR-076 to FR-096, FR-099, FR-100, FR-105, FR-106 | orders 1–19 (test author) | lane C-BE (backend Opus) | DOC-009 |
| #1595 | Browser sign-in seems to end an API session | Closed: the cookie-jar reproduction and the bearer cap rows | both #1595 scenarios | order 20 (test author); G-19 | lane C-BE | DOC-009 |
| #1146 | Ended sign-in loses the unsent message | Closed: straight to sign-in, no error flash, counts of what was not kept or may not have been sent, return to the same place | FR-097, FR-104 | order 27 (test author); G-22 | lane C-FE (frontend Opus) | DOC-009 |
| #598 | Auth rate limiters are package globals | Carried, fixture isolation only | FR-098 | order 21 (test author) | test author (the fixture is test code) | — (no user-visible effect) |

Confirmation (R2-MIN-004): the Chief Architect confirmed this rider list and the parallel map on 2026-12-03 at 09:54Z — #689, #1595 and #1146 (lane C frontend for #1146), and #598 as test-fixture isolation only. One gate applies: lane C backend and frontend both start now; the contract commit is due 18:00Z on 2026-12-03. File owners inside lane C (R3-MIN-001): `contracts/` — lane C backend, written first (contract commit), the frontend only reads it; `pkg/` (the session store, the auth handlers, both writer pumps, `pkg/fspolicy/secretset.go`) — lane C backend; `src/` and the pages of DOC-009 and DOC-014 — lane C frontend. The parallel map (`/workspace/logs/epic-1519/signin-1096/parallel-map.md`) predates the 11:03Z storage move: its "merge-later" shared-file rows and its `UserConfig` hook line are out of date; the Chief Architect, its owner, updates it.

---

## Success Criteria

- **SC-007**: With 10 browsers signed in, all 10 answer 200; the 11th sign-in ends exactly the D-5 target (rows 1–13); 1 bcrypt comparison per ordinary request; in 6 of 6 end causes and 5 of 5 socket states the server has closed every socket of the ended sign-in within 15 s, with 1008 delivered on every connection that still carries data.
- **SC-008**: 0 people signed out by the update in the migration test (G-21) and in the failed-migration sequence.
- **SC-010**: 0 preview, mail or attachment grants of an ended sign-in still serve, across 6 end causes and 3 grant kinds (18 cases); other browsers' grants keep serving (except after a password change).
- **SC-011**: 0 sockets admitted after an end in the barrier tests; 0 cross-site subresource requests verified (D-15 rows 1–6).
- **SC-012**: 0 answers of 204 or 200 for an end whose removal was not saved; 0 removed sign-ins brought back by any `config.json` writer, in both orders and after a restart (order 10).

---

## Reachability

| Deliverable | How a person or agent reaches it | Check |
|---|---|---|
| Sign-in section | Account menu → Settings → Sign-in; Settings search ("browsers", "signed in", "sign out other browsers"); `?tab=signin`; old `?tab=devices` | Playwright opens it all four ways, also at phone width; order 26 |
| Three endpoints | Called by the Sign-in section; registered with their middleware | order 23 (route table, both modes) |
| Multi-browser sign-in | Every sign-in path (login, onboarding, platform callback and claim) | orders 1, 16, 17 and the regression rows; G-28 |
| Ended browser reaches sign-in | Refused request (401) or socket (1008) → `forceLogout` | order 27; Playwright; G-22 |
| Agent tools | None; no tool or policy change | `grep -rl 'browser-sessions' pkg/sysagent/ pkg/tools/` returns 0 by design; order 24 |

Where tests run: RED (test author) in `pkg/gateway`, `pkg/gateway/middleware`, `pkg/config`, `pkg/sysagent/tools`; Vitest next to the Sign-in section, the Settings screens and `src/lib`; one Playwright spec file. GREEN runs only these targeted tests through `heavy` under the own-tests rule. CHECK is a different instance. Hands-on UAT on the exact #1519 cut commit is required (gateway WebSocket handlers).

---

## User-facing documentation

| ID | Page | TODO |
|---|---|---|
| DOC-009 | `docs/security.md` | Signing in on several browsers: up to 10; the 11th ends the one used longest ago; last use is not kept across a restart, so after a restart browsers not used since then are ended first, earliest sign-in first; 24-hour sign-in; Sign out ends this browser only; how to end a lost device's sign-in; ending a browser also stops its preview links but cannot take back what it downloaded; when the server cannot save an end, it answers with an error, the ended browser is refused at once and no longer listed, and the server's next successful save removes it for good; if saving keeps failing and the server restarts before any save, that browser can sign in again until its 24 hours have passed. Manual Sign out: what the sign-in screen says when the server answered with an error or no answer came, and how to make sure (sign in, then Sign out other browsers). When no answer is received, the screen does not know whether the action happened and says so. Sign-ins are kept in their own file, `browser_sessions.json` in the Omnipus home folder, not in `config.json`; agents cannot read it; do not delete it to sign browsers out (deleting it can bring back the sign-in from before the update; use Sign out other browsers or change the password). Lane C frontend adds this text: "A sign-in lasts 24 hours. Sign-ins made by a version from before 11 November 2026 are not carried over (they had expired weeks ago anyway); if one was still open, sign in again." An ended browser whose page is reloaded by hand without browser storage forgets the counts and its place. Recovery from a stolen sign-in by mode: local — sign in, Sign out other browsers, change the password (ends every sign-in and app token); desktop and hosted — sign in, Sign out other browsers, and secure the omnipus.ai account (no promise that an omnipus.ai password change ends sign-ins here). App tokens from `POST /auth/login` are capped at 10, oldest dropped. What an ended browser sees: the sign-in screen, a count of messages not kept or possibly not sent, and the same place after signing in |
| DOC-014 | `docs/settings.md` | Add Sign-in to the section list (Security group, after Programs; 13 sections), with its immediate actions (not saved through the Save bar) and their outcomes, including the stale-list warning; change the old-tab map rows for `signin` and `devices` to Sign-in; replace "Device pairing and signed-in browsers are not in Settings at the moment." with a sentence about device pairing only; add the search terms |
| DOC-015 | `docs/tools.md` | No change: no tool can read or change sign-ins, and `set_config` keeps refusing `gateway.users`. Recorded so the reviewer does not look for an update |

---

## Traceability Matrix

| Requirement | User Story | BDD Scenario(s) | Test Name(s) | DOC |
|---|---|---|---|---|
| FR-074 | US-8 | Ending another browser; End buttons are named for their browser | signInSection.test | DOC-009 |
| FR-076 | US-7 | The configuration read never shows sign-ins; The list shows every signed-in browser | TestBrowserSessions_UserAgentLabels (D-16); TestBrowserSessions_ListEndSignOutOthers | DOC-009 |
| FR-077 | US-7 | One password-strength check per request | TestBrowserSessions_OneBcryptPerRequest (D-6) | — (no user-visible change) |
| FR-078 | US-7 | The 11th sign-in ends the one used longest ago; Simultaneous sign-ins never exceed the cap; A failed save of a new sign-in changes nothing | TestBrowserSessions_EvictsLeastRecentlyUsed (D-5); TestLogin_FailedSaveKeepsState | DOC-009 |
| FR-079 | US-7 | A sign-in older than its lifetime is refused | TestBrowserSessions_ExpiryEnforcedServerSide (D-6) | DOC-009 |
| FR-080 | US-8 | Only a signed-in person may use the browser list; The list shows every signed-in browser | TestBrowserSessions_PersonOnly; TestBrowserSessions_RouteTable; TestBrowserSessions_ListEndSignOutOthers | DOC-009 |
| FR-081 | US-8 | Ending a sign-in without the CSRF header is refused; A request with a bearer token never acts as a browser sign-in | TestBrowserSessions_ListEndSignOutOthers (D-7 rows 9–11); TestBrowserSessions_BearerNeverActsAsBrowser | — (no user-visible change) |
| FR-082 | US-8 | Ending one sign-in by id; Sign out other browsers needs a browser sign-in; An End whose save fails is refused at once and saved by the next write | TestBrowserSessions_ListEndSignOutOthers (D-7) | DOC-009 |
| FR-083 | US-7 | A password change ends every sign-in | TestChangePassword_EndsAllBrowsersAndTokens; TestChangePassword_RacesSignIn; G-24 | DOC-009 |
| FR-084 | US-7 | Ending a sign-in closes its live connection; Every way a sign-in ends closes its live connections; An established socket is closed through its own writer; The live-browser client alone goes to sign-in on 1008; Expiry closes an idle socket; An agent's running turn continues | TestBrowserSessions_EndClosesWebSockets; forcedSignOut.test; G-22 | DOC-009 |
| FR-085 | US-7 | The sign-in from before the update keeps working | TestBrowserSessions_LegacyMigration; G-21 | DOC-009 |
| FR-086 (with former FR-093) | US-7 | The planted-cookie protection still works with several sign-ins; Duplicate-cookie recovery verifies by secret, within its budget | TestPlantedCookieGuard_WithSessionSet (D-14, rows 5 and 5b for the budget) | — (no user-visible change) |
| FR-087 (with former FR-101) | US-7 | Sign out ends only this browser; App tokens are not touched; A platform-mode sign-in joins the set; both #1595 scenarios | TestLogout_EndsOnlyThisBrowser; TestBrowserSessions_PlatformSeam; TestLogin_REST1595CookieJars; TestLogin_BearerSurvivesBelowCap; G-28 | DOC-009 |
| FR-088 | US-7 | Sign-in events are audited | TestBrowserSessions_Audit | — (audit log only) |
| FR-090 | US-8 | list, End, Sign out other browsers, only-this-browser, already-gone, cannot-load, outcomes, pending scenarios | signInSection.test (D-17); G-23 | DOC-014 |
| FR-091 | US-7 | After a restart, unused sign-ins go first; A gateway restart keeps every sign-in; Simultaneous sign-ins never exceed the cap; A use racing an eviction is ordered by the eviction snapshot | TestBrowserSessions_RestartEvictionOrder (D-5 rows 8, 10, 11); TestBrowserSessions_MintCountsAsUse (D-5 rows 12, 13) | DOC-009, DOC-014 |
| FR-092 | US-7 | Every way a sign-in ends revokes its preview links; A preview mint racing the end is refused | TestBrowserSessions_EndRevokesPreviewGrants; G-27 | DOC-009 |
| FR-094 | US-7 | The cross-site read defense covers new and legacy cookies | TestSessionCookie_CrossSiteSubresourceRefused (D-15) | — (no user-visible change) |
| FR-095 | US-7 | A socket registration racing the end is refused; A preview mint racing the end is refused | TestBrowserSessions_AdmissionAfterEndRefused; TestBrowserSessions_EndRevokesPreviewGrants | — (no user-visible change) |
| FR-096 | US-7 | The legacy sign-in survives saves and restarts; A legacy entry with no issue time is not carried over; A failed migration write signs nobody out; Ending the legacy sign-in | TestBrowserSessions_LegacyMigration | DOC-009 |
| FR-097 | US-7 | An ended browser goes straight to sign-in and says what was not sent; A 401 under recheck paints no error before sign-in | forcedSignOut.test; authRecheck.test; G-22 | DOC-009 |
| FR-098 | US-7 | Eleven sign-ins in one test do not trip a shared limiter | TestAuthLimiters_IsolatedPerTest | — (test-only) |
| FR-099 (with former FR-102) | US-7 | An End whose save fails is refused at once and saved by the next write; Sign out other browsers and Sign out with a failed save; A failed migration write signs nobody out | TestBrowserSessions_ListEndSignOutOthers (D-7 rows 12–14); TestBrowserSessions_LegacyMigration | DOC-009 |
| FR-100 (with former FR-089) | US-7 | No config.json writer can bring a removed sign-in back; Agent tools cannot reach the sign-in file; An unreadable sign-in file signs everybody out; The configuration read never shows sign-ins | TestBrowserSessions_ConfigWritersCannotRestore; TestSecretSet_BrowserSessionsFile; TestGetConfig_NeverServesSessions | DOC-009 |
| FR-103 | US-8 | Changes to the Settings package | settingsRoute.legacyTabs.test; settingsSearch.test; settingsMap.test | DOC-014 |
| FR-104 | US-7 | An ended browser goes straight to sign-in and says what was not sent | forcedSignOut.test; G-22 | DOC-009 |
| FR-105 | US-8 | Manual Sign out tells the person what happened | manualSignOut.test; G-22 | DOC-009 |
| FR-106 | US-8 | A pending action cannot be sent twice; Each action shows its outcome inline; Manual Sign out tells the person what happened | signInSection.test; manualSignOut.test | DOC-014 |

Check: 28 FRs (FR-074, FR-076 to FR-106 without FR-089, FR-093, FR-101 and FR-102, which round 3 merged into FR-100, FR-086, FR-087 and FR-099), each with a story, at least one scenario and one named test.

---

## Assumptions

- GitNexus was not connected; the three HIGH rows are **Inferred**. backend-lead runs `impact` on `ResolveUserFromCookie`, `genuineSessionResend`, `PreviewSessionKey`, `WSHandler.writePump` and `BrowserWSHandler.writePump` before editing.
- The terminal-request design for established sockets follows the existing `wsConn.closeCatchUp` / `closeReq` path (read, not run); that it meets 15 s under a blocked writer (10-second write wait plus the 1-second check) is proven only by order 13.
- The product holds at most one human account (`GatewayConfig.Users` comment); the set is per account anyway.
- Socket close reaches the existing WebRTC cleanup (`browser_ws.go::readLoop` calls `detachWebRTCViewer`); verified by reading, not run.
- A failed `fileutil.WriteFileAtomic` leaves the target file and its modification time unchanged (it writes a temporary file in the same folder and renames it); read in `pkg/fileutil/file.go`, not run.
- Whether an omnipus.ai password change ends gateway sign-ins is **Unknown**; nothing in this package depends on it.

## Clarifications

### 2026-11-20

- Q: Is #1096 in the Settings package? → A: no longer; cut at 05:08Z by the chief into this spec (superseded 2026-12-03, below).
- Q: How does a request find its sign-in among up to 10? → A: a public id before the secret; one bcrypt compare per ordinary request (FR-077).
- Q: What binds sockets, previews and audit to a browser? → A: the sign-in id, never the plaintext cookie (C-1 "One browser identity").
- Q: Which credential wins on a mixed request? → A: the bearer (FR-081).
- Q: How is #598 handled? → A: test-fixture isolation (FR-098).

### 2026-12-03

- Q: Is #1096 in the Settings package? → A: yes again, as lane C of #1519, one landing (parallel map).
- Q: How long does a sign-in last? → A: 24 hours; the wireframe sample row is corrected (founder Q112 A).
- Q: Is last use kept across a restart? → A: no, memory only; after a restart unused sign-ins go first, earliest sign-in first, and the screen and docs say so (founder Q113 B).
- Q: What does a failed save of an end mean? → A: refused at once in memory, a plain 500 and an ERROR log, saved by the next successful write; a restart before any save is an accepted risk (Chief Architect checkpoint 1; C-1, FR-099).
- Q: What happens to unsent chat messages when a browser is ended? → A: not kept, counted in the notice; possibly-sent messages named as such (FR-097). Architect decision within #1146's "kept, or the user is told it could not be kept": keeping text on a browser that may be the lost one is the riskier choice.
- Q: Where are sign-ins stored? → A: in their own file `browser_sessions.json`, not in `config.json` (Chief Architect ruling 11:03Z, after grill R2-CRIT-001).
- Q: Is the rider list confirmed? → A: yes, by the Chief Architect at 09:54Z with the parallel map; both lane C sides start now; contract commit due 18:00Z.
- Q: How does an ended socket get closed? → A: under the registry lock, before the file write: a priority terminal request to its own writer; the existing 10-second write wait bounds a write in progress; closed within 15 s of the end; never written from the revocation path (FR-084, Chief Architect checkpoint 1).
- Q: What does a wrong current password answer? → A: 401 "current password is incorrect", as `HandleChangePassword` does today (Chief Architect checkpoint 1: keep today's answer).
- Q: Can a sign-in made with the old password survive a password change? → A: no; sign-in and password change hold the same registry lock for their whole operation (C-1 item 2).

## Questions for the founder

**FQ-5: founder question pending, built on A** (Chief Architect 12:35Z; the PM asks). A: an old sign-in without a recorded time is refused, so the small group updating straight from a build older than 11 November 2026 signs in once more. B: keep it working with the rare, unbounded extension of the 24 hours; B brings back one rule (the missing time taken from the `config.json` modification time) and its test. FQ-3 was answered as Q112 A and FQ-4 as Q113 B on 2026-12-03 (`omnipus-coordination/decisions/2026-12-03-founder-answers-q100-q120.md`).

---

## Round-1 fix log

Findings from `docs/internal/specs/settings-redesign-spec-review.md` (round 1 of the Settings spec) that moved here with the [#1096] block.

| Finding | What changed | Section |
|---|---|---|
| CRIT-001 Preview grants outlive an ended browser | One browser identity (sign-in id) keys previews, mail and attachment grants; every end cause revokes them; racing mints refused; 18-case test; G-27; DOC-009 says downloaded content stays | C-1 "One browser identity", "Ending is ordered"; threat T1b; FR-092, FR-095; SC-010 |
| MAJ-011 One-bcrypt limit vs duplicate-cookie recovery | Split budgets: 1 compare for an ordinary request, recovery capped at 4; verification by secret, never by id; clear-only on ambiguity or exhaustion; D-14 order permutations | FR-077, FR-086, FR-093; Performance Bounds; D-14 |
| MAJ-015 Legacy cookie not durably represented | Stored marker `legacy: true`; one-time migration write; `issued_at` set once; write-failure path | C-1 Storage and Migration; FR-085, FR-096; D-6 row 5; legacy scenarios; G-21 extended |
| MAJ-016 Restart resets eviction order | Resolved by founder Q113 B: memory only, stated order after a restart | FR-091; D-5 rows 8, 10, 11 |
| MAJ-017 End vs in-flight socket admission (warning) | Ordered end under the registry lock; registration and mints re-check; barrier tests; expiry closes idle sockets | C-1 "Ending is ordered"; FR-084, FR-095; D-6 row 9 |
| MAJ-018 Cross-site read defense not covered | Fetch Metadata refusal required before every cookie path; CSRF rule by credential; bearer never acts as a browser | FR-081, FR-094; D-7 rows 9–11; D-15; threat T5b |
| MIN-002 "End session" wording | Confirm reads "End sign-in"; title "End this browser's sign-in?" | FR-074; scenario "Ending another browser" |
| Review Q3 / FQ-3 | Answered Q112 A | Questions for the founder |
| Review Q4 / FQ-4 | Answered Q113 B | Questions for the founder |
| Review source clarification: password change and app tokens | FR-083 states that app tokens are cleared too (today's `HandleChangePassword`) | FR-083; G-24 |
| MAJ-013 (#1146, #598 parts) | Riders get acceptance, test and docs rows | Riders; FR-097, FR-098 |

## Grill round-1 correction log (2026-12-03)

Review: `/workspace/logs/epic-1519/signin-1096/grill-r1-report.md` (spec blob `6c16e4682b`). Every finding applied; none rejected.

| Finding | What changed | Section |
|---|---|---|
| CRIT-001 Retry can claim an unsaved sign-out | A state for unsaved ends with its own coded 500 and a timed retry (removed at Chief Architect checkpoint 1: now a plain 500, saved by the next write); saved-but-not-refreshed counts as done; password change and eviction write first; restart limit stated; fault tests incl. restart | C-1 "Ending is ordered", contract, Storage; FR-082, FR-099, FR-100, FR-102; D-7 rows 12–15; four new scenarios; G-29; T11; SC-012 |
| MAJ-001 Failed migration cannot keep a missing issue time | Derived `id` from the hash; missing `issued_at` = file modification time; same values over failed starts; residual stated | C-1 Migration; FR-085, FR-096; D-6 row 5; dated-once scenario |
| MAJ-002 WebSocket contract named an HTTP 401 | 1008 close through the existing refusal path for both sockets; reconnect refused after upgrade; asyncapi description corrected; real-client and 1006 control tests | Integration Boundaries; C-1 table; FR-084; live-connection scenario; order 27 |
| MAJ-003 Platform recovery assumed local mode | Mode-specific recovery; no omnipus.ai password promise; seam test plus G-28 | T6; FR-083, FR-101; platform scenario; DOC-009 |
| MAJ-004 #1146 narrowed to a draft | Queued, failed, unconfirmed and typed messages; no error flash; neutral notice; return to the same place | FR-097, FR-104; #1146 scenario outline; G-22; Riders |
| MAJ-005 D-15 lacked Sec-Fetch-Dest | Header tuples per destination; 401 / anonymous stated; document and fetch controls | D-15; FR-094; contract GET 401 |
| MAJ-006 Read-only file is not a write failure | Write-failure seam that records the attempt; control without the seam | FR-102; failed-migration scenario |
| MAJ-007 Contract omitted errors | Full response matrix on `ErrorResponse` and common responses; four codes; fixed bodies; logout 500 | C-1 contract |
| MAJ-008 UI states missing | State and outcome tables, pending and stale states, exact copy, D-17 | UI Screens and States; FR-090; two scenarios |
| MAJ-009 #1595 oracle wrong | Two cookie jars; bearer cap boundary kept | #1595 scenarios; FR-087; G-19 |
| MAJ-010 Restart contract incomplete | Founder Q113 B made complete: no stored last use, optional `last_used_at`, eviction order, copy | BrowserSession; FR-091; D-5 rows 8, 10, 11; restart scenarios |
| MAJ-011 Settings still hides Sign-in | Settings changes table; parent clauses superseded; tests named | Changes to the Settings package; FR-103; DOC-014; Reachability |
| MIN-001 Field count | Five required plus optional `legacy`, listed one per row | C-1 Storage; FR-076 |
| MIN-002 Dialog instead of ConfirmDialog | `ConfirmDialog` for both confirmations | Design-System Components; FR-074 |
| MIN-003 No outcome announcement | Live region, focus rules, Cancel focus | Accessibility and Keyboard |
| MIN-004 No user journey | User Journey section | User Journey |
| MIN-005 Riders without owners | Owner columns; chief confirmation for #1519 flagged | Riders; header |
| MIN-006 D-14 forced four compares | Upper bound, zero allowed; separate at-budget row | D-14 rows 5, 5b; FR-093 |
| MIN-007 Stale inventory | Baseline `f5fa94e1d7`, moved symbols, line count, test files | Header; Existing Codebase Context |
| OBS-001 No pairing machinery | Kept: no pairing field or framework added | — |

## Grill round-2 correction log (2026-12-03)

Review: `/workspace/logs/epic-1519/signin-1096/grill-r2-report.md` (spec at `66769cd1ad`). Every finding applied; none rejected. Storage follows the Chief Architect ruling of 11:03Z (`omnipus-coordination/decisions/2026-12-03-ca-1096-signins-own-file.md`, `d2b0df8`).

| Finding | What changed | Section |
|---|---|---|
| R2-CRIT-001 Config writers can restore a removed sign-in | Sign-ins move to their own file `browser_sessions.json` (one reader and writer, 0600, atomic, one lock); the session store never writes `config.json`; round-1 FR-100 (SaveConfig copies sessions), "other writers keep the subtree" and `configMu` in the lock order deleted; barrier test over the real loader, repair, migration, struct save and Settings save, both orders, restart; agent tools denied the file; an unreadable file signs everybody out and never revives the old slot | C-1 Storage, "Ending is ordered"; FR-078, FR-089, FR-100, FR-102; T11b, T12; orders 10, 24; scenarios |
| R2-CRIT-002 Handshake helpers used on established sockets | Two paths: handshake refusal keeps `refuseWSAuth`; an established socket gets a non-blocking terminal request read first by its own writer (like `closeCatchUp`), plus a forced close at 4 s; no socket I/O under the registry lock; server-side termination within a fixed bound (15 s since checkpoint 1), 1008 delivery best effort; tests for streaming, blocked writer, ping, five sockets, full live-browser buffer, race detector | C-1 "Ending is ordered" item 5; FR-084; Integration Boundaries; order 13; SC-007 |
| R2-MAJ-001 Unrelated save moves the legacy anchor | Old fields stay untouched in `config.json`; the derivation runs only while the new file is missing; a saved new file fixes the value for good; the one remaining case (new file unwritable, `config.json` rewritten, restart) is founder question FQ-5, recommended option A, stated in DOC-009; restart tests for both cases | C-1 Migration; FR-085, FR-096; D-6 row 5; dated-once scenario |
| R2-MAJ-002 Live-browser client ignores 1008 | Lane C frontend changes `BrowserLiveWsConnection._createSocket` to call `forceLogout` without painting the error frame; client-alone test with a 1006 control; the false round-1 claim corrected | Existing Codebase Context; Integration Boundaries; FR-084; new scenario; order 27 |
| R2-MAJ-003 Manual Sign out has no unsaved journey | Result-specific notices on the sign-in screen; recovery without the ended sign-in; ordering rule against `forceLogout`; seven orderings tested | UI "Manual Sign out" table; FR-105; US-8 AS9; scenario; order 29; DOC-009 |
| R2-MAJ-004 Error flash during the auth recheck | Bounded "checking sign-in" state with a 5-second limit; error components show loading during it; existing safeguards kept | FR-097; scenario; order 30 |
| R2-MAJ-005 Storage denial loses disclosure | Counts and place kept in a memory slot across the hash redirect; storage denial crossed with the unsent states; only a manual reload loses them, documented | FR-104; #1146 rows; order 27; DOC-009 |
| R2-MAJ-006 Pending dialog has no exit | 15-second client limit, then "no answer" and reconciliation; Escape and Cancel inert while pending, Escape works when idle; late answers ignored | S4; Accessibility; FR-106; pending scenario; order 25 |
| R2-MAJ-007 D-15 row 6 wrong | Row 6 states today's clear-only, zero compares, no re-send through the real guard and route | D-15 row 6; regression table |
| R2-MAJ-008 Mint-time last use undefined | Issuance counts as use; `last_used_at` description aligned; barrier for use against eviction; D-5 rows 12, 13 | FR-091; `BrowserSession.last_used_at`; scenarios; order 31 |
| R2-MIN-001 Expired unsaved end | Expiry first: not listed, 404, cannot come back; SC-012 qualified (the unsaved-end state was removed at checkpoint 1) | C-1 item 1; FR-099; D-7 row 15; scenario; SC-012 |
| R2-MIN-002 Wording overclaims | save-again wording (removed at checkpoint 1); "no answer was received"; the text depends on whether the reload worked | UI tables; D-17; S3; non-behaviors |
| R2-MIN-003 Stale files and channel text | Real planted-cookie test files; asyncapi `channels.browser.description` added to the contract change | Existing Codebase Context; C-1 table; regression table |
| R2-MIN-004 Rider confirmation | Chief Architect confirmation 09:54Z recorded; one gate: both sides start now, contract commit due 18:00Z | Header; Riders |
| R2-OBS-001 Return routing | Reuse `captureLoginReturn` / `consumeLoginReturn`; no pairing machinery added | FR-104 |
| Grill notes | `password_change` in the audit scenario; D-14 ids are live candidates; D-16 512-byte boundary rows; D-17 no-answer-plus-failed-refresh, repeated unsaved-end rows (removed at checkpoint 1) and timeout rows; password change order with two files | scenarios; D-14, D-16, D-17; C-1 item 2; order 32 |

## Grill round-3 correction log (2026-12-03)

Review: `/workspace/logs/epic-1519/signin-1096/grill-r3-report.md` (head `1862f4482`). Every finding applied; none rejected. Chief Architect hints of 12:19Z followed (one registry lock for sign-in and password change; close sockets under the lock before the file write; no timer). Founder FQ-5 A recorded. Four requirements merged (32 → 28).

| Finding | What changed | Section |
|---|---|---|
| R3-CRIT-001 Password change races sign-in | Local sign-in and password change hold the session registry lock for their whole operation (password check and every write); lock order registry → `configMu`; wrong current password changes nothing; password change now ends sign-ins in memory first like End (refused in memory on a failed file write); both interleavings tested | C-1 item 2; FR-083, FR-095; scenario outline; order 32 |
| R3-CRIT-002 Forced close armed after the file write | Close happens under the registry lock at the moment of ending, before the file write: terminal request to the socket's own writer plus a write deadline on its network connection (no I/O, no timer; the round-2 4-second timer is deleted; that deadline was removed at checkpoint 1); expiry: check once a second, the bound counted from `issued_at + 24 h` (15 s since checkpoint 1); tests with the file write held and worst-phase expiry with a blocked writer; authentication reads the published set and never waits for the lock | C-1 items 1, 4, 5, 6; FR-084; order 13; scenarios |
| R3-MAJ-001 Wrong FQ-5 bound | Real rule: refused from the newly derived time + 24 h; extension = new minus previous derived time; no overall cap while failed write, settings save and restart repeat; boundary and repeated cases; founder answer A recorded; lifetime clause qualified; plain-words docs line for lane C frontend | C-1 Migration; FR-096; dated-once scenario; scope boundary; header; DOC-009 |
| R3-MAJ-002 CSRF recovery not bounded | 15 seconds is operation-wide: one signal forwarded through `withCsrfRetry` to its `/state` fetch and the retry; no replay after the limit; one reconciliation reload only, then S5a | FR-106; pending scenario; orders 25, 29 |
| R3-MAJ-003 Deletion documented as sign-out | Deletion is not a sign-out (it re-runs the migration); docs say so; honest test | C-1 Storage; DOC-009; unreadable-file scenario |
| R3-MAJ-004 Invented `code` on the error frame | Generated `ErrorFrame` (`type`, `message`) plus close 1008, the same shape as the handshake; no contract change | C-1 item 5; FR-084; Integration Boundaries; order 13 |
| R3-MIN-001 Parallel map not reconciled | Lane C file owners stated in the spec; the map's out-of-date rows named for its owner (Chief Architect) | Riders |
| R3-MIN-002 Wrong class name | `BrowserLiveWsConnection._createSocket` everywhere | Existing Codebase Context; Integration Boundaries; scenario; FR-084 |
| Simplicity | FR-089 → FR-100, FR-093 → FR-086, FR-101 → FR-087, FR-102 → FR-099; the round-2 forced-close timer removed | Functional Requirements; Traceability |
| Chief Architect 12:31Z (after round 3) | The FQ-5 extension is designed out: an old hash without `session_issued_at` is not migrated and is refused like an expired sign-in; the file-time rule, its residual, the `os.Chtimes` case and the FQ-5 docs line are deleted; Chief Architect 12:35Z: FQ-5 goes to the founder, built on A (B = that rule and its test back) | C-1 Migration; FR-085, FR-096; D-6 row 5; scenario "A legacy entry with no issue time is not carried over"; DOC-009; header; Questions for the founder |

## Chief Architect checkpoint-1 log (2026-12-03)

Record: `omnipus-coordination/decisions/2026-12-03-ca-1096-checkpoint1.md` (`54dcdb7`), verdict "fits, with these changes"; grill round 4 (`/workspace/logs/epic-1519/signin-1096/grill-r4-report.md`) is settled by it. Applied as one edit; the requirement count stays 28 (FR-099 rewritten, none added or removed).

| Finding | What changed | Section |
|---|---|---|
| R4-CRIT-001 A normal write replaces the extra close deadline | The extra deadline step is deleted; close is only the priority terminal request the writer already reads; the bound is the existing 10-second write wait plus the 1-second check, so "within 15 s" everywhere | C-1 item 5, Promise; asyncapi text (C-1 table); T1; FR-084; Integration Boundaries; AS7; scenarios; G-22; SC-007; order 13 |
| R4-CRIT-002 Expiry waits behind a file write | The expiry check reads the published set and closes through the socket registry's own lock, never under the session registry lock | C-1 item 4; FR-084; expiry scenario; constraints |
| R4-MAJ-001 Lock-free assertion | Oracle is now "the socket-I/O goroutine does not hold or acquire the session registry lock" (lock hooks); the global lock-availability assertion is removed | socket scenario outline; constraints; order 13 |
| R4-MAJ-002 Lock-free auth against last use | Last use is a per-entry atomic value in memory only, never under the registry lock, never written; eviction reads a snapshot under the lock | C-1 "Ending is ordered" lead; FR-091; eviction race scenario; constraints |
| R4-MAJ-003 A failed browser write evicts an app token | A failed write of a sign-in leaves no half state: memory and both files keep the previous state, 500, no app token lost; the developer picks the write order | C-1 item 2; FR-078; new scenario; order 20; constraints |
| Simplicity (Chief Architect) | The whole unsaved-end machinery is removed: the `BrowserSession` flag, its coded 500 with a count, the never-404 rule, the timed retry (also for the migration), the not-saved row and its save-again button, notices, D-7 row 15, D-17 rows 11 and 11a, test order 10 (later orders renumbered), G-29 and the expired-unsaved scenario. A failed save of an end answers today's uncoded 500 "Signed out, but the change could not be saved", logs an ERROR and keeps the id refused in memory; the next successful write saves it. Accepted risk stated: failing disk plus restart | C-1 contract, paths, bodies, items 1–2, Migration; T11; US-7 AS11; UI; FR-078, FR-082, FR-090, FR-096, FR-099, FR-105, FR-106; D-7, D-17; SC-012; DOC-009, DOC-014; traceability |
| R4-MIN-001 Wrong-password status | Keep today's answer. The handler answers 401 "current password is incorrect" (`rest_auth.go::HandleChangePassword`, pinned by `rest_auth_test.go::TestHandleChangePassword_WrongCurrentPassword`, declared 401 in `contracts/openapi.yaml`), so the spec now says 401; no behaviour change | C-1 item 2; Clarifications |
| R3-MIN-001 (carried) Parallel map | Already fixed on main; nothing to change here | — |
| UI wording that follows | The error texts for End and Sign out other browsers no longer say "could not be signed out" (a failed save does sign the browser out): "Ending <label> answered with an error. The list below shows the current state." and "Signing out other browsers answered with an error. The list below shows the current state."; the list is reloaded | UI outcome table; D-17 rows 3, 4, 9, 9a |
