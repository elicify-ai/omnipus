import { expect, it } from 'vitest'
import { act, fireEvent, render, screen } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { AssistantRuntimeProvider, ThreadPrimitive } from '@assistant-ui/react'
import { useOmnipusRuntime } from '@/lib/omnipus-runtime'
import { queryClient } from '@/lib/queryClient'
import { useChatStore } from '@/store/chat'
import { VirtualizedMessageList } from './ChatMessageList'
import { MAIN_ID, json } from '../../../tests/l1-room-ui/harness'
import { resetStage1App, Stage1Network, stopStage1App } from '../../../tests/l1-room-ui/stage1-harness'
import { entry, expectValidPage, page } from '../../../tests/chat-history-paging/fixtures'
import { installHistoryLayout } from '../../../tests/chat-history-paging/measurement-layout'
import { installAverageScroll, nextAverageScrollFrame } from '../../../tests/chat-history-paging/average-latest'
import { growth, initialRow, rowHeight, startReaderJump, stopReaderJump } from '../../../tests/chat-history-paging/reader-jump'

function ChatList() {
  const runtime = useOmnipusRuntime()
  const messages = useChatStore(state => state.messages)
  return <AssistantRuntimeProvider runtime={runtime}><ThreadPrimitive.Root>
    <VirtualizedMessageList messages={messages} liteMode={false} agentName="Mia" />
  </ThreadPrimitive.Root></AssistantRuntimeProvider>
}

it('keeps the same saved line when a row grows above a stationary reader', async () => {
  try {
    const reader = await startReaderJump()
    reader.grow(initialRow - 1)
    expect(reader.region.scrollTop, 'growing content did not move the browser before correction').toBe(initialRow * rowHeight)
    await reader.redraw()
    expect(reader.events(), 'the page correction did not depend on a scroll or wheel notification').toStrictEqual({ scroll: 0, wheel: 0 })
    reader.expectPlace(initialRow, initialRow * rowHeight + growth, 'the page applies exactly the growth above the saved line')
    await reader.notifyScroll()
    await reader.redraw()
    reader.expectPlace(initialRow, initialRow * rowHeight + growth, 'the application scroll notification does not apply the growth again')
    reader.expectOnePage()
  } finally { stopReaderJump() }
})

it('keeps the newest saved text drawn while a wider viewport replaces the row estimates', async () => {
  resetStage1App()
  const network = new Stage1Network()
  const layout = installHistoryLayout({ virtual: true, hidden: true })
  const restore = installAverageScroll()
  try {
    const count = 50
    const outerHeight = 80
    const oldAverage = 40
    const newAverage = 80
    layout.state.height = outerHeight
    const sources = Array.from({ length: count }, (_, index) => entry(index + 1, {
      role: 'assistant', tool_calls: [{
        id: `placement-tool-${index + 1}`, tool: 'bash', content_state: 'full', status: 'success',
        parameters: { command: `printf source-${index + 1}` }, result: { content: 'Finished saved output' },
      }],
    }))
    const positions = sources.map(source => source.history_position!)
    for (const source of sources) {
      layout.state.rowHeights.set(source.history_position!, outerHeight)
      layout.state.toolHeights.set(source.tool_calls![0].id, oldAverage)
    }
    const path = `/api/v1/sessions/${MAIN_ID}/messages`
    const response = page(sources, { sessionId: MAIN_ID, rows: count * 2, info: { limit: 100, min_rows: 20 } })
    expectValidPage(response, positions, count * 2)
    network.respond('GET', path, () => json(response))
    await act(async () => { await useChatStore.getState().loadLatestHistory(MAIN_ID, { limit: 100, min_rows: 20 }) })
    const messages = useChatStore.getState().messages
    render(<QueryClientProvider client={queryClient}><ChatList /></QueryClientProvider>)
    await act(async () => { layout.flushResize() })
    await act(nextAverageScrollFrame)
    await act(nextAverageScrollFrame)

    const region = screen.getByRole('region', { name: 'Conversation history' })
    const canvas = region.querySelector<HTMLElement>('[data-history-content]')!
    const mounted = () => [...region.querySelectorAll<HTMLElement>('[data-index]')]
    const total = () => Number.parseFloat(canvas.style.height)
    const viewportOffset = (row: HTMLElement) => row.getBoundingClientRect().top - region.getBoundingClientRect().top
    const tail = mounted()
    expect(tail.map(row => row.dataset.historyPosition), 'setup: final visible row with five drawn rows of overscan').toStrictEqual(positions.slice(-6))
    const last = tail.at(-1)!
    expect(last.getBoundingClientRect().height, 'setup: two 40px logical rows make one physical 80px group').toBe(outerHeight)
    expect(total(), 'setup: all groups were either measured or estimated at 80px').toBe(count * outerHeight)
    expect(viewportOffset(last), 'setup: the saved tail fills the physical viewport').toBe(0)
    const before = region.scrollTop
    let events = 0
    region.addEventListener('scroll', () => { events++ })

    // Same physical outer heights, but a wider layout gives a single positive
    // 80px sample per drawn group (the zero residual is not a sample). The
    // never-drawn two-row estimates above the reader therefore rise from 80
    // to 160px. With no browser scroll notice yet, only the list can move its
    // own drawn range along with the new physical end.
    act(() => {
      for (const source of sources) layout.state.toolHeights.set(source.tool_calls![0].id, newAverage)
      layout.state.width += 200
      fireEvent(window, new Event('resize'))
    })
    expect(events, 'the entire width change committed before any deferred scroll notification').toBe(0)
    expect(useChatStore.getState().messages, 'width changes do not replace the page').toBe(messages)
    expect(useChatStore.getState().history.viewMode, 'the reader is still following latest').toBe('latest')
    const delta = (count - tail.length) * (2 * newAverage - outerHeight)
    expect(total(), 'drawn groups keep 80px; all other two-row estimates rise by 80px').toBe(count * outerHeight + delta)
    expect(region.scrollTop, 'the physical scroll follows the exact new estimate delta').toBe(before + delta)
    const after = mounted()
    expect(after.map(row => row.dataset.historyPosition), 'the list draws the same saved end window before the browser delivers scroll').toStrictEqual(positions.slice(-6))
    expect(after.at(-1), 'the actual newest row node was not thrown away and drawn again').toBe(last)
    expect(viewportOffset(last), 'the final saved row still starts at the same physical viewport line').toBe(0)
    expect(network.requests.filter(request => request.path === path), 'the render did not fetch a different set of rows').toHaveLength(1)
    expect(network.unexpected, 'all transport is declared').toStrictEqual([])
  } finally {
    await stopStage1App()
    restore()
    layout.restore()
  }
})
