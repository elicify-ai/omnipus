// #1428 step 2 (spec C r9, 4.6-4.10): every message, redirect and cancel the
// browser sends is bound to the chat it was typed in.
//
// - captureSubmission freezes what a path sends (text, files, library picks,
//   origin, target, workspace, agent) at the path's capture event (4.6.1).
// - sendBound runs the pipeline: local origin/target check -> capability gate
//   (4.10) -> creation for a new-chat key K -> uploads to the frozen workspace
//   -> eligibility check -> hand-over (4.6.2). Nothing re-reads the open chat
//   after capture except the eligibility check.
// - sendCommand creates the command record of every Stop, Esc, tree stop and
//   typed /stop-redirect, /cancel, /stop and hands its frame over (4.7).
// - observeBoundSendFrame settles refusals, receipts, the confirmed-404 signal
//   and the target-running reconciliation after a reconnect (4.7, 4.8).
//
// This is the only production file that may build a message, redirect or
// cancel frame literal (AL-1, scripts/check-bound-send.sh).

import type {
  CancelFrame,
  ClientFrame,
  MessageFrame,
  RedirectFrame,
  SendOrigin,
  ServerFrame,
} from '@/lib/api/generated/asyncapi-types'
import { uploadFiles } from '@/lib/api'
import { ApiError } from '@/lib/api-error'
import { generateId } from '@/lib/constants'
import { logDiagnostic } from '@/lib/telemetry'
import { WsConnection, subscribeConnectionEvents, type SendCapability } from '@/lib/ws'
import { useConnectionStore } from '@/store/connection'
import { onSignOut } from '@/store/auth'
import { registerUnsentCounter } from '@/lib/signOutCounter'
import { countUnsentForSignOut } from '@/lib/unsentCounts'
import { useSessionStore } from '@/store/session'
import { blockSendForWorkspaceEntry } from '@/store/session/workspaceSendGate'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { useUiStore } from '@/store/ui'
import { useChatStore } from '@/store/chat/store'
import type { ChatStore, MediaAttachment } from '@/store/chat/types'
import { warnModelChoiceStorageFailure } from '@/store/chat/model-choice'
import { getPendingFirstSend } from '@/store/chat/first-send'
import { nextQueueSeq, stampQueuedMessage } from '@/store/chat/queue-target'
import { isImageAttachment } from '@/components/chat/AttachmentCard'
import { mediaRefURL } from '@/lib/library-attachment'
import { registerOwningChatCapture } from '@/lib/owning-chat-capture'
import { createForNewChat, resetNewChatCreations } from '@/lib/new-chat-creation'
import { runningTurnId } from '@/lib/running-turn-id'
import {
  ASKS_IN_TWO_WORKSPACES_TEXT,
  forgetAllAssertedWorkspaceSends,
  forgetAssertedWorkspaceMessage,
  forgetAssertedWorkspaceSend,
  noteAssertedWorkspaceSend,
} from '@/lib/asserted-workspace-refusal'
import {
  NO_CHAT_KEY,
  addUnsentItem,
  canonical,
  clearNotStopped,
  clearNothingStopped,
  currentAuthGeneration,
  draftNamesTwoWorkspaces,
  establishNotStopped,
  getDraft,
  hasUnsavedInput,
  isChatDeleted,
  isNewChatKey,
  keyOfOrigin,
  mirrorOpenDraft,
  mirrorText,
  openChatKey,
  openDraftKey,
  originForKey,
  readChatChoice,
  resetDraftsForSignOut,
  restoreIntoDraft,
  setDraftText,
  mergeRestoredText,
  settleItemsSentAgain,
  updateDraft,
  useDraftStore,
  withRecoveredAsk,
  type CommandRecord,
  type DraftFile,
  type LibraryPick,
} from '@/store/chat/drafts'

// ── Exact user-visible strings (spec 4.7-4.10) ──────────────────────────────

export const SEND_TEXT = {
  switched: 'Not sent because you switched chats',
  connFailed: 'Not sent: the connection failed. Send it again when connected.',
  notConnected: 'Not connected. Try again when connected.',
  pageError: 'Could not be sent because of a page error. Reload if it happens again.',
  unverified: 'The server could not check this chat. Try again.',
  upload404: 'This chat no longer exists',
  upload409: 'File not sent because of a page error. Reload if it happens again.',
  upload413: 'File too large',
  uploadNetwork: 'Upload failed. Try again.',
  notStopped: 'Not stopped. Press Stop again.',
  nothingStopped: 'Nothing to stop.', // contract CancelIdleFrame.yaml pins this sentence (#1841)
  unsupportedBanner: 'This page and the server are different versions. Your unsent text is kept below. Reload the page to send.',
  restoredLine: 'Restored, not sent. Send it again or discard it.',
  uncertainLine: 'This may already have reached the agent. Check that chat before sending it again.',
  noChatOpen: 'There is no chat open to send to. Your text is kept.',
  creationFailed: 'New chat (not created)',
} as const

// ── Submissions (4.6.1) ─────────────────────────────────────────────────────

export interface ModelChoice { // not-wire-format: per-turn model choice frozen at capture
  model_name?: string
  provider?: string
  reasoning_effort?: string
}

