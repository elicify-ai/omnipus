/**
 * #2066 (visual audit F73): the Week/Day "No scheduled items" note must never
 * sit on top of the hour labels. Before the fix the note was an absolutely
 * positioned overlay (`inset: 0`, centred) over the WHOLE calendar, time axis
 * included, so at 768px it hid "1:00 PM" and at 375px it cut "10:00 AM" to
 * "10:0".
 *
 * jsdom cannot lay FullCalendar out, so FullCalendar itself is replaced by a
 * stub at the module boundary. What jsdom CAN pin is the structure that makes
 * an overlap impossible at any width: the note is a normal-flow block placed
 * BEFORE the grid area, never inside it and never absolutely positioned. The
 * pixel check (no hour label covered at 375 / 768 / 1280) is a hands-on UAT
 * row.
 */

import { describe, it, expect, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import type { CalendarApiRef } from './types'

vi.mock('@fullcalendar/react', () => ({
  // React 19 passes `ref` as an ordinary prop to a function component; the
  // stub ignores it, so the test's own ref object below keeps its fake API.
  default: () => <div data-testid="fc-stub" />,
}))

import { FullCalendarView } from './FullCalendarView'

const NOTE_TEXT = /No scheduled items/

// Required callbacks the note tests never exercise.
const handlers = {
  onEventDrop: () => {},
  onEventClick: () => {},
  onDateClick: () => {},
  onDateSelect: () => {},
}

function fakeCalendarRef(updateSize: () => void): CalendarApiRef {
  return { current: { getApi: () => ({ updateSize }) } } as unknown as CalendarApiRef
}

function renderView(props: { isEmpty: boolean; isLoading?: boolean; updateSize?: () => void }) {
  const updateSize = props.updateSize ?? vi.fn()
  const calendarRef = fakeCalendarRef(updateSize)
  const utils = render(
    <FullCalendarView
      {...handlers}
      events={[]}
      calendarRef={calendarRef}
      isEmpty={props.isEmpty}
      isLoading={props.isLoading ?? false}
    />,
  )
  return { ...utils, calendarRef, updateSize }
}

/** True when the element or any ancestor up to (not including) `stop` is an overlay. */
function isInsideOverlay(el: HTMLElement, stop: HTMLElement): boolean {
  let node: HTMLElement | null = el
  while (node && node !== stop) {
    const cls = node.getAttribute('class') ?? ''
    if (node.style.position === 'absolute' || node.style.position === 'fixed') return true
    if (/(^|\s)(absolute|fixed|inset-0)(\s|$)/.test(cls)) return true
    node = node.parentElement
  }
  return false
}

describe('FullCalendarView empty note (#2066 / F73)', () => {
  it('renders the note as a normal-flow block before the grid, never as an overlay on the grid', () => {
    const { container } = renderView({ isEmpty: true })
    const note = screen.getByText(NOTE_TEXT)
    const grid = screen.getByTestId('fc-stub')
    const wrapper = container.firstElementChild as HTMLElement

    // The note is not positioned on top of anything.
    expect(isInsideOverlay(note, wrapper)).toBe(false)
    // The note does not live inside the grid's own area (the stub's parent
    // is the box FullCalendar sizes itself to — time axis included).
    const gridArea = grid.parentElement as HTMLElement
    expect(gridArea.contains(note)).toBe(false)
    // It comes BEFORE the grid in document order, so it stacks above it.
    expect(note.compareDocumentPosition(grid) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  })

  it('keeps the existing loading-vs-empty contract: no note while loading, none when not empty', () => {
    const { rerender, calendarRef } = renderView({ isEmpty: true, isLoading: true })
    expect(screen.queryByText(NOTE_TEXT)).toBeNull()
    rerender(<FullCalendarView {...handlers} events={[]} calendarRef={calendarRef} isEmpty={false} isLoading={false} />)
    expect(screen.queryByText(NOTE_TEXT)).toBeNull()
  })

  it('asks FullCalendar to re-measure when the note appears or disappears (the grid height changes)', () => {
    // FullCalendar v6 only re-measures on window resize; without this the
    // grid would keep its old height and overflow by the note's height.
    const updateSize = vi.fn()
    const { rerender, calendarRef } = renderView({ isEmpty: false, updateSize })
    updateSize.mockClear()
    rerender(<FullCalendarView {...handlers} events={[]} calendarRef={calendarRef} isEmpty={true} isLoading={false} />)
    expect(updateSize).toHaveBeenCalledTimes(1)
    rerender(<FullCalendarView {...handlers} events={[]} calendarRef={calendarRef} isEmpty={false} isLoading={false} />)
    expect(updateSize).toHaveBeenCalledTimes(2)
  })
})
