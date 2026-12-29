// The shared chat list is read page by page. Rule: 200 chats per page, and a
// read that was stopped asks for no further page. Only fetch is replaced.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { sessionsQueryOptions } from './sessionQueries'

type Page = { sessions: unknown[]; next_cursor?: string }

let requests: { url: string; signal: AbortSignal | null | undefined }[]
let answer: (url: string) => Promise<Page>

function chat(id: string) {
  return {
    id, agent_id: 'mia', title: id, type: 'chat', status: 'active',
    created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z',
    channel: 'webchat', stats: {
      tokens_in: 0, tokens_out: 0, tokens_total: 0, cost: 0, tool_calls: 0, message_count: 1,
    }, partitions: [], agent_ids: ['mia'],
  }
}

beforeEach(() => {
  requests = []
  vi.stubGlobal('fetch', vi.fn(async (input: string | URL, init?: RequestInit) => {
    const url = String(input)
    requests.push({ url, signal: init?.signal })
    return new Response(JSON.stringify(await answer(url)), {
      status: 200, headers: { 'Content-Type': 'application/json' },
    })
  }))
})

afterEach(() => vi.unstubAllGlobals())

describe('the shared chat list', () => {
  it('reads 200 chats per page, every page, with the stop signal on each request', async () => {
    const pages: Page[] = [
      { sessions: [chat('a')], next_cursor: '200' },
      { sessions: [chat('b')], next_cursor: '400' },
      { sessions: [chat('c')] },
    ]
    answer = async () => pages[requests.length - 1]
    const { signal } = new AbortController()

    const chats = await sessionsQueryOptions.queryFn({ signal })

    expect(chats.map((session) => session.id)).toEqual(['a', 'b', 'c'])
    expect(requests.map(({ url }) => url)).toEqual([
      '/api/v1/sessions?limit=200',
      '/api/v1/sessions?limit=200&offset=200',
      '/api/v1/sessions?limit=200&offset=400',
    ])
    for (const request of requests) expect(request.signal).toBe(signal)
  })

  it('a stopped read asks for no further page', async () => {
    const controller = new AbortController()
    answer = async () => {
      // Stopped while the first page is on its way; the page still arrives.
      controller.abort()
      return { sessions: [chat('a')], next_cursor: '200' }
    }

    await expect(sessionsQueryOptions.queryFn({ signal: controller.signal })).rejects.toThrow()
    expect(requests).toHaveLength(1)
  })
})
