import { makeAssistantToolUI } from '@/lib/assistant-tool-status'
import { getToolBadgeStatusConfig, isCancelledStatus } from '@/lib/toolStatusConfig'
import { isFileExistsRefusal } from './toolResultSentinels'
import { useChatStore } from '@/store/chat'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { showsDetailRow } from '@/lib/detail-level'
import { shouldRenderToolCall } from '@/lib/toolVisibility'
import { cn } from '@/lib/utils'
import { parseChatLink, type ChatLinkTarget } from '@/lib/chatLinks'
import { ChatLibraryLink } from '../ChatLibraryLink'

interface WriteFileArgs {
  path?: string
  content?: string
}

interface EditFileArgs {
  path?: string
  old_string?: string
  new_string?: string
  replace_all?: boolean
}

interface AppendFileArgs {
  path?: string
  content?: string
}

function basename(p: string): string {
  return p.split(/[/\\]/).pop() ?? p
}

// A failed file op used to render as `write_file · a.svg · 1.2 KB · Failed`
// with no reason at all, which is the same row whether the file already
// existed, the disk was full, or the path was denied. ADR-059 W5 A4-3 fixes
// the human-facing half of that.
//
// Two shapes arrive here. A structured refusal (write_file's FileExistsRefusal)
// is an object carrying a prose `reason`; every other failure arrives as the
// error text itself. Both are rendered the same way — the point is that the
// row stops being silent, not that the user learns which shape it was.
// A reloaded call carries the persisted `{ text: "…" }` envelope instead of
// the string, so its text is read too (FileOpReplayBlock).
function failureReason(result: unknown): string | undefined {
  if (typeof result === 'string') {
    const trimmed = result.trim()
    return trimmed === '' ? undefined : trimmed
  }
  if (result !== null && typeof result === 'object') {
    const reason = (result as Record<string, unknown>)['reason']
    if (typeof reason === 'string' && reason.trim() !== '') return reason.trim()
    const text = (result as Record<string, unknown>)['text']
    if (typeof text === 'string' && text.trim() !== '') return text.trim()
  }
  return undefined
}

function byteCount(s?: string): string {
  if (!s) return '0 B'
  const bytes = new TextEncoder().encode(s).length
  if (bytes < 1024) return `${bytes} B`
  return `${(bytes / 1024).toFixed(1)} KB`
}

// Flat text-line design (ticket "Tool components in chat", P2): no card
// frame — matches GenericToolCall.tsx/toolStatusConfig.tsx. This row is not
// expandable (write/edit/append have no detail panel), so it's a single flat
// line: status dot/spinner, op label, path, optional byte-count detail, and
// a status label. The decorative per-op icon (FloppyDisk/PencilSimple/Plus)
// is gone — the status dot is the only leading indicator, same as the other
// rows. Status text (Running.../Done/Failed/Cancelled) is rendered via
// getToolBadgeStatusConfig like BashOutput does — a dot color alone is not
// enough to distinguish a failed write from a successful one for
// colorblind users or screen readers (WCAG 1.4.1).
function FileOpBlock({
  label,
  path,
  detail,
  reason,
  isRunning,
  isError,
  isCancelled,
  isRefusal,
  libraryTarget,
}: {
  label: string
  path: string
  detail?: string
  reason?: string
  isRunning: boolean
  isError?: boolean
  isCancelled?: boolean
  isRefusal?: boolean
  /** Where the written file lives in the Library — set only for a finished, successful write (follow-up 2). */
  libraryTarget?: ChatLinkTarget | null
}) {
  // A precondition refusal gets its own label, matching GenericToolCall (the
  // REPLAY renderer for this same tool). Without this the identical event read
  // "Failed" during the turn and "File already exists" after a reload — a
  // live/replay divergence introduced by the very commit that fixed the last
  // one. The distinction is also the point of W5: the file being already there
  // is frequently the correct outcome, not a failure.
  const isRefusalDisplay = isRefusal && !isRunning
  const statusConfig = isRefusalDisplay
    ? {
        indicator: <span className="inline-block size-[8px] shrink-0 rounded-full bg-[var(--color-warning)]" />,
        label: 'File already exists',
      }
    : getToolBadgeStatusConfig(
        isRunning ? 'running' : isCancelled ? 'cancelled' : isError ? 'error' : 'success',
        { size: 12, cancelledVariant: 'muted' }
      )
  // Split out of `statusConfig` so the scanner-provable value is a plain
  // literal-vs-undefined ternary: `getToolBadgeStatusConfig` never assigns
  // `textClass` in any branch (see codemod-dead-textclass-read.mjs's P1
  // proof of that same fact), so folding it into `statusConfig.textClass`
  // made the design-system scanners unable to prove the read — they cannot
  // see across the shared factory's switch without also being able to
  // prove EVERY one of its returns carries a null prototype, which this
  // file has no business asserting about a function four other components
  // also call. Computing it locally sidesteps that: `textClass` is either
  // the literal warning class or `undefined`, never anything else.
  const textClass = isRefusalDisplay ? 'text-[var(--color-warning)]' : undefined
  // Shown on failure or cancellation, and deliberately NOT truncated the way
  // the path is — a reason clipped to fit is a reason you have to go looking
  // for elsewhere, which is the state this replaces. A successful write has
  // nothing to explain.
  const showReason = (isError || isCancelled || isRefusal) && !isRunning && reason
  // The reason wraps onto its own line via flex-wrap + basis-full rather than
  // living inside a nested row container. That keeps the status indicator as
  // this element's FIRST CHILD, which FileTools.edge.test.tsx asserts
  // positionally — a wrapper div would have broken four existing tests for a
  // purely cosmetic reason.
  return (
    <div className="mt-[var(--space-2)] flex flex-wrap items-center gap-[var(--space-2)] py-[var(--space-1)] text-[length:var(--type-utility-xs-size)] font-mono">
      {statusConfig.indicator}
      <span className="text-[var(--color-muted)] shrink-0">{label}</span>
      <span className="font-mono text-[var(--color-secondary)] truncate flex-1 min-w-0">
        {libraryTarget
          ? <ChatLibraryLink target={libraryTarget}>{basename(path)}</ChatLibraryLink>
          : basename(path)}
      </span>
      {detail && !isRunning && (
        <span className="text-[var(--color-muted)] shrink-0">{detail}</span>
      )}
      <span className={cn('text-[var(--color-muted)] shrink-0', textClass)}>
        {statusConfig.label}
      </span>
      {showReason && (
        <span className={cn('basis-full pl-[var(--space-3)] break-words', textClass)}>{reason}</span>
      )}
    </div>
  )
}

