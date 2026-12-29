// Phone Back stays on the list (FR-008; settings-redesign-spec.md).
// Founder Q1 A, 2026-12-10: the Settings button replaces the current history
// entry with `?tab=<section>&view=list`. It adds no entry. The phone pane
// shows the section only when the committed search and the location being
// loaded name the same section. Reload, a shared link and browser Forward of
// that address show the list with the section highlighted.
//
// Expectations come from DESIGN-phone-back.md (option A), not from the screen.
// The committed oracle is the settings match search after isLoading is false.
// Location search is written earlier and is not the commit.
//
// jsdom does not apply Tailwind's md: breakpoint. The phone contract asserted
// here is the class pair this screen uses: the list wrapper is `block` and
// #settings-content is `hidden` (plus `md:block` on the list branch). Same
// contract as U1-C7. 390 px is the spec scenario's width, not a pixel measurement.
import { afterEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClientProvider } from '@tanstack/react-query'
import { createHashHistory, createRouter, RouterProvider } from '@tanstack/react-router'
import { queryClient } from '@/lib/queryClient'
import { routeTree } from '@/routeTree.gen'
import { clientG1, jsonG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'

/** Spec scenario "On a phone the list comes first": a 390 px wide window. */
const PHONE_WIDTH_PX = 390
/** The signed-in app state `_app` beforeLoad already accepts. */
const SIGNED_IN = { onboarding_complete: true, identity: { mode: 'local', edition: 'core', signed_in: true } }
const originalLocation = window.location.href
const histories: ReturnType<typeof createHashHistory>[] = []
const clients: ReturnType<typeof clientG1>[] = []

afterEach(() => {
  cleanup()
  histories.splice(0).forEach((history) => history.destroy())
  clients.splice(0).forEach((client) => client.clear())
  window.history.replaceState({}, '', originalLocation)
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

function contentEl() {
  const content = document.getElementById('settings-content')
  if (!content) throw new Error('#settings-content is missing')
  return content
}

function listWrap(rowTestId: string) {
  const wrap = screen.getByTestId(rowTestId).closest('nav')?.parentElement
  if (!wrap) throw new Error('settings list wrapper is missing')
  return wrap
}

/** Search of the committed settings match. Location search is set earlier. */
function committedSettingsSearch(router: {
  state: { matches: ReadonlyArray<{ routeId: string; search: unknown }> }
}): { tab?: string; provider?: string; model?: string; focus?: string; view?: 'list' } {
  const match = router.state.matches.find((item) => item.routeId === '/_app/settings')
  const search = match?.search
  if (search === null || typeof search !== 'object') return {}
  const tab = Reflect.get(search, 'tab')
  const provider = Reflect.get(search, 'provider')
  const model = Reflect.get(search, 'model')
  const focus = Reflect.get(search, 'focus')
  const view = Reflect.get(search, 'view')
  return {
    tab: typeof tab === 'string' ? tab : undefined,
    provider: typeof provider === 'string' ? provider : undefined,
    model: typeof model === 'string' ? model : undefined,
    focus: typeof focus === 'string' ? focus : undefined,
    view: view === 'list' ? 'list' : undefined,
  }
}

/** Holds GET /api/v1/state so a navigation can be observed before it commits. */
function holdState(transport: ReturnType<typeof transportG1>) {
  const waiting: Array<(value: Response) => void> = []
  let hold = false
  transport.on('GET', '/state', () => {
    if (!hold) return jsonG1(SIGNED_IN)
    return new Promise<Response>((resolve) => { waiting.push(resolve) })
  })
  return {
    get pending() { return waiting.length },
    holdOn() {
      hold = true
      // A recent signed-in answer is reused without a request, so nothing would be held.
      void queryClient.invalidateQueries({ queryKey: ['app-state'], refetchType: 'none' })
    },
    async release() {
      hold = false
      const pending = waiting.splice(0)
      await act(async () => {
        for (const resolve of pending) resolve(jsonG1(SIGNED_IN))
      })
    },
  }
}

function historyField(state: unknown, name: string): unknown {
  if (state === null || typeof state !== 'object') return undefined
  return Reflect.get(state, name)
}

async function openPhone(
  path: string,
  prepare?: (transport: ReturnType<typeof transportG1>) => void,
) {
  vi.stubGlobal('WebSocket', class {
    static OPEN = 1
    static CLOSED = 3
    readyState = 0
    onopen = null
    onmessage = null
    onerror = null
    onclose = null
    send() {}
    close() { this.readyState = 3 }
  })
  vi.stubGlobal('Worker', class {
    onmessage = null
    onerror = null
    postMessage() {}
    terminate() {}
  })
  const transport = transportG1()
  prepare?.(transport)
  vi.stubGlobal('innerWidth', PHONE_WIDTH_PX)
  window.history.replaceState({}, '', `/#${path}`)
  const history = createHashHistory()
  histories.push(history)
  const client = clientG1()
  clients.push(client)
  const router = createRouter({ routeTree, history })
  await act(async () => { await router.load() })
  render(<QueryClientProvider client={client}><RouterProvider router={router} /></QueryClientProvider>)
  await screen.findByRole('heading', { name: 'Settings' })
  return { router, history, transport }
}

describe('FR-008 — phone Settings back stays on the list', () => {
  it('Back stays on the list when the same list address is written again, and a tap on that row still opens it', async () => {
    const { router } = await openPhone('/settings?tab=providers')
    expect(await screen.findByRole('heading', { name: 'Providers', level: 2 })).toBeInTheDocument()
    expect(contentEl(), 'premise: a named tab opens the section, not the list').not.toHaveClass('hidden')
    expect(contentEl()).toHaveClass('block')

    await userEvent.click(screen.getByRole('button', { name: 'Settings' }))
    await waitFor(() => expect(committedSettingsSearch(router).view, 'Back commits the list address').toBe('list'))
    expect(router.state.isLoading).toBe(false)
    expect(contentEl(), 'FR-008: Settings back shows the list').toHaveClass('hidden')
    expect(listWrap('settings-nav-providers'), 'FR-008: the list is shown').toHaveClass('block')
    expect(listWrap('settings-nav-providers')).not.toHaveClass('hidden')

    await act(async () => {
      await router.navigate({ to: '/settings', search: { tab: 'providers', view: 'list' }, replace: true })
    })
    expect(router.state.isLoading).toBe(false)
    expect(contentEl(), 'FR-008: writing the same list address again must not undo Back').toHaveClass('hidden')
    expect(listWrap('settings-nav-providers')).toHaveClass('block')
    expect(listWrap('settings-nav-providers')).not.toHaveClass('hidden')

    await userEvent.click(screen.getByTestId('settings-nav-providers'))
    await waitFor(() => {
      const search = committedSettingsSearch(router)
      expect(search.tab, 'the row tap must commit Providers').toBe('providers')
      expect(search.view, 'the row tap is a section address, not the list').toBeUndefined()
    })
    expect(router.state.isLoading).toBe(false)
    expect(contentEl(), 'FR-008: tapping the current section row opens that section').not.toHaveClass('hidden')
    expect(contentEl()).toHaveClass('block')
    expect(listWrap('settings-nav-providers'), 'FR-008: the list hides once the section is open').toHaveClass('hidden')
  })

  it('a different model after Back opens the section pane', async () => {
    const { router } = await openPhone('/settings?provider=openrouter&model=g1-model-a')
    expect(await screen.findByRole('heading', { name: 'Limits', level: 2 })).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Discard' }))
    expect(await screen.findByTestId('context-overrides-empty')).toHaveTextContent(/^No overrides\./)
    await userEvent.click(screen.getByRole('button', { name: 'Settings' }))
    await waitFor(() => expect(committedSettingsSearch(router).view).toBe('list'))
    expect(contentEl(), 'premise: Back showed the list').toHaveClass('hidden')
    await act(async () => { router.history.push('/settings?provider=openrouter&model=g1-model-b') })
    await waitFor(() => expect(committedSettingsSearch(router).model, 'the different model must commit').toBe('g1-model-b'))
    expect(router.state.isLoading).toBe(false)
    expect(contentEl(), 'a different model is a new address and opens the section').not.toHaveClass('hidden')
    expect(contentEl()).toHaveClass('block')
    expect(listWrap('settings-nav-limits')).toHaveClass('hidden')
  })

  it('Back from Limits highlights and focuses the Limits row, not Providers', async () => {
    await openPhone('/settings?tab=limits')
    expect(await screen.findByRole('heading', { name: 'Limits', level: 2 })).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Settings' }))
    const limits = screen.getByTestId('settings-nav-limits')
    expect(limits, 'FR-002: the address still names Limits, so that row stays current').toHaveAttribute('aria-current', 'page')
    expect(screen.getByTestId('settings-nav-providers')).not.toHaveAttribute('aria-current')
    expect(contentEl(), 'FR-008: Back from Limits shows the list').toHaveClass('hidden')
    expect(listWrap('settings-nav-limits')).toHaveClass('block')
    await waitFor(() => expect(limits, 'Back moves focus to the Limits row').toHaveFocus())
  })

  it('T1: Back shows the list while its load is held, then commits the list address', async () => {
    // G-04: the section is open, then Settings is pressed while the next
    // app-state read is still in flight. The list must be visible during
    // that hold. The late commit is the list address, not a reopened section.
    const gate = { current: undefined as ReturnType<typeof holdState> | undefined }
    const { router } = await openPhone('/settings', (transport) => {
      gate.current = holdState(transport)
    })
    const held = gate.current
    if (!held) throw new Error('state hold was not installed')
    await screen.findByTestId('provider-row-openrouter')
    expect(contentEl(), 'FR-008: with no tab, the phone list shows first').toHaveClass('hidden')

    await userEvent.click(screen.getByTestId('settings-nav-providers'))
    await waitFor(() => expect(committedSettingsSearch(router).tab).toBe('providers'))
    expect(router.state.isLoading).toBe(false)
    expect(contentEl(), 'premise: Providers has committed, so the section is open').not.toHaveClass('hidden')

    held.holdOn()
    await userEvent.click(screen.getByRole('button', { name: 'Settings' }))
    expect(held.pending, 'Back must leave the layout load in flight').toBeGreaterThan(0)
    expect(contentEl(), 'T1: the list is visible while Back is held').toHaveClass('hidden')
    expect(listWrap('settings-nav-providers'), 'T1: the list wrapper is shown while Back is held').toHaveClass('block')

    await held.release()
    await waitFor(() => {
      const search = committedSettingsSearch(router)
      expect(search.tab, 'T1: the committed address keeps Providers').toBe('providers')
      expect(search.view, 'T1: the committed address is the list').toBe('list')
    })
    expect(router.state.isLoading).toBe(false)
    expect(contentEl(), 'T1: the list stays after Back commits').toHaveClass('hidden')
    expect(listWrap('settings-nav-providers')).toHaveClass('block')
    expect(screen.getByTestId('settings-nav-providers'), 'T1: Providers stays the current row').toHaveAttribute('aria-current', 'page')
    await waitFor(() => expect(screen.getByTestId('settings-nav-providers'), 'T1: focus lands on the Providers row').toHaveFocus())
  })
})

describe('FR-008 — browser history addresses and repeated prefills', () => {
  it('T3: browser Forward after phone Back returns to the list with that section highlighted', async () => {
    const { router } = await openPhone('/settings')
    await screen.findByTestId('provider-row-openrouter')
    expect(contentEl(), 'premise: the phone list shows first').toHaveClass('hidden')

    await userEvent.click(screen.getByTestId('settings-nav-limits'))
    await waitFor(() => expect(committedSettingsSearch(router).tab).toBe('limits'))
    expect(router.state.isLoading).toBe(false)
    expect(contentEl(), 'premise: the settled Limits navigation opened the section').not.toHaveClass('hidden')

    await userEvent.click(screen.getByRole('button', { name: 'Settings' }))
    await waitFor(() => expect(committedSettingsSearch(router).view, 'phone Back commits view=list').toBe('list'))
    expect(router.state.isLoading).toBe(false)
    expect(contentEl(), 'FR-008: Settings back shows the list').toHaveClass('hidden')

    await act(async () => { router.history.back() })
    await waitFor(() => expect(committedSettingsSearch(router).tab, 'T2: browser Back returns to the address with no section').toBeUndefined())
    expect(router.state.isLoading).toBe(false)
    expect(contentEl(), 'T2: browser Back to the bare address stays on the list').toHaveClass('hidden')
    expect(screen.getByTestId('settings-nav-providers'), 'T2: Providers is current on the bare address').toHaveAttribute('aria-current', 'page')

    await act(async () => { router.history.forward() })
    await waitFor(() => {
      const search = committedSettingsSearch(router)
      expect(search.tab, 'T3: browser Forward commits the list address').toBe('limits')
      expect(search.view, 'T3: browser Forward keeps view=list').toBe('list')
    })
    expect(router.state.isLoading).toBe(false)
    expect(contentEl(), 'T3: browser Forward shows the list, not the section').toHaveClass('hidden')
    expect(listWrap('settings-nav-limits'), 'T3: the list stays shown').toHaveClass('block')
    expect(screen.getByTestId('settings-nav-limits'), 'T3: Limits stays the highlighted row').toHaveAttribute('aria-current', 'page')
  })

  it('a repeated Limits prefill after Discard and Settings back opens the new unsaved row', async () => {
    const { router, transport } = await openPhone('/settings?provider=openrouter&model=acme%2Fm1')
    expect(await screen.findByRole('heading', { name: 'Limits', level: 2 })).toBeInTheDocument()
    expect(contentEl(), 'premise: the prefill navigation opened Limits').not.toHaveClass('hidden')
    expect(screen.getByRole('textbox', { name: 'Override 1 provider' })).toHaveValue('openrouter')
    expect(screen.getByRole('textbox', { name: 'Override 1 model' })).toHaveValue('acme/m1')
    expect(screen.getByRole('button', { name: /Model overrides/ })).toHaveAttribute('aria-expanded', 'true')
    expect(screen.getByText('1 unsaved change')).toBeInTheDocument()

    await userEvent.click(screen.getByRole('button', { name: 'Discard' }))
    expect(await screen.findByTestId('context-overrides-empty')).toHaveTextContent(/^No overrides\./)
    await userEvent.click(screen.getByRole('button', { name: 'Settings' }))
    expect(contentEl(), 'FR-008: Settings back shows the list').toHaveClass('hidden')
    await waitFor(() => expect(committedSettingsSearch(router).view, 'the list address must commit before the next prefill').toBe('list'))
    expect(router.state.isLoading).toBe(false)

    await act(async () => { router.history.push('/settings?provider=openrouter&model=acme%2Fm1') })
    await waitFor(() => {
      const search = committedSettingsSearch(router)
      expect(search.provider, 'the repeated prefill must commit').toBe('openrouter')
      expect(search.model).toBe('acme/m1')
    })
    expect(router.state.isLoading).toBe(false)
    expect(contentEl(), 'a new prefill navigation must open Limits, not leave the row behind the list').not.toHaveClass('hidden')
    expect(contentEl()).toHaveClass('block')
    expect(listWrap('settings-nav-limits')).toHaveClass('hidden')
    expect(screen.getByRole('heading', { name: 'Limits', level: 2 })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Model overrides/ })).toHaveAttribute('aria-expanded', 'true')
    expect(screen.getByRole('textbox', { name: 'Override 1 provider' })).toHaveValue('openrouter')
    expect(screen.getByRole('textbox', { name: 'Override 1 model' })).toHaveValue('acme/m1')
    expect(screen.getByText('1 unsaved change')).toBeInTheDocument()
    expect(transport.writes()).toEqual([])

    await userEvent.click(screen.getByRole('button', { name: 'Discard' }))
    expect(await screen.findByTestId('context-overrides-empty')).toHaveTextContent(/^No overrides\./)
    await userEvent.click(screen.getByRole('button', { name: 'Settings' }))
    await waitFor(() => expect(committedSettingsSearch(router).view, 'T4: Back returns to the list address').toBe('list'))
    expect(contentEl()).toHaveClass('hidden')
    await act(async () => {
      await router.navigate({
        to: '/settings',
        search: { provider: 'openrouter', model: 'acme/m1' },
        replace: true,
      })
    })
    await waitFor(() => expect(committedSettingsSearch(router).model, 'T4: a replace from the list address commits the prefill').toBe('acme/m1'))
    expect(router.state.isLoading).toBe(false)
    expect(contentEl(), 'T4: replace from the list address opens Limits').not.toHaveClass('hidden')
    expect(screen.getByRole('textbox', { name: 'Override 1 provider' })).toHaveValue('openrouter')
    expect(screen.getByRole('textbox', { name: 'Override 1 model' })).toHaveValue('acme/m1')
    expect(screen.getByText('1 unsaved change')).toBeInTheDocument()
    expect(transport.writes(), 'T4: neither prefill writes').toEqual([])
  })
})

describe('FR-008 — God Mode focus, Library, and discarded prefills', () => {
  it('a God Mode focus cleanup after Back stays on the list', async () => {
    const waiting: Array<(value: Response) => void> = []
    let hold = true
    const { router } = await openPhone('/settings?tab=protection&focus=god-mode', (transport) => {
      transport.on('GET', '/gateway/god-mode', () => {
        if (!hold) return jsonG1({ enabled: false, persisted: false, available: true, supported: true })
        return new Promise<Response>((resolve) => { waiting.push(resolve) })
      })
    })
    expect(await screen.findByRole('heading', { name: 'Protection', level: 2 })).toBeInTheDocument()
    expect(contentEl(), 'premise: the focus address opened Protection').not.toHaveClass('hidden')
    expect(waiting.length, 'the focus cleanup must still be waiting on the God Mode read').toBeGreaterThan(0)
    expect(committedSettingsSearch(router).focus, 'premise: focus is still in the address').toBe('god-mode')
    const lengthBeforeBack = window.history.length

    await userEvent.click(screen.getByRole('button', { name: 'Settings' }))
    expect(contentEl(), 'FR-008: Settings back shows the list').toHaveClass('hidden')

    hold = false
    await act(async () => {
      for (const resolve of waiting.splice(0)) resolve(jsonG1({ enabled: false, persisted: false, available: true, supported: true }))
    })
    await waitFor(() => expect(committedSettingsSearch(router).focus, 'the one-shot focus cleanup must commit').toBeUndefined())
    expect(committedSettingsSearch(router).tab).toBe('protection')
    expect(committedSettingsSearch(router).view, 'T5: Back commits the list address').toBe('list')
    expect(router.state.isLoading).toBe(false)
    expect(window.history.length, 'T5: Back adds no history entry').toBe(lengthBeforeBack)
    expect(contentEl(), 'replacing the focus parameter must not reopen the dismissed section').toHaveClass('hidden')
    expect(listWrap('settings-nav-protection'), 'the list stays shown').toHaveClass('block')
  })

  it('opening and closing Library after Back stays on the list', async () => {
    const { router } = await openPhone('/settings')
    await screen.findByTestId('provider-row-openrouter')
    await userEvent.click(screen.getByTestId('settings-nav-providers'))
    await waitFor(() => expect(committedSettingsSearch(router).tab).toBe('providers'))
    expect(router.state.isLoading).toBe(false)
    await userEvent.click(screen.getByRole('button', { name: 'Settings' }))
    expect(contentEl(), 'premise: Settings back showed the list').toHaveClass('hidden')
    const address = window.location.href

    await act(async () => { window.history.pushState({ sidePanel: 'library' }, '') })
    await waitFor(() => expect(historyField(router.history.location.state, 'sidePanel'), 'the Library entry must settle').toBe('library'))
    expect(contentEl(), 'opening Library must not reopen the dismissed section').toHaveClass('hidden')
    expect(window.location.href, 'the Library entry does not change the Settings address').toBe(address)

    await act(async () => { window.history.back() })
    await waitFor(() => expect(typeof historyField(router.history.location.state, '__TSR_key'), 'closing Library restores the Settings entry').toBe('string'))
    expect(router.state.isLoading).toBe(false)
    expect(contentEl(), 'closing Library must not reopen the dismissed section').toHaveClass('hidden')
    expect(listWrap('settings-nav-providers')).toHaveClass('block')
    expect(window.location.href).toBe(address)
    expect(screen.getByTestId('settings-nav-providers')).toHaveAttribute('aria-current', 'page')
  })

  it('a discarded overlong tab still opens a valid Limits prefill', async () => {
    const longTab = 'p'.repeat(65)
    const { router, transport } = await openPhone('/settings')
    await screen.findByTestId('provider-row-openrouter')
    expect(contentEl(), 'premise: the phone list shows first').toHaveClass('hidden')

    await act(async () => {
      router.history.push(`/settings?tab=${longTab}&provider=openrouter&model=acme%2Fm1`)
    })
    await waitFor(() => {
      const search = committedSettingsSearch(router)
      expect(search.provider, 'the valid prefill must commit').toBe('openrouter')
      expect(search.model).toBe('acme/m1')
      expect(search.tab, 'the route drops a tab longer than 64 characters').toBeUndefined()
    })
    expect(router.state.isLoading).toBe(false)
    expect(contentEl(), 'a valid Limits prefill must open even when the tab is discarded').not.toHaveClass('hidden')
    expect(contentEl()).toHaveClass('block')
    expect(listWrap('settings-nav-limits')).toHaveClass('hidden')
    expect(screen.getByRole('heading', { name: 'Limits', level: 2 })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Model overrides/ })).toHaveAttribute('aria-expanded', 'true')
    expect(screen.getByRole('textbox', { name: 'Override 1 provider' })).toHaveValue('openrouter')
    expect(screen.getByRole('textbox', { name: 'Override 1 model' })).toHaveValue('acme/m1')
    expect(screen.getByText('1 unsaved change')).toBeInTheDocument()
    expect(transport.writes()).toEqual([])

    await userEvent.click(screen.getByRole('button', { name: 'Discard' }))
    expect(await screen.findByTestId('context-overrides-empty')).toHaveTextContent(/^No overrides\./)
    await userEvent.click(screen.getByRole('button', { name: 'Settings' }))
    await waitFor(() => {
      const search = committedSettingsSearch(router)
      expect(search.tab, 'T8: Back writes the resolved Limits id').toBe('limits')
      expect(search.view, 'T8: Back writes the list address').toBe('list')
      expect(search.provider, 'T8: Back drops the one-shot prefill').toBeUndefined()
    })
    expect(router.state.isLoading).toBe(false)
    expect(contentEl(), 'T8: Back from the overlong-tab prefill shows the list').toHaveClass('hidden')
    expect(screen.getByTestId('settings-nav-limits')).toHaveAttribute('aria-current', 'page')
  })
})

