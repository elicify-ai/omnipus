// http.ts: Transport core — base URL, CSRF, the fetch wrapper, schema validation

import { ApiError, isApiError as isApiErrorFn, isPlantedCookieClearedError, REQUEST_CANCELLED_CODE } from '../api-error'
import { maybeDevToast } from '../dev-toast'
import { logError } from '../telemetry'
import { getAccountEpoch } from '../accountEpoch'
import type { ZodType } from 'zod'

// ── Schema validation error ────────────────────────────────────────────────────
//
// Thrown when an API response does not conform to the expected Zod schema.
// Only thrown when a schema was explicitly passed to request() — unvalidated
// calls fall back to the old untyped behaviour.
//
// In dev mode, a toast is emitted as well (see request() below).

export class ApiSchemaError extends Error {
  readonly endpoint: string
  readonly zodIssues: Array<{ path: (string | number)[]; message: string }>
  readonly rawBody: unknown

  constructor(endpoint: string, zodIssues: Array<{ path: (string | number)[]; message: string }>, rawBody: unknown) {
    super(`API response schema mismatch for ${endpoint}: ${zodIssues[0]?.message ?? 'unknown'}`)
    this.name = 'ApiSchemaError'
    this.endpoint = endpoint
    this.zodIssues = zodIssues
    this.rawBody = rawBody
  }
}

let _apiSchemaErrorCount = 0

export function getApiSchemaErrorCount(): number {
  return _apiSchemaErrorCount
}

export function resetApiSchemaErrorCount(): void {
  _apiSchemaErrorCount = 0
}

// True when a failed response-body read is the caller's cancellation (an error
// named AbortError, or the caller's signal already aborted) rather than a
// malformed response. Body-read catches rethrow it and record no schema error
// (#1791, #1794).
export function isAbortedBodyRead(cause: unknown, signal?: AbortSignal | null): boolean {
  return (
    (typeof cause === 'object' && cause !== null && (cause as { name?: unknown }).name === 'AbortError') ||
    signal?.aborted === true
  )
}

// Monotonic page-lifecycle generation (#1604 follow-up, fix round 1 — CA steer
// 2026-12-18 08:39Z: the cancel label belongs to the request, not to the
// page). Every `pagehide` — reload, navigation, close, and the back/forward
// cache, where `unload` does not fire — bumps it. A request captures the
// generation when its fetch starts; its rejection counts as page-cancelled
// only when the generation has moved since that capture, i.e. a `pagehide`
// happened while THIS request was in flight.
//
// Why a counter and not the previous sticky page-wide boolean: a page
// restored from the back/forward cache keeps the same JS world, so the once-
// set boolean stayed set forever and mislabelled every later genuine network
// failure as `request_cancelled` — hiding its "Failed to fetch app state"
// diagnostic. A request started after the restore captures the restored
// generation and can only be classified as a cancel if ANOTHER `pagehide`
// happens while it is in flight. An incrementing counter has nothing to
// reset.
let unloadGeneration = 0
if (typeof window !== 'undefined') {
  window.addEventListener('pagehide', () => {
    unloadGeneration++
  })
}

// True when a fetch rejection was caused by the page itself (a `pagehide`
// while THIS request was in flight, or the caller's abort) rather than by the
// network (#1604 follow-up: a sign-in reload cancels the in-flight app-state
// fetch, and that cancel must not be reported as "network unavailable"). Same
// abort shapes as isAbortedBodyRead, plus the per-request generation capture.
function isTransportCancelled(
  cause: unknown,
  startedAtGeneration: number,
  signal?: AbortSignal | null,
): boolean {
  return unloadGeneration !== startedAtGeneration || isAbortedBodyRead(cause, signal)
}

// The status-0 error for a failed fetch. A cancel (isTransportCancelled) gets
// the request_cancelled code on top of the same status and message, so every
// existing status-0 branch keeps working while callers that care can tell the
// two apart.
function transportError(
  cause: unknown,
  startedAtGeneration: number,
  signal?: AbortSignal | null,
): ApiError {
  return new ApiError(0, 'Network unavailable. Check your connection.', {
    cause,
    code: isTransportCancelled(cause, startedAtGeneration, signal) ? REQUEST_CANCELLED_CODE : undefined,
  })
}