export interface SubmissionInputs { // not-wire-format: what a send path freezes at its capture event
  text: string
  files: DraftFile[]
  libraryPicks: LibraryPick[]
  workspaceId: string | null
  agentId: string | null
  origin: SendOrigin
  /** The saved chat the frame names; null = create for the new-chat key K. */
  target: string | null
  navigationSensitive: boolean
  clientMessageId?: string
  model?: ModelChoice
  workflowStart?: MessageFrame['workflow_start']
  /** A workspace the send asserts to the server (Mark & ask: the file's
   *  workspace, founder Q3 A). When given, it is the frame's
   *  metadata.workspace_id instead of the chat's own, and the server's
   *  workspace check decides a mismatch. Absent = unchanged behaviour. */
  assertedWorkspaceId?: string
}

export interface Submission extends Readonly<SubmissionInputs> { // not-wire-format: a frozen submission
  readonly id: string
  readonly path: string
  readonly clientMessageId: string
  readonly authGeneration: number
}

/** Freezes a submission at its capture event (4.6.1). */
export function captureSubmission(path: string, inputs: SubmissionInputs): Submission {
  const clientMessageId = inputs.clientMessageId ?? generateId()
  return Object.freeze({
    ...inputs,
    files: Object.freeze([...inputs.files]) as DraftFile[],
    libraryPicks: Object.freeze([...inputs.libraryPicks]) as LibraryPick[],
    origin: Object.freeze({ ...inputs.origin }),
    id: generateId(),
    path,
    clientMessageId,
    authGeneration: currentAuthGeneration(),
  })
}

/** The choice the box shows, or the named chat's own choice when the box holds another chat's or was never opened. */
function choiceForChat(key: string): Pick<ChatStore, 'nextModel' | 'nextModelProvider' | 'nextEffort'> {
  const shown = useChatStore.getState()
  const unopened = shown.nextChoiceKey === null && !shown.nextModel && !shown.nextEffort
  if (!unopened && (shown.nextChoiceKey === null || shown.nextChoiceKey === canonical(key))) return shown
  const { choice, failure } = readChatChoice(key)
  warnModelChoiceStorageFailure(failure)
  return { nextModel: choice?.model ?? null, nextModelProvider: choice?.provider ?? null, nextEffort: choice?.effort ?? '' }
}

/**
 * The model choice the next message of this chat carries, read at capture.
 * Without a model picked in the chat it names neither model nor provider, so
 * the agent's present model answers; an effort chosen without a model goes out
 * on its own. The choice of another chat is never used.
 */
export function modelChoiceNow(key: string = openDraftKey()): ModelChoice | undefined {
  const { nextModel, nextModelProvider, nextEffort } = choiceForChat(key)
  if (!nextModel && !nextEffort) return undefined
  return {
    ...(nextModel ? { model_name: nextModel, ...(nextModelProvider ? { provider: nextModelProvider } : {}) } : {}),
    ...(nextEffort ? { reasoning_effort: nextEffort } : {}),
  }
}

/** The model choice a message frame carries, for sending that same message again. */
export function modelChoiceOf(metadata: MessageFrame['metadata']): ModelChoice | undefined {
  const { model_name, provider, reasoning_effort } = metadata ?? {}
  if (!model_name && !reasoning_effort) return undefined
  return {
    ...(model_name ? { model_name } : {}),
    ...(provider ? { provider } : {}),
    ...(reasoning_effort ? { reasoning_effort } : {}),
  }
}

/** Capture of the open chat for a composer path: the open key's own inputs. */
export function captureForOpenKey(path: string, key: string, inputs: Pick<SubmissionInputs, 'text' | 'files' | 'libraryPicks' | 'assertedWorkspaceId'>, navigationSensitive = true): Submission {
  const newChat = isNewChatKey(key) && canonical(key) === key ? useDraftStore.getState().newChats[key] : undefined
  const session = useSessionStore.getState()
  return captureSubmission(path, {
    ...inputs,
    workspaceId: newChat ? newChat.workspaceId : useWorkspacesStore.getState().activeWorkspaceId,
    agentId: newChat?.agentId ?? session.activeAgentId,
    origin: originForKey(key),
    target: newChat ? null : key,
    navigationSensitive,
    model: modelChoiceNow(key),
  })
}

/**
 * Every session composer submit entry (Send, form submit, idle and mid-stream
 * Enter) lands here (spec 4.5 rule 5). Library-only input is a silent no-op
 * (BR-10). Returns whether a submission was taken.
 */
export function submitDraft(path = 'Composer Send'): boolean {
  const key = openDraftKey()
  if (key === NO_CHAT_KEY) {
    refuseNoChatOpen(path)
    return false
  }
  const draft = getDraft(key)
  if (draft.text.trim() === '' && draft.files.length === 0) return false
  // Recovered Mark & ask text still asserts its file's workspace (CA ruling
  // a) while its File line is in the box; asks naming two workspaces cannot
  // go out as one message, so the box stays as it is.
  if (draftNamesTwoWorkspaces(draft)) {
    logDiagnostic('boundSendTwoWorkspaces', { path })
    useUiStore.getState().addToast({ message: ASKS_IN_TWO_WORKSPACES_TEXT, variant: 'error' })
    return false
  }
  const submission = captureForOpenKey(path, key, {
    text: draft.text,
    files: draft.files,
    libraryPicks: draft.libraryPicks,
    ...(draft.assertedWorkspaceId ? { assertedWorkspaceId: draft.assertedWorkspaceId } : {}),
  })
  updateDraft(key, (current) => ({ ...current, text: '', files: [], libraryPicks: [], recovery: undefined }))
  mirrorOpenDraft('submit-clear')
  void sendBound(submission)
  return true
}

