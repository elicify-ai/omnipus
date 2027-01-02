import { Profiler } from 'react'
import { act, fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  AssistantConnectionStatus,
  AssistantMessageConnectionStatus,
  ChatNoticeLines,
  UserMessageDeliveryStatus,
  deriveConnectionDisplay,
} from './ConnectionStatus'
import { useConnectionStore } from '@/store/connection'
import { useChatStore } from '@/store/chat'
import { useSessionStore } from '@/store/session'

afterEach(() => {
  vi.useRealTimers()
  vi.restoreAllMocks()
  useConnectionStore.setState({
    isConnected: true,
    reconnectPhase: null,
    reconnectAttempt: 0,
    disconnectedAt: null,
    reconnectedAt: null,
    lastDisconnectDurationMs: null,
    lastDisconnectWasTerminal: false,
    disconnectedAssistantMessageId: null,
    liteMode: false,
  })
})

describe('UserMessageDeliveryStatus', () => {
  it.each([
    ['queued', 'Not sent yet, will be sent automatically', "Not sent yet — it will be sent automatically as soon as you're back online."],
    ['received', 'Received', 'Received. Mia will pick it up after finishing the current step.'],
    ['working', 'Mia is working on it', 'Mia is working on this.'],
  ] as const)('renders the %s icon with its exact accessible label and tooltip', (state, label, tooltip) => {
    render(<UserMessageDeliveryStatus state={state} agentName="Mia" latest />)

    const icon = screen.getByRole('button', { name: label })
    fireEvent.focus(icon)
    expect(screen.getByRole('tooltip')).toHaveTextContent(tooltip)
  })

  it('renders the discarded state as a quiet "Not delivered" tooltip with no retry action (FR-024)', () => {
    const { container } = render(
      <UserMessageDeliveryStatus state="discarded" agentName="Mia" latest onRetry={vi.fn()} />,
    )

    // Same quiet icon-button shape as queued/received/working — an accessible
    // label plus tooltip, never an error colour and never an action button:
    // the input is archived and there is nothing to release or resend.
    const icon = screen.getByRole('button', { name: 'Not delivered' })
    fireEvent.focus(icon)
    expect(screen.getByRole('tooltip')).toHaveTextContent(
      'Not delivered. You stopped Mia before it read this message, so it was discarded.',
    )
    expect(screen.queryByRole('button', { name: "Couldn't be sent. Try again" })).toBeNull()
    expect(container.innerHTML).not.toMatch(/color-(?:error|warning)|\bred-|\borange-|\bamber-/)
  })

  // Ruling S3-02 retired the /clear-only 'not-performed' and 'unconfirmed'
  // states (and their chips): a refusal arrives as the wire's message_status
  // failed — the standard failed chip below covers it — and a held clear
  // stays queued with no deadline. No /clear-specific settle chips remain.

  it('renders a discarded /clear as "Not applied" — not the never-read wording (delta C1)', () => {
    render(<UserMessageDeliveryStatus state="discarded" agentName="Mia" latest isClearCommand />)

    // A held-then-discarded command WAS read by the server (it held it and
    // answered the stop); the generic "before it read this message" wording
    // would be false for it.
    const icon = screen.getByRole('button', { name: 'Not applied' })
    fireEvent.focus(icon)
    expect(screen.getByRole('tooltip')).toHaveTextContent(
      'You stopped the turn, so this /clear was discarded — nothing was cleared. Send /clear again if you still want a fresh start.',
    )
  })

  it('keeps the generic "Not delivered" wording for a discarded non-clear message (delta C1 guard)', () => {
    render(<UserMessageDeliveryStatus state="discarded" agentName="Mia" latest />)

    expect(screen.getByRole('button', { name: 'Not delivered' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Not applied' })).toBeNull()
  })

  it('keeps failed text and exposes the exact retry action without error colours', () => {
    const onRetry = vi.fn()
    const { container } = render(
      <UserMessageDeliveryStatus state="failed" agentName="Mia" latest onRetry={onRetry} />,
    )

    expect(screen.getByText("Couldn't be sent")).toBeVisible()
    // Review finding 15: the trailing ", button" was removed from the label
    // — the element is already a real <button>, so a screen reader already
    // announces its role; keeping the literal suffix double-announced it
    // ("…, button, button"). Provenance: this assertion previously expected
    // the (buggy) doubled-announcement label text verbatim.
    const retry = screen.getByRole('button', { name: "Couldn't be sent. Try again" })
    fireEvent.focus(retry)
    expect(screen.getByRole('tooltip')).toHaveTextContent(
      "This message couldn't be delivered. Your text is kept — click to try again.",
    )
    fireEvent.click(retry)
    expect(onRetry).toHaveBeenCalledOnce()
    expect(container.innerHTML).not.toMatch(/color-(?:error|warning)|\bred-|\borange-|\bamber-/)
  })
})

describe('AssistantConnectionStatus', () => {
  it('shows the exact quiet continuation state after a long drop', () => {
    const sentence = "Connection lost. The rest of the answer appears when you're connected again."
    const help = 'This page reconnects on its own. The chat then shows what happened in the meantime.'
    render(<AssistantConnectionStatus state="paused" agentName="Mia" />)

    const status = screen.getByTestId('assistant-connection-status')
    const visible = within(status).getByText(sentence, { exact: true })
    expect(visible).toBeVisible()
    expect(status.textContent).toBe(sentence)
    const icon = within(status).getByRole('button', { name: sentence })
    expect(icon).toHaveAccessibleName(sentence)
    fireEvent.focus(icon)
    const tooltip = screen.getByRole('tooltip')
    expect(tooltip).toBeVisible()
    expect(tooltip.textContent).toBe(help)
    const labels = Array.from(status.querySelectorAll('[aria-label], [title]'), (element) =>
      [element.getAttribute('aria-label'), element.getAttribute('title')].join(' '))
    expect([status.textContent, tooltip.textContent, ...labels].join(' ')).not.toMatch(/still working|keeps working|\bMia\b/i)
  })

  it('shows Generate again when the answer can no longer resume', () => {
    const onGenerateAgain = vi.fn()
    render(
      <AssistantConnectionStatus
        state="unfinished"
        agentName="Mia"
        onGenerateAgain={onGenerateAgain}
      />,
    )

    expect(screen.getByText("This answer couldn't be finished")).toBeVisible()
    // Review finding 15: trailing ", button" removed — see the provenance
    // note on the equivalent UserMessageDeliveryStatus assertion above.
    const generate = screen.getByRole('button', { name: "Answer couldn't be finished. Generate again" })
    fireEvent.focus(generate)
    expect(screen.getByRole('tooltip')).toHaveTextContent(
      'The connection was gone for too long to continue this answer. Generate it again to get a complete reply.',
    )
    fireEvent.click(generate)
    expect(onGenerateAgain).toHaveBeenCalledOnce()
  })
})

describe('the chat connection line', () => {
  // Notifications spec §11.3 (D84): the two sentences are exact. Each is
  // visible on the line and announced once from a hidden status region (§11.1,
  // announcements), so the tooltip is allowed to go.
  it.each([
    ['offline', "Your device isn't connected to the internet. This page reconnects on its own when it's back — your messages and your agents' work are kept."],
    ['unreachable', "Can't reach the server right now. This page reconnects on its own when it's back."],
  ] as const)('renders the exact %s copy, visible and announced to screen readers (no tooltip)', (state, copy) => {
    vi.spyOn(window.navigator, 'onLine', 'get').mockReturnValue(state !== 'offline')
    useConnectionStore.setState({ isConnected: false, reconnectPhase: 'reconnecting', disconnectedAt: Date.now() - 200_000 })

    render(<ChatNoticeLines />)

    const line = screen.getByTestId('connection-status-line')
    expect(line).toHaveTextContent(copy)
    // The visible line has no role; the hidden region beside it says the sentence.
    expect(line).not.toHaveAttribute('role')
    const announced = screen.getAllByRole('status').filter((region) => region.textContent?.includes(copy))
    expect(announced).toHaveLength(1)
    expect(announced[0]).toHaveAttribute('aria-live', 'polite')
    const sentence = within(line).getByText(copy)
    expect(sentence).toBeVisible()
    expect(sentence.closest('.sr-only, [aria-hidden="true"]'), 'visible to everyone').toBeNull()

    const retry = screen.getByRole('button', { name: 'Try again' })
    act(() => retry.focus())
    expect(retry).toHaveFocus()
    expect(screen.queryByRole('tooltip'), 'no tooltip adds a second claim').toBeNull()
  })

  it('renders the exact recovery confirmation', () => {
    useConnectionStore.setState({ isConnected: true, reconnectPhase: null, reconnectedAt: Date.now(), lastDisconnectDurationMs: 200_000 })

    render(<ChatNoticeLines />)

    const announced = screen.getAllByRole('status').filter((region) => region.textContent?.includes('Up to date'))
    expect(announced).toHaveLength(1)
    expect(within(screen.getByTestId('connection-status-line')).getByText('Up to date')).toBeVisible()
  })
})

describe('deriveConnectionDisplay', () => {
  const base = {
    isConnected: false,
    reconnectPhase: 'reconnecting' as const,
    disconnectedAt: 1_000,
    reconnectedAt: null,
    lastDisconnectDurationMs: null,
    lastDisconnectWasTerminal: false,
    hasInterruptedAnswer: true,
    deviceOnline: true,
    // Review finding 14 / ADR-082: whether the server's own session_state
    // has confirmed a turn is still running for this session. Most cases
    // below are exercised offline, where this client cannot know either
    // way — default to false (the neutral "nothing confirmed running"
    // starting point most of these scenarios use).
    sessionHasActiveTurn: false,
    // #823 catch-up redesign (BE-DESIGN.md §6.5) — true while this
    // session's reconnect is still mid catch-up (between session_snapshot/
    // the incremental tail and the matching catch_up_complete). Default
    // false: most cases below represent an attach that has already fully
    // resolved one way or the other.
    awaitingCatchUp: false,
  }

  it('shows nothing for a drop shorter than 15 seconds', () => {
    expect(deriveConnectionDisplay({ ...base, now: 15_999 })).toEqual({ answer: 'hidden', chat: 'hidden' })
  })

  it('shows only the answer continuation state at 15 seconds', () => {
    expect(deriveConnectionDisplay({ ...base, now: 16_000 })).toEqual({ answer: 'paused', chat: 'hidden' })
  })

  it('distinguishes device offline from an unreachable gateway at two minutes', () => {
    expect(deriveConnectionDisplay({ ...base, now: 121_000, deviceOnline: false }).chat).toBe('offline')
    expect(deriveConnectionDisplay({ ...base, now: 121_000, deviceOnline: true }).chat).toBe('unreachable')
  })

  // Review finding 14 / ADR-082: CORRECTED — this test used to assert
  // `answer: 'unfinished'` (the literal buggy outcome the review flags: "the
  // turn still runs server-side" while the SPA shows a hard failure). A
  // turn never ends just because the browser gave up retrying (ADR-082 P1)
  // — while still disconnected there is no server signal to confirm
  // anything by, so the only honest state is the same quiet "still working"
  // continuation as any other drop, escalated only in the CHAT line (which
  // has always been about reachability, not turn completion).
  it('never claims the answer is unfinished while still offline, even after giving up retries (ADR-082 P1)', () => {
    // Once the page has stopped trying, the chat line has its own
    // stopped-trying state (notifications spec §11.1 LK-8, FR-034).
    expect(deriveConnectionDisplay({ ...base, now: 2_000, reconnectPhase: 'gave_up' })).toEqual({
      answer: 'paused',
      chat: 'gave_up',
    })
  })

  it('does not show "couldn\'t be finished" once reconnected while the server confirms the turn is still running', () => {
    expect(
      deriveConnectionDisplay({
        ...base,
        isConnected: true,
        reconnectPhase: null,
        disconnectedAt: null,
        reconnectedAt: 1_000,
        now: 1_000,
        sessionHasActiveTurn: true,
      }).answer,
    ).toBe('hidden')
  })

  it('shows "couldn\'t be finished" once reconnected and the server confirms the turn is NOT running', () => {
    expect(
      deriveConnectionDisplay({
        ...base,
        isConnected: true,
        reconnectPhase: null,
        disconnectedAt: null,
        reconnectedAt: 1_000,
        now: 1_000,
        sessionHasActiveTurn: false,
      }).answer,
    ).toBe('unfinished')
  })

  // #823 catch-up redesign (BE-DESIGN.md §6.5) — the ONLY input change this
  // lane makes to deriveConnectionDisplay itself (per the design's own DoD:
  // "phase-1 components untouched apart from the unfinished input"). The
  // gateway's session_state frame (which sessionHasActiveTurn is read from)
  // arrives BEFORE catch_up_complete in the real attach sequence (§4.1 A6),
  // so — even though it is already present locally — treating it as
  // authoritative before the matching catch_up_complete has actually landed
  // risks flashing "couldn't be finished" mid catch-up on a reconnect whose
  // incremental tail (or snapshot replay) hasn't finished being applied yet.
  it('never shows "couldn\'t be finished" while still mid catch-up, even if the connection is already reconnected and the server says no active turn', () => {
    expect(
      deriveConnectionDisplay({
        ...base,
        isConnected: true,
        reconnectPhase: null,
        disconnectedAt: null,
        reconnectedAt: 1_000,
        now: 1_000,
        sessionHasActiveTurn: false,
        awaitingCatchUp: true,
      }).answer,
    ).toBe('hidden')
  })

  it('shows Up to date only after a state that was visible, and only for two seconds', () => {
    const recovered = {
      ...base,
      isConnected: true,
      reconnectPhase: null,
      disconnectedAt: null,
      reconnectedAt: 50_000,
      lastDisconnectDurationMs: 15_000,
      // This scenario is about the CHAT recovery line, not an interrupted
      // answer — no assistant bubble is under test here.
      hasInterruptedAnswer: false,
    }
    expect(deriveConnectionDisplay({ ...recovered, now: 51_999 })).toEqual({ answer: 'hidden', chat: 'back' })
    expect(deriveConnectionDisplay({ ...recovered, now: 52_000 })).toEqual({ answer: 'hidden', chat: 'hidden' })
    expect(deriveConnectionDisplay({ ...recovered, now: 51_000, lastDisconnectDurationMs: 14_999 })).toEqual({
      answer: 'hidden',
      chat: 'hidden',
    })
  })
})

describe('chat connection line timing', () => {
  it('waits two minutes, then shows the calm line and a two-second recovery confirmation', () => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date('2026-09-22T00:00:00Z'))
    const disconnectedAt = Date.now()
    useConnectionStore.setState({
      isConnected: false,
      reconnectPhase: 'reconnecting',
      disconnectedAt,
      disconnectedAssistantMessageId: 'assistant-1',
    })

    render(<ChatNoticeLines />)
    expect(screen.queryByTestId('connection-status-line')).not.toBeInTheDocument()

    act(() => vi.advanceTimersByTime(120_000))
    expect(screen.getByTestId('connection-status-line')).toHaveTextContent(
      "Can't reach the server right now. This page reconnects on its own when it's back.",
    )
    expect(within(screen.getByTestId('connection-status-line')).getByRole('button', { name: 'Try again' })).toBeInTheDocument()

    act(() => {
      useConnectionStore.setState({
        isConnected: true,
        reconnectPhase: null,
        disconnectedAt: null,
        reconnectedAt: Date.now(),
        lastDisconnectDurationMs: 120_000,
      })
    })
    expect(screen.getByTestId('connection-status-line')).toHaveTextContent('Up to date')

    act(() => vi.advanceTimersByTime(2_000))
    expect(screen.queryByTestId('connection-status-line')).not.toBeInTheDocument()
  })
})

// Review finding 13: "Status components keep re-rendering every second after
// the first reconnect." reconnectedAt was never cleared after the "Up to
// date" note, so `active` (`!isConnected || reconnectedAt !== null`) stayed
// true forever and the 1-second ticking timer never stopped — on EVERY
// assistant-message row, since AssistantMessageConnectionStatus started its
// timer before checking whether this row was even the disconnected one.
describe('finding 13 — permanent 1s timers after reconnect', () => {
  it('clears reconnectedAt ~2s after recovery, so the ticking timer stops for good', () => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date('2026-09-22T00:00:00Z'))
    // Drive the real setConnected(...) action (the only production path
    // that ever writes reconnectedAt — OmnipusRuntimeProvider.tsx), rather
    // than poking the store directly, so this exercises the actual fix
    // (the auto-clear timer lives inside that action).
    act(() => useConnectionStore.getState().setConnected(false))
    useConnectionStore.setState({ disconnectedAssistantMessageId: 'assistant-1' })
    // Advance past QUIET_DROP_MS (15s) so the drop was long enough to have
    // been shown — deriveConnectionDisplay only offers a "back"/recovery
    // state at all when the drop itself was visible.
    act(() => vi.advanceTimersByTime(16_000))
    act(() => useConnectionStore.getState().setConnected(true))

    render(<ChatNoticeLines />)
    // "Up to date" is visible immediately after recovery.
    expect(screen.getByTestId('connection-status-line')).toHaveTextContent('Up to date')

    // BUG REGRESSION: before the fix, reconnectedAt was never cleared, so
    // `active` stayed true and the component (and every assistant-message
    // row's own status component) kept a 1-second setInterval running
    // forever.
    act(() => vi.advanceTimersByTime(2_500))
    expect(useConnectionStore.getState().reconnectedAt).toBeNull()
  })

  it('never starts a timer for an assistant row that is not the disconnected one', () => {
    const setIntervalSpy = vi.spyOn(window, 'setInterval')
    useConnectionStore.setState({
      isConnected: false,
      reconnectPhase: 'reconnecting',
      disconnectedAt: Date.now(),
      disconnectedAssistantMessageId: 'assistant-DISCONNECTED',
    })

    // This row is a DIFFERENT message than the one that was disconnected —
    // before the fix, useConnectionNow's setInterval ran regardless, for
    // EVERY assistant row in the thread, before the messageId check ever
    // short-circuited the render.
    render(<AssistantMessageConnectionStatus messageId="assistant-UNRELATED" agentName="Mia" />)

    expect(setIntervalSpy).not.toHaveBeenCalled()
    setIntervalSpy.mockRestore()
  })

  it('narrows its store subscription: an unrelated connection-store field change does not re-render the row', () => {
    useConnectionStore.setState({
      isConnected: false,
      reconnectPhase: 'reconnecting',
      disconnectedAt: Date.now(),
      disconnectedAssistantMessageId: 'assistant-1',
    })

    // React.Profiler's onRender fires on every commit of the wrapped
    // subtree, including a child re-rendering with no prop change — unlike
    // counting an outer wrapper's own render, which only proves the WRAPPER
    // didn't re-render, not the subscribed child.
    let commitCount = 0
    render(
      <Profiler id="probe" onRender={() => { commitCount += 1 }}>
        <AssistantMessageConnectionStatus messageId="assistant-1" agentName="Mia" />
      </Profiler>,
    )
    const commitsAfterMount = commitCount

    // liteMode is unrelated to anything deriveConnectionDisplay reads.
    // BUG REGRESSION: before the fix, the component subscribed to
    // `(state) => state` (the WHOLE store), so this unrelated field
    // flipping re-rendered it anyway.
    act(() => {
      useConnectionStore.setState({ liteMode: true })
    })

    expect(commitCount).toBe(commitsAfterMount)
  })
})

