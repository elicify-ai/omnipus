// #1428 step 2 (spec C r9, 4.4.3): the per-chat draft store.
//
// The store owns what the person typed and attached for each chat, keyed by
// the canonical chat key (a saved chat's id, or the new-chat key K of a "no
// chat yet" screen; an alias K -> S is written once when S is created for K).
// The session composer mirrors the open draft into the assistant-ui runtime;
// it never reads the runtime back as the source of truth (spec 4.5).
//
// It also holds the recovery state of spec 4.7-4.9 (the "not sent" and
// "may not have been delivered" items, the current-tab not-stopped notices
// and the typed command records) and the auth generation that a sign-out
// advances. Page lifetime only (Q5 = A): nothing here is persisted.

import { useSessionStore } from '@/store/session'
import type { SendOrigin } from '@/lib/api/generated/asyncapi-types'
import { readSessionModelChoice } from '@/store/chat/model-choice'
import type { UseBoundStore, StoreApi } from 'zustand'
import type { ChatStore } from '@/store/chat/types'
import { NO_CHAT_KEY, initialDraftState } from '@/store/chat/draft-state'
import type { Draft, DraftFile, DraftState, LibraryPick, NewChatInfo, RecoveredAsk, UnsentItem } from '@/store/chat/draft-state'

export * from '@/store/chat/draft-state'

type DraftPatch = Partial<DraftState> | ((state: DraftState) => Partial<DraftState>)

/**
 * The chat store that holds the draft state. The chat store binds itself
 * here once it is created (store.ts), so this module never imports the
 * store at load time: the session store reaches this module through
 * newChatKey.ts, and an import of the chat store from here would load the
 * chat store in the middle of the session store's own load.
 */
let host: UseBoundStore<StoreApi<ChatStore>> | null = null

export function bindDraftHost(store: UseBoundStore<StoreApi<ChatStore>>): void {
  host = store
}

function chat(): UseBoundStore<StoreApi<ChatStore>> {
  if (!host) throw new Error('drafts: the chat store has not bound the draft state yet')
  return host
}

/** Reader/writer of the draft state held in the chat store (page lifetime). */
export const useDraftStore = {
  getState: (): DraftState => chat().getState().draftState,
  setState: (patch: DraftPatch, replace = false): void => {
    chat().setState((state) => {
      const next = typeof patch === 'function' ? patch(state.draftState) : patch
      return { draftState: replace ? (next as DraftState) : { ...state.draftState, ...next } }
    })
  },
}

/** React subscription to a slice of the draft state. */
export function useDrafts<T>(selector: (state: DraftState) => T): T {
  return chat()((state) => selector(state.draftState))
}

const EMPTY_DRAFT: Draft = Object.freeze({ text: '', files: [], libraryPicks: [], updatedAt: 0, workspaceId: null }) as Draft

/** The canonical key: a K that has a created chat resolves to that chat. */
export function canonical(key: string | null | undefined): string {
  if (!key) return NO_CHAT_KEY
  return useDraftStore.getState().aliasByKey[key] ?? key
}

/** The key of the chat the person is looking at (spec 4.4.1). */
export function openChatKey(): string | null {
  const { activeSessionId, newChatKey } = useSessionStore.getState()
  if (activeSessionId && activeSessionId !== '__pending') return activeSessionId
  return newChatKey ?? null
}

/** The open chat's canonical draft key (never null; see NO_CHAT_KEY). */
export function openDraftKey(): string {
  return canonical(openChatKey())
}

/** A draft by (canonical) key. Missing drafts read as empty (A8). */
export function getDraft(key: string): Draft {
  return useDraftStore.getState().drafts[canonical(key)] ?? EMPTY_DRAFT
}

export function isDraftEmpty(draft: Draft | undefined): boolean {
  return !draft || (draft.text.length === 0 && draft.files.length === 0 && draft.libraryPicks.length === 0 && !draft.recovery)
}

