// Real viewport hook and store. The browser edge moves scrollTop and
// delivers its notification separately; the HTTP edge records request starts.
import { act, fireEvent, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it } from 'vitest'
import { growth, rowHeight, startReaderJump, stopReaderJump } from '../../../tests/chat-history-paging/reader-jump'

afterEach(stopReaderJump)

type Reader = Awaited<ReturnType<typeof startReaderJump>>
const pressY = 180 // Within the fixture's right-hand scrollbar track.
const wheelNotch = 120 // A downward pixel-mode wheel turn; negative is upward.
const away = 2 * rowHeight // A real move away, but not near the older-page edge.
const lowerY = pressY + 32 // A downward release still within the modeled track.
const nearEndGap = 55 // The drag starts 55 px above the bottom.
const diagonal = { x: 80, y: 81 } // A diagonal wheel turn, in pixels.

const open = (options?: { controls?: boolean; hasOlder?: boolean }) => startReaderJump({ atEnd: true, following: true, ...options })
const input = async (send: () => void) => { await act(async () => { send() }) }

function pointer(reader: Reader, type: 'pointerdown' | 'pointerup' | 'pointercancel', y = pressY, target: HTMLElement = reader.region) {
  const right = reader.region.getBoundingClientRect().right
  const x = target === reader.region ? right - (reader.region.offsetWidth - reader.region.clientWidth) / 2 : right + 12
  return input(() => {
    fireEvent(target, new PointerEvent(type, {
      bubbles: true, cancelable: true, isPrimary: true, pointerId: 1, pointerType: 'mouse', button: 0,
      buttons: type === 'pointerdown' ? 1 : 0, clientX: x, clientY: y,
    }))
  })
}

const move = async (reader: Reader, top: number) => {
  reader.region.scrollTop = top
  expect(reader.region.scrollTop, 'fixture: the browser reached the intended position before notifying').toBe(top)
  await reader.notifyScroll()
}
const wheel = (target: HTMLElement, deltaY = wheelNotch, deltaX = 0, { buttons = 0 } = {}) =>
  input(() => { fireEvent.wheel(target, { deltaX, deltaY, buttons }) })
const key = (target: HTMLElement, name: string, repeat = false) => input(() => { fireEvent.keyDown(target, { key: name, repeat }) })

function stillReading(reader: Reader, reason: string, older = 0) {
  reader.expectReads({ latest: 0, older, reason })
  expect(reader.history().viewMode, reason).toBe('historical')
}

async function readingAtMiddle(reader: Reader) {
  await move(reader, Math.floor(reader.end / 2))
  expect(reader.history().viewMode, 'fixture: scrolling away pauses a chat that was following').toBe('historical')
}

async function readingAtEnd(reader: Reader) {
  await readingAtMiddle(reader)
  await move(reader, reader.end) // No wheel, key or thumb drag owns this movement.
  stillReading(reader, 'fixture: reaching the end without input still leaves the chat paused')
  reader.region.focus()
}

async function expectFollow(reader: Reader, reason: string) {
  reader.expectReads({ latest: 1, reason })
  expect(reader.history().requests.latest.status, `${reason}: the successful answer settled`).toBe('idle')
  expect(reader.history().viewMode, `${reason}: follow resumes after the fresh page`).toBe('latest')
}

