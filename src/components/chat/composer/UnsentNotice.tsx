// #1428 step 2 (spec C r9, 4.7, 4.9, 4.10): the recovery region above the
// session composer.
//
// - The current-tab not-stopped notice ("Not stopped. Press Stop again."),
//   persistent, with Dismiss (4.7).
// - The version banner while the connection is `unsupported` (4.10).
// - The in-box line of the open draft that holds restored input (4.9).
// - The Unsent list: "Not sent" items from other chats, "May not have been
//   delivered" and "Deleted chat" items, the pending first message of a new
//   chat that is not open (4.11), and, while unsupported, every draft (Copy).
//
// Composition only: Callout, DisclosureRow, CalloutActions, Button,
// CopyButton and ConfirmDialog (spec 4.9, F-ff). No new control type.

import { useEffect, useRef, useState, useSyncExternalStore } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Callout, CalloutActions, CalloutDescription, CalloutTitle } from '@/components/ui/callout'
import { Button } from '@/components/ui/button'
import { CopyButton } from '@/components/ui/copy-button'
import { DisclosureRow } from '@/components/ui/disclosure-row'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { fetchAgents, fetchSessionDetail, fetchSessions, fetchWorkspaces, type Session } from '@/lib/api'
import { ApiError } from '@/lib/api-error'
import { ApiSchemaError } from '@/lib/api/http'
import { logDiagnostic } from '@/lib/telemetry'
import { sessionDisplayTitle } from '@/lib/nav/sessionDisplayTitle'
import { SEND_TEXT, currentSendCapability } from '@/lib/bound-send'
import { subscribeConnectionEvents } from '@/lib/ws'
import { useChatStore } from '@/store/chat'
import { useConnectionStore } from '@/store/connection'
import { useSessionStore } from '@/store/session'
import {
  canonical,
  clearNotStopped,
  discardDraftInput,
  discardUnsentItem,
  hasDraftInput,
  isNewChatKey,
  mergeRestoredText,
  mirrorOpenDraft,
  removeUnsentItem,
  updateDraft,
  useDraftStore,
  useDrafts,
  type UnsentItem,
} from '@/store/chat/drafts'
import { useOpenDraftKey } from './useSessionDraftBinding'
import { openNewChatItem, openSavedChat } from './openUnsentChat'
import { navigationIntentCurrent, supersedeNavigationIntent } from '@/store/session/workspaceEntryFlow'

type Action = 'open' | 'openAndSend' | 'copy' | 'discard' | 'move'

interface Row {
  id: string
  title: string
  text: string
  lines: string[]
  actions: Action[]
  item?: UnsentItem
  queued?: { id: string; key: string; workspaceId: string | null; agentId: string | null }
}

const NARROW_PX = 640
const UNTITLED = 'Untitled session'

function subscribeCapability(callback: () => void): () => void {
  const offEvents = subscribeConnectionEvents(callback)
  const offStore = useConnectionStore.subscribe(callback)
  return () => {
    offEvents()
    offStore()
  }
}

/** The store connection's send state, re-read on every socket event. */
export function useSendState(): ReturnType<typeof currentSendCapability> {
  return useSyncExternalStore(subscribeCapability, currentSendCapability, currentSendCapability)
}

function useNarrow(): boolean {
  const [narrow, setNarrow] = useState(() => typeof window !== 'undefined' && window.innerWidth < NARROW_PX)
  useEffect(() => {
    const onResize = () => setNarrow(window.innerWidth < NARROW_PX)
    window.addEventListener('resize', onResize)
    return () => window.removeEventListener('resize', onResize)
  }, [])
  return narrow
}

function preview(text: string): string {
  return text.length > 80 ? `${text.slice(0, 80)}…` : text
}

function useNames() {
  const { data: agents = [] } = useQuery({ queryKey: ['agents'], queryFn: fetchAgents, staleTime: 30_000 })
  const { data: workspaces = [] } = useQuery({ queryKey: ['workspaces'], queryFn: () => fetchWorkspaces(), staleTime: 30_000 })
  const { data: sessions = [] } = useQuery({ queryKey: ['sessions'], queryFn: () => fetchSessions(), staleTime: 15_000 })
  return {
    agent: (id: string | null) => agents.find((a) => a.id === id)?.name ?? id ?? 'the agent',
    workspace: (id: string | null) => workspaces.find((w) => w.id === id)?.name ?? id ?? 'this workspace',
    // The sidebar's name for the chat: a main chat has no stored title of its own,
    // an untitled or unlisted one reads "Untitled session" (Defect 3, SessionRow.tsx).
    chat: (id: string) => {
      const session = sessions.find((s) => s.id === id)
      if (!session) return UNTITLED
      const agentName = agents.find((a) => a.id === session.agent_id)?.name
      return sessionDisplayTitle(session, agentName, UNTITLED, session.agent_id) ?? UNTITLED
    },
    sessionOf: (id: string) => sessions.find((s) => s.id === id),
  }
}

