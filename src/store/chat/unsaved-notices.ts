// Save and delivery notices that exist only on this screen (#2487). A refused
// save cannot be saved itself, so no page of saved messages brings its notice
// back: a page read has to carry it over, or the reader loses the only
// explanation. Every other error keeps its own rules.
import type { ErrorFrame } from '@/lib/api/generated/asyncapi-types'
import type { ChatMessage, SessionChatState } from './types'
import { isPendingTailMessage } from './cursor'
import { generateId } from '@/lib/constants'
import { isUnstartedPlaceholder } from './messages'

const SAVE_FAILURES: ReadonlySet<string> = new Set(['transcript_save_failed', 'reply_not_saved'])

/**
 * The local mark of such a notice, or undefined. Decided by what the frame is,
 * never by its sentence: a save failure by its code; without a code, a refusal
 * of one message or an error the chat's own journal carries. Uncoded answers
 * to one socket (a bad command, a limit, a missing chat) are neither.
 */
export function unsavedNoticeOf(frame: ErrorFrame): ChatMessage['unsavedNotice'] {
  const code = frame.payload?.llm_error.code
  if (code ? !SAVE_FAILURES.has(code) : frame.seq === undefined && !frame.client_message_id) return undefined
  return frame.client_message_id ? { clientMessageId: frame.client_message_id } : {}
}

/** An unsaved notice no saved record is known for. */
function isUnsavedNotice(row: ChatMessage): boolean {
  return !!row.unsavedNotice && row.status === 'error' && !!row.content && !row.errorEntryId && !row.historyPosition
}

/** Everything loaded, in chat order; the hidden live end follows the reader's rows. */
function chatOrder(bucket: SessionChatState): ChatMessage[] {
  const hidden = new Set(bucket.historyLiveOrder ?? [])
  return [...bucket.messageOrder.filter(id => !hidden.has(id)), ...hidden].flatMap(id => bucket.messagesById[id] ?? [])
}

/**
 * A notice with the unsent message it stands under. `after` is the last
 * accepted row above a notice about the chat.
 */
interface CurrentNotice { notice: ChatMessage; under?: string; after?: ChatMessage }

/**
 * The notices that are still true. A notice about one message lasts as long as
 * that message is unsent; a notice about the chat lasts until a later message
 * or reply was accepted.
 */
function currentNotices(bucket: SessionChatState): CurrentNotice[] {
  const rows = chatOrder(bucket)
  const lastAccepted = rows.reduce((last, row, index) => isUnsavedNotice(row) || isPendingTailMessage(row) ||
    isUnstartedPlaceholder(bucket, row.id) || (row.role === 'system' && !row.historyPosition) ? last : index, -1)
  const kept: CurrentNotice[] = []
  let unsentAbove: string | undefined
  rows.forEach((row, index) => {
    if (isPendingTailMessage(row)) unsentAbove = row.id
    if (!isUnsavedNotice(row)) return
    const messageId = row.unsavedNotice?.clientMessageId
    const message = messageId ? rows.find(item => isPendingTailMessage(item) && (item.clientMessageId ?? item.id) === messageId) : undefined
    if (messageId ? !message : index < lastAccepted) return
    if (kept.some(({ notice }) => notice.content === row.content && notice.unsavedNotice?.clientMessageId === messageId)) return
    kept.push({ notice: row, under: message?.id ?? unsentAbove, ...(messageId ? {} : { after: rows[lastAccepted] }) })
  })
  return kept
}

/** True when the read brought the saved record of this very error. */
function savedNow(notice: ChatMessage, read: ChatMessage[], before: SessionChatState): boolean {
  const lastUser = read.reduce((last, row, index) => row.role === 'user' && row.historyPosition ? index : last, -1)
  return read.slice(lastUser + 1).some(row => row.historyPosition && row.status === 'error' && !before.messagesById[row.id] &&
    (row.content === notice.content || (!!notice.turnId && row.turnId === notice.turnId)))
}

