// ToolPolicyEditor.hashLinks.r8.test.tsx — R8 RED (V-2, ST-07 / ST-24; V-5
// link leg, FR-051 / FR-070).
//
// Oracle: FR-023 — the "Change the global setting" link "opens that row on
// Skills & Tools"; ST-07 ("the link opens that row"); the app mounts its
// router on createHashHistory (src/main.tsx), so only a hash route
// (`/#/skills?tool=<name>`) reaches the page — a plain `/skills?...` path
// leaves the app on the workspace chat, which is the Mac hands-on fail. The
// `tool=` parameter is the address the fail row itself reports. The same
// hash-route rule covers the row's "Global: Ask/Deny" badge link, which
// shares globalHref.
//
// V-5 link leg (FR-051: every control at least 44×44 under a coarse
// pointer): the link is an inline anchor inside a sentence-sized row, so it
// needs the FR-070/U5-3 inline-link contract — data-inline-touch + relative,
// whose coarse ::before grows its tap area to the touch minimum without
// reflowing the row. Checked against the real compiled shipped CSS with the
// pack's inlineTouchU5 contract; physical 390px geometry stays with the
// independent browser lane.
//
// RED today: globalHref is the plain path `/skills?tool=...` and the link
// anchor carries no data-inline-touch/relative.
import { describe, it, expect } from 'vitest'
import { render, screen, within } from '@testing-library/react'
import { parse } from 'postcss'
import type { RegistryTool } from '@/lib/api'
import { ToolPolicyEditor } from './ToolPolicyEditor'
import { compiledCssU5, inlineTouchU5 } from '../../../tests/helpers/settings-u5-css'

const tools: RegistryTool[] = [
  {
    name: 'bash',
    description: 'Run a shell command.',
    scope: 'core',
    category: 'shell',
    source: 'builtin',
    visibility: 'full',
    visibility_locked: false,
    permission_fixed: false,
  },
]

async function expandShell() {
  const { userEvent } = await import('@testing-library/user-event')
  const user = userEvent.setup()
  const trigger = screen
    .getAllByRole('button', { name: /shell/i })
    .find((b) => b.getAttribute('aria-expanded') !== undefined)
  if (trigger && trigger.getAttribute('aria-expanded') === 'false') {
    await user.click(trigger)
  }
}

function mountEditor() {
  // A global Ask floors bash: the badge link and the text link both render.
  render(
    <ToolPolicyEditor
      tools={tools}
      value={{ policies: { bash: 'allow' } }}
      globalPolicies={{ policies: { bash: 'ask' } }}
      onChange={() => {}}
    />,
  )
}

describe('V-2 — the global-setting links go through the hash route (FR-023, ST-07, ST-24)', () => {
  it('the "Change the global setting" link targets /#/skills?tool=<name>', async () => {
    mountEditor()
    await expandShell()

    const row = screen.getByTestId('tool-row-bash')
    const link = within(row).getByRole('link', { name: 'Change the global setting' })
    expect(link).toHaveAttribute(
      'href',
      '/#/skills?tool=bash',
      'FR-023/ST-07: the link must reach Skills & Tools through the hash route (the app mounts createHashHistory); a plain path lands on the workspace chat',
    )
  })

  it('the "Global: Ask" badge link targets the same hash address', async () => {
    mountEditor()
    await expandShell()

    const row = screen.getByTestId('tool-row-bash')
    const badgeLink = within(row).getByRole('link', { name: /Global: Ask/i })
    expect(badgeLink).toHaveAttribute(
      'href',
      '/#/skills?tool=bash',
      'the badge link shares the row address and must use the hash route too (ST-24)',
    )
  })
})

describe('V-5 — the link keeps the FR-070 inline coarse-pointer contract', () => {
  it('the "Change the global setting" link has its own 44px coarse tap area', async () => {
    mountEditor()
    await expandShell()

    const row = screen.getByTestId('tool-row-bash')
    const link = within(row).getByRole('link', { name: 'Change the global setting' })
    const css: parse.Root = await compiledCssU5([link])
    const contract = inlineTouchU5(css, link)
    expect(
      contract.pass,
      `FR-051/FR-070: an inline link in a permission row needs its own coarse 44px tap area (data-inline-touch + relative), got ${JSON.stringify(contract)}`,
    ).toBe(true)
  })
})
