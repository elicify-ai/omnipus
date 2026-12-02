// useNotificationPreferences — the one load-and-save path for the
// notification preferences screens (notifications spec §9.1–§9.3, §7.3):
// Settings → Notifications (global switches) and Workspace → Settings
// ("Notifications for this workspace").
//
// Saves are serialised per screen (§9.2): one PATCH in flight; edits made
// meanwhile are queued and coalesced into the next PATCH. Every PATCH carries
// the stored revision as `base_revision`. The edits the user made stay as an
// overlay on the server record until a reload replaces them, so a later save
// sends every edit of this screen again (idempotent field values).

import { useCallback, useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'

import { getNotificationPreferences, updateNotificationPreferences } from '@/lib/api'
import { NotificationPreferencesConflict as ConflictSchema } from '@/lib/api/generated/schemas'
import type {
  NotificationPreferences,
  NotificationPreferencesUpdate,
} from '@/lib/api/generated/openapi-types'

export const NOTIFICATION_PREFERENCES_KEY = ['notification-preferences'] as const

type UpdateFields = Pick<NotificationPreferencesUpdate, 'global' | 'workspaces'>

export type SaveStatus = 'idle' | 'saving' | 'saved' | 'error'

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
export function useNotificationPreferences<E>(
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
  const editsRef = useRef(edits)
  const acceptedEdits = useRef(empty)
  const inFlight = useRef(false)
  const queued = useRef(false)
  const replaceConfirmed = useRef(false)

  const setAllEdits = useCallback((next: E) => {
    editsRef.current = next
    setEdits(next)
  }, [])

  const handleFailure = useCallback((err: unknown, sent: E) => {
    const info = readFailure(err)
    if (info.status === 409 && info.code === 'preferences_unreadable') {
      replaceConfirmed.current = false
      setStatus('idle')
      setConfirmReplace(true)
      return
    }
    if (info.status === 409) {
      setStatus('idle')
      setConflict(info)
      return
    }
    if (info.status === 400) {
      // §9.3: the switch returns to its saved value; the edits of this
      // rejected PATCH are dropped (§9.2: any 400 rejects the whole update).
      setStatus('idle')
      setRejected((info.code && REJECT_REASON[info.code]) || REJECT_FALLBACK)
      if (editsRef.current === sent) setAllEdits(acceptedEdits.current)
      return
    }
    setStatus('error')
  }, [setAllEdits])

  const send = useCallback(async () => {
    const saved = queryClient.getQueryData<NotificationPreferences>(NOTIFICATION_PREFERENCES_KEY)
    if (!saved) return
    if (saved.load_state === 'unreadable' && !replaceConfirmed.current) {
      setConfirmReplace(true)
      return
    }
    inFlight.current = true
    queued.current = false
    const sent = editsRef.current
    setStatus('saving')
    setRejected(null)
    let failed = false
    try {
      const next = await updateNotificationPreferences({
        base_revision: saved.revision,
        replace_unreadable: saved.load_state === 'unreadable' && replaceConfirmed.current,
        ...toUpdate(sent, saved),
      })
      acceptedEdits.current = sent
      queryClient.setQueryData(NOTIFICATION_PREFERENCES_KEY, next)
      setStatus('saved')
    } catch (err) {
      failed = true
      handleFailure(err, sent)
    } finally {
      inFlight.current = false
    }
    if (!failed && queued.current) void send()
  }, [queryClient, toUpdate, handleFailure])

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
    setStatus('idle')
    acceptedEdits.current = empty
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
    setConfirmReplace(false)
    setAllEdits(acceptedEdits.current)
  }, [setAllEdits])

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
    confirmReplace,
    confirmReplaceYes,
    confirmReplaceNo,
    retry,
    reload,
  }
}
