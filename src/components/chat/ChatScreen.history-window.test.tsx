// T09 whole safe far-edge eviction, B12/B34/D9/D-M1. Actual earlier action,
// full app/store/adapter and real group order. No invented store paging API.
// Five page commits at the spec's 100-row response limit walk rows 560→101;
// not a heap certification.
import { afterEach, describe, expect, it } from 'vitest'
import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { Message } from '@/lib/api/generated/openapi-types'
import { useChatStore } from '@/store/chat'
import { MAIN_ID, json } from '../../../tests/l1-room-ui/harness'
import { entry, page } from '../../../tests/chat-history-paging/fixtures'
import { openHistory, sentMessages, stopHistory, wirePage } from '../../../tests/chat-history-paging/application'

let app: Awaited<ReturnType<typeof openHistory>> | undefined
afterEach(async () => { await stopHistory(app); app = undefined })

// wirePage pins page_info.limit to 20 for its other callers; this walk pages
// at the spec's 100-row response limit (chat-history-paging spec: the limit
// is an integer from 20 to 100), so it wires the same older-mode answer with
// the page's own limit locally — page(), never a store API. A row_target
// answer is full to its declared limit, so each page declares its size.
const wirePageWithLimit = (entries: Message[], earlier: boolean, limit: number) =>
  page(entries, { sessionId: MAIN_ID, earlier, later: entries.length > 0, info: { mode: 'older', limit, min_rows: 20 } })

describe('T09 real reader-window boundary — B12/B34', () => {
  it('a 501st earlier source keeps the new prepend and evicts only the unprotected newest whole group', async () => {
    app = await openHistory(page(Array.from({ length: 40 }, (_, i) => entry(561 + i)), { sessionId: MAIN_ID, earlier: true }))
    const current = app
    const user = userEvent.setup()
    // Rows 560→101 in five pages at the spec's 100-row response limit:
    // 560→461, 460→361, 360→261 and 260→161 at limit 100, then 160→101 (60
    // rows) at its own limit 60. Every page is one real click, and the wait
    // is for the page's oldest row, as before.
    for (const [upper, size] of [
      [560, 100], [460, 100], [360, 100], [260, 100], [160, 60],
    ] as const) {
      const sources = Array.from({ length: size }, (_, i) => entry(upper - size + 1 + i))
      current.network.respond('GET', `/api/v1/sessions/${MAIN_ID}/messages`, () => json(wirePageWithLimit(sources, true, size)))
      await user.click(screen.getByRole('button', { name: /^Show earlier messages$/ }))
      await screen.findByText(`Saved row ${upper - size + 1}`, { exact: true })
    }
    const atCap = Array.from({ length: 500 }, (_, i) => `history-${101 + i}`)
    expect(useChatStore.getState().messages.map((message) => message.id), 'positive control: reader really reached500 whole groups').toStrictEqual(atCap)
    current.network.respond('GET', `/api/v1/sessions/${MAIN_ID}/messages`, () => json(wirePage([entry(100)])))
    await user.click(screen.getByRole('button', { name: /^Show earlier messages$/ }))
    await screen.findByText('Saved row 100', { exact: true })
    const expected = Array.from({ length: 500 }, (_, i) => `history-${100 + i}`)
    await waitFor(() => expect(useChatStore.getState().messages.map((message) => message.id)).toStrictEqual(expected))
    expect(screen.queryByText('Saved row 600', { exact: true }), 'distant tail is not concatenated under the reader').not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: /^Return to latest$/ })).toBeEnabled()
    expect(sentMessages(current.socket), 'paging/eviction never resends user input').toStrictEqual([])
  })
})
