// The tool line of the page snapshot and of the list of open tabs shows the
// same words with the mark around the text of the page as without it, live and
// in a saved chat.
//
// Oracle: the rendering of the same result without the mark, through the
// components the chat uses.
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { act, cleanup, fireEvent, render } from '@testing-library/react'
import type { ToolCall } from '@/lib/api'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { GenericToolCall } from './GenericToolCall'
import { renderHistoricalToolCall } from './HistoricalToolCallBlock'

const mark = (text: string) => `[UNTRUSTED_CONTENT]\n${text}\n[/UNTRUSTED_CONTENT]`
const done = { type: 'complete' } as const

const savedCall = (tool: string, text: string): ToolCall & { call_id: string } =>
  ({ id: 'call-1', call_id: 'call-1', tool, params: {}, status: 'success', result: { text }, duration_ms: 12 })

const saved = (tool: string, text: string) => (
  <>{renderHistoricalToolCall({
    tc: savedCall(tool, text), callId: 'call-1', inlineEvents: undefined, activeSessionId: 'main-mia',
    verboseChatEnabled: true, goalRecordEmpty: false, liteMode: false,
  })}</>
)

/** What the person sees with the line opened. */
function shown(ui: React.ReactElement): string {
  const { container, unmount } = render(ui)
  for (const toggle of container.querySelectorAll('[aria-expanded="false"]')) fireEvent.click(toggle)
  const text = container.textContent ?? ''
  unmount()
  return text
}

beforeEach(() => {
  act(() => useChatPreferencesStore.setState({ detailLevel: 'verbose' }))
})
afterEach(() => {
  cleanup()
})

// What browser_snapshot returns: the page's accessible outline, one line per
// element, with two-space levels and the per-(role, name) index handle.
const SNAPSHOT_BODY = [
  'RootWebArea "Sign in" index=0',
  '  heading "Sign in" index=0',
  '  textbox "Code" index=0',
  '  button "Continue" index=0',
].join('\n')

// What browser_list_tabs returns for a chat session: its own set and the
// operator's workspace-owned set, with the continuous index space and labels.
const TABS_BODY = JSON.stringify({
  active_index: 0,
  browser_started: true,
  focused_tab_set: 'this_chat_session',
  operator_tabs: [
    { index: 1, title: 'Example Account', url: 'https://shop.example/account', active: false },
  ],
  operator_tabs_active_index: 1,
  operator_tabs_state: 'open',
  state: 'open',
  tab_ownership: "'tabs' are THIS chat's own tabs — whichever agent the chat is currently on sees the same set, and no other chat sees them. 'operator_tabs' are the tabs the operator opened on this workspace, which every agent on it can see AND drive. Indices run continuously across both lists, so you pass the index shown here straight to browser_switch_tab or browser_close_tab. Switching to one of the operator's tabs takes over their browsing: your following browser_* calls act on that tab until you switch back to one of your own. If the operator is driving the browser right now, those calls are refused; open a tab of your own with browser_open_tab to go on.",
  tabs: [
    { index: 0, title: 'Example Shop', url: 'https://shop.example/', active: true },
  ],
  tabs_owner: 'this_chat_session',
})

type Case = [tool: string, line: string, body: string, words: string[]]
const CASES: Case[] = [
  ['browser_snapshot', 'Look at the page', SNAPSHOT_BODY, ['heading "Sign in" index=0', 'textbox "Code" index=0', 'button "Continue" index=0']],
  ['browser_list_tabs', 'List the open tabs', TABS_BODY, ['this_chat_session', 'Example Shop', 'shop.example', 'operator_tabs', 'Example Account', 'shop.example/account']],
]

describe('the mark around the text of a page', () => {
  it.each(CASES)('%s: the line shows the same with and without the mark, live and saved (%s)', (tool, line, body, words) => {
    const liveToday = shown(<GenericToolCall toolName={tool} args={{}} result={body} status={done} isError={false} />)
    expect(liveToday).toContain(line)
    for (const word of words) expect(liveToday).toContain(word)
    expect(liveToday).not.toContain('UNTRUSTED_CONTENT')
    expect(shown(<GenericToolCall toolName={tool} args={{}} result={mark(body)} status={done} isError={false} />)).toBe(liveToday)

    const savedToday = shown(saved(tool, body))
    expect(savedToday).toContain(line)
    for (const word of words) expect(savedToday).toContain(word)
    expect(savedToday).not.toContain('UNTRUSTED_CONTENT')
    expect(shown(saved(tool, mark(body)))).toBe(savedToday)
  })
})
