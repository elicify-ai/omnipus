// Notifications spec §11.1 (one renderer for every system message in a chat),
// §7.4 (the retry clause after the server's sentence), §12.2 row L9 (technical
// details by Detail level) and §13.3 (the provider's words on the main line).
// Scenarios S-50, S-51, S-56, S-57, S-62, S-63, S-120 and S-131. Test plan T-18.
//
// Every expected word, colour, weight, icon and prefix is taken from the §11.1
// table and the scenarios. The 320 px wrap and the 24 px action target (S-121)
// need a real browser and are not covered here.
import { type ComponentProps, type ReactNode } from 'react'
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { CheckCircle, HandPalm, Info, Warning, XCircle, type Icon, type IconWeight } from '@phosphor-icons/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { ProviderRetryIndicator } from './ProviderRetryIndicator'

type LineType = 'info' | 'warning' | 'error' | 'resolved' | 'needs_you'
interface LineAction {
  kind: string
  label: string
  session_id?: string
  turn_id?: string
}
interface Line {
  line_id: string
  line_type: LineType
  in_progress?: boolean
  text: string
  provider_says?: string
  action?: LineAction
  details?: string
  min_level: 'normal' | 'verbose'
}
interface LineProps {
  line: Line
  provenance: 'live' | 'history'
  onAction?: (action: LineAction) => void
}
type Level = 'normal' | 'verbose' | 'debug'

const lineModules = import.meta.glob<{ SystemLine?: (props: LineProps) => ReactNode }>('./SystemLine.tsx', { eager: true })
const adapterModules = import.meta.glob<{ carrierToSystemLine?: (carrier: unknown) => Line | null }>(
  '/src/lib/system-line-adapter.ts',
  { eager: true },
)

function lineComponent() {
  const Component = lineModules['./SystemLine.tsx']?.SystemLine
  if (!Component) {
    throw new Error('BLOCKED: the chat system-line renderer is not implemented — required by notifications spec §11.1')
  }
  return Component
}

function renderLine(props: LineProps) {
  const Component = lineComponent()
  return render(<Component {...props} />)
}

function line(overrides: Partial<Line> = {}): Line {
  return { line_id: 'line-1', line_type: 'info', text: 'Working — reading the CRM export', min_level: 'normal', ...overrides }
}

function setLevel(level: Level) {
  // The preference gains `detailLevel` with this feature (spec §12).
  act(() => {
    useChatPreferencesStore.setState({ detailLevel: level } as never)
  })
}

function stubMotion(reduce: boolean) {
  vi.stubGlobal('matchMedia', (query: string) => ({
    matches: reduce && query.includes('prefers-reduced-motion'),
    media: query,
    onchange: null,
    addEventListener: () => {},
    removeEventListener: () => {},
    addListener: () => {},
    removeListener: () => {},
    dispatchEvent: () => false,
  }))
}

/**
 * What a sighted person reads: the text without the visually hidden parts. A
 * browser draws a `<q>` with quote marks from its default style (no stylesheet
 * here removes them), but jsdom's textContent has none, so they are added.
 */
function visibleText(root: HTMLElement): string {
  const copy = root.cloneNode(true) as HTMLElement
  copy.querySelectorAll('.sr-only').forEach((element) => element.remove())
  copy.querySelectorAll('q').forEach((quote) => {
    quote.prepend('“')
    quote.append('”')
  })
  return (copy.textContent ?? '').replace(/\.\.\./g, '…').replace(/\s+/g, ' ').trim()
}

const LIVE_REGIONS = '[aria-live]:not([aria-live="off"]), [role="status"], [role="alert"], [role="log"]'

function announcedTexts(): string[] {
  return Array.from(document.body.querySelectorAll(LIVE_REGIONS)).map((element) => element.textContent ?? '')
}

function everyElement(root: Element): Element[] {
  return [root, ...Array.from(root.querySelectorAll('*'))]
}

function classTokens(element: Element): string[] {
  return (element.getAttribute('class') ?? '').split(/\s+/).filter(Boolean)
}

function animatedElements(root: Element): Element[] {
  return everyElement(root).filter((element) => classTokens(element).some((token) => /(^|:)animate-(?!none)/.test(token)))
}