// Review finding 15: a11y gaps in ConnectionStatus.tsx.
describe('finding 15 — accessibility gaps', () => {
  it('never fades the failed-send Try again button, even when not the latest message', () => {
    const { container } = render(
      <UserMessageDeliveryStatus state="failed" agentName="Mia" latest={false} onRetry={vi.fn()} />,
    )
    // BUG REGRESSION: the whole point of "failed" is that it needs action —
    // fading was meant only for the passive ticks (queued/received/working),
    // not this actionable, WCAG 1.4.13-relevant control.
    expect(container.innerHTML).not.toMatch(/opacity-40/)
  })

  it('the tooltip can be dismissed with Escape (WCAG 1.4.13 dismissable)', () => {
    render(<UserMessageDeliveryStatus state="received" agentName="Mia" latest onRetry={vi.fn()} />)
    const icon = screen.getByRole('button', { name: 'Received' })
    fireEvent.focus(icon)
    expect(screen.getByRole('tooltip')).toBeInTheDocument()

    fireEvent.keyDown(icon, { key: 'Escape' })
    expect(screen.queryByRole('tooltip')).not.toBeInTheDocument()
  })

  it('the tooltip is hoverable — the pointer can rest on it (WCAG 1.4.13 hoverable)', () => {
    render(<UserMessageDeliveryStatus state="received" agentName="Mia" latest onRetry={vi.fn()} />)
    const icon = screen.getByRole('button', { name: 'Received' })
    fireEvent.focus(icon)
    const tooltip = screen.getByRole('tooltip')
    // BUG REGRESSION: `pointer-events-none` made it impossible for a mouse
    // user to move the pointer FROM the trigger ONTO the tooltip itself —
    // any such movement crossed dead space and the tooltip vanished.
    expect(tooltip.className).not.toMatch(/pointer-events-none/)
  })

  it('does not double-announce ", button" — the label is not appended with it when the element is already a real <button>', () => {
    render(<UserMessageDeliveryStatus state="failed" agentName="Mia" latest onRetry={vi.fn()} />)
    // A real <button> already announces its role as "button" to a screen
    // reader; appending ", button" to the label text makes that
    // "…, button, button". accessible name must not contain the literal
    // string.
    const retry = screen.getByRole('button', { name: /Couldn't be sent/ })
    expect(retry.getAttribute('aria-label')).not.toMatch(/,\s*button\s*$/i)
  })
})

// Review finding 14 / ADR-082: the component-level wiring for the two pure
// deriveConnectionDisplay assertions above.
describe('finding 14 — AssistantMessageConnectionStatus wiring', () => {
  const TEST_SID = 'finding-14-session'

  afterEach(() => {
    useChatStore.setState({ sessionsById: {} })
    useSessionStore.setState({ activeSessionId: null })
  })

  it('does not render Generate again while the server confirms the session still has an active turn', () => {
    useConnectionStore.setState({
      isConnected: true,
      reconnectPhase: null,
      disconnectedAt: null,
      reconnectedAt: null,
      lastDisconnectDurationMs: 20_000,
      lastDisconnectWasTerminal: true,
      disconnectedAssistantMessageId: 'assistant-1',
    })
    useSessionStore.setState({ activeSessionId: TEST_SID })
    // activeTurnId lives on the per-session bucket, not the flat foreground
    // state — see ConnectionStatus.tsx's own read for why.
    useChatStore.setState({
      sessionsById: { [TEST_SID]: { activeTurnId: 'turn-still-running' } as never },
    })

    render(<AssistantMessageConnectionStatus messageId="assistant-1" agentName="Mia" />)
    // BUG REGRESSION: before the fix this rendered "Generate again" purely
    // because the client had given up retrying — even though ADR-082 says
    // the turn keeps running regardless, and the server (via session_state)
    // has just confirmed exactly that.
    expect(screen.queryByTestId('assistant-connection-status')).not.toBeInTheDocument()
  })

  it('BE-DESIGN.md §6.5 / Opus review round 2 item 5: renders once reconnected even though disconnectedAssistantMessageId was already cleared, when catch_up_complete already confirmed the turn ended with no done()', () => {
    // Regression: connection.ts::setConnected(true) clears
    // disconnectedAssistantMessageId the INSTANT the socket reconnects — so
    // gating this component purely on `disconnectedHere` made the
    // awaitingCatchUp check downstream in deriveConnectionDisplay
    // unreachable dead code: by the time catch-up could possibly have
    // resolved, this component had already returned null. §6.5's real rule
    // doesn't need the connection store's transient flag at all.
    //
    // Opus review round 3 item N1: the ORIGINAL version of this test set
    // `activeTurnId: null` + a message with an unrelated `turnId` directly,
    // with no signal of whether catch-up had actually run — which is
    // EXACTLY the shape of a plain live turn too (see the sibling "does NOT
    // render" test just below), so it could not tell the two apart. That
    // was the test's own oracle bug the round-3 fix's reactive comparison
    // then matched: it flagged every live turn as "unfinished" from its
    // first token. Fixed here by setting `confirmedUnfinished: true`
    // directly — the flag only `catch_up_complete`'s reducer sets, and only
    // when session_state.active_turn actually confirmed this turn is gone
    // (see ChatMessage.confirmedUnfinished's own doc comment).
    useConnectionStore.setState({
      isConnected: true,
      reconnectPhase: null,
      disconnectedAt: null,
      reconnectedAt: null,
      lastDisconnectDurationMs: 20_000,
      lastDisconnectWasTerminal: true,
      disconnectedAssistantMessageId: null, // already cleared by setConnected(true)
    })
    useSessionStore.setState({ activeSessionId: TEST_SID })
    useChatStore.setState({
      sessionsById: {
        [TEST_SID]: {
          activeTurnId: null, // session_state confirms no turn running
          awaitingCatchUp: false, // catch_up_complete has already resolved
          isReplaying: false,
          messageOrder: ['assistant-1'],
          messagesById: {
            'assistant-1': {
              id: 'assistant-1',
              role: 'assistant',
              content: 'partial answer',
              timestamp: '2026-09-24T00:00:00Z',
              status: 'streaming',
              isStreaming: true,
              turnId: 'turn-gone-before-restart',
              // Set by catch_up_complete's own sweep once it confirmed
              // session_state.active_turn is not this turn — not derived
              // reactively here.
              confirmedUnfinished: true,
            },
          },
        } as never,
      },
    })

    render(<AssistantMessageConnectionStatus messageId="assistant-1" agentName="Mia" />)
    expect(screen.getByTestId('assistant-connection-status')).toBeInTheDocument()
  })

  it('Opus review round 3 item N1: does NOT render for a plain live turn that never disconnected, however many tokens it has streamed', () => {
    // Browser-confirmed regression: "This answer couldn't be finished ·
    // Generate again" rendered under EVERY answer while it streamed, no
    // disconnect needed — reproduced at token t006 of a live turn. Root
    // cause: activeTurnId is only ever set from session_state.active_turn,
    // which for an ordinary live turn never arrives mid-turn — so a bare
    // `msg.turnId !== activeTurnId` reactive comparison was true from the
    // very first token. This bucket shape is deliberately identical to a
    // real live turn: isConnected true, never disconnected
    // (disconnectedAssistantMessageId null throughout), activeTurnId still
    // null (no session_state.active_turn has fired — this IS what a live
    // turn's bucket looks like), the message open and streaming, and
    // crucially NO confirmedUnfinished flag — because catch_up_complete has
    // never run for this session at all.
    useConnectionStore.setState({
      isConnected: true,
      reconnectPhase: null,
      disconnectedAt: null,
      reconnectedAt: null,
      lastDisconnectDurationMs: 0,
      lastDisconnectWasTerminal: false,
      disconnectedAssistantMessageId: null,
    })
    useSessionStore.setState({ activeSessionId: TEST_SID })
    useChatStore.setState({
      sessionsById: {
        [TEST_SID]: {
          activeTurnId: null,
          awaitingCatchUp: false,
          isReplaying: false,
          messageOrder: ['assistant-1'],
          messagesById: {
            'assistant-1': {
              id: 'assistant-1',
              role: 'assistant',
              content: 't001 t002 t003 t004 t005 t006 ',
              timestamp: '2026-09-24T00:00:00Z',
              status: 'streaming',
              isStreaming: true,
              turnId: 'turn-live',
              // No confirmedUnfinished — catch_up_complete never ran.
            },
          },
        } as never,
      },
    })

    render(<AssistantMessageConnectionStatus messageId="assistant-1" agentName="Mia" />)
    expect(screen.queryByTestId('assistant-connection-status')).not.toBeInTheDocument()
  })

  it('resends by message id (including any attachments) via resendMessage, not a fresh sendMessage call', () => {
    useConnectionStore.setState({
      isConnected: true,
      reconnectPhase: null,
      disconnectedAt: null,
      reconnectedAt: null,
      lastDisconnectDurationMs: 20_000,
      lastDisconnectWasTerminal: true,
      disconnectedAssistantMessageId: 'assistant-1',
    })
    const resendMessage = vi.fn()
    useSessionStore.setState({ activeSessionId: TEST_SID })
    useChatStore.setState({
      sessionsById: { [TEST_SID]: { activeTurnId: null } as never },
      messages: [
        { id: 'user-msg-1', role: 'user', content: 'hi', timestamp: '2026-09-22T00:00:00Z', status: 'done' },
      ] as never,
      resendMessage,
    })

    render(<AssistantMessageConnectionStatus messageId="assistant-1" agentName="Mia" />)
    const generate = screen.getByRole('button', { name: /Generate again/ })
    fireEvent.click(generate)
    // BUG REGRESSION: before the fix this called `sendMessage(lastUser.content)`
    // — a NEW message id, dropping any attachments the original carried.
    expect(resendMessage).toHaveBeenCalledWith('user-msg-1')
  })
})
