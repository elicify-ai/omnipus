/**
 * ProfileSection.timezone.test.tsx — visual audit F72 (#2065).
 *
 * Oracle (issue #2065): the Profile timezone list
 *   - before searching showed only 10 zones, with no Asia or Africa zone —
 *     the goal is the full zone list, still searchable;
 *   - at 768 px was about 234 px wide against a 200 px field and stuck out
 *     about 18 px past the card — the goal is a list no wider than its field;
 *   - at 375 px opened upward, lost its search box's top border and covered
 *     the title and top bar — the goal is a list that fits the room on the
 *     side it opens.
 *
 * jsdom has no layout, so the measured pixels cannot be shown here. What
 * jsdom can show is the contract that produces them: the popup takes the
 * field's width (labels wrap) and is capped at the height Radix reports free
 * on the side it opens. The physical placement stays a browser check.
 */
import { beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, fireEvent, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchUserContext: vi.fn().mockResolvedValue({ content: '' }),
    updateUserContext: vi.fn().mockResolvedValue(undefined),
    changePassword: vi.fn().mockResolvedValue({ success: true }),
  }
})

vi.mock('@/store/ui', () => ({
  useUiStore: vi.fn(() => ({ addToast: vi.fn() })),
}))

import { ProfileSection } from './ProfileSection'

beforeAll(() => {
  Element.prototype.hasPointerCapture ??= () => false
  Element.prototype.scrollIntoView ??= () => {}
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver
})

beforeEach(() => {
  localStorage.clear()
})

function openTimezoneList() {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })}>
      <ProfileSection />
    </QueryClientProvider>,
  )
  fireEvent.click(screen.getByRole('combobox', { name: 'Timezone' }))
  const list = document.querySelector('[cmdk-list]') as HTMLElement
  const options = Array.from(list.querySelectorAll('[cmdk-item]')).map((el) => el.textContent ?? '')
  const popup = list.closest('[data-radix-popper-content-wrapper] > *') as HTMLElement
  return { options, popup }
}