/** The line that keys a recovered ask: its `File: <path>` line
 *  (composeAskMessage), else its first line. */
function askFileLine(text: string): string {
  const lines = text.split('\n')
  return lines.find((line) => line.startsWith('File: ')) ?? lines[0] ?? ''
}

/** The draft's recovered asks plus one for `text`, when it asserts a workspace. */
export function withRecoveredAsk(draft: Draft, text: string, workspaceId: string | undefined): { recoveredAsks?: RecoveredAsk[] } {
  const asks = draft.recoveredAsks ?? []
  // The same ask recovered again is one ask, not two.
  if (!workspaceId || asks.some((ask) => ask.workspaceId === workspaceId && ask.text === text)) {
    return draft.recoveredAsks ? { recoveredAsks: draft.recoveredAsks } : {}
  }
  return { recoveredAsks: [...asks, { workspaceId, fileLine: askFileLine(text), text }] }
}

/** Keeps the recovered asks whose File line is still a line of the text, and
 *  the one workspace they assert (none when they name two or more). A File
 *  line that is in the box N times keeps at most N asks, first those whose
 *  recovered text is still whole in the box. */
function withCountingAsks(draft: Draft): Draft {
  if (!draft.recoveredAsks && draft.assertedWorkspaceId === undefined) return draft
  const left = new Map<string, number>()
  for (const line of draft.text.split('\n')) left.set(line, (left.get(line) ?? 0) + 1)
  const all = draft.recoveredAsks ?? []
  const kept = new Set<RecoveredAsk>()
  const whole = (ask: RecoveredAsk) => draft.text.includes(ask.text)
  for (const ask of [...all.filter(whole), ...all.filter((ask) => !whole(ask))]) {
    const n = left.get(ask.fileLine) ?? 0
    if (ask.fileLine === '' || n === 0) continue
    left.set(ask.fileLine, n - 1)
    kept.add(ask)
  }
  // Word-for-word identical asks from different workspaces cannot be told
  // apart: while one copy is in the box, all of them count (CA 05:47Z, fix B),
  // so Send refuses instead of guessing a workspace.
  for (const ask of all) {
    if ([...kept].some((have) => have.text === ask.text && have.workspaceId !== ask.workspaceId)) kept.add(ask)
  }
  // A File line held only by an edited ask (no longer whole) could be the
  // edited copy of any ask from another workspace with the same File line:
  // all of them count, so Send refuses instead of guessing (cr R5-A).
  for (const ask of all) {
    if ([...kept].some((have) => !whole(have) && have.fileLine === ask.fileLine && have.workspaceId !== ask.workspaceId)) kept.add(ask)
  }
  const asks = all.filter((ask) => kept.has(ask))
  const next: Draft = { ...draft }
  delete next.recoveredAsks
  delete next.assertedWorkspaceId
  if (asks.length === 0) return next
  next.recoveredAsks = asks
  if (new Set(asks.map((ask) => ask.workspaceId)).size === 1) next.assertedWorkspaceId = asks[0].workspaceId
  return next
}

/** The box holds recovered asks about files in two or more workspaces. */
export function draftNamesTwoWorkspaces(draft: Draft): boolean {
  return (draft.recoveredAsks?.length ?? 0) > 0 && draft.assertedWorkspaceId === undefined
}

/** Writes one draft; empty drafts are deleted (4.4.3). */
export function updateDraft(key: string, update: (draft: Draft) => Draft): void {
  const k = canonical(key)
  useDraftStore.setState((state) => {
    const next = withCountingAsks(update(state.drafts[k] ?? { ...EMPTY_DRAFT, workspaceId: state.newChats[k]?.workspaceId ?? null }))
    const drafts = { ...state.drafts }
    if (isDraftEmpty(next)) delete drafts[k]
    else drafts[k] = { ...next, updatedAt: Date.now() }
    return { drafts }
  })
}

