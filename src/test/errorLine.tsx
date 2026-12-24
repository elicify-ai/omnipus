// Notifications spec §11.1, the error row of the line type table: the XCircle
// icon, the --color-error token, semibold text and the visually hidden prefix
// "Error:" before the text, with no visible "Error" word. §11.2 draws a failed
// reply or a saved failed entry this way. #1604.
//
// The icon is recognised by its drawn shapes and the prefix by the hidden text,
// so only the line type attribute of the implementation is relied on.
import { render, within } from '@testing-library/react'
import { XCircle, type Icon, type IconWeight } from '@phosphor-icons/react'
import { expect } from 'vitest'

export const LIVE_REGIONS = '[aria-live]:not([aria-live="off"]), [role="status"], [role="alert"], [role="log"]'

const ICON_WEIGHTS: IconWeight[] = ['thin', 'light', 'regular', 'bold', 'fill', 'duotone']
const SEMIBOLD = /(^|\s)(font-semibold|font-\[var\(--font-weight-semibold\)\])(\s|$)/
const ERROR_COLOUR = 'text-[var(--color-error)]'

export function compactText(value: string): string {
  return value.replace(/\s/g, '')
}

/** The drawn text of an element, without the live regions that repeat it for screen readers. */
export function withoutLiveRegions(element: Element): string {
  const copy = element.cloneNode(true) as Element
  copy.querySelectorAll(LIVE_REGIONS).forEach((node) => node.remove())
  return compactText(copy.textContent ?? '')
}

let cachedShapes: string[] | null = null

function xCircleShapes(): string[] {
  cachedShapes ??= ICON_WEIGHTS.map((weight) => {
    const view = render(<XCircle weight={weight} />)
    const shape = view.container.querySelector('svg')?.innerHTML ?? ''
    view.unmount()
    return shape
  })
  return cachedShapes
}

export function errorIcons(root: Element): SVGElement[] {
  const shapes = xCircleShapes().filter((shape) => shape.length > 0)
  return Array.from(root.querySelectorAll('svg')).filter((svg) => shapes.includes(svg.innerHTML))
}

/** The drawings of `Glyph`, in any weight, inside `root` (§11.1 gives each line type its icon). */
export function iconsOf(root: Element, Glyph: Icon): SVGElement[] {
  const shapes = ICON_WEIGHTS.map((weight) => {
    const view = render(<Glyph weight={weight} />)
    const shape = view.container.querySelector('svg')?.innerHTML ?? ''
    view.unmount()
    return shape
  }).filter((shape) => shape.length > 0)
  return Array.from(root.querySelectorAll('svg')).filter((svg) => shapes.includes(svg.innerHTML))
}

/**
 * §11.1 line type table: `element` is drawn as a system line of `type`, with that
 * type's icon and its visually hidden prefix. With `soft`, a failed check is
 * reported and the test goes on.
 */
export function expectTypedLine(element: Element, type: string, Glyph: Icon, prefix: string, { soft = false } = {}): void {
  const check = <T,>(actual: T, message: string) => (soft ? expect.soft(actual, message) : expect(actual, message))
  const line = element.closest('[data-line-type]') ?? element.querySelector('[data-line-type]')
  check(line?.getAttribute('data-line-type'), `a ${type} system line`).toBe(type)
  if (!line) return
  check(iconsOf(line, Glyph), `the ${type} icon`).toHaveLength(1)
  const prefixes = Array.from(line.querySelectorAll<HTMLElement>('.sr-only')).filter(
    (node) => !node.matches(LIVE_REGIONS) && node.textContent?.trim() === prefix,
  )
  check(prefixes, `one visually hidden "${prefix}" prefix`).toHaveLength(1)
}

/** The innermost element outside any live region that holds the text. */
function textElement(line: HTMLElement, text: string): Element | undefined {
  const wanted = compactText(text)
  const holds = (node: Element) => !node.closest(LIVE_REGIONS) && compactText(node.textContent ?? '').includes(wanted)
  return Array.from(line.querySelectorAll('*')).find((node) => holds(node) && !Array.from(node.children).some(holds))
}

function isSemibold(node: Element, line: Element): boolean {
  for (let current: Element | null = node; current; current = current.parentElement) {
    if (SEMIBOLD.test(current.getAttribute('class') ?? '')) return true
    if (current === line) return false
  }
  return false
}

/** Every error line of `root` that carries `text`. */
export function errorLines(root: Element, text: string): HTMLElement[] {
  return Array.from(root.querySelectorAll<HTMLElement>('[data-line-type="error"]')).filter((line) =>
    withoutLiveRegions(line).includes(compactText(text)),
  )
}

/**
 * `count` lines of the §11.1 error shape carry `text`, and `root` shows no
 * "Error" word. With `soft`, a failed check is reported and the test goes on.
 */
export function expectErrorLines(root: HTMLElement, text: string, count = 1, { soft = false } = {}): HTMLElement[] {
  const check = <T,>(actual: T, message: string) => (soft ? expect.soft(actual, message) : expect(actual, message))
  check(within(root).queryAllByText('Error', { exact: true }), 'no visible "Error" word').toHaveLength(0)
  const lines = errorLines(root, text)
  check(lines, 'the failed entry is drawn as the §11.1 error line').toHaveLength(count)
  for (const line of lines) {
    check(withoutLiveRegions(line).startsWith(compactText(`Error:${text}`)), 'the hidden "Error:" prefix comes before the text').toBe(true)
    const prefixes = Array.from(line.querySelectorAll<HTMLElement>('.sr-only')).filter(
      (node) => !node.matches(LIVE_REGIONS) && node.textContent?.trim() === 'Error:',
    )
    check(prefixes, 'one visually hidden "Error:" prefix').toHaveLength(1)
    check(prefixes.every((node) => !node.closest('[aria-hidden="true"]')), 'screen readers hear the prefix').toBe(true)
    check(errorIcons(line), 'the XCircle icon').toHaveLength(1)
    check([line, ...line.querySelectorAll('*')].some((node) => node.classList.contains(ERROR_COLOUR)), 'the error colour token').toBe(true)
    const holder = textElement(line, text)
    check(holder !== undefined && isSemibold(holder, line), 'semibold text').toBe(true)
  }
  return lines
}
