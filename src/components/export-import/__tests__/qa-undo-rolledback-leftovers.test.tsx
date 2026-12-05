/**
 * qa-undo-rolledback-leftovers.test.tsx — independent test author (qa-lead), row U9.
 * NEW FILE.
 *
 * Oracle (row U9, /workspace/logs/1094/fe1/undo-screen-state.md):
 * - CA ruling 78 Q-b(1) (rulings file line 255): "PackageImportUndoneDetails
 *   .leftovers: allowed also on import_rolled_back, holding only
 *   unverified_addition and unverified_item entries, which do not make the
 *   undo incomplete." One field, one string format, in both answers.
 * - Contract 2d500c2fb, PackageImportUndoneDetails.yaml lines 38–40: "On
 *   import_rolled_back (CA ruling 78): only unverified_addition and
 *   unverified_item entries, which never make the undo incomplete."
 *
 * The prop names `leftovers` / `leftoverCount` are the ones FE1's own stub
 * commit 9a915d3e8 declared on ImportUndoneResultProps (declared, unused).
 * The component takes no item rows, so a ref with no name on this screen is
 * shown as the ref — that is ruling 80 Q-G2b's fallback, the only possibility
 * here.
 *
 * RED on 9a915d3e8: the props are declared but never rendered, so no leftover
 * text appears. Expected to fail today; turns green when FE1 renders them.
 */

import { describe, it, expect } from 'vitest'
import { render, screen } from '@testing-library/react'
import { ImportUndoneResult } from '../ImportResultStep'

const leftovers = ['unverified_addition:agent:w1/notes/a.md', 'unverified_item:agent:w1']

function mount() {
  render(<ImportUndoneResult removed={[]} leftovers={leftovers} leftoverCount={2} onStartOver={vi.fn()} />)
}

describe('U9: import_rolled_back on apply also shows its leftovers, same format', () => {
  it('shows the kept file path and the kept item ref, never the raw entry', () => {
    // Arrange + Act (Given/When): the apply ended import_rolled_back with two
    // unverified leftovers (ruling 78 Q-b(1)).
    mount()

    // Assert (Then): the person can find the file (ruling 78 Q-a: "the person
    // must be able to find the file") — the room-relative path appears.
    expect(screen.getByText(/notes\/a\.md/)).toBeInTheDocument()
    // The kept item appears (ref fallback; no rows exist on this screen).
    expect(screen.getByText(/agent:w1/)).toBeInTheDocument()
    // Never the raw entry string with its code prefix (ruling 80 Q-G2b).
    expect(screen.queryByText('unverified_addition:agent:w1/notes/a.md')).not.toBeInTheDocument()
  })

  it('does not present the leftovers as an incomplete rollback', () => {
    // CA ruling 78 Q-b(1): the entries "do not make the undo incomplete".
    mount()
    // The deferred-rollback text ("The import did not finish. Omnipus will
    // undo it the next time it starts.", importErrors.ts ROLLBACK_DEFERRED) is
    // the incomplete-rollback wording — it must not appear here.
    expect(screen.queryByText(/did not finish/i)).not.toBeInTheDocument()
    // And the same two leftovers are still shown, not hidden (B8R-27 spirit:
    // never hide what was kept; here: what the rollback kept on purpose).
    expect(screen.getByText(/notes\/a\.md/)).toBeInTheDocument()
  })
})
