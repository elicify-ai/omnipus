import ReactMarkdown from 'react-markdown'
import type { Components } from 'react-markdown'
import remarkGfm from 'remark-gfm'
import { User } from '@phosphor-icons/react'
import { ToolCallBadge } from './ToolCallBadge'
import { groupToolSteps, hasStepFailureResult, isGenericStepCall, stepCallSpan, useUnloadedReplyEdges, type StepRow } from './tools/ChatToolStep'
import { shouldRenderToolCall } from '@/lib/toolVisibility'
import { classifySetGoalCall } from './tools/SetGoalToolUI'
import { ModelFooter, TurnEffortNote } from './ModelFooter'
import { AgentMark } from '@/components/agents/AgentMark'
import type { ChatMessage, PositionedToolCall } from '@/store/chat'
import { useChatStore } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { showsDetailRow } from '@/lib/detail-level'
import { cn } from '@/lib/utils'
import { splitMessageParts } from '@/lib/messageParts'
import { formatErrorDetail } from '@/lib/llm-error'
import { getMessageStatusSuffix } from '@/lib/truncation'
import { OutcomeMessageContent } from './SystemMessageRows'
import { FailedReplyLine } from './SystemLine'
import { AgentReplyLabel, ParticipantMessageRow, usePairedReplyToIds, useParticipantLabelParts } from './ParticipantLabels'
import { isSendChipHiddenByReply, replyHeaderParts } from './participantLabel'
import { assistantRowCorrelationAttributes } from './assistantRowAttributes'

// ADR-051 — cap on the verbose-only "Technical details" disclosure content.
// Keeps a runaway provider error payload from blowing out the chat scroll.
// Matches the cap in ChatScreen.tsx's VirtualAssistantMessageRow (parity).
const ERROR_DETAIL_MAX_CHARS = 512

interface MessageItemProps {
  message: ChatMessage
  endingNoticeOwner?: string | null
}

// Hoisted so it isn't recreated per render — and, since a message can now
// render more than one ReactMarkdown instance (one per interleaved text
// slice — see splitMessageParts below), not recreated per slice either.
// Renderers are pure (no closure over component state), so a module-level
// constant is safe.
const markdownComponents = {
  code({ children, className }) {
    const isInline = !className
    if (isInline) {
      return (
        <code className="font-mono text-[length:var(--type-caption-size)] bg-[var(--color-surface-2)] px-[var(--space-1)] py-[var(--space-0-5)] rounded text-[var(--color-accent)]">
          {children}
        </code>
      )
    }
    return (
      <pre className="bg-[var(--color-surface-2)] rounded-md p-[var(--space-2-5)] overflow-x-auto my-[var(--space-2)]">
        <code className="font-mono text-[length:var(--type-caption-size)] text-[var(--color-secondary)] block">
          {children}
        </code>
      </pre>
    )
  },
  a({ href, children }) {
    // Block executable URL schemes to prevent XSS via markdown links.
    // javascript: runs script; data: can encode an HTML payload with
    // embedded <script>; vbscript: is legacy IE but still flagged by CodeQL
    // js/unsafe-jquery-plugin and similar rules. Whitespace prefixes are
    // stripped before the comparison because browsers tolerate them in URLs.
    const trimmed = href?.trim().toLowerCase() ?? ''
    if (
      trimmed.startsWith('javascript:') ||
      trimmed.startsWith('data:') ||
      trimmed.startsWith('vbscript:')
    ) {
      return <span>{children}</span>
    }
    return (
      <a tabIndex={0}
        href={href}
        target="_blank"
        rel="noopener noreferrer"
        className="text-[var(--color-accent)] underline underline-offset-2 hover:text-[var(--color-accent-hover)]"
      >
        {children}
      </a>
    )
  },
} satisfies Partial<Components>

/** One interleaved text slice, rendered as its own bubble — see the
 * splitMessageParts call site in MessageItem for why a message can now
 * render more than one of these. */
function MessageBubble({ text, isUser }: { text: string; isUser: boolean }) {
  return (
    <div
      className={cn(
        'rounded-xl px-[var(--space-3)] py-[var(--space-2-5)] text-[length:var(--type-body-compact-size)] leading-relaxed',
        isUser
          ? 'bg-[var(--color-surface-2)] text-[var(--color-secondary)] rounded-tr-sm'
          : 'bg-transparent text-[var(--color-secondary)] rounded-tl-sm'
      )}
    >
      {isUser ? (
        <p className="whitespace-pre-wrap break-words">{text}</p>
      ) : (
        <div className="prose-sm prose-invert max-w-none">
          <ReactMarkdown remarkPlugins={[remarkGfm]} components={markdownComponents}>
            {text}
          </ReactMarkdown>
        </div>
      )}
    </div>
  )
}

