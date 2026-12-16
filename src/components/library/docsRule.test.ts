// RED pack for epic #2082 — US-10 (BS-36, FR-016): the design document and
// the user page say the one-workspace rule. This is the spec's own
// independent test ("grep of the two files"), run as a unit test so it is
// loud in every run instead of a step someone remembers.
//
// Oracle: docs/internal/specs/2082-library-active-workspace-only.md US-10
// AS-1/AS-2 and BS-36:
//   - docs/internal/specs/library-spec.md D-3 carries a dated line citing
//     the founder's 4 Dec 02:14Z message and the 4 Dec ruling;
//   - docs/library.md no longer says the panel "opens with every workspace
//     listed as a top-level folder", and describes the one-workspace rule
//     and the switch on a cross-workspace link.
// RED today: neither is true yet — the docs updates belong to the developer
// lane (F) in the same change.
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

function repoRootRelative(path: string): string {
  // vitest runs from the repo root; under jsdom import.meta.url does not
  // yield a usable file path (it produced ".../library/undefined"), so the
  // path is resolved from the working directory instead.
  return resolve(process.cwd(), path)
}

describe('docs: the Library one-workspace rule is written down (BS-36)', () => {
  it('library-spec D-3 has the dated 4 Dec line citing the founder message (US-10 AS-1)', () => {
    const spec = readFileSync(repoRootRelative('docs/internal/specs/library-spec.md'), 'utf8')
    // D-3's own block: the dated line must live with the decision it amends.
    const d3Start = spec.indexOf('**D-3')
    expect(d3Start, 'library-spec.md still has a D-3 block to annotate').toBeGreaterThan(-1)
    const d3Block = spec.slice(d3Start, d3Start + 2000)
    expect(d3Block).toContain('2026-12-04')
    expect(d3Block).toContain('02:14Z')
  })

  it('library.md no longer says every workspace is listed as a top-level folder (US-10 AS-2)', () => {
    const userPage = readFileSync(repoRootRelative('docs/library.md'), 'utf8')
    expect(userPage).not.toContain('every workspace listed as a top-level folder')
    expect(userPage).not.toContain('lists every workspace')
  })

  it('library.md describes the one-workspace rule and the switch on a cross-workspace link (US-10 AS-2)', () => {
    const userPage = readFileSync(repoRootRelative('docs/library.md'), 'utf8')
    // The one-workspace rule: the Library shows exactly one workspace — the
    // active one (spec section 1, "in plain words").
    expect(userPage).toMatch(/only the active workspace|exactly one workspace/i)
    // The switch: a link to a file of another workspace switches the active
    // workspace (and the chat) to it, then opens the file.
    expect(userPage).toMatch(/switch(es)? (the )?active workspace|switch(es)? (your )?workspace/i)
  })
})