/** Animation that would still run for a person who asked for reduced motion. */
function movingUnderReducedMotion(root: Element): Element[] {
  return everyElement(root).filter((element) => {
    const tokens = classTokens(element)
    return tokens.some((token) => /^animate-(?!none)/.test(token)) && !tokens.includes('motion-reduce:animate-none')
  })
}

const TYPE_COLOURS = ['--color-info', '--color-warning', '--color-error', '--color-success', '--color-accent']

function coloursUsed(root: Element): string[] {
  const classes = everyElement(root).flatMap(classTokens).join(' ')
  return TYPE_COLOURS.filter((token) => classes.includes(`var(${token})`))
}

function weightsUsed(root: Element): string[] {
  const tokens = everyElement(root).flatMap(classTokens)
  return ['medium', 'semibold', 'bold'].filter(
    (weight) => tokens.includes(`font-${weight}`) || tokens.some((token) => token.includes(`--font-weight-${weight}`)),
  )
}

const ICON_WEIGHTS: IconWeight[] = ['thin', 'light', 'regular', 'bold', 'fill', 'duotone']

/** The drawn shapes of one icon, in every weight it can be drawn. */
function shapesOf(Glyph: Icon): string[] {
  return ICON_WEIGHTS.map((weight) => {
    const view = render(<Glyph weight={weight} />)
    const shape = view.container.querySelector('svg')?.innerHTML ?? ''
    view.unmount()
    return shape
  })
}

beforeEach(() => {
  stubMotion(false)
  setLevel('normal')
})

afterEach(() => {
  cleanup()
  vi.useRealTimers()
  vi.unstubAllGlobals()
  setLevel('normal')
})

describe('the five line types (§11.1 table)', () => {
  const TYPES = [
    { type: 'info', Glyph: Info, colour: '--color-info', weights: [], prefix: 'Info:', text: 'Working — reading the CRM export' },
    { type: 'warning', Glyph: Warning, colour: '--color-warning', weights: ['medium'], prefix: 'Warning:', text: "I can't reach OpenRouter: connection refused." },
    { type: 'error', Glyph: XCircle, colour: '--color-error', weights: ['semibold'], prefix: 'Error:', text: 'OpenRouter says your account is out of credit.' },
    { type: 'resolved', Glyph: CheckCircle, colour: '--color-success', weights: [], prefix: 'Resolved:', text: 'Connection to OpenRouter restored after 2 retries (14 s).' },
    { type: 'needs_you', Glyph: HandPalm, colour: '--color-accent', weights: ['semibold'], prefix: 'Needs you:', text: 'Waiting for your approval to run `git push`.' },
  ] as const

  it('can tell the five icons apart, so the icon checks below can fail', () => {
    const shapes = [Info, Warning, XCircle, CheckCircle, HandPalm].map((glyph) => shapesOf(glyph))
    for (let first = 0; first < shapes.length; first += 1) {
      expect(shapes[first].every((shape) => shape.length > 0), 'every icon draws a shape').toBe(true)
      for (let second = first + 1; second < shapes.length; second += 1) {
        expect(shapes[first].some((shape) => shapes[second].includes(shape)), `icons ${first} and ${second} differ`).toBe(false)
      }
    }
  })

  for (const row of TYPES) {
    it(`draws the ${row.type} line with its own icon, colour, weight and hidden "${row.prefix}" prefix`, () => {
      const shapes = shapesOf(row.Glyph)
      const { container } = renderLine({ line: line({ line_type: row.type, text: row.text }), provenance: 'history' })

      expect(visibleText(container), 'the text is shown as sent, without the prefix').toBe(row.text)
      const hidden = Array.from(container.querySelectorAll('.sr-only')).map((element) => element.textContent?.trim() ?? '')
      expect(hidden.some((value) => value.startsWith(row.prefix)), `screen readers hear "${row.prefix}"`).toBe(true)
      const icons = container.querySelectorAll('svg')
      expect(icons, 'one icon for a line with no action or details').toHaveLength(1)
      expect(shapes, `the icon of the ${row.type} line`).toContain(icons[0]?.innerHTML)
      expect(coloursUsed(container), `the colour token of the ${row.type} line`).toEqual([row.colour])
      expect(weightsUsed(container), `the text weight of the ${row.type} line`).toEqual([...row.weights])
    })
  }
})

