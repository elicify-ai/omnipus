// Oracle: #2059 (visual audit F07), review round 1 item Q1 — a helper's model
// notice and the chat's own model notice line up: both sit in the composer's
// centred column (ChatColumn) and reach their text through the same
// horizontal insets, so neither starts further in than the other.
// ChatScreen.notice-column.test.tsx swaps ProviderHelperRows for a sentinel;
// this case renders the REAL helper rows and the REAL retry notice (the
// helper-model-notices harness mocks neither), so a padding added back to the
// helper-row wrapper turns it red.
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { reset, feed, retry, active, mount, named, lines } from '../../../tests/helper-model-notices/harness'

beforeEach(reset)
afterEach(() => { vi.unstubAllGlobals(); vi.useRealTimers() })

const HORIZONTAL = /^-?(px|pl|pr|ps|pe|mx|ml|mr|ms|me)-/

/** The column a notice sits in, and every horizontal spacing class between it and the notice text. */
function horizontalPath(text: HTMLElement) {
  const column = text.closest<HTMLElement>('[data-chat-column]')
  expect(column, 'the notice sits in the chat column').not.toBeNull()
  const spacing: string[] = []
  for (let el: HTMLElement | null = text; el; el = el.parentElement) {
    for (const cls of (el.getAttribute('class') ?? '').split(/\s+/)) if (HORIZONTAL.test(cls)) spacing.push(cls)
    if (el === column) break
  }
  // The column's box: width and horizontal classes only (its bottom spacing differs by notice).
  const box = (column!.getAttribute('class') ?? '').split(/\s+/).filter(cls => /^(w|max-w|min-w)-/.test(cls) || HORIZONTAL.test(cls)).sort()
  return { column: box, spacing: spacing.sort() }
}

it('a helper notice and the chat notice share one column and the same inset', () => {
  feed(active(), retry('', 'own-turn'), retry())
  const { container } = mount()
  const helper = named(container, 'Researcher', 'Retrying automatically')
  expect(helper, 'instrument: the real helper row rendered').toHaveLength(1)
  const own = lines(container, 'Retrying automatically').filter(el => !el.textContent?.trim().startsWith('Researcher:'))
  expect(own, 'instrument: the real own retry notice rendered').toHaveLength(1)

  const helperPath = horizontalPath(helper[0])
  const ownPath = horizontalPath(own[0])
  expect(helperPath.column, 'same column box').toEqual(ownPath.column)
  expect(helperPath.column, 'instrument: the composer column').toEqual(expect.arrayContaining(['max-w-3xl', 'mx-auto']))
  expect(helperPath.spacing, 'same horizontal insets, so the texts start at the same x').toEqual(ownPath.spacing)
})
