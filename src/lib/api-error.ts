// ApiError is the typed error thrown by request() in @/lib/api for any non-2xx
// HTTP response or transport-level failure. Callers branch on `err.status` (or
// the `is*Error()` helpers) to render context-specific UX without re-parsing
// stringified error messages.
//
// Why this exists: before this class, `request()` threw raw `Error` instances
// whose `.message` was `"${status}: ${body}"`. Callers across the SPA had to
// regex the message to recover the status code, which was brittle, fragile to
// translation, and collapsed transport failures (network down) into the same
// branch as legitimate HTTP errors. ApiError separates the wire response
// (status / code / body) from the human-facing message (userMessage).
//
// Backward-compat note: the inherited `Error.message` is set to the legacy
// `"${status}: ${userMessage}"` string for `status > 0`, and to `userMessage`
// alone for transport failures (`status === 0`). Code paths that haven't been
// migrated to type-narrow on ApiError still produce the same string they
// always did, so the migration is mechanical rather than a UX change.

export interface ApiErrorOptions { // not-wire-format: constructor options for the ApiError class; never sent over any HTTP/WS boundary
  /**
   * Optional machine-readable code from the backend. Most server endpoints
   * return `{"error": "..."}` without a code field today, so this is best-
   * effort and frequently absent. When present (e.g. a future migration to
   * `{"code":"INVALID_CSRF","message":"..."}`), callers can branch on it
   * instead of/in addition to `status`.
   */
  code?: string
  /**
   * Names the request field the error is about (ADR-068 validation bodies,
   * e.g. "provider", "model", "criteria", "dod", "blocked_by" —
   * `contracts/components/schemas/ErrorResponse.yaml`'s `field` property).
   * Present only on field-attributable 4xx validation errors; the preferred,
   * structured channel for routing a rejection to a specific control —
   * callers should not parse `userMessage` to recover this (see
   * `taskValidationError.ts`'s `fieldFromValidationError`).
   */
  field?: string
  /**
   * Raw response body for debug/log surfaces. Never display this directly to
   * end users — use `userMessage` for UI.
   */
  body?: string
  /**
   * Underlying error (e.g. the TypeError from a failed `fetch()`) for stack
   * preservation. Surfaced via the standard `Error.cause` plumbing.
   */
  cause?: unknown
  /**
   * Milliseconds to wait before retrying, parsed from a `Retry-After`
   * response header (see `parseRetryAfterMs`). Undefined when the header was
   * absent, unparseable, or resolved to a non-positive delay. Consumers that
   * retry (e.g. `queryClient.ts`'s mutation retry delay) should prefer this
   * over a fixed backoff curve when present — the server is stating exactly
   * how long its congestion/rate-limit condition is expected to last.
   */
  retryAfterMs?: number
  /**
   * The server answered, but the page went away before the answer's body had
   * arrived. A write that ends this way may already be done.
   */
  answerCutOff?: boolean
}

/**
 * Parses a `Retry-After` response header into milliseconds. RFC 9110 §10.2.3
 * allows two forms: an integer number of seconds ("120") or an HTTP-date.
 * Returns undefined for an absent/unparseable header, or one that resolves to
 * a non-positive delay (already-past HTTP-date, or a zero/negative seconds
 * value) — callers fall back to their own default backoff in that case.
 */
function parseRetryAfterMs(value: string | null): number | undefined {
  if (value === null || value.trim() === '') return undefined
  const seconds = Number(value)
  if (Number.isFinite(seconds)) {
    return seconds > 0 ? seconds * 1000 : undefined
  }
  const dateMs = Date.parse(value)
  if (Number.isNaN(dateMs)) return undefined
  const deltaMs = dateMs - Date.now()
  return deltaMs > 0 ? deltaMs : undefined
}