/** The same message or reply, before and after a read gave it its saved identity. */
function sameRow(a: ChatMessage, b: ChatMessage): boolean {
  return a.id === b.id || (!!a.historyPosition && a.historyPosition === b.historyPosition) ||
    (a.role === 'user' && b.role === 'user' && (a.clientMessageId ?? a.id) === (b.clientMessageId ?? b.id))
}

/**
 * True when the read itself brought a later message, or the reply of a later
 * turn, so a notice about the chat is over. Rows known before don't count, nor
 * older rows, nor what was saved of the turn the notice is about.
 */
function overtaken({ notice, after }: CurrentNotice, rows: ChatMessage[], before: SessionChatState): boolean {
  if (notice.unsavedNotice?.clientMessageId) return false
  const known: ChatMessage[] = [...Object.values(before.messagesById).filter(row => !isPendingTailMessage(row)), ...before.history.tailEntries]
  const isKnown = (row: ChatMessage) => known.some(item => sameRow(item, row))
  const above = after ? rows.findIndex(row => sameRow(row, after)) : -1
  // The row above can itself be unsaved and gone; then the last known row counts.
  const start = above !== -1 ? above : rows.reduce((last, row, index) => row.historyPosition && isKnown(row) ? index : last, -1)
  return rows.slice(start + 1).some(row => !!row.historyPosition && !isKnown(row) &&
    (row.role === 'user' || (row.role === 'assistant' && !!row.turnId && !!notice.turnId && row.turnId !== notice.turnId)))
}

/** Carry the notices of `before` that are still true over into the rows a page read produced. */
export function keepUnsavedNotices(before: SessionChatState, patch: Partial<SessionChatState>): Partial<SessionChatState> {
  const drawn = patch.messagesById ?? {}
  const live = [...(patch.historyLiveOrder ?? [])]
  const read = (patch.messageOrder ?? []).flatMap(id => drawn[id] ?? [])
  const shown = [...read, ...live.flatMap(id => drawn[id] ?? [])]
  const notices = currentNotices(before).filter(current => !live.includes(current.notice.id) && !savedNow(current.notice, read, before) &&
    (patch.history?.hasLater || !overtaken(current, shown, before)) &&
    (!current.notice.unsavedNotice?.clientMessageId || (!!current.under && !!drawn[current.under])))
  if (!notices.length) return patch
  const messagesById = { ...drawn }
  const moved = new Set(notices.map(({ notice }) => notice.id).filter(id => drawn[id]?.status === 'error'))
  const order = (patch.messageOrder ?? []).filter(id => !moved.has(id))
  let end = order.reduce((last, id, index) => drawn[id]?.historyPosition ? index : last, -1) + 1
  const placed = new Map<string, number>() // notices already put under one unsent message
  for (const { notice, under } of notices) {
    // The read may draw the saved part of a reply the error had replaced; the
    // notice then stands on its own. The saved part also owns tools and media.
    const id = drawn[notice.id] && !moved.has(notice.id) ? generateId() : notice.id
    messagesById[id] = { ...notice, id, tool_calls: undefined, spans: undefined, media: undefined }
    const message = under ? order.indexOf(under) : -1
    if (under && message !== -1) {
      const count = (placed.get(under) ?? 0) + 1
      placed.set(under, count)
      order.splice(message + count, 0, id)
    } else if (patch.history?.hasLater) live.push(id) // the chat's end is not shown here
    else order.splice(end++, 0, id)
  }
  return { ...patch, messagesById, messageOrder: order, historyLiveOrder: live }
}

/** The unsaved notices among `known`: a full reread without a refusal ends them. */
export function unsavedNoticeIds(bucket: SessionChatState, known: Record<string, ChatMessage>): Set<string> {
  return new Set(chatOrder(bucket).filter(row => known[row.id] && isUnsavedNotice(row)).map(row => row.id))
}

/** True when the chat already shows this sentence as an unsaved notice. */
export function showsUnsavedNotice(bucket: SessionChatState, message: string): boolean {
  return chatOrder(bucket).some(row => isUnsavedNotice(row) && row.content === message)
}
