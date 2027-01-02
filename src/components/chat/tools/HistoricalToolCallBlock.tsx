import { lazy, Suspense, type ReactNode } from 'react'
import type { MessagePartStatus } from '@assistant-ui/react'
import type { ToolCall } from '@/lib/api'
import type { DelegationEvent } from '@/lib/delegationEvents.types'
import { shouldRenderToolCall } from '@/lib/toolVisibility'
import { GenericToolCall } from './GenericToolCall'
import { ConnectChannelReplay } from './ConnectChannelToolUI'
import { WebServeBlock } from './WebServeUI'
import { SetGoalCardBlock } from './SetGoalToolUI'
import { isTaskToolName, TaskToolCardBlock } from './TaskToolUI'
import { BrowserToolReplayBlock, isReplayBrowserToolName } from './BrowserTool'
import { BashOutputBlock, isBashToolName } from './BashOutput'
import { BrowserNavigateBlock } from './BrowserNavigate'
import { FileReadBlock } from './FileReadPreview'
import { FileTreeBlock } from './FileTreeView'
import { WebSearchBlock } from './WebSearchResult'
import { WebFetchBlock } from './WebFetchPreview'
import { FileOpReplayBlock, isFileOpToolName } from './FileWriteConfirm'
import { GoalSetupFailureLine } from './GoalSetupFailureLine'
import { delegationSlotted } from '../DelegationEventLine'
import { isHistoryResultPreview } from '@/lib/historyPreview'
import { HistoryPreviewToolCall } from './HistoryPreviewToolCall'
import { CREATE_IMAGE_TOOL } from '../createdImageProjection'
import { CreateImageToolBlock } from './CreateImageToolUI'

/**
 * F2: derives the replay MessagePartStatus object from the store's resolved
 * ToolCall.status, instead of the old hardcoded `{type:'complete'}`.
 * BrowserToolReplayBlock and GenericToolCall both consult `status` (via
 * isCancelledStatus) to decide whether to render the cancelled treatment —
 * hardcoding 'complete' meant isCancelledStatus could never be true on
 * replay, so a genuinely cancelled call rendered as a plain success. The
 * `isError` prop each of those two components also takes is passed
 * separately and explicitly at each call site (issue #617), so widening
 * `status.type` to 'incomplete' here does not reopen #617 — it is never
 * consulted for the error bit once an explicit `isError` prop is supplied.
 */
function replayPartStatus(status: 'running' | 'success' | 'error' | 'cancelled', running: boolean): MessagePartStatus {
  // 6c Done card: a live running call is not complete.
  if (running) return { type: 'running' }
  return status === 'cancelled' ? { type: 'incomplete', reason: 'cancelled' } : { type: 'complete' }
}

/**
 * write/edit/append on a finished or reloaded reply: the same FileOpBlock row
 * the live registrations render (FileWriteConfirm.tsx), so the row keeps its
 * status, failure reason and server link:-line Library link (code-reviewer
 * C2). Kept outside renderHistoricalToolCall for its line budget.
 */
function renderFileOpReplay(
  tc: ToolCall,
  callId: string,
  inlineEvents: readonly DelegationEvent[] | undefined,
  verboseChatEnabled: boolean,
  running: boolean,
): ReactNode {
  return delegationSlotted(callId, inlineEvents, (
    <FileOpReplayBlock
      key={callId}
      toolName={tc.tool}
      params={tc.params as Record<string, unknown> | undefined}
      result={tc.result}
      // 6c Done card: only a call the row decided is live shows as running.
      status={tc.status === 'running' && !running ? 'success' : tc.status}
      error={tc.error}
      verboseChatEnabled={verboseChatEnabled}
    />
  ))
}

// The draft card stays out of the entry bundle, as in OmnipusRuntimeProvider.
const LazyDraftLinkBlock = lazy(async () => ({ default: (await import('./DraftLink')).DraftLinkBlock }))

/**
 * browser.navigate and create_email_draft on a reloaded reply: the same
 * dedicated cards their live registrations render (OmnipusRuntimeProvider,
 * both spellings each), not the generic badge (#2059, review R8-C1). Kept
 * outside renderSavedToolCall for its line budget; null for any other tool.
 */