async function shrinkUnderHeldThumb(reader: Reader) {
  const before = reader.end
  const drag = growth / 2 // The initial upward move is smaller than the shrink.
  await pointer(reader, 'pointerdown')
  await move(reader, before - drag)
  stillReading(reader, 'the first upward move pauses the chat without refreshing the newest page')
  const scrolls = reader.events().scroll

  reader.shrinkAndClamp(0) // The first row is above the view; native clamp has no event yet.
  expect(reader.end, 'fixture: the end moved up by exactly the shrink').toBe(before - growth)
  expect(reader.region.scrollTop, 'fixture: the new limit clamps the old scroll position').toBe(reader.end)
  await reader.redraw()
  expect(reader.region.scrollTop, 'redraw must preserve the reading anchor above the new end').toBe(before - drag - growth)
  expect(reader.events().scroll, 'fixture: redraw corrected the position before notification').toBe(scrolls)
  await reader.notifyScroll() // Deliver the correction's event first.
  expect(reader.region.scrollTop, 'the correction event does not apply the shrink again').toBe(before - drag - growth)

  await move(reader, reader.end) // Now the browser puts the still-held viewport on the end.
  expect(reader.events().scroll, 'fixture: correction and end each delivered exactly one scroll event').toBe(scrolls + 2)
  stillReading(reader, 'the browser reached the new end while the scrollbar was still held')
  await pointer(reader, 'pointerup', pressY - 3)
  stillReading(reader, 'an upward release after the browser reached the end does not resume following')
}

it('keeps reading when a redraw correction is followed by the browser reaching the end during a drag', async () => {
  await shrinkUnderHeldThumb(await open())
})

it('never carries an earlier downward wheel turn into a held drag through a redraw', async () => {
  const reader = await open()
  await wheel(reader.region)
  reader.expectReads({ latest: 0, reason: 'fixture: the pre-press wheel starts no read while already following' })
  await shrinkUnderHeldThumb(reader)
})

async function redrawToEnd(reader: Reader) {
  const end = reader.end
  const start = end - growth
  const index = Math.floor(start / rowHeight)
  const offset = index * rowHeight - start
  const last = reader.region.scrollHeight / rowHeight - 1
  reader.expectPlace(index, start, 'fixture: the reader starts one growth step above the end', offset)
  const before = reader.events()

  // Two growing rows above the anchor move it by twice the growth. A row
  // shrinking below it leaves only one growth step of extra total height (D8).
  reader.grow(0)
  reader.grow(1)
  reader.shrinkAndClamp(last)
  expect(reader.region.scrollTop, 'fixture: the browser has not clamped or moved the list').toBe(start)
  await reader.redraw()
  expect(reader.end, 'fixture: the new end grew by one step').toBe(end + growth)
  reader.expectPlace(index, end + growth, 'the redraw preserves the same row and offset and just reaches the new end', offset)
  expect(reader.events(), 'fixture: the app corrected the position before any scroll notification').toStrictEqual(before)
  await reader.notifyScroll()
  expect(reader.events(), 'fixture: only the correction notification arrived').toStrictEqual({ ...before, scroll: before.scroll + 1 })
  reader.expectPlace(index, end + growth, 'handling the correction still preserves the reader’s place', offset)
  return { index, offset }
}

it('keeps reading when only the chat moves during a thumb hold and release is two pixels above the press', async () => {
  const reader = await open()
  await move(reader, reader.end - growth)
  stillReading(reader, 'fixture: history is paused before the thumb press')
  await pointer(reader, 'pointerdown')
  const { index, offset } = await redrawToEnd(reader)
  stillReading(reader, 'the thumb is still held after the chat corrects its position')
  const before = reader.events()
  const correctedTop = reader.end
  await pointer(reader, 'pointerup', pressY - 2)
  expect(reader.events(), 'fixture: releasing the thumb does not move the list').toStrictEqual(before)
  stillReading(reader, 'a two-pixel upward release without reader scrolling must not fetch latest')
  reader.expectPlace(index, correctedTop, 'releasing without dragging keeps the same row and offset', offset)
})

it('keeps reading when a redraw reaches the end after a downward turn, then follows when the reader scrolls there', async () => {
  const reader = await open()
  await readingAtMiddle(reader)
  await wheel(reader.region)
  await move(reader, reader.end - growth)
  stillReading(reader, 'fixture: the reader scrolled down, but stopped above the end')

  await redrawToEnd(reader)
  stillReading(reader, 'a correction at the end must not reuse the earlier downward turn to fetch latest')

  const start = reader.end - growth
  await move(reader, start)
  await wheel(reader.region)
  expect(reader.region.scrollTop, 'fixture: the new wheel turn has not yet moved the list').toBe(start)
  stillReading(reader, 'a new downward turn alone above the end still does not fetch latest')
  await move(reader, reader.end)
  await expectFollow(reader, 'the reader’s own downward scroll to the same end fetches latest exactly once')
})