export function setDraftText(key: string, text: string): void {
  if (getDraft(key).text === text) return
  updateDraft(key, (draft) => ({ ...draft, text }))
}

export function addDraftFiles(key: string, files: File[]): void {
  if (files.length === 0) return
  updateDraft(key, (draft) => ({
    ...draft,
    files: [...draft.files, ...files.map((file) => ({ kind: 'local' as const, id: newLocalId(), file }))],
  }))
}

export function removeDraftFile(key: string, id: string): void {
  updateDraft(key, (draft) => ({ ...draft, files: draft.files.filter((file) => file.id !== id) }))
}

export function addLibraryPick(key: string, pick: Omit<LibraryPick, 'id'>): string {
  const id = `lib-${newLocalId()}`
  updateDraft(key, (draft) => ({ ...draft, libraryPicks: [...draft.libraryPicks, { id, ...pick }] }))
  return id
}

export function removeLibraryPick(key: string, id: string): void {
  updateDraft(key, (draft) => ({ ...draft, libraryPicks: draft.libraryPicks.filter((pick) => pick.id !== id) }))
}

export function clearLibraryPicks(key: string): void {
  if (getDraft(key).libraryPicks.length === 0) return
  updateDraft(key, (draft) => ({ ...draft, libraryPicks: [] }))
}

/** Clears the recovery line of a draft (the in-box Discard keeps nothing). */
export function clearDraftRecovery(key: string): void {
  if (!getDraft(key).recovery) return
  updateDraft(key, (draft) => ({ ...draft, recovery: undefined }))
}

let localIdCounter = 0
function newLocalId(): string {
  localIdCounter += 1
  return `f${Date.now().toString(36)}${localIdCounter}`
}

/** Merge rule of BR-7b: restored text first, then the newer text; identical text once. */
export function mergeRestoredText(restored: string, existing: string): string {
  if (!restored) return existing
  if (!existing || existing === restored) return restored
  if (existing.startsWith(`${restored}\n`)) return existing
  return `${restored}\n${existing}`
}

function sameFile(a: DraftFile, b: DraftFile): boolean {
  if (a.id === b.id) return true
  if (a.kind === 'local' && b.kind === 'local') return a.file === b.file
  if (a.kind === 'uploaded' && b.kind === 'uploaded') return a.ref === b.ref
  return false
}

/** Restored files first, then the draft's own; a file that is in both stays once. */
function mergeRestoredFiles(restored: DraftFile[], existing: DraftFile[]): DraftFile[] {
  return [...restored.filter((file) => !existing.some((have) => sameFile(have, file))), ...existing]
}

/** #1832: puts the text and files of a "Deleted chat" row into another chat's draft. */
export function moveIntoDraft(key: string, text: string, files: DraftFile[]): void {
  updateDraft(key, (draft) => ({
    ...draft,
    text: mergeRestoredText(text, draft.text),
    files: mergeRestoredFiles(files, draft.files),
  }))
}

/**
 * Restores input into its origin draft once (spec 4.8, BR-7b). A deleted chat
 * has no box any more: there the Unsent item the callers add keeps the input.
 */
export function restoreIntoDraft(
  key: string,
  input: { text: string; files: DraftFile[]; libraryPicks: LibraryPick[]; assertedWorkspaceId?: string },
  reason: string | null,
): void {
  if (isChatDeleted(key)) return
  updateDraft(key, (draft) => ({
    ...draft,
    ...withRecoveredAsk(draft, input.text, input.assertedWorkspaceId),
    text: mergeRestoredText(input.text, draft.text),
    files: mergeRestoredFiles(input.files, draft.files),
    libraryPicks: [
      ...input.libraryPicks.filter((pick) => !draft.libraryPicks.some((have) => have.ref === pick.ref)),
      ...draft.libraryPicks,
    ],
    recovery: { reason },
  }))
}

// ── Runtime mirror (spec 4.5 rule 6) ────────────────────────────────────────