/**
 * defaultUserMessage returns a generic, safe-to-display string for a given
 * HTTP status class. Used as the fallback when the server response body is
 * empty, unparseable, or visibly leaks server internals.
 *
 * F5a (SILENT-FAILURES-rate-limits-dd25339bf.md): `retryAfterMs`, when
 * known, is folded into the 429 line — a safe, generic improvement (it
 * names a NUMBER, not server-internal phrasing) that benefits every 429
 * caller app-wide, not just the two knowledge queries this fix round
 * otherwise scopes itself to. Every other status's generic text is
 * UNCHANGED — see this file's own `rateLimitedWriteRefusalMessage` and
 * `api-error.rateLimit.test.ts`'s "existing per-status override policy"
 * block for why the wider "show the server's raw reason instead" idea was
 * deliberately NOT applied here.
 */
function defaultUserMessage(status: number, retryAfterMs?: number): string {
  if (status === 0) return 'Network unavailable. Check your connection.'
  if (status === 401) return 'Your session has expired. Please log in again.'
  if (status === 403) return "You don't have permission to perform this action."
  if (status === 404) return 'The requested resource was not found.'
  if (status === 408) return 'The request timed out. Please try again.'
  if (status === 409) return 'This conflicts with the current state. Please refresh and try again.'
  if (status === 410) return 'This item is no longer available.'
  if (status === 413) return 'The request is too large.'
  if (status === 429) {
    if (typeof retryAfterMs === 'number' && retryAfterMs > 0) {
      return `Too many requests. Please slow down and try again in ${Math.ceil(retryAfterMs / 1000)}s.`
    }
    return 'Too many requests. Please slow down and try again shortly.'
  }
  if (status >= 500 && status < 600) return 'The server is unavailable. Please try again in a moment.'
  if (status >= 400 && status < 500) return 'The request was rejected by the server.'
  return 'An unexpected error occurred.'
}

/**
 * F5a: recovers the server's own `error`/`message` field from a raw JSON
 * response body, if parseable — the SAME extraction
 * `getLibraryErrorMessage` (src/components/library/libraryErrorMessage.ts)
 * already performs for Library dialogs. Duplicated locally rather than
 * imported: this is a foundational `lib/` file with no dependency on
 * component-tree code, and the extraction itself is a few lines: not
 * sharing it is cheaper than the layering violation importing it would be.
 */
export function parseServerErrorField(body: string | undefined): string | undefined {
  if (!body) return undefined
  try {
    const parsed = JSON.parse(body) as { error?: unknown; message?: unknown }
    if (typeof parsed.error === 'string' && parsed.error.trim().length > 0) return parsed.error
    if (typeof parsed.message === 'string' && parsed.message.trim().length > 0) return parsed.message
  } catch {
    // Not JSON (or unparsable) — nothing recoverable.
  }
  return undefined
}

export class ApiError extends Error {
  /**
   * HTTP status code from the response. `0` indicates a transport-level
   * failure (DNS, TCP, TLS, fetch threw) — i.e. the request never reached
   * a stage where the server could answer.
   */
  readonly status: number
  /**
   * Optional machine-readable code from the response body. See `ApiErrorOptions.code`.
   */
  readonly code?: string
  /**
   * Names the request field the error is about. See `ApiErrorOptions.field`.
   */
  readonly field?: string
  /**
   * Human-displayable error message. Safe to render in UI as-is. Defaults
   * apply when the server doesn't return a useful body.
   */
  readonly userMessage: string
  /**
   * Raw response body, if any. Use for debugging/logging only.
   */
  readonly body?: string
  /**
   * Milliseconds to wait before retrying, parsed from a `Retry-After`
   * response header. See `ApiErrorOptions.retryAfterMs`.
   */
  readonly retryAfterMs?: number
  /** See `ApiErrorOptions.answerCutOff`. */
  readonly answerCutOff?: boolean

  constructor(status: number, userMessage?: string, options?: ApiErrorOptions) {
    const message =
      userMessage && userMessage.trim().length > 0
        ? userMessage
        : defaultUserMessage(status, options?.retryAfterMs)
    // Legacy compat: the historical Error.message contract was "${status}: ${body}"
    // for HTTP errors and a plain string for transport failures. Preserve that
    // exactly so any un-migrated caller that still does err.message.includes('409')
    // / err.message.startsWith('401') keeps working.
    const errMessage = status > 0 ? `${status}: ${message}` : message
    super(errMessage, options?.cause !== undefined ? { cause: options.cause } : undefined)
    this.name = 'ApiError'
    this.status = status
    this.code = options?.code
    this.field = options?.field
    this.userMessage = message
    this.body = options?.body
    this.retryAfterMs = options?.retryAfterMs
    this.answerCutOff = options?.answerCutOff
    // Stabilise prototype for `instanceof` to work across realms / when minified.
    Object.setPrototypeOf(this, ApiError.prototype)
  }

