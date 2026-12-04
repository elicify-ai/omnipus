// Integration coverage: login.tsx's post-login cache invalidation vs.
// DefaultWorkspaceRedirect's "/" landing (components/workspaces/DefaultWorkspaceRedirect.tsx).
//
// Landing-race bugfix: login.tsx's handleSubmit navigates to "/" unconditionally;
// "/" mounts DefaultWorkspaceRedirect, which performs a SECOND, independent,
// effect-driven navigation once its own workspaces query resolves. That query's
// key (workspacesQueryKeys.list({status:'active'})) is SHARED with
// Sidebar.tsx's 30s poll. Before this fix, a successful login invalidated only
// the ['commands'] cache (see the sibling suite in -login.test.tsx); the
// workspaces cache was never told the session had changed.
//
// Why this needs a REAL, PERSISTENT QueryClient across MULTIPLE sign-ins
// (not a fresh QueryClient per test, as -DefaultWorkspaceRedirect.test.tsx
// uses): a single sign-in-and-land run starts from an EMPTY cache, fetches
// once, and lands correctly regardless of whether invalidation happens — a
// single run cannot distinguish "explicitly invalidated" from "cache
// happened to be empty". Only a LATER sign-in that reuses an
// already-populated, still-fresh (staleTime:30_000) cache entry can tell the
// two apart: without invalidation, TanStack Query v5 serves the OLD
// sign-in's cached data outright (no network call at all — see
// shouldFetchOnMount/isStale in query-core) because it is neither stale by
// time nor marked invalidated. Hence ten consecutive iterations sharing one
// queryClient, exactly like one browser tab across ten sign-in cycles.

import React from 'react'
import { describe, it, expect, vi, beforeEach, afterEach, beforeAll } from 'vitest'
import { render, screen, fireEvent, waitFor, cleanup } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { queryClient } from '@/lib/queryClient'
import { ApiError } from '@/lib/api-error'

// --- Router mock — shared useNavigate() spy for DefaultWorkspaceRedirect
// (login.tsx no longer navigates — the simpler design reloads) ---
const mockNavigate = vi.fn()
vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return {
    ...actual,
    createFileRoute: () => (opts: { component: React.ComponentType }) => opts,
    useNavigate: () => mockNavigate,
    redirect: (opts: unknown) => Object.assign(new Error('redirect'), { isRedirect: true, ...(opts as object) }),
  }
})

// --- Framer Motion mock — strip animations so no async DOM leftovers ---
vi.mock('framer-motion', () => ({
  motion: new Proxy(
    {},
    {
      get: (_target: object, prop: string) =>
        React.forwardRef(({ children, ...props }: Record<string, unknown>, ref: unknown) =>
          React.createElement(prop as string, { ...props, ref }, children as React.ReactNode)),
    },
  ),
  AnimatePresence: ({ children }: { children: React.ReactNode }) => children,
}))

// --- API mock — covers both login.tsx's and DefaultWorkspaceRedirect's imports ---
const mockLogin = vi.fn()
const mockLogout = vi.fn()
const mockFetchAppState = vi.fn()
const mockFetchWorkspaces = vi.fn()
const mockValidateToken = vi.fn()
vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    login: (...args: unknown[]) => mockLogin(...args),
    logout: (...args: unknown[]) => mockLogout(...args),
    fetchAppState: () => mockFetchAppState(),
    fetchWorkspaces: (...args: unknown[]) => mockFetchWorkspaces(...args),
    validateToken: (...args: unknown[]) => mockValidateToken(...args),
    isApiError: actual.isApiError,
  }
})

vi.mock('@/assets/logo/omnipus-avatar.svg?url', () => ({ default: '/test-avatar.svg' }))

vi.mock('./authValidation', () => ({
  resetTokenValidationCache: vi.fn(),
  checkTokenValidity: vi.fn().mockResolvedValue('ok'),
}))

// The REAL auth store: the design's sign-out-first and the startup identity
// record are store effects the suite must observe, not stub away.

// The reload that ends every sign-in (design point 3): stubbed so the suite
// can observe "the sign-in ended" without driving the test runner anywhere.
const reloadMock = vi.fn()
function stubReload(): void {
  Object.defineProperty(window, 'location', {
    value: { href: 'http://localhost/#/login', origin: 'http://localhost', hash: '', reload: reloadMock, replaceState: vi.fn() },
    writable: true,
  })
  vi.spyOn(window.history, 'replaceState').mockImplementation(() => {})
}
stubReload()

// Defaults that survive vi.clearAllMocks: a fresh signed-out page's startup
// check answers plain 401 (nobody signed in); the sign-out succeeds.
mockValidateToken.mockRejectedValue(new ApiError(401))
mockLogout.mockResolvedValue(undefined)