/** A send pinned to a saved chat by its caller (4.6.1 non-navigation rows, e.g. the browser annotation). */
export function sendToChat(path: string, pinned: { text: string; sessionId: string; agentId: string; workspaceId: string | null; files: DraftFile[]; model?: ModelChoice; assertedWorkspaceId?: string }): Promise<void> {
  return sendBound(captureSubmission(path, {
    text: pinned.text,
    files: pinned.files,
    libraryPicks: [],
    workspaceId: pinned.workspaceId,
    agentId: pinned.agentId,
    origin: { kind: 'chat', session_id: pinned.sessionId },
    target: pinned.sessionId,
    navigationSensitive: false,
    ...(pinned.model ? { model: pinned.model } : {}),
    ...(pinned.assertedWorkspaceId !== undefined ? { assertedWorkspaceId: pinned.assertedWorkspaceId } : {}),
  }))
}

// Mermaid fix (4.6.1): the owning chat is frozen at the click; a running turn there takes no fix.
registerOwningChatCapture((path, text) => {
  const key = openDraftKey()
  if (key === NO_CHAT_KEY) return null
  const sub = captureForOpenKey(path, key, { text, files: [], libraryPicks: [] }, false)
  return () => {
    if (sub.target && useChatStore.getState().sessionsById[sub.target]?.isStreaming) return false
    void sendBound(sub)
    return true
  }
})

/**
 * A runtime append (thread.append) submits its own text for the open chat.
 * Returns false only for empty text. With no chat open and no new-chat key
 * the append is refused locally and its text goes back into the box.
 */
export function submitText(path: string, text: string): boolean {
  if (text.trim() === '') return false
  const key = openDraftKey()
  if (key === NO_CHAT_KEY) {
    refuseNoChatOpen(path)
    mirrorText(text)
    return true
  }
  void sendBound(captureForOpenKey(path, key, { text, files: [], libraryPicks: [] }))
  return true
}

/**
 * Local refusal of a send with no chat open and no new-chat key K (spec 4.8
 * "Local origin/target refusal", C-1, C5): no frame, no bubble, no
 * placeholder, nothing created; the text stays where it was typed.
 */
export function refuseNoChatOpen(path: string): void {
  logDiagnostic('boundSendNoChatOpen', { path })
  useUiStore.getState().addToast({ message: SEND_TEXT.noChatOpen, variant: 'error' })
}

// ── Capability (4.10) ───────────────────────────────────────────────────────

export type SendState = SendCapability | 'offline'

/**
 * The store connection's send state. A transport that is not a WsConnection
 * (an in-process stand-in) carries no handshake and is treated as supported.
 */
export function currentSendCapability(): SendState {
  const { connection, isConnected } = useConnectionStore.getState()
  if (!connection || !isConnected) return 'offline'
  return connection instanceof WsConnection ? connection.sendCapability : 'supported'
}

// ── Restore (4.8) ───────────────────────────────────────────────────────────

function restoreSubmission(sub: Submission, reason: string | null, files?: DraftFile[]): void {
  const key = keyOfOrigin(sub.origin)
  const input = { text: sub.text, files: files ?? [...sub.files], libraryPicks: [...sub.libraryPicks] }
  restoreIntoDraft(key, { ...input, ...(sub.assertedWorkspaceId ? { assertedWorkspaceId: sub.assertedWorkspaceId } : {}) }, reason)
  addUnsentItem({ kind: 'not_sent', key, ...input, reason, agentId: sub.agentId, workspaceId: sub.workspaceId })
  if (canonical(key) === openDraftKey()) mirrorOpenDraft('restore')
}

/** Unsupported mode: the input stays in its draft, with no recovery line (4.10). */
function keepInDraft(key: string, text: string, files: DraftFile[] = [], picks: LibraryPick[] = [], assertedWorkspaceId?: string): void {
  updateDraft(key, (draft) => ({
    ...draft,
    ...withRecoveredAsk(draft, text, assertedWorkspaceId),
    text: mergeRestoredText(text, draft.text),
    files: [...files, ...draft.files.filter((have) => !files.some((f) => f.id === have.id))],
    libraryPicks: [...picks, ...draft.libraryPicks.filter((have) => !picks.some((p) => p.ref === have.ref))],
  }))
  if (canonical(key) === openDraftKey()) mirrorOpenDraft('restore')
}

// ── Pipeline (4.6.2) ────────────────────────────────────────────────────────

/** Submissions from one origin key go out in the order they were taken (BR-6). */
const chains = new Map<string, Promise<void>>()
/** Handed-over messages by client_message_id, for refusals (4.8). */
const sentMessages = new Map<string, { submission: Submission; files: DraftFile[] }>()

function localCheck(sub: Submission): boolean {
  if (sub.origin.kind === 'chat') return !!sub.origin.session_id && sub.target === sub.origin.session_id
  const key = sub.origin.new_chat_key
  if (!key) return false
  return sub.target === null || canonical(key) === sub.target
}

/**
 * A message written in a new chat that has been saved since goes to that saved
 * chat, never out as a second first message. Origin and model choice stay as
 * they were written.
 */