describe('FR-008 — held loads and Library bookkeeping (T1b, T1c, T6, T7)', () => {
  it('T1b: browser Back before a held section load commits leaves the list with no tab', async () => {
    const gate = { current: undefined as ReturnType<typeof holdState> | undefined }
    const { router } = await openPhone('/settings', (transport) => {
      gate.current = holdState(transport)
    })
    const held = gate.current
    if (!held) throw new Error('state hold was not installed')
    await screen.findByTestId('provider-row-openrouter')
    held.holdOn()
    await userEvent.click(screen.getByTestId('settings-nav-gateway'))
    expect(held.pending, 'Gateway must leave the layout load in flight').toBeGreaterThan(0)
    expect(committedSettingsSearch(router).tab, 'Gateway must not be committed while held').toBeUndefined()
    await act(async () => { router.history.back() })
    await held.release()
    await waitFor(() => expect(router.state.isLoading).toBe(false))
    expect(committedSettingsSearch(router).tab, 'T1b: the committed address has no tab').toBeUndefined()
    expect(contentEl(), 'T1b: the list stays').toHaveClass('hidden')
    expect(screen.queryByRole('heading', { name: 'Gateway', level: 2 }), 'T1b: Gateway never commits').not.toBeInTheDocument()
  })

  it('T1c: a different section tapped during Back stays on the list until that section commits', async () => {
    const gate = { current: undefined as ReturnType<typeof holdState> | undefined }
    const { router } = await openPhone('/settings?tab=providers', (transport) => {
      gate.current = holdState(transport)
    })
    const held = gate.current
    if (!held) throw new Error('state hold was not installed')
    expect(await screen.findByRole('heading', { name: 'Providers', level: 2 })).toBeInTheDocument()
    expect(contentEl(), 'premise: Providers is open').not.toHaveClass('hidden')
    held.holdOn()
    await userEvent.click(screen.getByRole('button', { name: 'Settings' }))
    expect(held.pending).toBeGreaterThan(0)
    expect(contentEl(), 'T1c: Back shows the list while held').toHaveClass('hidden')
    await userEvent.click(screen.getByTestId('settings-nav-limits'))
    expect(contentEl(), 'T1c: Providers does not reappear while Limits is still loading').toHaveClass('hidden')
    expect(screen.queryByRole('heading', { name: 'Limits', level: 2 }), 'T1c: Limits is not shown before it commits').not.toBeInTheDocument()
    await held.release()
    await waitFor(() => {
      const search = committedSettingsSearch(router)
      expect(search.tab, 'T1c: Limits commits').toBe('limits')
      expect(search.view, 'T1c: the section address has no view=list').toBeUndefined()
    })
    expect(router.state.isLoading).toBe(false)
    expect(contentEl(), 'T1c: Limits is shown after it commits').not.toHaveClass('hidden')
    expect(screen.getByRole('heading', { name: 'Limits', level: 2 })).toBeInTheDocument()
  })

  it('T6: Library bookkeeping does not reopen the list, and a later Back stays on the list', async () => {
    const gate = { current: undefined as ReturnType<typeof holdState> | undefined }
    const { router } = await openPhone('/settings?tab=providers', (transport) => {
      gate.current = holdState(transport)
    })
    const held = gate.current
    if (!held) throw new Error('state hold was not installed')
    expect(await screen.findByRole('heading', { name: 'Providers', level: 2 })).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Settings' }))
    await waitFor(() => expect(committedSettingsSearch(router).view).toBe('list'))
    expect(contentEl(), 'premise: Back showed the list').toHaveClass('hidden')

    await act(async () => { window.history.pushState({ sidePanel: 'library' }, '') })
    await waitFor(() => expect(historyField(router.history.location.state, 'sidePanel')).toBe('library'))
    expect(contentEl(), 'T6: opening Library stays on the list').toHaveClass('hidden')
    await act(async () => { window.history.back() })
    await waitFor(() => expect(typeof historyField(router.history.location.state, '__TSR_key')).toBe('string'))
    expect(contentEl(), 'T6: closing Library stays on the list').toHaveClass('hidden')
    await act(async () => { window.history.forward() })
    await waitFor(() => expect(historyField(router.history.location.state, 'sidePanel')).toBe('library'))
    expect(contentEl(), 'T6: Forward to the keyless entry stays on the list').toHaveClass('hidden')

    await userEvent.click(screen.getByTestId('settings-nav-providers'))
    await waitFor(() => expect(committedSettingsSearch(router).view).toBeUndefined())
    expect(router.state.isLoading).toBe(false)
    expect(contentEl(), 'T6: a real Providers tap after Library still opens the section').not.toHaveClass('hidden')

    held.holdOn()
    await userEvent.click(screen.getByRole('button', { name: 'Settings' }))
    expect(contentEl(), 'T6: Back stays on the list while its read is held').toHaveClass('hidden')
    await held.release()
    await waitFor(() => expect(committedSettingsSearch(router).view).toBe('list'))
    expect(router.state.isLoading).toBe(false)
    expect(contentEl(), 'T6: the list stays after that Back commits').toHaveClass('hidden')
  })

  it('T7: a typed hash with no router index opens Limits, and view=list then shows the list', async () => {
    const { router } = await openPhone('/settings?tab=providers&view=list')
    await screen.findByTestId('provider-row-openrouter')
    expect(contentEl(), 'premise: the list address shows the list').toHaveClass('hidden')

    await act(async () => {
      window.location.hash = '#/settings?tab=limits&provider=openrouter&model=acme%2Fm1'
    })
    await waitFor(() => expect(committedSettingsSearch(router).model, 'T7: the typed prefill commits').toBe('acme/m1'))
    expect(historyField(window.history.state, '__TSR_index'), 'T7: a typed hash entry has no router index').toBeUndefined()
    expect(router.state.isLoading).toBe(false)
    expect(contentEl(), 'T7: the typed prefill opens Limits').not.toHaveClass('hidden')
    expect(await screen.findByRole('textbox', { name: 'Override 1 model' })).toHaveValue('acme/m1')
    await userEvent.click(screen.getByRole('button', { name: 'Discard' }))
    expect(await screen.findByTestId('context-overrides-empty')).toHaveTextContent(/^No overrides\./)

    await act(async () => {
      window.location.hash = '#/settings?tab=limits&provider=openrouter&model=acme%2Fm1&view=list'
    })
    await waitFor(() => expect(committedSettingsSearch(router).view, 'T7: the typed list address commits').toBe('list'))
    expect(router.state.isLoading).toBe(false)
    expect(contentEl(), 'T7: view=list shows the list').toHaveClass('hidden')
  })
})