let LoginComponent: React.ComponentType | null = null
let WorkspaceRedirect: React.ComponentType<{ tab?: 'chat' | 'board' | 'calendar' }> | null = null

beforeAll(async () => {
  const loginMod = await import('./login')
  LoginComponent = (loginMod.Route as unknown as { component: React.ComponentType }).component
  const redirectMod = await import('@/components/workspaces/DefaultWorkspaceRedirect')
  WorkspaceRedirect = redirectMod.DefaultWorkspaceRedirect
})

/**
 * Re-materialize the login module graph (vi.resetModules + re-import) — see
 * -login.test.tsx freshLogin. The design replaces the module at the reload
 * (which is what clears the one-sign-in-per-tab guard); this test completes
 * TEN sign-ins, so each iteration starts in a fresh graph, exactly as the
 * reloaded page does, and lands on the fresh query client that graph cleared.
 */
async function freshLogin(): Promise<{ queryClient: typeof import('@/lib/queryClient')['queryClient'] }> {
  vi.resetModules()
  const loginMod = await import('./login')
  LoginComponent = (loginMod.Route as unknown as { component: React.ComponentType }).component
  const { queryClient } = await import('@/lib/queryClient')
  // Re-seed the defaults the fresh graph classifies with instanceof (see
  // -login.test.tsx freshLogin).
  const { ApiError } = await import('@/lib/api-error')
  mockValidateToken.mockRejectedValue(new ApiError(401))
  mockLogout.mockResolvedValue(undefined)
  return { queryClient }
}

async function signIn(): Promise<{ unmount: () => void }> {
  if (!LoginComponent) throw new Error('LoginComponent not loaded')
  const utils = render(<LoginComponent />)
  fireEvent.change(screen.getByLabelText(/username/i), { target: { value: 'admin' } })
  fireEvent.change(document.getElementById('login-password')!, { target: { value: 'secret' } })
  // V4-2: the screen blocks submit until the startup identity check answers —
  // the click is only effective once Sign in is enabled again.
  await waitFor(() => expect(screen.getByRole('button', { name: /sign in/i })).not.toBeDisabled())
  fireEvent.click(screen.getByRole('button', { name: /sign in/i }))
  return utils
}

function landOnRoot(client: typeof import('@/lib/queryClient')['queryClient']) {
  if (!WorkspaceRedirect) throw new Error('DefaultWorkspaceRedirect not loaded')
  return render(
    <QueryClientProvider client={client}>
      <WorkspaceRedirect />
    </QueryClientProvider>,
  )
}

describe('Bugfix: repeated sign-ins land on the CURRENT default workspace (landing race)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockFetchAppState.mockResolvedValue({ onboarding_complete: true })
    mockLogin.mockResolvedValue({ token: 'tok', role: 'admin', username: 'admin' })
    // Isolate this test from any other suite that shares the real singleton.
    queryClient.clear()
  })

  afterEach(() => {
    cleanup()
    queryClient.clear()
  })

  it('RE-AIMED (simpler design): ten consecutive sign-ins each end in the reload and land on THAT sign-in\'s default workspace, not a stale cached one', async () => {
    for (let i = 1; i <= 10; i++) {
      const workspaceId = `ws-${i}`
      mockFetchWorkspaces.mockResolvedValue([
        {
          id: workspaceId,
          name: `Workspace ${i}`,
          is_default: true,
          status: 'active',
          pinned: false,
          pin_order: 0,
          task_count: 0,
        },
      ])

      // A fresh graph per sign-in: the reloaded page's guard, cache and
      // one-sign-in-per-tab guard all start anew, exactly as in the browser.
      const { queryClient: freshClient } = await freshLogin()

      const { unmount: unmountLogin } = await signIn()
      // The sign-in no longer navigates anywhere — the page RELOADS (design
      // point 3), and the reloaded page's "/" mounts DefaultWorkspaceRedirect.
      await waitFor(() => {
        expect(reloadMock, 'BLOCKED: the simpler design not implemented — the sign-in did not end in the reload').toHaveBeenCalled()
      })
      unmountLogin()
      reloadMock.mockClear()

      const { unmount: unmountRedirect } = landOnRoot(freshClient)
      await waitFor(
        () => {
          expect(mockNavigate).toHaveBeenCalledWith({
            to: '/workspaces/$workspaceId/chat',
            params: { workspaceId },
            replace: true,
          })
        },
        // A generous per-iteration timeout — no real timers/retries are
        // exercised in the passing case, this just guards against a hang if
        // the bug regresses (stuck on the error/spinner state indefinitely).
        { timeout: 3000 },
      )
      unmountRedirect()
      mockNavigate.mockClear()
    }
  })
})