for (const { above, resumes } of [{ above: 2, resumes: true }, { above: 3, resumes: false }]) {
  it(resumes ? 'resumes on release two pixels above the press after dragging back to the end' :
    'keeps reading on release three pixels above the press even at the end', async () => {
    const reader = await open()
    await pointer(reader, 'pointerdown')
    await move(reader, reader.end - away)
    await move(reader, reader.end)
    stillReading(reader, 'dragging up and back to the end must not start a latest read while held')
    await pointer(reader, 'pointerup', pressY - above)
    if (resumes) await expectFollow(reader, 'release two pixels above the press permits exactly one latest read')
    else stillReading(reader, 'release three pixels above the press is not a return to the newest messages')
  })
}

it('starts exactly one fresh read on release after dragging down from the middle to the end', async () => {
  const reader = await open()
  await readingAtMiddle(reader)
  await pointer(reader, 'pointerdown')
  await move(reader, reader.end)
  stillReading(reader, 'reaching the end from the middle cannot read before release')
  await pointer(reader, 'pointerup', lowerY)
  await expectFollow(reader, 'downward release at the end requests exactly one latest page')
})

it('follows after a downward release even when the final scroll notification is late', async () => {
  const reader = await open()
  await readingAtMiddle(reader)
  await pointer(reader, 'pointerdown')
  await move(reader, reader.end - away / 2)
  const scrolls = reader.events().scroll
  reader.region.scrollTop = reader.end
  stillReading(reader, 'the final physical movement has yet to deliver either a release or a scroll notification')
  await pointer(reader, 'pointerup', lowerY)
  expect(reader.events().scroll, 'fixture: the release precedes the final scroll notification').toBe(scrolls)
  await reader.notifyScroll()
  await expectFollow(reader, 'the release and its delayed scroll notification together start exactly one latest read')
})

it('follows when the chat reaches the end only after a downward thumb release', async () => {
  const reader = await open()
  const start = reader.end - nearEndGap
  await move(reader, start)
  await pointer(reader, 'pointerdown')
  const before = reader.events().scroll
  await pointer(reader, 'pointerup', lowerY)
  expect(reader.region.scrollTop, 'fixture: the released list is still above the end').toBe(start)
  expect(reader.events().scroll, 'fixture: no final scroll notification has been delivered at release').toBe(before)
  stillReading(reader, 'releasing downward above the end does not yet start a latest read')
  await move(reader, reader.end)
  expect(reader.events().scroll, 'fixture: the late move delivered exactly one notification').toBe(before + 1)
  await expectFollow(reader, 'the late arrival at the end after downward release starts exactly one latest read')
})

for (const atEnd of [true, false]) {
  it(atEnd ? 'does not follow a downward wheel turn at the end while the thumb is held' :
    'does not follow when a held thumb reaches the end after a downward wheel turn', async () => {
    const reader = await open()
    if (atEnd) await readingAtEnd(reader)
    else await move(reader, reader.end - nearEndGap)
    await pointer(reader, 'pointerdown')
    try {
      const before = reader.events()
      await wheel(reader.region, wheelNotch, 0, { buttons: 1 }) // A pressed-button wheel cannot end the hold itself.
      expect(reader.events(), 'fixture: the wheel arrived with no outer scroll notification')
        .toStrictEqual({ wheel: before.wheel + 1, scroll: before.scroll })
      stillReading(reader, 'a downward wheel turn alone cannot start a latest read while the thumb is held')
      if (!atEnd) {
        await move(reader, reader.end)
        stillReading(reader, 'armed downward input cannot start a latest read when the still-held thumb reaches the end')
      }
    } finally { await pointer(reader, 'pointerup', pressY - 3) }
  })
}