function useRows(openKey: string, unsupported: boolean): Row[] {
  const unsent = useDrafts((s) => s.unsent)
  const drafts = useDrafts((s) => s.drafts)
  const newChats = useDrafts((s) => s.newChats)
  const pending = useChatStore((s) => s.pendingFirstSend)
  const outbound = useChatStore((s) => s.outboundQueue)
  const held = useChatStore((s) => s.pendingDrainQueue)
  const names = useNames()
  const rows: Row[] = []
  for (const item of unsent) {
    const key = canonical(item.key)
    const chatName = isNewChatKey(key) ? `New chat with ${names.agent(item.agentId)} in ${names.workspace(item.workspaceId)}` : names.chat(key)
    if (item.kind === 'uncertain') {
      // Spec 4.7 close row / 4.9: the item names its origin chat; it is listed in every chat.
      // Chief ruling 2026-11-19: Open leads back to that chat (Defect 3).
      rows.push({ id: item.id, title: 'May not have been delivered', text: item.text, lines: [chatName, SEND_TEXT.uncertainLine], actions: ['open', 'copy', 'discard'], item })
    } else if (item.kind === 'deleted') {
      rows.push({ id: item.id, title: 'Deleted chat', text: item.text, lines: [SEND_TEXT.upload404], actions: ['copy', 'discard', 'move'], item })
    } else if (key !== openKey) {
      const title = chatName
      rows.push({ id: item.id, title, text: item.text, lines: item.reason ? [item.reason] : [], actions: ['open', 'copy', 'discard'], item })
    }
  }
  const pendingKey = pending?.payload.origin?.new_chat_key
  if (pending && pendingKey && canonical(pendingKey) !== openKey) {
    const info = newChats[pendingKey]
    const agentName = names.agent(info?.agentId ?? pending.payload.agent_id ?? null)
    const unsaved = pending.status === 'unconfirmed' || pending.status === 'not_saved' || pending.status === 'check_failed'
    rows.push({
      id: `first-send-${pending.clientMessageId}`,
      title: unsaved ? `New chat with ${agentName}, not saved yet` : `New chat with ${agentName} in ${names.workspace(info?.workspaceId ?? pending.workspaceId)}`,
      text: pending.payload.content,
      lines: [],
      actions: unsaved ? ['openAndSend', 'copy', 'discard'] : ['open', 'copy', 'discard'],
    })
  }
  // 4.11 / UAT-16: a first message for K queued while the socket was down is
  // held in the queue (never sent while K is not open); it is listed here.
  for (const queued of [...held, ...outbound]) {
    if (typeof queued === 'string' || queued.submission?.origin.kind !== 'new_chat') continue
    const sub = queued.submission
    const key = canonical(sub.origin.new_chat_key ?? null)
    if (key === openKey) continue
    rows.push({
      id: `queued-${queued.id}`,
      title: `New chat with ${names.agent(sub.agentId)}, not saved yet`,
      text: queued.content,
      lines: [],
      actions: ['openAndSend', 'copy', 'discard'],
      queued: { id: queued.id, key, workspaceId: sub.workspaceId, agentId: sub.agentId },
    })
  }
  if (unsupported) {
    for (const [key, draft] of Object.entries(drafts)) {
      if (!hasDraftInput(draft)) continue
      rows.push({ id: `draft-${key}`, title: isNewChatKey(key) ? 'New chat' : names.chat(key), text: draft.text, lines: [], actions: ['copy'] })
    }
  }
  return rows
}

/** What Open on a saved chat's item is doing: checking the chat, or why it failed (spec 4.9). */
type OpenState = { status: 'loading' } | { status: 'failed'; message: string } // not-wire-format: per-row UI state

