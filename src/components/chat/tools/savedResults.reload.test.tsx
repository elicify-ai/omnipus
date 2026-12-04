// Oracle: #2059 round 9 (silent-failure review F3, widened sweep) -- a tool
// card shows a reloaded call the same as it showed it live. Live, a string
// tool result is the bare tool text. A saved history page wraps that same text
// as { text: "<tool text>" } (pkg/agent/tool_result_transcript.go::
// projectRecordedResult), or { error: true, text } for a synchronous delegate
// failure (pkg/agent/delegate_result.go::buildSyncDelegateResult). So every
// card below is rendered twice from the same tool text -- once bare (live),
// once wrapped (saved) -- and the two renders must be identical, expanded.
//
// Live texts are the shapes the Go tools produce: browser tools marshal
// through pkg/tools/browser/tools.go::jsonResult (browser.evaluate
// {"result": v}, browser.get_text {"text": …}, navigate {url, title});
// create_email_draft's fields are the card's own CreateEmailDraftResult. The
// delegation denial is the exact saved result captured from the validator
// instance (Jim's chat, 2026-12-04).
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render } from '@testing-library/react'
import type { ToolCall } from '@/lib/api'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { BrowserToolReplayBlock } from './BrowserTool'
import { BrowserNavigateBlock } from './BrowserNavigate'
import { DraftLinkBlock } from './DraftLink'
import { detectToolResultSentinels } from './toolResultSentinels'
import { resolveToolResult } from './toolResultDisplay'
import { ToolCallBadge } from '../ToolCallBadge'

vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return { ...actual, useNavigate: () => vi.fn() }
})

const saved = (text: string) => ({ text })

/** Renders, opens every closed disclosure, and returns the markup. */
function expanded(node: React.ReactElement): string {
  const { container, unmount } = render(node)
  for (let guard = 0; guard < 5; guard++) {
    const closed = [...container.querySelectorAll('[aria-expanded="false"]')]
    if (closed.length === 0) break
    for (const toggle of closed) fireEvent.click(toggle)
  }
  const html = container.innerHTML
  unmount()
  return html
}

beforeEach(() => {
  act(() => { useChatPreferencesStore.setState({ verboseChatEnabled: true }) })
})

afterEach(() => {
  cleanup()
})

describe('#2059 round 9 -- browser cards read a saved result as live', () => {
  const status = { type: 'complete' }

  it('browser.evaluate shows the same result', () => {
    const text = '{"result":42}'
    const block = (result: unknown) => <BrowserToolReplayBlock toolName="browser.evaluate" args={{ expression: '6*7' }} result={result} status={status} isError={false} />
    const live = expanded(block(text))
    expect(live, 'instrument: live shows the evaluated value, not the JSON text').not.toContain('{"result":42}')
    expect(expanded(block(saved(text))), 'saved { text } renders exactly as live').toBe(live)
  })

  it('browser.get_text shows the same page text', () => {
    const text = '{"text":"Hello from the page"}'
    const block = (result: unknown) => <BrowserToolReplayBlock toolName="browser.get_text" args={{}} result={result} status={status} isError={false} />
    const live = expanded(block(text))
    expect(live, 'instrument: live shows the page text').toContain('Hello from the page')
    expect(expanded(block(saved(text))), 'saved { text } renders exactly as live').toBe(live)
  })

  it('browser.navigate shows the same page title', () => {
    const text = '{"url":"https://example.com/","title":"Example Domain"}'
    const block = (result: unknown) => <BrowserNavigateBlock toolName="browser.navigate" args={{ url: 'https://example.com/' }} result={result} isRunning={false} />
    const live = expanded(block(text))
    expect(live, 'instrument: live shows the page title').toContain('Example Domain')
    expect(expanded(block(saved(text))), 'saved { text } renders exactly as live').toBe(live)
  })
})

describe('#2059 round 9 -- the email draft card reads a saved result as live', () => {
  it('create_email_draft shows the same created draft', () => {
    const text = '{"created":true,"message_id":"<draft-1@example.test>","uid":7,"uidvalidity":3,"chat_link":"/#/workspaces/ws-1/mail/mia/drafts/3-7"}'
    const block = (result: unknown) => <DraftLinkBlock toolName="create_email_draft" args={{ to: 'ana@example.test', subject: 'Harbour log' }} result={result} isRunning={false} />
    const live = expanded(block(text))
    expect(live, 'instrument: live offers the created draft').toContain('Open draft')
    expect(expanded(block(saved(text))), 'saved { text } renders exactly as live').toBe(live)
  })
})

describe('#2059 round 9 -- a saved delegation refusal is still recognised', () => {
  const DENIAL = '{"error":"delegation_denied","policy":"trust_set","reason":"delegation to agent \\"mia\\" is not permitted in this workspace","target_agent_id":"mia","tool":"delegate"}'

  it('the captured { error: true, text } refusal is the same sentinel as the live object', () => {
    const live = JSON.parse(DENIAL) as unknown
    expect(detectToolResultSentinels(live).delegationFailure, 'instrument: the live denial is recognised').toEqual(live)
    expect(detectToolResultSentinels({ error: true, text: DENIAL }).delegationFailure, 'the saved denial is recognised the same').toEqual(live)
    expect(resolveToolResult({ error: true, text: DENIAL }), 'the card shows it as a refusal, as live').toEqual(resolveToolResult(live))
  })

  it('a successful result whose text only looks like a refusal stays text, as live (review F4)', () => {
    // e.g. a bash command that printed a captured denial and exited 0: live it is
    // ordinary text; only a failed call's saved { error: true, text } is a refusal.
    const output = JSON.stringify({ error: 'delegation_denied', policy: 'trust_set', reason: 'A captured example, not this command\u2019s outcome', target_agent_id: 'mia', tool: 'delegate' })
    expect(resolveToolResult(output), 'instrument: live it is text').toEqual({ kind: 'text', text: output })
    expect(detectToolResultSentinels({ text: output }).any, 'saved success is no refusal').toBe(false)
    expect(resolveToolResult({ text: output }), 'saved success stays text').toEqual({ kind: 'text', text: output })
    expect(resolveToolResult({ error: false, text: output }), 'an explicit error: false stays text too').toEqual({ kind: 'text', text: output })
  })

  it('a saved synchronous delegate failure shows its text, as live', () => {
    const text = 'sub-turn reported an error'
    expect(resolveToolResult(text), 'instrument: live shows the text').toEqual({ kind: 'text', text })
    expect(resolveToolResult({ error: true, text }), 'saved { error, text } shows the same text').toEqual({ kind: 'text', text })
  })
})

describe('#2059 round 9 -- the plain tool badge shows a saved result as live', () => {
  it('the Result pane shows the tool text, not its saved wrapper', () => {
    const text = 'notes.md:3:harbour lamp checked'
    const call = (result: unknown): ToolCall & { call_id: string } => ({ id: 'call-grep', call_id: 'call-grep', tool: 'grep', status: 'success', params: { pattern: 'harbour' }, result, duration_ms: 4 })
    const live = expanded(<ToolCallBadge toolCall={call(text)} />)
    expect(live, 'instrument: live shows the tool text').toContain(text)
    expect(expanded(<ToolCallBadge toolCall={call(saved(text))} />), 'saved { text } renders exactly as live').toBe(live)
  })
})