it('discards the earlier downward wheel turn when the thumb is pressed and then cancelled', async () => {
  const reader = await open()
  await move(reader, reader.end - nearEndGap)
  await wheel(reader.region)
  stillReading(reader, 'a downward wheel turn above the end does not read before movement')
  await pointer(reader, 'pointerdown')
  await pointer(reader, 'pointercancel')
  stillReading(reader, 'press and cancellation start no latest read')
  await move(reader, reader.end)
  stillReading(reader, 'arrival after cancellation cannot use the earlier wheel turn to start a latest read')
})

const downwardInputs = [
  { name: 'a downward wheel turn', first: 'the first downward wheel turn', send: (el: HTMLElement) => wheel(el) },
  { name: 'the End key', first: 'the first End key press', send: (el: HTMLElement, repeat = false) => key(el, 'End', repeat) },
]

for (const { name, send } of downwardInputs) {
  it(`follows after ${name} at the very end even without a scroll notification`, async () => {
    const reader = await open()
    await readingAtEnd(reader)
    const before = reader.events().scroll
    await send(reader.region)
    expect(reader.events().scroll, 'fixture: the list could not scroll any further').toBe(before)
    await expectFollow(reader, `${name} at the end starts exactly one latest read without scrolling`)
  })

  it(`does not follow after ${name} at the loaded end of a chat opened in history`, async () => {
    // The fixture enters reading before mounting the viewport, with no transition out of follow mode.
    const reader = await startReaderJump({ atEnd: true, following: false })
    reader.region.focus()
    stillReading(reader, 'fixture: the viewport initially renders in history')
    expect(reader.region.scrollTop, 'fixture: the saved reading position is already at the loaded end').toBe(reader.end)
    const before = reader.events().scroll
    await send(reader.region)
    expect(reader.events().scroll, 'fixture: this input sent no scroll notification').toBe(before)
    stillReading(reader, `${name} cannot resume following when the viewport has never followed`)
  })
}

it('keeps the latest-read error and Retry available through repeated downward wheel turns', async () => {
  const reader = await open({ controls: true })
  await readingAtEnd(reader)
  const answer = reader.holdLatestAnswer()
  await input(() => { fireEvent.click(screen.getByRole('button', { name: 'Return to latest' })) })
  expect(reader.history().requests.latest.status, 'fixture: the explicit return started the read').toBe('loading')
  await answer(false)
  const failure = reader.history().requests.latest
  expect(failure.status, 'fixture: the existing latest read failed').toBe('error')
  const error = screen.getByRole('group', { name: 'Latest messages read' })
  expect(error).toHaveTextContent('Could not load latest messages.')
  expect(screen.getByRole('button', { name: 'Retry' })).toBeVisible()
  for (let turn = 0; turn < 3; turn++) await wheel(reader.region)
  reader.expectReads({ latest: 1, reason: 'three wheel turns leave the failed read for explicit Retry' })
  expect(reader.history().requests.latest, 'automatic input cannot replace the failure state').toStrictEqual(failure)
  expect(reader.history().viewMode, 'the failed request leaves the reader paused').toBe('historical')
  expect(error).toHaveTextContent('Could not load latest messages.')
  expect(screen.getByRole('button', { name: 'Retry' })).toBeEnabled()
})

for (const { role, label } of [{ role: 'button', label: 'Read more' }, { role: 'link', label: 'Read details' }]) {
  it(`does not follow when Space is pressed on a ${role} inside the chat`, async () => {
    const reader = await open()
    await readingAtEnd(reader)
    const control = screen.getByRole(role, { name: label })
    control.focus()
    expect(control, 'fixture: Space is aimed at the interactive child, not the list').toHaveFocus()
    await key(control, ' ')
    stillReading(reader, 'Space on an interactive child is not a request to return to the newest messages')
  })
}

