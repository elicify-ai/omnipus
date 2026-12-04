// Quick Export on a skill — Export & Import #1094 slice B3, B3S-27 and
// B3S-30 (B3 r6 test B3T-20; the address validator is FE1's route test).
// Oracles, all from the B3 spec:
//   - B3S-27: an outline "Export" button on each skill row whose source is
//     `global`, only in the self-hosted edition (currentIdentityMode() ===
//     'local'); it opens
//     /export-import?wizard=export&step=choose&scope=pick&preselect=skill:<slug>.
//     Built-in rows have no button.
//   - B3S-30 / Screen text: aria-label "Export <skill name>", visible text "Export".
//   - D3-1: only a folder under skills/ that is not built-in is exportable;
//     a workspace's own skills are not (Skills screen source `global` only).
//   - Scenario B3-S-15.
// The button is rendered directly (its parent Skills screen row is not the
// unit here); the router is replaced by a navigate spy at its hook.
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, fireEvent, act } from '@testing-library/react'

const { navigateSpy } = vi.hoisted(() => ({ navigateSpy: vi.fn() }))

vi.mock('@tanstack/react-router', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@tanstack/react-router')>()),
  useNavigate: () => navigateSpy,
}))

vi.mock('@/store/ui', () => ({
  useUiStore: (selector?: (state: { addToast: () => void }) => unknown) =>
    selector ? selector({ addToast: () => {} }) : { addToast: () => {} },
}))

// The Skills screen's own reads, for the mount case only (CA 10:17Z: FE2
// mounts the button on today's Skills screen, <= 5 lines).
vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchSkills: vi.fn().mockResolvedValue([]),
    fetchMcpServers: vi.fn().mockResolvedValue([]),
    fetchTools: vi.fn().mockResolvedValue([]),
  }
})

import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { Skill } from '@/lib/api/generated/openapi-types'
import { fetchSkills } from '@/lib/api'
import { SkillQuickExportButton } from '../SkillQuickExportButton'
import { SkillsScreen } from '@/components/screens/SkillsScreen'
import { rememberIdentityMode } from '@/lib/api/identityMode'

type Source = 'builtin' | 'global' | 'workspace' | undefined

// An explicit `undefined` source must stay undefined (no default value here).
const notes = (source: Source) => ({ id: 'notes', name: 'Meeting notes', source })

beforeEach(() => {
  navigateSpy.mockReset()
  rememberIdentityMode('local')
})

afterEach(() => {
  rememberIdentityMode(undefined)
})

describe('Skill Quick Export visibility (B3S-27, D3-1)', () => {
  const rows: Array<{ mode: 'local' | 'platform' | undefined; source: Source; shown: boolean }> = [
    { mode: 'local', source: 'global', shown: true },
    { mode: 'local', source: 'builtin', shown: false },
    { mode: 'local', source: 'workspace', shown: false },
    { mode: 'local', source: undefined, shown: false },
    { mode: 'platform', source: 'global', shown: false },
    { mode: undefined, source: 'global', shown: false },
  ]

  for (const row of rows) {
    it(`${row.mode ?? 'unknown'} edition, source ${row.source ?? 'absent'}: the Export button is ${row.shown ? 'shown' : 'absent'}`, () => {
      act(() => rememberIdentityMode(row.mode))
      const { container } = render(<SkillQuickExportButton skill={notes(row.source)} />)
      if (row.shown) {
        const button = screen.getByRole('button', { name: 'Export Meeting notes' })
        expect(button).toHaveTextContent(/^Export$/)
      } else {
        expect(screen.queryByRole('button')).toBeNull()
        expect(container).toBeEmptyDOMElement()
      }
    })
  }
})

describe('Skill Quick Export click (B3S-27, B3-S-15)', () => {
  it('navigates once to the EXACT address with scope pick and the skill preselected by its slug', () => {
    render(<SkillQuickExportButton skill={notes('global')} />)
    fireEvent.click(screen.getByRole('button', { name: 'Export Meeting notes' }))
    expect(navigateSpy).toHaveBeenCalledTimes(1)
    expect(navigateSpy.mock.calls[0]).toEqual([
      {
        to: '/export-import',
        search: { wizard: 'export', step: 'choose', scope: 'pick', preselect: 'skill:notes' },
      },
    ])
  })

  it('uses the skill slug, not the display name, in the preselect ref', () => {
    render(<SkillQuickExportButton skill={{ id: 'Team-Recap_2', name: 'Team recap', source: 'global' }} />)
    fireEvent.click(screen.getByRole('button', { name: 'Export Team recap' }))
    const arg = navigateSpy.mock.calls[0][0] as { search: Record<string, string> }
    expect(arg.search.preselect).toBe('skill:Team-Recap_2')
  })
})

describe('Skill Quick Export on the Skills screen rows (B3S-27, B3-S-15)', () => {
  const skill = (id: string, source: Skill['source']): Skill => ({
    has_local_changes: false,
    id,
    name: id,
    description: `${id} skill.`,
    source,
    status: 'active',
    verified: false,
    version: '0.0.0',
    revision: 'a'.repeat(64),
  })

  it('self-hosted: only the row of your own skill has the Export button, and it opens Choose with that skill', async () => {
    vi.mocked(fetchSkills).mockResolvedValue([skill('plan', 'builtin'), skill('notes', 'global'), skill('team-recap', 'workspace')])
    const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } })
    render(<QueryClientProvider client={client}><SkillsScreen /></QueryClientProvider>)
    await screen.findByText('notes')

    expect(screen.getByRole('button', { name: 'Export notes' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Export plan' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Export team-recap' })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Export notes' }))
    expect(navigateSpy.mock.calls).toEqual([
      [{ to: '/export-import', search: { wizard: 'export', step: 'choose', scope: 'pick', preselect: 'skill:notes' } }],
    ])
  })
})
