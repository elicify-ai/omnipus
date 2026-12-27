import { afterEach, expect, it } from 'vitest'
import { initialRow, rowHeight, growth, startReaderJump, stopReaderJump } from '../../../tests/chat-history-paging/reader-jump'

afterEach(stopReaderJump)

// Move to an older row outside the original drawn window. Neither the old row
// nor a redraw of the old window supplies any text at the new viewport yet.
const destination = 12
const target = destination * rowHeight
const destinationRange = [destination - 2, destination + 7] as const
const between = destination + 4

it('keeps a no-wheel jump when a redraw still draws the previous reading row', async () => {
  const reader = await startReaderJump()
  const old = reader.row(initialRow)
  expect(old, 'setup: the previous reading row is drawn').not.toBeNull()
  expect(reader.row(destination), 'setup: the destination is outside the previous drawn range').toBeNull()

  reader.region.scrollTop = target
  await reader.redraw()
  expect(reader.row(initialRow), 'the redraw still contains the original row node').toBe(old)
  expect(reader.region.scrollTop, 'a neutral redraw did not physically change the jump').toBe(target)
  expect(reader.events(), 'the redraw preceded the scroll notification, with no wheel').toStrictEqual({ scroll: 0, wheel: 0 })
  await reader.notifyScroll()

  // The new range brings a larger row into layout below the new visible band.
  // Its extra height belongs above the old reading row, not above the new one.
  reader.grow(between)
  await reader.redraw(destinationRange)
  expect(reader.row(initialRow), 'the new range no longer draws the old row').toBeNull()
  expect(reader.events(), 'the only input notification was the non-wheel scroll').toStrictEqual({ scroll: 1, wheel: 0 })
  reader.expectOnePage()
  reader.expectPlace(destination, target, 'the no-wheel jump keeps the requested row and offset after its new range draws')
})

it('holds the new reading row after a no-wheel jump redraw removes the previous row', async () => {
  const reader = await startReaderJump()
  expect(reader.row(initialRow), 'setup: the previous reading row is drawn').not.toBeNull()
  expect(reader.row(destination), 'setup: the destination was previously undrawn').toBeNull()

  reader.region.scrollTop = target
  expect(reader.region.scrollTop, 'the browser reached the requested position before redrawing').toBe(target)
  // The new drawn range is committed before the scroll notification this time.
  // It measures a larger row below the destination; that must not pull the
  // reader toward the old, no-longer-drawn row even for a single layout pass.
  reader.grow(between)
  await reader.redraw(destinationRange)
  expect(reader.row(initialRow), 'the redraw has already removed the previous row').toBeNull()
  expect(reader.events(), 'the new window committed before any wheel or scroll notification').toStrictEqual({ scroll: 0, wheel: 0 })
  await reader.notifyScroll()
  expect(reader.events(), 'the only input notification was the non-wheel scroll').toStrictEqual({ scroll: 1, wheel: 0 })
  reader.expectOnePage()
  reader.expectPlace(destination, target, 'the no-wheel jump selects the new row after the old row is removed')

  reader.grow(destination - 1)
  await reader.redraw(destinationRange)
  reader.expectPlace(destination, target + growth, 'growth above the chosen row is compensated by its exact height')
  await reader.notifyScroll()
  await reader.redraw(destinationRange)
  reader.expectPlace(destination, target + growth, 'the correction notification never applies that growth twice')
  reader.expectOnePage()
})

it('holds the jumped-to text through growth above it before the scroll notification', async () => {
  const reader = await startReaderJump()
  reader.expectPlace(initialRow, initialRow * rowHeight, 'setup: the reader starts at the old saved line')
  expect(reader.row(destination), 'setup: the destination is not drawn yet').toBeNull()
  expect(initialRow * rowHeight - target, 'setup: the jump spans more than one screen').toBeGreaterThan(reader.region.clientHeight)

  reader.region.scrollTop = target
  await reader.redraw(destinationRange)
  expect(reader.row(initialRow), 'the destination redraw has removed the previous row').toBeNull()
  expect(reader.events(), 'the destination redraw preceded all input notifications').toStrictEqual({ scroll: 0, wheel: 0 })
  reader.expectPlace(destination, target, 'the first redraw puts the chosen saved text at the top')

  reader.grow(destination - 1)
  await reader.redraw(destinationRange)
  expect(reader.events(), 'growth directly above the destination redraws before the scroll notification').toStrictEqual({ scroll: 0, wheel: 0 })
  reader.expectPlace(destination, target + growth, 'before the scroll notification, growth above the jump keeps the chosen text at the top')

  await reader.notifyScroll()
  expect(reader.events(), 'only the delayed scroll was delivered, without a wheel').toStrictEqual({ scroll: 1, wheel: 0 })
  reader.expectPlace(destination, target + growth, 'delivering the scroll notification does not move the saved line')
  await reader.redraw(destinationRange)
  reader.expectPlace(destination, target + growth, 'the next redraw does not apply the growth twice')
  reader.expectOnePage()
})