// FileOpRow is a real component, not an inline render callback, because it
// needs a hook: AssistantUI's part status cannot report a failed tool call
// ONCE THAT CALL HAS A RESULT — which every finished call does.
//
// toMessagePartStatus (@assistant-ui/core, runtime/api/message-runtime.js)
// short-circuits a tool-call part to {type:'complete'} the moment the part has
// a truthy `result`. Setting the part's own `isError` would not help either —
// toMessagePartStatus never reads it. A refused write has a result, so its
// part status is
// 'complete' and `status.type === 'incomplete'` is false. Gating on that alone
// rendered a FAILED write with the success dot and a "Done" label, and the
// reason line never mounted at all.
//
// The store is the only place the outcome actually lives: ToolCall.status and
// ToolCall.error, set from the tool_call_result frame. GenericToolCall already
// works this way (`status.type === 'incomplete' || !!error`, with `error`
// threaded in from the store by ChatScreen's FallbackToolUI) — this brings the
// registered file-op UIs onto the same footing rather than inventing a
// second mechanism.
function FileOpRow({
  label,
  toolCallId,
  path,
  detail,
  result,
  status,
  params,
}: {
  label: string
  toolCallId: string
  path: string
  detail?: string
  result: unknown
  status: { type: string }
  /**
   * The tool call's raw args, threaded through only for the visibility gate
   * (issue #494) — `label` doubles as the registered tool name for every
   * caller of this row (write_file/file.write via makeWriteFileUI, plus the
   * hardcoded edit_file/append_file registrations below), so no separate
   * toolName prop is needed.
   */
  params: Record<string, unknown> | undefined
}) {
  const storeCall = useChatStore((s) => s.toolCalls[toolCallId])
  // The gateway parses the structured refusal into the frame's `result`, so
  // the object is what lands in the store — the same shape GenericToolCall
  // matches on for replay.
  const isRefusal = isFileExistsRefusal(storeCall?.result) || isFileExistsRefusal(result)
  const isRunning = status.type === 'running' || storeCall?.status === 'running'
  const isCancelled = isCancelledStatus(status) || storeCall?.status === 'cancelled'
  // Issue #617: the `status.type === 'incomplete'` disjunct is dropped — it
  // can never be true for a finished tool call carrying a result (see this
  // file's FileOpRow doc comment above), so it never contributed a real
  // signal here; `storeCall?.status === 'error'` was always doing the actual
  // work. The store hook stays (rather than switching to the render-prop
  // `isError` field omnipus-runtime.ts now also sets): FileOpRow still needs
  // the hook for `reason` (storeCall?.error), which has no equivalent on
  // that boolean, so there is no simplification to gain by reading both.
  const isError = !isCancelled && storeCall?.status === 'error'
  // Follow-up 2: a successful write's file name becomes the same Library link
  // a chat reply would render (same opener, same leave gate, chat-only rules).
  const succeeded = !isRunning && !isError && !isCancelled && !isRefusal
  const libraryTarget = succeeded ? writtenFileLibraryTarget(storeCall?.result ?? result) : null

  // Client-side render gate (issue #494): mirrors BashOutput.tsx's gate —
  // hides this row when shouldRenderToolCall says so, unless verbose chat is
  // on. Must sit after every hook above (including useChatStore) and before
  // the JSX return (Rules of Hooks).
  const verboseChatEnabled = useChatPreferencesStore((s) => showsDetailRow(s.detailLevel, 'L6.result'))
  if (!shouldRenderToolCall(label, params, verboseChatEnabled, isError)) {
    return null
  }

  return (
    <FileOpBlock
      label={label}
      path={path}
      detail={detail}
      // The store's own error string is preferred: for a plain failure the
      // gateway puts the reason there and leaves `result` as the raw text,
      // and on replay `result` can be absent entirely.
      reason={failureReason(storeCall?.error) ?? failureReason(storeCall?.result ?? result)}
      isRunning={isRunning}
      isError={isError}
      isCancelled={isCancelled}
      isRefusal={isRefusal}
      libraryTarget={libraryTarget}
    />
  )
}

