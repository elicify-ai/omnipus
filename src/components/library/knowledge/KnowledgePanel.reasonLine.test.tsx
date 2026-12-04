// KnowledgePanel.reasonLine.test.tsx — #2085: what the knowledge box's reason
// line may show when the knowledge-base check fails.
//
// ORACLE. Chief Architect ruling on #2085 (2026-12-04): the reason line shows
// the server's own reason ONLY for 4xx answers (404 "workspace not found" and
// the Library's own guidance). A 5xx keeps the generic text
// (src/lib/api-error.ts defaultUserMessage): a 5xx body can carry internal
// errors or paths. Network errors (no body) already fall back to generic.
//
// MOCK BOUNDARY. Only the network is a stand-in: `loadInfo` rejects with the
// ApiError the real client builds from a real Response
// (ApiError.fromResponse), so the body handling is the production one.
// The 4xx bodies are the gateway's own (pkg/gateway/rest_knowledge.go
// handleKnowledge / handleKnowledgeInfo).

import { describe, it, expect } from 'vitest'
import { render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'

import { ApiError } from '@/lib/api-error'
import { KnowledgePanel } from './KnowledgePanel'

async function serverError(status: number, body: string): Promise<ApiError> {
  return ApiError.fromResponse(new Response(body, { status, headers: { 'content-type': 'application/json' } }))
}

async function reasonLineFor(error: ApiError): Promise<string> {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={client}>
      <KnowledgePanel workspaceId="ws_7f3a" path="notes" loadInfo={() => Promise.reject(error)} />
    </QueryClientProvider>,
  )
  return (await screen.findByTestId('knowledge-panel-error-reason')).textContent ?? ''
}

const GENERIC_5XX = 'The server is unavailable. Please try again in a moment.'

describe('#2085 knowledge reason line: server reason for 4xx only', () => {
  it.each([500, 503])('RED: a %i WITH a body shows the generic text, never the body', async (status) => {
    const reason = await reasonLineFor(await serverError(status, '{"error":"internal path /var/x"}'))
    expect(reason, 'the 5xx body text must not reach the screen').not.toContain('internal path')
    expect(reason, 'the 5xx body text must not reach the screen').not.toContain('/var/x')
    expect(reason, 'the generic 5xx text (api-error.ts)').toContain(GENERIC_5XX)
  })

  it('guard: a 404 "workspace not found" shows the server reason', async () => {
    const reason = await reasonLineFor(await serverError(404, '{"error":"workspace not found"}'))
    expect(reason).toContain('workspace not found')
  })

  it.each([
    [403, 'path resolves outside the workspace work tree'],
    [400, 'invalid path'],
  ])('guard: a %i Library guidance answer shows the server reason', async (status, text) => {
    const reason = await reasonLineFor(await serverError(status, JSON.stringify({ error: text })))
    expect(reason).toContain(text)
  })
})