function renderSavedCardReplay(tc: ToolCall, callId: string, inlineEvents: readonly DelegationEvent[] | undefined, running: boolean): ReactNode | null {
  const outcome = { isRunning: running, isError: tc.status === 'error', isCancelled: tc.status === 'cancelled' }
  if (tc.tool === 'browser.navigate' || tc.tool === 'browser_navigate') {
    return delegationSlotted(callId, inlineEvents, (
      <BrowserNavigateBlock key={callId} toolName={tc.tool} args={(tc.params ?? {}) as { url?: string }} result={tc.result} {...outcome} />
    ))
  }
  if (tc.tool === 'create_email_draft' || tc.tool === 'create-email-draft') {
    return delegationSlotted(callId, inlineEvents, (
      <Suspense key={callId} fallback={null}>
        <LazyDraftLinkBlock toolName={tc.tool} args={(tc.params ?? {}) as { to?: string; subject?: string }} result={tc.result} {...outcome} />
      </Suspense>
    ))
  }
  return null
}

interface HistoricalToolCallArgs {
  tc: ToolCall
  callId: string
  inlineEvents: readonly DelegationEvent[] | undefined
  activeSessionId: string | null
  verboseChatEnabled: boolean
  goalRecordEmpty: boolean
  liteMode: boolean
  /** The saved occurrence owning this call (#1452 D2: addresses its full result). */
  historyPosition?: string
  /** Owning bubble for joining a created picture to its call. */
  messageId?: string
  /** 6c Done card: the call is still executing in the live turn (decided by the row). */
  running?: boolean
}

export function renderHistoricalToolCall(args: HistoricalToolCallArgs): ReactNode {
  const { tc, callId, inlineEvents, activeSessionId, verboseChatEnabled, historyPosition } = args
  if (tc.tool === CREATE_IMAGE_TOOL) {
    return delegationSlotted(callId, inlineEvents, (
      <CreateImageToolBlock key={callId} call={tc} messageId={args.messageId ?? ''} running={args.running === true} />
    ))
  }
  // #1452 D2 A2.4: a result the history page shortened reaches no
  // tool-specific renderer (they would try to parse the marker as their own
  // result shape); every tool falls back to the one preview display.
  // The thread's one visibility filter still applies (toolVisibility.ts).
  if (isHistoryResultPreview(tc.result)) {
    const visible = shouldRenderToolCall(tc.tool, tc.params as Record<string, unknown> | undefined, verboseChatEnabled, tc.status === 'error')
    return delegationSlotted(callId, inlineEvents, visible ? (
      <HistoryPreviewToolCall key={callId} tc={tc} marker={tc.result} sessionId={activeSessionId ?? ''} historyPosition={historyPosition} />
    ) : null)
  }
  return renderSavedToolCall(args)
}

