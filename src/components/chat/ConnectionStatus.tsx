import React, { useEffect, useId, useState } from 'react'
import {
  ArrowClockwise,
  Check,
  Checks,
  Clock,
  CloudSlash,
  PauseCircle,
  Prohibit,
  WifiSlash,
} from '@phosphor-icons/react'
import { Button } from '@/components/ui/button'
import { IconButton } from '@/components/ui/icon-button'
import { ChatColumn } from './ChatColumn'
import { useConnectionStore } from '@/store/connection'
import { useChatStore } from '@/store/chat'
import type { FirstSendStatus } from '@/store/chat/types'
import { useSessionStore } from '@/store/session'
import { cn } from '@/lib/utils'
import { isForceLoggingOut } from '@/lib/authLogout'
import { useCheckingSignIn } from '@/lib/signInCheck'
import type { UserDeliveryState } from '@/lib/userDeliveryState'
import { dismissRestartNotice, useRestartInterrupted, useRestartNoticeDismissal } from './useRestartInterrupted'
import { carrierToSystemLine, type SystemLineContent } from '@/lib/system-line-adapter'
import { SystemLine, type SystemLineButton } from './SystemLine'


const FIRST_SEND_COPY: Record<FirstSendStatus, { label: string; action?: 'Retry' | 'Generate again' }> = {
  sending: { label: 'Sending…' },
  unconfirmed: { label: 'Delivery not confirmed', action: 'Retry' },
  retrying: { label: 'Checking delivery…' },
  checking_chat: { label: 'Checking chat…' },
  check_failed: { label: 'Could not check this chat', action: 'Retry' },
  not_saved: { label: 'Could not save message', action: 'Retry' },
  saved: { label: 'Saved' },
  answer_not_started: { label: 'Message saved, but no answer started', action: 'Generate again' },
  unfinished: { label: "Couldn't finish", action: 'Generate again' },
}
export type AssistantConnectionState = 'paused' | 'unfinished'
/**
 * The chat's connection line: still trying (`unreachable`, `offline`), the
 * page has stopped trying (`gave_up`, `gave_up_offline`), or back (`back`).
 */
export type ChatConnectionState = 'offline' | 'unreachable' | 'gave_up' | 'gave_up_offline' | 'back'

const QUIET_DROP_MS = 15_000
const CHAT_NOTICE_MS = 120_000
const RECOVERY_NOTICE_MS = 2_000

// Review finding 15 (WCAG 1.4.13 — Content on Hover or Focus): the tooltip
// must be DISMISSABLE (Escape closes it), HOVERABLE (the pointer can move
// from the trigger onto the tooltip itself without it disappearing), and
// PERSISTENT (stays open until the trigger loses focus/hover, or Escape).
// Fixed by:
//   - moving the open/close hover handlers to the OUTER wrapper (so hovering
//     either the trigger or the tooltip body keeps it open — before this,
//     `pointer-events-none` also meant the tooltip couldn't receive hover at
//     all, so ANY movement toward it crossed dead space and closed it);
//   - an Escape keydown handler that force-closes it;
//   - dropping `pointer-events-none` now that the tooltip is a legitimate
//     hover target.
function tooltipWrapperHandlers(setOpen: (open: boolean) => void) {
  return {
    onMouseEnter: () => setOpen(true),
    onMouseLeave: () => setOpen(false),
    onKeyDown: (event: React.KeyboardEvent) => {
      if (event.key === 'Escape') setOpen(false)
    },
  }
}

function StatusTooltip({
  label,
  tooltip,
  children,
  latest = true,
}: {
  label: string
  tooltip: string
  children: React.ReactNode
  latest?: boolean
}) {
  const [open, setOpen] = useState(false)
  const tooltipId = useId()
  return (
    <span className="relative inline-flex" {...tooltipWrapperHandlers(setOpen)}>
      <IconButton
        size="sm"
        aria-label={label}
        aria-describedby={open ? tooltipId : undefined}
        onFocus={() => setOpen(true)}
        onBlur={() => setOpen(false)}
        onClick={() => setOpen((value) => !value)}
        className={cn(
          'text-[var(--color-secondary)] transition-opacity motion-reduce:transition-none',
          latest ? 'opacity-100' : 'opacity-40 group-hover:opacity-100 group-focus-within:opacity-100',
        )}
      >
        {children}
      </IconButton>
      {open && (
        <span
          id={tooltipId}
          role="tooltip"
          className="absolute bottom-full right-0 z-50 mb-[var(--space-1)] w-64 rounded-md border border-[var(--color-border)] bg-[var(--color-surface-3)] px-[var(--space-2)] py-[var(--space-1)] text-left text-[length:var(--type-caption-size)] text-[var(--color-secondary)] shadow-lg"
        >
          {tooltip}
        </span>
      )}
    </span>
  )
}

