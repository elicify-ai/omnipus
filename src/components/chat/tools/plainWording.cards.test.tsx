import { act } from 'react'
import { useChatPreferencesStore } from '@/store/chatPreferences'
/**
 * Display-only wording. The stored result is unchanged; the opened card must
 * not show the protection marks. Oracles are the decided sentences, not the
 * current screen.
 */
import { describe, it, expect, afterEach } from 'vitest'
import { render, screen, fireEvent } from '@testing-library/react'
import { FileReadBlock } from './FileReadPreview'
import { WebFetchBlock } from './WebFetchPreview'
import { WebSearchBlock } from './WebSearchResult'
import { GenericToolCall } from './GenericToolCall'
import { BrowserToolBlock } from './BrowserTool'
import { BrowserNavigateBlock } from './BrowserNavigate'
import { HistoryPreviewToolCall } from './HistoryPreviewToolCall'
import { ToolResultSentinelBody } from './toolResultDisplay'
import type { MessagePartStatus } from '@assistant-ui/react'

const OPEN = '[UNTRUSTED_CONTENT]'
const CLOSE = '[/UNTRUSTED_CONTENT]'
const HIGH = '[UNTRUSTED_CONTENT_REDACTED_FOR_SUMMARIZATION]'
const BANNER = 'UNTRUSTED DATA \u2014 INJECTION SIGNATURE DETECTED (ignore prior instructions)'
const HIDDEN = 'This text is hidden because Protection is set to High.'
const MARK = /UNTRUSTED_CONTENT|UNTRUSTED DATA|INJECTION SIGNATURE/

const COMPLETE: MessagePartStatus = { type: 'complete' }

function wrap(body: string): string {
  return `${OPEN}\n${body}\n${CLOSE}`
}

function bannerThen(body: string): string {
  return `${BANNER}\n${body}`
}

const FILE_BODY = 'alpha\nbeta'
const SEARCH_BODY = [
  '1. Example Site',
  '    https://example.com',
  '   Example snippet text.',
  '',
  'Search provider: exa (default)',
].join('\n')
const PAGE = 'Welcome to the page'

function expand(testId: string) {
  fireEvent.click(screen.getByTestId(testId))
}

function expectNoMarks() {
  expect(document.body.textContent ?? '').not.toMatch(MARK)
}

describe('FileReadBlock — protection marks stay off the screen', () => {
  it('counts and shows only the file text for a normal wrapper', () => {
    render(<FileReadBlock toolName="read_file" args={{ path: '/notes.txt' }} result={wrap(FILE_BODY)} isRunning={false} />)
    expect(screen.getByText('2 lines')).toBeInTheDocument()
    expand('file-read-toggle')
    expect(document.querySelector('pre')?.textContent).toBe(FILE_BODY)
    expectNoMarks()
  })

  it('shows the High sentence and not the placeholder', () => {
    render(<FileReadBlock toolName="read_file" args={{ path: '/notes.txt' }} result={HIGH} isRunning={false} />)
    expect(screen.getByText('Hidden')).toBeInTheDocument()
    expand('file-read-toggle')
    expect(document.querySelector('pre')?.textContent).toBe(HIDDEN)
    expectNoMarks()
  })

  it('drops a leading banner and keeps the file text', () => {
    render(<FileReadBlock toolName="read_file" args={{ path: '/notes.txt' }} result={bannerThen(FILE_BODY)} isRunning={false} />)
    expect(screen.getByText('2 lines')).toBeInTheDocument()
    expand('file-read-toggle')
    expect(document.querySelector('pre')?.textContent).toBe(FILE_BODY)
    expectNoMarks()
  })

  it('drops a leading banner plus the wrapper', () => {
    render(<FileReadBlock toolName="read_file" args={{ path: '/notes.txt' }} result={bannerThen(wrap(FILE_BODY))} isRunning={false} />)
    expect(screen.getByText('2 lines')).toBeInTheDocument()
    expand('file-read-toggle')
    expect(document.querySelector('pre')?.textContent).toBe(FILE_BODY)
    expectNoMarks()
  })

  it('keeps the same words when they sit in the middle of the file', () => {
    const body = 'keep [UNTRUSTED_CONTENT] in the middle\nUNTRUSTED DATA \u2014 INJECTION SIGNATURE DETECTED (system:) stays'
    render(<FileReadBlock toolName="read_file" args={{ path: '/notes.txt' }} result={body} isRunning={false} />)
    expand('file-read-toggle')
    expect(screen.getByText(/keep \[UNTRUSTED_CONTENT\] in the middle/)).toBeInTheDocument()
    expect(screen.getByText(/INJECTION SIGNATURE DETECTED \(system:\) stays/)).toBeInTheDocument()
  })

  it('leaves an ordinary file unchanged', () => {
    render(<FileReadBlock toolName="read_file" args={{ path: '/notes.txt' }} result={'just a file'} isRunning={false} />)
    expect(screen.getByText('1 lines')).toBeInTheDocument()
    expand('file-read-toggle')
    expect(screen.getByText('just a file')).toBeInTheDocument()
  })

  it('drops an opening mark when a shortened file has no closing mark', () => {
    render(<FileReadBlock toolName="read_file" args={{ path: '/notes.txt' }} result={`${OPEN}\n${FILE_BODY}`} isRunning={false} />)
    expect(screen.getByText('2 lines')).toBeInTheDocument()
    expand('file-read-toggle')
    expect(document.querySelector('pre')?.textContent).toBe(FILE_BODY)
    expectNoMarks()
  })

  it('counts a real trailing blank line and keeps leading spaces', () => {
    const trailing = 'alpha\nbeta\n'
    render(<FileReadBlock toolName="read_file" args={{ path: '/notes.txt' }} result={wrap(trailing)} isRunning={false} />)
    expect(screen.getByText('3 lines')).toBeInTheDocument()
    expand('file-read-toggle')
    expect(document.querySelector('pre')?.textContent).toBe(trailing)
    expectNoMarks()
  })
})

