// Phone Back stays on the list (FR-008; settings-redesign-spec.md,
// "On a phone the list comes first"). Below 768 px the Settings back button
// returns to the section list. The route rebuilds the same provider and model
// as a new object on a new history entry (SettingsRoute); that is the same
// address, not a request to open the section again. A different model is a
// different address, so the section pane opens (the route then names Limits,
// FR-004; this test only changes the prefill value).
//
// jsdom does not apply Tailwind's md: breakpoint. The phone contract asserted
// here is the class pair this screen uses for that breakpoint: the list
// wrapper is `block` and #settings-content is `hidden`. Same contract as
// U1-C7. 390 px is the spec scenario's width, not a pixel measurement.
import { useState } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { SettingsScreen } from '@/components/screens/SettingsScreen'
import { renderG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'

/** Spec scenario "On a phone the list comes first": a 390 px wide window. */
const PHONE_WIDTH_PX = 390

afterEach(() => {
  cleanup()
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
})