function StatusActionButton({
  label,
  tooltip,
  onClick,
  testId,
  disabled,
  children,
}: {
  label: string
  tooltip: string
  onClick?: () => void
  disabled?: boolean
  /**
   * Optional stable hook for e2e specs. The failed-send retry keeps the
   * pre-#823 id `user-message-retry` so `tests/e2e/open-in-chat.spec.ts`'s
   * §253(c) resend path keeps testing the same affordance across the
   * banner-to-message-level redesign.
   */
  testId?: string
  children: React.ReactNode
}) {
  const [open, setOpen] = useState(false)
  const tooltipId = useId()
  return (
    <span className="relative inline-flex" {...tooltipWrapperHandlers(setOpen)}>
      <Button
        variant="ghost"
        size="sm"
        onClick={onClick}
        disabled={disabled}
        data-testid={testId}
        aria-label={label}
        aria-describedby={open ? tooltipId : undefined}
        onFocus={() => setOpen(true)}
        onBlur={() => setOpen(false)}
        onPointerDown={() => setOpen(true)}
        className="h-8 gap-[var(--space-1)] px-[var(--space-2)] font-[var(--font-weight-regular)] text-[var(--color-secondary)]"
      >
        {children}
      </Button>
      {open && (
        <span
          id={tooltipId}
          role="tooltip"
          className="absolute bottom-full right-0 z-50 mb-[var(--space-1)] w-64 rounded-md border border-[var(--color-border)] bg-[var(--color-surface-3)] px-[var(--space-2)] py-[var(--space-1)] text-left text-[length:var(--type-caption-size)] text-[var(--color-secondary)] shadow-lg"
        >
          {tooltip}
        </span>
      )}
    </span>
  )
}

/**
 * The quiet icon-chip copy for every non-failed, non-first-send delivery
 * state. Extracted so the /clear-specific variant (delta re-review C1)
 * reads as a table instead of a ternary chain:
 *   - 'discarded' for a /clear — "Not applied": the generic wording says the
 *     text was never read, which is false for a held-then-discarded command.
 * (Ruling S3-02 deleted the 'not-performed' and 'unconfirmed' variants: a
 * refused /clear is the wire's message_status failed — the failed chip in
 * UserMessageDeliveryStatus covers it — and a /clear the server holds
 * (message_status held) shows the held copy, with no deadline.) Both are passive (no action button): the honest repair
 * for a /clear is to send /clear again, which the tooltip says.
 */
function deliveryStateCopy(
  state: UserDeliveryState,
  agentName: string,
  isClearCommand: boolean,
): { label: string; tooltip: string; icon: React.ReactNode } {
  if (state === 'queued') {
    return {
      label: 'Not sent yet, will be sent automatically',
      tooltip: "Not sent yet — it will be sent automatically as soon as you're back online.",
      icon: <Clock size={14} aria-hidden="true" />,
    }
  }
  if (state === 'held' && isClearCommand) {
    // The server holds this /clear while it stops the agent's running reply so
    // the clear can apply (message_status held) - the only state in which a
    // /clear shows a pending look at all.
    return {
      label: 'Not sent yet, will be sent automatically',
      tooltip: `Stopping ${agentName}'s current reply first. Your /clear is applied as soon as it has stopped. Nothing has been cleared yet.`,
      icon: <Clock size={14} aria-hidden="true" />,
    }
  }
  if (state === 'held') {
    return {
      label: `Waiting \u2014 delivered when ${agentName} runs again`,
      tooltip: `${agentName} is stopped. Your message is saved and will be delivered when ${agentName} runs again.`,
      icon: <Clock size={14} aria-hidden="true" />,
    }
  }
  if (state === 'received') {
    return {
      label: 'Received',
      tooltip: `Received. ${agentName} will pick it up after finishing the current step.`,
      icon: <Check size={14} aria-hidden="true" />,
    }
  }
  if (state === 'discarded') {
    return isClearCommand
      ? {
          label: 'Not applied',
          tooltip: 'You stopped the turn, so this /clear was discarded — nothing was cleared. Send /clear again if you still want a fresh start.',
          icon: <Prohibit size={14} aria-hidden="true" />,
        }
      : {
          label: 'Not delivered',
          tooltip: `Not delivered. You stopped ${agentName} before it read this message, so it was discarded.`,
          icon: <Prohibit size={14} aria-hidden="true" />,
        }
  }
  return {
    label: `${agentName} is working on it`,
    tooltip: `${agentName} is working on this.`,
    icon: <Checks size={14} aria-hidden="true" />,
  }
}