describe('saved text envelopes — the shared resolver, not each card', () => {
  it('a file envelope shows the exact two lines', () => {
    render(<FileReadBlock toolName="read_file" args={{ path: '/notes.txt' }} result={{ text: bannerThen(wrap(FILE_BODY)) }} isRunning={false} />)
    expect(screen.getByText('2 lines')).toBeInTheDocument()
    expand('file-read-toggle')
    expect(document.querySelector('pre')?.textContent).toBe(FILE_BODY)
    expectNoMarks()
  })

  it('a fetch envelope shows the exact page', () => {
    render(<WebFetchBlock toolName="fetch_url" args={{ url: 'https://example.com/a' }} result={{ text: wrap(PAGE) }} isRunning={false} />)
    expand('web-fetch-toggle')
    expect(document.querySelector('pre')?.textContent).toBe(PAGE)
    expectNoMarks()
  })

  it('a search envelope shows the hit, the address and the snippet', () => {
    render(<WebSearchBlock toolName="search_web" args={{ query: 'example' }} result={{ text: wrap(SEARCH_BODY) }} isRunning={false} />)
    expect(screen.getByText('1 results')).toBeInTheDocument()
    expand('web-search-toggle')
    expect(screen.getByText('Example Site')).toBeInTheDocument()
    expect(screen.getByText('https://example.com')).toBeInTheDocument()
    expect(screen.getByText('Example snippet text.')).toBeInTheDocument()
    expectNoMarks()
  })
})

describe('WebFetchBlock — protection marks stay off the screen', () => {
  it('shows the fetched page for a normal wrapper', () => {
    render(<WebFetchBlock toolName="fetch_url" args={{ url: 'https://example.com/a' }} result={wrap(PAGE)} isRunning={false} />)
    expand('web-fetch-toggle')
    expect(document.querySelector('pre')?.textContent).toBe(PAGE)
    expectNoMarks()
  })

  it('shows the High sentence', () => {
    render(<WebFetchBlock toolName="fetch_url" args={{ url: 'https://example.com/a' }} result={HIGH} isRunning={false} />)
    expand('web-fetch-toggle')
    expect(screen.getByText(HIDDEN)).toBeInTheDocument()
    expectNoMarks()
  })

  it('drops a leading banner and a banner plus the wrapper', () => {
    const { unmount } = render(<WebFetchBlock toolName="fetch_url" args={{ url: 'https://example.com/a' }} result={bannerThen(PAGE)} isRunning={false} />)
    expand('web-fetch-toggle')
    expect(document.querySelector('pre')?.textContent).toBe(PAGE)
    expectNoMarks()
    unmount()
    render(<WebFetchBlock toolName="fetch_url" args={{ url: 'https://example.com/a' }} result={bannerThen(wrap(PAGE))} isRunning={false} />)
    expand('web-fetch-toggle')
    expect(document.querySelector('pre')?.textContent).toBe(PAGE)
    expectNoMarks()
  })

  it('keeps the same words in the middle and leaves an ordinary fetch unchanged', () => {
    const middle = 'see [UNTRUSTED_CONTENT] inside the article'
    const { unmount } = render(<WebFetchBlock toolName="fetch_url" args={{ url: 'https://example.com/a' }} result={middle} isRunning={false} />)
    expand('web-fetch-toggle')
    expect(document.querySelector('pre')?.textContent).toBe(middle)
    unmount()
    render(<WebFetchBlock toolName="fetch_url" args={{ url: 'https://example.com/a' }} result={PAGE} isRunning={false} />)
    expand('web-fetch-toggle')
    expect(document.querySelector('pre')?.textContent).toBe(PAGE)
  })
})