function boundToSavedChat(sub: Submission): Submission {
  const key = sub.origin.new_chat_key
  const saved = key ? canonical(key) : key
  return sub.target !== null || !saved || saved === key ? sub : Object.freeze({ ...sub, target: saved })
}

/**
 * Sends one frozen submission. The local check and, when nothing has to be
 * awaited, the whole pipeline run synchronously in the caller's step.
 */
export function sendBound(submission: Submission, drained = false): Promise<void> {
  const sub = boundToSavedChat(submission)
  // A new send to a chat ends any earlier asserted send's claim on a refusal.
  if (sub.target) forgetAssertedWorkspaceSend(sub.target)
  if (!localCheck(sub)) {
    logDiagnostic('boundSendLocalCheckRefused', { path: sub.path, originKind: sub.origin.kind })
    restoreSubmission(sub, SEND_TEXT.pageError)
    return Promise.resolve()
  }
  // A new chat keeps its line when it is saved, else a later message overtakes one still uploading.
  const chat = keyOfOrigin(sub.origin)
  const key = chainKey(chat)
  const previous = chains.get(key)
  // While a file uploads and no answer runs, a new message goes behind the older ones in the queue.
  if (previous && !drained && !useChatStore.getState().sessionsById[chat]?.isStreaming && hasWaitingMessage(chat)) {
    queueSubmission(sub)
    return Promise.resolve()
  }
  const needsAwait = sub.files.some((file) => file.kind === 'local')
  if (!previous && !needsAwait) {
    runPipelineSync(sub)
    return Promise.resolve()
  }
  const run = (previous ?? Promise.resolve()).then(() => runPipeline(sub))
  const settled = run.catch((err: unknown) => {
    logDiagnostic('boundSendPipelineFailed', { path: sub.path, message: err instanceof Error ? err.message : String(err) })
    restoreSubmission(sub, SEND_TEXT.pageError)
  })
  chains.set(key, settled)
  void settled.then(() => {
    if (chains.get(key) === settled) chains.delete(key)
    // Nothing else wakes the queue when this message was not handed over. One
    // that went back into the queue itself waits for its own release, and
    // without a connection the queue waits for the connection to be ready.
    const { outboundQueue, pendingDrainQueue, drainOutboundQueue } = useChatStore.getState()
    const waitsAgain = [...outboundQueue, ...pendingDrainQueue].some((item) => typeof item !== 'string' && item.id === sub.clientMessageId)
    if (!waitsAgain && currentSendCapability() === 'supported' && !openChatPrepares()) drainOutboundQueue()
  })
  return settled
}

/** The line a chat's messages go out in: a new chat keeps its key when it is saved. */
function chainKey(chat: string): string {
  return useDraftStore.getState().keyBySession[chat] ?? chat
}

/**
 * While a message of the open chat is still being prepared, the next waiting
 * one stays in the queue: taken out now, it would join the same answer. It is
 * woken again when that message has settled.
 */
function openChatPrepares(): boolean {
  return chains.has(chainKey(openDraftKey()))
}

/** Capability gate. Returns true when the submission may proceed now. */
function passGate(sub: Submission): boolean {
  // #1832: the chat was deleted while this message was on its way (taken out
  // of the queue, or behind one that uploads): it never goes back into the queue.
  if (isChatDeleted(keyOfOrigin(sub.origin))) {
    restoreSubmission(sub, SEND_TEXT.upload404)
    return false
  }
  const state = currentSendCapability()
  if (state === 'supported') return true
  if (state === 'unsupported') {
    keepInDraft(keyOfOrigin(sub.origin), sub.text, [...sub.files], [...sub.libraryPicks], sub.assertedWorkspaceId)
    return false
  }
  // The place number keeps this message behind the ones already waiting, also
  // when the clock gives them the same time.
  const queued = useChatStore.getState().enqueueOutboundMessage(sub.text, {
    id: sub.clientMessageId,
    content: sub.text,
    timestamp: new Date().toISOString(),
    submission: sub,
    seq: nextQueueSeq(),
  })
  if (!queued) restoreSubmission(sub, SEND_TEXT.notConnected)
  return false
}

function runPipelineSync(sub: Submission): void {
  if (!passGate(sub)) return
  deliver(sub, sub.target, [...sub.files])
}

function hasWaitingMessage(chat: string): boolean {
  const { outboundQueue, pendingDrainQueue } = useChatStore.getState()
  return [...outboundQueue, ...pendingDrainQueue].some((item) => typeof item !== 'string' && !!item.submission && keyOfOrigin(item.submission.origin) === chat)
}

/** Puts the message into the queue, or back into the box when the queue is full. */
function queueSubmission(sub: Submission, firstSendOwner?: string): void {
  const message = { id: sub.clientMessageId, content: sub.text, timestamp: new Date().toISOString(), submission: sub }
  if (useChatStore.getState().enqueueOutboundMessage(sub.text, stampQueuedMessage(message, sub.target, firstSendOwner))) return
  restoreSubmission(sub, null)
  useConnectionStore.getState().setConnectionError('Queue full (5 messages max) — confirm delivery or start a new chat.')
}

/**
 * While the first message of a new chat is unconfirmed, a message with new
 * files waits in the queue like a plain one: creating a chat for its files
 * would open a second one. Returns true when the submission was taken care of.
 */
