// The line of a browser tool in the chat says in everyday words what the agent
// was asked to do (#2306): a picture of the visible part is not a full page, a
// scroll is no hover. Oracle: the agreed list of wordings, one row per kind,
// each once live and once in a chat that is loaded again.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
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

import { ToolCallBadge } from '../ToolCallBadge'
import { GenericToolCall } from './GenericToolCall'
import { renderHistoricalToolCall } from './HistoricalToolCallBlock'
import './BrowserNavigate'
import './BrowserTool'

const LINES: [tool: string, args: Record<string, unknown>, line: string][] = [
  ['browser_navigate', { url: 'https://shop.example/checkout?token=t0psecret#pay' }, 'Open shop.example/checkout'],
  ['browser_navigate', { url: 'shop example?token=t0psecret' }, 'Open an address'],
  ['browser_navigate', { action: 'back' }, 'Go back'],
  ['browser_navigate', { action: 'forward' }, 'Go forward'],
  ['browser_navigate', { view: { preset: 'phone' } }, 'Phone size'],
  ['browser_navigate', { view: { width: 500, height: 700 } }, 'Other screen size'],
  ['browser_navigate', { view: { off: true } }, 'Normal screen size'],
  ['browser_navigate', { answers: [{ address: '*' }] }, 'Use imitated answers'],
  ['browser_navigate', { answers: [] }, 'Stop imitated answers'],
  ['browser_click', { role: 'button', name: 'Continue' }, 'Click "Continue"'],
  ['browser_click', { text: 'Continue' }, 'Click "Continue"'],
  ['browser_click', { selector: '#go > button' }, 'Click an element'],
  ['browser_click', { x: 10, y: 20 }, 'Click a point on the page'],
  ['browser_click', { text: 'Card', count: 2 }, 'Double-click "Card"'],
  ['browser_click', { text: 'Card', button: 'right' }, 'Right-click "Card"'],
  ['browser_click', { text: 'Card', drag_to: { text: 'Bin' } }, 'Drag "Card"'],
  ['browser_type', { role: 'textbox', name: 'E-mail', text: 't0psecret' }, 'Fill in "E-mail"'],
  ['browser_type', { selector: '#mail', text: 't0psecret' }, 'Fill in a field'],
  ['browser_type', { fields: [{ name: 'A', text: 't0psecret' }, { name: 'B', text: 'x' }, { name: 'C', checked: true }] }, 'Fill in 3 fields'],
  ['browser_type', { name: 'Password', saved_login: 'password' }, 'Fill in the saved login'],
  ['browser_type', { name: 'Code', ask_person: 'Which code did you get?' }, 'Ask for the code on a card'],
  ['browser_screenshot', {}, 'Picture of the whole page'],
  ['browser_screenshot', { area: 'page' }, 'Picture of the whole page'],
  ['browser_screenshot', { area: 'view' }, 'Picture of the visible part'],
  ['browser_screenshot', { area: 'element', name: 'Chart', role: 'img' }, 'Picture of one element'],
  ['browser_screenshot', { format: 'pdf', paper: 'A4' }, 'Save as PDF'],
  ['browser_screenshot', { record: 'start' }, 'Start recording'],
  ['browser_screenshot', { record: 'stop' }, 'Stop recording'],
  ['browser_get_text', {}, 'Read the page'],
  ['browser_get_text', { text: 'Order total' }, 'Read "Order total"'],
  ['browser_get_text', { selector: '#total' }, 'Read an element'],
  ['browser_get_text', { find: 'refund' }, 'Search the page'],
  ['browser_get_text', { source: 'messages', level: 'all' }, "Read the page's messages"],
  ['browser_get_text', { source: 'network', request: 4 }, "Read the page's network requests"],
  ['browser_wait', { text: 'Order sent', timeout_ms: 9000 }, 'Wait for "Order sent"'],
  ['browser_wait', { selector: '#done' }, 'Wait for an element'],
  ['browser_wait', { text: 'Loading', state: 'gone' }, 'Wait until "Loading" is gone'],
  ['browser_wait', { state: 'download' }, 'Wait for the download'],
  ['browser_wait', { text: 'Approve', state: 'gone', ask_person: 'Tap 47 on your phone' }, 'Ask on a card and wait'],
  ['browser_evaluate', { js: 'document.cookie = "t0psecret"' }, 'Script'],
  ['browser_hover', { text: 'Menu' }, 'Point at "Menu"'],
  ['browser_hover', { scroll: 'down', amount: 600 }, 'Scroll down'],
  ['browser_hover', { scroll: 'bottom' }, 'Scroll to the bottom'],
  ['browser_hover', { scroll: 'into_view', text: 'Reviews' }, 'Scroll to "Reviews"'],
  ['browser_press_key', { key: 'Ctrl+A' }, 'Press Ctrl+A'],
  ['browser_press_key', { key: 'q' }, 'Press a key'],
  ['browser_select_option', { name: 'Country', label: 't0psecret' }, 'Choose in "Country"'],
  ['browser_select_option', { selector: '#land', value: 't0psecret' }, 'Choose in a list'],
  ['browser_upload_file', { path: 't0psecret.pdf' }, 'Upload a file'],
  ['browser_open_tab', { url: 'https://shop.example/?token=t0psecret' }, 'Open a new tab'],
  ['browser_switch_tab', { index: 1 }, 'Switch to another tab'],
  ['browser_close_tab', { index: 1 }, 'Close a tab'],
  ['browser_list_tabs', {}, 'List the open tabs'],
  ['browser_snapshot', {}, 'Look at the page'],
  ['browser_snapshot', { find: 'refund' }, 'Search the page'],
  ['browser_steps', { steps: [{ tool: 'browser_type', arguments: { text: 't0psecret' } }, { tool: 'browser_click' }] }, 'Carry out 2 steps'],
  ['browser_handle_dialog', { accept: true, prompt_text: 't0psecret' }, "Confirm the page's message"],
  ['browser_handle_dialog', {}, "Dismiss the page's message"],
  ['browser_handover', { reason: 'Please solve the check' }, 'Ask you to take over the browser'],
  ['browser_login', { action: 'save', name: 't0psecret' }, 'Save the sign-in'],
  ['browser_login', { action: 'load', name: 't0psecret' }, 'Load a saved sign-in'],
  ['browser_login', { action: 'list' }, 'List the saved sign-ins'],
  ['browser_login', { action: 'clear' }, 'Sign out of the website'],
  ['browser_login', { action: 'delete', name: 't0psecret' }, 'Delete a saved sign-in'],
]