// toLocaleTimeString() never throws on a malformed/unparseable timestamp — it
// simply renders the string "Invalid Date".
function formatTimestamp(ts: string): string {
  return new Date(ts).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
}

// The user's avatar: accent-tinted circle. Agents draw their own AgentMark.
const USER_AVATAR_STYLE: React.CSSProperties = {
  backgroundColor: 'color-mix(in srgb, var(--color-accent) 20%, transparent)',
  color: 'var(--color-accent)',
}

export function MessageItem({ message, endingNoticeOwner }: MessageItemProps) {
  // The whole-store subscription is pre-existing (the component re-renders on
  // every store change regardless); messages feeds the reply-chip pairing set.
  const { toolCalls, messages, sessionsById } = useChatStore()
  // ADR-051 — read once unconditionally at the top (Rules of Hooks: this
  // component takes no other conditionally-skipped hooks below). The
  // disclosure is mounted ONLY when verbose is on AND the message carries
  // typed error fields — see the errorDisclosure block below the footer.
  const verboseChatEnabled = useChatPreferencesStore((s) => showsDetailRow(s.detailLevel, 'L9'))
  // §12.2 L3/L9 (FR-041): Technical details are collapsed at Verbose and open at Debug.
  const technicalDetailsOpen = useChatPreferencesStore((s) => s.detailLevel === 'debug')
  const normal = useChatPreferencesStore((s) => s.detailLevel === 'normal')
  const isUser = message.role === 'user'
  const isSystem = message.role === 'system'
  const normalAssistant = normal && message.role === 'assistant'
  const activeSessionId = useSessionStore((s) => s.activeSessionId)
  const sessionId = message.session_id ?? activeSessionId ?? undefined
  const bucket = sessionId ? sessionsById[sessionId] : undefined
  const unloadedEdges = useUnloadedReplyEdges(sessionId, message.id)

  // Look up agent for assistant messages that carry an agentId, plus the
  // label parts the U8 reply header resolves against. Same cached ['agents']
  // query (prefetched by AppShell) — no extra network request.
  const { agents, workspaces: labelWorkspaces, currentWorkspaceId } = useParticipantLabelParts()
  const agent = message.agentId ? agents.find((a) => a.id === message.agentId) : null
  const agentName = agent?.name ?? (message.agentId ? message.agentId : null)
  // U8/F15/F17 — the same helpers the virtualized rows use, so live and
  // history render identically for the same message id.
  const replyHeader = isUser || isSystem ? null : replyHeaderParts(message, agents, currentWorkspaceId, labelWorkspaces)
  const pairedReplyToIds = usePairedReplyToIds(messages)

  // U8/F15/F17 — a user entry carrying a server-stamped participant is a
  // LEFT-side message from another participant (F17), rendered by the same
  // row component every list path routes through.
  if (isUser && message.participant) {
    return <ParticipantMessageRow message={message} />
  }

  if (isSystem) {
    // Lasting goal endings and helper events are never Verbose-chat gated.
    if (message.goalOutcome) {
      return (
        <div className="flex justify-center px-[var(--space-3)] py-[var(--space-2)]">
          <OutcomeMessageContent message={message} />
        </div>
      )
    }
    // HelperEventRow places itself in the composer column (#2059).
    if (message.helperEvent) return <OutcomeMessageContent message={message} />
    // R5 (fix round 2): a saved system row whose record says 'error' shows
    // the failed-reply line (§11.2 row 1: sign, hidden prefix, text, action),
    // the same line an assistant error row draws — never the neutral
    // completed-line pill (which hides the failure at idle). Same rule as
    // SystemMessageRows.tsx::VirtualSystemMessageRow; every list path routes
    // through one of the two.
    if (message.status === 'error') {
      return (
        <div className="py-[var(--space-2)]">
          <FailedReplyLine message={message} />
        </div>
      )
    }
    return (
      <div className="flex justify-center py-[var(--space-2)]">
        <span className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)] bg-[var(--color-surface-2)] px-[var(--space-2-5)] py-[var(--space-1)] rounded-full">
          {message.content}
        </span>
      </div>
    )
  }

  // Interleave text and tool calls in the order they actually happened
  // (bug fix — see src/lib/messageParts.ts's doc comment): previously this
  // rendered the ENTIRE `message.content` as one bubble, then ALL tool
  // calls after it as a separate badge list, always in that order
  // regardless of when each call actually started relative to the text.
  // splitMessageParts uses each baked call's `textOffset` (stamped by the
  // store — PositionedToolCall in src/store/chat.ts) to rebuild the true
  // order; calls with no offset (legacy bakes / reconnect edge) fall back
  // to the old "after all text" placement.
  const positionedToolCalls = ((message.tool_calls ?? []) as PositionedToolCall[])
    // F17 (1): same reply-pairing filter the historical rows apply — a
    // send_message chip whose reply_to a reply bubble answers is hidden.
    .filter((tc) => !isSendChipHiddenByReply(tc.tool, tc.params, pairedReplyToIds))
  const messageParts = splitMessageParts(message.content ?? '', positionedToolCalls)
  // Live cursor for streaming: a message being actively streamed with no
  // text yet shows the "Thinking…" indicator instead of an (empty) bubble.
  // splitMessageParts never emits an empty text part, so this is checked
  // independently of `messageParts` rather than by inspecting its output.
  const showThinking = !!message.isStreaming && message.content === ''
  const statusSuffix = getMessageStatusSuffix(message, endingNoticeOwner)
  // provider-messages spec DG-4: the facts disclosure (provider/model/
  // request_id) mounts whenever at least one fact is present — computed
  // once and reused by both the disclosure's mount gate and its own render.
  const hasErrorFacts = !!message.errorFacts && Object.keys(message.errorFacts).length > 0

  return (
    <div
      data-message-id={message.id}
      {...assistantRowCorrelationAttributes(message)}
      className={cn('group flex gap-[var(--space-2-5)] px-[var(--space-3)] py-[var(--space-2-5)]', isUser ? 'flex-row-reverse' : undefined)}
    >
      {/* Avatar — O11 attribution: an assistant message shows the speaking
          agent's own mark (figure, role badge, colour), never a generic one. */}
      {isUser ? (
        <div
          className="shrink-0 w-7 h-7 rounded-full flex items-center justify-center text-[length:var(--type-utility-xs-size)]"
          style={USER_AVATAR_STYLE}
        >
          <User size={14} weight="bold" />
        </div>
      ) : (
        <AgentMark agent={agent ?? undefined} name={agentName ?? undefined} size={26} />
      )}

      {/* Content */}
      <div className={cn('flex flex-col gap-[var(--space-1)] max-w-[85%] min-w-0', isUser ? 'items-end' : undefined)}>
        {/* Agent label — founder UI feedback 2026-10-11: the small agent mark
            beside the name (or the U8 reply header), the same AgentReplyLabel
            the ChatScreen rows use — no status word, no second label style. */}
        {!isUser && (replyHeader || agentName) && (
          <AgentReplyLabel agent={agent ?? undefined} name={agentName ?? ''} header={replyHeader} />
        )}
        {/* Streaming-with-no-text-yet indicator. Independent of the
            interleaved parts below (splitMessageParts never emits an empty
            text part) — matches the old behavior where "Thinking…" could
            show above already-baked tool call badges. */}
        {showThinking && (
          <div className="rounded-xl px-[var(--space-3)] py-[var(--space-2-5)] text-[length:var(--type-body-compact-size)] leading-relaxed bg-transparent text-[var(--color-secondary)] rounded-tl-sm">
            <span className="text-[var(--color-muted)] italic flex items-center gap-[var(--space-2)]">
              <span className="inline-block w-2 h-2 rounded-full bg-[var(--color-accent)] animate-pulse" />
              Thinking...
            </span>
          </div>
        )}

        {/* Text + tool calls, INTERLEAVED via splitMessageParts (bug fix):
            this used to render the WHOLE message bubble first, then ALL
            tool-call badges after it — collapsing whatever interleaved
            order the assistant actually streamed in once the message
            finished. Each text slice now renders as its own bubble and
            each tool call as its own badge, alternating in true stream
            order — see splitMessageParts's doc comment for the exact
            offset/fallback semantics. Normal Steps also use the reply's
            saved generic calls when the matching live entry is absent. */}
        {(() => {
          const seenCalls = new Set<string>()
          const rows = messageParts.map((part, idx): StepRow | null => {
            if (part.type === 'text') {
              // §11.2 row 1: a failed reply's sentence is drawn by SystemLine below.
              if (message.status === 'error') return null
              return { key: `text-${idx}`, node: <MessageBubble key={`text-${idx}`} text={part.text} isUser={isUser} /> }
            }
            const { id } = part.call
            const key = `tool-${id}`
            const resolved = toolCalls[id]
            if (normalAssistant && seenCalls.has(id)) return null
            seenCalls.add(id)
            const owner = bucket?.toolCallOwnerMessageId?.[id]
            const live = owner === undefined || owner === message.id
              ? (bucket?.toolCalls[id] ?? (sessionId === activeSessionId ? resolved : undefined))
              : undefined
            const call = normalAssistant
              ? live ?? (isGenericStepCall(part.call.tool, part.call.params, part.call.result) ? { ...part.call, call_id: id } : undefined)
              : resolved
            if (!call) return null
            const row = { key, node: <div key={key} className="w-full"><ToolCallBadge toolCall={call} /></div> }
            if (!normalAssistant) return row
            const { tool, params, result, error, status } = call
            const failed = status === 'error' || (status !== 'running' && status !== 'cancelled' && hasStepFailureResult(result))
            if (tool === 'set_goal') {
              return classifySetGoalCall({ args: params, result, isRunning: status === 'running', isError: failed, verboseChatEnabled: false }) === 'hidden' ? null : row
            }
            if (!shouldRenderToolCall(tool, params, false, failed)) return null
            if (!isGenericStepCall(tool, params, result)) return row
            return { ...row, call: { tool, activityDescription: call.activity_description, span: stepCallSpan(call), result, error, failed, running: !!message.isStreaming && status === 'running' && !call.savedFromHistory, sessionId } }
          })
          return normalAssistant ? groupToolSteps([rows], unloadedEdges)[0] : rows.map(row => row?.node)
        })()}
        {message.status === 'error' && <FailedReplyLine message={message} />}

        {/* Footer */}
        <div className="flex items-center gap-[var(--space-2-5)] px-[var(--space-1)]">
          <span className="text-[length:var(--type-caption-size)] text-[var(--color-muted)]">
            {formatTimestamp(message.timestamp)}
          </span>
          {statusSuffix && (
            <span className="text-[length:var(--type-caption-size)] text-[var(--color-muted)] italic">{statusSuffix}</span>
          )}
          {message.role === 'assistant' && <ModelFooter model={message.model} effort={message.effort} turnReasoningTokens={message.turnReasoningTokens} />}
        </div>
        {message.role === 'assistant' && <TurnEffortNote effort={message.effort} />}

        {/* ADR-051 — verbose-only "Technical details" disclosure for typed
            LLM errors. Mounted when: the bubble is in error status, a typed
            errorCode was stamped on it (live ErrorFrame with
            payload.llm_error), verbose chat is on, AND a non-empty
            errorDetail OR non-empty errorFacts was carried (provider-messages
            spec DG-4: facts mount the disclosure even without detail; legacy
            frames and replay frames — which strip detail and facts before
            persisting — never mount this). When verbose is off the
            disclosure is ABSENT from the DOM, not merely hidden — the user
            cannot open what isn't there, and the DOM stays clean for screen
            readers. Native <details> keeps this zero-dependency and
            keyboard-accessible out of the box. */}
        {message.status === 'error'
          && message.errorCode
          && verboseChatEnabled
          && ((message.errorDetail && message.errorDetail.trim().length > 0) || hasErrorFacts) && (
          <details open={technicalDetailsOpen} className="px-[var(--space-1)] mt-[var(--space-1)] group/error-detail" data-testid="error-detail-disclosure">
            <summary
              tabIndex={0}
              className={cn(
                'text-[length:var(--type-caption-size)] text-[var(--color-muted)] cursor-pointer select-none',
                'inline-flex items-center gap-[var(--space-1)] hover:text-[var(--color-secondary)] transition-colors',
              )}
            >
              Technical details
            </summary>
            {hasErrorFacts && (
              <div
                data-testid="error-facts"
                className="mt-[var(--space-1)] px-[var(--space-2)] font-mono text-[length:var(--type-caption-size)] text-[var(--color-muted)] flex flex-col gap-[var(--space-0-5)]"
              >
                {(
                  [
                    ['Provider', message.errorFacts?.provider],
                    ['Model', message.errorFacts?.model],
                    ['Request id', message.errorFacts?.request_id],
                  ] as ReadonlyArray<readonly [label: string, value: string | undefined]>
                )
                  .filter((entry): entry is readonly [string, string] => typeof entry[1] === 'string' && entry[1].length > 0)
                  .map(([label, value]) => (
                    <div key={label}>{label}: {value}</div>
                  ))}
              </div>
            )}
            <pre
              className={cn(
                'mt-[var(--space-1)] px-[var(--space-2)] py-[var(--space-1)] rounded-md',
                'bg-[var(--color-surface-2)] text-[var(--color-secondary)]',
                'font-mono text-[length:var(--type-caption-size)] leading-relaxed whitespace-pre-wrap break-all',
                'max-h-40 overflow-y-auto',
              )}
            >
              {message.errorDetail
                ? formatErrorDetail(message.errorDetail).slice(0, ERROR_DETAIL_MAX_CHARS)
                : null}
            </pre>
          </details>
        )}
      </div>
    </div>
  )
}