for (const { first, send } of downwardInputs) {
  it(`ends a stale hold and follows on ${first} at the end`, async () => {
    const reader = await open()
    await readingAtEnd(reader)
    await pointer(reader, 'pointerdown') // The browser never delivers the corresponding release.
    stillReading(reader, 'the press at the end starts no latest read')
    const before = reader.events().scroll
    await send(reader.region)
    expect(reader.events().scroll, 'fixture: the recovery input produced no scroll notification').toBe(before)
    await expectFollow(reader, 'the very first downward input clears the missed release and still counts at the end')
  })
}

for (const { role, label } of [{ role: 'button', label: 'Read more' }, { role: 'link', label: 'Read details' }]) {
  it(`keeps reading when Space after Tab on a chat ${role} is followed by a held drag to the end`, async () => {
    const user = userEvent.setup()
    const reader = await open()
    const start = reader.end - nearEndGap
    await move(reader, start)
    stillReading(reader, 'fixture: the reader is paused a little above the end')
    const tabFrom = role === 'button' ? reader.region : screen.getByRole('button', { name: 'Read more' })
    tabFrom.focus()
    await pointer(reader, 'pointerdown')
    try {
      await user.tab()
      expect(screen.getByRole(role, { name: label }), 'fixture: Tab focused the control inside history').toHaveFocus()
      await user.keyboard(' ')
      expect(reader.region.scrollTop, 'fixture: Tab and Space have not moved the outer chat').toBe(start)
      stillReading(reader, 'Tab and Space on a chat control start no latest read')
      await move(reader, reader.end)
      stillReading(reader, 'Space on a chat control must not start a latest read when the still-held thumb reaches the end')
    } finally { await pointer(reader, 'pointerup', lowerY) }
  })
}

const staleHoldSignals: { name: string; send: (reader: Reader) => Promise<void>; followAfter?: boolean }[] = [
  { name: 'an upward wheel turn', send: reader => wheel(reader.region, -wheelNotch), followAfter: true },
  { name: 'a non-scrolling key', send: reader => key(reader.region, 'Escape'), followAfter: true },
  { name: 'a fresh press outside the list', send: reader => pointer(reader, 'pointerdown', pressY, document.body), followAfter: true },
  { name: 'a cancelled pointer', send: reader => pointer(reader, 'pointercancel') },
  { name: 'loss of focus', send: () => input(() => { fireEvent.blur(window) }) },
]

for (const { name, send, followAfter } of staleHoldSignals) {
  it(`ends a stale hold without reading after ${name}`, async () => {
    const reader = await open()
    await readingAtEnd(reader)
    await pointer(reader, 'pointerdown')
    await send(reader)
    stillReading(reader, `${name} clears the hold but cannot start a latest read`)
    await move(reader, reader.end - away)
    await move(reader, reader.end)
    stillReading(reader, 'later scrolling without input cannot be mistaken for the stale drag')
    if (followAfter) {
      await wheel(reader.region)
      await expectFollow(reader, 'a later intentional downward wheel turn is no longer blocked by the old hold')
    }
  })
}

for (const { name, endHold } of [
  { name: 'pointer cancellation', endHold: (reader: Reader) => pointer(reader, 'pointercancel') },
  { name: 'window blur', endHold: () => input(() => { fireEvent.blur(window) }) },
]) {
  it(`follows a downward wheel with the mouse button pressed after ${name}`, async () => {
    const reader = await open()
    await readingAtEnd(reader)
    await pointer(reader, 'pointerdown')
    const before = reader.events()
    await endHold(reader)
    stillReading(reader, `${name} itself starts no latest read`)
    // Do not let an unpressed wheel recover the hold and hide a broken ending signal.
    await wheel(reader.region, wheelNotch, 0, { buttons: 1 })
    expect(reader.events(), 'fixture: one wheel turn arrived without a scroll notification')
      .toStrictEqual({ wheel: before.wheel + 1, scroll: before.scroll })
    await expectFollow(reader, `${name} ended the hold before the still-pressed wheel arrived`)
  })
}

