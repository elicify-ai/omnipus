// Oracles: signed-in-browsers-spec.md FR-097 — the ended browser's next
// request "goes to the sign-in screen with no error page in between" — plus
// the #1801 rule that the full-screen error is the first-load state only.
// Chief Architect ruling, 21 Dec 2026 (merge of #1801 and #1096): on a
// first-load failure (the workspace list still undefined) the container
// shows the loading shell while the sign-in check runs or a forced sign-out
// is in flight; with a loaded list the shell stays mounted. Keep the shell,
// router, query client, stores and both flag modules real; double only raw
// HTTP.
//
// The loading shell (WorkspaceShellSkeleton) carries no test id or role, and
// adding one is a product-code change a test row must not make. The rows
// assert its exact structure instead: seven chrome-header placeholders
// (h-11 w-20) and five skeleton cards (h-48 rounded-xl) — twelve
// animate-pulse elements in exactly that shape. No other container state
// renders it: the full-screen error state and the loaded shell render no
// animate-pulse element at all.
import { Profiler } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import {
  createMemoryHistory, createRootRoute, createRoute, createRouter, Outlet, RouterProvider,
} from '@tanstack/react-router'
import { QueryClientProvider } from '@tanstack/react-query'
import type { Workspace } from '@/lib/api/generated/openapi-types'
import { ApiError } from '@/lib/api-error'
import { workspacesQueryKeys } from '@/lib/api'
import { queryClient } from '@/lib/queryClient'
import { useConnectionStore } from '@/store/connection'
import { useSessionStore } from '@/store/session'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { useUiStore } from '@/store/ui'
import {
  beginManualSignOut, finishManualSignOut, forceLogout, isForceLoggingOut,
} from '@/lib/authLogout'
import { isCheckingSignIn, setCheckingSignIn } from '@/lib/signInCheck'
import { useActiveWorkspace, WorkspaceTabContainer } from './WorkspaceTabContainer'

const WORKSPACE: Workspace = {
  revision: 'a'.repeat(64),
  id: 'ws-1096-skeleton',
  name: 'Skeleton workspace',
  status: 'active',
  pinned: false,
  pin_order: 0,
  task_count: 0,
  core_team: [],
  is_default: true,
  created_at: '2026-11-05T00:00:00Z',
  updated_at: '2026-11-05T00:00:00Z',
}
// Exact copy of the full-screen error text, not imported from the implementation.
const ERROR_TEXT = 'Failed to load workspace. Check your connection and try again.'
const ACTIVE_PATH = '/api/v1/workspaces?status=active'
const ACTIVE_KEY = workspacesQueryKeys.list({ status: 'active' })
const productionDefaults = queryClient.getDefaultOptions()
let responseMode: 'failure' | 'success'
let requests: { method: string; path: string }[]
let unexpectedRequests: string[]

function workspaceResponse() {
  return new Response(JSON.stringify([WORKSPACE]), {
    status: 200, headers: { 'Content-Type': 'application/json' },
  })
}

// A test route consumer, not a mock of a production tab: the shell must
// actually resolve the workspace and publish its context before this mounts.
function WorkspaceContent() {
  const workspace = useActiveWorkspace()
  return (
    <main data-testid="workspace-skeleton-content">
      <h1>{workspace.name}</h1>
      <p>{workspace.id}</p>
    </main>
  )
}

async function mountWorkspace(onCommit = () => {}) {
  const root = createRootRoute({ component: Outlet })
  const workspace = createRoute({
    getParentRoute: () => root,
    path: '/workspaces/$workspaceId',
    component: () => <WorkspaceTabContainer workspaceId={WORKSPACE.id} />,
  })
  // Non-chat content avoids unrelated chat-runtime/provider setup. The list
  // query and blocking-error/loading branches belong to the common shell.
  const content = createRoute({ getParentRoute: () => workspace, path: 'settings', component: WorkspaceContent })
  const router = createRouter({
    routeTree: root.addChildren([workspace.addChildren([content])]),
    history: createMemoryHistory({ initialEntries: [`/workspaces/${WORKSPACE.id}/settings`] }),
  })
  await router.load()
  return render(
    <QueryClientProvider client={queryClient}>
      <Profiler id="workspace-sign-in-skeleton" onRender={onCommit}>
        <RouterProvider router={router} />
      </Profiler>
    </QueryClientProvider>,
  )
}

