// useNotificationPreferences — the one load-and-save path for the
// notification preferences screens (notifications spec §9.1–§9.3, §7.3):
// Profile → Notifications (global switches) and Workspace → Settings
// ("Notifications for this workspace").
//
// Saves are serialised per screen (§9.2): one PATCH in flight; edits made
// meanwhile are queued and coalesced into the next PATCH. Every PATCH carries
// the stored revision as `base_revision`. The edits the user made are an
// overlay on the server record: a field leaves the overlay once the server
// accepted it (the saved record then holds it) or refused it (it returns to
// its saved value), so a later save never re-sends an old value over another
// tab's newer change (review gate U2).

import { useCallback, useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'

import { getNotificationPreferences, updateNotificationPreferences } from '@/lib/api'
import { getAccountEpoch } from '@/lib/accountEpoch'
import { NotificationPreferencesConflict as ConflictSchema } from '@/lib/api/generated/schemas'
import type {
  NotificationPreferences,
  NotificationPreferencesUpdate,
} from '@/lib/api/generated/openapi-types'

export const NOTIFICATION_PREFERENCES_KEY = ['notification-preferences'] as const

type UpdateFields = Pick<NotificationPreferencesUpdate, 'global' | 'workspaces'>

export type SaveStatus = 'idle' | 'saving' | 'saved' | 'error'

/** The screen's edits: kind → the fields the user changed. Both preference
 * screens use this shape (global switches, workspace overrides). */
export type PreferenceEdits = Record<string, Partial<Record<string, unknown>>>

/**
 * The overlay left after the server answered a PATCH that carried `sent`:
 * every field whose value is still the one sent is dropped (the server now
 * holds it, or refused it); a field the user changed again meanwhile stays.
 */
export function withoutSent<E extends PreferenceEdits>(current: E, sent: E): E {
  const next: PreferenceEdits = {}
  for (const [kind, fields] of Object.entries(current)) {
    const left: Record<string, unknown> = {}
    for (const [field, value] of Object.entries(fields ?? {})) {
      if (sent[kind]?.[field] !== value) left[field] = value
    }
    if (Object.keys(left).length > 0) next[kind] = left
  }
  return next as E
}

function isEmpty(edits: PreferenceEdits): boolean {
  return Object.keys(edits).length === 0
}

/** §9.3 "Save rejected (400)" reasons, by §9.2 error code. */
const REJECT_REASON: Record<string, string> = {
  notification_switch_locked: 'This switch is always on.',
  unknown_notification_kind: 'This kind of notification is not available yet.',
  system_wide_kind_global_only: 'System-wide notifications can only be set for all workspaces.',
  unknown_workspace: 'This workspace no longer exists.',
}
const REJECT_FALLBACK = 'This change was not accepted.'

interface FailureInfo {
  status?: number
  code?: string
  current?: NotificationPreferences
}

/** Reads status, code and the typed 409 body from a failed PATCH. The body
 * is the client's raw text (ApiError.body) or an already-parsed object. */
function readFailure(err: unknown): FailureInfo {
  if (typeof err !== 'object' || err === null) return {}
  const e = err as { status?: unknown; code?: unknown; body?: unknown }
  const status = typeof e.status === 'number' ? e.status : undefined
  let code = typeof e.code === 'string' ? e.code : undefined
  let body: unknown = e.body
  if (typeof body === 'string') {
    try {
      body = JSON.parse(body)
    } catch {
      body = undefined
    }
  }
  const conflict = ConflictSchema.safeParse(body)
  if (conflict.success) code = code ?? conflict.data.code
  return { status, code, current: conflict.success ? conflict.data.current : undefined }
}

export interface PreferencesSaver<E> {
  query: ReturnType<typeof useQuery<NotificationPreferences>>
  /** The user's edits on top of the server record. */
  edits: E
  /** Apply an edit and save it (serialised). */
  edit: (change: (edits: E) => E) => void
  status: SaveStatus
  /** §9.3 Save conflict: another tab saved first. */
  conflict: boolean
  /** §9.3 Save rejected: the reason sentence. */
  rejected: string | null
  /** The kinds the last failed PATCH carried (where its failure belongs). */
  failedKinds: readonly string[]
  /** The kinds the refused (400) PATCH carried: where `rejected` belongs. */
  rejectedKinds: readonly string[]
  /** §9.1: the stored file is unreadable and the first save must confirm. */
  confirmReplace: boolean
  confirmReplaceYes: () => void
  confirmReplaceNo: () => void
  retry: () => void
  reload: () => void
}

/**
 * @param empty the "no edits" value
 * @param toUpdate builds the PATCH fields from the edits and the server record
 */
export function useNotificationPreferences<E extends PreferenceEdits>(
  empty: E,
  toUpdate: (edits: E, saved: NotificationPreferences) => UpdateFields,
): PreferencesSaver<E> {
  const queryClient = useQueryClient()
  const query = useQuery({ queryKey: NOTIFICATION_PREFERENCES_KEY, queryFn: getNotificationPreferences })
  const [edits, setEdits] = useState<E>(empty)
  const [status, setStatus] = useState<SaveStatus>('idle')
  const [conflict, setConflict] = useState<FailureInfo | null>(null)
  const [rejected, setRejected] = useState<string | null>(null)
  const [confirmReplace, setConfirmReplace] = useState(false)
  const [failedKinds, setFailedKinds] = useState<readonly string[]>([])
  // A kept refusal reason stays beside the row it refused, even when a later
  // save fails for another cause on another row (round 9, N2 variant).
  const [rejectedKinds, setRejectedKinds] = useState<readonly string[]>([])
  const editsRef = useRef(edits)
  const inFlight = useRef(false)
  const queued = useRef(false)
  const replaceConfirmed = useRef(false)
  // U3: the latest known state of the stored file. A 409
  // preferences_unreadable says it became unreadable after the GET, so the
  // confirmed retry sends replace_unreadable even though the cached GET still
  // says otherwise.
  const unreadableSeen = useRef(false)
  // #1604 S1: this screen's edits belong to the user who made them. Once that
  // user signed out, nothing more is sent, and a late answer writes neither
  // this screen's state nor the shared preferences cache of the next user.
  const account = useRef(getAccountEpoch())
  const sameUser = useCallback(() => getAccountEpoch() === account.current, [])

  const setAllEdits = useCallback((next: E) => {
    editsRef.current = next
    setEdits(next)
  }, [])

  /** Returns true when a later edit queued behind this PATCH must still be sent (U4). */
  const handleFailure = useCallback((err: unknown, sent: E): boolean => {
    const info = readFailure(err)
    setFailedKinds(Object.keys(sent))
    if (info.status === 409 && info.code === 'preferences_unreadable') {
      unreadableSeen.current = true
      replaceConfirmed.current = false
      setStatus('idle')
      setConfirmReplace(true)
      return false
    }
    if (info.status === 409) {
      setStatus('idle')
      setConflict(info)
      return false
    }
    if (info.status === 400) {
      // §9.3: the switch returns to its saved value; the edits of this
      // rejected PATCH are dropped (§9.2: any 400 rejects the whole update).
      // A later edit made while it was in flight stays and is still sent (U4).
      setRejected((info.code && REJECT_REASON[info.code]) || REJECT_FALLBACK)
      setRejectedKinds(Object.keys(sent))
      const left = withoutSent(editsRef.current, sent)
      setAllEdits(left)
      if (isEmpty(left)) {
        setStatus('idle')
        return false
      }
      return true
    }
    // Any other failure: "Not saved." with Retry; every unsaved edit stays in
    // the overlay and Retry sends it.
    setStatus('error')
    return false
  }, [setAllEdits])

  const send = useCallback(async (keepRejected = false) => {
    if (!sameUser()) return
    const saved = queryClient.getQueryData<NotificationPreferences>(NOTIFICATION_PREFERENCES_KEY)
    if (!saved) return
    const unreadable = saved.load_state === 'unreadable' || unreadableSeen.current
    if (unreadable && !replaceConfirmed.current) {
      setConfirmReplace(true)
      return
    }
    inFlight.current = true
    queued.current = false
    const sent = editsRef.current
    setStatus('saving')
    if (!keepRejected) {
      setRejected(null)
      setRejectedKinds([])
    }
    let again: boolean
    try {
      const next = await updateNotificationPreferences({
        base_revision: saved.revision,
        replace_unreadable: unreadable && replaceConfirmed.current,
        ...toUpdate(sent, saved),
      })
      if (!sameUser()) return
      // The server holds these values now; they leave the overlay (U2). The
      // replaced file is readable again, so a file that later becomes
      // unreadable asks again.
      unreadableSeen.current = false
      replaceConfirmed.current = false
      // A kept refusal reason has its own rows (rejectedKinds), so this
      // success clears only the failure rows (round 9 N2).
      setFailedKinds([])
      setAllEdits(withoutSent(editsRef.current, sent))
      queryClient.setQueryData(NOTIFICATION_PREFERENCES_KEY, next)
      setStatus('saved')
      again = queued.current
    } catch (err) {
      if (!sameUser()) return
      again = handleFailure(err, sent)
    } finally {
      inFlight.current = false
    }
    if (again && !isEmpty(editsRef.current)) void send(true)
  }, [queryClient, toUpdate, handleFailure, setAllEdits, sameUser])

  const edit = useCallback((change: (edits: E) => E) => {
    setAllEdits(change(editsRef.current))
    if (inFlight.current) {
      queued.current = true
      return
    }
    void send()
  }, [send, setAllEdits])

  const reload = useCallback(() => {
    const current = conflict?.current
    setConflict(null)
    setRejected(null)
    setRejectedKinds([])
    setStatus('idle')
    setFailedKinds([])
    setAllEdits(empty)
    if (current) queryClient.setQueryData(NOTIFICATION_PREFERENCES_KEY, current)
    else void queryClient.invalidateQueries({ queryKey: NOTIFICATION_PREFERENCES_KEY })
  }, [conflict, empty, queryClient, setAllEdits])

  const confirmReplaceYes = useCallback(() => {
    replaceConfirmed.current = true
    setConfirmReplace(false)
    void send()
  }, [send])
  const confirmReplaceNo = useCallback(() => {
    // Nothing was written: the unsaved edits return to the saved values.
    setConfirmReplace(false)
    setAllEdits(empty)
  }, [empty, setAllEdits])

  const retry = useCallback(() => {
    if (!inFlight.current) void send()
  }, [send])

  return {
    query,
    edits,
    edit,
    status,
    conflict: conflict !== null,
    rejected,
    failedKinds,
    rejectedKinds,
    confirmReplace,
    confirmReplaceYes,
    confirmReplaceNo,
    retry,
    reload,
  }
}
