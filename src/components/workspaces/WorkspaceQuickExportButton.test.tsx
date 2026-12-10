// Workspace Quick Export button (B6W-21; FE1, epic #1094 landing 1, step 5).
// Oracles:
// - spec-b6 B6W-21: an outline Export button on the workspace settings tab,
//   only in the self-hosted (local) edition, aria-label "Export <workspace
//   name>", opening the export screen with preselect=workspace:<id>.
// - CA ruling 30 and the lead's step 5 brief: a screen sends scope pick, so
//   the address is /export-import?wizard=export&scope=pick&preselect=workspace:<id>
//   (one screen, no step). CA ruling 53 R2: that screen ticks the workspace's
//   Memory, Knowledge and Work files (tested in b7-selection-rules).
// The button is rendered directly; the tab mounts it (WorkspaceSettingsTab).
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, fireEvent, act } from '@testing-library/react'

const { navigateSpy } = vi.hoisted(() => ({ navigateSpy: vi.fn() }))

vi.mock('@tanstack/react-router', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@tanstack/react-router')>()),
  useNavigate: () => navigateSpy,
}))

import { WorkspaceQuickExportButton } from './WorkspaceQuickExportButton'
import { rememberIdentityMode } from '@/lib/api/identityMode'

const ws = { id: 'ws-7', name: 'Marketing' }

beforeEach(() => {
  navigateSpy.mockReset()
  rememberIdentityMode('local')
})

describe('workspace Quick Export (B6W-21)', () => {
  it('local edition: an Export button named for the workspace', () => {
    render(<WorkspaceQuickExportButton workspace={ws} />)
    const button = screen.getByRole('button', { name: 'Export Marketing' })
    expect(button).toHaveTextContent('Export')
  })

  for (const mode of ['platform', undefined] as const) {
    it(`${mode ?? 'unknown'} edition: no button`, () => {
      act(() => rememberIdentityMode(mode))
      render(<WorkspaceQuickExportButton workspace={ws} />)
      expect(screen.queryByRole('button', { name: 'Export Marketing' })).toBeNull()
    })
  }

  it('opens the export screen as a pick with the workspace preselected', () => {
    render(<WorkspaceQuickExportButton workspace={ws} />)
    fireEvent.click(screen.getByRole('button', { name: 'Export Marketing' }))
    expect(navigateSpy).toHaveBeenCalledTimes(1)
    expect(navigateSpy).toHaveBeenCalledWith({
      to: '/export-import',
      search: { wizard: 'export', scope: 'pick', preselect: 'workspace:ws-7' },
    })
  })
})
