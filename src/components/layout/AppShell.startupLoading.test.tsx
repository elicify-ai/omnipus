/** Startup loading requirement: there is no reader of the bare tasks key.
 * Mount the real shell, singleton cache and HTTP adapters. Replace composed
 * screens and the socket provider, not AppShell's own queries or effects.
 */
import type { ReactNode } from 'react'
import { expect, it, vi } from 'vitest'
import { render, waitFor } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import type { AppState } from '@/lib/api/generated/openapi-types'
import { queryClient } from '@/lib/queryClient'
import { agent, http, json, settle, installEntryLoadingHooks } from '@/test/workspaceEntryLoading'

vi.mock('./Sidebar', () => ({ Sidebar: () => null }))
vi.mock('./NotificationPanel', () => ({ NotificationPanel: () => null }))
vi.mock('@/components/ui/toast-container', () => ({ ToastContainer: () => null }))
vi.mock('@/components/chat/MediaLightbox', () => ({ MediaLightbox: () => null }))
vi.mock('@/components/chat/OmnipusRuntimeProvider', () => ({
  OmnipusRuntimeProvider: ({ children }: { children?: ReactNode }) => children ?? null,
}))
vi.mock('@/hooks/useVersionCheck', () => ({ useVersionCheck: vi.fn() }))
vi.mock('@tanstack/react-router', () => ({
  Outlet: () => null, useLocation: () => ({ pathname: '/' }),
  useRouter: () => ({ navigate: vi.fn() }), useNavigate: () => vi.fn(),
  Link: ({ children }: { children?: ReactNode }) => children ?? null,
}))

import { authenticatedBeforeLoad } from '@/routes/-authenticatedBeforeLoad'
import { AppShell } from './AppShell'

installEntryLoadingHooks()

it('startup loads agents and application state but sends no unused GET tasks', async () => {
  const state: AppState = {
    onboarding_complete: true, dev_mode_bypass: false,
    identity: { mode: 'local', edition: 'core', signed_in: true },
  }
  http.replies.set('/api/v1/state', () => json(state))
  http.replies.set('/api/v1/notifications', () => json({ items: [], unread_count: 0, revision: 0 }))
  http.replies.set('/api/v1/gateway/god-mode', () => json({ enabled: false, available: false, supported: true, persisted: false }))
  // A reinstated prefetch gets a valid answer, not an unrelated fixture error.
  http.replies.set('/api/v1/tasks', () => json([]))
  render(<QueryClientProvider client={queryClient}><AppShell /></QueryClientProvider>)
  await waitFor(() => expect(queryClient.getQueryData(['app-state'])).toEqual(state))
  await waitFor(() => expect(queryClient.getQueryData(['agents'])).toEqual([agent(), agent('second')]))
  await settle()
  expect(http.paths.filter(path => path === '/api/v1/state'), 'positive control: real state adapter ran').toEqual(['/api/v1/state'])
  expect(http.paths.filter(path => path === '/api/v1/agents'), 'positive control: agents prefetch remains').toEqual(['/api/v1/agents'])
  expect(http.paths.filter(path => path.startsWith('/api/v1/tasks')), 'startup must not request an unused list').toEqual([])
  expect(queryClient.getQueryCache().find({ queryKey: ['tasks'], exact: true }), 'no unused bare cache entry').toBeUndefined()
})

it('a cold start asks for the application state once: the route check and the shell share the answer', async () => {
  const state: AppState = {
    onboarding_complete: true, dev_mode_bypass: false,
    identity: { mode: 'local', edition: 'core', signed_in: true },
  }
  http.replies.set('/api/v1/state', () => json(state))
  http.replies.set('/api/v1/auth/validate', () => json({ username: 'loading-reader', role: 'admin' }))
  http.replies.set('/api/v1/notifications', () => json({ items: [], unread_count: 0, revision: 0 }))
  http.replies.set('/api/v1/gateway/god-mode', () => json({ enabled: false, available: false, supported: true, persisted: false }))
  await authenticatedBeforeLoad({ location: { href: '/' } })
  expect(http.paths.filter(path => path === '/api/v1/state'), 'the route check asked').toHaveLength(1)
  render(<QueryClientProvider client={queryClient}><AppShell /></QueryClientProvider>)
  await waitFor(() => expect(queryClient.getQueryData(['agents'])).toEqual([agent(), agent('second')]))
  await settle()
  expect(http.paths.filter(path => path === '/api/v1/state'), 'the shell did not ask again').toHaveLength(1)
})