// The loading shell's exact structure: twelve placeholders in the skeleton's
// own two shapes (seven chrome-header blocks, five cards). A bare
// .animate-pulse probe would be too loose; the full-screen error and the
// loaded shell render none of these.
function expectShellSkeleton() {
  expect(document.querySelectorAll('.animate-pulse'),
    'the loading shell shows exactly the skeleton placeholders').toHaveLength(12)
  expect(document.querySelectorAll('.animate-pulse.h-11.w-20'),
    'seven chrome-header placeholders').toHaveLength(7)
  expect(document.querySelectorAll('.animate-pulse.h-48.rounded-xl'),
    'five skeleton cards').toHaveLength(5)
}

function expectNoFullScreenError() {
  expect(screen.queryByText(ERROR_TEXT, { exact: true })).toBeNull()
  expect(screen.queryByTestId('workspace-container-error')).toBeNull()
}

function expectNoShellMarkers() {
  expect(screen.queryByTestId('workspace-top-bar')).toBeNull()
  expect(screen.queryByTestId('workspace-skeleton-content')).toBeNull()
}

async function expectLoadedWorkspace() {
  expect(await screen.findByRole('heading', { name: WORKSPACE.name })).toBeVisible()
  expect(screen.getByTestId('workspace-skeleton-content')).toHaveTextContent(WORKSPACE.id)
  expect(screen.getByTestId('workspace-top-bar')).toBeVisible()
  expectNoFullScreenError()
  expect(queryClient.getQueryState(ACTIVE_KEY)).toMatchObject({ status: 'success', fetchStatus: 'idle' })
  expect(queryClient.getQueryData(ACTIVE_KEY)).toEqual([WORKSPACE])
}

beforeEach(() => {
  localStorage.clear()
  queryClient.clear()
  // No retry overrides beyond the harness baseline: the first failed attempt
  // is the state the guard decides on.
  queryClient.setDefaultOptions({ ...productionDefaults, queries: { ...productionDefaults.queries, retry: false } })
  useConnectionStore.setState(useConnectionStore.getInitialState(), true)
  useWorkspacesStore.setState({ ...useWorkspacesStore.getInitialState(), activeWorkspaceId: WORKSPACE.id }, true)
  useUiStore.setState(useUiStore.getInitialState(), true)
  // An already-selected chat is normal workspace state; unrelated session
  // HTTP stays out of scope.
  useSessionStore.setState({
    ...useSessionStore.getInitialState(),
    activeSessionId: 'existing-session-1096',
    activeAgentId: 'mia',
    sessionByWorkspace: {
      [WORKSPACE.id]: { id: 'existing-session-1096', agentId: 'mia', type: 'main', title: null },
    },
  }, true)
  useConnectionStore.getState().recordDisconnect(null)
  responseMode = 'failure'
  requests = []
  unexpectedRequests = []
  // The real router resets browser scroll; jsdom has no implementation.
  vi.stubGlobal('scrollTo', vi.fn())
  vi.stubGlobal('fetch', vi.fn<typeof fetch>().mockImplementation(async (input, init) => {
    const url = new URL(String(input), 'http://localhost')
    const method = (init?.method ?? 'GET').toUpperCase()
    const path = url.pathname + url.search
    if (method !== 'GET' || path !== ACTIVE_PATH) {
      unexpectedRequests.push(`${method} ${path}`)
      throw new Error(`Unexpected sign-in-skeleton-test HTTP: ${method} ${path}`)
    }
    requests.push({ method, path })
    if (responseMode === 'failure') throw new TypeError('Failed to fetch')
    return workspaceResponse()
  }))
})

