/**
 * qa-undo-partly-shown.test.tsx — independent test author (qa-lead), row U5.
 * NEW FILE: shares no test body with FE1's files; mocks only the api module.
 *
 * Oracle (row U5, /workspace/logs/1094/fe1/undo-screen-state.md):
 * - CA ruling 77 (rulings file line 252): a partial person Undo is stored as
 *   rolled_back policy person with a kept item; PackageImportState.state gains
 *   `partly_undone`, derived by the route. "Undo stays offered only for
 *   committed, so neither undone nor partly_undone offers it again."
 * - CA ruling 80 Q-G3 (line 263): the list state gains partly_undone "the same
 *   way"; the two must not differ.
 * - B8R-27 (spec-b8 line 245): the outcome is shown and "never hides an
 *   incomplete outcome"; focus to the outcome heading.
 * - Row U5 wording: the partly-undone notice is shown, no Undo, no Check
 *   again; the tab record is cleared once after a lost Undo answer.
 *
 * Wording: the partly-undone sentence is FE1 DRAFT text awaiting the voice
 * check (ruling 82 W2–W4). These assertions bind the MEANING (a notice whose
 * text says the import was partly undone) via /partly undone/i, never the
 * exact DRAFT sentence.
 *
 * RED on 9a915d3e8: showState (ImportResultUndo.tsx) has no `partly_undone`
 * branch — a partly_undone readback falls to the `lost` phase, so the lost
 * text and a "Check again" button appear and no notice is shown. Expected to
 * fail today; turns green when FE1 wires the partly_undone branch.
 */

import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, fireEvent } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'

vi.mock('@/lib/api/packages', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api/packages')>()
  return {
    ...actual,
    getPackageImport: vi.fn(),
    undoPackageImport: vi.fn(),
  }
})

import * as api from '@/lib/api/packages'
import { ApiError } from '@/lib/api'
import type { PackageImportResult } from '@/lib/api/packages'
import { ImportResultWithUndo, UNDO_READBACK_TEXT } from '../ImportResultUndo'

/** Fixture: a committed two-item import. Fields the screen does not read are
 * omitted on purpose; the cast keeps the generated wire type. */
const committedResult = {
  mode: 'new',
  created: [{ type: 'agent', source_id: 'writer', new_id: 'a1', name: 'Writer', workspace_id: 'studio' }],
  warnings: [],
  needs_secrets: [],
  activation: 'pending',
  undo_until: '2026-12-12T00:00:00Z',
  items: [
    { ref: 'agent:writer', kind: 'agent', kind_label: 'Agents', source_id: 'writer', name: 'Writer' },
    { ref: 'skill:notes', kind: 'skill', kind_label: 'Skills', source_id: 'notes', name: 'Notes' },
  ],
} as unknown as PackageImportResult

function mount(onUndone = vi.fn()) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={queryClient}>
      <ImportResultWithUndo
        result={committedResult}
        stagingId="st-1"
        workspaceName="Studio"
        onOpenTeam={vi.fn()}
        onImportAnother={vi.fn()}
        onOpenChat={vi.fn()}
        onStartOver={vi.fn()}
        onUndone={onUndone}
      />
    </QueryClientProvider>,
  )
  return onUndone
}

async function undoAndLoseTheAnswer() {
  // B8R-16 (line 246): a lost answer is read back with GET, never resent.
  // A plain 500 with no code is "unknown" to undoAnswerKind (packages.ts),
  // which sends the screen to its GET readback.
  vi.mocked(api.undoPackageImport).mockRejectedValueOnce(new ApiError(500, 'policy write failed'))
  fireEvent.click(await screen.findByRole('button', { name: 'Undo this import' }))
  fireEvent.click(await screen.findByRole('button', { name: 'Undo 2 items' }))
}

describe('U5: GET partly_undone is shown, never hidden', () => {
  beforeEach(() => {
    vi.mocked(api.getPackageImport).mockReset()
    vi.mocked(api.undoPackageImport).mockReset()
  })

  it('shows the partly-undone notice, no Undo offer and no Check again, after a lost answer reads back partly_undone', async () => {
    // Arrange (Given): the undo answer was lost; GET says partly_undone
    // (ruling 77: partial undo stored as rolled_back with a kept item).
    vi.mocked(api.getPackageImport).mockResolvedValueOnce({ state: 'partly_undone' })
    const onUndone = mount()

    // Act (When): Undo pressed and confirmed; the answer is lost, the screen
    // reads the state back with GET (B8R-16).
    await undoAndLoseTheAnswer()

    // Assert (Then): the notice is shown (B8R-27: never hide an incomplete
    // outcome). Meaning-binding regex, not the DRAFT sentence.
    expect(await screen.findByText(/partly undone/i)).toBeInTheDocument()
    // The lost text is never shown for a state the server DID answer.
    expect(screen.queryByText(UNDO_READBACK_TEXT.lost)).not.toBeInTheDocument()
    // No Undo offer again (ruling 77: offered only for committed).
    expect(screen.queryByRole('button', { name: 'Undo this import' })).not.toBeInTheDocument()
    // No Check again: the state is known, there is nothing left to check.
    expect(screen.queryByRole('button', { name: UNDO_READBACK_TEXT.checkAgain })).not.toBeInTheDocument()
    // The undo was sent exactly once and never resent (B8R-16).
    expect(api.undoPackageImport).toHaveBeenCalledTimes(1)
    expect(api.undoPackageImport).toHaveBeenCalledWith('st-1')
    // The wizard's tab record is cleared exactly once (row U5: "cleared once
    // after a lost Undo answer"). CLARIFY: row wording could also be read as
    // clearing only after a full undone answer — lead to confirm.
    expect(onUndone).toHaveBeenCalledTimes(1)
  })
})
