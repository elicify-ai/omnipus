// The sidebar always reads the active workspace list. Rule: a screen part that
// only needs workspace names shares that one read and sends no second one.
// Only fetch is replaced.
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, render, waitFor } from '@testing-library/react'
import { QueryClientProvider, useQuery } from '@tanstack/react-query'
import { ParticipantMessageRow } from '@/components/chat/ParticipantLabels'
import { UnsentNotice } from '@/components/chat/composer/UnsentNotice'
import { EmailMailboxPanel } from '@/components/connectors/EmailMailboxPanel'
import { queryClient } from '@/lib/queryClient'
import { activeWorkspacesQueryOptions } from '@/lib/workspaceQueries'
import type { ChatMessage } from '@/store/chat'

const guestMessage: ChatMessage = {
  id: 'guest-1', role: 'user', content: 'Hello', timestamp: '2026-12-27T08:00:00Z', status: 'done',
  participant: { kind: 'human', display_name: 'Alice' },
} as ChatMessage

let requests: string[]

function Sidebar() {
  useQuery({ ...activeWorkspacesQueryOptions, staleTime: 30_000 })
  return null
}

function App({ children }: { children: ReactNode }) {
  return <QueryClientProvider client={queryClient}><Sidebar />{children}</QueryClientProvider>
}

beforeEach(() => {
  queryClient.clear()
  requests = []
  vi.stubGlobal('fetch', vi.fn(async (input: string | URL) => {
    const url = String(input)
    requests.push(url)
    const body = url.startsWith('/api/v1/sessions') ? { sessions: [] } : []
    return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
  }))
})

afterEach(() => {
  cleanup()
  queryClient.clear()
  vi.unstubAllGlobals()
})

describe('workspace names come from the one active list', () => {
  it.each<[string, () => ReactNode]>([
    ['the sender label of a chat message', () => <ParticipantMessageRow message={guestMessage} />],
    ['the unsent messages notice', () => <UnsentNotice focusComposer={() => {}} />],
    ['the mailbox settings', () => <EmailMailboxPanel open onOpenChange={() => {}} mailbox={null} mailboxes={[]} />],
  ])('%s adds no workspace request', async (_name, part) => {
    render(<App>{part()}</App>)
    // The part's own agents request shows that it really started its reads.
    await waitFor(() => expect(requests).toContain('/api/v1/agents'))
    await waitFor(() => expect(queryClient.isFetching()).toBe(0))
    expect(requests.filter((url) => url.startsWith('/api/v1/workspaces'))).toEqual(['/api/v1/workspaces?status=active'])
  })
})