/** The page-lifecycle generation a request keeps from its start. */
export function currentUnloadGeneration(): number {
  return unloadGeneration
}

/**
 * The error for an answer whose body stopped arriving because the page went
 * away after the request started; undefined when the page stayed, and the
 * failure is judged as usual. Same cancel as before the headers, but marked:
 * the server had already answered, so a write must not be sent again.
 */
export function answerCutOffByLeaving(cause: unknown, startedAtGeneration: number): ApiError | undefined {
  if (unloadGeneration === startedAtGeneration) return undefined
  return new ApiError(0, 'Network unavailable. Check your connection.', {
    cause,
    code: REQUEST_CANCELLED_CODE,
    answerCutOff: true,
  })
}

// Increment the API-schema-error counter AND emit a production telemetry
// event. Rate-limited inside logError so a contract-drift flood doesn't
// spam the log collector. Dev builds skip telemetry (they already get the
// dev toast).
export function _recordApiSchemaError(endpoint: string, issueCount: number): void {
  _apiSchemaErrorCount++
  if (!import.meta.env.DEV && import.meta.env.MODE !== 'test') {
    logError({
      event: 'apiSchemaError',
      endpoint,
      issueCount,
      totalErrors: _apiSchemaErrorCount,
    })
  }
}

export const BASE_URL = import.meta.env.VITE_API_URL ?? ''

// The server issues one of two cookie names depending on the request's TLS
// state. TLS: __Host-csrf (browser enforces Secure + Path=/ + no Domain).
// Plain HTTP: csrf (no __Host- prefix, Secure=false) — __Host- cookies are
// silently dropped by browsers on non-localhost plain-HTTP origins.
// Keep both constants in sync with pkg/gateway/middleware/csrf.go.
const CSRF_COOKIE_NAME = '__Host-csrf'

const CSRF_COOKIE_NAME_HTTP = 'csrf'

export const CSRF_HEADER_NAME = 'X-CSRF-Token'

const STATE_CHANGING_METHODS = new Set(['POST', 'PUT', 'PATCH', 'DELETE'])

// CSRF_EXEMPT_PATHS lists state-changing endpoints whose handler's job is to
// ISSUE the __Host-csrf cookie. They can't require the cookie to be present
// — that's the chicken-and-egg bootstrap problem. Keep this list in sync
// with pkg/gateway/middleware/csrf.go `exemptPaths` for /api/v1/* entries.
// Paths here are compared against the /api/v1/-prefixed URL.
//
// Why each entry is here:
//   - /api/v1/onboarding/complete — called on fresh install (no cookie exists).
//   - /api/v1/auth/login — called on first load of an existing install
//     (refresh, new tab); cookie may be absent until the login succeeds.
const CSRF_EXEMPT_PATHS = new Set<string>([
  '/api/v1/onboarding/complete',
  '/api/v1/onboarding/probe-provider',
  '/api/v1/auth/login',
])

// readCSRFCookie parses document.cookie and returns the __Host-csrf (or
// plain-HTTP `csrf`) value, or null if neither cookie is present. We
// intentionally do not cache — cookies can change after login/logout/
// onboarding/re-mint, and caching would cause stale tokens on the next
// state-changing call. Called fresh on every request (FR-010, r4-MAJ-004).
export function readCSRFCookie(): string | null {
  if (typeof document === 'undefined') return null
  // Try __Host-csrf (TLS) first, then the plain-HTTP fallback.
  for (const name of [CSRF_COOKIE_NAME, CSRF_COOKIE_NAME_HTTP]) {
    const prefix = `${name}=`
    for (const part of document.cookie.split(';')) {
      const trimmed = part.trim()
      if (trimmed.startsWith(prefix)) {
        const raw = trimmed.slice(prefix.length)
        // Apply decodeURIComponent defensively: if the browser percent-encoded
        // the cookie value (e.g. standard base64 "=", "+", "/"), we decode it
        // so the header value matches what the server originally set. If
        // decoding fails (malformed sequence such as a lone "%"), fall back to
        // the raw string and let the server compare verbatim.
        try {
          return decodeURIComponent(raw)
        } catch {
          return raw
        }
      }
    }
  }
  return null
}