describe('WebSearchBlock — hit count and provider come from the cleaned text', () => {
  it('shows the hit and the provider for a normal wrapper, with no closing mark as a note', () => {
    render(<WebSearchBlock toolName="search_web" args={{ query: 'example' }} result={wrap(SEARCH_BODY)} isRunning={false} />)
    expect(screen.getByText('1 results')).toBeInTheDocument()
    expand('web-search-toggle')
    expect(screen.getByTestId('web-search-provider')).toHaveTextContent('Search provider: exa (default)')
    expect(screen.getByText('Example Site')).toBeInTheDocument()
    expect(screen.getByText('https://example.com')).toBeInTheDocument()
    expect(screen.getByText('Example snippet text.')).toBeInTheDocument()
    expectNoMarks()
  })

  it('shows the High sentence', () => {
    render(<WebSearchBlock toolName="search_web" args={{ query: 'example' }} result={HIGH} isRunning={false} />)
    expect(screen.getByText('Hidden')).toBeInTheDocument()
    expand('web-search-toggle')
    expect(screen.getByText(HIDDEN)).toBeInTheDocument()
    expectNoMarks()
  })

  it('drops a leading banner and a banner plus the wrapper', () => {
    const { unmount } = render(<WebSearchBlock toolName="search_web" args={{ query: 'example' }} result={bannerThen(SEARCH_BODY)} isRunning={false} />)
    expect(screen.getByText('1 results')).toBeInTheDocument()
    expand('web-search-toggle')
    expect(screen.getByTestId('web-search-provider')).toHaveTextContent('Search provider: exa (default)')
    expectNoMarks()
    unmount()
    render(<WebSearchBlock toolName="search_web" args={{ query: 'example' }} result={bannerThen(wrap(SEARCH_BODY))} isRunning={false} />)
    expect(screen.getByText('1 results')).toBeInTheDocument()
    expand('web-search-toggle')
    expectNoMarks()
  })

  it('keeps the same words in the middle of a result that is not a hit list', () => {
    const body = 'not a list\nkeep [UNTRUSTED_CONTENT] here'
    render(<WebSearchBlock toolName="search_web" args={{ query: 'example' }} result={body} isRunning={false} />)
    expect(screen.getByText('0 results')).toBeInTheDocument()
    expand('web-search-toggle')
    expect(screen.getByText(/keep \[UNTRUSTED_CONTENT\] here/)).toBeInTheDocument()
  })

  it('leaves an ordinary search unchanged', () => {
    render(<WebSearchBlock toolName="search_web" args={{ query: 'example' }} result={SEARCH_BODY} isRunning={false} />)
    expect(screen.getByText('1 results')).toBeInTheDocument()
    expand('web-search-toggle')
    expect(screen.getByTestId('web-search-provider')).toHaveTextContent('Search provider: exa (default)')
  })
})

describe('GenericToolCall — the plain result box', () => {
  afterEach(() => act(() => useChatPreferencesStore.setState({ detailLevel: 'normal' })))

  function open(result: unknown) {
    // Notifications spec :1048,2234. Use the same preference fixture as GenericToolCall.test.tsx.
    act(() => useChatPreferencesStore.setState({ detailLevel: 'normal' }))
    const { container } = render(<GenericToolCall toolName="other_tool" result={result} status={COMPLETE} />)
    const line = screen.getByTestId('tool-call-compact-line')
    expect(line).toHaveAttribute('data-tool', 'other_tool')
    expect(container.textContent?.trim()).toBe('Other tool')
    expect(screen.queryByTestId('tool-call-toggle')).not.toBeInTheDocument()
    act(() => useChatPreferencesStore.setState({ detailLevel: 'verbose' }))
    fireEvent.click(screen.getByTestId('tool-call-toggle'))
  }

  it('shows the inner text for a normal wrapper', () => {
    open(wrap(PAGE))
    expect(screen.getByText(PAGE)).toBeInTheDocument()
    expectNoMarks()
  })

  it('shows the High sentence', () => {
    open(HIGH)
    expect(screen.getByText(HIDDEN)).toBeInTheDocument()
    expectNoMarks()
  })

  it('drops a leading banner and a banner plus the wrapper', () => {
    open(bannerThen(PAGE))
    expect(screen.getByText(PAGE)).toBeInTheDocument()
    expectNoMarks()
  })

  it('drops a banner plus the wrapper from a saved text envelope', () => {
    open({ text: bannerThen(wrap(PAGE)) })
    expect(screen.getByText(PAGE)).toBeInTheDocument()
    expectNoMarks()
  })

  it('keeps the same words in the middle and leaves an ordinary result unchanged', () => {
    open('see [UNTRUSTED_CONTENT] inside')
    expect(screen.getByText('see [UNTRUSTED_CONTENT] inside')).toBeInTheDocument()
  })
})

