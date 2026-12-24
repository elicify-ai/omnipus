import { useState } from 'react'
import { makeAssistantToolUI } from '@/lib/assistant-tool-status'
import { Folder, File, CaretDown, CaretUp } from '@phosphor-icons/react'
import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { showsDetailRow } from '@/lib/detail-level'
import { useSessionStore } from '@/store/session'
import { shouldRenderToolCall } from '@/lib/toolVisibility'
import { getToolBadgeStatusConfig, isCancelledStatus } from '@/lib/toolStatusConfig'
import {
  ToolResultSentinelBody,
  isSentinelResolution,
  resolveToolResult,
} from './toolResultDisplay'

interface ListDirArgs {
  path?: string
}

interface TreeEntry {
  name: string
  isDir: boolean
  indent: number
}

/**
 * Parses a text directory listing (ls-style or tree-style) into structured entries.
 * Handles leading whitespace/tree chars (│, ├, └, ─) to infer indent depth.
 * Directories are identified by a trailing "/" or "\".
 * Capped at 200 entries to prevent runaway rendering on huge directories.
 */
function parseTree(text: string): TreeEntry[] {
  const lines = text.split('\n').filter((l) => l.trim() !== '')
  const entries: TreeEntry[] = []

  for (const line of lines) {
    // Count leading whitespace / tree chars
    const stripped = line.replace(/^[\s│├└─]+/, '')
    const indent = Math.floor((line.length - stripped.length) / 2)
    const name = stripped.trim()
    if (!name) continue

    // Dirs: end with / or common dir indicators
    const isDir = name.endsWith('/') || name.endsWith('\\')
    entries.push({ name: isDir ? name.slice(0, -1) : name, isDir, indent })
  }

  return entries.slice(0, 200) // cap at 200 entries
}