/**
 * getCsrfCookie is the public form of readCSRFCookie, for the rare caller
 * that must build its own fetch() outside request() (e.g. the useAutoSave
 * pagehide/visibilitychange keepalive beacon, which fires a raw
 * `fetch(..., {keepalive:true})` that cannot go through the async request()
 * pipeline). Kept as a thin wrapper so there is exactly one cookie-parsing
 * implementation — see the "byte-for-byte identical" caution in
 * api.test.ts's own reimplementation of this logic.
 */
export function getCsrfCookie(): string | null {
  return readCSRFCookie()
}

// buildHeaders composes the standard request headers, layering (in order):
// content-type → CSRF header (read fresh) → caller overrides. There is no
// Authorization header here: the SPA authenticates via the omnipus-session
// cookie (sent automatically by the browser via credentials:'include' in
// performRequest below), never a JS-visible bearer token (US-5 / FR-010).
export function buildHeaders(extra?: HeadersInit): HeadersInit {
  const csrf = readCSRFCookie()
  return {
    'Content-Type': 'application/json',
    ...(csrf ? { [CSRF_HEADER_NAME]: csrf } : {}),
    ...extra,
  }
}

// isPathCSRFExempt checks whether a state-changing call can skip the
// client-side cookie-presence check. Only onboarding-complete is exempt —
// see CSRF_EXEMPT_PATHS.
function isPathCSRFExempt(apiPath: string): boolean {
  return CSRF_EXEMPT_PATHS.has(`/api/v1${apiPath}`)
}

// isCsrfFailureBody distinguishes a CSRF-caused 403 from a generic
// authorization/permission 403 (e.g. RBAC denial, agent-locked). The
// gateway's CSRF middleware (pkg/gateway/middleware/csrf.go writeCSRFError)
// always responds with {"error":"csrf cookie missing"|"csrf header
// missing"|"csrf token mismatch"} on a CSRF rejection — every other 403
// uses unrelated wording. We match on this fixed vocabulary (via
// ApiError.body, the raw response text) rather than a machine code because
// the endpoint does not emit one.
function isCsrfFailureBody(body: string | undefined): boolean {
  if (!body) return false
  return /csrf/i.test(body)
}

/**
 * withCsrfRetry wraps a single state-changing attempt and recovers from a
 * CSRF-specific 403 exactly once (FR-010 / FR-019 / r4-MAJ-004): a returning
 * user whose CSRF cookie expired (browser reopened same-day) — or whose very
 * first action is a state-changing call before any GET has hit the server —
 * gets rejected by the server's double-submit check even though a client-
 * side presence check (where one exists) saw a cookie. Recovery: issue a
 * safe GET (the gateway re-mints the CSRF cookie on any authenticated safe
 * request that lacks one), then re-run `attempt` with a freshly read cookie.
 * If the retry also fails, that failure is surfaced — this can never loop
 * more than once because `attempt` is invoked directly, not through this
 * wrapper again.
 *
 * Shared by request() (JSON calls) and the two multipart raw-fetch call
 * sites (uploadFiles, transcribeAudio) so the recovery logic isn't
 * duplicated three times.
 *
 * #1604 S1-R7-2 (founder-decided, landing 1): the replay belongs to the
 * signed-in user the call started for. The retry re-sends with the cookies
 * of whoever is signed in at that moment, so if the user signed out (and
 * someone else may have signed in) before the replay, the replay is dropped
 * and the original CSRF failure is returned: the change is not applied for
 * anyone, and the caller never sees a silent success.
 */
export async function withCsrfRetry<T>(attempt: () => Promise<T>, signal?: AbortSignal | null): Promise<T> {
  const account = getAccountEpoch()
  try {
    return await attempt()
  } catch (err) {
    if (isApiErrorFn(err) && err.status === 403 && isCsrfFailureBody(err.body)) {
      if (getAccountEpoch() !== account) throw err
      // signed-in-browsers-spec.md FR-106: the caller's time limit covers the
      // whole operation — the recovery fetch gets the same signal, and once
      // the limit is reached nothing is retried or replayed.
      if (signal?.aborted) throw err
      try {
        await performRequest('/state', signal ? { signal } : undefined, undefined)
      } catch {
        // Best-effort re-mint trigger — proceed to retry regardless of
        // whether the GET itself succeeded.
      }
      if (getAccountEpoch() !== account) throw err
      if (signal?.aborted) throw err
      return await attempt()
    }
    throw err
  }
}

