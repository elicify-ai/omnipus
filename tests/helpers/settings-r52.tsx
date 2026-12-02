// Settings #1519 round T: real screen/router/Save/modal; process edges only.
import { afterEach, beforeEach, vi } from 'vitest'
import { act, cleanup, fireEvent, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { SettingsScreen } from '@/components/screens/SettingsScreen'
import type { SettingsSectionId } from '@/components/settings/settingsSections'
import { useUiStore } from '@/store/ui'
import { renderG1 } from './settings-gate-g1'

export function installR52() {
  const views: ReturnType<typeof renderG1>[] = []
  let username: string | null
  let csrf: string | undefined
  let toasts: ReturnType<typeof useUiStore.getState>['toasts']
  let scroll: PropertyDescriptor | undefined
  beforeEach(() => {
    username = localStorage.getItem('omnipus_auth_username')
    csrf = document.cookie.split('; ').find(cookie => cookie.startsWith('csrf='))
    toasts = useUiStore.getState().toasts
    scroll = Object.getOwnPropertyDescriptor(Element.prototype, 'scrollIntoView')
  })
  afterEach(async () => {
    cleanup()
    views.splice(0).forEach(view => { view.client.clear(); view.router.history.destroy() })
    useUiStore.setState({ toasts })
    if (vi.isFakeTimers()) await act(async () => { await vi.advanceTimersByTimeAsync(0) })
    vi.useRealTimers()
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
    if (username === null) localStorage.removeItem('omnipus_auth_username')
    else localStorage.setItem('omnipus_auth_username', username)
    document.cookie = csrf ? `${csrf}; Path=/` : 'csrf=; Max-Age=0; Path=/'
    if (scroll) Object.defineProperty(Element.prototype, 'scrollIntoView', scroll)
    else Reflect.deleteProperty(Element.prototype, 'scrollIntoView')
  })
  return (section: SettingsSectionId) => {
    const view = renderG1(<SettingsScreen section={section} requestedTab={section} />)
    views.push(view)
    return view
  }
}

// These are the UAT sizes, not evidence of native layout in jsdom.
export function viewportR52(width: 1280 | 390) {
  vi.stubGlobal('innerWidth', width)
  vi.stubGlobal('innerHeight', width === 390 ? 844 : 900)
  vi.stubGlobal('matchMedia', (media: string) => ({
    matches: media === '(pointer: coarse)' ? width === 390 : /min-width: (768|1024)px/.test(media) && width === 1280,
    media, onchange: null, addListener() {}, removeListener() {},
    addEventListener() {}, removeEventListener() {}, dispatchEvent: () => false,
  }))
}

export async function passwordR52() {
  const prompt = await screen.findByRole('dialog', { name: 'Confirm your password' })
  fireEvent.change(within(prompt).getByLabelText('Password'), { target: { value: 'r52-synthetic-consent-only' } })
  await userEvent.click(within(prompt).getByRole('button', { name: 'Confirm' }))
}

export async function ticksR52(seconds: number) {
  for (let i = 0; i < seconds; i++) {
    await act(async () => { await vi.advanceTimersByTimeAsync(1000) })
  }
}
