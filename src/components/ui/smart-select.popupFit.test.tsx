/**
 * smart-select.popupFit.test.tsx — visual audit F72 (#2065), the opt-in
 * `popupFit="field"` mode of the searchable SmartSelect.
 *
 * Oracle (issue #2065): at 375 px the Profile timezone list opened upward,
 * lost its search box's top border and covered the title and top bar. The
 * goal is a list that opens where it has room without covering the screen
 * header (44 px, `--chrome-header-height` in src/styles/tokens.generated.css).
 *
 * jsdom has no layout, so the popup's position cannot be measured here; the
 * geometry is checked in a real browser only. What jsdom can show is the
 * input that produces it: the collision padding handed to Radix, which keeps
 * the popup clear of the header at the top and off the viewport edges. The
 * real PopoverContent still renders; the wrapper only records its props.
 */
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen } from '@testing-library/react'

const popoverContentProps: Array<Record<string, unknown>> = []

vi.mock('@/components/ui/popover', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/components/ui/popover')>()
  const React = await import('react')
  type Props = React.ComponentPropsWithoutRef<typeof actual.PopoverContent>
  const RecordingPopoverContent = React.forwardRef<HTMLDivElement, Props>((props, ref) => {
    popoverContentProps.push(props as Record<string, unknown>)
    return React.createElement(actual.PopoverContent, { ...props, ref })
  })
  return { ...actual, PopoverContent: RecordingPopoverContent }
})

import { SmartSelect } from './smart-select'

beforeAll(() => {
  Element.prototype.hasPointerCapture ??= () => false
  Element.prototype.scrollIntoView ??= () => {}
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver
})

beforeEach(() => {
  popoverContentProps.length = 0
})

const ITEMS = ['UTC', 'Africa/Cairo', 'Asia/Singapore', 'Europe/Berlin', 'America/Sao_Paulo', 'Pacific/Auckland'].map((tz) => ({ value: tz, label: tz }))

function headerHeightPx(): number {
  const css = readFileSync(resolve(process.cwd(), 'src/styles/tokens.generated.css'), 'utf8')
  const match = css.match(/--chrome-header-height:\s*(\d+)px/)
  if (!match) throw new Error('--chrome-header-height not found in tokens.generated.css')
  return Number(match[1])
}

function openList(popupFit?: 'content' | 'field') {
  render(<SmartSelect value="UTC" onValueChange={() => {}} items={ITEMS} ariaLabel="Timezone" popupFit={popupFit} />)
  fireEvent.click(screen.getByRole('combobox', { name: 'Timezone' }))
  expect(document.querySelector('[cmdk-list]')).not.toBeNull()
  return popoverContentProps[popoverContentProps.length - 1]
}

describe('F72 SmartSelect popupFit="field" keeps the list clear of the header and the viewport edges', () => {
  it('hands Radix a collision padding whose top clears the 44px screen header plus an 8px gap', () => {
    const props = openList('field')
    const header = headerHeightPx()
    expect(header).toBe(44)
    expect(props.collisionPadding).toEqual({ top: header + 8, right: 8, bottom: 8, left: 8 })
  })

  it('the default mode is unchanged: no collision padding (Radix default 0)', () => {
    const props = openList()
    expect(props.collisionPadding).toBeUndefined()
  })
})
