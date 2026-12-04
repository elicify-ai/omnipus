/**
 * Finding-F60b.audit.test.tsx — Web search group must not nest a div inside
 * a p (steer-3 F60b).
 *
 * Oracle sources (never the implementation):
 *   - audit2.txt F60 (Verified) and steer-3 F60b row: the web search group
 *     rendered a <p> wrapping a Badge (a <div>) — invalid HTML nesting that
 *     React reports as a validateDOMNesting console error in development and
 *     that browsers re-parent in real DOM.
 *   - Observable outcome under test: no <div> inside the group has a <p>
 *     ancestor.
 *
 * The fixture puts the group in the state that renders the status badge
 * (one current, usable search provider) — the state that showed the
 * div-in-p nesting in the audit.
 */

import { afterEach, describe, expect, it, vi } from 'vitest'
import { cleanup, render, screen, waitFor } from '@testing-library/react'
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

describe('F60b — the web search group nests validly (no div inside p)', () => {
  it('no div rendered by the web search group has a p ancestor', async () => {
    // The structural walk below is the whole test, by decision (round 3b):
    // the former console-spy half is dropped. Its matcher
    // (/validateDOMNesting|<div>.*<p>/ over stringified args) cannot match
    // React 19's logging — React 19 logs a format string with %s
    // placeholders and passes <div> and p as separate arguments, so neither
    // the word nor the literal markup appears in any joined string — and it
    // demonstrably caught nothing (round-2 red run, TA note 2 confirmed by
    // the FE second look). The structural walk is implementation-independent
    // and was the half that carried the red proof (red-r3-a2cc80be7.log).
    const t = transportG1()
    t.on('GET', '/integrations/providers', () => jsonG1(SEARCH_FIXTURE))
    const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
    render(
      <QueryClientProvider client={client}>
        <IntegrationsSection part="search" />
      </QueryClientProvider>,
    )

    // Wait for the group to render its provider row (fixture: brave).
    await waitFor(() => expect(screen.getByTestId('search-row-brave')).toBeInTheDocument(), { timeout: 10_000 })

    // Across the rendered section, no <div> sits inside a <p> — paragraphs
    // carry only text.
    const divsInP = Array.from(document.querySelectorAll('p div'))
    expect(
      divsInP,
      'F60b: the web search group rendered a <div> (Badge) inside a <p> — browsers re-parent that markup; paragraphs must not wrap block elements',
    ).toEqual([])
  })
})