describe('F72: the Profile timezone list', () => {
  it('offers zones beyond the old short list, including Africa and Asia zones', () => {
    const { options } = openTimezoneList()
    // IANA zones that were missing from the old 19-entry list.
    expect(options).toContain('Africa/Cairo')
    expect(options).toContain('Africa/Nairobi')
    expect(options).toContain('Asia/Singapore')
    expect(options).toContain('America/Sao_Paulo')
    // Still offered: the default and a zone from the old list.
    expect(options).toContain('UTC')
    expect(options).toContain('Europe/Berlin')
  })

  it('offers every time zone the browser knows, plus UTC, each once', () => {
    const { options } = openTimezoneList()
    const expected = new Set([...Intl.supportedValuesOf('timeZone'), 'UTC'])
    expect(new Set(options)).toEqual(expected)
    expect(options).toHaveLength(expected.size)
  })

  it('keeps a saved zone the browser lists under another name selectable and shown', () => {
    // A value saved by the old list; some engines list it only as Asia/Calcutta.
    localStorage.setItem('omnipus_pref_timezone', JSON.stringify('Asia/Kolkata'))
    const { options } = openTimezoneList()
    expect(options).toContain('Asia/Kolkata')
    expect(screen.getByRole('combobox', { name: 'Timezone' })).toHaveTextContent('Asia/Kolkata')
  })

  it('typing a search key by key brings the list back to the top each time, so the best match is in view', () => {
    // Round 2 (validator VA-08): typing "Cairo" one key at a time left the
    // list scrolled about 181 px down, with Africa/Cairo hidden above. jsdom
    // has no layout, so the check is the list's own scroll position after
    // each key; the real geometry is checked in a browser.
    openTimezoneList()
    const list = document.querySelector('[cmdk-list]') as HTMLElement
    const input = document.querySelector('[cmdk-input]') as HTMLInputElement
    let typed = ''
    for (const key of 'Cairo') {
      list.scrollTop = 181 // where cmdk's re-sort left the list in the browser
      typed += key
      fireEvent.change(input, { target: { value: typed } })
      expect(list.scrollTop, `after typing "${typed}"`).toBe(0)
    }
    const first = list.querySelector('[cmdk-item]')
    expect(first).toHaveTextContent('Africa/Cairo')
  })

  it('round 3 (VA-08): after EACH key the best match is the first row, and the order does not depend on earlier searches', () => {
    // Oracle (validator, ce3264e4c): after the single key "C" the top row was
    // America/Cuiaba with UTC mid-list; after "To" it was Africa/Sao_Tome
    // with Asia/Tokyo lower; and a single "C" ranked differently depending on
    // what had been typed before. A best match is a zone whose city (the part
    // after the last "/") starts with the typed text; ties keep the list's own
    // order, which is alphabetical after UTC.
    openTimezoneList()
    const list = document.querySelector('[cmdk-list]') as HTMLElement
    const input = document.querySelector('[cmdk-input]') as HTMLInputElement
    const rows = () => Array.from(list.querySelectorAll('[cmdk-item]')).map((el) => el.textContent ?? '')
    const type = (text: string) => {
      let typed = ''
      const firstRows: string[] = []
      for (const key of text) {
        typed += key
        fireEvent.change(input, { target: { value: typed } })
        expect(list.scrollTop, `scroll after "${typed}"`).toBe(0)
        firstRows.push(rows()[0])
      }
      return firstRows
    }

    expect(type('Cairo')).toEqual(['Africa/Cairo', 'Africa/Cairo', 'Africa/Cairo', 'Africa/Cairo', 'Africa/Cairo'])
    fireEvent.change(input, { target: { value: '' } })
    expect(type('Tokyo')).toEqual(['Africa/Tripoli', 'America/Toronto', 'Asia/Tokyo', 'Asia/Tokyo', 'Asia/Tokyo'])

    // History must not change the ranking: a fresh "C" after other searches
    // gives the same rows in the same order as the first "C" did.
    fireEvent.change(input, { target: { value: '' } })
    fireEvent.change(input, { target: { value: 'C' } })
    const afterHistory = rows()
    fireEvent.change(input, { target: { value: '' } })
    fireEvent.change(input, { target: { value: 'Ca' } })
    fireEvent.change(input, { target: { value: 'C' } })
    expect(rows()).toEqual(afterHistory)
    expect(afterHistory[0]).toBe('Africa/Cairo')
    // Every row offered for "C" contains a "c"; the city matches come first.
    expect(afterHistory.every((r) => r.toLowerCase().includes('c'))).toBe(true)
  })

  it('round 3 (VA-08): a key never scrolls the list to the row that was highlighted before it (the old row is not brought back into view)', async () => {
    // Browser receipt (fe3 harness, round 3): on the first key after an empty
    // search the list jumped ~900px down to UTC, the row cmdk had highlighted
    // before the key, because cmdk scrolled its stale highlight into view.
    // jsdom has no scrolling, so the probe records every scrollIntoView call
    // and its target row.
    const targets: string[] = []
    const original = Element.prototype.scrollIntoView
    Element.prototype.scrollIntoView = function (this: Element) {
      if (this.hasAttribute('cmdk-item')) targets.push(this.textContent ?? '')
    }
    try {
      openTimezoneList()
      const list = document.querySelector('[cmdk-list]') as HTMLElement
      const input = document.querySelector('[cmdk-input]') as HTMLInputElement
      const firstRow = () => list.querySelector('[cmdk-item]')?.textContent ?? ''
      for (const text of ['', 'C', 'Ca', '', 'T', 'To']) {
        targets.length = 0
        fireEvent.change(input, { target: { value: text } })
        await act(async () => { await new Promise((r) => setTimeout(r, 0)) })
        for (const target of targets) expect(target, `scrolled to after "${text}"`).toBe(firstRow())
      }
    } finally {
      Element.prototype.scrollIntoView = original
    }
  })

  it('round 4: a city that starts with the text ranks above a region that does ("Am" -> Asia/Amman before America/*, "Eu" -> Australia/Eucla before Europe/*)', () => {
    // Oracle: docs/settings.md, "Zones whose city starts with what you type
    // come first". The city is the part after the last "/".
    openTimezoneList()
    const input = document.querySelector('[cmdk-input]') as HTMLInputElement
    const rows = () => Array.from(document.querySelectorAll('[cmdk-item]')).map((el) => el.textContent ?? '')
    fireEvent.change(input, { target: { value: 'Am' } })
    expect(rows().slice(0, 2)).toEqual(['Asia/Amman', 'Europe/Amsterdam'])
    expect(rows()).toContain('America/Adak') // region matches stay, below the cities
    fireEvent.change(input, { target: { value: 'Eu' } })
    expect(rows()[0]).toBe('Australia/Eucla')
    expect(rows()).toContain('Europe/Berlin')
  })

  // Strict active-row check (re-review round 4, F1): for the search field AND
  // the list, the active-row reference is absent when no row is highlighted;
  // when present it must resolve to a live element that IS the highlighted row.
  function expectActiveRowResolves(step: string) {
    const input = document.querySelector('[cmdk-input]') as HTMLInputElement
    const list = document.querySelector('[cmdk-list]') as HTMLElement
    const row = document.querySelector('[cmdk-item][aria-selected="true"]') as HTMLElement | null
    for (const [name, el] of [['search field', input], ['list', list]] as const) {
      const ref = el.getAttribute('aria-activedescendant')
      if (row === null) {
        expect(ref, `${step}: ${name} must not reference a row when none is highlighted`).toBeNull()
      } else {
        expect(ref, `${step}: ${name} references the highlighted row`).toBe(row.id)
        expect(document.getElementById(ref as string), `${step}: ${name} reference resolves to the highlighted row`).toBe(row)
      }
    }
  }

  const settle = () => act(async () => { await new Promise((r) => setTimeout(r, 0)) })
  const highlightedRow = () => document.querySelector('[cmdk-item][aria-selected="true"]') as HTMLElement | null

  it('round 4: the active row reference always resolves to the highlighted row: open, search, no matches, matches again', async () => {
    openTimezoneList()
    const input = document.querySelector('[cmdk-input]') as HTMLInputElement
    await settle()
    expect(highlightedRow()).toHaveTextContent(/^UTC$/)
    expectActiveRowResolves('open')

    fireEvent.change(input, { target: { value: 'Tok' } })
    await settle()
    expect(highlightedRow()).toHaveTextContent(/^Asia\/Tokyo$/)
    expectActiveRowResolves('"Tok"')

    fireEvent.change(input, { target: { value: 'Tokxq' } })
    await settle()
    expect(document.querySelectorAll('[cmdk-item]')).toHaveLength(0)
    expect(highlightedRow()).toBeNull()
    expectActiveRowResolves('no matches')

    fireEvent.change(input, { target: { value: 'Tok' } })
    await settle()
    expect(highlightedRow()).toHaveTextContent(/^Asia\/Tokyo$/)
    expectActiveRowResolves('"Tok" again')
  })

  it.each([
    ['Escape', () => fireEvent.keyDown(document.querySelector('[cmdk-input]') as HTMLElement, { key: 'Escape' })],
    ['a click outside', () => { fireEvent.pointerDown(document.body); fireEvent.mouseDown(document.body); fireEvent.pointerUp(document.body); fireEvent.click(document.body) }],
  ])('round 5: after closing with %s and reopening without typing, the active row reference resolves to the highlighted row', async (_how, close) => {
    openTimezoneList()
    await settle()
    expect(highlightedRow()).toHaveTextContent(/^UTC$/)
    expectActiveRowResolves('first open')

    await act(async () => { await new Promise((r) => setTimeout(r, 0)) }) // Radix registers its outside-click listener on a timer
    close()
    await settle()
    expect(document.querySelector('[cmdk-list]'), 'the list closed').toBeNull()

    fireEvent.click(screen.getByRole('combobox', { name: 'Timezone' }))
    await settle()
    expect(highlightedRow()).toHaveTextContent(/^UTC$/)
    expectActiveRowResolves('reopen')
  })

  it('keyboard still works with the search: Arrow Down then Enter picks the second match and saves it', async () => {
    openTimezoneList()
    const input = document.querySelector('[cmdk-input]') as HTMLInputElement
    fireEvent.change(input, { target: { value: 'Tok' } })
    await act(async () => { await new Promise((r) => setTimeout(r, 0)) })
    const rows = Array.from(document.querySelectorAll('[cmdk-item]')).map((el) => el.textContent)
    expect(rows[0]).toBe('Asia/Tokyo')
    expect(document.querySelector('[cmdk-item][aria-selected="true"]')).toHaveTextContent(/^Asia\/Tokyo$/)
    fireEvent.keyDown(input, { key: 'ArrowDown' })
    await act(async () => { await new Promise((r) => setTimeout(r, 0)) })
    expect(document.querySelector('[cmdk-item][aria-selected="true"]')).toHaveTextContent(rows[1] ?? '')
    expect(input.getAttribute('aria-activedescendant')).toBe(document.querySelector('[cmdk-item][aria-selected="true"]')?.id)
    fireEvent.keyDown(input, { key: 'Enter' })
    await act(async () => { await new Promise((r) => setTimeout(r, 0)) })
    expect(screen.getByRole('combobox', { name: 'Timezone' })).toHaveTextContent(rows[1] ?? '')
  })

  it('the list is as wide as its field and no taller than the room on the side it opens', () => {
    const { popup } = openTimezoneList()
    const classes = popup.className.split(/\s+/)
    expect(classes).toContain('w-[var(--radix-popover-trigger-width)]')
    expect(classes).toContain('max-h-[var(--radix-popover-content-available-height)]')
    expect(classes, 'sizing to the longest label made it wider than the field and the card').not.toContain('w-max')
  })
})