  /** True for 401 (no session) / 403 (forbidden). */
  isAuthError(): boolean {
    return this.status === 401 || this.status === 403
  }

  /** True for 404. */
  isNotFound(): boolean {
    return this.status === 404
  }

  /** True for 429. */
  isRateLimited(): boolean {
    return this.status === 429
  }

  /** True for any 5xx response. */
  isServerError(): boolean {
    return this.status >= 500 && this.status < 600
  }

  /** True for transport-level failures (no HTTP response received). */
  isNetworkError(): boolean {
    return this.status === 0
  }

  /**
   * fromResponse builds an ApiError from a non-2xx Response, parsing the body
   * as JSON `{code?, error?, message?}` when possible and falling back to
   * plain text. This is a static convenience so request() in api.ts and the
   * standalone uploadFiles() path both stay in sync.
   *
   * H3-FE: Guards against large or binary bodies that could freeze the UI when
   * rendered as a toast:
   *   - Bodies larger than 4 KiB are rejected; defaultUserMessage() is used instead.
   *   - Bodies whose Content-Type is not text/ or application/json, or that
   *     contain >5% non-printable bytes in the first 256 bytes, are rejected.
   */
  static async fromResponse(res: Response): Promise<ApiError> {
    // Captured once, up front, so every return path below (including the
    // early oversized/non-text/binary-body bailouts, which never reach the
    // JSON parse further down) still carries it — a congestion/rate-limit
    // response's Retry-After value must not be dropped just because its body
    // happened to be big, non-JSON, or binary.
    const retryAfterMs = parseRetryAfterMs(res.headers.get('retry-after'))

    // H3-FE: Reject oversized bodies before reading.
    const MAX_BODY_BYTES = 4 * 1024 // 4 KiB
    const contentLengthHeader = res.headers.get('content-length')
    const declaredLength = contentLengthHeader !== null ? parseInt(contentLengthHeader, 10) : null
    if (declaredLength !== null && !isNaN(declaredLength) && declaredLength > MAX_BODY_BYTES) {
      console.warn('[api-error] response body too large, using status default', {
        status: res.status,
        contentLength: declaredLength,
      })
      return new ApiError(res.status, defaultUserMessage(res.status, retryAfterMs), { retryAfterMs })
    }

    // H3-FE: Reject non-text, non-JSON content types before reading.
    const contentType = res.headers.get('content-type') ?? ''
    const isTextLike =
      contentType.includes('application/json') ||
      contentType.includes('text/')
    // When Content-Type is absent we allow reading and rely on the binary-sniff below.
    if (contentType !== '' && !isTextLike) {
      console.warn('[api-error] non-text content-type, using status default', {
        status: res.status,
        contentType,
      })
      return new ApiError(res.status, defaultUserMessage(res.status, retryAfterMs), { retryAfterMs })
    }

    let bodyText: string
    try {
      bodyText = await res.text()
    } catch (err) {
      // Reading body failed (e.g. response stream errored). Use statusText —
      // `?? ''` guards a Response whose own statusText is itself absent
      // (a spec-compliant fetch Response always carries a string, even
      // empty, but a hand-built test double is not obligated to).
      console.warn('[api-error] Could not read response body:', err)
      bodyText = res.statusText ?? ''
    }

    // H3-FE: Reject bodies that exceed MAX_BODY_BYTES after the read (handles
    // servers that omit Content-Length).
    if (bodyText.length > MAX_BODY_BYTES) {
      console.warn('[api-error] response body exceeds cap after read, using status default', {
        status: res.status,
        bodyLength: bodyText.length,
      })
      return new ApiError(res.status, defaultUserMessage(res.status, retryAfterMs), { retryAfterMs })
    }

    // H3-FE: Binary content sniff — check the first 256 chars for non-printable
    // characters. If >5% are non-printable (i.e. code point < 0x20 excluding
    // common whitespace \t \n \r), treat as binary and use the default.
    if (bodyText.length > 0) {
      const sample = bodyText.slice(0, 256)
      let nonPrintable = 0
      for (let i = 0; i < sample.length; i++) {
        const cp = sample.charCodeAt(i)
        // Allow tab (0x09), newline (0x0A), carriage return (0x0D); reject other
        // control characters below 0x20 and also DEL (0x7F).
        if ((cp < 0x20 && cp !== 0x09 && cp !== 0x0a && cp !== 0x0d) || cp === 0x7f) {
          nonPrintable++
        }
      }
      if (nonPrintable / sample.length > 0.05) {
        console.warn('[api-error] binary content detected, using status default', {
          status: res.status,
          nonPrintableRatio: (nonPrintable / sample.length).toFixed(2),
        })
        return new ApiError(res.status, defaultUserMessage(res.status, retryAfterMs), { retryAfterMs })
      }
    }

    let parsedMessage: string | undefined
    let parsedCode: string | undefined
    let parsedField: string | undefined
    if (bodyText) {
      try {
        const parsed = JSON.parse(bodyText) as {
          code?: unknown
          error?: unknown
          message?: unknown
          field?: unknown
        }
        if (typeof parsed.code === 'string') parsedCode = parsed.code
        if (typeof parsed.field === 'string') parsedField = parsed.field
        if (typeof parsed.error === 'string') parsedMessage = parsed.error
        else if (typeof parsed.message === 'string') parsedMessage = parsed.message
      } catch {
        // Not JSON — fall back to the raw text below.
      }
    }

    // Display priority: status-class default (for known codes) > parsed JSON
    // message > non-empty body text > generic default.
    //
    // The earlier behaviour preferred the server-provided `error` field, but
    // that leaks server-internal phrasing into the user-facing toast (e.g.
    // "agent name already exists" vs the safer "This conflicts with the
    // current state. Please refresh and try again.") and surprises tests that
    // assume `userMessage` matches `defaultUserMessage(status)`. The raw
    // server text is still preserved on `body` and `message`.
    const knownStatuses = new Set([0, 401, 403, 404, 408, 409, 410, 413, 429])
    const isKnown = knownStatuses.has(res.status) || (res.status >= 500 && res.status < 600)
    const userMessage = isKnown
      ? defaultUserMessage(res.status, retryAfterMs)
      : (parsedMessage ?? (bodyText.trim().length > 0 ? bodyText : defaultUserMessage(res.status, retryAfterMs)))
    return new ApiError(res.status, userMessage, {
      code: parsedCode,
      field: parsedField,
      body: bodyText,
      retryAfterMs,
    })  }
}