const LINK_LINE_RE = /^link: (omnipus:\/\/file\/\S+)$/m

/**
 * The Library location of a written file, or null. The ONLY source is the
 * tool result's `link:` line: the server adds it on web chat for a Library
 * file only (FR-011), so a write without one is not a Library file (US-4
 * AS-4, R4). The written path itself is never guessed into a Library address
 * — the turn's working directory is not a Library root (BS-4.4).
 */
function writtenFileLibraryTarget(result: unknown): ChatLinkTarget | null {
  const text = resultText(result)
  if (text === null) return null
  const line = LINK_LINE_RE.exec(text)
  return line ? parseChatLink(line[1], null) : null
}

/**
 * The tool result's text: a string live, and on reload the persisted
 * `{ text: "…" }` envelope the gateway replays (pkg/gateway/replay.go
 * buildResultFrame returns the stored Result map unchanged).
 */
function resultText(result: unknown): string | null {
  if (typeof result === 'string') return result
  if (result !== null && typeof result === 'object') {
    const text = (result as Record<string, unknown>)['text']
    if (typeof text === 'string') return text
  }
  return null
}

/** The file-operation tools that render as a FileOpBlock row, live and on replay. */
export function isFileOpToolName(tool: string): boolean {
  return tool === 'write_file' || tool === 'file.write' || tool === 'edit_file' || tool === 'append_file'
}

/**
 * The completed/replayed form of FileOpRow (code-reviewer C2): a finished
 * reply, and a reloaded one whose live tool-call store is empty, render
 * through renderHistoricalToolCall rather than AssistantUI, so this builds
 * the same FileOpBlock from the persisted call — same status, refusal and
 * failure-reason rules, same visibility gate, and the same server-only
 * `link:` line as the Library address.
 */
export function FileOpReplayBlock({
  toolName,
  params,
  result,
  status,
  error,
  verboseChatEnabled,
}: {
  toolName: string
  params: Record<string, unknown> | undefined
  result: unknown
  status: 'running' | 'success' | 'error' | 'cancelled'
  error?: string
  verboseChatEnabled: boolean
}) {
  const isRunning = status === 'running'
  const isCancelled = status === 'cancelled'
  const isError = !isCancelled && status === 'error'
  const isRefusal = isFileExistsRefusal(result)
  if (!shouldRenderToolCall(toolName, params, verboseChatEnabled, isError)) return null
  const path = typeof params?.path === 'string' ? params.path : '(unknown)'
  const content = typeof params?.content === 'string' ? params.content : undefined
  const succeeded = !isRunning && !isError && !isCancelled && !isRefusal
  return (
    <FileOpBlock
      label={toolName}
      path={path}
      detail={toolName === 'edit_file' ? undefined : byteCount(content)}
      reason={failureReason(error) ?? failureReason(result)}
      isRunning={isRunning}
      isError={isError}
      isCancelled={isCancelled}
      isRefusal={isRefusal}
      libraryTarget={succeeded ? writtenFileLibraryTarget(result) : null}
    />
  )
}

function makeWriteFileUI(toolName: string) {
  return makeAssistantToolUI<WriteFileArgs, unknown>({
    toolName,
    render: ({ toolCallId, args, result, status }) => (
      <FileOpRow
        label={toolName}
        toolCallId={toolCallId}
        path={args?.path ?? '(unknown)'}
        detail={byteCount(args?.content)}
        result={result}
        status={status}
        params={args as Record<string, unknown> | undefined}
      />
    ),
  })
}

export const FileWriteConfirmUI = makeWriteFileUI('write_file')

// BRD C.6.1.4 tool name (dot-notation). Backend uses Omnipus convention (write_file); both registered.
export const FileWriteAliasDotUI = makeWriteFileUI('file.write')

export const EditFileConfirmUI = makeAssistantToolUI<EditFileArgs, unknown>({
  toolName: 'edit_file',
  render: ({ toolCallId, args, result, status }) => (
    <FileOpRow
      label="edit_file"
      toolCallId={toolCallId}
      path={args?.path ?? '(unknown)'}
      result={result}
      status={status}
      params={args as Record<string, unknown> | undefined}
    />
  ),
})

export const AppendFileConfirmUI = makeAssistantToolUI<AppendFileArgs, unknown>({
  toolName: 'append_file',
  render: ({ toolCallId, args, result, status }) => (
    <FileOpRow
      label="append_file"
      toolCallId={toolCallId}
      path={args?.path ?? '(unknown)'}
      detail={byteCount(args?.content)}
      result={result}
      status={status}
      params={args as Record<string, unknown> | undefined}
    />
  ),
})
