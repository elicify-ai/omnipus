/**
 * GoalOutcomeRow.test.tsx — the rendered goal outcome line (founder decision
 * 2026-09-14): the three specified variants, the grey sign of a finished
 * outcome (notifications spec §11.1, LK-3), and the one-line truncation
 * with expand.
 */

import { describe, it, expect } from 'vitest'
import { fireEvent, render, screen } from '@testing-library/react'
import { Warning } from '@phosphor-icons/react'
import { iconsOf } from '@/test/errorLine'
import { GoalOutcomeRow } from './GoalOutcomeRow'
import type { GoalOutcome } from '@/lib/goalOutcome'

/** The class of the sign at the start of the headline line. */
const signClass = () => screen.getByTestId('goal-outcome-headline').querySelector('svg')?.getAttribute('class')

const GOAL_TEXT = 'write e8-impossible.txt at the workspace root'
const UNMET_REASON = 'The file is 5 bytes; the criterion also requires exactly 500 bytes, which cannot both hold.'

function outcome(overrides: Partial<GoalOutcome> = {}): GoalOutcome {
  return {
    goal_id: 'goal_B',
    goal_text: GOAL_TEXT,
    ending: 'met',
    rounds_used: 1,
    max_rounds: 20,
    ended_at: '2026-09-14T06:29:31Z',
    ...overrides,
  }
}

describe('GoalOutcomeRow', () => {
  it('met: renders "Goal met — <goal text>" with the Judge summary and the met tone', () => {
    render(<GoalOutcomeRow outcome={outcome({ ending: 'met', criteria_total: 3 })} />)
    const row = screen.getByTestId('goal-outcome-line')
    expect(row).toHaveAttribute('data-goal-tone', 'met')
    expect(screen.getByTestId('goal-outcome-headline')).toHaveTextContent(`Goal met — ${GOAL_TEXT}`)
    expect(screen.getByTestId('goal-outcome-summary')).toHaveTextContent('The Judge confirmed all 3 criteria.')
    // Notifications spec §11.1 LK-3: a finished outcome is settled, so its sign
    // is muted, not green.
    expect(signClass()).toContain('var(--color-muted)')
    expect(signClass()).not.toContain('var(--color-success)')
    expect(iconsOf(screen.getByTestId('goal-outcome-headline'), Warning)).toHaveLength(0)
  })

  it("not met: renders the tries count from the data and the Judge's last reason, truncated to one line", () => {
    render(
      <GoalOutcomeRow outcome={outcome({ ending: 'rounds_exhausted', rounds_used: 5, max_rounds: 5, judge_reason: UNMET_REASON })} />,
    )
    const row = screen.getByTestId('goal-outcome-line')
    expect(row).toHaveAttribute('data-goal-tone', 'not_met')
    expect(screen.getByTestId('goal-outcome-headline')).toHaveTextContent(`Goal not met after 5 tries — ${GOAL_TEXT}`)
    const summary = screen.getByTestId('goal-outcome-summary')
    expect(summary).toHaveTextContent(`Judge: ${UNMET_REASON}`)
    expect(summary).toHaveClass('truncate')
    // LK-3: a finished outcome has a muted sign. A missed goal must never look
    // reached, so it keeps the warning sign (§11.2 goal row) and no colour.
    expect(iconsOf(screen.getByTestId('goal-outcome-headline'), Warning)).toHaveLength(1)
    expect(signClass()).toContain('var(--color-muted)')
    expect(signClass()).not.toContain('var(--color-warning)')
    expect(signClass()).not.toContain('var(--color-accent)')
    expect(signClass()).not.toContain('var(--color-success)')
  })

  it('stopped: renders "Goal stopped by you — <goal text>" with no Judge line', () => {
    render(<GoalOutcomeRow outcome={outcome({ ending: 'stopped_by_user', rounds_used: 2, judge_reason: UNMET_REASON })} />)
    const row = screen.getByTestId('goal-outcome-line')
    expect(row).toHaveAttribute('data-goal-tone', 'stopped')
    expect(screen.getByTestId('goal-outcome-headline')).toHaveTextContent(`Goal stopped by you — ${GOAL_TEXT}`)
    expect(screen.queryByTestId('goal-outcome-summary')).toBeNull()
    expect(row).not.toHaveTextContent('Judge')
  })

  it('starts collapsed and expands on click to reveal the extra Judge text', () => {
    render(<GoalOutcomeRow outcome={outcome({ ending: 'met', criteria_total: 2, judge_reason: 'Both files read back correctly.' })} />)
    const row = screen.getByTestId('goal-outcome-line') as HTMLDetailsElement
    const detail = screen.getByTestId('goal-outcome-detail')
    expect(row.open).toBe(false)
    expect(detail).not.toBeVisible()

    fireEvent.click(row.querySelector('summary')!)

    expect(row.open).toBe(true)
    expect(detail).toBeVisible()
    expect(detail).toHaveTextContent('Judge: Both files read back correctly.')
  })
})
