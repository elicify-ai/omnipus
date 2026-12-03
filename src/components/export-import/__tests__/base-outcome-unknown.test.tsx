// base-outcome-unknown.test.tsx — BASE-T26 (spec-base.md r3 BASE-17, Part 3
// "Outcome unknown", grill GB-14). Oracles:
//   - Uncertain-outcome text is built from the preview rows still in page
//     memory; it names each place from their `open_target`:
//       agents    → "the Team of {workspace name or 'your default workspace'}"
//       skills    → "Skills"
//       mcp_servers → "Skills, MCP servers"
//       workspace → "Workspaces"
//   - Text: "We could not tell whether the import finished. Don't import the
//     file again yet. Check {places} to see whether the items arrived."
//   - The no-resend and no-cancel rule stays. Nothing new is stored.
//
// FE1 replaces `shared.tsx::UnclearOutcome` and the `packages.ts::
// PACKAGE_TEXT` lines with this construction. The text builder is a pure
// function of the rows (and the target workspace's name, when known): the
// module must export `outcomeUnknownText`. That export name is this file's
// ONE structural assumption — the rebase fixes it mechanically if FE1 named
// it differently (flagged in the lane report). The loaded module is real;
// a missing export is a loud per-case failure, never a skip.
import type { ComponentType } from 'react'
import { describe, expect, it } from 'vitest'
import { render, screen } from '@testing-library/react'

interface OutcomeRow {
  open_target?: 'agent' | 'workspace' | 'skills' | 'mcp_servers'
}

const sharedModules = import.meta.glob<Record<string, unknown>>('../shared.tsx')

async function loadOutcomeUnknownText(): Promise<
  (rows: OutcomeRow[], workspaceName?: string) => string
> {
  const load = sharedModules['../shared.tsx']
  if (!load) {
    throw new Error('BLOCKED RED (BASE-17 / Part 3): shared.tsx not implemented')
  }
  const module = await load()
  const fn = module['outcomeUnknownText']
  if (typeof fn !== 'function') {
    throw new Error(
      'BLOCKED RED (GB-14): shared.tsx does not export outcomeUnknownText(rows, workspaceName?) — the r3 outcome-unknown text builder that names each place from the preview rows\' open_target',
    )
  }
  return fn as (rows: OutcomeRow[], workspaceName?: string) => string
}

const PREFIX = "We could not tell whether the import finished. Don't import the file again yet."
const SUFFIX = 'to see whether the items arrived.'

describe('BASE-17 outcome unknown: the text is built from the preview rows (GB-14)', () => {
  it('an agents row names the Team of your default workspace when no workspace name is known', async () => {
    const outcomeUnknownText = await loadOutcomeUnknownText()
    const text = outcomeUnknownText([{ open_target: 'agent' }])
    expect(text).toBe(`${PREFIX} Check the Team of your default workspace ${SUFFIX}`)
  })

  it('an agents row names the Team of the named workspace', async () => {
    const outcomeUnknownText = await loadOutcomeUnknownText()
    const text = outcomeUnknownText([{ open_target: 'agent' }], 'Beta')
    expect(text).toBe(`${PREFIX} Check the Team of Beta ${SUFFIX}`)
  })

  it.each([
    [{ open_target: 'skills' }, 'Check Skills ', 'skills → "Skills"'],
    [{ open_target: 'mcp_servers' }, 'Check Skills, MCP servers ', 'mcp_servers → "Skills, MCP servers"'],
    [{ open_target: 'workspace' }, 'Check Workspaces ', 'workspace → "Workspaces"'],
  ] as [OutcomeRow, string, string][])('%s maps to its place', async (row, expected, label) => {
    const outcomeUnknownText = await loadOutcomeUnknownText()
    const text = outcomeUnknownText([row])
    expect(text, label).toBe(`${PREFIX} ${expected}${SUFFIX}`)
  })

  it('several rows name each place once, in a stable order', async () => {
    const outcomeUnknownText = await loadOutcomeUnknownText()
    const text = outcomeUnknownText([
      { open_target: 'agent' },
      { open_target: 'skills' },
      { open_target: 'skills' },
      { open_target: 'workspace' },
    ], 'Beta')
    expect(text).toBe(`${PREFIX} Check the Team of Beta, Skills, Workspaces ${SUFFIX}`)
  })

  it('keeps the no-resend rule on the screen (no Import/Retry/Resend control)', async () => {
    // The landed UnclearOutcome screen is REAL: the rule "never offers
    // Import again and never cancels the upload" is landed behaviour the
    // base must keep while FE1 replaces the text lines (Part 3).
    const { ImportOutcomeUnknown } = (await import('../shared.tsx')) as {
      ImportOutcomeUnknown: ComponentType<{ workspaceId?: string; onStartOver: () => void }>
    }
    render(<ImportOutcomeUnknown workspaceId="ws-1" onStartOver={() => {}} />)
    expect(screen.queryByRole('button', { name: /import/i })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /retry|resend/i })).not.toBeInTheDocument()
  })
})