export type MirrorReason = 'key-transition' | 'submit-clear' | 'mount-sync' | 'slash-menu' | 'restore'
type MirrorWriter = (text: string, reason: MirrorReason) => void
let mirrorWriter: MirrorWriter | null = null

/** The mounted session composer registers the one runtime text writer. */
export function setDraftMirror(writer: MirrorWriter | null): void {
  mirrorWriter = writer
}

/** Writes the open draft's text into the composer runtime, and nothing else. */
export function mirrorOpenDraft(reason: MirrorReason): void {
  mirrorWriter?.(getDraft(openDraftKey()).text, reason)
}

/** Puts refused text back into the composer when no draft key exists to hold it. */
export function mirrorText(text: string): void {
  mirrorWriter?.(text, 'restore')
}

// ── Keys and aliases ────────────────────────────────────────────────────────

export function registerNewChat(key: string, info: Omit<NewChatInfo, 'choice'>): void {
  // Opening an unsaved new chat again keeps the choice made in it.
  useDraftStore.setState((state) => ({ newChats: { ...state.newChats, [key]: { ...info, choice: state.newChats[key]?.choice } } }))
}

/** The person's model or effort choice in one chat, saved or not, by its key. */
export function readChatChoice(key: string): ReturnType<typeof readSessionModelChoice> {
  const own = canonical(key)
  const newChat = useDraftStore.getState().newChats[own]
  if (newChat) return { choice: newChat.choice ?? null }
  return own === NO_CHAT_KEY ? { choice: null } : readSessionModelChoice(own)
}

export function isNewChatKey(key: string): boolean {
  return key in useDraftStore.getState().newChats
}

/** Write-once alias K -> S; K's draft moves to S (4.4.1). */
export function aliasNewChat(key: string, sessionId: string): void {
  const state = useDraftStore.getState()
  if (state.aliasByKey[key] || key === sessionId) return
  const moving = state.drafts[key]
  useDraftStore.setState((s) => {
    const drafts = { ...s.drafts }
    delete drafts[key]
    return {
      aliasByKey: { ...s.aliasByKey, [key]: sessionId },
      keyBySession: { ...s.keyBySession, [sessionId]: key },
      drafts,
      unsent: s.unsent.map((item) => (item.key === key ? { ...item, key: sessionId } : item)),
    }
  })
  if (moving) restoreMoved(sessionId, moving)
}

function restoreMoved(sessionId: string, moving: Draft): void {
  updateDraft(sessionId, (draft) => ({
    ...draft,
    text: mergeRestoredText(moving.text, draft.text),
    files: [...moving.files, ...draft.files],
    libraryPicks: [...moving.libraryPicks, ...draft.libraryPicks],
    recovery: moving.recovery ?? draft.recovery,
    ...(moving.recoveredAsks ? { recoveredAsks: [...moving.recoveredAsks, ...(draft.recoveredAsks ?? [])] } : {}),
  }))
}

/** The origin a submission from this (open) key carries (spec 4.2, 4.6.1). */
export function originForKey(key: string): SendOrigin {
  const state = useDraftStore.getState()
  if (key in state.newChats) return { kind: 'new_chat', new_chat_key: key }
  const k = state.keyBySession[key]
  if (k) return { kind: 'new_chat', new_chat_key: k }
  return { kind: 'chat', session_id: key }
}

/** The canonical draft key an origin belongs to. */
export function keyOfOrigin(origin: SendOrigin): string {
  if (origin.kind === 'new_chat') return canonical(origin.new_chat_key ?? null)
  return canonical(origin.session_id ?? null)
}

// ── Unsent items ────────────────────────────────────────────────────────────

let itemCounter = 0

export function addUnsentItem(item: Omit<UnsentItem, 'id' | 'createdAt'>): string {
  itemCounter += 1
  const id = `unsent-${itemCounter}`
  // #1832: input that comes back after its chat was deleted has no chat to open.
  const kind = isChatDeleted(item.key) ? 'deleted' : item.kind
  useDraftStore.setState((state) => ({ unsent: [...state.unsent, { ...item, kind, id, createdAt: Date.now() }] }))
  return id
}

