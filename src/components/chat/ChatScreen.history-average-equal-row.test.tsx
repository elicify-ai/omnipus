// Review finding F1 (#1772): virtual-core 3.17.6's resizeItem stores a row height
// only when it differs from the current estimate (`if (delta !== 0)`), so a drawn
// row whose real height equals the established average never enters itemSizeCache.
// When another row's growth changes the average, the estimate-only refresh must
// still give that row its real height -- not the new average -- or the canvas and
// row geometry diverge from the real layout. Every expected value here is computed
// from the physical heights this file sets, never from what the code gives.
import { afterEach, beforeEach, expect, it } from 'vitest'
import { act, fireEvent, render, screen } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { AssistantRuntimeProvider, ThreadPrimitive } from '@assistant-ui/react'
import { useOmnipusRuntime } from '@/lib/omnipus-runtime'
import { queryClient } from '@/lib/queryClient'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { useSessionStore } from '@/store/session'
import { useChatStore } from '@/store/chat'
import { VirtualizedMessageList } from './ChatMessageList'
import { MAIN_ID, json } from '../../../tests/l1-room-ui/harness'
import { resetStage1App, Stage1Network, stopStage1App } from '../../../tests/l1-room-ui/stage1-harness'
import { entry, expectValidPage, page, pos } from '../../../tests/chat-history-paging/fixtures'
import { installHistoryLayout } from '../../../tests/chat-history-paging/measurement-layout'

let network: Stage1Network
let layout: ReturnType<typeof installHistoryLayout>
const path = `/api/v1/sessions/${MAIN_ID}/messages`

beforeEach(() => {
  resetStage1App()
  network = new Stage1Network()
  layout = installHistoryLayout({ virtual: true, hidden: true })
})
afterEach(async () => {
  await stopStage1App()
  layout.restore()
  expect(network.unexpected, 'all process-edge requests are declared').toStrictEqual([])
})

function RealRows() {
  const runtime = useOmnipusRuntime()
  const messages = useChatStore(state => state.messages)
  return <AssistantRuntimeProvider runtime={runtime}><ThreadPrimitive.Root>
    <VirtualizedMessageList messages={messages} liteMode={false} agentName="Mia" />
  </ThreadPrimitive.Root></AssistantRuntimeProvider>
}
async function observeLayout() {
  await act(async () => {
    fireEvent(window, new Event('resize'))
    layout.flushResize()
  })
}

it('a drawn row as tall as the established average keeps its real geometry when only another row grows', async () => {
  // Three saved assistant rows, real heights are fixture inputs: rows 1 and 2
  // are 80 px and stay 80 px; row 3 starts at 80 px and later grows to 320 px.
  const sources = [entry(1, { role: 'assistant' }), entry(2, { role: 'assistant' }), entry(3, { role: 'assistant' })]
  const realHeight = new Map([[pos(1), 80], [pos(2), 80], [pos(3), 80]])
  for (const [position, height] of realHeight) layout.state.rowHeights.set(position, height)
  const response = page(sources, { sessionId: MAIN_ID, rows: 3, info: { limit: 100, min_rows: 20 } })
  expectValidPage(response, [pos(1), pos(2), pos(3)], 3)
  network.respond('GET', path, () => json(response))
  await act(async () => {
    await useChatStore.getState().loadLatestHistory(MAIN_ID, { limit: 100, min_rows: 20 })
    useChatStore.getState().enterHistoryReading(MAIN_ID)
  })
  render(<QueryClientProvider client={queryClient}><RealRows /></QueryClientProvider>)
  await observeLayout()
  const region = screen.getByRole('region', { name: 'Conversation history' })
  const content = region.querySelector<HTMLElement>('[data-history-content]')!
  const mounted = () => [...region.querySelectorAll<HTMLElement>('[data-index]')]
  const realTotal = () => [...realHeight.values()].reduce((sum, height) => sum + height, 0)
  // Row geometry as the reader sees it: each drawn row's top relative to the
  // list canvas must be the sum of the real heights above it.
  const expectRealGeometry = (why: string) => {
    const canvasTop = content.getBoundingClientRect().top
    let aboveSum = 0
    for (const [index, row] of mounted().entries()) {
      expect(row.getBoundingClientRect().top - canvasTop, `${why}: row ${index} sits at the real heights above it`).toBeCloseTo(aboveSum, 6)
      expect(row.getBoundingClientRect().height, `${why}: row ${index} keeps its real height`).toBe(realHeight.get(sources[index].history_position!))
      aboveSum += realHeight.get(sources[index].history_position!)!
    }
  }
  expect(mounted().map(row => row.dataset.index), 'all three saved rows are drawn').toStrictEqual(['0', '1', '2'])
  expect(content.style.height, 'bootstrap: every drawn row is exactly as tall as the initial 80 px estimate, so the canvas equals the real heights').toBe(`${realTotal()}px`)
  expectRealGeometry('bootstrap')
  const messages = useChatStore.getState().messages
  const positions = useChatStore.getState().history.readerPositions
  const verbose = useChatPreferencesStore.getState().verboseChatEnabled
  const width = region.getBoundingClientRect().width

  // ONLY row 3 grows: 80 -> 320. No width change, no verbose change, no scroll
  // and no message-array change, so the drawn range and the row nodes stay.
  realHeight.set(pos(3), 320)
  layout.state.rowHeights.set(pos(3), 320)
  await observeLayout()
  expect(region.getBoundingClientRect().width).toBe(width)
  expect(useChatPreferencesStore.getState().verboseChatEnabled).toBe(verbose)
  expect(useChatStore.getState().messages).toBe(messages)
  expect(useChatStore.getState().history.readerPositions).toBe(positions)
  expect(useSessionStore.getState().activeSessionId).toBe(MAIN_ID)
  expect(mounted().map(row => row.dataset.index), 'the growth keeps all three rows drawn, the first row included').toStrictEqual(['0', '1', '2'])
  expectRealGeometry('after the growth')
  expect(content.style.height, `the canvas must equal the real heights (${realTotal()} px): rows 1 and 2 were drawn while exactly as tall as the established 80 px average, so the library stored no height for them, and the refresh after row 3 grew must still give them their real 80 px, not the new average`).toBe(`${realTotal()}px`)
})
