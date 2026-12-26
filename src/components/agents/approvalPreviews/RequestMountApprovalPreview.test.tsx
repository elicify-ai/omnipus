// Issue "Small faults around Skills & Tools", point 4: the folder approval
// card says "this Mac" on a server that runs Linux. Expected: the text names
// no Mac on a Linux server — a neutral word such as "this computer", or the
// real system.
//
// What the server already tells the screen: GET /api/v1/about carries `os`
// (the gateway's operating system, GOOS), and the app caches that answer
// under the ['about'] query key (the same cache the Settings → About section
// fills). This card already resolves names with best-effort reads of that
// same shared cache, so the system name is reachable the same way. Where the
// screen has no system answer (an older gateway, or the About fetch has not
// happened in this tab), the neutral wording is the expectation.
//
// Oracle: the issue's Done-when — "The folder card names no Mac on a Linux
// server." A server that reports macOS (os 'darwin') may keep naming the
// Mac; that control pins today's behaviour where it is correct.
//
// Real component, real shared query cache seeded at the keys the app uses
// (the same pattern ToolApprovalModal.readablePreviews.test.tsx documents);
// no HTTP, no stores mocked.

import { describe, it, expect, afterEach } from 'vitest'
import { render, screen, cleanup } from '@testing-library/react'
import { queryClient } from '@/lib/queryClient'
import { workspacesQueryKeys } from '@/lib/api'
import { RequestMountApprovalPreview } from './RequestMountApprovalPreview'

const SESSION_ID = 'sess-mount-card'

function seedWorkspaceName(): void {
  queryClient.setQueryData(['sessions'], [{ id: SESSION_ID, workspace_id: 'ws-1' }])
  queryClient.setQueryData(workspacesQueryKeys.list({ status: 'active' }), [
    { id: 'ws-1', name: 'Acme Backend' },
  ])
}

function seedAbout(os: string): void {
  queryClient.setQueryData(['about'], {
    version: '0.0.0-test',
    go_version: 'go1.24.0',
    os,
    arch: 'amd64',
    uptime_seconds: 1,
    preview_enabled: true,
  })
}

function renderCard(): void {
  render(
    <RequestMountApprovalPreview
      args={{ host_path: '/srv/projects/api', reason: 'to install dependencies and run the build' }}
      toolName="request_mount"
      agentId="agent-jim"
      agentName="Jim"
      sessionId={SESSION_ID}
    />,
  )
}

// The muted reading-access line: the sentence the issue quotes.
function readingLine(): string {
  const line = screen.getByText(/can already read files anywhere/)
  return line.textContent ?? ''
}

describe('the folder card names no Mac on a Linux server', () => {
  afterEach(() => {
    cleanup()
    queryClient.removeQueries()
  })

  it('uses no Mac naming when the server reports Linux', () => {
    seedWorkspaceName()
    seedAbout('linux')
    renderCard()
    expect(readingLine(), 'the reading-access line is still shown').toMatch(/can already read files anywhere/)
    expect(readingLine(), 'the server runs Linux: the card must not name a Mac').not.toMatch(/\bMac\b|macOS/i)
  })

  it('uses no Mac naming when the screen has no system answer', () => {
    seedWorkspaceName()
    renderCard()
    expect(readingLine(), 'the reading-access line is still shown').toMatch(/can already read files anywhere/)
    expect(readingLine(), 'no system answer: the card stays neutral').not.toMatch(/\bMac\b|macOS/i)
  })

  it('may still name the Mac when the server reports macOS', () => {
    seedWorkspaceName()
    seedAbout('darwin')
    renderCard()
    // Control: today's wording is correct on a Mac, so nothing forbids it.
    expect(readingLine()).toMatch(/can already read files anywhere/)
  })
})
