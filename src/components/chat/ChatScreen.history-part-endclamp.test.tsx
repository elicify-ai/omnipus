// A browser clamp after content shrinks at the latest end must preserve both
// the held outer row and the source part being read, within 1px on screen.
// The last virtual row is a folded turn with real source-part markers. Mounted
// overscan rows above it shrink while the reader remains pinned to the end.
// The browser's already-applied clamp must not be compensated a second time.
//
// Browser boundary: jsdom has no layout engine. The fixture therefore applies
// the independently supplied canvas shrink, writes the browser's clamped
// scrollTop against that smaller canvas, and only then delivers resize
// observations. No scroll event is fired before that layout pass settles.
import { afterAll, afterEach, beforeEach, expect, it } from 'vitest'
import { act, fireEvent, render, screen } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { AssistantRuntimeProvider, ThreadPrimitive } from '@assistant-ui/react'
import { useOmnipusRuntime } from '@/lib/omnipus-runtime'
import { queryClient } from '@/lib/queryClient'
import { useChatStore } from '@/store/chat'
import { VirtualizedMessageList } from './ChatMessageList'
import { MAIN_ID, json } from '../../../tests/l1-room-ui/harness'
import { resetStage1App, Stage1Network, stopStage1App } from '../../../tests/l1-room-ui/stage1-harness'
import { drainVirtualScrollTimer, entry, expectValidPage, page, pos } from '../../../tests/chat-history-paging/fixtures'
import { installHistoryLayout } from '../../../tests/chat-history-paging/measurement-layout'

let network: Stage1Network
let layout: ReturnType<typeof installHistoryLayout>
const path = `/api/v1/sessions/${MAIN_ID}/messages`

const TURN = 'endclamp-turn'
const TOOL_ID = 'endclamp-tool-call'
// The folded turn: earlier text, its tool call and the long read part, one
// turn so the store folds them into ONE drawn row with real part markers.
const earlierSource = () => entry(11, { id: 'endclamp-a', role: 'assistant', agent_id: 'mia', turn_id: TURN, content: 'Earlier text.' })
const toolSource = () => entry(12, {
  id: 'endclamp-t', role: 'assistant', agent_id: 'mia', turn_id: TURN, type: 'tool_call', content: '',
  tool_calls: [{ id: TOOL_ID, tool: 'bash', status: 'success', content_state: 'full', parameters: { command: 'echo endclamp' }, result: { text: 'ok' } }],
})
const readSource = () => entry(13, {
  id: 'endclamp-b', role: 'assistant', agent_id: 'mia', turn_id: TURN,
  content: 'Lead paragraph.\n\nThe part the person reads sits in this long section.\n\nTrailing paragraph.',
})