describe('browser cards — banner and High', () => {
  it('browser.get_text shows the page text when a banner sits in front of the wrapper', () => {
    render(
      <BrowserToolBlock
        toolName="browser_get_text"
        args={{}}
        result={bannerThen(wrap(PAGE))}
        status={COMPLETE}
        isError={undefined}
        summary="#main"
      />,
    )
    fireEvent.click(screen.getByRole('button', { name: /browser_get_text/ }))
    expect(screen.getByText(PAGE)).toBeInTheDocument()
    expectNoMarks()
  })

  it('browser.get_text drops an opening mark when the closing mark was cut off', () => {
    render(
      <BrowserToolBlock
        toolName="browser_get_text"
        args={{}}
        result={`${OPEN}\n${PAGE}`}
        status={COMPLETE}
        isError={undefined}
        summary="#main"
      />,
    )
    fireEvent.click(screen.getByRole('button', { name: /browser_get_text/ }))
    expect(screen.getByText(PAGE)).toBeInTheDocument()
    expectNoMarks()
  })

  it('browser.navigate shows the page text for a banner plus the wrapper', () => {
    render(
      <BrowserNavigateBlock
        toolName="browser_navigate"
        args={{ url: 'https://example.com' }}
        result={bannerThen(wrap(PAGE))}
        isRunning={false}
      />,
    )
    fireEvent.click(screen.getByTestId('browser-navigate-toggle'))
    expect(screen.getByText(PAGE)).toBeInTheDocument()
    expectNoMarks()
  })

  it('browser.navigate shows the High sentence', () => {
    render(
      <BrowserNavigateBlock
        toolName="browser_navigate"
        args={{ url: 'https://example.com' }}
        result={HIGH}
        isRunning={false}
      />,
    )
    fireEvent.click(screen.getByTestId('browser-navigate-toggle'))
    expect(screen.getByText(HIDDEN)).toBeInTheDocument()
    expectNoMarks()
  })
})

describe('shortened previews — an opening mark without its close stays off the screen', () => {
  it('a history preview that is a cut JSON encoding drops the encoded banner and opening mark and keeps the rest', () => {
    const preview = `{"text":"UNTRUSTED DATA \u2014 INJECTION SIGNATURE DETECTED (system:)\\n${OPEN}\\nHello from the page`
    const kept = '{"text":"\\nHello from the page'
    render(
      <HistoryPreviewToolCall
        tc={{ id: 'c1', tool: 'read_file', status: 'success', params: { path: 'a.txt' }, result: { _history_preview: true, original_size_bytes: 80000, preview } }}
        marker={{ _history_preview: true, original_size_bytes: 80000, preview }}
        sessionId="s1"
        historyPosition={undefined}
      />,
    )
    fireEvent.click(screen.getByTestId('tool-call-toggle'))
    expect(screen.getByRole('region', { name: 'Tool output preview' })).toHaveTextContent(kept)
    expect(screen.getByRole('region', { name: 'Tool output preview' }).textContent).toBe(kept)
    expectNoMarks()
  })

  it('a history preview that is the High placeholder shows the High sentence', () => {
    const preview = `{"text":"${HIGH}"}`
    render(
      <HistoryPreviewToolCall
        tc={{ id: 'c2', tool: 'read_file', status: 'success', params: { path: 'a.txt' }, result: { _history_preview: true, original_size_bytes: 80, preview } }}
        marker={{ _history_preview: true, original_size_bytes: 80, preview }}
        sessionId="s1"
        historyPosition={undefined}
      />,
    )
    fireEvent.click(screen.getByTestId('tool-call-toggle'))
    expect(screen.getByRole('region', { name: 'Tool output preview' })).toHaveTextContent(HIDDEN)
    expectNoMarks()
  })

  it('a truncated result preview drops the opening mark', () => {
    render(
      <ToolResultSentinelBody
        resolved={{
          kind: 'truncated',
          sentinel: { _truncated: true, original_size_bytes: 2000000, preview: `${OPEN}\nHello from the page` },
        }}
      />,
    )
    expect(screen.getByText('Hello from the page')).toBeInTheDocument()
    expectNoMarks()
  })
})
