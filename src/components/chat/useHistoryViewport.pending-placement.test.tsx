import { afterEach, expect, it } from 'vitest'
import { growth, initialRow, rowHeight, startReaderJump, stopReaderJump } from '../../../tests/chat-history-paging/reader-jump'

afterEach(stopReaderJump)

it('counts one end clamp across repeated redraws while the saved row is not drawn', async () => {
  const reader = await startReaderJump({ atEnd: true })
  // 40 rows, with the last three filling the 240px viewport.
  const count = 40
  const heldRow = count - 3
  const oldEnd = heldRow * rowHeight
  const newEnd = oldEnd - growth
  const afterHeld = [heldRow + 1, count] as const
  const endGap = () => reader.region.scrollHeight - reader.region.clientHeight - reader.region.scrollTop
  expect(reader.region.clientHeight, 'setup: three rows fit in the viewport').toBe(3 * rowHeight)
  expect(endGap(), 'setup: the historical reader is at the physical end').toBe(0)
  expect(reader.row(heldRow - 1)!.getBoundingClientRect().height, 'setup: the row about to shrink is drawn at its specified height').toBe(rowHeight)

  // Removing 24px immediately above the held row moves both its estimated
  // prefix and the browser's end up by 24px. No scroll notification has run.
  reader.shrinkAndClamp(heldRow - 1)
  expect(reader.region.scrollTop, 'the browser itself imposed exactly one clamp').toBe(newEnd)
  for (const phase of ['clamp redraw', 'first neutral redraw', 'second neutral redraw']) {
    await reader.redraw(afterHeld)
    expect(reader.row(heldRow), `${phase}: the held source has no drawn row`).toBeNull()
    expect(endGap(), `${phase}: the reading place is still at the physical end`).toBe(0)
    reader.expectPlace(heldRow + 1, newEnd, `${phase}: the next saved row stays one row below the held line`, rowHeight)
    expect(reader.events(), `${phase}: no wheel or scroll notification could move the reader`).toStrictEqual({ scroll: 0, wheel: 0 })
  }

  // Growth BELOW the held line gives a stale second correction room to move.
  // It does not change the prefix the person reads. Re-draw the held saved row
  // while notifications are still pending, so a scroll event cannot re-anchor
  // the reader first and hide a duplicate correction.
  reader.grow(count - 1)
  await reader.redraw([heldRow, count])
  expect(reader.region.scrollHeight - reader.region.clientHeight, 'growth below restores the old scroll ceiling').toBe(oldEnd)
  expect(reader.events(), 'the held text returns without a wheel or scroll notification').toStrictEqual({ scroll: 0, wheel: 0 })
  reader.expectOnePage()
  reader.expectPlace(heldRow, newEnd, 'growth below reveals the held row at its original line without applying the clamp again')
  expect(endGap(), 'the extra room below is not consumed by a duplicate correction').toBe(growth)
})

it('adds growth above the saved text to a jump shorter than one screen', async () => {
  const reader = await startReaderJump()
  const upward = 100
  const target = initialRow * rowHeight - upward
  const destination = Math.floor(target / rowHeight)
  const line = destination * rowHeight - target
  const old = reader.row(initialRow)
  expect(old, 'setup: the old source is drawn').not.toBeNull()
  expect(reader.region.clientHeight, 'setup: the jump is shorter than a real viewport').toBe(3 * rowHeight)
  expect(upward, 'reader movement is shorter than one screen').toBeLessThan(reader.region.clientHeight)

  reader.region.scrollTop = target
  reader.expectPlace(destination, target, 'the person moved to the new saved line before layout changed', line)
  reader.grow(destination - 1)
  await reader.redraw()
  expect(reader.row(initialRow), 'the redraw still contains the original held row node').toBe(old)
  expect(reader.events(), 'growth committed before the scroll notification, without a wheel').toStrictEqual({ scroll: 0, wheel: 0 })
  reader.expectPlace(destination, target + growth, 'the short jump receives exactly the growth above its new saved line', line)

  await reader.notifyScroll()
  await reader.redraw()
  expect(reader.events(), 'the completed jump delivered one scroll notification and no wheel').toStrictEqual({ scroll: 1, wheel: 0 })
  reader.expectPlace(destination, target + growth, 'the subsequent scroll notification does not move that saved line again', line)
  reader.expectOnePage()
})
