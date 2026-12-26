// browserSessions.ts — the Settings → Sign-in client (#1096,
// signed-in-browsers-spec.md contract C-1). Wire types and schemas are the
// generated ones only (Hard Constraint #8). Every call takes the caller's
// AbortSignal: the section bounds each operation to 15 seconds (FR-106), and
// the CSRF recovery inside request() honours the same signal.

import {
  BrowserSessionList as BrowserSessionListSchema,
  BrowserSessionsSignOutOthersResponse as BrowserSessionsSignOutOthersResponseSchema,
} from '@/lib/api/generated/schemas'
import type {
  BrowserSession,
  BrowserSessionList,
  BrowserSessionsSignOutOthersResponse,
} from '@/lib/api/generated/openapi-types'
import type { ZodType } from 'zod'
import { request } from './http'

export type { BrowserSession, BrowserSessionList, BrowserSessionsSignOutOthersResponse }

/** GET /auth/browser-sessions: every live sign-in of this account, the current one first. */
export async function listBrowserSessions(signal?: AbortSignal): Promise<BrowserSessionList> {
  return request<BrowserSessionList>(
    '/auth/browser-sessions',
    signal ? { signal } : undefined,
    BrowserSessionListSchema as ZodType<BrowserSessionList>,
  )
}

/** DELETE /auth/browser-sessions/{id}: ends one other browser's sign-in (204). */
export async function endBrowserSession(id: string, signal?: AbortSignal): Promise<void> {
  return request<void>(`/auth/browser-sessions/${encodeURIComponent(id)}`, {
    method: 'DELETE',
    ...(signal ? { signal } : {}),
  })
}

/** POST /auth/browser-sessions/sign-out-others: ends every sign-in except this browser's. */
export async function signOutOtherBrowsers(signal?: AbortSignal): Promise<BrowserSessionsSignOutOthersResponse> {
  return request<BrowserSessionsSignOutOthersResponse>(
    '/auth/browser-sessions/sign-out-others',
    { method: 'POST', ...(signal ? { signal } : {}) },
    BrowserSessionsSignOutOthersResponseSchema as ZodType<BrowserSessionsSignOutOthersResponse>,
  )
}