for (const { name, offset, follows } of [
  { name: 'follows an upward finger swipe at the end without a scroll notification', offset: -rowHeight / 2, follows: true },
  { name: 'keeps reading after a downward finger swipe at the end', offset: rowHeight / 2, follows: false },
]) {
  it(name, async () => {
    const reader = await open()
    await readingAtEnd(reader)
    const before = reader.events()
    await input(() => { fireEvent.touchStart(reader.region, { touches: [{ clientY: pressY }] }) })
    stillReading(reader, 'touching the viewport without a swipe does not start a latest read')
    await input(() => { fireEvent.touchMove(reader.region, { touches: [{ clientY: pressY + offset }] }) })
    expect(reader.events(), 'fixture: the touch swipe sent neither a wheel nor a scroll notification').toStrictEqual(before)
    expect(reader.region.scrollTop, 'fixture: the viewport cannot move below the chat end').toBe(reader.end)
    if (follows) await expectFollow(reader, 'one upward finger swipe at the end starts exactly one latest read')
    else stillReading(reader, 'a downward finger swipe is not input to follow the latest messages')
  })
}

it('keeps reading on a thumb press and release with no movement at the end', async () => {
  const reader = await open()
  await readingAtEnd(reader)
  const before = reader.events().scroll
  await pointer(reader, 'pointerdown')
  await pointer(reader, 'pointerup')
  expect(reader.events().scroll, 'fixture: the click did not move the list').toBe(before)
  stillReading(reader, 'clicking the thumb without scrolling cannot resume following')
})

it('does not reload an already following chat on a downward wheel turn at the end', async () => {
  const reader = await open()
  expect(reader.region.scrollTop, 'fixture: the following chat is at the end').toBe(reader.end)
  await wheel(reader.region)
  reader.expectReads({ latest: 0, reason: 'an already following chat does not need another latest read' })
  expect(reader.history().viewMode).toBe('latest')
})

it('ignores sideways wheel input and wheel input in a scrollable code block or table', async () => {
  const reader = await open()
  await readingAtEnd(reader)
  await wheel(reader.region, 0, wheelNotch)
  stillReading(reader, 'a purely sideways wheel turn is not downward reader intent')
  for (const id of ['scrolling-code', 'scrolling-table']) {
    const nested = screen.getByTestId(id)
    expect(nested.scrollHeight - nested.clientHeight, `${id} has a vertical range of its own`).toBe(120)
    expect(nested.scrollWidth - nested.clientWidth, `${id} has a horizontal range of its own`).toBe(360)
    await wheel(nested.querySelector('code, td')!)
    stillReading(reader, `downward input in the nested ${id} is not input on the message list itself`)
  }
})

for (const { name, send } of downwardInputs) {
  it(`starts only one latest read for repeated events from ${name}`, async () => {
    const reader = await open()
    await readingAtEnd(reader)
    const answer = reader.holdLatestAnswer()
    const before = reader.events().scroll
    await send(reader.region)
    reader.expectReads({ latest: 1, reason: 'the first event at the end starts the latest read' })
    expect(reader.history().requests.latest.status, 'the response remains pending across the input burst').toBe('loading')
    for (let repeats = 0; repeats < 4; repeats++) await send(reader.region, true)
    expect(reader.events().scroll, 'fixture: no event in the burst moved the list').toBe(before)
    reader.expectReads({ latest: 1, reason: 'repeat inputs cannot start a second still-pending latest read' })
    await answer()
    await expectFollow(reader, 'exactly one successful reply completes the burst')
  })
}