export function UserMessageDeliveryStatus({
  state,
  agentName,
  latest = false,
  onRetry,
  onDiscard,
  firstSendStatus,
  onGenerateAgain,
  isClearCommand = false,
}: {
  state: UserDeliveryState
  agentName: string
  latest?: boolean
  onRetry?: () => void
  /** #1833: remove a message held because its chat was not saved ('unsaved'). */
  onDiscard?: () => void
  firstSendStatus?: FirstSendStatus
  onGenerateAgain?: () => void
  /** The message is a /clear command — only the 'discarded' copy changes for
   * it (delta re-review C1): the generic "not delivered" wording says the
   * text was never read, which is false for a held-then-discarded /clear. */
  isClearCommand?: boolean
}) {
  const connected = useConnectionStore((s) => s.isConnected)
  const busy = useChatStore((s) => s.isStreaming || s.isReplaying)
  if (firstSendStatus && !(firstSendStatus === 'saved' && (state === 'working' || state === 'failed'))) {
    const copy = FIRST_SEND_COPY[firstSendStatus]
    return (
      <div role="status" aria-live="polite" data-testid="user-message-delivery-status" className="flex min-h-8 items-center justify-end text-[length:var(--type-caption-size)] text-[var(--color-secondary)]">
        {copy.action ? (
          <StatusActionButton
            label={copy.action}
            tooltip={copy.action === 'Retry'
              ? connected ? 'Retry the original message or check its saved chat. Recovery across a gateway restart can create a second chat.' : 'Reconnect before checking this message.'
              : 'Start a new answer in this saved chat. This may repeat work or tool actions.'}
            disabled={!connected || busy}
            testId={copy.action === 'Retry' ? 'user-message-retry' : undefined}
            onClick={copy.action === 'Retry' ? onRetry : onGenerateAgain}
          >
            <ArrowClockwise size={14} aria-hidden="true" />
            <span>{copy.label}</span>
            <span aria-hidden="true">{' · '}</span>
            <span>{copy.action}</span>
          </StatusActionButton>
        ) : <span>{copy.label}</span>}
      </div>
    )
  }
  if (state === 'unsaved') {
    // #1833: the chat this follow-up was typed in was abandoned before it was
    // saved. Nothing is sent; the user decides. Actionable, so never faded.
    return (
      <div
        role="status"
        aria-live="polite"
        data-testid="user-message-delivery-status"
        className="flex min-h-8 items-center justify-end text-[length:var(--type-caption-size)] text-[var(--color-secondary)]"
      >
        <StatusActionButton
          onClick={onDiscard}
          testId="user-message-discard"
          label="Not sent: its chat was not saved. Discard"
          tooltip="You started a new chat before the chat this message was written in was saved, so this message was not sent anywhere. Discard it to remove it."
        >
          <Clock size={14} aria-hidden="true" />
          <span>Not sent: its chat was not saved</span>
          <span aria-hidden="true">{' · '}</span>
          <span>Discard</span>
        </StatusActionButton>
      </div>
    )
  }
  if (state === 'failed') {
    return (
      // Review finding 15 (contrast): fading was designed for the passive
      // ticks below (queued/received/working) — an actionable "failed,
      // needs a retry" control must NEVER fade to 40% opacity regardless of
      // `latest`, or it falls below the spec's own 4.5:1 contrast
      // requirement on an older message.
      <div
        role="status"
        aria-live="polite"
        data-testid="user-message-delivery-status"
        className="flex min-h-8 items-center justify-end text-[length:var(--type-caption-size)] text-[var(--color-secondary)]"
      >
        <StatusActionButton
          onClick={onRetry}
          testId="user-message-retry"
          label="Couldn't be sent. Try again"
          tooltip="This message couldn't be delivered. Your text is kept — click to try again."
        >
          <ArrowClockwise size={14} aria-hidden="true" />
          <span>Couldn't be sent</span>
          <span aria-hidden="true">{' · '}</span>
          <span>Try again</span>
        </StatusActionButton>
      </div>
    )
  }

  // A /clear in flight on a connected chat (queued, not held) shows no chip:
  // "not sent yet" would be false, and only a held /clear has anything to say.
  if (state === 'queued' && isClearCommand && connected) return null

  const copy = deliveryStateCopy(state, agentName, isClearCommand)

  return (
    <div role="status" aria-live="polite" data-testid="user-message-delivery-status" className="flex min-h-8 items-center justify-end">
      <StatusTooltip label={copy.label} tooltip={copy.tooltip} latest={latest}>
        {copy.icon}
      </StatusTooltip>
    </div>
  )
}