/** The tool-specific replay renderers, for a result that was not shortened. */
function renderSavedToolCall({
  tc,
  callId,
  inlineEvents,
  activeSessionId,
  verboseChatEnabled,
  goalRecordEmpty,
  liteMode,
  running = false,
}: HistoricalToolCallArgs): ReactNode {
  // Parity with the live AssistantUI dispatch in OmnipusRuntimeProvider:
  // serve_web (canonical, pkg/tools/web_serve.go::ToolNameWebServe) and the
  // legacy aliases web_serve / serve_workspace / run_in_workspace go through
  // WebServeBlock here too, so replayed sessions render the preview link (or
  // the malformed result block) instead of a collapsed generic badge.
  if (
    tc.tool === 'serve_web' ||
    tc.tool === 'serve_workspace' ||
    tc.tool === 'run_in_workspace' ||
    tc.tool === 'web_serve'
  ) {
    return delegationSlotted(callId, inlineEvents, (
      <WebServeBlock
        key={callId}
        args={(tc.params ?? {}) as { path?: string; command?: string; port?: number; duration_seconds?: number }}
        result={tc.result ?? null}
        // The saved text of a failed or stopped start, so the card shows it.
        error={tc.error}
        isRunning={running}
        // Issue #617: replay must reflect the tool call's real
        // outcome, mirroring GenericToolCall's `error={tc.error}`
        // below — previously this row always rendered "Done"
        // regardless of whether the call actually failed.
        isError={tc.status === 'error'}
        // F2: same fix for the CANCELLED case — WebServeBlock has no
        // `status` prop to derive cancellation from (unlike
        // BrowserToolReplayBlock/GenericToolCall), so it needs the
        // outcome threaded explicitly.
        isCancelled={tc.status === 'cancelled'}
        toolName={tc.tool}
      />
    ))
  }
  // B-fix: the six browser.*/browser_* tools also have a registered
  // live UI (BrowserToolBlock, dispatched via makeAssistantToolUI in
  // OmnipusRuntimeProvider) that parses the tool's result into a
  // screenshot/text/error card instead of showing raw JSON. Route
  // replay through the same block for live/replay parity — see
  // BrowserToolReplayBlock's doc comment for the full story.
  //
  // Issue #617: `status` used to be hardcoded to `{type:'complete'}`
  // with no error signal threaded at all, so every replayed browser
  // tool call rendered "OK" unconditionally — mirror the
  // GenericToolCall branch below (`error={tc.error}`) by passing the
  // store's real outcome as `isError`.
  //
  // #617 follow-up (F2): `status` itself was ALSO hardcoded to
  // `{type:'complete'}`, so a CANCELLED replayed call (tc.status ===
  // 'cancelled') fell through the isError check (false, correctly)
  // but still rendered as a plain success — isCancelledStatus(status)
  // can only ever be true when status.type is 'incomplete' with
  // reason 'cancelled', never 'complete'. replayPartStatus derives
  // the real status object so both BrowserToolReplayBlock's and
  // GenericToolCall's own isCancelledStatus checks see it.
  if (isReplayBrowserToolName(tc.tool)) {
    return delegationSlotted(callId, inlineEvents, (
      <BrowserToolReplayBlock
        key={callId}
        toolName={tc.tool}
        args={tc.params}
        result={tc.result}
        status={replayPartStatus(tc.status, running)}
        isError={tc.status === 'error'}
      />
    ))
  }
  // ADR-082 D9: set_goal renders its dedicated record card
  // (SetGoalCardBlock) at the call's own interleaved position,
  // built from the call's own result. In verbose chat the same
  // block adds GenericToolCall below the card; otherwise the raw
  // call stays hidden. Mirrors the live registration
  // (SetGoalToolUI, OmnipusRuntimeProvider.tsx) so replay and
  // live render identically.
  if (tc.tool === 'set_goal') {
    // `tc.result` is passed UNCHANGED (review S12): on replay it
    // is the persisted `{ text: "<payload json>" }` envelope,
    // which SetGoalCardBlock's parser unwraps itself. The store's
    // resolved outcome (`status`/`error`) is passed explicitly so
    // a failed registration renders its quiet trace (review S4).
    return delegationSlotted(callId, inlineEvents, (
      <SetGoalCardBlock
        key={callId}
        args={tc.params}
        result={tc.result}
        status={replayPartStatus(tc.status, running)}
        isRunning={tc.status === 'running'}
        isError={tc.status === 'error'}
        error={tc.error}
        durationMs={tc.duration_ms}
        sessionId={activeSessionId ?? ''}
      />
    ))
  }
  // #1683 (CHECK F1, decision D1): create/update/run/delete_task render the
  // SAME readable card the live registrations do (TaskToolUI.tsx, mounted in
  // OmnipusRuntimeProvider), so the card does not collapse into the generic
  // badge when a live message becomes a saved row. `tc.result` is passed
  // UNCHANGED — on replay it is the persisted `{ text: "<payload json>" }`
  // envelope, which the card unwraps itself — and the store's resolved outcome
  // is passed explicitly, as in the set_goal branch above. A result the history
  // page shortened never gets here (renderHistoricalToolCall sends it to the
  // preview display first), and the delegation event line still slots in.
  if (isTaskToolName(tc.tool)) {
    return delegationSlotted(callId, inlineEvents, (
      <TaskToolCardBlock
        key={callId}
        toolName={tc.tool}
        args={tc.params}
        result={tc.result}
        status={replayPartStatus(tc.status, running)}
        isRunning={running}
        isError={tc.status === 'error'}
        error={tc.error}
      />
    ))
  }
  // toolui-analysis item 2 + item 4 (founder-approved 2026-09-26):
  // the dedicated tool rows route through the SAME components on
  // replay as live, so a reloaded session matches what was on
  // screen while the turn happened. These branches mirror the live
  // makeAssistantToolUI registrations (OmnipusRuntimeProvider.tsx);
  // everything they render is collapsed-by-default. They sit BEFORE
  // the GoalSetupFailureLine override below because live, a
  // registered dedicated UI pre-empts that fallback for these tools
  // too (FallbackToolUI is only reached by unregistered tools).
  if (isBashToolName(tc.tool)) {
    return delegationSlotted(callId, inlineEvents, (
      <BashOutputBlock
        key={callId}
        toolName={tc.tool}
        args={(tc.params ?? {}) as { command?: string; description?: string; action?: string }}
        result={tc.result}
        isRunning={running}
        isError={tc.status === 'error'} isCancelled={tc.status === 'cancelled'}
        error={tc.error} sessionId={activeSessionId ?? ''}
      />
    ))
  }
  const card = renderSavedCardReplay(tc, callId, inlineEvents, running)
  if (card !== null) return card
  // write/edit/append: the live FileOpBlock row (code-reviewer C2).
  if (isFileOpToolName(tc.tool)) return renderFileOpReplay(tc, callId, inlineEvents, verboseChatEnabled, running)
  if (tc.tool === 'read_file' || tc.tool === 'file.read') {
    return delegationSlotted(callId, inlineEvents, (
      <FileReadBlock
        key={callId}
        toolName={tc.tool}
        args={(tc.params ?? {}) as { path?: string }}
        result={tc.result}
        isRunning={running}
        isError={tc.status === 'error'} isCancelled={tc.status === 'cancelled'}
        error={tc.error} sessionId={activeSessionId ?? ''}
      />
    ))
  }
  if (tc.tool === 'list_dir' || tc.tool === 'list_directory' || tc.tool === 'file.list') {
    return delegationSlotted(callId, inlineEvents, (
      <FileTreeBlock
        key={callId}
        toolName={tc.tool}
        args={(tc.params ?? {}) as { path?: string }}
        result={tc.result}
        isRunning={running}
        isError={tc.status === 'error'} isCancelled={tc.status === 'cancelled'}
        error={tc.error} sessionId={activeSessionId ?? ''}
      />
    ))
  }
  if (tc.tool === 'web_search' || tc.tool === 'search_web') {
    return delegationSlotted(callId, inlineEvents, (
      <WebSearchBlock
        key={callId}
        toolName={tc.tool}
        args={(tc.params ?? {}) as { query?: string }}
        result={tc.result}
        isRunning={running}
        isError={tc.status === 'error'} isCancelled={tc.status === 'cancelled'}
        error={tc.error} sessionId={activeSessionId ?? ''}
      />
    ))
  }
  if (tc.tool === 'fetch_url' || tc.tool === 'web_fetch') {
    return delegationSlotted(callId, inlineEvents, (
      <WebFetchBlock
        key={callId}
        toolName={tc.tool}
        args={(tc.params ?? {}) as { url?: string }}
        result={tc.result}
        isRunning={running}
        isError={tc.status === 'error'} isCancelled={tc.status === 'cancelled'}
        error={tc.error} sessionId={activeSessionId ?? ''}
      />
    ))
  }
  // BDD-8.4 (K10, FR-081): a connect_channel row keeps the usual tool card
  // and adds the WhatsApp pairing card — the live QR only for a call this
  // page saw live, else the static Connectors pointer (Q6 = A). Mirrors the
  // live ConnectChannelToolUI registration.
  if (tc.tool === 'connect_channel') {
    return delegationSlotted(callId, inlineEvents, (
      <div key={callId} className="flex flex-col gap-[var(--space-2)]">
        <GenericToolCall
          toolName={tc.tool}
          args={tc.params}
          result={tc.result}
          status={replayPartStatus(tc.status, running)}
          error={tc.error}
          isError={tc.status === 'error'}
          durationMs={tc.duration_ms}
          defaultCollapsed={liteMode}
          sessionId={activeSessionId ?? ''}
        />
        <ConnectChannelReplay toolCallId={callId} args={tc.params} sessionId={activeSessionId ?? ''} />
      </div>
    ))
  }
  // Operator-reported UX fix, 2026-09-08: same narrow override as
  // the live path's FallbackToolUI — see GoalSetupFailureLine.tsx's
  // file doc comment. Only intercepts a call that would otherwise
  // render visibly (toolVisibility.ts's hidden-tool contract for
  // background delegate/bash calls is unaffected — they stay
  // hidden regardless), outside verbose chat, while a goal is
  // active with an empty record.
  if (
    tc.status === 'error' &&
    !verboseChatEnabled &&
    goalRecordEmpty &&
    shouldRenderToolCall(tc.tool, tc.params as Record<string, unknown> | undefined, false, true)
  ) {
    return delegationSlotted(
      callId,
      inlineEvents,
      <GoalSetupFailureLine key={callId} toolName={tc.tool} result={tc.result} error={tc.error} />,
    )
  }
  return delegationSlotted(callId, inlineEvents, (
    <GenericToolCall
      key={callId}
      toolName={tc.tool}
      args={tc.params}
      result={tc.result}
      status={replayPartStatus(tc.status, running)}
      error={tc.error}
      // Issue #617: pass the store's real outcome explicitly rather
      // than letting GenericToolCall infer it from `status`/`error`
      // — see GenericToolCallProps.isError's doc comment for why the
      // inferred fallback misses a real failure whose `result` was
      // offloaded/replaced server-side with `error` left empty.
      isError={tc.status === 'error'}
      durationMs={tc.duration_ms}
      defaultCollapsed={liteMode}
      sessionId={activeSessionId ?? ''}
    />
  ))
}
