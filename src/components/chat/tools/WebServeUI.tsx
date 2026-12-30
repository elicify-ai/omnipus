/**
 * WebServeUI — AssistantUI tool component for the `web_serve` tool.
 *
 * Handles both static-serve and dev-server modes based on the `kind` field
 * in the tool result. Also used as the canonical implementation backing the
 * back-compat replay aliases ServeWorkspaceUI (serve_workspace) and
 * RunInWorkspaceUI (run_in_workspace) — those components are kept only so
 * old transcripts replay correctly; all new sessions use WebServeUI directly.
 *
 * Spec: FR-008 / FR-008a / FR-010 / FR-011 / FR-012 / FR-013 / FR-014 / FR-015 / FR-019.
 * Also: docs/internal/specs/preview-on-main-listener-spec.md FR-016/FR-017 (US-9) —
 * `/preview/` now shares the SPA's own gateway listener (ADR-044), so BOTH
 * modes render as a clickable link via IframePreview — never an embedded
 * same-origin iframe.
 *
 * kind="static": Globe icon + path label, preview link renders immediately (no warmup).
 * kind="dev":    Terminal icon + command + port label, warmup state machine, then
 *                a preview link (same-origin HEAD-poll warmup, no iframe).
 *                Default grace period is 60 s (tools.run_in_workspace
 *                .warmup_timeout_seconds in config.json). The config key retains
 *                the pre-unification name for back-compat with deployed configs.
 *
 * The toolName passed to makeWebServeUI selects which tool name the component
 * registers under, allowing the same component factory to cover:
 *   serve_web        (canonical — pkg/tools/web_serve.go::ToolNameWebServe)
 *   web_serve        (legacy form, old transcripts only)
 *   serve_workspace  (back-compat replay alias)
 *   run_in_workspace (back-compat replay alias)
 */

import { makeAssistantToolUI, resolvedToolPartError } from '@/lib/assistant-tool-status'
import { Globe, Terminal } from '@phosphor-icons/react'
import { type ServeWorkspaceResult as ServeWorkspaceIframeResult, type RunInWorkspaceResult as RunInWorkspaceIframeResult } from '@/lib/api'
import { hasPreviewShape } from '@/lib/preview-url'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { showsDetailRow } from '@/lib/detail-level'
import { shouldRenderToolCall } from '@/lib/toolVisibility'
import { isCancelledStatus } from '@/lib/toolStatusConfig'
import { IframePreview } from '../IframePreview'
import { PreviewToolHeader } from './PreviewToolHeader'

// ── Result types ──────────────────────────────────────────────────────────────

/**
 * The result shape emitted by the `web_serve` tool.
 *
 * `kind` discriminates between the two modes. Back-compat: when replaying a
 * legacy `serve_workspace` or `run_in_workspace` transcript, `kind` may be
 * absent; we infer mode from the presence of `command` / `port` fields.
 */
export interface WebServeResult {
  /** Discriminator for the two modes. */
  kind?: 'static' | 'dev'
  /**
   * The preview URL. Since ADR-044 (preview-on-main-listener), the backend
   * builds this from the canonical gateway origin — e.g.
   * "https://pod.example.com/preview/<agent>/<token>/" or
   * "http://localhost:<gateway.port>/preview/<agent>/<token>/" — the SAME
   * origin the SPA itself is served from. Legacy/replay transcripts may
   * still carry a relative path here (e.g. "/preview/<agent>/<token>/");
   * IframePreview's URL resolution (resolvePreviewHref) handles both shapes.
   */
  url: string
  /** ISO-8601 token expiry timestamp. */
  expires_at: string
  /** Dev-mode: the command that was executed (e.g. "vite dev"). */
  command?: string
  /** Dev-mode: the local port the dev server is listening on. */
  port?: number
  /** Static-mode: the workspace path that was served. */
  path?: string
  /**
   * ADR-094 FR-023: the per-preview `*.localhost` URL (Mode 1) the gateway
   * minted for this preview, when the serving mode produced one. Forwarded
   * to IframePreview, which validates + engine-gates it before rendering.
   * Absent on pre-ADR-094 transcripts and Mode-2-only serving.
   */
  isolated_url?: string
}

interface WebServeArgs {
  path?: string
  command?: string
  port?: number
  duration_seconds?: number
}

/**
 * Infer effective kind from result, falling back to presence of command/port
 * for legacy transcript replay where `kind` was not emitted.
 */
