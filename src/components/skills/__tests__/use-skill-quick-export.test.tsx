// useSkillQuickExport — the one rule for exporting a skill from its row
// (Export & Import #1094 slice B3; CA ruling 59: the Skills & Tools "More
// actions" menu gets one Export item, rendered only when this hook returns a
// function).
// Oracles, all from the B3 spec and the rulings:
//   - B3S-27: only a skill of your own (source `global`), only in the
//     self-hosted edition (currentIdentityMode() === 'local'); built-in and
//     workspace skills never (D3-1); a platform or still-unknown edition never.
//   - B3S-27 address: /export-import?wizard=export&step=choose&scope=pick&preselect=skill:<slug>
//     (`id` is the slug).
//   - It only navigates: nothing is sent, and nothing happens until it is called.
// The router is replaced by a navigate spy at its hook.
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { renderHook } from '@testing-library/react'

const { navigateSpy } = vi.hoisted(() => ({ navigateSpy: vi.fn() }))

vi.mock('@tanstack/react-router', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@tanstack/react-router')>()),
  useNavigate: () => navigateSpy,
}))

import { useSkillQuickExport } from '../useSkillQuickExport'
import { rememberIdentityMode } from '@/lib/api/identityMode'

type Source = 'builtin' | 'global' | 'workspace' | undefined

beforeEach(() => navigateSpy.mockReset())
afterEach(() => rememberIdentityMode(undefined))

describe('useSkillQuickExport: when it offers an export (B3S-27, D3-1)', () => {
  const rows: Array<{ mode: 'local' | 'platform' | undefined; source: Source; offered: boolean }> = [
    { mode: 'local', source: 'global', offered: true },
    { mode: 'local', source: 'builtin', offered: false },
    { mode: 'local', source: 'workspace', offered: false },
    { mode: 'local', source: undefined, offered: false },
    { mode: 'platform', source: 'global', offered: false },
    { mode: undefined, source: 'global', offered: false },
  ]

  for (const row of rows) {
    it(`edition ${String(row.mode)}, source ${String(row.source)}: ${row.offered ? 'a function' : 'null'}`, () => {
      rememberIdentityMode(row.mode)
      const { result } = renderHook(() => useSkillQuickExport({ id: 'team-recap', source: row.source }))
      if (row.offered) expect(result.current).toBeTypeOf('function')
      else expect(result.current).toBeNull()
      expect(navigateSpy).not.toHaveBeenCalled()
    })
  }
})

describe('useSkillQuickExport: what calling it does (B3S-27 address)', () => {
  it('navigates once, exactly to the Export page with that skill preselected by its slug', () => {
    rememberIdentityMode('local')
    const { result } = renderHook(() => useSkillQuickExport({ id: 'Team-Recap_2', source: 'global' }))
    result.current?.()
    expect(navigateSpy).toHaveBeenCalledTimes(1)
    expect(navigateSpy).toHaveBeenCalledWith({
      to: '/export-import',
      search: { wizard: 'export', step: 'choose', scope: 'pick', preselect: 'skill:Team-Recap_2' },
    })
  })
})
