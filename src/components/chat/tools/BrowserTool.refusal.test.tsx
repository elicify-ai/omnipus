// A browser tool that refuses a call answers in plain words, not with JSON. The
// opened step shows that reason as it is and to its end (#2306). A call that
// succeeded with something unreadable is still named as a broken result.
//
// Oracle: the reason as the server sent it. Live, the result is the tool's text;
// a loaded chat holds it as { error: true, text }.
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render } from '@testing-library/react'
import type { ToolCall } from '@/lib/api'
import { useChatPreferencesStore } from '@/store/chatPreferences'

type RenderRow = (props: {
  args: unknown
  result: unknown
  status: { type: string }
  isError?: boolean
}) => React.ReactElement

const liveRows = vi.hoisted((): Record<string, RenderRow> => ({}))
vi.mock('@assistant-ui/react', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@assistant-ui/react')>()),
  makeAssistantToolUI: (config: { toolName: string; render: RenderRow }) => {
    liveRows[config.toolName] = config.render
    return config
  },
}))

import { GenericToolCall } from './GenericToolCall'
import { renderHistoricalToolCall } from './HistoricalToolCallBlock'
import './BrowserNavigate'
import './BrowserTool'

const REASON = 'browser_type: field 2 (role=textbox name="Missing field"): element role=textbox name="Missing field" '
  + 'not found after 7.4 s, neither in the page nor in its 0 embedded pages and open web components. No field was filled.'
const block = (text: string) => `[UNTRUSTED_CONTENT]\n${text}\n[/UNTRUSTED_CONTENT]`

const OWN_ROW = ['browser_click', 'browser_type', 'browser_wait', 'browser_evaluate', 'browser_get_text', 'browser_screenshot', 'browser_navigate']
const TOOLS = [
  ...OWN_ROW,
  ...OWN_ROW.map((tool) => tool.replace('_', '.')),
  'browser_close_tab', 'browser_handle_dialog', 'browser_handover', 'browser_hover', 'browser_list_tabs', 'browser_login',
  'browser_open_tab', 'browser_press_key', 'browser_select_option', 'browser_snapshot', 'browser_steps', 'browser_switch_tab',
  'browser_upload_file',
]

function live(tool: string, result: string, isError: boolean) {
  const props = { args: {}, result, status: { type: 'complete' }, isError }
  return liveRows[tool]?.(props) ?? <GenericToolCall toolName={tool} {...props} status={{ type: 'complete' }} />
}

function loaded(tool: string, text: string, isError: boolean) {
  const tc: ToolCall & { call_id: string } = {
    id: 'call-1', call_id: 'call-1', tool, params: {}, duration_ms: 12,
    status: isError ? 'error' : 'success', result: isError ? { error: true, text } : { text },
  }
  return (
    <>{renderHistoricalToolCall({
      tc, callId: 'call-1', inlineEvents: undefined, activeSessionId: 'main-mia',
      verboseChatEnabled: true, goalRecordEmpty: false, liteMode: false,
    })}</>
  )
}

/** What the person reads with the step opened. */
function shown(ui: React.ReactElement): string {
  const { container } = render(ui)
  for (const toggle of container.querySelectorAll('[aria-expanded="false"]')) fireEvent.click(toggle)
  return container.textContent ?? ''
}

beforeEach(() => {
  vi.spyOn(console, 'warn').mockImplementation(() => {})
  act(() => useChatPreferencesStore.setState({ verboseChatEnabled: true }))
})
afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

it('instrument: the seven tools with a row of their own are looked at in that row', () => {
  expect(OWN_ROW.filter((tool) => !liveRows[tool] || !liveRows[tool.replace('_', '.')])).toEqual([])
})

it.each(TOOLS.flatMap((tool) => [[tool, 'live', live], [tool, 'loaded again', loaded]] as const))(
  '%s, %s: a refusal shows its whole reason, and as nothing else', (tool, _way, show) => {
    const text = shown(show(tool, block(REASON), true))
    expect(text).toContain(REASON)
    expect(text).toContain('Failed')
    expect(text).not.toMatch(/Malformed|UNTRUSTED_CONTENT/)
  },
)

it.each(['browser_click', 'browser_type', 'browser_wait', 'browser_evaluate'].flatMap(
  (tool) => [[tool, 'live', live], [tool, 'loaded again', loaded]] as const,
))('%s, %s: a successful call with an unreadable result still says so', (tool, _way, show) => {
  expect(shown(show(tool, block('{"success": tr'), false))).toContain('Malformed result (expected JSON): {"success": tr')
})