describe('FR-008 — address shapes and leaving Settings (T9–T12)', () => {
  it.each([
    ['/settings?tab=limits&view=list', 'list', 'limits'],
    ['/settings?tab=limits', 'section', 'limits'],
    ['/settings?view=list', 'list', 'providers'],
    ['/settings?tab=limits&view=bogus', 'section', 'limits'],
  ] as const)('T9: %s shows the %s', async (path, pane, current) => {
    await openPhone(path)
    const heading = current === 'limits' ? 'Limits' : 'Providers'
    if (pane === 'section') {
      expect(await screen.findByRole('heading', { name: heading, level: 2 })).toBeInTheDocument()
      expect(contentEl(), 'T9: a section address opens the section').not.toHaveClass('hidden')
      expect(contentEl()).toHaveClass('block')
    } else {
      await screen.findByTestId(`settings-nav-${current}`)
      expect(contentEl(), 'T9: a list address shows the list').toHaveClass('hidden')
      expect(contentEl(), 'T9: the list branch keeps the desktop column').toHaveClass('md:block')
      expect(screen.getByTestId(`settings-nav-${current}`), 'T9: the named section stays current').toHaveAttribute('aria-current', 'page')
    }
  })

  it('T10: Stay keeps the section, and Leave drops the prefill without a hidden row', async () => {
    const { router } = await openPhone('/settings?provider=openrouter&model=acme%2Fm1')
    expect(await screen.findByRole('heading', { name: 'Limits', level: 2 })).toBeInTheDocument()
    expect(screen.getByText('1 unsaved change')).toBeInTheDocument()
    const href = window.location.href
    const length = window.history.length

    await userEvent.click(screen.getByRole('button', { name: 'Settings' }))
    expect(await screen.findByRole('button', { name: 'Stay' })).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Stay' }))
    expect(window.location.href, 'T10 Stay: the address is unchanged').toBe(href)
    expect(window.history.length, 'T10 Stay: history length is unchanged').toBe(length)
    expect(contentEl(), 'T10 Stay: the section stays open').not.toHaveClass('hidden')
    await waitFor(() => expect(screen.getByRole('button', { name: 'Settings' }), 'T10 Stay: focus returns to Settings').toHaveFocus())

    await userEvent.click(screen.getByRole('button', { name: 'Settings' }))
    await userEvent.click(await screen.findByRole('button', { name: 'Leave' }))
    await waitFor(() => {
      const search = committedSettingsSearch(router)
      expect(search.view, 'T10 Leave: the list address commits').toBe('list')
      expect(search.tab).toBe('limits')
      expect(search.provider, 'T10 Leave: the prefill is dropped').toBeUndefined()
    })
    expect(router.state.isLoading).toBe(false)
    expect(window.history.length, 'T10 Leave: Back adds no history entry').toBe(length)
    expect(contentEl(), 'T10 Leave: the list is shown').toHaveClass('hidden')
    expect(screen.queryByRole('alertdialog'), 'T10 Leave: only the one leave question, and it is gone').not.toBeInTheDocument()
    expect(screen.queryByRole('textbox', { name: 'Override 1 provider', hidden: true }), 'T10: no hidden prefilled row').not.toBeInTheDocument()
    expect(screen.queryByText('1 unsaved change', { exact: false })).not.toBeInTheDocument()
  })

  it('T11: the skip link shows the section without changing the address, and Back then shows the list', async () => {
    await openPhone('/settings?tab=limits&view=list')
    await screen.findByTestId('settings-nav-limits')
    expect(contentEl(), 'premise: the list address hides the section').toHaveClass('hidden')
    const href = window.location.href
    const length = window.history.length
    // jsdom does not apply Tailwind, so the `hidden` class is not display:none.
    // The skip link decides from the computed style, which is display:none in a
    // browser. Report that for this element only.
    const computed = window.getComputedStyle.bind(window)
    vi.spyOn(window, 'getComputedStyle').mockImplementation((element: Element) => {
      const style = computed(element)
      if (element.id === 'settings-content' && element.classList.contains('hidden')) {
        return new Proxy(style, {
          get(target, prop, receiver) {
            if (prop === 'display') return 'none'
            const value: unknown = Reflect.get(target, prop, receiver)
            return typeof value === 'function' ? (value as (...args: unknown[]) => unknown).bind(target) : value
          },
        })
      }
      return style
    })
    await userEvent.click(screen.getByRole('link', { name: 'Skip to settings content' }))
    expect(window.location.href, 'FR-068: the skip link does not change the address').toBe(href)
    expect(window.history.length).toBe(length)
    expect(contentEl(), 'FR-068: the section is shown').not.toHaveClass('hidden')
    expect(contentEl(), 'FR-068: focus is in the content').toHaveFocus()

    await userEvent.click(screen.getByRole('button', { name: 'Settings' }))
    await waitFor(() => expect(contentEl(), 'T11: Back from the skip-opened list address shows the list').toHaveClass('hidden'))
    expect(window.location.href, 'T11: the address is still the list address').toBe(href)
    expect(window.history.length).toBe(length)
  })

  it('T12: leaving Settings does not flash the list while the next page is still loading', async () => {
    const gate = { current: undefined as ReturnType<typeof holdState> | undefined }
    await openPhone('/settings?tab=limits', (transport) => {
      gate.current = holdState(transport)
    })
    const held = gate.current
    if (!held) throw new Error('state hold was not installed')
    expect(await screen.findByRole('heading', { name: 'Limits', level: 2 })).toBeInTheDocument()
    expect(contentEl()).not.toHaveClass('hidden')
    held.holdOn()
    await userEvent.click(screen.getByRole('button', { name: 'Show sidebar' }))
    const skills = await screen.findByRole('link', { name: 'Skills & Tools' })
    await userEvent.click(skills)
    expect(contentEl(), 'T12: the section stays visible while the next page loads').not.toHaveClass('hidden')
    expect(document.getElementById('settings-content'), 'T12: Settings is still mounted').not.toBeNull()
  })
})