function heldForFirstSend(sub: Submission): boolean {
  const pending = getPendingFirstSend(useChatStore.getState())
  if (sub.target !== null || !pending || pending.payload.origin?.new_chat_key !== sub.origin.new_chat_key) return false
  queueSubmission(sub, pending.clientMessageId)
  return true
}

async function runPipeline(submission: Submission): Promise<void> {
  // Again after the wait: an earlier message may have saved the chat meanwhile.
  const sub = boundToSavedChat(submission)
  if (!passGate(sub)) return
  let target = sub.target
  const hasLocal = sub.files.some((file) => file.kind === 'local')
  if (hasLocal && heldForFirstSend(sub)) return
  if (target === null && hasLocal) {
    target = await createForKey(sub)
    if (sub.authGeneration !== currentAuthGeneration()) return
    if (!target) {
      // 4.8 "Creation for K failed": nothing was uploaded, so not an upload reason.
      restoreSubmission(sub, SEND_TEXT.creationFailed)
      return
    }
  }
  const files = hasLocal && target ? await uploadAll(sub, target) : { files: [...sub.files], reason: null }
  if (sub.authGeneration !== currentAuthGeneration()) return
  if (files.reason !== null) {
    if (!eligible(sub)) restoreSubmission(sub, SEND_TEXT.switched, files.files)
    else restoreSubmission(sub, files.reason, files.files)
    return
  }
  deliver(sub, target, files.files)
}

function eligible(sub: Submission): boolean {
  // #1832: a chat deleted during the upload takes no message, also not one pinned to it.
  if (isChatDeleted(keyOfOrigin(sub.origin))) return false
  return !sub.navigationSensitive || openDraftKey() === keyOfOrigin(sub.origin)
}

function createForKey(sub: Submission): Promise<string | null> {
  return createForNewChat(sub.origin.new_chat_key ?? '', sub.agentId ?? '', sub.workspaceId)
}

function uploadReason(err: unknown): string {
  const status = err instanceof ApiError ? err.status : (err as { status?: number } | null)?.status
  if (status === 404) return SEND_TEXT.upload404
  const code = err instanceof ApiError ? err.code : undefined
  if (status === 409 || code?.startsWith('upload_routing_')) return SEND_TEXT.upload409
  if (status === 413) return SEND_TEXT.upload413
  return SEND_TEXT.uploadNetwork
}

/** One upload per local file to the frozen workspace (4.6.3). */
async function uploadAll(sub: Submission, target: string): Promise<{ files: DraftFile[]; reason: string | null }> {
  const out: DraftFile[] = []
  let reason: string | null = null
  for (const file of sub.files) {
    if (file.kind !== 'local') {
      out.push(file)
      continue
    }
    try {
      const result = await uploadFiles(target, [file.file], sub.workspaceId ?? undefined)
      const first = result?.files?.[0] as { ref?: string; name?: string; content_type?: string } | undefined
      if (!first?.ref) throw new Error('upload returned no media ref')
      const mime = first.content_type ?? file.file.type
      out.push({ kind: 'uploaded', id: file.id, ref: first.ref, workspaceId: sub.workspaceId, name: first.name ?? file.file.name, mime, previewUrl: mediaRefURL(first.ref) })
    } catch (err) {
      logDiagnostic('boundSendUploadFailed', { message: err instanceof Error ? err.message : String(err) })
      reason ??= uploadReason(err)
      out.push(file)
    }
  }
  return { files: out, reason }
}

/** Eligibility check and hand-over, in one synchronous step (4.6.2). */
function deliver(sub: Submission, target: string | null, files: DraftFile[]): void {
  if (!eligible(sub)) {
    restoreSubmission(sub, SEND_TEXT.switched, files)
    return
  }
  const mediaRefs: string[] = []
  const attachments: MediaAttachment[] = []
  for (const file of files) {
    if (file.kind !== 'uploaded') continue
    mediaRefs.push(file.ref)
    attachments.push({ type: isImageAttachment(file.name, file.mime) ? 'image' : 'file', url: file.previewUrl, filename: file.name, contentType: file.mime })
  }
  for (const pick of sub.libraryPicks) {
    mediaRefs.push(pick.ref)
    attachments.push({ type: isImageAttachment(pick.filename, pick.contentType) ? 'image' : 'file', url: mediaRefURL(pick.ref), filename: pick.filename, contentType: pick.contentType })
  }
  // The workspace-entry gate (its own toast) refuses the send before it
  // starts; the submission then goes back to its box instead of vanishing.
  if (blockSendForWorkspaceEntry('send')) {
    restoreSubmission(sub, null, files)
    return
  }
  const bound = target === sub.target ? sub : Object.freeze({ ...sub, target })
  sentMessages.set(sub.clientMessageId, { submission: bound, files })
  // Past every local gate: the chat store now sends it, at once or, while
  // the chat's turn runs, from its queue afterwards. Either way the record
  // waits for the server's answer to this message.
  if (target && sub.assertedWorkspaceId) noteAssertedWorkspaceSend(target, sub.clientMessageId)
  useChatStore.getState().sendMessage(sub.text, {
    submission: bound,
    clientMessageId: sub.clientMessageId,
    ...(mediaRefs.length > 0 ? { mediaRefs, attachments } : {}),
    ...(sub.model ?? {}),
    ...(sub.workflowStart ? { workflowStart: sub.workflowStart } : {}),
  })
  settleItemsSentAgain(keyOfOrigin(sub.origin), sub.text)
}

