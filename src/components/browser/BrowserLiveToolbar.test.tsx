import { createRef, useState } from 'react'
import type { ComponentProps } from 'react'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { BrowserLiveToolbar } from './BrowserLiveToolbar'

const INITIAL_URL = 'https://example.com/'
const NEW_URL = 'https://example.org/next'
const STATUS_CHIP = 'browser-live-status-chip'
// The existing wording is preserved; only ownership labels were retired.
const WORKING_LABEL = 'Rivet is browsing…'

type ToolbarState = Pick<
  ComponentProps<typeof BrowserLiveToolbar>, 'connected' | 'visualState' | 'statusState' | 'watchOnly'
>

function renderToolbar(state: Partial<ToolbarState> = {}) {
  const user = userEvent.setup()
  const addressBarRef = createRef<HTMLInputElement>()
  const navigate = vi.fn()
  const changeAddress = vi.fn()
  const submitAddress = vi.fn()

  function Harness() {
    const [url, setUrl] = useState(INITIAL_URL)
    return (
      <BrowserLiveToolbar
        connected
        annotateMode={false}
        urlInput={url}
        onUrlChange={(next) => {
          changeAddress(next)
          setUrl(next)
        }}
        onUrlFocus={() => {}}
        onUrlBlur={() => {}}
        onOmniboxSubmit={(event) => {
          event.preventDefault()
          submitAddress(url)
        }}
        onToolbarNav={navigate}
        addressBarRef={addressBarRef}
        resolvedAgent={undefined}
        agentDisplayName="Rivet"
        visualState="idle"
        statusState="attached"
        watchOnly={false}
        canAnnotate={false}
        onToggleAnnotate={() => {}}
        showMute={false}
        videoMuted={false}
        onToggleMute={() => {}}
        {...state}
      />
    )
  }

  render(<Harness />)
  return { user, navigate, changeAddress, submitAddress }
}

const addressBar = () => screen.getByRole('textbox', { name: 'Address bar' })
const backButton = () => screen.getByRole('button', { name: 'Go back' })
const reloadButton = () => screen.getByRole('button', { name: /^(refresh page|reload(?: page)?)$/i })
const stopLoadingButton = () => screen.getByRole('button', { name: 'Stop loading' })

describe('BrowserLiveToolbar shared browsing', () => {
  it('shows Watch only and blocks Back, Reload, Stop loading and address entry', async () => {
    const { user, navigate, changeAddress, submitAddress } = renderToolbar({ watchOnly: true })
    const address = addressBar()
    expect(screen.getByTestId(STATUS_CHIP)).toBeVisible()
    expect(screen.getByTestId(STATUS_CHIP).textContent).toBe('Watch only')
    for (const control of [backButton(), reloadButton(), stopLoadingButton(), address]) {
      expect(control, control.getAttribute('aria-label') ?? '').toBeDisabled()
      await user.click(control)
    }
    await user.keyboard('x{Enter}')
    expect(address).toHaveValue(INITIAL_URL)
    expect(navigate.mock.calls).toEqual([])
    expect(changeAddress.mock.calls).toEqual([])
    expect(submitAddress.mock.calls).toEqual([])
  })

  it.each(['idle', 'agent-working'] as const)(
    'allows Back, Reload, Stop loading and address submission when %s and not watch-only',
    async (visualState) => {
      const { user, navigate, changeAddress, submitAddress } = renderToolbar({ visualState })
      const address = addressBar()
      const controls = [backButton(), reloadButton(), stopLoadingButton()]
      for (const control of [...controls, address]) {
        expect(control, control.getAttribute('aria-label') ?? '').toBeEnabled()
      }
      for (const control of controls) await user.click(control)
      expect(navigate.mock.calls).toEqual([['navigate_back'], ['reload'], ['stop_loading']])
      await user.clear(address)
      await user.paste(NEW_URL)
      expect(changeAddress.mock.calls).toEqual([[''], [NEW_URL]])
      expect(address).toHaveValue(NEW_URL)
      await user.keyboard('{Enter}')
      expect(submitAddress.mock.calls).toEqual([[NEW_URL]])
    },
  )

  it('keeps the working sign visible while the person clicks Back and focuses the address bar', async () => {
    const { user, navigate } = renderToolbar({ visualState: 'agent-working' })
    expect(screen.getByTestId(STATUS_CHIP)).toBeVisible()
    expect(screen.getByTestId(STATUS_CHIP).textContent).toBe(WORKING_LABEL)
    await user.click(backButton())
    expect(navigate.mock.calls).toEqual([['navigate_back']])
    expect(screen.getByTestId(STATUS_CHIP)).toBeVisible()
    expect(screen.getByTestId(STATUS_CHIP).textContent).toBe(WORKING_LABEL)
    await user.click(addressBar())
    expect(addressBar()).toHaveFocus()
    expect(screen.getByTestId(STATUS_CHIP)).toBeVisible()
    expect(screen.getByTestId(STATUS_CHIP).textContent).toBe(WORKING_LABEL)
  })

  it('renders no status chip when connected and idle but keeps the browser identity', () => {
    renderToolbar()
    expect(screen.queryByTestId(STATUS_CHIP)).not.toBeInTheDocument()
    expect(screen.getByTestId('browser-live-agent-chip')).toBeVisible()
  })

  it.each([
    ['an error', { visualState: 'error', statusState: 'error' }, 'Error'],
    ['a lost connection', { connected: false, statusState: 'disconnected' }, 'Reconnecting…'],
  ] as const)('keeps visible status text for %s', (_scenario, state, label) => {
    renderToolbar(state)
    expect(screen.getByTestId(STATUS_CHIP)).toBeVisible()
    expect(screen.getByTestId(STATUS_CHIP).textContent).toBe(label)
  })
})