const call = (tool: string, params: Record<string, unknown>): ToolCall & { call_id: string } =>
  ({ id: 'call-1', call_id: 'call-1', tool, params, status: 'success', result: { text: '{"success":true}' }, duration_ms: 12 })

const ways = {
  live: (tool: string, args: Record<string, unknown>) => {
    const props = { args, result: '{"success":true}', status: { type: 'complete' } as const, isError: false }
    return liveRows[tool]?.(props) ?? <GenericToolCall toolName={tool} {...props} />
  },
  'loaded again': (tool: string, args: Record<string, unknown>) => (
    <>{renderHistoricalToolCall({
      tc: call(tool, args), callId: 'call-1', inlineEvents: undefined, activeSessionId: 'main-mia',
      verboseChatEnabled: true, goalRecordEmpty: false, liteMode: false,
    })}</>
  ),
}

beforeEach(() => act(() => useChatPreferencesStore.setState({ verboseChatEnabled: true })))
afterEach(cleanup)

describe.each(Object.entries(ways))('the line of a browser tool, %s', (_way, show) => {
  it.each(LINES)('%s %j reads: %s', (tool, args, line) => {
    render(show(tool, args))
    // One element holds exactly this line: nothing before or behind it.
    expect(screen.getByText(line)).toBeInTheDocument()
    // The closed step shows nothing that was typed, chosen or kept secret.
    expect(document.body.textContent).not.toContain('t0psecret')
    expect(document.body.textContent).not.toMatch(/no selector|no expression|full page|Browser [a-z]/)
  })
})

it.each(Object.entries(ways).flatMap(([way, show]) => [
  [way, 'typed text', show, 'browser_type', { name: 'Subject', text: 'typed-9f2' }, 'Fill in "Subject"', 'typed-9f2'],
  [way, 'a password', show, 'browser_type', { name: 'Password', text: 'Pa55-word-9f2' }, 'Fill in "Password"', 'Pa55-word-9f2'],
  [way, 'what follows the ?', show, 'browser_navigate', { url: 'https://shop.example/reset?code=9f2-code' }, 'Open shop.example/reset', '9f2-code'],
] as const))('%s: the line never contains %s', (_way, _what, show, tool, args, line, hidden) => {
  const { container } = render(show(tool, args))
  expect(screen.getByText(line)).toBeInTheDocument()
  // In the markup too: a tooltip or a label is read out as well.
  expect(container.innerHTML).not.toContain(hidden)
})

it('every browser tool has a row in the list', () => {
  expect(new Set(LINES.map(([tool]) => tool)).size).toBe(20)
})

it('the plain list of tool calls uses the same words', () => {
  render(<ToolCallBadge toolCall={call('browser_hover', { scroll: 'down' })} />)
  expect(screen.getByText('Scroll down')).toBeInTheDocument()
})

it('a long result that was shortened when the chat was loaded again uses the same words', () => {
  const tc = { ...call('browser_snapshot', {}), result: { _history_preview: true, original_size_bytes: 51201, preview: 'Heading' } }
  render(<>{renderHistoricalToolCall({
    tc, callId: 'call-1', inlineEvents: undefined, activeSessionId: 'main-mia',
    verboseChatEnabled: true, goalRecordEmpty: false, liteMode: false,
  })}</>)
  expect(screen.getByText('Look at the page')).toBeInTheDocument()
  expect(screen.getByText('50.0 KiB')).toBeInTheDocument()
})

it.each(Object.entries(ways))('the opened step names an address only if one was opened, %s', (_way, show) => {
  const { unmount } = render(show('browser_navigate', { action: 'back' }))
  fireEvent.click(screen.getByTestId('browser-navigate-toggle'))
  expect(document.body.textContent).not.toContain('unknown')
  unmount()
  render(show('browser_navigate', { url: 'https://shop.example/checkout?step=2' }))
  fireEvent.click(screen.getByTestId('browser-navigate-toggle'))
  expect(screen.getByText('https://shop.example/checkout?step=2')).toBeInTheDocument()
})

it('an older chat with the dotted name uses the same words', () => {
  render(ways['loaded again']('browser.screenshot', {}))
  expect(screen.getByText('Picture of the whole page')).toBeInTheDocument()
})

it('long words are cut after 60 characters', () => {
  render(ways.live('browser_click', { text: 'x'.repeat(61) }))
  expect(screen.getByText(`Click "${'x'.repeat(60)}…"`)).toBeInTheDocument()
})

it('another tool keeps its name', () => {
  render(ways.live('list_tasks', { text: 'Menu' }))
  expect(screen.getByText('List tasks')).toBeInTheDocument()
})