/** The stored submission of a handed-over message: Retry keeps its id, origin and agent. */
export function submissionForMessage(clientMessageId: string): Submission | undefined {
  return sentMessages.get(clientMessageId)?.submission
}

/** A queued submission drains through the same pipeline (4.6.1 queue drain). */
export function drainSubmission(sub: Submission): void {
  void sendBound(sub, true)
}

/** Whether a queued submission belongs to the chat that is open now. */
export function submissionIsOpen(sub: Submission): boolean {
  return keyOfOrigin(sub.origin) === openDraftKey()
}

/** A legacy string queue entry is never sent: it becomes an Unsent item (4.6.1). */
export function legacyQueueEntryToItem(text: string): void {
  logDiagnostic('boundSendLegacyQueueEntry', { textLength: text.length })
  addUnsentItem({ kind: 'not_sent', key: 'legacy-queue', text, files: [], libraryPicks: [], reason: null, agentId: null, workspaceId: null })
}

// ── Frame builders (AL-1) ───────────────────────────────────────────────────

/**
 * The origin a frame for this target carries when no submission is at hand.
 * null when there is no target and no open chat key: no origin exists then,
 * so no message frame may be built (spec C-1, C5); the caller refuses locally
 * (refuseNoChatOpen).
 */
export function originForTarget(target: string | null): SendOrigin | null {
  if (target && target !== '__pending') return originForKey(target)
  const key = openChatKey()
  return key && key !== NO_CHAT_KEY ? originForKey(key) : null
}

export function buildMessageFrame<F extends Omit<MessageFrame, 'type' | 'origin'>>(fields: F, origin: SendOrigin): MessageFrame & F {
  return { type: 'message', ...fields, origin }
}

export function buildCancelFrame(fields: Omit<CancelFrame, 'type' | 'origin'>, origin: SendOrigin): CancelFrame {
  return { type: 'cancel', ...fields, origin }
}

export function buildRedirectFrame(fields: Omit<RedirectFrame, 'type' | 'origin'>, origin: SendOrigin): RedirectFrame {
  return { type: 'redirect', ...fields, origin }
}

/**
 * The hand-over to the socket. A send that throws on an OPEN socket is a
 * local write failure (F-hh): reported to the caller as false, never thrown
 * past the send path, and recorded for the operator.
 */
export function handOver(connection: { send: (frame: ClientFrame) => boolean }, frame: ClientFrame): boolean {
  try {
    return connection.send(frame)
  } catch (err) {
    logDiagnostic('boundSendHandOverThrew', { type: frame.type, message: err instanceof Error ? err.message : String(err) })
    return false
  }
}

// ── Commands (4.7) ──────────────────────────────────────────────────────────

export interface CommandInput { // not-wire-format: a command at its capture event
  kind: CommandRecord['kind']
  target: string
  /** The draft key the command was typed in (typed commands) or the control chat. */
  originKey: string
  /** The typed command text; '' for Stop, Esc and tree stop. */
  text: string
  instruction?: string
  scope?: CancelFrame['scope']
  shown?: CancelFrame['shown']
}

function connectionOf(): { connection: unknown; generation: number | null } {
  const { connection } = useConnectionStore.getState()
  return { connection, generation: connection instanceof WsConnection ? connection.socketGeneration : null }
}

function putBackTyped(input: CommandInput, reason: string | null, quiet: boolean): void {
  if (!input.text) return
  if (quiet) {
    keepInDraft(input.originKey, input.text)
    return
  }
  restoreIntoDraft(input.originKey, { text: input.text, files: [], libraryPicks: [] }, reason)
  addUnsentItem({ kind: 'not_sent', key: canonical(input.originKey), text: input.text, files: [], libraryPicks: [], reason, agentId: null, workspaceId: null })
  if (canonical(input.originKey) === openDraftKey()) mirrorOpenDraft('restore')
}

/** A held typed command whose chat is no longer open at its flush (4.6.2). */
export function refuseHeldCommand(key: string, text: string): void {
  putBackTyped({ kind: 'redirect', target: key, originKey: key, text }, SEND_TEXT.switched, false)
}

/**
 * A held slash submit that turned out to be a message, flushed after the box
 * was edited (4.6.1): it goes out with the text frozen at its submit, and the
 * edit stays in the box as the newer draft. The workspace-entry gate keeps it
 * in its draft instead.
 */
export function sendHeldText(key: string, text: string): void {
  if (canonical(key) !== openDraftKey()) return refuseHeldCommand(key, text)
  if (blockSendForWorkspaceEntry('send')) return keepInDraft(key, text)
  void sendBound(captureForOpenKey('Held slash submit', canonical(key), { text, files: [], libraryPicks: [] }))
}

/** The redirect transport of the session composer (useSlashMenu's sendRedirectFrame). */
export function sendTypedRedirect(instruction: string, typed: { text: string; originKey: string }): boolean {
  const originKey = typed.originKey || openDraftKey()
  return sendCommand({ kind: 'redirect', target: canonical(originKey), originKey, text: typed.text, instruction })
}