export function FileTreeBlock({
  toolName,
  args,
  result,
  isRunning,
  isError,
  isCancelled,
  error,
  sessionId,
}: {
  toolName: string
  args: ListDirArgs
  result: unknown
  isRunning: boolean
  isError?: boolean
  isCancelled?: boolean
  /** Failed call's reason (frame.error via replay.go::applyPersistedFailureReason). Rendered in the expanded panel when there is no listing. */
  error?: string
  /** Session this call belongs to — required to fetch a ToolResultRef sentinel's full body session-scoped. The live path falls back to the active session. */
  sessionId?: string
}) {
  const [expanded, setExpanded] = useState(false)
  // ctui-gate fix 1: live path has no sessionId prop — fall back to the
  // active session (same fallback BashOutputBlock uses).
  const activeSessionId = useSessionStore((s) => s.activeSessionId)

  // Client-side render gate (issue #494): mirrors BashOutput.tsx's gate —
  // hides this row when shouldRenderToolCall says so, unless verbose chat is
  // on. Must sit after every hook above and before the JSX return.
  const verboseChatEnabled = useChatPreferencesStore((s) => showsDetailRow(s.detailLevel, 'L6.result'))
  if (
    !shouldRenderToolCall(toolName, args as unknown as Record<string, unknown>, verboseChatEnabled, !!isError)
  ) {
    return null
  }

  const path = args.path ?? '.'
  // ctui-gate fix 1: resolve through the shared module — a `{ text }`
  // envelope, an offload/truncation/marshal-error sentinel, or a structured
  // failure renders its dedicated display instead of `String(result)`'s
  // "[object Object]". Entries derive ONLY from a plain-string listing
  // (honest 0 for any other shape) — never from a stringified object.
  const resolved = resolveToolResult(result, error)
  const content = resolved.kind === 'text' ? resolved.text : ''
  const entries = content ? parseTree(content) : []

  // Always resolves to a real config — a completed listing with zero entries
  // (no error, no cancellation) is still a real "0 entries" success, not a
  // silently blank indicator (the old `content ? successDot : null` dropped
  // the indicator entirely for that case).
  const statusConfig = getToolBadgeStatusConfig(
    isRunning ? 'running' : isCancelled ? 'cancelled' : isError ? 'error' : 'success',
    { size: 12, cancelledVariant: 'muted' }
  )
  // On a real success, always show the entry count — including "0 entries"
  // for an empty directory (previously silent: no text shown at all when
  // content was falsy). Running/error/cancelled show the shared status label
  // instead, matching BashOutput/WebFetchPreview.
  const countOrStatusLabel =
    isRunning || isError || isCancelled ? statusConfig.label : `${entries.length} entries`

  return (
    // Flat text-line design (ticket "Tool components in chat", P2): no card
    // frame — see GenericToolCall.tsx/toolStatusConfig.tsx for the reference
    // language. The header's Folder/FolderOpen toggle icon is gone (leading
    // slot is the status dot/spinner only, like the other rows); each tree
    // entry below keeps its own Folder/File icon and indentation — that's
    // the file tree's identity, preserved per the flat-redesign spec.
    <div className="mt-[var(--space-2)] text-[length:var(--type-utility-xs-size)] font-mono">
      {/* Header */}
      <Button variant="ghost" tabIndex={0}
        data-testid="file-tree-toggle"
        onClick={() => !isRunning && setExpanded((e) => !e)}
        className={cn(
          // rounded-none: Button's base variant adds rounded-md, but this
          // header is a flat text-line row (no card frame) — see the
          // module doc comment above. tailwind-merge (cn) drops the base
          // rounded-md in favor of this, since className is merged last.
          'h-auto flex w-full items-center justify-start whitespace-normal px-0 gap-[var(--space-2)] py-[var(--space-1)] transition-colors text-left rounded-none',
          !isRunning ? 'hover:bg-[var(--color-surface-2)]/60 cursor-pointer' : undefined,
          isRunning && 'cursor-default'
        )}
        aria-expanded={!isRunning ? expanded : undefined}
        disabled={isRunning}
      >
        {statusConfig.indicator}
        <span className="font-mono text-[var(--color-secondary)] truncate flex-1 min-w-0">{path}</span>
        <span className="flex items-center gap-[var(--space-1)] text-[var(--color-muted)] shrink-0">
          <span className={cn()}>{countOrStatusLabel}</span>
          {!isRunning && (
            <span className="ml-[var(--space-1)]">{expanded ? <CaretUp size={12} /> : <CaretDown size={12} />}</span>
          )}
        </span>
      </Button>

      {/* Tree panel — left-accent block, no bordered card. Entries keep their
          Folder/File icons and paddingLeft-based indentation unchanged. */}
      {expanded && !isRunning && (
        <div
          data-testid="file-tree-panel"
          className="ml-[var(--space-1)] border-l-2 border-[var(--color-border)] max-h-64 overflow-auto py-[var(--space-1)] pl-[var(--space-2-5)] space-y-[var(--space-0-5)]"
        >
          {isSentinelResolution(resolved) ? (
            <ToolResultSentinelBody
              resolved={resolved}
              sessionId={sessionId ?? activeSessionId ?? ''}
            />
          ) : entries.length > 0 ? (
            entries.map((entry, i) => (
              <div
                key={i}
                className="flex items-center gap-[var(--space-1)] font-mono text-[length:var(--type-caption-size)] text-[var(--color-secondary)]"
                style={{ paddingLeft: `calc(var(--space-2-5) * ${entry.indent})` }}
              >
                {entry.isDir
                  ? <Folder size={11} weight="duotone" className="text-[var(--color-accent)] shrink-0" />
                  : <File size={11} className="text-[var(--color-muted)] shrink-0" />
                }
                <span>{entry.name}</span>
              </div>
            ))
          ) : (
            <pre className="text-[length:var(--type-caption-size)] text-[var(--color-secondary)] whitespace-pre-wrap break-all">
              {content || (error ? (
                <span className="italic text-[var(--color-error)] break-words">{error}</span>
              ) : null)}
            </pre>
          )}
        </div>
      )}
    </div>
  )
}

// Issue #617: isError comes from the tool-call part's own `isError` field
// (set in omnipus-runtime.ts from the store's resolved ToolCall.status), not
// from `status.type === 'incomplete'` — that can never be true for a
// finished call carrying a result.
function makeFileTreeUI(toolName: string) {
  return makeAssistantToolUI<ListDirArgs, unknown>({
    toolName,
    render: ({ args, result, status, isError }) => (
      <FileTreeBlock
        toolName={toolName}
        args={args ?? {}}
        result={result}
        isRunning={status.type === 'running'}
        isError={isError}
        isCancelled={isCancelledStatus(status)}
      />
    ),
  })
}

// Canonical backend name (pkg/tools/filesystem.go::ListDirTool.Name) — issue
// #898: claimed as registered in OmnipusRuntimeProvider.tsx's comment but
// never actually registered, so live AND replayed `list_directory` calls fell
// through to the generic badge.
export const FileTreeDirectoryUI = makeFileTreeUI('list_directory')

// Legacy alias kept for backward compat with old session transcripts only
// (historical JSONL is never migrated). Do NOT use this name for new calls.
export const FileTreeViewUI = makeFileTreeUI('list_dir')

// BRD C.6.1.4 tool name (dot-notation) — another old-transcript alias.
export const FileListAliasDotUI = makeFileTreeUI('file.list')