describe('a line in progress (R-SL-4)', () => {
  const TEXT = 'Working — reading the CRM export'

  it('pulses its icon and ends with an animated ellipsis', () => {
    const { container } = renderLine({ line: line({ in_progress: true, text: TEXT }), provenance: 'live' })

    expect(visibleText(container)).toBe(`${TEXT}…`)
    const icon = container.querySelector('svg')
    expect(icon, 'the line has its type icon').not.toBeNull()
    const animated = animatedElements(container).filter((element) => !(element.textContent ?? '').includes(TEXT))
    expect(animated.some((element) => element === icon || element.contains(icon)), 'the icon pulses').toBe(true)
    expect(animated.some((element) => /^[\s.…]+$/.test(element.textContent ?? '')), 'the ellipsis is animated').toBe(true)
  })

  it('holds still for a person who asked for reduced motion and keeps the ellipsis', () => {
    stubMotion(true)
    const { container } = renderLine({ line: line({ in_progress: true, text: TEXT }), provenance: 'live' })

    expect(visibleText(container)).toBe(`${TEXT}…`)
    expect(movingUnderReducedMotion(container)).toEqual([])
  })

  it('neither animates nor adds an ellipsis once it is finished', () => {
    const { container } = renderLine({ line: line({ in_progress: false, text: TEXT }), provenance: 'live' })

    expect(visibleText(container)).toBe(TEXT)
    expect(animatedElements(container)).toEqual([])
  })
})

describe('the line action (R-SL-7)', () => {
  const action = { kind: 'switch_model', label: 'Switch model', session_id: 's-1' }

  it('is one button at the end of the line that hands its action back', () => {
    const onAction = vi.fn()
    const text = 'This model is no longer offered.'
    const { container } = renderLine({ line: line({ line_type: 'error', text, action }), provenance: 'history', onAction })

    const buttons = screen.getAllByRole('button')
    expect(buttons).toHaveLength(1)
    expect(buttons[0]).toHaveAccessibleName('Switch model')
    expect(visibleText(container).startsWith(text), 'the sentence comes first').toBe(true)
    expect(visibleText(container).endsWith('Switch model'), 'the action ends the line').toBe(true)
    fireEvent.click(buttons[0] as HTMLElement)
    expect(onAction).toHaveBeenCalledTimes(1)
    expect(onAction).toHaveBeenCalledWith(action)
  })

  it('shows no button when the line has no action', () => {
    renderLine({ line: line({ line_type: 'error', text: 'The reply failed.' }), provenance: 'history' })

    expect(screen.queryByRole('button')).toBeNull()
  })
})

describe('technical details by Detail level (L9)', () => {
  const detailed = () =>
    line({ line_type: 'error', text: 'OpenRouter rejected the API key.', details: 'HTTP 401 from OpenRouter, request req-77' })
  const toggle = () => screen.queryByRole('button', { name: /Technical details/ })
  const detailsAreShown = () => {
    const text = screen.queryByText(/request req-77/)
    return text !== null && text.closest('[hidden]') === null
  }

  it('offers nothing at Normal', () => {
    const { container } = renderLine({ line: detailed(), provenance: 'history' })

    expect(toggle()).toBeNull()
    expect(container.textContent).not.toContain('req-77')
  })

  it('is collapsed at Verbose and opens on request', () => {
    setLevel('verbose')
    renderLine({ line: detailed(), provenance: 'history' })

    const button = toggle()
    expect(button, 'Technical details is offered at Verbose').not.toBeNull()
    expect(button).toHaveAttribute('aria-expanded', 'false')
    expect(detailsAreShown()).toBe(false)
    fireEvent.click(button as HTMLElement)
    expect(toggle()).toHaveAttribute('aria-expanded', 'true')
    expect(detailsAreShown()).toBe(true)
  })

  it('is open at Debug', () => {
    setLevel('debug')
    renderLine({ line: detailed(), provenance: 'history' })

    expect(toggle()).toHaveAttribute('aria-expanded', 'true')
    expect(detailsAreShown()).toBe(true)
  })

  it('keeps details that arrived at Normal and shows them when the level is raised (S-63)', () => {
    renderLine({ line: detailed(), provenance: 'live' })
    expect(toggle()).toBeNull()

    setLevel('verbose')
    expect(toggle()).toHaveAttribute('aria-expanded', 'false')
    setLevel('debug')
    expect(toggle()).toHaveAttribute('aria-expanded', 'true')
    expect(detailsAreShown()).toBe(true)
    setLevel('normal')
    expect(toggle()).toBeNull()
    setLevel('verbose')
    expect(toggle()).not.toBeNull()
  })

  it('offers no control for a line that has no details', () => {
    setLevel('debug')
    renderLine({ line: line({ line_type: 'error', text: 'The reply failed.' }), provenance: 'history' })

    expect(toggle()).toBeNull()
  })
})