/**
 * Type-narrowing predicate for catch blocks. Use this rather than
 * `err instanceof ApiError` directly — it stays robust if the class is
 * imported through different bundling realms (rare in this app, but the
 * predicate also documents intent at the call site).
 */
export function isApiError(err: unknown): err is ApiError {
  return err instanceof ApiError
}

/**
 * The machine code the gateway puts on a request whose reserved cookie
 * (omnipus-session / csrf / __Host-csrf) had a duplicate planted by a preview
 * (ADR-094 FR-015): 403 on a state-changing call, 401 on a GET. The same
 * response carries Set-Cookie lines that delete only the planted copies,
 * never the genuine host-only Path=/ cookie — so this error says nothing about
 * whether the session itself is valid; the next, clean request decides.
 */
export const PLANTED_COOKIE_CLEARED_CODE = 'planted_cookie_cleared'

/** True for the gateway's planted-cookie-cleared error (any status). */
export function isPlantedCookieClearedError(err: unknown): err is ApiError {
  return isApiError(err) && err.code === PLANTED_COOKIE_CLEARED_CODE
}

/**
 * The machine code the request layer (src/lib/api/http.ts) puts on a transport
 * failure the PAGE ITSELF caused: the page was unloading/reloading while the
 * fetch was in flight (a cancelled `pagehide`-era fetch rejects like any other
 * failed fetch), or the caller aborted it. #1604 follow-up: a sign-in reload
 * cancels the in-flight app-state fetch, which used to surface as the plain
 * status-0 "network unavailable" error and was logged by the route guard as a
 * false failure — the e2e console gate counted it (terminal-outcome.spec.ts).
 *
 * A cancel is still a thrown ApiError (never swallowed); only the
 * classification is added, so callers that need to tell "the page went away"
 * from "the network is down" branch on this code instead of guessing.
 */
