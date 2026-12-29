// A browser action that a dialog cut short, or that can't say whether it opened
// a new tab (#2306): the row says so, and names the note of the result. It is no
// failure either. Live, the result is the tool's text; a reloaded chat holds the
// same text as { text }. The texts are those of pkg/tools/browser (tool_click.go,
// opened_dialog.go).
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { useChatPreferencesStore } from '@/store/chatPreferences'

type RenderRow = (props: {
  args: unknown
  result: unknown
  status: { type: string }
  isError?: boolean
}) => React.ReactElement

const live = vi.hoisted((): Record<string, RenderRow> => ({}))
vi.mock('@assistant-ui/react', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@assistant-ui/react')>()),
  makeAssistantToolUI: (config: { toolName: string; render: RenderRow }) => {
    live[config.toolName] = config.render
    return config
  },
}))

import { BrowserToolReplayBlock } from './BrowserTool'

const DIALOG = 'The page opened a confirm dialog saying "Leave?". The tab is blocked until you answer it with browser_handle_dialog.'
const HALF = `${DIALOG} Only the first of the two clicks went out.`
const UNKNOWN_TAB = "It isn't known whether this click opened a new tab: looking for it failed. Call browser_list_tabs before you repeat the click."

const ways = [
  ['live', (result: object) => live['browser_click']({ args: { selector: '#go' }, result: JSON.stringify(result), status: { type: 'complete' }, isError: false })],
  ['loaded again', (result: object) => (
    <BrowserToolReplayBlock toolName="browser_click" args={{ selector: '#go' }} result={{ text: JSON.stringify(result) }} status={{ type: 'complete' }} isError={false} />
  )],
] as const

const row = () => screen.getByTestId('browser-tool-toggle')
const dot = () => row().querySelector('span[aria-hidden="true"]')

beforeEach(() => act(() => { useChatPreferencesStore.setState({ verboseChatEnabled: true }) }))
afterEach(cleanup)

describe.each(ways)('a browser action that did not get through, %s', (_way, show) => {
  it('a double click cut short by a dialog reads "Not finished" and names what is missing', () => {
    render(show({ finished: false, dialog: HALF, selector: '#go' }))
    expect(row()).toHaveTextContent('Not finished')
    expect(row()).not.toHaveTextContent(/Done|Failed/)
    expect(dot()).toHaveClass('bg-[var(--color-warning)]')
    fireEvent.click(row())
    expect(screen.getByText(HALF)).toBeInTheDocument()
    expect(screen.queryByText(/^(OK|Failed)$/)).not.toBeInTheDocument()
  })

  it('a cut-short click with an unknown new tab names both', () => {
    render(show({ finished: false, dialog: HALF, note: UNKNOWN_TAB }))
    expect(row()).toHaveTextContent('Not finished')
    fireEvent.click(row())
    expect(screen.getByText(HALF)).toBeInTheDocument()
    expect(screen.getByText(UNKNOWN_TAB)).toBeInTheDocument()
  })

  it('a finished click whose new tab is unknown shows that note instead of OK', () => {
    render(show({ success: true, selector: '#go', note: UNKNOWN_TAB }))
    expect(row()).toHaveTextContent('Done')
    fireEvent.click(row())
    expect(screen.getByText(UNKNOWN_TAB)).toBeInTheDocument()
    expect(screen.queryByText('OK')).not.toBeInTheDocument()
  })

  it('a finished click without a note still reads OK', () => {
    render(show({ success: true, selector: '#go' }))
    expect(row()).toHaveTextContent('Done')
    fireEvent.click(row())
    expect(screen.getByText('OK')).toBeInTheDocument()
  })
})
