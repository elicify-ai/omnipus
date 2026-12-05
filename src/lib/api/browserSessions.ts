// browserSessions.ts: the signed-in browsers of this account (#1096,
// signed-in-browsers-spec.md C-1): list them, end one, sign out the others.
//
// Every call takes the AbortSignal of the caller's 15-second operation limit
// (FR-106); request() forwards it to fetch, to the CSRF recovery fetch and to
// the one retry (http.ts::withCsrfRetry).

import type { ZodType } from 'zod'
import {
  BrowserSessionList as BrowserSessionListSchema,
  BrowserSessionsSignOutOthersResponse as BrowserSessionsSignOutOthersResponseSchema,
} from '@/lib/api/generated/schemas'
import type {
  BrowserSessionList,
  BrowserSessionsSignOutOthersResponse,
} from '@/lib/api/generated/openapi-types'
import { request } from './http'

/** The error codes of the browser-session routes (C-1 fixed error bodies). */
export const BROWSER_SESSION_NOT_FOUND = 'browser_session_not_found'
export const BROWSER_SESSION_IS_CURRENT = 'browser_session_is_current'
export const BROWSER_SESSION_REQUIRED = 'browser_session_required'

/** GET /auth/browser-sessions: every unexpired sign-in of this account, current first. */
export function listBrowserSessions(signal?: AbortSignal): Promise<BrowserSessionList> {
  return request<BrowserSessionList>(
    '/auth/browser-sessions',
    { signal },
    BrowserSessionListSchema as ZodType<BrowserSessionList>,
  )
}

/** DELETE /auth/browser-sessions/{id}: ends another browser's sign-in (204). */
export function endBrowserSession(id: string, signal?: AbortSignal): Promise<void> {
  return request<void>(`/auth/browser-sessions/${encodeURIComponent(id)}`, { method: 'DELETE', signal })
}

/** POST /auth/browser-sessions/sign-out-others: ends every other browser sign-in; `ended` counts them. */
export function signOutOtherBrowsers(signal?: AbortSignal): Promise<BrowserSessionsSignOutOthersResponse> {
  return request<BrowserSessionsSignOutOthersResponse>(
    '/auth/browser-sessions/sign-out-others',
    { method: 'POST', signal },
    BrowserSessionsSignOutOthersResponseSchema as ZodType<BrowserSessionsSignOutOthersResponse>,
  )
}

