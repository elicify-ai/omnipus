// Phone Back stays on the list (FR-008; settings-redesign-spec.md,
// "On a phone the list comes first"). Below 768 px the Settings button
// returns to the section list and leaves that section in the address
// (FR-002). A new object for the same navigation is not a new request.
// A different model is a different address, so the section opens.
// A later navigation is a new request even when it names the same section:
// browser Forward opens it again, and a new history entry with the same
// provider and model after Discard opens Limits again (SettingsRoute gives
// each navigation its own prefill; FR-004). The tab can also commit after
// Back, while the layout's load is still in flight (G-04). That same
// navigation must not reopen the section. The test waits until the settings
// match search names the tab. The router's location search is written
// earlier, at the start of the load, and is not the commit.
//
// jsdom does not apply Tailwind's md: breakpoint. The phone contract asserted
// here is the class pair this screen uses for that breakpoint: the list
// wrapper is `block` and #settings-content is `hidden`. Same contract as
// U1-C7. 390 px is the spec scenario's width, not a pixel measurement.
import { useState } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClientProvider } from '@tanstack/react-query'
import { createHashHistory, createRouter, RouterProvider } from '@tanstack/react-router'
import { routeTree } from '@/routeTree.gen'
import { SettingsScreen } from '@/components/screens/SettingsScreen'
import { clientG1, jsonG1, renderG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'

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

function mountPhone(props: {
  section: 'providers' | 'limits'
  requestedTab: string
  prefill?: { provider: string; model: string }
}) {
  const api: { setPrefill: (next: { provider: string; model: string }) => void } = {
    setPrefill: () => {
      throw new Error('phone host is not mounted')
    },
  }
  function PhoneHost() {
    const [prefill, setPrefill] = useState(props.prefill)
    api.setPrefill = (next) => setPrefill(next)
    return (
      <SettingsScreen
        section={props.section}
        requestedTab={props.requestedTab}
        prefillOverride={prefill}
      />
    )
  }
  transportG1()
  vi.stubGlobal('innerWidth', PHONE_WIDTH_PX)
  renderG1(<PhoneHost />)
  return api
}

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
}): { tab?: string; provider?: string; model?: string; focus?: string } {
  const match = router.state.matches.find((item) => item.routeId === '/_app/settings')
  const search = match?.search
  if (search === null || typeof search !== 'object') return {}
  const tab = Reflect.get(search, 'tab')
  const provider = Reflect.get(search, 'provider')
  const model = Reflect.get(search, 'model')
  const focus = Reflect.get(search, 'focus')
  return {
    tab: typeof tab === 'string' ? tab : undefined,
    provider: typeof provider === 'string' ? provider : undefined,
    model: typeof model === 'string' ? model : undefined,
    focus: typeof focus === 'string' ? focus : undefined,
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
  it('Back stays on the list when the same provider and model arrive as a new object, and a tap on that row still opens it', async () => {
    const api = mountPhone({
      section: 'providers',
      requestedTab: 'providers',
      prefill: { provider: 'openrouter', model: 'g1-model-a' },
    })
    await screen.findByTestId('provider-row-openrouter')
    expect(contentEl(), 'premise: a named tab opens the section, not the list').not.toHaveClass('hidden')
    expect(contentEl()).toHaveClass('block')

    await userEvent.click(screen.getByRole('button', { name: 'Settings' }))
    expect(contentEl(), 'FR-008: Settings back shows the list').toHaveClass('hidden')
    expect(listWrap('settings-nav-providers'), 'FR-008: the list is shown').toHaveClass('block')
    expect(listWrap('settings-nav-providers')).not.toHaveClass('hidden')

    act(() => {
      api.setPrefill({ provider: 'openrouter', model: 'g1-model-a' })
    })
    expect(
      contentEl(),
      'FR-008: the same provider and model in a new object must not undo Back',
    ).toHaveClass('hidden')
    expect(listWrap('settings-nav-providers')).toHaveClass('block')
    expect(listWrap('settings-nav-providers')).not.toHaveClass('hidden')

    await userEvent.click(screen.getByTestId('settings-nav-providers'))
    expect(contentEl(), 'FR-008: tapping the current section row opens that section').not.toHaveClass('hidden')
    expect(contentEl()).toHaveClass('block')
    expect(listWrap('settings-nav-providers'), 'FR-008: the list hides once the section is open').toHaveClass('hidden')
  })

  it('a different model after Back opens the section pane', async () => {
    const api = mountPhone({
      section: 'providers',
      requestedTab: 'providers',
      prefill: { provider: 'openrouter', model: 'g1-model-a' },
    })
    await screen.findByTestId('provider-row-openrouter')
    await userEvent.click(screen.getByRole('button', { name: 'Settings' }))
    expect(contentEl(), 'premise: Back showed the list').toHaveClass('hidden')
    act(() => {
      api.setPrefill({ provider: 'openrouter', model: 'g1-model-b' })
    })
    expect(contentEl(), 'a different model is a new address and opens the section').not.toHaveClass('hidden')
    expect(contentEl()).toHaveClass('block')
    expect(listWrap('settings-nav-providers')).toHaveClass('hidden')
  })

  it('Back from Limits highlights and focuses the Limits row, not Providers', async () => {
    mountPhone({ section: 'limits', requestedTab: 'limits' })
    expect(await screen.findByRole('heading', { name: 'Limits', level: 2 })).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Settings' }))
    const limits = screen.getByTestId('settings-nav-limits')
    expect(limits, 'FR-002: the address still names Limits, so that row stays current').toHaveAttribute('aria-current', 'page')
    expect(screen.getByTestId('settings-nav-providers')).not.toHaveAttribute('aria-current')
    expect(contentEl(), 'FR-008: Back from Limits shows the list').toHaveClass('hidden')
    expect(listWrap('settings-nav-limits')).toHaveClass('block')
    await waitFor(() => expect(limits, 'Back moves focus to the Limits row').toHaveFocus())
  })

  it('Back stays on the list when the section tab commits after Back', async () => {
    // G-04 opens /settings with no provider or model, taps Providers, then
    // Settings. The link shows the section at once, while the layout's
    // beforeLoad is still reading app state. The tab is written into the
    // settings match only when that read finishes. Back in that window must
    // keep the list when the tab then lands.
    const waiting: Array<(value: Response) => void> = []
    let hold = false
    const { router } = await openPhone('/settings', (transport) => {
      transport.on('GET', '/state', () => {
        if (!hold) return jsonG1(SIGNED_IN)
        return new Promise<Response>((resolve) => { waiting.push(resolve) })
      })
    })
    await screen.findByTestId('provider-row-openrouter')
    expect(contentEl(), 'FR-008: with no tab, the phone list shows first').toHaveClass('hidden')

    hold = true
    await userEvent.click(screen.getByTestId('settings-nav-providers'))
    expect(waiting.length, 'Providers must leave the layout load in flight').toBeGreaterThan(0)
    expect(committedSettingsSearch(router).tab, 'the tab must not be committed while the load is held').toBeUndefined()
    expect(contentEl(), 'choosing Providers shows the section before the tab commits').not.toHaveClass('hidden')
    await userEvent.click(screen.getByRole('button', { name: 'Settings' }))
    expect(contentEl(), 'FR-008: Settings back shows the list').toHaveClass('hidden')
    expect(committedSettingsSearch(router).tab, 'Back must happen before the tab commits').toBeUndefined()

    hold = false
    await act(async () => {
      for (const resolve of waiting.splice(0)) resolve(jsonG1(SIGNED_IN))
    })
    await waitFor(() => expect(committedSettingsSearch(router).tab, 'the delayed navigation must commit the section').toBe('providers'))
    expect(router.state.isLoading, 'the delayed navigation must finish loading').toBe(false)
    expect(contentEl(), 'FR-008: the tab landing after Back must not reopen the section').toHaveClass('hidden')
    expect(listWrap('settings-nav-providers'), 'FR-008: the list stays shown').toHaveClass('block')
    expect(screen.getByTestId('settings-nav-providers'), 'FR-002: Providers stays the current row').toHaveAttribute('aria-current', 'page')
  })

  it('browser Forward after a settled Settings back opens that section again', async () => {
    const { router } = await openPhone('/settings')
    await screen.findByTestId('provider-row-openrouter')
    expect(contentEl(), 'premise: the phone list shows first').toHaveClass('hidden')

    await userEvent.click(screen.getByTestId('settings-nav-providers'))
    await waitFor(() => expect(committedSettingsSearch(router).tab).toBe('providers'))
    expect(router.state.isLoading, 'premise: Providers has finished loading').toBe(false)
    expect(contentEl(), 'premise: the settled Providers navigation opened the section').not.toHaveClass('hidden')

    await userEvent.click(screen.getByRole('button', { name: 'Settings' }))
    expect(contentEl(), 'FR-008: Settings back shows the list').toHaveClass('hidden')

    await act(async () => { router.history.back() })
    await waitFor(() => expect(committedSettingsSearch(router).tab, 'browser Back returns to the address with no section').toBeUndefined())
    expect(router.state.isLoading).toBe(false)
    expect(contentEl(), 'browser Back to the bare address stays on the list').toHaveClass('hidden')

    await act(async () => { router.history.forward() })
    await waitFor(() => expect(committedSettingsSearch(router).tab, 'browser Forward must commit the section address').toBe('providers'))
    expect(router.state.isLoading).toBe(false)
    expect(contentEl(), 'browser Forward to the section address must open that section').not.toHaveClass('hidden')
    expect(contentEl()).toHaveClass('block')
    expect(listWrap('settings-nav-providers'), 'the list hides once Forward opens the section').toHaveClass('hidden')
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
  })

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

    await userEvent.click(screen.getByRole('button', { name: 'Settings' }))
    expect(contentEl(), 'FR-008: Settings back shows the list').toHaveClass('hidden')

    hold = false
    await act(async () => {
      for (const resolve of waiting.splice(0)) resolve(jsonG1({ enabled: false, persisted: false, available: true, supported: true }))
    })
    await waitFor(() => expect(committedSettingsSearch(router).focus, 'the one-shot focus cleanup must commit').toBeUndefined())
    expect(committedSettingsSearch(router).tab).toBe('protection')
    expect(router.state.isLoading).toBe(false)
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
  })
})