function sidewaysTable() {
  const box = screen.getByTestId('sideways-table')
  const cell = screen.getByRole('cell', { name: 'Wide saved table' })
  const { overflowX, overflowY } = getComputedStyle(box)
  const horizontalRange = box.scrollWidth - box.clientWidth
  expect({ overflowX, overflowY, horizontalRange, verticalRange: box.scrollHeight - box.clientHeight },
    'fixture: the nested table can scroll only sideways').toStrictEqual({ overflowX: 'auto', overflowY: 'hidden', horizontalRange: 360, verticalRange: 0 })
  expect(box.contains(cell), 'fixture: the wheel target is inside the sideways box').toBe(true)
  return { box, cell, horizontalRange }
}

for (const { name, dx, dy, atRightEdge, follows } of [
  { name: 'keeps reading when a diagonal turn can scroll the sideways-only table', dx: diagonal.x, dy: diagonal.y, atRightEdge: false, follows: false },
  { name: 'follows a purely vertical turn over the sideways-only table', dx: 0, dy: wheelNotch, atRightEdge: false, follows: true },
  { name: 'follows a diagonal turn when the sideways-only table is already at its right edge', dx: diagonal.x, dy: diagonal.y, atRightEdge: true, follows: true },
]) {
  it(`${name} at the end of chat`, async () => {
    const reader = await open()
    await readingAtEnd(reader)
    const { box, cell, horizontalRange } = sidewaysTable()
    box.scrollLeft = atRightEdge ? horizontalRange : 0
    expect(horizontalRange - box.scrollLeft, 'fixture: the room on the side requested by the wheel').toBe(atRightEdge ? 0 : horizontalRange)
    const start = reader.events()
    await wheel(cell, dy, dx)
    // jsdom does not apply wheel movement; model the native inner movement only.
    box.scrollLeft = Math.min(horizontalRange, box.scrollLeft + dx)
    expect(box.scrollLeft, 'fixture: only available sideways movement is applied').toBe(atRightEdge ? horizontalRange : dx)
    expect(reader.events(), 'fixture: one wheel event reached chat without an outer scroll event')
      .toStrictEqual({ scroll: start.scroll, wheel: start.wheel + 1 })
    expect(reader.region.scrollTop, 'fixture: the outer chat remained at its end').toBe(reader.end)
    if (follows) await expectFollow(reader, name)
    else stillReading(reader, 'a diagonal turn that moves the table sideways must not start a latest read at an unchanged chat end')
  })
}

it('follows a diagonal turn over the sideways-only table when the chat actually reaches its end', async () => {
  const reader = await open()
  const start = reader.end - nearEndGap
  await move(reader, start)
  const { box, cell, horizontalRange } = sidewaysTable()
  expect(box.scrollLeft, 'fixture: the table starts at its left edge').toBe(0)
  expect(horizontalRange, 'fixture: the table has room for the horizontal part of the turn').toBeGreaterThanOrEqual(diagonal.x)
  await wheel(cell, diagonal.y, diagonal.x)
  box.scrollLeft = diagonal.x
  expect(reader.region.scrollTop, 'fixture: only the inner box has moved so far').toBe(start)
  stillReading(reader, 'the diagonal turn alone does not read before the outer chat moves')
  await move(reader, reader.end)
  await expectFollow(reader, 'the outer chat reaching its end on the turn starts exactly one latest read')
})