describe("the provider's words on the main line (§13.3, S-56)", () => {
  const quoted = (visible: string, words: string) => visible.includes(`"${words}"`) || visible.includes(`“${words}”`)
  const cut = (visible: string, words: string) =>
    [`"${words}…"`, `“${words}…”`, `"${words}"…`, `“${words}”…`].some((form) => visible.includes(form))
  const rejected = (providerSays?: string) =>
    renderLine({
      line: line({ line_type: 'error', text: 'OpenRouter rejected the request.', provider_says: providerSays }),
      provenance: 'history',
    })

  it('quotes them', () => {
    const { container } = rejected('Incorrect API key provided: [redacted]')

    expect(quoted(visibleText(container), 'Incorrect API key provided: [redacted]')).toBe(true)
  })

  it('shows them as plain text, never as markup', () => {
    const words = '<img src=x onerror="alert(1)"> **bold** [link](https://e.example)'
    const { container } = rejected(words)

    expect(visibleText(container)).toContain(words)
    expect(container.querySelector('img, strong, b, a')).toBeNull()
  })

  it('shows exactly 300 code points whole', () => {
    const words = `${'a'.repeat(299)}😀`
    const { container } = rejected(words)

    expect(quoted(visibleText(container), words)).toBe(true)
  })

  it('cuts after 300 code points with an ellipsis and never splits a character', () => {
    const shown = `${'a'.repeat(299)}😀`
    const { container } = rejected(`${shown}${'b'.repeat(40)}`)

    expect(cut(visibleText(container), shown)).toBe(true)
    expect(visibleText(container)).not.toContain('😀b')
  })

  it('cuts a 301 code point message to 300', () => {
    const { container } = rejected('c'.repeat(301))

    expect(cut(visibleText(container), 'c'.repeat(300))).toBe(true)
    expect(visibleText(container)).not.toContain('c'.repeat(301))
  })

  it.each<[string | undefined]>([[undefined], ['']])('adds no quote marks when the provider sent no message (%j)', (words) => {
    const { container } = rejected(words)

    expect(visibleText(container)).toBe('OpenRouter rejected the request.')
  })

  it('shows a rejected key as one line with the provider words once (S-50)', () => {
    const toLine = adapterModules['/src/lib/system-line-adapter.ts']?.carrierToSystemLine
    if (!toLine) {
      throw new Error('BLOCKED: the carrier-to-line adapter is not implemented — required by notifications spec §11.2')
    }
    const words = 'Incorrect API key provided: [redacted]'
    const sentence = `OpenRouter rejected the API key: "${words}". Update the key in Settings → Providers.`
    const adapted = toLine({
      type: 'error',
      session_id: 's-1',
      message: 'turn failed',
      payload: {
        llm_error: {
          code: 'provider_auth_failed',
          message: sentence,
          message_assembled: true,
          provider_says: words,
          retryable: false,
        },
      },
    })
    expect(adapted, 'a failed reply is a chat line').not.toBeNull()
    const { container } = renderLine({ line: adapted as Line, provenance: 'history' })

    expect(visibleText(container)).toContain(sentence)
    expect(visibleText(container).split(words)).toHaveLength(2)
  })
})

