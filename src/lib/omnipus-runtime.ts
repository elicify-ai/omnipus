// AssistantUI runtime adapter — bridges the Zustand chat store + WebSocket protocol
// to useExternalStoreRuntime so AssistantUI primitives can render our messages.

import { useExternalStoreRuntime } from "@assistant-ui/react";
import type { ThreadMessageLike, AppendMessage } from "@assistant-ui/react";
import { useChatStore } from "@/store/chat";
import { useSessionStore } from "@/store/session";
import type { ChatMessage } from "@/store/chat";
import type { AssistantMessage, ToolCall } from "@/lib/api";
import { retainToolCallMetadata, type ToolCallMetadata } from "@/lib/api/sessions";
import { useUiStore } from "@/store/ui";
import { omnipusAttachmentAdapter } from "@/lib/attachment-adapter";
import { submitText } from "@/lib/bound-send";
import { isCancelledTurn, type StatusSuffixInput } from "@/lib/truncation";

type StoreToolCall = ToolCall & { call_id: string }; // not-wire-format: internal Zustand store type enriching ToolCall with a required call_id; never emitted to the backend

type ToolCallTiming = Pick<ToolCall, "status" | "started_at" | "duration_ms">; // not-wire-format: UI-only projection for a Step's time

function toolCallArtifact(call: ToolCall, metadata: ToolCallMetadata) {
  const timing: ToolCallTiming = {
    status: call.status, started_at: metadata.started_at, duration_ms: call.duration_ms,
  };
  return {
    omnipusToolStatus: call.status,
    omnipusToolError: call.error,
    omnipusActivityDescription: metadata.activity_description,
    omnipusToolTiming: timing,
  };
}

export function toolPartTiming(artifact: unknown): ToolCallTiming | undefined {
  return artifact && typeof artifact === "object" && "omnipusToolTiming" in artifact
    ? artifact.omnipusToolTiming as ToolCallTiming
    : undefined;
}

export function toolPartActivityDescription(artifact: unknown): string | undefined {
  if (artifact && typeof artifact === "object" && "omnipusActivityDescription" in artifact
    && typeof artifact.omnipusActivityDescription === "string") {
    return artifact.omnipusActivityDescription;
  }
  return undefined;
}

// ── Message conversion ────────────────────────────────────────────────────────

/**
 * Push text + history tool calls onto parts.
 *
 * Interleaves the tool-call parts with text segments, using whatever
 * `textAtToolCallStart` snapshots are available, so the rendered order
 * matches the sequence in which the assistant streamed them. A tool call
 * with no snapshot entry for its own id (legacy bake / reconnect edge —
 * offset genuinely unknown) sorts after every snapshotted call (via the
 * `Number.POSITIVE_INFINITY` fallback below) and is pushed without an
 * immediately preceding text slice of its own — it does not fall the WHOLE
 * message back to "all text, then all tools"; only ever an id-by-id
 * degradation. F5 (second review wave on branch fix/615-617-618-hardening):
 * this function previously also had a second, `textAtToolCallStart ===
 * undefined` fallback path with exactly that "text first, then tool calls"
 * behavior — dead code, since the sole caller (buildContentParts) always
 * passes a defined `Record` (store/chat.ts initializes the bucket to `{}`,
 * never `undefined`); deleted, and the parameter is now required.
 *
 * This is what allows non-last (older) assistant turns to keep their tool
 * calls interleaved with the text after a new turn starts; the first-fix
 * baker preserves snapshots for previously-baked IDs precisely so this
 * function can use them.
 */
