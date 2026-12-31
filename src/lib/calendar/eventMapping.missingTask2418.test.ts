/**
 * RED tests for issue #2418 — Calendar leaves out scheduled tasks over 200
 * tasks: occurrence dates for tasks missing from the loaded task list.
 *
 * Specification:
 *   - Issue #2418: "If a date arrives without its task ... the Calendar says
 *     so"; "mapToCalendarEvents drops every date whose task is not in the
 *     loaded list, silently."
 *   - Chief Architect decision, 2026-12-30 08:31Z: "`mapToCalendarEvents`
 *     reports dates that arrive without their task".
 *
 * Shape proposed here (the decision does not fix the report shape — see
 * RED-REPORT-1450.md Q1): an optional fifth parameter
 *   onMissingTask?: (taskId: string) => void
 * called once per occurrence set whose `task_id` has no matching task in
 * `tasks`. This is additive: every existing 2/3/4-argument call site is
 * unchanged.
 *
 * On release 1cc341668a the extra argument is ignored and the callback is
 * never called, so the report assertions fail with expected vs actual
 * (the no-phantom-event assertions already hold and stay green).
 */
import { describe, it, expect } from 'vitest'
import type { EventInput } from '@fullcalendar/core'
import { mapToCalendarEvents } from './eventMapping'
import type { Task } from '@/lib/api'
import type { TaskOccurrenceSet } from '@/lib/api/generated/openapi-types'

type MapWithMissingReport = (
  tasks: Task[],
  occurrenceSets?: TaskOccurrenceSet[],
  fallbackTruncationMarkerMs?: number,
  nowMs?: number,
  onMissingTask?: (taskId: string) => void,
) => EventInput[]

const mapWithReport = mapToCalendarEvents as unknown as MapWithMissingReport

const NOW_MS = new Date(2026, 4, 1).getTime() // before every future instant used below

function makeTask2418(overrides: Partial<Task> = {}): Task {
  return {
    id: 'known-task-2418',
    title: 'Known scheduled task',
    action: 'llm',
    status: 'next',
    priority: 3,
    workspace_id: 'ws-2418',
    surface: 'user',
    ...overrides,
  } as Task
}

function makeOccurrenceSet2418(overrides: Partial<TaskOccurrenceSet> = {}): TaskOccurrenceSet {
  return {
    task_id: 'ghost-task-2418',
    occurrences_ms: [],
    day_buckets: [],
    truncated: false,
    ...overrides,
  }
}

describe('mapToCalendarEvents — missing task report (#2418)', () => {
  it('reports a date set whose task is missing and draws no phantom event', () => {
    const instant = new Date(2026, 5, 1, 9, 0, 0).getTime()
    const missingTaskSet = makeOccurrenceSet2418({
      task_id: 'ghost-task-2418',
      occurrences_ms: [instant, instant + 7 * 24 * 60 * 60 * 1000],
      day_buckets: [
        {
          day_start_ms: new Date(2026, 5, 1).getTime(),
          day_end_ms: new Date(2026, 5, 2).getTime(),
          count: 1,
          interval_ms: null,
          first_ms: instant,
        },
      ],
      truncated: true,
    })

    const reported: string[] = []
    const events = mapWithReport([], [missingTaskSet], NOW_MS, NOW_MS, (taskId) => {
      reported.push(taskId)
    })

    // No phantom event: a missing parent must never render occurrence chips,
    // aggregated buckets or a "More not shown" marker.
    expect(events).toEqual([])
    // Visibility: the dropped dates are reported instead of silently lost.
    expect(reported).toEqual(['ghost-task-2418'])
  })

  it('reports only the missing task; a set whose task is present still renders', () => {
    const task = makeTask2418()
    const instant = new Date(2026, 5, 8, 9, 0, 0).getTime()
    const knownSet = makeOccurrenceSet2418({
      task_id: task.id,
      occurrences_ms: [instant],
    })
    const missingSet = makeOccurrenceSet2418({
      task_id: 'ghost-task-2418',
      occurrences_ms: [instant],
    })

    const reported: string[] = []
    const events = mapWithReport([task], [knownSet, missingSet], NOW_MS, NOW_MS, (taskId) => {
      reported.push(taskId)
    })

    expect(events).toHaveLength(1)
    expect(events[0].id).toBe(`task:${task.id}:occurrence:${instant}`)
    expect(events[0].extendedProps?.kind).toBe('task-occurrence')
    expect(events[0].extendedProps?.taskId).toBe(task.id)
    expect(reported).toEqual(['ghost-task-2418'])
  })

  it('does not report when every occurrence set has its task', () => {
    const task = makeTask2418()
    const instant = new Date(2026, 5, 15, 9, 0, 0).getTime()
    const set = makeOccurrenceSet2418({ task_id: task.id, occurrences_ms: [instant] })

    const reported: string[] = []
    const events = mapWithReport([task], [set], NOW_MS, NOW_MS, (taskId) => {
      reported.push(taskId)
    })

    expect(events).toHaveLength(1)
    expect(reported).toEqual([])
  })
})
