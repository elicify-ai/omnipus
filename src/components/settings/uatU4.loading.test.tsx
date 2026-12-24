// T4-6 / U4-3 — FR-075: every rendered animation is inspected, not two named icons.
// Match compiled shipped CSS at reduce. No matchMedia echo and no jsdom frame measurements.
import { afterEach, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { SETTINGS_SECTIONS, type SettingsSectionId } from './settingsSections'
import { programsR63 } from '../../../tests/helpers/settings-programs-r63'
import { browserSessionsG1, heldG1, jsonG1, sectionG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'
import { motionSweepU4, touchSweepU4 } from '../../../tests/helpers/settings-u4-sweep'
import { isStaticU4 } from '../../../tests/helpers/settings-u4-motion'

const SECTIONS: { section: SettingsSectionId; label: string; path: string }[] = [
  { section: 'providers', label: 'Providers', path: '/providers' },
  { section: 'memory', label: 'Memory & recaps', path: '/settings/memory' },
  { section: 'system-agents', label: 'System agents', path: '/agents' },
  { section: 'third-party-agents', label: 'Third-party agents', path: '/settings/third-party-agents' },
  { section: 'limits', label: 'Limits', path: '/settings/context' },
  { section: 'protection', label: 'Protection', path: '/security/sandbox-config' },
  { section: 'sandbox', label: 'Sandbox & network', path: '/security/sandbox-config' },
  { section: 'keys', label: 'Keys & secrets', path: '/credentials' },
  { section: 'programs', label: 'Programs', path: '/programs' },
  // #1096 lane C: Sign-in, after Programs in Security (spec line 460); its
  // one read is the browser-sessions list (spec line 321).
  { section: 'signin', label: 'Sign-in', path: '/auth/browser-sessions' },
  { section: 'gateway', label: 'Gateway', path: '/config' },
  { section: 'data', label: 'Data & retention', path: '/settings/retention' },
  { section: 'about', label: 'About', path: '/about' },
]
afterEach(() => { cleanup(); vi.unstubAllGlobals(); vi.restoreAllMocks() })

it('FR-075: the motion sweep covers exactly every Settings section, including future additions', () => {
  expect(SECTIONS.map(({ section }) => section), 'a thirteenth section must not silently escape the motion sweep')
    .toEqual(SETTINGS_SECTIONS.map(({ id }) => id))
})

async function assertMotion(state: string, requireMoving = false) {
  const rows = await motionSweepU4(state)
  if (requireMoving) expect(rows.filter((row) => !isStaticU4(row.normal)).length,
    `${state}: reach a real normal-motion loading animation, not only static row markers`).toBeGreaterThan(0)
  expect.soft(rows.filter((row) => !row.normalPass),
    `${state}/FR-075: EACH unprefixed non-none animate-* loading site must move normally; a moving sibling is not credit`).toEqual([])
  expect.soft(rows.filter((row) => !row.pass), `${state}/FR-075: every rendered animate-* candidate must stop under reduced motion`).toEqual([])
}

it.each(SECTIONS)('T4-5/6 — discover every control and animation while $label loads, then after it settles', async ({ section, label, path }) => {
  const t = transportG1()
  t.defaults['/programs'] = programsR63
  // #1096 lane C: the Sign-in list read answers US-8 scenario 1's three
  // sign-ins, so the section reaches S2's rows and the sweep covers them,
  // not the S3 error state.
  if (section === 'signin') t.defaults['/auth/browser-sessions'] = browserSessionsG1
  // FR-065: hold every read that owns this section-wide loading frame.
  // Limits has two independent reads; letting Performance answer immediately
  // would leave only a closed group's pending read, not a visible loading frame.
  const pendingReads = [path, ...(section === 'limits' ? ['/performance'] : [])]
    .map((readPath) => ({ path: readPath, held: heldG1() }))
  for (const read of pendingReads) t.on('GET', read.path, () => read.held.promise)
  const { client } = sectionG1(section)
  try {
    if (section === 'programs') {
      // FR-065's only Programs exception is the wording: retain S1's visible
      // Skeleton rows, and still inspect every pulse under FR-075 below.
      const loading = await screen.findByTestId('programs-loading')
      expect(loading).toBeVisible()
      // The kit reveals a held indicator after its reserve delay. Wait for
      // that real visible state, as the browser does; do not sample at mount.
      await waitFor(() => {
        const skeletons = loading.querySelectorAll('.skeleton-shimmer')
        expect(skeletons.length, 'FR-065: a real Programs loading animation, not an empty sweep').toBeGreaterThan(0)
        for (const skeleton of skeletons) expect(skeleton).toBeVisible()
      })
    } else if (section === 'signin') {
      // #1096's S1 is a Spinner status region NAMED by the spec's loading
      // wording ("Loading Sign-in…", spec S1) rather than a text line — the
      // kit's Spinner renders the label as the region's accessible name, so
      // the generic text branch below would miss it.
      const loading = await screen.findByRole('status', { name: 'Loading Sign-in…' })
      expect(loading).toBeVisible()
    } else {
      const loading = await screen.findByText(`Loading ${label}…`)
      expect(loading).toHaveAttribute('role', 'status')
      expect(loading, 'FR-065: inspect a visible, still-pending loading frame').toBeVisible()
    }
    await waitFor(() => expect(t.calls.some((call) => call.path === path)).toBe(true))
    // Loading may genuinely have no controls. Still list and assert any that do
    // render; no loaded sweep is excused on the basis of the loading inventory.
    const controls = await touchSweepU4(`loading:${section}`)
    expect.soft(controls.filter((control) => !control.pass), `${section}/FR-070 pending controls`).toEqual([])
    await assertMotion(`loading:${section}`, true)
  } finally {
    for (const read of pendingReads) read.held.resolve(jsonG1(t.defaults[read.path]))
  }
  await waitFor(() => expect(client.isFetching()).toBe(0))
  await assertMotion(`loaded:${section}`)
  expect(t.writes()).toEqual([])
})

const GROUPS: { section: SettingsSectionId; path: string }[] = [
  { section: 'providers', path: '/providers/default-model' },
  { section: 'providers', path: '/integrations/providers' },
  { section: 'protection', path: '/doctor' },
  { section: 'protection', path: '/security/prompt-guard' },
  { section: 'protection', path: '/audit-log' },
  { section: 'sandbox', path: '/security/sandbox-status' },
  { section: 'sandbox', path: '/security/exec-proxy-status' },
]
it.each(GROUPS)('U4-3 / T4-6 — sweep every animated element in $section while $path is pending', async ({ section, path }) => {
  const t = transportG1()
  const pending = heldG1()
  t.on('GET', path, () => pending.promise)
  sectionG1(section)
  try {
    if (path === '/audit-log') await userEvent.click(await screen.findByRole('button', { name: 'View Log' }))
    await waitFor(() => expect(t.calls.some((call) => call.path === path)).toBe(true))
    await assertMotion(`group:${section}:${path}`, true)
  } finally {
    pending.resolve(jsonG1(t.defaults[path]))
  }
})

it('U4-3 / T4-6 — H8 Sandbox status refresh: sweep all animations while the real status read is held', async () => {
  const t = transportG1()
  const { client } = sectionG1('sandbox')
  const refresh = await screen.findByRole('button', { name: 'Refresh sandbox status' })
  await waitFor(() => expect(client.isFetching()).toBe(0))
  expect(refresh).toBeEnabled()
  const pending = heldG1()
  t.on('GET', '/security/sandbox-status', () => pending.promise)
  fireEvent.click(refresh)
  try {
    await waitFor(() => expect(refresh).toBeDisabled())
    expect(refresh.querySelector('svg'), 'H8: real refresh icon mounted, not an empty sweep').not.toBeNull()
    await assertMotion('refresh:sandbox-status', true)
  } finally {
    pending.resolve(jsonG1(t.defaults['/security/sandbox-status']))
  }
})