describe('what screen readers are told (§11.1 announcements)', () => {
  const TEXT = 'The server rejected the request.'

  it('announces a line that arrives live', async () => {
    renderLine({ line: line({ line_type: 'error', text: TEXT }), provenance: 'live' })

    await waitFor(() => expect(announcedTexts().join(' ')).toContain(TEXT))
  })

  it('never announces replayed or paged history', async () => {
    renderLine({ line: line({ line_type: 'error', text: TEXT }), provenance: 'history' })
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 50))
    })

    expect(announcedTexts().join(' ')).not.toContain(TEXT)
  })
})

describe('the retry line: server sentence plus the one countdown clause (§7.4, §11.2)', () => {
  type IndicatorProps = ComponentProps<typeof ProviderRetryIndicator> & { text?: string }
  const Indicator = ProviderRetryIndicator as unknown as (props: IndicatorProps) => ReactNode
  const T0 = Date.parse('2026-01-05T09:00:00Z')
  const at = (ms: number) => new Date(T0 + ms).toISOString()
  const SENTENCE = "I can't reach P: connection refused."
  const retry = (overrides: Partial<IndicatorProps> = {}): IndicatorProps => ({
    provider: 'P',
    model: 'model-a',
    retryAt: at(8000),
    sentAt: at(0),
    receivedAt: at(0),
    attempt: 2,
    maxAttempts: 5,
    errorCode: 'network',
    text: SENTENCE,
    ...overrides,
  })

  beforeEach(() => {
    vi.useFakeTimers()
    vi.setSystemTime(T0)
  })

  it('counts down from the frame facts while the server sentence stays as sent (S-131)', () => {
    const { container } = render(<Indicator {...retry()} />)

    expect(visibleText(container)).toBe(`${SENTENCE} Retrying in 0:08 (attempt 2 of 5)…`)
    act(() => {
      vi.advanceTimersByTime(3000)
    })
    expect(visibleText(container)).toBe(`${SENTENCE} Retrying in 0:05 (attempt 2 of 5)…`)
  })

  it('keeps a sentence that names no cause as it is (S-57)', () => {
    const { container } = render(<Indicator {...retry({ text: "I can't get a reply from P yet." })} />)

    expect(visibleText(container)).toBe("I can't get a reply from P yet. Retrying in 0:08 (attempt 2 of 5)…")
  })

  it.each([['normal'], ['verbose'], ['debug']] as const)('is shown at %s while the reply waits', (level) => {
    setLevel(level)
    const { container } = render(<Indicator {...retry()} />)

    expect(visibleText(container)).toContain(`${SENTENCE} Retrying in 0:08 (attempt 2 of 5)`)
  })

  it('is a warning line from the one renderer (R-SL-1)', () => {
    const shapes = shapesOf(Warning)
    const { container } = render(<Indicator {...retry()} />)

    const hidden = Array.from(container.querySelectorAll('.sr-only')).map((element) => element.textContent?.trim() ?? '')
    expect(hidden.some((value) => value.startsWith('Warning:'))).toBe(true)
    const icons = Array.from(container.querySelectorAll('svg')).map((icon) => icon.innerHTML)
    expect(icons.some((shape) => shapes.includes(shape)), 'the warning icon').toBe(true)
  })

  it('announces each attempt once and never the ticking countdown (S-120)', () => {
    const view = render(<Indicator {...retry()} />)
    const heard = new Set<string>()
    // Every non-empty text of every live region, so a ticking countdown that is
    // announced anywhere adds entries and fails the count below.
    const listen = () => announcedTexts().filter((value) => value.trim() !== '').forEach((value) => heard.add(value))
    const wait = (seconds: number) => {
      for (let second = 0; second < seconds; second += 1) {
        act(() => {
          vi.advanceTimersByTime(1000)
        })
        listen()
      }
    }

    listen()
    wait(7)
    view.rerender(<Indicator {...retry({ attempt: 3, sentAt: at(7000), receivedAt: at(7000), retryAt: at(15000) })} />)
    listen()
    wait(7)

    expect([...heard], 'one announcement per attempt').toHaveLength(2)
    expect([...heard].every((value) => value.includes(SENTENCE))).toBe(true)
  })
})
