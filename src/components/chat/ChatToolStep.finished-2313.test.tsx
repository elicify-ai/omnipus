import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'
import type { ToolCall } from '@/lib/api'
import { groupToolSteps, stepCallSpan, type StepRow, type UnloadedReplyEdges } from './tools/ChatToolStep'

// The Step itself, from the rows a reply hands it. The row node is a stand-in;
// the store, history and row components are covered by the sibling files.
const MOVE = 'Move the imported documents under the client project'
const CHECK = 'Check the list of documents'

/** A point in time, in milliseconds after one fixed start. */
const at = (ms: number) => new Date(Date.parse('2026-12-29T10:00:00.000Z') + ms).toISOString()

// not-wire-format: test-only description of one call
interface Fixture extends Partial<Pick<ToolCall, 'tool' | 'status' | 'started_at' | 'duration_ms' | 'activity_description' | 'error'>> {
  key?: string
}

function row({ key = 'call', tool = 'recall_memory', status = 'success', started_at, duration_ms, activity_description, error }: Fixture): StepRow {
  return {
    key,
    node: <div>{`row ${key}`}</div>,
    call: {
      tool, activityDescription: activity_description, span: stepCallSpan({ status, started_at, duration_ms }),
      running: status === 'running', failed: status === 'error', error, result: undefined,
    },
  }
}

const text = (key: string): StepRow => ({ key, node: <p>{`text ${key}`}</p> })

/** The full text of every Step line, top to bottom. */
function renderLines(rows: (StepRow | null)[], unloaded?: UnloadedReplyEdges) {
  render(<>{groupToolSteps([rows], unloaded)[0]}</>)
  return screen.getAllByRole('button').map((button) => button.textContent)
}

describe('#2313: the collapsed line of a finished Step', () => {
  it('shows the description and the time of a single action', () => {
    renderLines([row({ activity_description: MOVE, started_at: at(0), duration_ms: 6200 })])
    expect(screen.getByRole('button')).toHaveAccessibleName(`Step · ${MOVE} · 6.2s`)
  })

  it('shows the last action and counts the others', () => {
    expect(renderLines([
      row({ key: 'a', activity_description: 'Read the folder' }),
      row({ key: 'b', activity_description: MOVE }),
      row({ key: 'c', activity_description: CHECK }),
    ])).toEqual([`Step · ${CHECK} +2 more`])
  })

  it('counts one call once when it is listed twice', () => {
    expect(renderLines([
      row({ key: 'a', activity_description: MOVE }),
      row({ key: 'b', activity_description: CHECK }),
      row({ key: 'b', activity_description: CHECK }),
    ])).toEqual([`Step · ${CHECK} +1 more`])
  })

  it.each([undefined, '', '   '])('uses the readable tool name of the last action when its description is %j', (activity_description) => {
    expect(renderLines([
      row({ key: 'a', activity_description: MOVE }),
      row({ key: 'b', tool: 'get_usage', activity_description }),
    ])).toEqual(['Step · Get token usage +1 more'])
  })

  it('keeps the count when a long description is cut to 80 characters', () => {
    expect(renderLines([row({ key: 'a' }), row({ key: 'b', activity_description: 'd'.repeat(80) })]))
      .toEqual([`Step · ${'d'.repeat(72)} +1 more`])
  })

  it('still names the first running action, without a time, while another one is finished', () => {
    expect(renderLines([
      row({ key: 'a', activity_description: CHECK, started_at: at(0), duration_ms: 500 }),
      row({ key: 'b', status: 'running', activity_description: MOVE, started_at: at(500) }),
    ])).toEqual([`Step · ${MOVE}`])
  })
})