/** Spec 4.9 / #1936: the inline Open failure, by what was observed. Neutral voice (outside a chat). */
const OPEN_FAILED_TEXT = {
  deleted: 'This chat no longer exists. Copy the text, or discard it.',
  unreachable: 'This chat could not be opened: the server could not be reached. Try again.',
  refused: 'This chat could not be opened: the server answered with an error. Try again.',
  notConnected: 'This chat could not be opened: not connected. Try again when connected.',
  signedOut: 'This chat could not be opened: sign-in has expired. Sign in again, then open this item.',
  forbidden: 'This chat could not be opened: this account may not open it. Copy the text, or discard it.',
  busy: 'This chat could not be opened: the server is busy. Try again in a moment.',
  unexpected: 'This chat could not be opened: the server sent an answer this app could not read. Try again.',
} as const

/** 429 with a known wait: says how long to wait (SFH-5). */
function busyText(retryAfterMs: number | undefined): string {
  if (typeof retryAfterMs !== 'number' || retryAfterMs <= 0) return OPEN_FAILED_TEXT.busy
  const seconds = Math.ceil(retryAfterMs / 1000)
  return `This chat could not be opened: the server is busy. Try again in ${seconds} ${seconds === 1 ? 'second' : 'seconds'}.`
}

/**
 * SFH-5: the Open check's failure by what was observed, so the person gets
 * the recovery that fits (sign in again, wait, copy) instead of one generic
 * line. Every failure except a deleted chat is logged with its kind and
 * status, never with chat content.
 */
function openFailureText(error: unknown, chatId: string): string {
  if (error instanceof ApiError) {
    if (error.status === 404) return OPEN_FAILED_TEXT.deleted
    const kind = error.status === 0 ? 'unreachable'
      : error.status === 401 ? 'signedOut'
      : error.status === 403 ? 'forbidden'
      : error.status === 429 ? 'busy'
      : 'refused'
    logDiagnostic('unsentOpenCheckFailed', { kind, status: error.status, code: error.code ?? null, chatId })
    if (kind === 'busy') return busyText(error.retryAfterMs)
    return OPEN_FAILED_TEXT[kind]
  }
  const kind = error instanceof ApiSchemaError ? 'schema' : 'unexpected'
  logDiagnostic('unsentOpenCheckFailed', {
    kind,
    status: null,
    errorName: error instanceof Error ? error.name : typeof error,
    endpoint: error instanceof ApiSchemaError ? error.endpoint : null,
    chatId,
  })
  return OPEN_FAILED_TEXT.unexpected
}

/** #1936: why Open did not open the chat, on its own line under the buttons, announced once. */
function OpenFailure({ message }: { message: string | null }) {
  if (!message) return null
  return <CalloutDescription role="alert" className="basis-full text-[var(--color-error)]">{message}</CalloutDescription>
}

function failureOf(state: OpenState | undefined): string | null {
  return state?.status === 'failed' ? state.message : null
}

/**
 * Open on a new-chat row or a queued first message: re-enters K in K's own
 * workspace (#1930). Synchronous, nothing to check on the server: K has no
 * saved chat yet.
 */
function openNewChatRow(row: Row): void {
  const pending = useChatStore.getState().pendingFirstSend
  if (row.queued) {
    // 4.11: re-enter K with its original workspace and agent; the queue then drains it.
    openNewChatItem({ key: row.queued.key, workspaceId: row.queued.workspaceId, agentId: row.queued.agentId })
    useChatStore.getState().drainOutboundQueue()
    return
  }
  if (!row.item) {
    const key = pending?.payload.origin?.new_chat_key
    if (!pending || !key) return
    const info = useChatStore.getState().draftState.newChats[key]
    const agentId = info?.agentId ?? pending.payload.agent_id ?? null
    openNewChatItem({ key, workspaceId: info?.workspaceId ?? pending.workspaceId, agentId })
    if (row.actions.includes('openAndSend')) {
      // 4.11: re-enter K with its original workspace and agent; the send then runs.
      useSessionStore.getState().setActiveSession('__pending', agentId ?? undefined)
      useChatStore.getState().retryFirstSend()
    }
    return
  }
  const key = canonical(row.item.key)
  const info = useChatStore.getState().draftState.newChats[key]
  openNewChatItem({ key, workspaceId: info?.workspaceId ?? row.item.workspaceId, agentId: info?.agentId ?? row.item.agentId })
}

/** A saved chat's row: its key, when the row names one; null for every new-chat row. */
function savedChatKey(row: Row): string | null {
  if (row.queued || !row.item) return null
  const key = canonical(row.item.key)
  return isNewChatKey(key) ? null : key
}

