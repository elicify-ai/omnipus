// AgentSkillsGroup.link.r8.test.tsx — R8 RED (V-4 second leg, spec line 976).
//
// Oracle: the spec's Edge Cases — "A skill granted to an agent but denied
// globally: the agent's row shows Deny, Allow and Ask disabled with the
// tooltip 'The global setting is Deny. Change it on Skills & Tools first.'
// and the link 'Change the global setting'." The Mac hands-on fail: a
// locked skill row has the sr-only sentence but no link at all.
//
// The link must reach the skill's row on Skills & Tools through the hash
// route (the app mounts createHashHistory, src/main.tsx), addressing the
// row by its key (`/#/skills?skill=<key>` — the address shape the
// frontend fix plan and the route's own search schema give the row; the
// pin on the parameter name is flagged in the round-8 report).
//
// RED today: AgentSkillsGroup renders no link on any row.
import { describe, it, expect, vi } from 'vitest'
import { render, screen, within } from '@testing-library/react'
import type { AgentSkillEntry } from '@/lib/api/generated/openapi-types'
import { AgentSkillsGroup } from './AgentSkillsGroup'

const GRANTED: AgentSkillEntry[] = [
  {
    key: 'notes-helper',
    name: 'notes-helper',
    display_name: 'Notes helper',
    granted: true,
    project_workspace: null,
    configured_policy: 'allow',
    global_policy: 'deny',
    effective_policy: 'deny',
    unverified: true,
  },
]

function mountRow() {
  const onChange = vi.fn()
  render(
    <AgentSkillsGroup
      agentId="agent-mia"
      skills={GRANTED}
      overrides={{}}
      godMode={false}
      disabled={false}
      onChange={onChange}
    />,
  )
  return onChange
}

describe('V-4 — a locked skill row carries the Change the global setting link (line 976)', () => {
  it('the locked row has the link, addressed through the hash route', () => {
    mountRow()
    const row = screen.getByTestId('agent-skill-row-notes-helper')
    const link = within(row).getByRole('link', { name: 'Change the global setting' })
    expect(link).toHaveAttribute(
      'href',
      '/#/skills?skill=notes-helper',
      'line 976: the link opens that skill row on Skills & Tools, through the hash route the app actually routes on',
    )
  })

  it('control: an unlocked row (global Allow) has no lock link requirement failure', () => {
    render(
      <AgentSkillsGroup
        agentId="agent-mia"
        skills={[{ ...GRANTED[0], global_policy: 'allow', effective_policy: 'allow' }]}
        overrides={{}}
        godMode={false}
        disabled={false}
        onChange={vi.fn()}
      />,
    )
    const row = screen.getByTestId('agent-skill-row-notes-helper')
    expect(within(row).queryByRole('link', { name: /global setting/i })).toBeNull()
    expect(screen.queryByText(/The global setting is/)).toBeNull()
  })
})