afterEach(async () => {
  cleanup()
  queryClient.clear()
  vi.unstubAllGlobals()
  queryClient.setDefaultOptions(productionDefaults)
  useConnectionStore.setState(useConnectionStore.getInitialState(), true)
  useSessionStore.setState(useSessionStore.getInitialState(), true)
  useWorkspacesStore.setState(useWorkspacesStore.getInitialState(), true)
  useUiStore.setState(useUiStore.getInitialState(), true)
  localStorage.clear()
  // Both flags are module state: a stale one would leak the guard's answer
  // into the next row and hide which half of the disjunction it tested.
  expect(isCheckingSignIn(), 'the sign-in check flag resets for the next row').toBe(false)
  expect(isForceLoggingOut(), 'the forced sign-out flags reset for the next row').toBe(false)
  expect(unexpectedRequests, 'no unstubbed network or unrelated API success fallback').toEqual([])
})

describe('WorkspaceTabContainer — first-load failure under the sign-in check or a forced sign-out (FR-097)', () => {
  it('R-A: the first load fails while the sign-in check runs — the loading shell shows, not the full-screen error', async () => {
    // The real flag module: set before mount, so the whole first load runs
    // while the validity check is open. Reset in finally.
    setCheckingSignIn(true)
    try {
      await mountWorkspace()
      // Premise: the first load really failed with no data — the state the
      // full-screen error owns when neither flag is set.
      await waitFor(() => expect(queryClient.getQueryState(ACTIVE_KEY)).toMatchObject({ status: 'error', fetchStatus: 'idle' }))
      expect(queryClient.getQueryState(ACTIVE_KEY)?.error).toBeInstanceOf(ApiError)
      expect(requests).toEqual([{ method: 'GET', path: ACTIVE_PATH }])
      // FR-097: loading, not an error page, while the check is open.
      await waitFor(expectShellSkeleton, { timeout: 2000 })
      expectNoFullScreenError()
      expectNoShellMarkers()
    } finally {
      setCheckingSignIn(false)
    }
  })

  it('R-C: a loaded list keeps its shell when a refresh fails during the sign-in check — no skeleton, no full-screen error', async () => {
    const commits: { header: Element | null; content: Element | null; skeletonPlaceholders: number }[] = []
    responseMode = 'success'
    await mountWorkspace(() => {
      commits.push({
        header: document.querySelector('[data-testid="workspace-top-bar"]'),
        content: document.querySelector('[data-testid="workspace-skeleton-content"]'),
        skeletonPlaceholders: document.querySelectorAll('.animate-pulse.h-11.w-20').length,
      })
    })
    await expectLoadedWorkspace()
    const header = screen.getByTestId('workspace-top-bar')
    const content = screen.getByTestId('workspace-skeleton-content')

    setCheckingSignIn(true)
    try {
      // Flush the flag's own re-render so the failure window below measures
      // only failed-refresh renders.
      await act(async () => {})
      const firstRefetchCommit = commits.length

      responseMode = 'failure'
      await act(async () => { await queryClient.refetchQueries({ queryKey: ACTIVE_KEY }) })
      // The observer's listener flush is timer-scheduled (notifyManager); wait
      // until a render that reflects the failed refresh actually reached the
      // component, or the screen assertions below read the pre-refetch screen.
      await waitFor(() => expect(commits.length, 'the failed refresh must reach the component').toBeGreaterThan(firstRefetchCommit))

      // Premise: the refresh really ran and really failed while the loaded
      // list stayed cached.
      expect(queryClient.getQueryState(ACTIVE_KEY)).toMatchObject({ status: 'error', fetchStatus: 'idle' })
      expect(queryClient.getQueryData(ACTIVE_KEY)).toEqual([WORKSPACE])
      expect(requests).toEqual([
        { method: 'GET', path: ACTIVE_PATH },
        { method: 'GET', path: ACTIVE_PATH },
      ])

      // The loaded shell keeps its exact DOM nodes: no loading shell replaces
      // it and the full-screen first-load error does not appear either.
      expect(screen.getByTestId('workspace-top-bar')).toBe(header)
      expect(screen.getByTestId('workspace-skeleton-content')).toBe(content)
      expectNoFullScreenError()
      expect(document.querySelectorAll('.animate-pulse.h-11.w-20'),
        'no loading shell over the loaded workspace').toHaveLength(0)
      const refetchCommits = commits.slice(firstRefetchCommit)
      expect(refetchCommits.length, 'observe the failed-refresh renders rather than an empty history').toBeGreaterThan(0)
      expect(refetchCommits.every((commit) => commit.header === header && commit.content === content && commit.skeletonPlaceholders === 0),
        'every failed-refresh render must retain the loaded shell with no loading shell').toBe(true)
    } finally {
      setCheckingSignIn(false)
    }
  })

  // R-B runs last: the real forceLogout() resets its flags on a real 2 s
  // debounce timer, which this row's finally waits out, so no earlier row may
  // depend on that wait.
  it('R-B: the first load fails while the real forced sign-out is in flight — the loading shell shows, not the full-screen error', async () => {
    expect(isForceLoggingOut()).toBe(false)
    // The real forced sign-out path — no mock of isForceLoggingOut: the
    // module's own redirecting flag is set synchronously by forceLogout()
    // itself. The harness router is a memory router, so the hash redirect
    // cannot unmount the container; jsdom applies the hash change.
    forceLogout()
    expect(isForceLoggingOut(), 'premise: the forced sign-out is in flight').toBe(true)
    try {
      await mountWorkspace()
      // Premise: the first load really failed with no data.
      await waitFor(() => expect(queryClient.getQueryState(ACTIVE_KEY)).toMatchObject({ status: 'error', fetchStatus: 'idle' }))
      expect(requests).toEqual([{ method: 'GET', path: ACTIVE_PATH }])
      // FR-097: loading, not an error page, while the sign-out is in flight.
      await waitFor(expectShellSkeleton, { timeout: 2000 })
      expectNoFullScreenError()
      expectNoShellMarkers()
    } finally {
      // forceLogout resets both flags after a real 2 s debounce; wait it out
      // (bounded) so no later render or the afterEach control sees a stale
      // forced sign-out.
      const deadline = Date.now() + 5000
      while (isForceLoggingOut() && Date.now() < deadline) {
        await new Promise((resolve) => setTimeout(resolve, 250))
      }
      expect(isForceLoggingOut(), 'the forced sign-out flags reset after the debounce window').toBe(false)
    }
  }, 20_000)

  // R-D (corrected after the Chief Architect's 22 Dec 02:07Z correction of
  // the 23:56Z ruling and the fixed rule of 22 Dec 03:05Z): forceLogout()
  // drops the cached list with the session, so after a loaded list the next
  // load starts with no data. If that next load fails while the forced
  // sign-out is in flight, FR-097 requires that the load failure shows as
  // loading — not as "Failed to load workspace" ("skeleton" in the ruling
  // was shorthand for loading). The cache drop is the real call's own; the
  // row's second mount is the next list load the sign-out's redirect
  // produces (the only real load trigger in this harness: a mounted screen
  // keeps its detached result and never re-fetches on its own). Runs last
  // with R-B: forceLogout resets its flags on a real 2 s debounce, which
  // this row's finally waits out, so no earlier row depends on that wait.
  it('R-D: after a loaded list, a real forced sign-out shows the loading shell on the next failed load — never the error page', async () => {
    const commits: { skeletonHeaderBlocks: number; skeletonCards: number; errorNode: Element | null; errorText: boolean }[] = []
    const observe = () => {
      commits.push({
        skeletonHeaderBlocks: document.querySelectorAll('.animate-pulse.h-11.w-20').length,
        skeletonCards: document.querySelectorAll('.animate-pulse.h-48.rounded-xl').length,
        errorNode: document.querySelector('[data-testid="workspace-container-error"]'),
        errorText: document.body.textContent?.includes(ERROR_TEXT) ?? false,
      })
    }
    responseMode = 'success'
    await mountWorkspace(observe)
    await expectLoadedWorkspace()
    expect(isForceLoggingOut()).toBe(false)

    forceLogout()
    expect(isForceLoggingOut(), 'premise: the forced sign-out is in flight').toBe(true)
    const commitsBeforeSignout = commits.length
    try {
      // The cache drop also notifies the still-mounted screen, whose last
      // render keeps its detached data — that render belongs to the dying
      // screen, not to the oracle. The window below is the NEXT list load's
      // renders: the flush lets the drop finish, the unmount ends the old
      // screen, and the fresh mount is the load that fails.
      await act(async () => {})
      responseMode = 'failure'
      cleanup()
      const commitsBeforeNextLoad = commits.length
      await mountWorkspace(observe)
      await waitFor(() => expect(queryClient.getQueryState(ACTIVE_KEY)).toMatchObject({ status: 'error', fetchStatus: 'idle' }))
      expect(requests).toEqual([
        { method: 'GET', path: ACTIVE_PATH },
        { method: 'GET', path: ACTIVE_PATH },
      ])
      expect(queryClient.getQueryState(ACTIVE_KEY)?.error).toBeInstanceOf(ApiError)

      // FR-097: the loading shell — the exact structure the earlier rows
      // pin — and never the full-screen error, on the screen and on every
      // render after the sign-out.
      await waitFor(expectShellSkeleton, { timeout: 2000 })
      expectNoFullScreenError()
      expectNoShellMarkers()
      const nextLoadCommits = commits.slice(commitsBeforeNextLoad)
      expect(nextLoadCommits.length, 'observe the next-load renders rather than an empty history').toBeGreaterThan(0)
      // FR-097: "while the forced sign-out runs … the load failure shows as
      // loading, not as 'Failed to load workspace'" (the Chief Architect's
      // fixed rule of 22 Dec 2026, 03:05Z: skeleton was shorthand for
      // loading). Two assertions follow. (a) No render after the sign-out
      // paints the error page — neither the text nor the container-error
      // node. (b) Every render after the failed load shows loading —
      // precisely the loading shell's structure the earlier rows pin: seven
      // chrome-header blocks and five skeleton cards. The screen never
      // unmounts mid-window in this harness: the redirect's hash change
      // cannot reach a memory router, so there is no unmounted render to
      // accept.
      expect(nextLoadCommits.every((commit) => commit.errorNode === null && !commit.errorText),
        `no render after the sign-out may paint the error page; commits=${JSON.stringify(nextLoadCommits)}`).toBe(true)
      expect(nextLoadCommits.every((commit) => commit.skeletonHeaderBlocks === 7 && commit.skeletonCards === 5),
        `every render after the failed load shows loading, never the error page; commits=${JSON.stringify(nextLoadCommits)}`).toBe(true)
      // The window the independent checker's audit opened: the dying first
      // screen's renders between the sign-out call and the next load belong
      // to the oracle too — FR-097's "no error page in between" covers them.
      // Every render from the sign-out call onward, first screen and next
      // load alike, paints no error page. (Additive: the two assertions
      // above and every earlier R-D assertion are unchanged.)
      const postSignoutCommits = commits.slice(commitsBeforeSignout)
      expect(postSignoutCommits.every((commit) => commit.errorNode === null && !commit.errorText),
        `no render from the sign-out call onward may paint the error page; commits=${JSON.stringify(postSignoutCommits)}`).toBe(true)
    } finally {
      // forceLogout resets both flags after a real 2 s debounce; wait it out
      // (bounded) so no later render or the afterEach control sees a stale
      // forced sign-out.
      const deadline = Date.now() + 5000
      while (isForceLoggingOut() && Date.now() < deadline) {
        await new Promise((resolve) => setTimeout(resolve, 250))
      }
      expect(isForceLoggingOut(), 'the forced sign-out flags reset after the debounce window').toBe(false)
    }
  }, 20_000)

  // R-E (the Chief Architect's 22 Dec 2026 04:06Z pointer; the independent
  // checker's finding on the manual-sign-out branch): while a manual sign-out
  // waits for its answer, the real forceLogout() sets the redirect flag and
  // returns early (authLogout.ts's manual-pending branch) — it never reaches
  // the cache drop, so the cached list stays. A loaded list that then fails a
  // refresh therefore keeps its shell: the 21 Dec ruling's loaded-list case,
  // now with the forced sign-out flag also set. The pending state is set
  // through the exported real module functions — no mock — and
  // finishManualSignOut(null) in the finally clears it so the rows stay
  // independent. Runs last with R-B and R-D: the manual branch resets the
  // redirect flag on a real 2 s timer, which this row's finally waits out.
  it('R-E: a loaded list keeps its shell when a refresh fails during a forced sign-out with a manual sign-out pending', async () => {
    const commits: { header: Element | null; content: Element | null; skeletonPlaceholders: number }[] = []
    responseMode = 'success'
    await mountWorkspace(() => {
      commits.push({
        header: document.querySelector('[data-testid="workspace-top-bar"]'),
        content: document.querySelector('[data-testid="workspace-skeleton-content"]'),
        skeletonPlaceholders: document.querySelectorAll('.animate-pulse.h-11.w-20').length,
      })
    })
    await expectLoadedWorkspace()
    const header = screen.getByTestId('workspace-top-bar')
    const content = screen.getByTestId('workspace-skeleton-content')

    beginManualSignOut()
    try {
      forceLogout()
      // Premise: the forced sign-out is in flight AND the loaded list is
      // still cached — the manual-pending branch's own state (no cache drop
      // happened on this path).
      expect(isForceLoggingOut(), 'premise: the forced sign-out is in flight').toBe(true)
      expect(queryClient.getQueryData(ACTIVE_KEY), 'premise: the loaded list is still cached').toEqual([WORKSPACE])

      // Flush any incidental render so the failure window below measures
      // only failed-refresh renders.
      await act(async () => {})
      const firstRefreshCommit = commits.length

      responseMode = 'failure'
      await act(async () => { await queryClient.refetchQueries({ queryKey: ACTIVE_KEY }) })
      // The observer's listener flush is timer-scheduled (notifyManager); wait
      // until a render that reflects the failed refresh actually reached the
      // component, or the screen assertions below read the pre-refetch screen.
      await waitFor(() => expect(commits.length, 'the failed refresh must reach the component').toBeGreaterThan(firstRefreshCommit))

      // Premise: the refresh really ran and really failed while the loaded
      // list stayed cached.
      expect(queryClient.getQueryState(ACTIVE_KEY)).toMatchObject({ status: 'error', fetchStatus: 'idle' })
      expect(queryClient.getQueryData(ACTIVE_KEY)).toEqual([WORKSPACE])
      expect(requests).toEqual([
        { method: 'GET', path: ACTIVE_PATH },
        { method: 'GET', path: ACTIVE_PATH },
      ])

      // FR-097 plus the loaded-list ruling of 21 Dec: the shell keeps its
      // exact DOM nodes — no loading shell replaces it and the full-screen
      // first-load error does not appear either.
      expect(screen.getByTestId('workspace-top-bar')).toBe(header)
      expect(screen.getByTestId('workspace-skeleton-content')).toBe(content)
      expectNoFullScreenError()
      expect(document.querySelectorAll('.animate-pulse.h-11.w-20'),
        'no loading shell over the loaded workspace').toHaveLength(0)
      const refreshCommits = commits.slice(firstRefreshCommit)
      expect(refreshCommits.length, 'observe the failed-refresh renders rather than an empty history').toBeGreaterThan(0)
      expect(refreshCommits.every((commit) => commit.header === header && commit.content === content && commit.skeletonPlaceholders === 0),
        'every failed-refresh render must retain the loaded shell with no loading shell').toBe(true)
    } finally {
      finishManualSignOut(null)
      // The manual branch resets the redirect flag on a real 2 s timer; wait
      // it out (bounded) so no later render or the afterEach control sees a
      // stale forced sign-out.
      const deadline = Date.now() + 5000
      while (isForceLoggingOut() && Date.now() < deadline) {
        await new Promise((resolve) => setTimeout(resolve, 250))
      }
      expect(isForceLoggingOut(), 'the forced sign-out flags reset after the debounce window').toBe(false)
    }
  }, 20_000)
})