/**
 * Creates the record and hands the command over. Returns true only when the
 * frame reached the socket; on false the typed text is back in its draft and
 * the target shows the not-stopped notice. Never retried automatically.
 */
export function sendCommand(input: CommandInput): boolean {
  const state = currentSendCapability()
  const { connection, generation } = connectionOf()
  if (state !== 'supported' || !connection) {
    putBackTyped(input, SEND_TEXT.notConnected, state === 'unsupported')
    establishNotStopped(input.target)
    return false
  }
  const origin = originForKey(input.originKey)
  const clientFrameId = generateId()
  const turnId = runningTurnId(useChatStore.getState().sessionsById[input.target])
  const record: CommandRecord = {
    clientFrameId, kind: input.kind, origin, originKey: canonical(input.originKey), target: input.target,
    text: input.text, connection, connectionGeneration: generation, turnId, ...originChatOf(input.originKey), state: 'sent',
  }
  setRecord(record)
  // #2043 HO-14: a new Stop or redirect replaces the last "nothing was stopped" answer.
  clearNothingStopped(input.target)
  const frame = input.kind === 'redirect'
    ? buildRedirectFrame({ session_id: input.target, instruction: input.instruction ?? '', client_frame_id: clientFrameId }, origin)
    : buildCancelFrame({
      session_id: input.target, client_frame_id: clientFrameId,
      ...(input.scope ? { scope: input.scope } : {}),
      ...(input.shown ? { shown: input.shown } : {}),
    }, origin)
  const ok = handOver(connection as { send: (frame: ClientFrame) => boolean }, frame)
  if (!ok) {
    dropRecord(clientFrameId)
    putBackTyped(input, SEND_TEXT.connFailed, false)
    establishNotStopped(input.target)
  }
  return ok
}

/** The workspace and agent of a command's origin: K's own, else the open chat's (typed commands come from the open chat). */
function originChatOf(originKey: string): Pick<CommandRecord, 'workspaceId' | 'agentId'> {
  const key = canonical(originKey)
  const newChat = isNewChatKey(key) ? useDraftStore.getState().newChats[key] : undefined
  if (newChat) return { workspaceId: newChat.workspaceId, agentId: newChat.agentId }
  return { workspaceId: useWorkspacesStore.getState().activeWorkspaceId, agentId: useSessionStore.getState().activeAgentId ?? null }
}

function setRecord(record: CommandRecord): void {
  useDraftStore.setState((s) => ({ commands: { ...s.commands, [record.clientFrameId]: record } }))
}

function dropRecord(id: string): CommandRecord | undefined {
  const record = useDraftStore.getState().commands[id]
  if (!record) return undefined
  useDraftStore.setState((s) => {
    const commands = { ...s.commands }
    delete commands[id]
    return { commands }
  })
  return record
}

// ── Frames (4.7, 4.8) ───────────────────────────────────────────────────────

type RefusalReason = Extract<ServerFrame, { type: 'send_refused' }>['reason']

/** 4.8: only origin_malformed / frame_malformed add the page-error line; wrong_chat adds none. */
const REFUSAL_REASON: Record<RefusalReason, string | null> = {
  wrong_chat: null,
  origin_malformed: SEND_TEXT.pageError,
  frame_malformed: SEND_TEXT.pageError,
  origin_unverified: SEND_TEXT.unverified,
}

function onSendRefused(frame: Extract<ServerFrame, { type: 'send_refused' }>): void {
  const known: string | null | undefined = REFUSAL_REASON[frame.reason]
  const reason = known === undefined ? SEND_TEXT.pageError : known
  if (frame.client_frame_id) {
    const record = dropRecord(frame.client_frame_id)
    if (record) {
      putBackTyped({ kind: record.kind, target: record.target, originKey: record.originKey, text: record.text }, reason, false)
      establishNotStopped(record.target)
      return
    }
  }
  const sent = frame.client_message_id ? sentMessages.get(frame.client_message_id) : undefined
  if (!sent) {
    logDiagnostic('boundSendRefusalUnmatched', { reason: frame.reason, refused: frame.refused_frame })
    return
  }
  sentMessages.delete(sent.submission.clientMessageId)
  useChatStore.getState().withdrawRefusedMessage(sent.submission.target, sent.submission.clientMessageId)
  restoreSubmission(sent.submission, reason, sent.files)
}

function onCommandReceived(frame: Extract<ServerFrame, { type: 'command_received' }>): void {
  const record = dropRecord(frame.client_frame_id)
  if (record?.kind === 'stop' || record?.kind === 'cancel') clearNotStopped(record.target)
}

/**
 * BR-12 deleted-chat recovery is PARKED (#1904): the generated ErrorFrame has
 * no `code`, so nothing on the wire sends this signal today. The read stays so
 * the parked BR-12 tests keep exercising the reducer until #1904 decides the
 * contract.
 */
function onConfirmedNotFound(sessionId: string): void {
  for (const [id, sent] of sentMessages) {
    if (sent.submission.target !== sessionId) continue
    sentMessages.delete(id)
    const key = keyOfOrigin(sent.submission.origin)
    addUnsentItem({
      kind: 'deleted', key, text: sent.submission.text, files: sent.files, libraryPicks: [...sent.submission.libraryPicks],
      reason: SEND_TEXT.upload404, agentId: sent.submission.agentId, workspaceId: sent.submission.workspaceId,
    })
  }
}