/** Per-call transport options. */
export interface RequestOptions { // not-wire-format: in-browser transport switch, never sent
  /**
   * false: a CSRF 403 is surfaced instead of being recovered and replayed.
   * Only for a body that must never be sent twice automatically — the secret
   * card's submit (omnipus-system-agent FR-075, founder 2026-10-14). Every
   * other state-changing call keeps the one-time recovery.
   */
  csrfRetry?: boolean
  /**
   * false: a planted-cookie 403 raises no toast and stores no retry closure;
   * the error is returned to the caller (B1: the four package calls own their
   * recovery — epic #1094 spec "No automatic resend"; the Settings Save bar
   * shows the refusal itself, SAVE_BAR_WRITE). Default true, so every other
   * caller keeps today's one-retry toast.
   *
   */
  plantedCookieToast?: boolean
}

/**
 * A write of the Settings Save bar. The bar shows the refusal and Save changes
 * sends the current value; a toast's own Retry could store an older value
 * after a newer one, and the bar would not learn of it.
 */
export const SAVE_BAR_WRITE: RequestOptions = { plantedCookieToast: false }

// ── Planted-cookie recovery (ADR-094 FR-015(4) / S-4.2, order 27) ────────────
//
// When the gateway clears cookies a preview planted, it answers with a typed
// envelope on the failed call:
//   { code: 'planted_cookie_cleared',
//     error: 'Omnipus cleared cookies set by a preview — please retry' }
// (contracts/ PlantedCookieClearedError; `error` carries the human text, so
// the toast reads `message` when present and falls back to `error`)
// — 403 on a state-changing call, 401 on a GET. The SPA's ONE user-facing
// recovery affordance is a single error toast whose Retry action re-issues
// the EXACT same request once. Rules the spec's UI-states table and order 27
// pin:
//   • exactly ONE toast per event — a parallel burst of planted failures (a
//     query-cache refetch storm) collapses into one toast via a 5 s dedup
//     window (the same pattern as _schemaErrorLastToast in queryClient.ts);
//   • the re-issue is USER-initiated (the Retry action) — request() itself
//     never auto-retries a planted failure (a state-changing call must not
//     be re-run without the user's click);
//   • a FAILED retry never stacks a second toast — the retry goes through
//     requestOnce directly, so no recursive toast raise (S-4.2: duplicate
//     toasts fail the test).
const PLANTED_COOKIE_FALLBACK_MESSAGE =
  'Omnipus cleared cookies set by a preview — please retry'
const PLANTED_COOKIE_TOAST_DEDUP_MS = 5_000
let _plantedCookieToastAt = 0

/**
 * Raises the ONE planted-cookie recovery toast for the current event window.
 *
 * The toast message is the server's VERBATIM `message` recovered from
 * `err.body` — ApiError.userMessage is NOT usable here: for known statuses
 * (401/403) `ApiError.fromResponse` deliberately substitutes
 * `defaultUserMessage(status)`, so the server's human text only survives on
 * `body`. Falls back to the spec's verbatim recovery line when the body is
 * missing or unparseable.
 *
 * Awaited dynamic import (not a static top-level import): keeps @/store/ui
 * out of http.ts's static module graph — the same policy queryClient.ts's
 * _handleApiSchemaError already applies ("keep the ui store out of the
 * api-module init path"). A static edge from src/lib into the store executes
 * every vi.mock('@/store/ui') factory at test-file import time, before the
 * test file's own top-level consts initialize (TDZ ReferenceError — the
 * queryClient.test.ts red this removes). Ordering stays deterministic:
 * everything before the import is synchronous (the dedup check-and-set
 * cannot lose a race), and request() awaits this raise BEFORE rethrowing,
 * so the toast is queued before the planted error propagates to the caller.
 */
