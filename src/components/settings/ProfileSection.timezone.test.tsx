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
import { fireEvent, render, screen } from '@testing-library/react'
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

  it('the list is as wide as its field and no taller than the room on the side it opens', () => {
    const { popup } = openTimezoneList()
    const classes = popup.className.split(/\s+/)
    expect(classes).toContain('w-[var(--radix-popover-trigger-width)]')
    expect(classes).toContain('max-h-[var(--radix-popover-content-available-height)]')
    expect(classes, 'sizing to the longest label made it wider than the field and the card').not.toContain('w-max')
  })
})
