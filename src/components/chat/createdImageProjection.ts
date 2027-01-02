import { createContext, useContext, useMemo } from 'react'
import type { ToolCall } from '@/lib/api'
import { useChatStore, type ChatMessage } from '@/store/chat'
import type { MediaAttachment } from '@/store/chat/types'

export const CREATE_IMAGE_TOOL = 'create_image'

export interface CreatedImageSlot { // not-wire-format: joined view of a call and its existing chat/media projections
  call: ToolCall
  messageId: string
  sessionId?: string
  turnId?: string
  live?: boolean
  media?: MediaAttachment
  /** Present only at the first displayed picture's call. */
  row?: { pictures: readonly CreatedImagePictureEntry[]; outcomes: readonly CreatedImageSlot[] }
  inRow?: boolean
}

export interface CreatedImagePictureEntry { // not-wire-format: UI-only thumbnail position
  callId: string
  messageId?: string
  media: MediaAttachment
}

interface CreatedImageProjection { // not-wire-format: ephemeral view of a single conversation window
  byMessage: ReadonlyMap<string, ReadonlyMap<string, CreatedImageSlot>>
  claimedMedia: ReadonlySet<MediaAttachment>
}

const NO_CALLS: Readonly<Record<string, ToolCall>> = {}
const EMPTY: CreatedImageProjection = { byMessage: new Map(), claimedMedia: new Set() }
export const CreatedImageProjectionContext = createContext<CreatedImageProjection>(EMPTY)

interface Occurrence {
  slot: CreatedImageSlot
  owner: ChatMessage
  /** How many person messages come before the owner in this window. */
  stretch: number
}

/** Join by exact call, not by filename, order of human messages, or current foreground turn. */
export function projectCreatedImages(
  messages: readonly ChatMessage[],
  liveCalls: Readonly<Record<string, ToolCall>> = NO_CALLS,
  liveOwners?: Readonly<Record<string, string>>,
): CreatedImageProjection {
  const byMessage = new Map<string, Map<string, CreatedImageSlot>>()
  const occurrences = new Map<string, Occurrence[]>()
  const byTurn = new Map<string, CreatedImageSlot[]>()
  const claimedMedia = new Set<MediaAttachment>()
  const liveByOwner = new Map<string, ToolCall[]>()
  for (const call of Object.values(liveCalls)) {
    const owner = liveOwners?.[call.id]
    if (!owner || call.tool !== CREATE_IMAGE_TOOL) continue
    const owned = liveByOwner.get(owner) ?? []
    owned.push(call)
    liveByOwner.set(owner, owned)
  }
  // A turn id can repeat within one saved chat, so it names a group only
  // between two person messages: a row never reaches across one.
  let stretch = 0
  for (const owner of messages) {
    if (owner.role === 'user') stretch++
    if (owner.role !== 'assistant') continue
    const ownedLive = liveByOwner.get(owner.id)
    if (!owner.tool_calls?.length && !ownedLive) continue
    const calls = new Map((owner.tool_calls ?? []).map(call => [call.id, call]))
    for (const call of ownedLive ?? []) calls.set(call.id, call)
    for (const call of calls.values()) {
      if (call.tool !== CREATE_IMAGE_TOOL) continue
      const slot: CreatedImageSlot = { call, messageId: owner.id, sessionId: owner.session_id, turnId: owner.turnId, live: !call.savedFromHistory && ownedLive?.includes(call) }
      const indexed = byMessage.get(owner.id) ?? new Map<string, CreatedImageSlot>()
      indexed.set(call.id, slot)
      byMessage.set(owner.id, indexed)
      const matched = occurrences.get(call.id) ?? []
      matched.push({ owner, slot, stretch })
      occurrences.set(call.id, matched)
      const groupKey = owner.turnId ? `turn:${stretch}:${owner.turnId}` : `bubble:${owner.id}`
      const turn = byTurn.get(groupKey) ?? []
      turn.push(slot)
      byTurn.set(groupKey, turn)
    }
  }
  if (!byMessage.size) return EMPTY

  stretch = 0
  for (const message of messages) {
    if (message.role === 'user') stretch++
    if (message.role !== 'assistant') continue
    for (const media of message.media ?? []) {
      if (media.type !== 'image' || media.presentation === 'page_thumbnails' || !media.toolCallId) continue
      const ownCall = message.tool_calls?.find(call => call.id === media.toolCallId)
      if (ownCall && ownCall.tool !== CREATE_IMAGE_TOOL) continue
      const candidates = occurrences.get(media.toolCallId)
      const occurrence = selectOccurrence(candidates, message, stretch)
      if (!occurrence) continue
      occurrence.slot.media ??= media
      // Only remove the exact part rendered in a picture slot (or its own duplicate).
      if (occurrence.slot.media.url === media.url) claimedMedia.add(media)
    }
  }
  for (const calls of byTurn.values()) {
    const pictured = calls.filter((slot): slot is CreatedImageSlot & { media: MediaAttachment } => !!slot.media)
    if (pictured.length < 2) continue
    const first = pictured[0]
    const outcomes = calls.filter(slot => slot.call.status !== 'running').map(slot => ({ ...slot }))
    first.row = { pictures: pictured.map(({ call, media, messageId }) => ({ callId: call.id, media, messageId })), outcomes }
    for (const slot of calls) slot.inRow = true
  }
  return { byMessage, claimedMedia }
}

function selectOccurrence(candidates: Occurrence[] | undefined, message: ChatMessage, stretch: number): Occurrence | undefined {
  if (!candidates?.length) return undefined
  const own = candidates.find(({ owner }) => owner.id === message.id)
  if (own) return own
  if (message.turnId) {
    const sameTurn = candidates.filter(({ owner }) => owner.turnId === message.turnId)
    if (sameTurn.length === 1) return sameTurn[0]
    // Several owners share the turn id: only the one after the same person message counts.
    const near = sameTurn.filter(candidate => candidate.stretch === stretch)
    if (near.length === 1) return near[0]
    // Never use a matching id belonging to a known different turn.
    if (sameTurn.length || candidates.some(({ owner }) => owner.turnId)) return undefined
  }
  return candidates.length === 1 ? candidates[0] : undefined
}

export function useCreatedImageProjection(messages: readonly ChatMessage[], sessionId: string | null, enabled: boolean, readsLive: boolean) {
  const liveCalls = useChatStore(s => enabled && readsLive ? s.toolCalls : NO_CALLS)
  const owners = useChatStore(s => enabled && readsLive && sessionId ? s.sessionsById[sessionId]?.toolCallOwnerMessageId : undefined)
  // Group chats keep ordinary media even if their source acquires tool metadata later.
  return useMemo(() => enabled ? projectCreatedImages(messages, liveCalls, owners) : EMPTY, [enabled, messages, liveCalls, owners])
}

export function useCreatedImageSlot(messageId: string, callId: string): CreatedImageSlot | undefined {
  return useContext(CreatedImageProjectionContext).byMessage.get(messageId)?.get(callId)
}

export function useOrdinaryAssistantMedia(media: readonly MediaAttachment[] | undefined): readonly MediaAttachment[] | undefined {
  const { claimedMedia } = useContext(CreatedImageProjectionContext)
  if (!claimedMedia.size || !media?.some(item => claimedMedia.has(item))) return media
  return media.filter(item => !claimedMedia.has(item))
}