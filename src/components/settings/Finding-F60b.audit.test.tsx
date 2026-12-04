/**
 * Finding-F60b.audit.test.tsx — Web search group must not nest a div inside
 * a p (steer-3 F60b).
 *
 * Oracle sources (never the implementation):
 *   - audit2.txt F60 (Verified) and steer-3 F60b row: the web search group
 *     rendered a <p> wrapping a Badge (a <div>) — invalid HTML nesting that
 *     React reports as a validateDOMNesting console error in development and
 *     that browsers re-parent in real DOM.
 *   - Observable outcome under test: rendering the web search group logs no
 *     such nesting warning, and no <div> inside the group has a <p> ancestor.
 *
 * The fixture puts the group in the state that renders the status badge
 * (one current, usable search provider) — the state that showed the
 * div-in-p nesting in the audit.
 *
 * Round 3c restores the console half that round 3b dropped. React 19 logs a
 * format string ("In HTML, %s cannot be a descendant of <%s>.…") and passes
 * the tags as later arguments, so the round-3 matcher over
 * args.map(String).join(' ') never saw "<div>…<p>". The matcher below runs
 * node:util format over every argument first — the same words the old spy
 * targeted, plus the two sentences React 19 actually prints
 * ("cannot be a descendant of", "cannot contain a nested"). console.error
 * and console.warn are both watched for the whole render and the row click.
 */

import { format } from 'node:util'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { IntegrationsSection } from './IntegrationsSection'
import { jsonG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'

afterEach(() => { cleanup(); vi.unstubAllGlobals(); vi.restoreAllMocks() })

const SEARCH_FIXTURE = {
  search: [{
    id: 'brave', kind: 'search', display_name: 'Brave',
    configured: false, requires_key: true, usable: true,
  }],
  voice: [],
  default_search: 'brave',
}

// Old spy (161c452d7f) filtered /validateDOMNesting|<div>.*<p>/i over a joined
// string of the raw arguments. That stays. The two extra phrases are the
// sentences React 19 prints once the format string is filled in
// (react-dom-client.development.js validateDOMNesting).
const NESTING_WARNING = /validateDOMNesting|<div>.*<p>|cannot be a descendant of|cannot contain a nested/i

function formattedConsoleLine(args: unknown[]): string {
  return format(...(args as [unknown, ...unknown[]]))
}

describe('F60b — the web search group nests validly (no div inside p)', () => {
  it('rendering the web search group logs no validateDOMNesting error and no div has a p ancestor', async () => {
    const errorLines: string[] = []
    const warnLines: string[] = []
    const errorSpy = vi.spyOn(console, 'error').mockImplementation((...args: unknown[]) => {
      errorLines.push(formattedConsoleLine(args))
    })
    const warnSpy = vi.spyOn(console, 'warn').mockImplementation((...args: unknown[]) => {
      warnLines.push(formattedConsoleLine(args))
    })

    const t = transportG1()
    t.on('GET', '/integrations/providers', () => jsonG1(SEARCH_FIXTURE))
    const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
    render(
      <QueryClientProvider client={client}>
        <IntegrationsSection part="search" />
      </QueryClientProvider>,
    )

    // Wait for the group to render its provider row (fixture: brave), then
    // click that row — the spy stays up for the render and the interaction.
    const row = await waitFor(() => screen.getByTestId('search-row-brave'), { timeout: 10_000 })
    await userEvent.click(row)

    const errorNesting = errorLines.filter((line) => NESTING_WARNING.test(line))
    const warnNesting = warnLines.filter((line) => NESTING_WARNING.test(line))
    errorSpy.mockRestore()
    warnSpy.mockRestore()
    expect(
      errorNesting,
      `F60b: rendering the web search group logged React DOM-nesting errors on console.error (a <p> wrapping a Badge <div>): ${JSON.stringify(errorNesting)}`,
    ).toEqual([])
    expect(
      warnNesting,
      `F60b: rendering the web search group logged React DOM-nesting errors on console.warn (a <p> wrapping a Badge <div>): ${JSON.stringify(warnNesting)}`,
    ).toEqual([])

    // Structural half, independent of the console: across the rendered
    // section, no <div> sits inside a <p> — paragraphs carry only text.
    const divsInP = Array.from(document.querySelectorAll('p div'))
    expect(
      divsInP,
      'F60b: the web search group rendered a <div> (Badge) inside a <p> — browsers re-parent that markup; paragraphs must not wrap block elements',
    ).toEqual([])
  })
})