async function raisePlantedCookieToast(err: ApiError, retry: () => Promise<unknown>): Promise<void> {
  if (typeof window === 'undefined') return
  const now = Date.now()
  if (now - _plantedCookieToastAt < PLANTED_COOKIE_TOAST_DEDUP_MS) return
  _plantedCookieToastAt = now

  let message = PLANTED_COOKIE_FALLBACK_MESSAGE
  if (err.body) {
    try {
      const parsed = JSON.parse(err.body) as { message?: unknown; error?: unknown }
      if (typeof parsed.message === 'string' && parsed.message.trim().length > 0) {
        message = parsed.message
      } else if (typeof parsed.error === 'string' && parsed.error.trim().length > 0) {
        message = parsed.error
      }
    } catch {
      // Body wasn't JSON — keep the fallback recovery text.
    }
  }

  try {
    const { useUiStore } = await import('@/store/ui')
    useUiStore.getState().addToast({
      message,
      variant: 'error',
      action: {
        label: 'Retry',
        onClick: () => {
          void retry().catch((retryErr) => {
            // A failed user-initiated retry never re-toasts (S-4.2) and never
            // recurses into request()'s catch (requestOnce is called directly).
            console.warn('[api] planted-cookie retry failed', retryErr)
          })
        },
      },
    })
  } catch (importErr) {
    // Never let a failed store import mask the ORIGINAL planted error:
    // request() rethrows it unchanged whether or not the toast raise
    // succeeded.
    console.warn('[api] failed to load toast store for planted-cookie recovery', importErr)
  }
}

/**
 * The SPA-wide JSON transport entry point. Identical to `requestOnce` (the
 * CSRF gate + the single CSRF-recovery retry) plus the ONE ADR-094 planted-
 * cookie behaviour: a typed `planted_cookie_cleared` failure raises the
 * single recovery toast (with its Retry re-issue) while the error still
 * propagates to the caller unchanged.
 */
export async function request<T>(
  path: string,
  init?: RequestInit,
  schema?: ZodType<T>,
  onResponseHeaders?: (headers: Headers) => void,
  options?: RequestOptions,
): Promise<T> {
  try {
    return await requestOnce(path, init, schema, onResponseHeaders, options)
  } catch (err) {
    if (isPlantedCookieClearedError(err) && options?.plantedCookieToast !== false) {
      await raisePlantedCookieToast(err, () => requestOnce<T>(path, init, schema, onResponseHeaders, options))
    }
    throw err
  }
}

/**
 * requestResponse is request()'s raw-response sibling for a binary answer
 * (the package export download): the same client CSRF gate, the same CSRF
 * recovery (switchable with `csrfRetry`) and the same planted-cookie toast
 * (switchable with `plantedCookieToast`), but the successful Response is
 * returned unread so the caller can take its blob and headers. A non-2xx
 * answer throws the usual ApiError; a transport failure throws a status-0
 * ApiError.
 */
export async function requestResponse(
  path: string,
  init?: RequestInit,
  options?: RequestOptions,
): Promise<Response> {
  const once = () => gateAndDispatch(path, init, options, () => performRawRequest(path, init))
  try {
    return await once()
  } catch (err) {
    if (isPlantedCookieClearedError(err) && options?.plantedCookieToast !== false) {
      await raisePlantedCookieToast(err, once)
    }
    throw err
  }
}

async function performRawRequest(path: string, init?: RequestInit): Promise<Response> {
  let res: Response
  // Capture at fetch start: the unload-cancel label belongs to THIS request
  // (#1604 follow-up, fix round 1), so a later genuine failure is never
  // relabelled by a pagehide that happened before it began.
  const startedAtGeneration = unloadGeneration
  try {
    res = await fetch(`${BASE_URL}/api/v1${path}`, {
      ...init,
      credentials: 'include',
      headers: buildHeaders(init?.headers),
    })
  } catch (cause) {
    throw transportError(cause, startedAtGeneration, init?.signal)
  }
  if (!res.ok) {
    throw await ApiError.fromResponse(res)
  }
  return res
}