export function AssistantConnectionStatus({
  state,
  onGenerateAgain,
}: {
  state: AssistantConnectionState
  /** Not shown: no line claims what the agent is doing while the page is offline (§11.3, D84). */
  agentName: string
  onGenerateAgain?: () => void
}) {
  if (state === 'paused') {
    return (
      <div
        role="status"
        aria-live="polite"
        data-testid="assistant-connection-status"
        className="flex items-center gap-[var(--space-1)] text-[length:var(--type-caption-size)] text-[var(--color-secondary)]"
      >
        <StatusTooltip
          label="Connection lost. The rest of the answer appears when you're connected again."
          tooltip="This page reconnects on its own. The chat then shows what happened in the meantime."
        >
          <PauseCircle size={15} aria-hidden="true" />
        </StatusTooltip>
        <span>Connection lost. The rest of the answer appears when you're connected again.</span>
      </div>
    )
  }

  return (
    <div
      role="status"
      aria-live="polite"
      data-testid="assistant-connection-status"
      className="flex items-center gap-[var(--space-1)] text-[length:var(--type-caption-size)] text-[var(--color-secondary)]"
    >
      <StatusActionButton
        onClick={onGenerateAgain}
        label="Answer couldn't be finished. Generate again"
        tooltip="The connection was gone for too long to continue this answer. Generate it again to get a complete reply."
      >
        <ArrowClockwise size={14} aria-hidden="true" />
        <span>This answer couldn't be finished</span>
        <span aria-hidden="true">{' · '}</span>
        <span>Generate again</span>
      </StatusActionButton>
    </div>
  )
}

interface ConnectionDisplayInput {
  isConnected: boolean
  reconnectPhase: 'reconnecting' | 'slow' | 'gave_up' | null
  disconnectedAt: number | null
  reconnectedAt: number | null
  lastDisconnectDurationMs: number | null
  lastDisconnectWasTerminal: boolean
  hasInterruptedAnswer: boolean
  deviceOnline: boolean
  now: number
  /**
   * Review finding 14 / ADR-082: true when the session's own `session_state`
   * frame has confirmed (most recently) that a turn is still running for
   * this session — i.e. `ChatStore.activeTurnId` is non-null. This is the
   * ONLY thing that can honestly answer "did the turn finish" — a turn
   * never ends just because the browser gave up reconnecting (ADR-082 P1),
   * so the client cannot claim "couldn't be finished" from local reconnect
   * state alone. It can only make that claim once RECONNECTED and the
   * server's own signal says the turn is no longer in flight.
   */
  sessionHasActiveTurn: boolean
  /**
   * #823 catch-up redesign (BE-DESIGN.md §6.5) — true while this session's
   * reconnect is still mid catch-up (between `session_snapshot`/the
   * incremental journal tail and the matching `catch_up_complete`, or
   * before any attach has resolved at all — SessionChatState.awaitingCatchUp,
   * set true by the `session_snapshot` case and cleared by
   * `catch_up_complete`, see src/store/chat/slices/catchup-frames.ts).
   * `session_state` (sessionHasActiveTurn's own source) arrives BEFORE
   * catch_up_complete in the real attach sequence (§4.1 A6), so treating it
   * as authoritative before the catch-up it belongs to has actually
   * finished being applied risks flashing "couldn't be finished" mid
   * catch-up. This is the ONLY input change this lane makes to this
   * function (BE-DESIGN.md §9's Lane C DoD: "phase-1 components untouched
   * apart from the unfinished input").
   */
  awaitingCatchUp: boolean
}