export function removeUnsentItem(id: string): void {
  useDraftStore.setState((state) => ({ unsent: state.unsent.filter((item) => item.id !== id) }))
}

/** #1832: true when the chat this key belongs to was deleted from this page. */
export function isChatDeleted(key: string): boolean {
  return !!useDraftStore.getState().deletedChats[canonical(key)]
}

/**
 * #1832: chat `sessionId` was deleted (the delete succeeded). Its "Not sent"
 * rows become the existing kind 'deleted' — they show as "Deleted chat" with
 * Copy / Discard / Move text here and keep no Open button to a chat that is
 * gone. The text itself stays. Rows of other chats are untouched.
 */
export function markChatUnsentDeleted(sessionId: string): void {
  keepBoxOfDeletedChat(sessionId)
  useDraftStore.setState((state) => ({
    deletedChats: { ...state.deletedChats, [sessionId]: true },
    unsent: state.unsent.map((item) => (canonical(item.key) === sessionId ? { ...item, kind: 'deleted' } : item)),
  }))
}

/**
 * #1832 (spec rule 5): the message box of a deleted chat.
 * Left behind, its draft would be shown nowhere and still make the browser
 * warn before leaving. What it holds beyond the chat's restored "Not sent"
 * rows becomes a "Deleted chat" row; text a person wrote is never dropped silently.
 */
function keepBoxOfDeletedChat(sessionId: string): void {
  const { drafts, unsent } = useDraftStore.getState()
  const draft = drafts[sessionId]
  if (!draft) return
  const rest = unsent
    .filter((item) => item.kind === 'not_sent' && canonical(item.key) === sessionId)
    .reduce(withoutRestoredItem, draft)
  useDraftStore.setState((state) => {
    const kept = { ...state.drafts }
    delete kept[sessionId]
    return { drafts: kept }
  })
  if (!hasDraftInput(rest)) return
  addUnsentItem({
    kind: 'deleted', key: sessionId, text: rest.text, files: rest.files, libraryPicks: rest.libraryPicks,
    reason: null, agentId: null, workspaceId: rest.workspaceId,
  })
}

/** Undoes mergeRestoredText for one restored block; newer text around it stays. */
function withoutRestoredText(restored: string, text: string): string {
  if (!restored) return text
  if (text === restored) return ''
  if (text.startsWith(`${restored}\n`)) return text.slice(restored.length + 1)
  if (text.endsWith(`\n${restored}`)) return text.slice(0, text.length - restored.length - 1)
  const at = text.indexOf(`\n${restored}\n`)
  if (at >= 0) return text.slice(0, at) + text.slice(at + restored.length + 1)
  return text
}

/** A draft without the text, files and library picks one restored item put into it. */
function withoutRestoredItem(draft: Draft, item: UnsentItem): Draft {
  return {
    ...draft,
    text: withoutRestoredText(item.text, draft.text),
    files: draft.files.filter((file) => !item.files.some((gone) => sameFile(gone, file))),
    libraryPicks: draft.libraryPicks.filter((pick) => !item.libraryPicks.some((gone) => gone.ref === pick.ref)),
  }
}

/**
 * Confirmed Discard of one list item (spec 4.4.3, 4.9): a "Not sent" item is
 * one recovered input shown in two places, so its text, files and library
 * picks also leave its origin draft. Newer input typed into that draft stays.
 */
export function discardUnsentItem(id: string): void {
  const item = useDraftStore.getState().unsent.find((have) => have.id === id)
  if (!item) return
  removeUnsentItem(id)
  if (item.kind !== 'not_sent') return
  const k = canonical(item.key)
  if (!useDraftStore.getState().drafts[k]) return
  const others = useDraftStore.getState().unsent.some((have) => have.kind === 'not_sent' && canonical(have.key) === k)
  updateDraft(k, (draft) => ({
    ...withoutRestoredItem(draft, item),
    recovery: others ? draft.recovery : undefined,
  }))
}