describe('#2313 AC-9: the time of a finished Step', () => {
  const lines = (...calls: Fixture[]) =>
    renderLines(calls.map((call, index) => row({ key: `call-${index}`, activity_description: MOVE, ...call })))

  it('runs from the earliest start to the latest end, not the sum, for overlapping actions', () => {
    expect(lines({ started_at: at(100), duration_ms: 40 }, { started_at: at(120), duration_ms: 60 }))
      .toEqual([`Step · ${MOVE} +1 more · 80ms`])
  })

  it('uses the latest end even when the last action ended earlier', () => {
    expect(lines({ started_at: at(0), duration_ms: 6200 }, { started_at: at(1000), duration_ms: 200 }))
      .toEqual([`Step · ${MOVE} +1 more · 6.2s`])
  })

  it('includes the wait between two actions', () => {
    expect(lines({ started_at: at(0), duration_ms: 100 }, { started_at: at(900), duration_ms: 100 }))
      .toEqual([`Step · ${MOVE} +1 more · 1.0s`])
  })

  it.each([undefined, 0])('shows "<1 ms" when the only finished action has a start and duration %j', (duration_ms) => {
    expect(lines({ started_at: at(0), duration_ms })).toEqual([`Step · ${MOVE} · <1 ms`])
  })

  it('treats a finished action without a duration as known among others', () => {
    expect(lines({ started_at: at(0) }, { started_at: at(50), duration_ms: 30 }))
      .toEqual([`Step · ${MOVE} +1 more · 80ms`])
  })

  it.each<[string, Fixture]>([
    ['has no start', { duration_ms: 40 }],
    ['has neither start nor duration', {}],
    ['has an unreadable start', { started_at: 'unknown', duration_ms: 40 }],
    ['was cancelled', { status: 'cancelled', started_at: at(0), duration_ms: 40 }],
  ])('shows no time at all when one action %s', (_, unknown) => {
    expect(lines({ started_at: at(0), duration_ms: 500 }, unknown)).toEqual([`Step · ${MOVE} +1 more`])
  })

  it('shows no time for a Step that was stopped', () => {
    expect(lines({ status: 'cancelled', started_at: at(0), duration_ms: 1500 })).toEqual([`Step · ${MOVE}`])
  })
})

describe('#2313 AC-2: a failed Step', () => {
  it('says only that it failed and how long it took, and gives the reason after opening', async () => {
    renderLines([
      row({ key: 'a', activity_description: CHECK, started_at: at(0), duration_ms: 200 }),
      row({ key: 'b', status: 'error', error: 'The folder is missing.', activity_description: MOVE, started_at: at(200), duration_ms: 800 }),
    ])
    const step = screen.getByRole('button')
    expect(step).toHaveAccessibleName('Step failed · 1.0s')
    expect(screen.queryByText('The folder is missing.')).not.toBeInTheDocument()

    await userEvent.setup().click(step)
    expect(screen.getByText('The folder is missing.')).toBeVisible()
    expect(step).toHaveAccessibleName('Step failed · 1.0s')
  })

  it('shows no time while another action still runs', () => {
    expect(renderLines([
      row({ key: 'a', status: 'error', started_at: at(0), duration_ms: 200 }),
      row({ key: 'b', status: 'running', started_at: at(0) }),
    ])).toEqual(['Step failed'])
  })
})

describe('#2313 AC-1/7/8: a Step at the edge of the loaded history', () => {
  const pair = (name: string) => [
    row({ key: `${name}-1`, activity_description: MOVE, started_at: at(0), duration_ms: 1000 }),
    row({ key: `${name}-2`, activity_description: CHECK, started_at: at(1000), duration_ms: 1000 }),
  ]
  const COMPLETE = `Step · ${CHECK} +1 more · 2.0s`
  const PARTIAL = `Step · ${CHECK}`

  it.each<[string, UnloadedReplyEdges, string[]]>([
    ['nothing is unloaded', {}, [COMPLETE, COMPLETE]],
    ['earlier history is unloaded', { earlier: true }, [PARTIAL, COMPLETE]],
    ['later history is unloaded', { later: true }, [COMPLETE, PARTIAL]],
  ])('claims count and time only where they are complete when %s', (_, unloaded, expected) => {
    // The hidden first row does not prove where the Step begins.
    expect(renderLines([null, ...pair('first'), text('between'), ...pair('last')], unloaded)).toEqual(expected)
  })

  it('knows a Step is complete when text stands on both sides', () => {
    expect(renderLines([text('before'), ...pair('only'), text('after')], { earlier: true, later: true })).toEqual([COMPLETE])
  })
})