// The client CSRF gate and the optional one-time CSRF recovery shared by
// requestOnce (JSON) and requestResponse (raw).
function gateAndDispatch<T>(
  path: string,
  init: RequestInit | undefined,
  options: RequestOptions | undefined,
  attempt: () => Promise<T>,
): Promise<T> {
  // Client-side CSRF gate: reject state-changing calls that would be
  // guaranteed to 403 at the server. This gives a clear error immediately
  // instead of a cryptic "403 csrf cookie missing" from the network tab
  // and also prevents a cascade of dependent requests firing during a
  // broken auth state.
  //
  // We synthesize an ApiError with status 403 + a CSRF-specific code so
  // callers can branch on `err.code === 'csrf_missing'` without having to
  // string-match the message. The message text is preserved verbatim from
  // the previous implementation for any caller that hasn't migrated yet.
  const method = (init?.method ?? 'GET').toUpperCase()
  const stateChanging = STATE_CHANGING_METHODS.has(method)
  if (
    stateChanging &&
    !isPathCSRFExempt(path) &&
    readCSRFCookie() === null
  ) {
    return Promise.reject(
      new ApiError(
        403,
        `CSRF cookie missing — cannot ${method} ${path}. ` +
          `Log in or complete onboarding first so the server can issue the CSRF cookie.`,
        { code: 'csrf_missing' },
      ),
    )
  }
  return stateChanging && options?.csrfRetry !== false ? withCsrfRetry(attempt, init?.signal) : attempt()
}

async function requestOnce<T>(
  path: string,
  init?: RequestInit,
  schema?: ZodType<T>,
  onResponseHeaders?: (headers: Headers) => void,
  options?: RequestOptions,
): Promise<T> {
  return gateAndDispatch(path, init, options, () => performRequest<T>(path, init, schema, onResponseHeaders))
}