beforeEach(() => {
  resetStage1App()
  network = new Stage1Network()
  layout = installHistoryLayout({ virtual: true, hidden: true, innerParts: true })
  // Independent physical inputs: the three parts of the folded row and the
  // ten user rows above it. None of these is read from store state.
  layout.state.partHeights.set(pos(11), 240)
  layout.state.partHeights.set(pos(13), 1600)
  layout.state.toolHeights.set(TOOL_ID, 80)
  for (let rank = 1; rank <= 10; rank++) layout.state.rowHeights.set(pos(rank), 80)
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

it('a browser clamp at the end leaves the held source part within 1 px where it was', async () => {
  // One latest page: ten user rows, then the whole folded turn — the folded
  // row is the LAST row of the window, so the reader pinned at the end reads
  // inside it. No earlier history: the page is the whole conversation, so no
  // older fill competes with the clamp pass.
  const sources = [
    ...Array.from({ length: 10 }, (_, index) => entry(index + 1, { role: 'user', content: `Independent question ${index + 1}` })),
    earlierSource(), toolSource(), readSource(),
  ]
  const response = page(sources, { sessionId: MAIN_ID, rows: sources.length, info: { limit: 100, min_rows: 20 } })
  expectValidPage(response, sources.map(source => source.history_position!), sources.length)
  network.respond('GET', path, () => json(response))
  await act(async () => {
    await useChatStore.getState().loadLatestHistory(MAIN_ID, { limit: 100, min_rows: 20 })
    useChatStore.getState().enterHistoryReading(MAIN_ID)
  })
  // Store-level fold proof, independent of what is drawn: the turn's three
  // sources folded into ONE row whose historyParts name all three sources in
  // order (S11's proven [A, T, B] shape — the tool source joins the segment).
  expect(useChatStore.getState().messagesById['endclamp-a']?.historyParts?.map(part => part.sourceId), 'setup: the turn folded into one drawn row')
    .toEqual(['endclamp-a', 'endclamp-t', 'endclamp-b'])
  render(<QueryClientProvider client={queryClient}><RealRows /></QueryClientProvider>)
  const region = screen.getByRole('region', { name: 'Conversation history' })
  const foldedRow = () => region.querySelector<HTMLElement>('[data-history-part]')

  // Pin the reader to the very end. Each pass measures the rows the drawn
  // range mounts, the canvas grows past estimates, so repeat until the end is
  // stable; the last pass's capture is the held anchor the clamp pass reads.
  const distanceToEnd = () => region.scrollHeight - region.scrollTop - region.clientHeight
  for (let pass = 0; pass < 5; pass++) {
    await act(async () => {
      region.scrollTop = region.scrollHeight
      fireEvent.scroll(region)
    })
    await observeLayout()
    if (distanceToEnd() <= 1) break
  }
  expect(distanceToEnd(), 'setup: the reader is pinned at the very end of the list').toBeLessThanOrEqual(1)
  // The pin revealed the last row: NOW the drawn marker must exist (S11's
  // own pattern — a virtual row is only assertable once its range mounts it).
  expect(foldedRow(), 'BLOCKED: the folded row drew no data-history-part marker — required by S11 reading position').not.toBeNull()
  const partMarker = () => [...region.querySelectorAll<HTMLElement>('[data-history-part]')]
    .find(part => part.dataset.historyPart === pos(13))
  expect(partMarker(), 'setup: the read part (the last turn source) carries its own marker').toBeDefined()
  const partScreenTop = () => partMarker()!.getBoundingClientRect().top - region.getBoundingClientRect().top
  const rowScreenTop = () => foldedRow()!.closest<HTMLElement>('[data-history-anchor]')!.getBoundingClientRect().top - region.getBoundingClientRect().top
  const partBefore = partScreenTop()
  const rowBefore = rowScreenTop()
  const scrollTopBefore = region.scrollTop

  // Rows above the reader that the virtualizer still keeps mounted (overscan)
  // shrink by exactly 200 px (5 × 80 -> 40): real content above shrinks.
  // Real-browser order: the committed layout shrinks the canvas, the browser
  // clamps the pinned scrollTop against it, and only THEN do the resize
  // observers deliver into the already-clamped state. jsdom has no layout
  // engine, so the harness applies the same physical shrink to the real
  // canvas spacer — the planted 200 px, never a value read from the product —
  // and then performs the browser's clamp as a write against the shrunken
  // canvas. The clamp's own scroll event arrives after the layout pass the
  // correction forces, so none fires here.
  for (let rank = 6; rank <= 10; rank++) layout.state.rowHeights.set(pos(rank), 40)
  const content = region.querySelector<HTMLElement>('[data-history-content]')!
  const canvasBefore = region.scrollHeight
  content.style.height = `${canvasBefore - 200}px` // The browser's layout pass.
  await act(async () => {
    region.scrollTop = region.scrollHeight // The browser's clamp against the shrunken canvas.
  })
  await observeLayout()
  const moved = region.scrollTop - scrollTopBefore
  // Instrument: the clamp must be NEGATIVE and at least the planted 200 px
  // shrink. The virtualizer's estimate rebuild for rows the range no longer
  // mounts (reestimateRows after re-measure) may add a little more; the
  // product property below is the compensation, not the clamp's magnitude.
  expect(moved, 'setup: the browser clamped the pinned reader down by at least the planted shrink (negative, at the end)').toBeLessThanOrEqual(-200)
  expect(distanceToEnd(), 'setup: after the clamp the reader is still at the end (the clamp condition itself)').toBeLessThanOrEqual(1)

  expect(Math.abs(partScreenTop() - partBefore), 'the read part stays within 1 px on screen across the end clamp (83866015a8 part line)')
    .toBeLessThanOrEqual(1)
  expect(Math.abs(rowScreenTop() - rowBefore), 'the read row stays within 1 px on screen across the end clamp (the row line 19a2d78541 added)')
    .toBeLessThanOrEqual(1)
})

// The file scrolled a virtual list: wait out virtual-core's scrolling-reset
// timer so no timer outlives the file and dies on the torn-down window.
afterAll(async () => {
  await drainVirtualScrollTimer()
})