function inferKind(result: WebServeResult): 'static' | 'dev' {
  if (result.kind === 'static' || result.kind === 'dev') return result.kind
  // Legacy back-compat: run_in_workspace results have command + port
  if (typeof result.command === 'string' && typeof result.port === 'number') return 'dev'
  return 'static'
}

/**
 * serve_web returns its payload as a JSON string, so a WebServeBlock receives
 * one of two transport shapes, never the flat object:
 *   - live path: the raw JSON STRING (the `tool_call_result` frame carries the
 *     tool's model-visible text verbatim, pkg/gateway/websocket_forward_hub.go
 *     ::hubToolExecEnd);
 *   - reload path: the ENVELOPE `{ text: "<json>" }` the agent loop records
 *     for every string-returning tool
 *     (pkg/agent/tool_result_transcript.go::projectRecordedResult).
 * Same approach as SetGoalToolUI.tsx::unwrapSetGoalResultEnvelope. A string
 * is decoded only when it parses to an object; an envelope is unwrapped only
 * when `text` is its sole key and parses to an object. Anything else is
 * returned unchanged for the guard below to judge (and so still renders the
 * malformed block).
 */
function decodeObjectJSON(text: string): Record<string, unknown> | null {
  try {
    const parsed: unknown = JSON.parse(text)
    return parsed && typeof parsed === 'object' && !Array.isArray(parsed)
      ? (parsed as Record<string, unknown>)
      : null
  } catch {
    return null
  }
}

function unwrapServeWebResult(value: unknown): unknown {
  if (typeof value === 'string') return decodeObjectJSON(value) ?? value
  if (!value || typeof value !== 'object' || Array.isArray(value)) return value
  const text = (value as Record<string, unknown>).text
  if (Object.keys(value).length !== 1 || typeof text !== 'string') return value
  return decodeObjectJSON(text) ?? value
}

function isWebServeResult(value: unknown): value is WebServeResult {
  if (!value || typeof value !== 'object') return false
  const v = value as Record<string, unknown>
  // New web_serve shape: has url + expires_at
  if (typeof v.url === 'string' && typeof v.expires_at === 'string') return true
  // Legacy serve_workspace / run_in_workspace shape: hasPreviewShape checks path + url
  return (
    hasPreviewShape(value) &&
    typeof (value as Record<string, unknown>).expires_at === 'string'
  )
}

/** Prefer the same person-facing text in live and saved results. Older
 * cards keep their original wording, minus the leading tool/registry names.
 */
function startProblemText(error: string | undefined, result: unknown): string | undefined {
  const fields = result !== null && typeof result === 'object' ? result as Record<string, unknown> : undefined
  const display = fields?.display_text
  if (typeof display === 'string' && display.trim() !== '') return display
  for (const candidate of [error, result, fields?.text]) {
    if (typeof candidate !== 'string') continue
    const text = candidate.replace(/^\s*(?:(?:web_serve|dev_servers):\s*)+/, '')
    if (text.trim() !== '') return text
  }
  return undefined
}

// ── Block component ───────────────────────────────────────────────────────────

// ── Malformed result block (B1.3e) ────────────────────────────────────────────

/**
 * Rendered when `isWebServeResult` rejects the tool result. Shows the raw JSON
 * in a collapsible details element so power users can debug without crashing the
 * rest of the chat. Does NOT throw — the ErrorBoundary wrapping ChatScreen is
 * not invoked.
 */
function MalformedResultBlock({ raw }: { raw: unknown }) {
  let rawJson: string
  try {
    rawJson = JSON.stringify(raw, null, 2)
  } catch {
    rawJson = String(raw)
  }
  return (
    // Flat text-line design (ticket "Tool components in chat", P2): the old
    // rounded/bordered/backgrounded error card is a border-l-2 left accent
    // instead — matches GenericToolCall.tsx's marshal-error/delegation-denied
    // banners. This is the only frame WebServeUI itself owns; PreviewToolHeader
    // (used above by WebServeBlock) was restyled separately (commit 48325168).
    <div data-testid="webserve-malformed-block" className="mt-[var(--space-2)] border-l-2 border-[var(--color-error)]/40 pl-[var(--space-2)] py-[var(--space-1)] text-[length:var(--type-utility-xs-size)] space-y-[var(--space-1)]">
      <p className="text-[var(--color-error)]">
        web_serve tool returned a malformed result — cannot render preview.
      </p>
      <details className="mt-[var(--space-1)]">
        <summary tabIndex={0} className="cursor-pointer text-[var(--color-muted)] hover:text-[var(--color-secondary)] transition-colors">
          Show raw result
        </summary>
        <pre className="mt-[var(--space-1)] text-[var(--color-muted)] font-mono text-[length:var(--type-caption-size)] overflow-auto max-h-40 whitespace-pre-wrap break-all">
          {rawJson}
        </pre>
      </details>
    </div>
  )
}