/**
 * #1936 (spec 4.9): Open on a saved chat's item first checks that the chat
 * still exists, so a deleted chat shows its inline failure on the item (which
 * is kept) instead of an error inside a chat that is gone. Then it attaches
 * and navigates. The person may choose something else while the check runs
 * (another chat, another Open, Discard): the Open is then dropped and changes
 * nothing, because it is no longer the newest navigation intent or its item
 * is gone (#1936 review).
 */
type SavedOpenResult = { kind: 'opened' } | { kind: 'failed'; message: string } | { kind: 'superseded' }

async function openSavedChatRow(row: Row & { item: UnsentItem }, key: string, sessionOf: (id: string) => Session | undefined): Promise<SavedOpenResult> {
  const intent = supersedeNavigationIntent()
  const itemId = row.item.id
  const stillWanted = () => navigationIntentCurrent(intent) && useDraftStore.getState().unsent.some((item) => item.id === itemId)
  let detail: Awaited<ReturnType<typeof fetchSessionDetail>>
  try {
    detail = await fetchSessionDetail(key)
  } catch (error) {
    if (!stillWanted()) return { kind: 'superseded' }
    return { kind: 'failed', message: openFailureText(error, key) }
  }
  if (!stillWanted()) return { kind: 'superseded' }
  const saved = detail.session ?? sessionOf(key)
  const opened = openSavedChat({
    sessionId: key,
    workspaceId: saved?.workspace_id ?? row.item.workspaceId ?? null,
    type: saved?.type,
    title: saved?.title,
  }, row.item.agentId ?? useSessionStore.getState().activeAgentId ?? undefined)
  return opened ? { kind: 'opened' } : { kind: 'failed', message: OPEN_FAILED_TEXT.notConnected }
}

function discardRow(row: Row): void {
  if (row.queued) {
    useChatStore.getState().discardQueuedMessage(row.queued.id)
    return
  }
  if (row.item) {
    discardUnsentItem(row.item.id)
    return
  }
  useChatStore.getState().abandonPendingFirstSend()
}

function moveHere(row: Row, openKey: string): void {
  if (!row.item) return
  updateDraft(openKey, (draft) => ({ ...draft, text: mergeRestoredText(row.item?.text ?? '', draft.text) }))
  removeUnsentItem(row.item.id)
  mirrorOpenDraft('restore')
}

const ACTION_LABEL: Record<Exclude<Action, 'copy'>, string> = {
  open: 'Open',
  openAndSend: 'Open and send',
  discard: 'Discard',
  move: 'Move text here',
}