function reconcileTarget(sessionId: string, activeTurn: string | null): void {
  for (const record of Object.values(useDraftStore.getState().commands)) {
    if (record.state !== 'unconfirmed' || record.target !== sessionId) continue
    if (activeTurn !== null && (record.turnId === null || record.turnId === activeTurn)) {
      dropRecord(record.clientFrameId)
      establishNotStopped(sessionId)
    }
  }
}

function dropUnreconciled(sessionId: string): void {
  for (const record of Object.values(useDraftStore.getState().commands)) {
    if (record.state === 'unconfirmed' && record.target === sessionId) dropRecord(record.clientFrameId)
  }
}

/** Runs for every inbound frame before the reducer (store.ts::handleFrame). */
export function observeBoundSendFrame(frame: ServerFrame): void {
  switch (frame.type) {
    case 'send_refused':
      onSendRefused(frame)
      return
    case 'command_received':
      onCommandReceived(frame)
      return
    case 'session_state':
      if (frame.session_id) reconcileTarget(frame.session_id, frame.active_turn?.turn_id ?? null)
      return
    case 'catch_up_complete':
      if (frame.session_id) dropUnreconciled(frame.session_id)
      return
    case 'done':
      if (frame.session_id) {
        clearNotStopped(frame.session_id)
        // #2043 HO-14: whatever ended in the chat (a reply, a redirect's line) is newer than "nothing was stopped".
        clearNothingStopped(frame.session_id)
        forgetAssertedWorkspaceSend(frame.session_id)
      }
      return
    case 'turn_started':
      // #2043 HO-14: a turn running now makes "nothing was stopped" stale.
      clearNothingStopped(frame.session_id)
      return
    case 'message_status':
      // 4.4.3 "accepted send -> submission dropped": the server took the
      // message past its binding check, so no refusal can follow. A failed
      // status keeps the submission: Retry still needs its stored identity.
      if (frame.state !== 'failed') {
        sentMessages.delete(frame.client_message_id)
        forgetAssertedWorkspaceMessage(frame.client_message_id)
      }
      return
    case 'session_started':
      if (frame.client_message_id) {
        sentMessages.delete(frame.client_message_id)
        forgetAssertedWorkspaceMessage(frame.client_message_id)
      }
      return
    case 'error': {
      if (!frame.session_id) return
      // 4.7 / B-24: a message-scoped refusal (client_message_id, no
      // first_message_error) ends no turn, so it leaves the notice alone.
      if (!(frame.client_message_id && !frame.first_message_error)) clearNotStopped(frame.session_id)
      // Parked signal (#1904): the generated ErrorFrame has no `code`; nothing sends it today.
      if ((frame as { code?: unknown }).code === 'not_found') onConfirmedNotFound(frame.session_id)
      return
    }
    default:
  }
}

// ── Connection events (4.7 close row, 4.10 drain) ───────────────────────────

subscribeConnectionEvents((event) => {
  if (event.type === 'close') {
    for (const record of Object.values(useDraftStore.getState().commands)) {
      if (record.state !== 'sent' || record.connection !== event.connection || record.connectionGeneration !== event.generation) continue
      setRecord({ ...record, state: 'unconfirmed' })
      if (record.text) {
        addUnsentItem({ kind: 'uncertain', key: record.originKey, text: record.text, files: [], libraryPicks: [], reason: SEND_TEXT.uncertainLine, agentId: record.agentId, workspaceId: record.workspaceId })
      }
    }
    return
  }
  if (event.type === 'capability' && event.capability === 'supported' && useConnectionStore.getState().connection === event.connection && !openChatPrepares()) {
    useChatStore.getState().drainOutboundQueue()
  }
})

// B-23 (Q5 = A): drafts and unsent items live only as long as this page, so
// the browser is asked to warn before it is reloaded or closed while any exist.
// Browsers may still skip the warning; the help page says so.
if (typeof window !== 'undefined') {
  window.addEventListener('beforeunload', (event: BeforeUnloadEvent) => {
    const { outboundQueue, pendingDrainQueue } = useChatStore.getState()
    // A message that waits to be sent or still uploads its files lives in this page only too.
    if (!hasUnsavedInput() && outboundQueue.length === 0 && pendingDrainQueue.length === 0 && chains.size === 0) return
    event.preventDefault()
    event.returnValue = ''
  })
}

// signed-in-browsers-spec.md FR-097: a forced sign-out counts what it drops
// (numbers only) before the listener below clears it.
registerUnsentCounter(countUnsentForSignOut)

// Sign-out (4.4.3): drafts, items, records and the pipeline's own maps go together.
onSignOut(() => {
  resetDraftsForSignOut()
  resetBoundSendForSignOut()
})

/** Sign-out (4.4.3): pending creations and handed-over messages are forgotten. */
export function resetBoundSendForSignOut(): void {
  chains.clear()
  resetNewChatCreations()
  sentMessages.clear()
  forgetAllAssertedWorkspaceSends()
  useChatStore.setState({ outboundQueue: [], pendingDrainQueue: [], pendingFirstSend: null })
}

/** The open chat's typed text, written by a non-composer writer (slash adapter). */
export function writeOpenDraftText(text: string): void {
  const key = openDraftKey()
  if (key === NO_CHAT_KEY) return
  setDraftText(key, text)
  mirrorOpenDraft('slash-menu')
}
