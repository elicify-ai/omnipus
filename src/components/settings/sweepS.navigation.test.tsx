// Settings #1519 S-05/S-10/S-13/O49: real router/shell and browser-edge fixtures.
// Compiled CSS contracts are not browser geometry. S-07 is an explicit gap,
// not simulated scroll-call evidence. Oracles are from the frozen S-round plan.
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { act, cleanup, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { appG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'
import { browserEdgesU2 } from '../../../tests/helpers/settings-u2-navigation'
import { motionCssU4 } from '../../../tests/helpers/settings-u4-motion'
import { atLeastTouchU2, touchContractU2 } from '../../../tests/helpers/settings-u2-css'
import { parse } from 'postcss'

const clients: Array<Awaited<ReturnType<typeof appG1>>['client']> = []
const styles: HTMLStyleElement[] = []
beforeEach(browserEdgesU2)
afterEach(() => {
  cleanup(); clients.splice(0).forEach(c => c.clear()); styles.splice(0).forEach(s => s.remove())
  vi.unstubAllGlobals(); vi.restoreAllMocks()
})
async function open(path: string) {
  const view = await appG1(path); clients.push(view.client)
  return view
}
function viewport(width: number) {
  vi.stubGlobal('innerWidth', width)
  vi.stubGlobal('innerHeight', 844)
  vi.stubGlobal('matchMedia', (media: string) => ({
    matches: media === '(pointer: coarse)' ? width === 390 : /min-width: (768|1024)px/.test(media) && width >= 1024,
    media, onchange: null, addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {}, dispatchEvent: () => false,
  }))
}

it('S-05: Enter on Skip from the phone section list focuses visible content without changing address', async () => {
  transportG1(); viewport(390); await open('/settings')
  const skip = await screen.findByRole('link', { name: 'Skip to settings content' })
  const content = document.getElementById('settings-content')!
  // Apply the actual shipped base hidden utility in jsdom. Its desktop media
  // override is deliberately not enabled at390. No invented product selector.
  let css!: Awaited<ReturnType<typeof motionCssU4>>
  await act(async () => { css = await motionCssU4([content]) })
  const hidden: string[] = []
  css.walkRules(rule => { if (rule.selector === '.hidden') hidden.push(rule.toString()) })
  expect(hidden, 'instrument: compiler found the shipped phone visibility rule').toHaveLength(1)
  const style = document.createElement('style'); style.textContent = hidden[0]
  document.head.append(style); styles.push(style)
  expect(content, 'instrument: fresh phone view starts on the section list').not.toBeVisible()
  skip.focus()
  expect(skip).toHaveFocus()
  const address = window.location.href
  await userEvent.keyboard('{Enter}')
  expect.soft(document.activeElement, 'S-05: Enter cannot target display:none content').toBeVisible()
  expect.soft(document.activeElement?.closest('#settings-content'), 'S-05: actual content, not the skip link/body').toBe(content)
  expect(window.location.href).toBe(address)
})

it('S-10: in-app focus=god-mode navigation never focuses the Protection heading first', async () => {
  transportG1(); const view = await open('/settings?tab=about')
  await screen.findByRole('heading', { name: 'About', level: 2 })
  const focused: HTMLElement[] = []
  const record = (event: FocusEvent) => { if (event.target instanceof HTMLElement) focused.push(event.target) }
  document.addEventListener('focusin', record)
  try {
    await act(async () => { await view.router.navigate({ to: '/settings', search: { tab: 'protection', focus: 'god-mode' } }) })
    const toggle = await screen.findByTestId('god-mode-toggle')
    await waitFor(() => expect(toggle).toHaveFocus())
    const heading = screen.getByRole('heading', { name: 'Protection', level: 2 })
    expect(focused.filter(node => node === heading), 'S-10/FR-005: no intermediate H2 target whose race may win under load').toEqual([])
    expect(focused.at(-1)).toBe(toggle)
  } finally { document.removeEventListener('focusin', record) }
})

it('S-13: the focused phone Skip link has a shipped 44x44 touch-size or hit-area contract', async () => {
  transportG1(); viewport(390); await open('/settings?tab=gateway')
  const skip = await screen.findByRole('link', { name: 'Skip to settings content' }); skip.focus()
  // Test the threshold instrument on both sides before trusting its verdict.
  const css = parse(':root { --below:43px; --at:44px; --above:45px; }')
  expect(['--below', '--at', '--above'].map(v => atLeastTouchU2(`var(${v})`, css))).toEqual([false, true, true])
  let contract!: Awaited<ReturnType<typeof touchContractU2>>
  await act(async () => { contract = await touchContractU2(skip) })
  expect(contract, 'S-13/FR-070: focused skip is a visible control, not exempt from the phone minimum').toMatchObject({ pass: true })
})

it('S-15 O44 shell: the offline notice does not append a second full stop to Check your connection', async () => {
  const t = transportG1(); const view = await open('/settings?tab=gateway')
  await screen.findByRole('heading', { name: 'Gateway', level: 2 })
  t.on('GET', '/about', () => { throw new TypeError('connection refused') })
  await act(async () => { await view.client.refetchQueries({ queryKey: ['about'] }) })
  const notice = await screen.findByTestId('settings-gateway-offline')
  expect(notice).toHaveTextContent('Check your connection.')
  expect(notice.textContent, 'O44: the shell must not punctuate an already-punctuated cause again').not.toContain('Check your connection..')
})

// S-07 is deliberately NOT represented by a scroll-call test: jsdom has no
// layout or native focus scrolling, and counting calls would both miss no-op
// scrolls and reject valid CSS fixes. Real-renderer follow-up is specified in
// /workspace/logs/settings-1519/ta/r51/testability.md. No skip or false PASS.

it('S-15 O49: an offline shell read removes the cached Online pill without waiting for an unrelated status refresh', async () => {
  const t = transportG1()
  t.defaults['/status'] = { online: true, agent_count: 1, channel_count: 1, daily_cost: 0 }
  const view = await open('/settings?tab=gateway')
  await screen.findByText('Online', { exact:true })
  t.on('GET', '/about', () => { throw new TypeError('connection refused') })
  await act(async () => { await view.client.refetchQueries({ queryKey:['about'] }) })
  await screen.findByTestId('settings-gateway-offline')
  expect(screen.queryByText('Online', { exact:true }), 'O49: one page cannot tell the user both gateway down and Online').toBeNull()
})