function pushHistoryParts(
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  parts: any[],
  text: string,
  historyToolCalls: NonNullable<ChatMessage["tool_calls"]>,
  toolCalls: Record<string, StoreToolCall>,
  // F5 (second review wave on branch fix/615-617-618-hardening): required,
  // not optional. This was previously `textAtToolCallStart?: Record<string,
  // string>`, with a fallback code path below for the `undefined` case — but
  // pushHistoryParts is never exported, and its ONE caller (buildContentParts,
  // itself only reachable from convertMessage) always passes the store's own
  // `textAtToolCallStart` bucket, which store/chat.ts initializes to `{}`
  // (truthy, never `undefined` — see resetSession's `textAtToolCallStart: {}`).
  // The fallback branch this replaced was therefore unreachable in production;
  // verified by grep (no other caller, no `as any`/`undefined` cast at either
  // call site) before deleting it, rather than just asserting it. Making the
  // parameter required turns that invariant into a type-checked fact instead
  // of a runtime one.
  textAtToolCallStart: Record<string, string>,
  messageId: string,
  toolCallOwnerMessageId?: Record<string, string>,
): void {
  if (historyToolCalls.length === 0) {
    parts.push({ type: "text", text });
    return;
  }

  // Dedupe by tool-call id: @assistant-ui/react keys tool-call parts by
  // toolCallId, and a duplicate id triggers a hard React error
  // ("Duplicate key toolCallId-…"). Edge cases that produce duplicates
  // (e.g. replay re-emitting an id already baked into the message, or
  // a turn rebake during reconnect) shouldn't crash the page.
  const seen = new Set<string>();
  const dedupedToolCalls = historyToolCalls.filter((tc) => {
    if (seen.has(tc.id)) return false;
    seen.add(tc.id);
    return true;
  });

  const ordered = [...dedupedToolCalls].sort((a, b) => {
    const sa = textAtToolCallStart[a.id]?.length ?? Number.POSITIVE_INFINITY;
    const sb = textAtToolCallStart[b.id]?.length ?? Number.POSITIVE_INFINITY;
    return sa - sb;
  });
  let prevTextEnd = 0;
  for (const tc of ordered) {
    const segmentEnd = textAtToolCallStart[tc.id]?.length;
    if (segmentEnd !== undefined && segmentEnd > prevTextEnd && segmentEnd <= text.length) {
      parts.push({ type: "text", text: text.slice(prevTextEnd, segmentEnd) });
      prevTextEnd = segmentEnd;
    }
    const live = toolCalls[tc.id];
    const resolved = live ?? tc;
    const owner = toolCallOwnerMessageId?.[tc.id];
    // Keep the existing status, result and argument sources. Only join
    // display metadata when the live copy can belong to this occurrence.
    const displayCall = live && live.tool === tc.tool && (owner === undefined || owner === messageId)
      ? retainToolCallMetadata(live, tc)
      : tc;
    parts.push({
      type: "tool-call",
      toolCallId: tc.id,
      toolName: tc.tool,
      args: tc.params,
      result: resolved.result,
      // Issue #617: derive isError from the store's own resolved status
      // (written from the WS tool_call_result frame — chat.ts:4222) rather
      // than letting the renderer infer it from AssistantUI's part status.
      // toMessagePartStatus (message-runtime.ts) returns 'incomplete' only
      // for a RESULTLESS part inheriting the enclosing message's status —
      // it never reflects whether THIS tool call actually failed. A
      // Cancellation is a per-call fact, independent of the enclosing answer.
      // The native UI adapter reads it from AssistantUI's UI-only artifact.
      isError: resolved.status === "error",
      artifact: toolCallArtifact(resolved, displayCall),
    });
  }
  if (prevTextEnd < text.length) {
    parts.push({ type: "text", text: text.slice(prevTextEnd) });
  } else if (prevTextEnd === 0 && text.length === 0) {
    parts.push({ type: "text", text: "" });
  }
}

