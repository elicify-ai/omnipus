import { act, configure, fireEvent, getConfig, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import {
  ClientFrameTypes,
  type ServerFrame,
  type SessionStatePendingApproval,
  type ToolApprovalRequiredFrame,
  type ToolApprovalResolvedFrame,
  type WsFrame,
} from '@/lib/api/generated/asyncapi-types'
import { parseFrameSafe } from '@/lib/ws'
import { useChatStore } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { ToolApprovalPanel } from './ToolApprovalPanel'
import {
  approvalPosts, cleanupApprovalState, installApprovalNetwork, renderWithClient, resetSharedState,
} from '../../../tests/l1-ui-red-u23/support'

const origin = 'starting-chat'
const run = 'task-run-chat'
const workspace = 'notes-workspace'
// Bracket one second without requiring an exact tick.
const beforePauseEnds = 900
const afterPauseEnds = 1100
const taskCard = {
  approval_id: 'task-card', session_id: run, workspace_id: workspace, agent_id: 'report-agent',
  tool_call_id: 'task-write', turn_id: 'task-turn', tool_name: 'write_file', args: { path: 'report.txt' },
  offered_actions: ['allow_once', 'deny'], allow_durations: [],
} satisfies SessionStatePendingApproval
const placedTaskCard = { ...taskCard, root_session_id: origin }
const timedCard = {
  ...taskCard, approval_id: 'chat-card', session_id: origin, tool_call_id: 'chat-write', turn_id: 'chat-turn',
  args: { path: 'notes.txt' }, expires_in_ms: 10 * 60_000,
} satisfies SessionStatePendingApproval

function deliver(frame: unknown) {
  const parsed = parseFrameSafe(JSON.stringify(frame))
  if (!parsed) throw new Error('BLOCKED: approval frame not accepted — required by approval card placement rules 4, 5 and 8')
  if (!isServerFrame(parsed)) throw new Error(`fixture produced a client frame, not a server frame: ${parsed.type}`)
  act(() => useChatStore.getState().handleFrame(parsed))
}

function live(approval: SessionStatePendingApproval) {
  deliver({ type: 'tool_approval_required', ...approval } satisfies ToolApprovalRequiredFrame)
}

function snapshot(...approvals: SessionStatePendingApproval[]) {
  deliver({ type: 'session_state', user_id: 'l1-red-user', emitted_at: new Date().toISOString(), pending_approvals: approvals })
}

function openChat(sessionId: string) {
  act(() => useSessionStore.setState({ activeSessionId: sessionId }))
}

function panel() { return within(screen.getByTestId('tool-approval-panel')) }

const CLIENT_FRAME_TYPES = new Set<string>(ClientFrameTypes)

function isServerFrame(frame: WsFrame): frame is ServerFrame {
  return !CLIENT_FRAME_TYPES.has(frame.type)
}

beforeEach(() => {
  resetSharedState(origin)
  useChatStore.getState().resetSession()
  installApprovalNetwork()
  vi.useFakeTimers()
})
afterEach(cleanupApprovalState)

// A fresh page in either chat draws the untimed card only in the starting chat.
it.each([origin, run])('draws the same untimed card only in its starting chat after reloading %s', (reloadedChat) => {
  openChat(reloadedChat)
  snapshot(placedTaskCard)
  renderWithClient(<ToolApprovalPanel />)
  if (reloadedChat === run) {
    expect(screen.queryByTestId('tool-approval-panel')).not.toBeInTheDocument()
    openChat(origin)
  }
  expect(panel().getByRole('button', { name: 'Approve Once' })).toBeEnabled()
  expect(panel().queryByRole('progressbar')).not.toBeInTheDocument()
  act(() => vi.advanceTimersByTime(11 * 60_000)) // beyond the ordinary chat limit
  expect(panel().getByRole('button', { name: 'Approve Once' })).toBeEnabled()
  openChat(run)
  expect(screen.queryByTestId('tool-approval-panel')).not.toBeInTheDocument()
})

// The already-open page forgets the deleted chat when it receives the latest
// placement and answers the original card without needing a page reload.
it.each(['attach snapshot', 'live update'])('moves an existing card to its run after an updated %s', async (transport) => {
  live(placedTaskCard)
  renderWithClient(<ToolApprovalPanel />)
  expect(panel().getByRole('button', { name: 'Approve Once' })).toBeEnabled()
  openChat(run)
  expect(screen.queryByTestId('tool-approval-panel')).not.toBeInTheDocument()

  // The current server projection has the same ID and no separate shown chat.
  if (transport === 'attach snapshot') snapshot(taskCard)
  else live(taskCard)
  await act(async () => { fireEvent.click(panel().getByRole('button', { name: 'Approve Once' })) })
  expect(approvalPosts()).toEqual([{ id: taskCard.approval_id, body: { action: 'allow_once' } }])
  expect(screen.queryByTestId('tool-approval-panel')).not.toBeInTheDocument()
})

// A more recent card with a time limit must not wait behind an untimed task
// card. Its answer reveals the same waiting task card.
it('shows a timed chat card before an older untimed task card', async () => {
  live(placedTaskCard)
  live(timedCard)
  renderWithClient(<ToolApprovalPanel />)
  expect(panel().getByRole('progressbar')).toBeInTheDocument()
  await act(async () => { fireEvent.click(panel().getByRole('button', { name: 'Approve Once' })) })
  expect(approvalPosts()).toEqual([{ id: timedCard.approval_id, body: { action: 'allow_once' } }])
  expect(panel().queryByRole('progressbar')).not.toBeInTheDocument()
  tick(afterPauseEnds) // Answer the revealed card after its pause.
  expect(panel().getByRole('button', { name: 'Approve Once' })).toBeEnabled()
  await act(async () => { fireEvent.click(panel().getByRole('button', { name: 'Deny' })) })
  expect(approvalPosts()).toEqual([
    { id: timedCard.approval_id, body: { action: 'allow_once' } },
    { id: taskCard.approval_id, body: { action: 'deny' } },
  ])
  expect(screen.queryByTestId('tool-approval-panel')).not.toBeInTheDocument()
})

const answerLabels = ['Approve Once', 'Allow for 1 hour', 'Allow for 3 hours', 'Allow for 1 day', 'Deny', 'Cancel'] as const
const allowingLabels = answerLabels.slice(0, 4)

type NamedCard = SessionStatePendingApproval & { acting_agent_name: string }
function namedCard(id: string, name: string, expiresInMs?: number): NamedCard {
  return {
    ...taskCard,
    ...(expiresInMs === undefined ? { root_session_id: origin } : { session_id: origin, expires_in_ms: expiresInMs }),
    approval_id: id,
    tool_call_id: `${id}-call`,
    turn_id: `${id}-turn`,
    acting_agent_name: name,
    offered_actions: ['allow_once', 'allow_for', 'deny', 'cancel'],
    allow_durations: ['1h', '3h', '1d'],
  }
}

const waitingCard = namedCard('waiting-report', 'Report writer')
const interruptingCard = namedCard('chat-notes', 'Notes writer', 60_000)
const shortCard = namedCard('short-summary', 'Summary writer', 2_000)

function resolveCard(card: NamedCard, state: ToolApprovalResolvedFrame['state']) {
  deliver({
    type: 'tool_approval_resolved', approval_id: card.approval_id, state,
    session_id: card.session_id, root_session_id: card.root_session_id,
  } satisfies ToolApprovalResolvedFrame)
}

function visibleCard(card: NamedCard) {
  expect(panel().getByText(card.acting_agent_name, { exact: true })).toBeVisible()
}

function answerButton(name: typeof answerLabels[number] = 'Approve Once') {
  return panel().getByRole('button', { name })
}

function expectAnswerButtons(enabled: boolean) {
  for (const label of answerLabels) {
    const button = answerButton(label)
    expect(button).toBeVisible()
    if (enabled) expect(button, label).toBeEnabled()
    else expect(button, label).toBeDisabled()
  }
}

function tick(ms: number) {
  act(() => vi.advanceTimersByTime(ms))
}

function expectReplacementPause(card: NamedCard) {
  visibleCard(card)
  expectAnswerButtons(false)
  tick(beforePauseEnds)
  visibleCard(card)
  expectAnswerButtons(false)
  tick(afterPauseEnds - beforePauseEnds)
  visibleCard(card)
  expectAnswerButtons(true)
}

// A timed request takes over the panel and briefly disables every answer.
it('pauses every answer when a new timed card replaces the displayed task card', () => {
  live(waitingCard)
  renderWithClient(<ToolApprovalPanel />)
  visibleCard(waitingCard)
  expectAnswerButtons(true)

  live(interruptingCard)
  expectReplacementPause(interruptingCard)
  expect(approvalPosts()).toEqual([])
})

// A timeout must not leave the next card ready to answer at the same instant.
it('pauses every answer on the card revealed by expiration', () => {
  live(shortCard)
  live(waitingCard)
  renderWithClient(<ToolApprovalPanel />)
  visibleCard(shortCard)
  expectAnswerButtons(true)

  tick(2_000)
  resolveCard(shortCard, 'denied_timeout')
  expectReplacementPause(waitingCard)
  expect(approvalPosts()).toEqual([])
})

// A withdrawn card also gives the person time to read its replacement.
it('pauses every answer on the card revealed by withdrawal', () => {
  live(interruptingCard)
  live(waitingCard)
  renderWithClient(<ToolApprovalPanel />)
  visibleCard(interruptingCard)
  expectAnswerButtons(true)

  resolveCard(interruptingCard, 'denied_cancel')
  expectReplacementPause(waitingCard)
  expect(approvalPosts()).toEqual([])
})

// An accepted answer makes room for a different card, with the same pause.
it('pauses every answer after the preceding card is answered', async () => {
  live(interruptingCard)
  live(waitingCard)
  renderWithClient(<ToolApprovalPanel />)
  visibleCard(interruptingCard)

  await act(async () => { fireEvent.click(answerButton('Deny')) })
  expectReplacementPause(waitingCard)
  expect(approvalPosts()).toEqual([{ id: interruptingCard.approval_id, body: { action: 'deny' } }])
})

// The same input that does nothing during the pause works when it ends.
it.each(['click', 'Enter', 'Space'] as const)('blocks %s during the pause, then answers the visible card', async (input) => {
  const user = userEvent.setup({ advanceTimers: (ms) => vi.advanceTimersByTime(ms) })
  live(interruptingCard)
  live(waitingCard)
  renderWithClient(<ToolApprovalPanel />)
  visibleCard(interruptingCard)
  resolveCard(interruptingCard, 'denied_cancel')
  visibleCard(waitingCard)

  const attempt = async () => {
    const { asyncWrapper } = getConfig()
    // Use act to settle the input without scheduling a separate timer.
    configure({ asyncWrapper: async (runInput) => runInput() })
    try {
      await act(async () => {
        const button = answerButton()
        if (input === 'click') {
          await user.click(button)
        } else {
          button.focus()
          // Disabled buttons cannot take focus. An enabled button must get the key.
          if (!(button as HTMLButtonElement).disabled) expect(button).toHaveFocus()
          await user.keyboard(input === 'Enter' ? '{Enter}' : ' ')
        }
      })
    } finally {
      configure({ asyncWrapper })
    }
  }
  await attempt()
  expect(approvalPosts(), `${input} must not submit during the pause`).toEqual([])
  visibleCard(waitingCard)

  tick(afterPauseEnds)
  expect(answerButton()).toBeEnabled()
  await attempt()
  expect(approvalPosts()).toEqual([{ id: waitingCard.approval_id, body: { action: 'allow_once' } }])
})

// After the pause, the answer uses the visible card's ID, not the old ID.
it('posts the visible replacement ID after the pause', async () => {
  live(interruptingCard)
  live(waitingCard)
  renderWithClient(<ToolApprovalPanel />)
  visibleCard(interruptingCard)
  resolveCard(interruptingCard, 'denied_cancel')
  tick(afterPauseEnds)
  visibleCard(waitingCard)

  await act(async () => { fireEvent.click(answerButton('Deny')) })
  expect(approvalPosts()).toEqual([{ id: waitingCard.approval_id, body: { action: 'deny' } }])
})

// The first card works immediately; how long the panel was empty matters after that.
it.each([
  { name: 'pauses a new card when the panel has been empty less than a second', emptyForMs: 500, pauses: true },
  { name: 'answers a new card immediately when the panel has been empty more than a second', emptyForMs: afterPauseEnds, pauses: false },
])('$name', async ({ emptyForMs, pauses }) => {
  renderWithClient(<ToolApprovalPanel />)
  expect(screen.queryByTestId('tool-approval-panel')).not.toBeInTheDocument()
  live(waitingCard)
  visibleCard(waitingCard)
  expectAnswerButtons(true)

  await act(async () => { fireEvent.click(answerButton()) })
  const firstAnswer = { id: waitingCard.approval_id, body: { action: 'allow_once' } }
  expect(approvalPosts()).toEqual([firstAnswer])
  expect(screen.queryByTestId('tool-approval-panel')).not.toBeInTheDocument()
  tick(emptyForMs)
  expect(screen.queryByTestId('tool-approval-panel')).not.toBeInTheDocument()

  live(interruptingCard)
  visibleCard(interruptingCard)
  if (pauses) {
    await act(async () => { fireEvent.click(answerButton()) })
    expect(approvalPosts(), 'the click during the pause must send nothing').toEqual([firstAnswer])
    expectReplacementPause(interruptingCard)
  } else {
    expectAnswerButtons(true)
  }
  await act(async () => { fireEvent.click(answerButton()) })
  expect(approvalPosts()).toEqual([
    firstAnswer,
    { id: interruptingCard.approval_id, body: { action: 'allow_once' } },
  ])
})

// Focus on the old Allow button must not transfer to any replacement Allow.
it('does not focus an allowing button when the displayed card changes', () => {
  live(interruptingCard)
  live(waitingCard)
  renderWithClient(<ToolApprovalPanel />)
  visibleCard(interruptingCard)
  const oldApprove = answerButton()
  oldApprove.focus()
  expect(oldApprove).toHaveFocus()

  resolveCard(interruptingCard, 'denied_cancel')
  visibleCard(waitingCard)
  for (const label of allowingLabels) expect(answerButton(label), label).not.toHaveFocus()
  tick(afterPauseEnds)
  visibleCard(waitingCard)
  for (const label of allowingLabels) expect(answerButton(label), label).not.toHaveFocus()
  expect(approvalPosts()).toEqual([])
})