export function deriveConnectionDisplay(input: ConnectionDisplayInput): {
  answer: 'hidden' | AssistantConnectionState
  chat: 'hidden' | ChatConnectionState
} {
  if (input.isConnected) {
    const showedProblem = (input.lastDisconnectDurationMs ?? 0) >= QUIET_DROP_MS || input.lastDisconnectWasTerminal
    const showRecovery = showedProblem && input.reconnectedAt !== null && input.now - input.reconnectedAt < RECOVERY_NOTICE_MS
    // Review finding 14: reconnected AND the server confirms no turn is
    // in flight for this session is the only honest "couldn't be
    // finished" signal — see sessionHasActiveTurn's doc comment.
    // #823 catch-up redesign (§6.5): also gated on the catch-up for THIS
    // attach having actually finished — see awaitingCatchUp's doc comment.
    const answer: 'hidden' | AssistantConnectionState =
      input.hasInterruptedAnswer && !input.sessionHasActiveTurn && !input.awaitingCatchUp
        ? 'unfinished'
        : 'hidden'
    return { answer, chat: showRecovery ? 'back' : 'hidden' }
  }

  const elapsed = input.disconnectedAt === null ? 0 : Math.max(0, input.now - input.disconnectedAt)
  const terminal = input.reconnectPhase === 'gave_up'
  // ADR-082 P1: a turn never ends just because the UI gave up reconnecting
  // — the server keeps working regardless of connection state. While still
  // disconnected there is no server signal available at all, so the only
  // honest state is the same quiet "still working" continuation as any
  // other drop — NEVER 'unfinished', which this client cannot yet know.
  const answer = input.hasInterruptedAnswer && (terminal || elapsed >= QUIET_DROP_MS) ? 'paused' : 'hidden'
  // After the page has stopped trying (about 20 minutes, ws.ts), the line says
  // so; an offline device keeps its own sentence, because the page reconnects
  // by itself when the device comes back online (ws.ts::_onOnline).
  const chat = terminal
    ? (input.deviceOnline ? 'gave_up' : 'gave_up_offline')
    : elapsed >= CHAT_NOTICE_MS
      ? (input.deviceOnline ? 'unreachable' : 'offline')
      : 'hidden'
  return { answer, chat }
}

function useConnectionNow(active: boolean): number {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    if (!active) return undefined
    const timer = window.setInterval(() => setNow(Date.now()), 1_000)
    return () => window.clearInterval(timer)
  }, [active])
  return now
}

/**
 * Notifications spec §11.3 (D84, R2-MAJ-013): the browser↔server loss
 * sentences, shared by the chat line and the app-wide banner. The browser
 * cannot tell a dropped connection from a stopped server, so neither sentence
 * says what the server or the agents are doing ("Your agents keep working."
 * is not used). The offline form is VOICE samples §18.
 */
export const CONNECTION_LOSS_TEXT = {
  unreachable: "Can't reach the server right now. This page reconnects on its own when it's back.",
  gave_up: "Can't reach the server, and this page has stopped trying. Check that Omnipus is running, then try again.",
  offline: "Your device isn't connected to the internet. This page reconnects on its own when it's back — your messages and your agents' work are kept.",
} as const

/** The sentence of the chat's connection line, per state. */
export const CHAT_CONNECTION_TEXT: Record<ChatConnectionState, string> = {
  unreachable: CONNECTION_LOSS_TEXT.unreachable,
  offline: CONNECTION_LOSS_TEXT.offline,
  gave_up: CONNECTION_LOSS_TEXT.gave_up,
  gave_up_offline: CONNECTION_LOSS_TEXT.offline,
  back: 'Up to date',
}

/** Which loss sentence applies now, or null while connected or before the first reconnect phase. */
export function connectionLossKind(
  isConnected: boolean,
  reconnectPhase: 'reconnecting' | 'slow' | 'gave_up' | null,
  deviceOnline: boolean,
): keyof typeof CONNECTION_LOSS_TEXT | null {
  if (isConnected || reconnectPhase === null) return null
  // FR-034: once the page has stopped trying, an online device says so; an
  // offline device keeps its sentence (it reconnects when it is back online).
  if (!deviceOnline) return 'offline'
  return reconnectPhase === 'gave_up' ? 'gave_up' : 'unreachable'
}

/**
 * §11.3: the one app-wide browser↔server loss indicator, shown in every
 * reconnecting phase (not only after giving up), with the same sentence as
 * the chat line. Client-only; nothing is saved. A polite status, not an
 * alert. Mounted once in the app shell's banner area.
 */
