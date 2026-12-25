// Notifications spec §11.1, the error row of the line type table and its look
// rules LK-3 and LK-4: the XCircle icon in the --color-error token, secondary
// text that is not bold, and the visually hidden prefix "Error:" before the
// text, with no visible "Error" word. §11.2 draws a failed reply or a saved
// failed entry this way. #1604.
//
// The icon is recognised by its drawn shapes and the prefix by the hidden text,
// so only the line type attribute of the implementation is relied on.
import { render, within } from '@testing-library/react'
import { XCircle, type Icon, type IconWeight } from '@phosphor-icons/react'
import { expect } from 'vitest'

export const LIVE_REGIONS = '[aria-live]:not([aria-live="off"]), [role="status"], [role="alert"], [role="log"]'

const ICON_WEIGHTS: IconWeight[] = ['thin', 'light', 'regular', 'bold', 'fill', 'duotone']
const BOLD = /(^|\s)(font-(medium|semibold|bold)|font-\[var\(--font-weight-(medium|semibold|bold)\)\])(\s|$)/
const TEXT_COLOUR = /(?:^|\s)text-\[var\((--color-[a-z-]+)\)\](?=\s|$)/
const ERROR_COLOUR = 'text-[var(--color-error)]'

export function compactText(value: string): string {
  return value.replace(/\s/g, '')
}

/**
 * Watches for text holding `text` being put into a live region from now on,
 * which is what a screen reader speaks. It reads the mutation records, so a
 * sentence that appears and is removed again before the watcher runs is still
 * seen. Each piece of page content is heard once; text that only leaves a region
 * is not spoken. `heard` gives what was put in, in order.
 */
export function watchSpoken(text: string): { heard: () => string[]; stop: () => void } {
  const wanted = compactText(text)
  const seen = new Set<Node>()
  const heard: string[] = []
  const liveRegionOf = (node: Node) => {
    const element = node instanceof Element ? node : node.parentElement
    const region = element?.closest(LIVE_REGIONS) ?? null
    return region?.getAttribute('aria-live') === 'off' ? null : region
  }
  // What a screen reader is given when `node` is put at `place`. The place still
  // tells the region when the content has since been removed.
  const given = (node: Node, place: Node): Node[] => {
    if (liveRegionOf(place)) return [node]
    if (!(node instanceof Element)) return []
    return [node, ...Array.from(node.querySelectorAll(LIVE_REGIONS))].filter((region) => liveRegionOf(region) === region)
  }
  const collect = (records: MutationRecord[]) => {
    const found = records
      .flatMap((record) => record.type === 'characterData'
        ? given(record.target, record.target.parentNode ?? record.target)
        : Array.from(record.addedNodes).flatMap((node) => given(node, record.target)))
      .filter((node) => compactText(node.textContent ?? '').includes(wanted))
    for (const node of found) {
      // A region that arrives together with the content put into it is heard once, as that content.
      if (seen.has(node) || found.some((other) => other !== node && node.contains(other))) continue
      seen.add(node)
      heard.push(node.textContent ?? '')
    }
  }
  const observer = new MutationObserver(collect)
  observer.observe(document.body, { childList: true, subtree: true, characterData: true })
  return {
    heard: () => {
      collect(observer.takeRecords())
      return heard
    },
    stop: () => observer.disconnect(),
  }
}

/**
 * The line sits in the message column: the composer's centred column
 * (ChatColumn: mx-auto, w-full, max-w-3xl) that every chat notice shares
 * (#2059), with no centred wrapper between it and `root`. jsdom has no layout,
 * so the class contract is what is checked.
 */
export function expectInMessageColumn(line: HTMLElement | undefined, root: HTMLElement): void {
  expect(line, 'instrument: there is a line to place').toBeDefined()
  if (!line) return
  const column = line.closest<HTMLElement>('[data-chat-column]')
  expect(column !== null && root.contains(column), 'the line is in the message column').toBe(true)
  expect(column?.className.split(/\s+/)).toEqual(expect.arrayContaining(['mx-auto', 'w-full', 'max-w-3xl']))
  for (let el: HTMLElement | null = line; el && el !== root; el = el.parentElement) {
    expect(el.className.split(/\s+/), `no centred wrapper on <${el.tagName.toLowerCase()}> around the line`).not.toContain('justify-center')
  }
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

/** `node` and its ancestors up to and including `line`. */
function upTo(node: Element, line: Element): Element[] {
  const chain: Element[] = []
  for (let current: Element | null = node; current; current = current.parentElement) {
    chain.push(current)
    if (current === line) break
  }
  return chain
}

function isBold(node: Element, line: Element): boolean {
  return upTo(node, line).some((element) => BOLD.test(element.getAttribute('class') ?? ''))
}

/** The text colour that applies to `node`: its own, else the nearest one up to the line. */
function textColour(node: Element, line: Element): string | undefined {
  for (const element of upTo(node, line)) {
    const colour = TEXT_COLOUR.exec(element.getAttribute('class') ?? '')?.[1]
    if (colour) return colour
  }
  return undefined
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
 * With `settled`, the chat has carried on after the line, so its sign and text
 * are muted (LK-6); the hidden prefix and the icon stay.
 */
export function expectErrorLines(root: HTMLElement, text: string, count = 1, { soft = false, settled = false } = {}): HTMLElement[] {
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
    const coloured = [line, ...line.querySelectorAll('*')].some((node) => node.classList.contains(ERROR_COLOUR))
    check(coloured, settled ? 'no error colour once the chat carried on' : 'the error colour token').toBe(!settled)
    const holder = textElement(line, text)
    if (settled) {
      const [sign] = errorIcons(line)
      check(sign && textColour(sign, line), 'a muted sign').toBe('--color-muted')
      check(holder && textColour(holder, line), 'muted text').toBe('--color-muted')
    } else {
      check(holder && textColour(holder, line), 'secondary text').toBe('--color-secondary')
    }
    check(holder !== undefined && !isBold(holder, line), 'text that is not bold').toBe(true)
  }
  return lines
}