function buildContentParts(
  msg: ChatMessage,
  toolCalls: Record<string, StoreToolCall>,
  toolCallOrder: string[],
  textAtToolCallStart: Record<string, string>,
  isLastAssistant: boolean,
  toolCallOwnerMessageId?: Record<string, string>
): ThreadMessageLike["content"] {
  try {
    // eslint-disable-next-line @typescript-eslint/no-explicit-any
    const parts = [] as any;
    const historyTCs = msg.tool_calls ?? [];

    // Non-last or non-assistant messages: interleave history tool calls with text
    // segments using the global `textAtToolCallStart` snapshots so previously-baked
    // turns keep their original streamed order across new turns.
    if (!isLastAssistant || msg.role !== "assistant") {
      pushHistoryParts(parts, msg.content, historyTCs, toolCalls, textAtToolCallStart, msg.id, toolCallOwnerMessageId);
      return parts;
    }

    // Last assistant message: check for live (in-progress) tool calls to interleave.
    // Founder-reported fix (2026-09-26): this used to attach EVERY live
    // (not-yet-baked) toolCallOrder entry to the newest bubble with no
    // ownership check — after a mid-turn steer, the previous bubble's
    // still-queued calls re-appeared duplicated and stuck under the NEW
    // bubble until turn end. A live call now attaches only when the store's
    // toolCallOwnerMessageId (stamped per call at tool_call_start) has NO
    // entry for it — the legacy path this interleave predates — or names
    // THIS message. No entry possible? undefined-safe: callers that predate
    // the parameter behave exactly as before.
    const seenIds = new Set(historyTCs.map((tc) => tc.id));
    const liveIds = toolCallOrder.filter(
      (id) =>
        !seenIds.has(id) &&
        toolCalls[id] &&
        (toolCallOwnerMessageId?.[id] === undefined || toolCallOwnerMessageId[id] === msg.id)
    );

    if (liveIds.length === 0) {
      pushHistoryParts(parts, msg.content, historyTCs, toolCalls, textAtToolCallStart, msg.id, toolCallOwnerMessageId);
      return parts;
    }

    // Interleave: emit text segments between tool calls using snapshots.
    // textAtToolCallStart[callId] = assistant content when tool_call_start arrived.
    let prevTextEnd = 0;
    const fullText = msg.content ?? "";

    // Emit history tool calls (if any) interleaved with the text using snapshots.
    if (historyTCs.length > 0) {
      pushHistoryParts(parts, fullText, historyTCs, toolCalls, textAtToolCallStart, msg.id, toolCallOwnerMessageId);
      prevTextEnd = fullText.length;
    }

    // Interleave live tool calls with text segments
    for (const id of liveIds) {
      const tc = toolCalls[id];
      if (!tc) continue;
      const segmentEnd = (textAtToolCallStart[id] ?? "").length;
      if (segmentEnd > prevTextEnd) {
        parts.push({ type: "text", text: fullText.slice(prevTextEnd, segmentEnd) });
      }
      prevTextEnd = segmentEnd;
      parts.push({
        type: "tool-call",
        toolCallId: id,
        toolName: tc.tool,
        args: tc.params,
        result: tc.result,
        // Issue #617 — same derivation as pushHistoryParts above.
        isError: tc.status === "error",
        artifact: toolCallArtifact(tc, tc),
      });
    }

    // Emit any remaining text after the last tool call
    if (prevTextEnd < fullText.length) {
      parts.push({ type: "text", text: fullText.slice(prevTextEnd) });
    } else if (parts.length === 0) {
      // Ensure at least one text part (needed for streaming placeholder)
      parts.push({ type: "text", text: fullText });
    }

    return parts;
  } catch (err) {
    console.error('[omnipus-runtime] buildContentParts failed:', err);
    return [{ type: "text", text: msg.content ?? "[Error rendering message]" }];
  }
}

// buildMessageStatus is only ever called for assistant messages (see convertMessage below).
// Tightening the parameter to AssistantMessage makes the role-narrowing real at the call
// site and removes the dead user/system arms that were typed but never reachable.
function buildMessageStatus(msg: AssistantMessage & { isStreaming?: boolean }): ThreadMessageLike["status"] {
  if (msg.isStreaming) return { type: "running" };
  return buildTerminalMessageStatus(msg);
}

// The outcome of an assistant turn that is no longer running. Shared by the
// live AssistantUI rows (via buildMessageStatus) and the settled/historical
// row (ChatScreen.tsx::VirtualAssistantMessageRow), so both report the same
// data-status. A cancelled turn is the one rule in truncation.ts::isCancelledTurn
// — the same rule that renders the "(interrupted)" suffix (#1671).
export function buildTerminalMessageStatus(
  msg: Pick<StatusSuffixInput, "status" | "truncationReason">,
): NonNullable<ThreadMessageLike["status"]> {
  if (msg.status === "error") return { type: "incomplete", reason: "error" };
  if (isCancelledTurn(msg)) return { type: "incomplete", reason: "cancelled" };
  return { type: "complete", reason: "stop" };
}

// Per-turn model record (FR-014). The renderer (MessageItem.tsx and
// VirtualAssistantMessageRow in ChatScreen.tsx) reads `msg.model`
// directly off the ChatMessage — that's the only consumer surface for
// the per-turn model. There is no `metadata.custom.model` write here
// because no renderer reads it (orphan fields on the ThreadMessageLike
// that AssistantUI never round-tripped back to the renderer).
//
// Legacy turns (no `model` field recorded) must NOT show any model info
// (spec §18 Q6: no placeholder text). The renderer's own trim-and-
// length-check handles that — see MessageItem.tsx and
// VirtualAssistantMessageRow.