export const REQUEST_CANCELLED_CODE = 'request_cancelled'

/** True for a transport failure the page itself cancelled (see REQUEST_CANCELLED_CODE). */
export function isRequestCancelledError(err: unknown): err is ApiError {
  return isApiError(err) && err.code === REQUEST_CANCELLED_CODE
}

/**
 * getErrorMessage extracts a human-displayable string from a caught error (or
 * a TanStack Query/`useMutation` `.error` field) for use in a toast, inline
 * form error, or `SaveStatus` message.
 *
 * Consolidates the `isApiError(err) ? err.userMessage : err instanceof Error
 * ? err.message : '<fallback>'` nested ternary that was hand-rolled
 * independently across the Settings screens (DataSection, SecuritySection,
 * SandboxSection, GodModeControl, ReAuthDialog, etc.) — same priority order,
 * one place to fix if it needs to change.
 *
 * Priority: `ApiError.userMessage` (already a safe, human-facing string —
 * see `ApiError.fromResponse` above) > `Error.message` > `fallback`.
 *
 * @param opts.statusOverrides — an optional map of HTTP status → message.
 * When an `ApiError`'s `status` has a matching entry, that string is
 * returned instead of `userMessage`. Used by call sites that want a
 * status-specific message rather than the generic
 * `defaultUserMessage(status)` copy would otherwise produce (see
 * ReAuthDialog, which overrides 401 with a "that password is incorrect"
 * message instead of the generic session-expired copy).
 */
export function getErrorMessage(
  err: unknown,
  fallback: string,
  opts?: { statusOverrides?: Partial<Record<number, string>> },
): string {
  if (isApiError(err)) {
    const override = opts?.statusOverrides?.[err.status]
    if (override !== undefined) return override
    return err.userMessage
  }
  if (err instanceof Error) return err.message
  return fallback
}

/**
 * F5a (SILENT-FAILURES-rate-limits-dd25339bf.md finding F5): the on-screen
 * message for a WRITE refused by a rate limiter (e.g. RecordFieldEditor's
 * `writeVaultRecord`) must say PLAINLY that nothing was saved and by when a
 * retry might succeed — `userMessage`/`getErrorMessage` alone never say
 * "saved" at all, because they are shared with READ callers too (a view
 * fetch's refusal is not "not saved"). This is therefore a SEPARATE,
 * write-specific message, not baked into the shared 429 default.
 *
 * Prefers the server's own specific reason (recovered from `.body`, the
 * same extraction `getLibraryErrorMessage` performs for Library dialogs —
 * e.g. the knowledge limiter's actual text, "too many knowledge requests —
 * at most 60 per 1m0s. Retry in 45s.") over a synthesized generic one, since
 * the real reason is more useful when it is safely recoverable. Always
 * prepends "Not saved" and appends the real wait when known.
 */
export function rateLimitedWriteRefusalMessage(err: ApiError): string {
  const serverReason = parseServerErrorField(err.body)
  if (serverReason) {
    // The server's own reason (e.g. the knowledge limiter's "too many
    // knowledge requests — at most 60 per 1m0s. Retry in 45s.") already
    // states its own wait — prepend "Not saved" without ALSO appending a
    // second, possibly-redundant wait clause.
    return `Not saved — ${serverReason.trim().replace(/\.+$/, '')}.`
  }
  const wait =
    typeof err.retryAfterMs === 'number' && err.retryAfterMs > 0
      ? ` Try again in ${Math.ceil(err.retryAfterMs / 1000)}s.`
      : ' Please wait a moment and try again.'
  return `Not saved — too many requests.${wait}`
}