/**
 * Confirmed in-box Discard (spec 4.9): the box holds the chat's recovered
 * input, so the draft is emptied and its "Not sent" list items go with it.
 */
export function discardDraftInput(key: string): void {
  const k = canonical(key)
  updateDraft(k, (draft) => ({ ...draft, text: '', files: [], libraryPicks: [], recovery: undefined }))
  const { unsent } = useDraftStore.getState()
  const keep = unsent.filter((item) => !(item.kind === 'not_sent' && canonical(item.key) === k))
  if (keep.length !== unsent.length) useDraftStore.setState({ unsent: keep })
}

/**
 * A later submission from a key that carries a restored item's text settles
 * that item: the person sent it again (spec 4.9 "Send it again").
 */
export function settleItemsSentAgain(key: string, sentText: string): void {
  const k = canonical(key)
  const { unsent, drafts } = useDraftStore.getState()
  const keep = unsent.filter((item) =>
    !(item.kind === 'not_sent' && canonical(item.key) === k && (item.text === '' || sentText.includes(item.text))))
  if (keep.length !== unsent.length) useDraftStore.setState({ unsent: keep })
  if (drafts[k]?.recovery && !keep.some((item) => item.kind === 'not_sent' && canonical(item.key) === k)) clearDraftRecovery(k)
}

// ── Not-stopped notices (spec 4.7) ──────────────────────────────────────────

type NoticeListener = (sessionId: string) => void
const noticeListeners = new Set<NoticeListener>()

/** Synchronous hook for B-27: the Stop machine disarms in the same step. */
export function onNotStoppedEstablished(listener: NoticeListener): () => void {
  noticeListeners.add(listener)
  return () => { noticeListeners.delete(listener) }
}

export function establishNotStopped(sessionId: string): void {
  useDraftStore.setState((state) => ({ notStopped: { ...state.notStopped, [sessionId]: true } }))
  for (const listener of noticeListeners) listener(sessionId)
}

export function clearNotStopped(sessionId: string): void {
  if (!useDraftStore.getState().notStopped[sessionId]) return
  useDraftStore.setState((state) => {
    const notStopped = { ...state.notStopped }
    delete notStopped[sessionId]
    return { notStopped }
  })
}

// ── Nothing-to-stop notices (#2043 HO-14) ───────────────────────────────────

/** The server answered this chat's Stop with cancel_idle: nothing was running there. */
export function establishNothingStopped(sessionId: string): void {
  useDraftStore.setState((state) => ({ nothingStopped: { ...state.nothingStopped, [sessionId]: true } }))
}

export function clearNothingStopped(sessionId: string): void {
  if (!useDraftStore.getState().nothingStopped[sessionId]) return
  useDraftStore.setState((state) => {
    const nothingStopped = { ...state.nothingStopped }
    delete nothingStopped[sessionId]
    return { nothingStopped }
  })
}

// ── Sign-out (4.4.3) ────────────────────────────────────────────────────────

/** Drops every draft, item, record, alias and notice and advances the auth generation. */
let authGeneration = 0

export function resetDraftsForSignOut(): void {
  authGeneration += 1
  useDraftStore.setState(initialDraftState(), true)
}

export function currentAuthGeneration(): number {
  return authGeneration
}

/** True while any non-empty draft or Unsent item exists (B-23 leave warning). */
export function hasUnsavedInput(): boolean {
  const { drafts, unsent } = useDraftStore.getState()
  return unsent.length > 0 || Object.values(drafts).some(hasDraftInput)
}

/** A draft that holds text, native files or library picks (4.4.3, 4.10 "non-empty"). */
export function hasDraftInput(draft: Draft): boolean {
  return draft.text.trim().length > 0 || draft.files.length > 0 || draft.libraryPicks.length > 0
}