describe('FR-008 — desktop column, history entries, and FR-004 prefill restores', () => {
  it('T13: the list address keeps the desktop content column class', async () => {
    await openPhone('/settings?tab=limits&view=list')
    await screen.findByTestId('settings-nav-limits')
    expect(contentEl(), 'T13: the content column keeps md:block').toHaveClass('md:block')
    expect(contentEl()).toHaveClass('hidden')
    expect(screen.getByRole('heading', { name: 'Limits', level: 2, hidden: true })).toBeInTheDocument()
  })

  it('T14: Back adds no history entry', async () => {
    const { router } = await openPhone('/settings?tab=gateway')
    expect(await screen.findByRole('heading', { name: 'Gateway', level: 2 })).toBeInTheDocument()
    const length = window.history.length
    const index = historyField(window.history.state, '__TSR_index')
    await userEvent.click(screen.getByRole('button', { name: 'Settings' }))
    await waitFor(() => {
      const search = committedSettingsSearch(router)
      expect(search.tab).toBe('gateway')
      expect(search.view).toBe('list')
    })
    expect(router.state.isLoading).toBe(false)
    expect(window.history.length, 'T14: history.length is unchanged').toBe(length)
    expect(historyField(window.history.state, '__TSR_index'), 'T14: the router index is unchanged').toBe(index)
  })

  it('FR-004: browser Back to an earlier prefill after a committed plain Limits visit adds that row again', async () => {
    // Desktop sequence (CR-04 / SFH-5): the section list and browser Back, not
    // the phone Settings button. 1280 px is the desktop check width. jsdom does
    // not apply the md: breakpoint, so the open section is asserted by class,
    // not by a pixel layout. FR-004: exactly one new unsaved row, nothing stored.
    const { router, transport } = await openPhone('/settings?provider=openrouter&model=acme%2Fm1')
    vi.stubGlobal('innerWidth', 1280)
    expect(await screen.findByRole('heading', { name: 'Limits', level: 2 })).toBeInTheDocument()
    expect(screen.getByRole('textbox', { name: 'Override 1 provider' })).toHaveValue('openrouter')
    expect(screen.getByRole('textbox', { name: 'Override 1 model' })).toHaveValue('acme/m1')

    await userEvent.click(screen.getByRole('button', { name: 'Discard' }))
    expect(await screen.findByTestId('context-overrides-empty')).toHaveTextContent(/^No overrides\./)

    await userEvent.click(screen.getByTestId('settings-nav-limits'))
    await waitFor(() => {
      const search = committedSettingsSearch(router)
      expect(search.tab, 'the plain Limits visit must commit').toBe('limits')
      expect(search.provider, 'the plain Limits visit has no provider').toBeUndefined()
      expect(search.model, 'the plain Limits visit has no model').toBeUndefined()
    })
    expect(router.state.isLoading).toBe(false)
    expect(screen.queryByRole('alertdialog'), 'Discard must leave no question blocking the Limits link').not.toBeInTheDocument()
    expect(screen.queryAllByRole('textbox', { name: /Override \d+ provider/ }), 'the plain visit shows no override row').toHaveLength(0)

    await act(async () => { router.history.back() })
    await waitFor(() => {
      const search = committedSettingsSearch(router)
      expect(search.provider, 'browser Back must commit the earlier provider').toBe('openrouter')
      expect(search.model, 'browser Back must commit the earlier model').toBe('acme/m1')
    })
    expect(router.state.isLoading).toBe(false)
    expect(contentEl(), 'FR-004: the section stays open for the restored prefill').not.toHaveClass('hidden')
    expect(contentEl(), 'FR-004: the open section is the visible content column').toHaveClass('block')
    expect(listWrap('settings-nav-limits'), 'the desktop list column keeps md:block beside the open section').toHaveClass('md:block')
    const rows = screen.queryAllByRole('textbox', { name: /Override \d+ provider/ })
    expect(rows, 'FR-004: browser Back creates exactly one override row').toHaveLength(1)
    expect(rows[0]).toHaveValue('openrouter')
    expect(screen.getByRole('textbox', { name: 'Override 1 model' })).toHaveValue('acme/m1')
    expect(screen.getByRole('button', { name: /Model overrides/ })).toHaveAttribute('aria-expanded', 'true')
    expect(screen.getByText('1 unsaved change')).toBeInTheDocument()
    expect(transport.writes(), 'FR-004: the restored row is not stored').toEqual([])
  })

  it('FR-004: browser Forward to an earlier prefill, while Limits stays mounted, adds that row again', async () => {
    // Limits never changes section, so the form stays mounted. FR-004 still
    // requires exactly one new unsaved row when Forward returns to the prefill.
    const { router, transport } = await openPhone('/settings?tab=limits')
    vi.stubGlobal('innerWidth', 1280)
    expect(await screen.findByRole('heading', { name: 'Limits', level: 2 })).toBeInTheDocument()
    expect(screen.queryAllByRole('textbox', { name: /Override \d+ provider/ })).toHaveLength(0)

    await act(async () => { router.history.push('/settings?provider=openrouter&model=acme%2Fm1') })
    await waitFor(() => {
      const search = committedSettingsSearch(router)
      expect(search.provider, 'the fresh prefill push must commit').toBe('openrouter')
      expect(search.model).toBe('acme/m1')
    })
    expect(router.state.isLoading).toBe(false)
    expect(screen.getAllByRole('textbox', { name: /Override \d+ provider/ }), 'the fresh prefill push creates one row').toHaveLength(1)

    await userEvent.click(screen.getByRole('button', { name: 'Discard' }))
    expect(await screen.findByTestId('context-overrides-empty')).toHaveTextContent(/^No overrides\./)

    await act(async () => { router.history.back() })
    await waitFor(() => {
      const search = committedSettingsSearch(router)
      expect(search.tab, 'browser Back returns to the plain Limits address').toBe('limits')
      expect(search.provider).toBeUndefined()
      expect(search.model).toBeUndefined()
    })
    expect(router.state.isLoading).toBe(false)
    expect(screen.queryAllByRole('textbox', { name: /Override \d+ provider/ }), 'the plain address shows no override row').toHaveLength(0)

    await act(async () => { router.history.forward() })
    await waitFor(() => {
      const search = committedSettingsSearch(router)
      expect(search.provider, 'browser Forward must commit the earlier provider').toBe('openrouter')
      expect(search.model, 'browser Forward must commit the earlier model').toBe('acme/m1')
    })
    expect(router.state.isLoading).toBe(false)
    const rows = screen.queryAllByRole('textbox', { name: /Override \d+ provider/ })
    expect(rows, 'FR-004: browser Forward creates exactly one override row').toHaveLength(1)
    expect(rows[0]).toHaveValue('openrouter')
    expect(screen.getByRole('textbox', { name: 'Override 1 model' })).toHaveValue('acme/m1')
    expect(screen.getByRole('button', { name: /Model overrides/ })).toHaveAttribute('aria-expanded', 'true')
    expect(screen.getByText('1 unsaved change')).toBeInTheDocument()
    expect(transport.writes(), 'FR-004: the forwarded row is not stored').toEqual([])
  })
})