it('keeps reading when Tab reveals a chat control after a sideways table turn, then follows a new downward turn', async () => {
  const user = userEvent.setup()
  const reader = await open()
  const start = reader.end - 40 // The gap in the focus-scroll sequence.
  await move(reader, start)
  reader.region.focus()
  stillReading(reader, 'fixture: the reader is paused above the end before the table turn')
  const { box, cell, horizontalRange } = sidewaysTable()
  expect(box.scrollLeft, 'fixture: the table starts at its left edge').toBe(0)
  expect(horizontalRange, 'fixture: the table has room for all the sideways movement').toBeGreaterThanOrEqual(diagonal.x)
  const before = reader.events()
  await wheel(cell, diagonal.y, diagonal.x)
  box.scrollLeft = diagonal.x // Model only the inner movement from this wheel turn.
  expect(box.scrollLeft, 'fixture: the table consumed the sideways movement').toBe(diagonal.x)
  expect(reader.region.scrollTop, 'fixture: the diagonal turn did not move the chat').toBe(start)
  expect(reader.events(), 'fixture: the single wheel event produced no outer scroll notification')
    .toStrictEqual({ wheel: before.wheel + 1, scroll: before.scroll })
  stillReading(reader, 'the inner-only turn starts no latest read')

  await user.tab()
  expect(screen.getByRole('button', { name: 'Read more' }), 'fixture: Tab focused the button inside history').toHaveFocus()
  await move(reader, reader.end) // Model the browser revealing the focused button after Tab.
  stillReading(reader, 'a focus scroll after Tab must not reuse sideways wheel intent to start a latest read')

  const atEnd = reader.events().scroll
  await wheel(reader.region)
  expect(reader.events().scroll, 'fixture: the new downward turn at the end needs no scroll notification').toBe(atEnd)
  await expectFollow(reader, 'a fresh downward turn after the focus scroll starts exactly one latest read')
})

it('clears the blank room at the start without ending the hold or fetching latest', async () => {
  const reader = await open()
  await pointer(reader, 'pointerdown')
  await move(reader, 0)
  const content = reader.region.querySelector<HTMLElement>('[data-history-content]')!
  // Model the temporary space a live reply can leave above the first row at
  // the top edge (D8 signed layout correction). The reader is asking for the
  // start, not asking to keep that correction or to return to the newest row.
  const blankRoom = `${rowHeight}px`
  content.style.marginTop = blankRoom
  expect(content.style.marginTop, 'fixture: temporary room exists before the upward request').toBe(blankRoom)
  const before = reader.events()
  await wheel(reader.region, -wheelNotch, 0, { buttons: 1 })
  expect(reader.events(), 'the reader asked to go up but there was no scroll event')
    .toStrictEqual({ wheel: before.wheel + 1, scroll: before.scroll })
  expect(content.style.marginTop, 'asking for the start removes the temporary blank room').toBe('')
  expect(reader.region.scrollTop, 'the reader stays at the start').toBe(0)
  stillReading(reader, 'asking for the start never reads the newest page')

  // D8: position changes during historical reading are not permission to
  // follow latest. Exercise both ways the app observes the transient end.
  await wheel(reader.region, wheelNotch, 0, { buttons: 1 })
  await move(reader, reader.end)
  stillReading(reader, 'arrival at the end must not fetch latest during the same hold')
  await wheel(reader.region, wheelNotch, 0, { buttons: 1 })
  stillReading(reader, 'pressed-button input at the end is still part of the hold')
  await pointer(reader, 'pointerup', pressY - 3)
  stillReading(reader, 'an upward release is not a request for the newest page')
})

it('loads earlier messages near the top while the thumb is held without pulling the reader to the end', async () => {
  const reader = await open({ hasOlder: true })
  await pointer(reader, 'pointerdown')
  await readingAtMiddle(reader)
  reader.showDocument() // Let the real near-edge paging work; no opening/visibility event is sent.
  await move(reader, rowHeight)
  stillReading(reader, 'the held thumb near the top starts an older read, not a latest read', 1)
  expect(reader.history().requests.older.status, 'the first older answer is still withheld').toBe('loading')
  await reader.answerOlder()
  reader.expectPrependedPage()
  expect(reader.history().requests.older.status, 'the older read settled successfully').toBe('idle')
  expect(reader.end - reader.region.scrollTop, 'the older page never pulls the reader to the end').toBeGreaterThan(rowHeight)
  stillReading(reader, 'older messages joined the list while the thumb remained held', 1)
  await pointer(reader, 'pointerup', pressY - away / 2)
  stillReading(reader, 'upward release after earlier messages arrive cannot request latest', 1)
})