export function UnsentNotice({ focusComposer }: { focusComposer: () => void }) {
  const openKey = useOpenDraftKey()
  const state = useSendState()
  const unsupported = state === 'unsupported'
  const notStopped = useDrafts((s) => !!s.notStopped[openKey])
  const recovery = useDrafts((s) => s.drafts[openKey]?.recovery)
  const rows = useRows(openKey, unsupported)
  const { sessionOf } = useNames()
  const narrow = useNarrow()
  const [expanded, setExpanded] = useState(false)
  const [discarding, setDiscarding] = useState<Row | null>(null)
  const [focusAfter, setFocusAfter] = useState<string | null>(null)
  const [openStates, setOpenStates] = useState<Record<string, OpenState>>({})
  const firstAction = useRef(new Map<string, HTMLElement | null>())
  const toggleRef = useRef<HTMLButtonElement | null>(null)

  useEffect(() => {
    if (focusAfter === null) return
    setFocusAfter(null)
    if (focusAfter === 'composer') focusComposer()
    else if (focusAfter === 'toggle') toggleRef.current?.focus()
    else {
      const el = firstAction.current.get(focusAfter)
      const target = el?.matches('button') ? el : el?.querySelector('button')
      target?.focus()
    }
  }, [focusAfter, focusComposer])

  const shown = expanded ? rows : narrow ? [] : rows.slice(-1)

  function confirmDiscard(): void {
    const row = discarding
    setDiscarding(null)
    if (!row) return
    const index = rows.findIndex((r) => r.id === row.id)
    const successor = rows[index + 1] ?? rows[index - 1]
    discardRow(row)
    // 4.9 focus: next item's first action, else previous, else the toggle, else the composer.
    setFocusAfter(successor ? (shown.some((r) => r.id === successor.id) || expanded ? successor.id : 'toggle') : 'composer')
  }

  function setOpenState(rowId: string, state: OpenState | null): void {
    setOpenStates((current) => {
      const next = { ...current }
      if (state) next[rowId] = state
      else delete next[rowId]
      return next
    })
  }

  async function openFromRow(row: Row): Promise<void> {
    const key = savedChatKey(row)
    if (key === null || !row.item) {
      openNewChatRow(row)
      focusComposer()
      return
    }
    // Spec 4.9: loading disables Open with "Loading…"; a failure keeps the item with an inline error.
    setOpenState(row.id, { status: 'loading' })
    const result = await openSavedChatRow(row as Row & { item: UnsentItem }, key, sessionOf)
    if (result.kind === 'failed') {
      setOpenState(row.id, { status: 'failed', message: result.message })
      return
    }
    setOpenState(row.id, null)
    if (result.kind === 'opened') focusComposer()
  }

  function renderAction(row: Row, action: Action, first: boolean) {
    const ref = first ? (el: HTMLElement | null) => { firstAction.current.set(row.id, el) } : undefined
    if (action === 'copy') {
      return (
        <span key="copy" ref={ref}>
          <CopyButton value={row.text} label="Copy" />
        </span>
      )
    }
    const loading = action === 'open' && openStates[row.id]?.status === 'loading'
    const onClick = action === 'discard'
      ? () => setDiscarding(row)
      : action === 'move'
        ? () => moveHere(row, openKey)
        : () => { void openFromRow(row) }
    return (
      <Button key={action} ref={ref as never} size="sm" variant={action === 'discard' ? 'ghost' : 'outline'} disabled={loading} onClick={onClick}>
        {loading ? 'Loading…' : ACTION_LABEL[action]}
      </Button>
    )
  }

  return (
    // Spec 4.9: the region is role="status" (implicitly aria-live="polite"). No
    // explicit aria-live attribute: the modal Discard confirm hides the page
    // behind it, and an [aria-live] element is exempt from that hiding.
    <div role="status" className="flex flex-col gap-[var(--space-1)] empty:hidden" data-testid="unsent-notice">
      {unsupported && (
        <Callout variant="warning">
          <CalloutDescription>{SEND_TEXT.unsupportedBanner}</CalloutDescription>
        </Callout>
      )}
      {notStopped && (
        // Spec 4.7 / B-24: a persistent status above the box, never an alert or a toast.
        <Callout variant="warning" role="status">
          <CalloutDescription>{SEND_TEXT.notStopped}</CalloutDescription>
          <CalloutActions>
            <Button size="sm" variant="ghost" onClick={() => clearNotStopped(openKey)}>Dismiss</Button>
          </CalloutActions>
        </Callout>
      )}
      {recovery && (
        <Callout variant="info">
          {recovery.reason && <CalloutDescription>{recovery.reason}</CalloutDescription>}
          <CalloutDescription>{SEND_TEXT.restoredLine}</CalloutDescription>
          <CalloutActions>
            <Button
              size="sm"
              variant="ghost"
              onClick={() => {
                discardDraftInput(openKey)
                mirrorOpenDraft('restore')
              }}
            >
              Discard
            </Button>
          </CalloutActions>
        </Callout>
      )}
      {rows.length > 0 && (
        <div className="flex flex-col gap-[var(--space-1)]">
          <DisclosureRow ref={toggleRef} expanded={expanded} onExpandedChange={setExpanded} expandable>
            <span>{`${rows.length} not sent`}</span>
          </DisclosureRow>
          {shown.map((row) => (
            <Callout key={row.id} variant="info" icon={false}>
              <CalloutTitle>{row.title}</CalloutTitle>
              {row.text && <CalloutDescription>{preview(row.text)}</CalloutDescription>}
              {row.lines.map((line) => <CalloutDescription key={line}>{line}</CalloutDescription>)}
              <CalloutActions className="flex-wrap">
                {row.actions.map((action, i) => renderAction(row, action, i === 0))}
              </CalloutActions>
              <OpenFailure message={failureOf(openStates[row.id])} />
            </Callout>
          ))}
        </div>
      )}
      <ConfirmDialog
        open={discarding !== null}
        onOpenChange={(open) => { if (!open) setDiscarding(null) }}
        title="Discard this text?"
        description="The text and files of this item are removed from this page. This cannot be undone."
        confirmLabel="Discard"
        destructive
        onConfirm={confirmDiscard}
      />
    </div>
  )
}