export function WebServeBlock({
  args,
  result: rawResult,
  error,
  isRunning,
  isError,
  isCancelled,
  toolName,
}: {
  args: WebServeArgs
  result: unknown
  /**
   * The saved call's own error text, when the store has one (a reloaded
   * failed or stopped start can have no result at all). The live path has
   * no separate field: there the text is the result itself.
   */
  error?: string
  isRunning: boolean
  /**
   * Issue #617: the tool call's real error outcome. Previously
   * PreviewToolHeader was handed `hasResult={typedResult !== null}` as a
   * stand-in for "did it fail" — an accidental proxy for a genuinely
   * different question ("did the result parse against the WebServeResult
   * schema"). A malformed-but-successful payload showed "Failed"; a real
   * failure that happened to return a well-formed payload showed "Done".
   * `isError` now carries the actual outcome from the tool-call part /
   * store ToolCall.status, independent of whether `result` parses.
   *
   * F5: required (nullable), not optional. An omitted optional prop is
   * `undefined` → falsy → renders success, silently reopening the exact bug
   * this field exists to fix. Making it `boolean | undefined` (required)
   * forces every call site to pass it explicitly.
   */
  isError: boolean | undefined
  /**
   * F2: the tool call's real cancellation outcome — WebServeBlock has no
   * `status` object to derive this from the way BrowserToolReplayBlock/
   * GenericToolCall do (both consult `isCancelledStatus(status)`), so it is
   * threaded explicitly. Same required-nullable rationale as `isError`.
   */
  isCancelled: boolean | undefined
  toolName: string
}) {
  // Client-side render gate (issue #494): mirrors BashOutput.tsx's gate —
  // hides this row when shouldRenderToolCall says so, unless verbose chat is
  // on. WebServeBlock takes no hooks of its own before this point, so this
  // is the first hook call — still must precede every other branch/return
  // below (Rules of Hooks).
  const verboseChatEnabled = useChatPreferencesStore((s) => showsDetailRow(s.detailLevel, 'L6.result'))
  if (
    !shouldRenderToolCall(toolName, args as unknown as Record<string, unknown>, verboseChatEnabled, !!isError)
  ) {
    return null
  }

  // B1.3e: when the type guard rejects the result and the tool is no longer
  // running, render the malformed block instead of crashing or rendering nothing.
  // We allow null result while running (tool not done yet — normal state).
  // A failed or stopped start is not a preview: its payload is not judged
  // against the result shape (no "malformed" block), and no link, address
  // check or warm-up is rendered below. Its text is shown instead.
  const startProblem = !isRunning && (!!isError || !!isCancelled)
  const stoppedStart = isCancelled &&
    ((typeof args.command === 'string' && args.command.trim() !== '') || toolName === 'run_in_workspace')
  // A hard Stop can settle the card before the tool finishes cleaning up.
  // Say the start was stopped, not that the server process has already ended.
  const problemText = startProblem
    ? startProblemText(error, rawResult) ?? (stoppedStart ? 'I stopped the preview start before it was ready.' : undefined)
    : undefined

  const result = unwrapServeWebResult(rawResult)
  if (!startProblem && result !== null && result !== undefined && !isRunning && !isWebServeResult(result)) {
    return <MalformedResultBlock raw={result} />
  }

  const typedResult = isWebServeResult(result) ? result : null
  const effectiveKind = typedResult ? inferKind(typedResult) : null

  // For dev mode: derive command and port from result or args
  const command = typedResult?.command ?? args.command ?? ''
  const port = typedResult?.port ?? args.port

  // For static mode: derive path label from result or args
  const pathLabel = typedResult?.path ?? args.path

  const isDevMode = effectiveKind === 'dev' ||
    (effectiveKind === null && (typeof args.command === 'string' || typeof args.port === 'number'))

  const portChip =
    isDevMode && port !== undefined ? (
      <span className="text-[var(--color-muted)] font-mono">:{port}</span>
    ) : undefined

  // IframePreview kind: map to the existing discriminated union.
  // The string literals 'serve_workspace' / 'run_in_workspace' are
  // IframePreviewProps.kind discriminators — mode tags, NOT current tool
  // names. Static mode → 'serve_workspace'; dev mode → 'run_in_workspace'.
  // `toolName` only feeds the header label; `iframeKind` is derived from
  // the result shape (effectiveKind / isDevMode), not from toolName.
  const iframeKind =
    isDevMode ? 'run_in_workspace' : 'serve_workspace'

  // ADR-094 FR-023: forward the minted `*.localhost` URL to IframePreview
  // when present. CONDITIONAL SPREAD, never `isolated_url: undefined` — the
  // key must be ABSENT (not present-with-undefined) when the field is
  // absent, so downstream shape checks distinguish "field doesn't exist"
  // (old transcripts) from "field present but empty" (order-26 control row).
  const isolatedUrlSpread = typedResult?.isolated_url !== undefined
    ? { isolated_url: typedResult.isolated_url }
    : {}

  // Build the result shape expected by IframePreview — it uses path + url.
  // Pass path directly; IframePreview.extractPath falls back to url when
  // path is absent, so there is no need to duplicate the fallback logic here.
  const iframeResult = typedResult
    ? iframeKind === 'run_in_workspace'
      ? {
          path: typedResult.path,
          url: typedResult.url,
          expires_at: typedResult.expires_at,
          command: typedResult.command ?? command,
          port: typedResult.port ?? port ?? 0,
          ...isolatedUrlSpread,
        }
      : {
          path: typedResult.path,
          url: typedResult.url,
          expires_at: typedResult.expires_at,
          ...isolatedUrlSpread,
        }
    : null

  return (
    <div className="mt-[var(--space-2)] text-[length:var(--type-utility-xs-size)]">
      <PreviewToolHeader
        data-testid="webserve-tool-header"
        // Mode icon (Terminal/Globe) is a fixed, muted glyph — it identifies
        // WHICH kind of preview this is (dev server vs static), never the
        // call's status. Status lives only in PreviewToolHeader's own
        // leading dot/spinner; tinting this icon by isRunning/typedResult
        // (the old behavior) duplicated that signal and, in static mode,
        // rendered a SECOND running spinner alongside the header's own.
        icon={
          isDevMode ? (
            <Terminal size={13} className="text-[var(--color-muted)]" />
          ) : (
            <Globe size={13} weight="duotone" className="text-[var(--color-muted)]" />
          )
        }
        toolName={toolName}
        label={isDevMode ? (command || undefined) : (pathLabel || undefined)}
        // Static mode has no trailing chip — the header's own leading dot
        // already carries status (see comment above); a second trailing
        // status icon here was a duplicate/triplicate status render.
        trailing={isDevMode ? portChip : undefined}
        isRunning={isRunning}
        isError={!!isError}
        isCancelled={!!isCancelled}
      />

      {startProblem ? (
        problemText !== undefined && (
          <div
            data-testid="webserve-start-problem"
            className="text-[var(--color-error)] text-[length:var(--type-caption-size)] font-body whitespace-pre-wrap break-words"
          >
            {problemText}
          </div>
        )
      ) : isDevMode ? (
        <IframePreview
          kind="run_in_workspace"
          result={iframeResult as RunInWorkspaceIframeResult | null}
        />
      ) : (
        <IframePreview
          kind="serve_workspace"
          result={iframeResult as ServeWorkspaceIframeResult | null}
        />
      )}
    </div>
  )
}

// ── Factory ───────────────────────────────────────────────────────────────────

/**
 * Creates a registered AssistantUI tool component for the given tool name.
 * The toolName is threaded into WebServeBlock so the header displays the
 * correct name for each alias.
 */
export function makeWebServeUI(toolName: string) {
  return makeAssistantToolUI<WebServeArgs, unknown>({
    toolName,
    render: ({ args, result, status, isError, artifact }) => (
      <WebServeBlock
        args={args ?? {}}
        result={result}
        error={resolvedToolPartError(artifact)}
        isRunning={status.type === 'running'}
        isError={isError}
        isCancelled={isCancelledStatus(status)}
        toolName={toolName}
      />
    ),
  })
}

// ── Registrations ─────────────────────────────────────────────────────────────

/** Canonical backend name (pkg/tools/web_serve.go::ToolNameWebServe). */
export const ServeWebUI = makeWebServeUI('serve_web')

/** Legacy form — kept so pre-rename transcripts replay correctly. */
export const WebServeUI = makeWebServeUI('web_serve')