export function AppConnectionBanner() {
  const loss = useConnectionStore((state) => connectionLossKind(
    state.isConnected,
    state.reconnectPhase,
    typeof navigator === 'undefined' ? true : navigator.onLine !== false,
  ))
  // Signed-in browsers FR-097: while the sign-in is being checked after a 401,
  // or a forced sign-out is under way, the socket may drop because the sign-in
  // ended. "Can't reach the server" would then contradict the sign-in notice,
  // so the banner stays hidden; the sign-in screen explains what happened.
  const checkingSignIn = useCheckingSignIn()
  if (loss === null || checkingSignIn || isForceLoggingOut()) return null
  return (
    <div
      data-testid="connection-loss-banner"
      data-loss={loss}
      role="status"
      aria-live="polite"
      className="flex shrink-0 flex-wrap items-center justify-center gap-[var(--space-1)] border-b border-[var(--color-border)] px-[var(--space-3)] py-[var(--space-1)] text-[length:var(--type-utility-xs-size)] text-[var(--color-secondary)]"
    >
      {loss === 'offline' ? <WifiSlash size={14} aria-hidden="true" /> : <CloudSlash size={14} aria-hidden="true" />}
      <span>{CONNECTION_LOSS_TEXT[loss]}</span>
    </div>
  )
}

/**
 * The user message that still has no answer and may be regenerated: the saved
 * unanswered marker, while it is still the last message and nothing runs for the
 * chat. Any new turn (Generate again, a sent message, a redirect) appends a
 * message or starts streaming, so the marker stops qualifying on its own —
 * no control is left clickable after the answer is Done.
 */
function useUnansweredQuestionId(): string | null {
  const sessionId = useSessionStore((s) => s.activeSessionId)
  return useChatStore((s) => {
    const bucket = sessionId == null ? undefined : s.sessionsById[sessionId]
    const id = bucket?.unansweredLastUserMessageId
    if (!bucket || !id || bucket.isStreaming || bucket.activeTurnId != null) return null
    return bucket.messageOrder[bucket.messageOrder.length - 1] === id ? id : null
  })
}

/**
 * I1: the chat-body twin of the sidebar's Interrupted label. A restart cut this
 * chat's turn off; the partial text above stays, nothing resumes by itself, and
 * the next message the user sends continues the same chat.
 */
/** What a chat line hook gives the screen: the line and its one button. */
export interface ChatNoticeLine {
  line: SystemLineContent
  button?: SystemLineButton
}

export const RESTART_INTERRUPTED_TEXT = 'Interrupted · The restart cut this answer off. Send a message to continue.'

/** The restart notice line, while the restart cut this chat's answer off; null otherwise. */
export function useRestartInterruptedLine(): ChatNoticeLine | null {
  useRestartNoticeDismissal()
  const interrupted = useRestartInterrupted()
  const sessionId = useSessionStore((s) => s.activeSessionId)
  const unansweredId = useUnansweredQuestionId()
  if (!interrupted || !sessionId) return null
  const line = carrierToSystemLine({ type: 'restart_interrupted', session_id: sessionId, text: RESTART_INTERRUPTED_TEXT })
  if (!line) return null
  return {
    line,
    ...(unansweredId
      ? {
          button: {
            label: 'Generate again',
            tooltip: 'Start a new answer to your last question in this saved chat. This may repeat work or tool actions.',
            onClick: () => {
              dismissRestartNotice(sessionId)
              useChatStore.getState().resendMessage(unansweredId)
            },
          },
        }
      : {}),
  }
}

/** The chat's connection line and its state, or null while there is nothing to say. */
export function useChatConnectionLine(): (ChatNoticeLine & { state: ChatConnectionState }) | null {
  const connection = useConnectionStore((state) => state)
  const active = !connection.isConnected || connection.reconnectedAt !== null
  const now = useConnectionNow(active)
  // This line only ever renders `display.chat` (reachability), never
  // `display.answer` — sessionHasActiveTurn only affects the latter, so the
  // active session's own value is a safe, sufficient input here.
  // activeTurnId lives on the per-session bucket (SessionChatState), not on
  // the flat foreground ChatStore, so it is read via sessionsById keyed by
  // the session store's own activeSessionId.
  const activeSessionId = useSessionStore((state) => state.activeSessionId)
  const sessionHasActiveTurn = useChatStore((state) =>
    activeSessionId != null && state.sessionsById[activeSessionId]?.activeTurnId != null,
  )
  // #823 catch-up redesign (§6.5) — only affects `display.answer`, never
  // `display.chat` (the only field this line renders), same as
  // sessionHasActiveTurn above; read here purely so this call site stays a
  // valid, honest ConnectionDisplayInput.
  const awaitingCatchUp = useChatStore((state) =>
    activeSessionId != null && !!state.sessionsById[activeSessionId]?.awaitingCatchUp,
  )
  const display = deriveConnectionDisplay({
    ...connection,
    hasInterruptedAnswer: connection.disconnectedAssistantMessageId !== null,
    deviceOnline: typeof navigator === 'undefined' ? true : navigator.onLine,
    sessionHasActiveTurn,
    awaitingCatchUp,
    now,
  })
  if (display.chat === 'hidden') return null
  const state = display.chat
  const line = carrierToSystemLine({ type: 'connection_line', state, text: CHAT_CONNECTION_TEXT[state] })
  if (!line) return null
  return {
    state,
    line,
    ...(state !== 'back' ? { button: { label: 'Try again', onClick: connection.reconnect } } : {}),
  }
}