export function convertMessage(
  msg: ChatMessage,
  toolCalls: Record<string, StoreToolCall>,
  toolCallOrder: string[],
  textAtToolCallStart: Record<string, string>,
  isLastAssistant: boolean,
  toolCallOwnerMessageId?: Record<string, string>
): ThreadMessageLike {
  return {
    id: msg.id,
    role: msg.role,
    content: buildContentParts(msg, toolCalls, toolCallOrder, textAtToolCallStart, isLastAssistant, toolCallOwnerMessageId),
    ...(msg.role === "assistant" ? { status: buildMessageStatus(msg) } : {}),
    // FR-039: carry the producing message's goal association onto the
    // AssistantUI ThreadMessage (`metadata.custom` is AssistantUI's sanctioned
    // carrier for app-specific per-message data) so the LIVE
    // InlineThinkingIndicator — which reads the AssistantUI message, not the
    // store's ChatMessage — can join on the exact keyed criteria
    // (`isGoalRecordEmpty(message.metadata.custom.goalId)`) instead of the
    // session's latest-goal scalar. Omitted when the message has no goal
    // association (unknown → neutral).
    ...(msg.role === "assistant" && msg.goalId
      ? { metadata: { custom: { goalId: msg.goalId } } }
      : {}),
  };
}

// ── Runtime hook ──────────────────────────────────────────────────────────────

export function useOmnipusRuntime() {
  const messages = useChatStore((s) => s.messages);
  const toolCalls = useChatStore((s) => s.toolCalls);
  const toolCallOrder = useChatStore((s) => s.toolCallOrder);
  const textAtToolCallStart = useChatStore((s) => s.textAtToolCallStart);
  // toolCallOwnerMessageId is bucket-internal (deliberately omitted from the
  // foreground projection) — read it from the active session's bucket, the
  // same pattern ChatScreen uses for its StreamingDelegation surface.
  const activeSessionId = useSessionStore((s) => s.activeSessionId);
  const toolCallOwnerMessageId = useChatStore((s) =>
    activeSessionId ? s.sessionsById[activeSessionId]?.toolCallOwnerMessageId : undefined
  );
  const isStreaming = useChatStore((s) => s.isStreaming);
  const cancelStream = useChatStore((s) => s.cancelStream);
  const addToast = useUiStore((s) => s.addToast);
  // The per-turn model choice (nextModel, provider, effort) is read by
  // bound-send.ts::captureForOpenKey at the submit event.

  return useExternalStoreRuntime<ChatMessage>({
    messages,
    isRunning: isStreaming,
    convertMessage: (msg) => {
      // Check if this is the last assistant message — live tool calls from
      // the store are attached only to the last assistant message.
      const lastAssistantIdx = messages.map((m) => m.role).lastIndexOf('assistant');
      const isLastAssistant = lastAssistantIdx >= 0 && messages[lastAssistantIdx].id === msg.id;
      return convertMessage(msg, toolCalls, toolCallOrder, textAtToolCallStart, isLastAssistant, toolCallOwnerMessageId);
    },
    adapters: {
      // Native attachment handling — uploads files to /api/v1/uploads and yields
      // a media:// ref, which onNew threads into our WS transport. Replaces the
      // old hand-rolled upload bridge in ChatScreen.
      attachments: omnipusAttachmentAdapter,
    },
    onNew: async (message: AppendMessage) => {
      // #1428 step 2 (spec 4.5 rule 5): a runtime append is a submit entry. The
      // session composer never calls composer.send (its Send, Enter and form
      // submit call submitDraft), so this is reached only by a thread append,
      // which submits its own text for the open chat through the bound
      // pipeline (origin, target and model frozen at this event). The draft
      // store, not the runtime, owns staged files and library picks.
      const text = message.content
        .filter((p): p is { type: "text"; text: string } => p.type === "text")
        .map((p) => p.text)
        .join("\n");
      if (!submitText("Runtime append", text)) {
        console.warn("[omnipus-runtime] Message received with no text — skipping.");
        addToast({ message: "Could not send — message had no text or attachments.", variant: "error" });
      }
    },
    onCancel: async () => { cancelStream() },
  });
}