async function performRequest<T>(
  path: string,
  init?: RequestInit,
  schema?: ZodType<T>,
  onResponseHeaders?: (headers: Headers) => void,
): Promise<T> {
  const method = (init?.method ?? 'GET').toUpperCase()
  let res: Response
  // Capture at fetch start: the unload-cancel label belongs to THIS request
  // (#1604 follow-up, fix round 1), so a later genuine failure is never
  // relabelled by a pagehide that happened before it began.
  const startedAtGeneration = unloadGeneration
  try {
    res = await fetch(`${BASE_URL}/api/v1${path}`, {
      ...init,
      // Auth is the omnipus-session HttpOnly cookie — always send it (and
      // accept the server's Set-Cookie, e.g. a CSRF re-mint) even when
      // BASE_URL points at a different origin in dev (US-5 / FR-010).
      credentials: 'include',
      headers: buildHeaders(init?.headers),
    })
  } catch (cause) {
    // Transport-level failure — DNS, TCP, TLS, AbortController, or fetch threw
    // for any other reason. Surface as a status-0 ApiError so callers can
    // distinguish "browser couldn't reach the server" from "server said no".
    // A failure the page itself cancelled (a pagehide while THIS request was
    // in flight, or the caller's abort) carries the request_cancelled code on
    // top (#1604 follow-up) — same status and message, so status-0 branches
    // are unchanged.
    throw transportError(cause, startedAtGeneration, init?.signal)
  }
  if (!res.ok) {
    throw await ApiError.fromResponse(res)
  }

  // Optional observer for response headers needed beyond the body. History
  // paging authority lives in the generated response envelope, not this hook.
  // Success responses only: an error response carries no body contract the
  // caller is about to consume. Callers without an observer are unchanged.
  onResponseHeaders?.(res.headers)

  // Empty-body responses (HTTP 204 No Content, 205 Reset Content, or any 2xx
  // that explicitly advertises a zero-length body) carry no JSON to parse.
  // DELETE/PUT/POST handlers that return 204 would otherwise throw on
  // res.json() ("Unexpected end of JSON input"), making a successful mutation
  // appear to fail. Detect the DEFINITIVE empty-body signals and resolve with
  // `undefined` — the correct value for the Promise<void> callers (deleteTask,
  // deleteSkill, deleteMcpServer, deleteCredential, deleteSchedule, …).
  // clearAllSessions is NOT one of these — it returns HTTP 200 with a JSON
  // body, handled by the parse path below. We deliberately do NOT key off
  // Content-Type here: a non-JSON body with actual content (e.g. an HTML
  // error page served with a misconfigured 200) is a different failure
  // that must still flow to the schema/JSON-parse path below so it
  // surfaces as an ApiSchemaError, not a
  // silent success.
  const contentLength = res.headers.get('Content-Length')
  if (res.status === 204 || res.status === 205 || contentLength === '0') {
    return undefined as T
  }

  // Parse the response body, handling non-JSON (e.g. unexpected HTML 200)
  // gracefully — surface as ApiSchemaError with the raw text as rawBody so
  // callers can see what the server actually sent.
  let body: unknown
  try {
    body = await res.json() as unknown
  } catch (cause) {
    // A request the caller cancelled (React Query unmount, navigation) while
    // its body was being read is not a malformed response (#1791): rethrow the
    // abort and record no schema error. Every other read failure falls through.
    if (isAbortedBodyRead(cause, init?.signal)) {
      throw cause
    }
    // Never a malformed response, and never an empty success.
    const cutOff = answerCutOffByLeaving(cause, startedAtGeneration)
    if (cutOff) throw cutOff
    // A JSON-parse failure on a body with no Content-Length header is the
    // common shape of an empty 2xx (some gateways omit Content-Length on a
    // bodyless 200/202 instead of using 204). For a caller that passed NO
    // schema — i.e. a Promise<void> mutation — that is a legitimate success,
    // so resolve with undefined rather than throwing. When a schema WAS
    // provided the body genuinely should have been JSON, so surface the
    // ApiSchemaError as before.
    if (schema === undefined && (contentLength === null || contentLength === '')) {
      return undefined as T
    }
    const rawText = String(cause instanceof Error ? cause.message : cause)
    if (schema !== undefined) {
      _recordApiSchemaError(`${method} /api/v1${path}`, 1)
      const schemaErr = new ApiSchemaError(
        `${method} /api/v1${path}`,
        [{ path: [], message: 'Response is not valid JSON' }],
        rawText,
      )
      void maybeDevToast(`[api] Non-JSON response: ${path}`, `${method}:${path}:non-json`)
      throw schemaErr
    }
    // No schema — throw a generic ApiError for non-JSON bodies on non-2xx
    // (we already checked res.ok above, so a JSON parse error here on a 200
    // is itself unexpected; surface as a 0-status transport error).
    throw new ApiError(0, `Response from ${path} is not valid JSON`, { cause })
  }

  if (import.meta.env.DEV && schema === undefined) {
    console.warn(`[api] ${method} /api/v1${path}: no Zod schema — response validation skipped. Add schema from src/lib/api/generated/schemas.ts.`)
  }

  // When a Zod schema is provided, validate the response body against it.
  // On failure: throw ApiSchemaError (+ dev toast). Never silently return
  // schema-invalid data — callers that need the old unchecked behaviour
  // should not pass a schema.
  if (schema !== undefined) {
    const result = schema.safeParse(body)
    if (!result.success) {
      _recordApiSchemaError(`${method} /api/v1${path}`, result.error.issues.length)
      const schemaErr = new ApiSchemaError(
        `${method} /api/v1${path}`,
        result.error.issues.map((i) => ({ path: i.path as (string | number)[], message: i.message })),
        body,
      )
      const first = schemaErr.zodIssues[0]
      void maybeDevToast(`[api] Schema mismatch: ${path} — ${first?.message ?? 'unknown'}`, `${method}:${path}:schema`)
      throw schemaErr
    }
    return result.data
  }

  return body as T
}

/**
 * Rewrite a `409 Conflict` into an action-specific, human-actionable message
 * — the generic `ApiError` default for 409 ("This conflicts with the
 * current state. Please refresh and try again.") doesn't say WHY a
 * restart/run isn't possible right now. Only 409 is rewritten; every other
 * status (400/401/404/network) and every non-`ApiError` passes through
 * completely unchanged. Shared by `restartPlan`/`restartTask`/`runTask`
 * (ADR-052 FR-016/FR-019/FR-026 — restart/run reject with 409 for "not
 * restartable"/"not runnable" states).
 */
export function friendlyConflictError(err: unknown, message: string): unknown {
  if (isApiErrorFn(err) && err.status === 409) {
    return new ApiError(409, message, { code: err.code, body: err.body, cause: err.cause })
  }
  return err
}