/**
 * The connection line and the restart notice under the chat list, each one
 * SystemLine. Kept as its own component so the connection clock (one tick a
 * second while the server is away) re-renders only these lines, not the
 * whole chat screen. Each connection state is a new line (key), so a screen
 * reader hears every state once and the countdown never.
 */
export function ChatNoticeLines() {
  const connection = useChatConnectionLine()
  const restart = useRestartInterruptedLine()
  return (
    <>
      {connection && (
        <SystemLine
          key={connection.state}
          line={connection.line}
          provenance="live"
          button={connection.button}
          testId="connection-status-line"
        />
      )}
      {restart && (
        <SystemLine line={restart.line} provenance="live" button={restart.button} testId="restart-interrupted-notice" />
      )}
    </>
  )
}

// Review finding 13: this renders once PER assistant message row in the
// thread, so subscribing to `(state) => state` (the whole connection store)
// re-rendered EVERY row on ANY connection-store change, and starting
// useConnectionNow's 1-second timer before checking whether this row was
// even the disconnected one meant every row ran a polling timer for the
// life of the tab. Fixed by:
//   - selecting only the individual primitive fields deriveConnectionDisplay
//     needs, instead of the whole state object, so an unrelated field (e.g.
//     liteMode) flipping never re-renders a row that doesn't care about it;
//   - gating `active` on `disconnectedHere` FIRST, so useConnectionNow's
//     setInterval never starts at all for a row that isn't the disconnected
//     one, regardless of the raw isConnected/reconnectedAt values.
// (reconnectedAt itself no longer sticks forever either — see
// connection.ts::setConnected's auto-clear.)
export function AssistantMessageConnectionStatus({ messageId, agentName }: { messageId: string; agentName: string }) {
  const disconnectedHere = useConnectionStore((state) => state.disconnectedAssistantMessageId === messageId)
  const isConnected = useConnectionStore((state) => state.isConnected)
  const reconnectPhase = useConnectionStore((state) => state.reconnectPhase)
  const disconnectedAt = useConnectionStore((state) => state.disconnectedAt)
  const reconnectedAt = useConnectionStore((state) => state.reconnectedAt)
  const lastDisconnectDurationMs = useConnectionStore((state) => state.lastDisconnectDurationMs)
  const lastDisconnectWasTerminal = useConnectionStore((state) => state.lastDisconnectWasTerminal)
  // #823 catch-up redesign, Opus review round 2 item 5 (BE-DESIGN.md §6.5):
  // `disconnectedHere` alone cannot detect "unfinished" once reconnected —
  // connection.ts::setConnected(true) clears disconnectedAssistantMessageId
  // the INSTANT the socket reconnects, before catch-up (and therefore
  // awaitingCatchUp) could possibly have resolved. Gating this component's
  // very existence on that flag made the awaitingCatchUp check further down
  // unreachable dead code. §6.5's rule is fully derivable from the bucket
  // instead, with no dependency on the connection store's transient flag.
  //
  // Opus review round 3 item N1 (real-browser regression, browser-confirmed
  // at t006 of a plain, never-disconnected live turn): this used to compare
  // `msg.turnId !== bucket.activeTurnId` reactively, on every render.
  // `activeTurnId` is ONLY ever populated by a `session_state.active_turn`
  // frame, and for an ordinary live turn that frame never arrives mid-turn
  // (only the turn-less `session_state{}` at connection bind does) — so
  // `activeTurnId` stays `null` for the entire duration of a normal live
  // turn, making that comparison true from the FIRST token onward and
  // showing "couldn't be finished" under every streaming answer. Fixed by
  // reading `ChatMessage.confirmedUnfinished` — a flag the
  // `catch_up_complete` reducer sets ONCE, only when session_state's
  // active_turn is actually authoritative (see that field's own doc
  // comment) — instead of re-deriving the same judgment reactively here,
  // where a live turn and a genuinely-ended one are indistinguishable.
  const activeSessionId = useSessionStore((state) => state.activeSessionId)
  const unfinishedHere = useChatStore((state) => {
    if (activeSessionId == null) return false
    const bucket = state.sessionsById[activeSessionId]
    const msg = bucket?.messagesById?.[messageId]
    return !!msg?.confirmedUnfinished
  })
  const active = (disconnectedHere || unfinishedHere) && (!isConnected || reconnectedAt !== null || unfinishedHere)
  const now = useConnectionNow(active)
  // Review finding 14 / ADR-082: the server-confirmed signal that gates
  // 'unfinished' — see ConnectionDisplayInput.sessionHasActiveTurn's doc
  // comment. activeTurnId lives on the per-session bucket, not the flat
  // foreground ChatStore — see ChatConnectionNotice's identical read above.
  const sessionHasActiveTurn = useChatStore((state) =>
    activeSessionId != null && state.sessionsById[activeSessionId]?.activeTurnId != null,
  )
  // #823 catch-up redesign (BE-DESIGN.md §6.5) — see
  // ConnectionDisplayInput.awaitingCatchUp's doc comment.
  const awaitingCatchUp = useChatStore((state) =>
    activeSessionId != null && !!state.sessionsById[activeSessionId]?.awaitingCatchUp,
  )
  const restartInterrupted = useRestartInterrupted()
  // A restart-cut chat is announced once, as Interrupted (RestartInterruptedNotice).
  if ((!disconnectedHere && !unfinishedHere) || restartInterrupted) return null
  const display = deriveConnectionDisplay({
    isConnected,
    reconnectPhase,
    disconnectedAt,
    reconnectedAt,
    lastDisconnectDurationMs,
    lastDisconnectWasTerminal,
    hasInterruptedAnswer: true,
    deviceOnline: typeof navigator === 'undefined' ? true : navigator.onLine,
    sessionHasActiveTurn,
    awaitingCatchUp,
    now,
  })
  if (display.answer === 'hidden') return null
  const generateAgain = () => {
    const chat = useChatStore.getState()
    const lastUser = [...chat.messages].reverse().find((message) => message.role === 'user')
    // Review finding 17/14: resend BY ID (in place, with attachments) —
    // not a fresh sendMessage(content) call, which used to drop media and
    // duplicate the bubble.
    if (lastUser) chat.resendMessage(lastUser.id)
  }
  // #2059 F07: rendered after the reply, in the composer's centred column.
  return (
    <ChatColumn>
      <AssistantConnectionStatus state={display.answer} agentName={agentName} onGenerateAgain={generateAgain} />
    </ChatColumn>
  )
}

// #823 review round 9 (real-browser evidence, CI run 36081327151, scenario
// h): a turn killed before any token streamed leaves no assistant message
// at all for AssistantMessageConnectionStatus above to attach to —
// catch_up_complete's sweep (catchup-frames.ts) can only mark an EXISTING
// bubble unfinished. This sibling component renders the identical
// "couldn't be finished · Generate again" state for the exchange itself,
// keyed off the user message rather than a (nonexistent) reply, driven by
// SessionChatState.unansweredLastUserMessageId — that field's own doc
// comment covers the exact scope (boot_mismatch specifically, not
// retention_exceeded, and only when the exchange truly has no reply and no
// turn is running).
// Founder decision Q1 = A (2026-10-07): for a restart-cut question that never got
// an answer, "Generate again" stays as a manual button next to the Interrupted
// notice. It only resends when the user clicks it; nothing resumes on its own.
export function UnansweredUserMessageStatus({ messageId, agentName }: { messageId: string; agentName: string }) {
  const unansweredId = useUnansweredQuestionId()
  // A restart-cut chat is announced once, as Interrupted; the notice carries Generate again.
  const restartInterrupted = useRestartInterrupted()
  if (unansweredId !== messageId || restartInterrupted) return null
  const generateAgain = () => {
    useChatStore.getState().resendMessage(messageId)
  }
  return <AssistantConnectionStatus state="unfinished" agentName={agentName} onGenerateAgain={generateAgain} />
}
