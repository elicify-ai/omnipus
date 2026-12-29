/**
 * OmnipusChatScreen — Omnipus's one conversation, reached from its fixed
 * sidebar entry from any workspace (omnipus-system-agent FR-100, FR-106;
 * spec §6.3 row "Omnipus entry + attach"; ADR-20261011 OSA-10 U1, U9).
 *
 * The entry click attaches the main itself (src/store/omnipusChat.ts); this
 * screen attaches only on a direct load or reload of /omnipus. States:
 * resolving → "Opening Omnipus…"; live connection not up yet (or the tab is
 * hidden) → "Connecting…", and the attach is made once it is up; main does
 * not resolve or that attach is refused → "Omnipus unavailable" + Retry, with
 * no composer (sending blocked);
 * attached → the ordinary chat screen, whose own connection line covers
 * "reconnecting". The header links to Settings → System agents, where
 * Omnipus's model stays fixable without a working model (FR-106).
 */
import { useEffect, useState, useSyncExternalStore } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useNavigate } from '@tanstack/react-router'
import { GearSix } from '@phosphor-icons/react'
import { fetchAgents, fetchSessions } from '@/lib/api'
import { activeWorkspacesQueryOptions } from '@/lib/workspaceQueries'
import { OMNIPUS_AGENT_ID, omnipusMainSessionId } from '@/lib/omnipus'
import { openOmnipusChat } from '@/store/omnipusChat'
import { useSessionStore } from '@/store/session'
import { useAttachRefusalStore, type AttachRefusal } from '@/store/attachRefusal'
import { useConnectionStore } from '@/store/connection'
import { ScreenHeader } from '@/components/layout/ScreenHeader'
import { AgentMark } from '@/components/agents/AgentMark'
import { ErrorState } from '@/components/ui/error-state'
import { IconButton } from '@/components/ui/icon-button'
import { ChatScreen } from './ChatScreen'
import { LibraryOpenNotice } from './LibraryOpenNotice'
import { useChatPresence } from '@/hooks/useChatPresence'
import { subscribeConnectionEvents } from '@/lib/ws'

function subscribeToVisibility(onChange: () => void): () => void {
  document.addEventListener('visibilitychange', onChange)
  return () => document.removeEventListener('visibilitychange', onChange)
}

// Changes with every socket that opens. `isConnected` alone cannot tell two
// sockets apart: it stays true when the runtime is replaced (sign-out, sign-in).
let socketOpens = 0
function subscribeToSocketOpens(onChange: () => void): () => void {
  return subscribeConnectionEvents((event) => {
    if (event.type !== 'open') return
    socketOpens += 1
    onChange()
  })
}

export function OmnipusChatScreen() {
  const navigate = useNavigate()
  const workspacesQuery = useQuery({
    ...activeWorkspacesQueryOptions,
    staleTime: 30_000,
  })
  const sessionsQuery = useQuery({ queryKey: ['sessions'], queryFn: () => fetchSessions(), staleTime: 15_000 })
  const agentsQuery = useQuery({ queryKey: ['agents'], queryFn: fetchAgents, staleTime: 30_000 })
  const omnipus = agentsQuery.data?.find((agent) => agent.id === OMNIPUS_AGENT_ID)

  const mainId = omnipusMainSessionId(workspacesQuery.data ?? [])
  const activeSessionId = useSessionStore((s) => s.activeSessionId)
  // Sending the attach makes the main the active chat, so the chat shows at
  // once. A refusal comes later and takes that back.
  const refusal = useAttachRefusalStore((s) => (s.refusal && s.refusal.sessionId === activeSessionId && activeSessionId === mainId ? s.refusal : null))
  const attached = !!mainId && activeSessionId === mainId && !refusal
  // chat-links "Watching": Omnipus's chat reports presence too, and records no
  // workspace for bare links (Omnipus works across every workspace).
  useChatPresence(attached ? mainId : null, null)
  // The id this screen last tried to attach, so a refused attach shows Retry
  // instead of retrying in a loop.
  const [attemptedId, setAttemptedId] = useState<string | null>(null)
  // Set when that attach never left this browser: the socket it failed on. The
  // gateway has refused nothing, so the next socket gets one attempt of its own.
  const [failedOn, setFailedOn] = useState<number | null>(null)
  // The refusal Retry was pressed for: only that one may be tried again.
  const [retriedRefusal, setRetriedRefusal] = useState<AttachRefusal | null>(null)
  const refused = !!refusal && refusal !== retriedRefusal
  // An attach cannot be sent before the socket is open or from a hidden tab.
  // Waiting for both keeps a reload from spending its one attempt on a send
  // that could not leave.
  const connected = useConnectionStore((s) => s.isConnected)
  const hidden = useSyncExternalStore(subscribeToVisibility, () => document.hidden)
  const canAttach = connected && !hidden

  const opens = useSyncExternalStore(subscribeToSocketOpens, () => socketOpens)
  const attempted = attemptedId === mainId && (failedOn === null || (connected && failedOn === opens))

  useEffect(() => {
    if (!mainId || attached || refused || attempted || !canAttach) return
    setAttemptedId(mainId)
    const outcome = openOmnipusChat({ workspaces: workspacesQuery.data ?? [], sessions: sessionsQuery.data ?? [] })
    setFailedOn(outcome === 'attach-failed' ? opens : null)
  }, [mainId, attached, refused, attempted, opens, canAttach, workspacesQuery.data, sessionsQuery.data])

  const pending = workspacesQuery.isPending
  const unavailable = !attached && ((!pending && !mainId) || (!!mainId && (refused || attempted)))

  const retry = () => {
    setAttemptedId(null)
    setRetriedRefusal(refusal)
    void workspacesQuery.refetch()
    void sessionsQuery.refetch()
  }

  return (
    <div className="absolute inset-0 flex flex-col" data-testid="omnipus-chat-screen">
      <ScreenHeader
        title="Omnipus"
        actions={
          <>
          <AgentMark agent={omnipus} name="Omnipus" size={18} decorative={false} />
          <IconButton
            aria-label="Omnipus settings"
            title="Omnipus settings"
            data-testid="omnipus-chat-settings"
            onClick={() => void navigate({ to: '/settings', search: { tab: 'system-agents' } })}
            className="h-auto w-auto rounded p-[var(--space-1)] text-[var(--color-muted)] hover:bg-[var(--color-surface-2)] hover:text-[var(--color-secondary)]"
          >
            <GearSix size={16} />
          </IconButton>
          </>
        }
      />
      <div className="relative flex-1 min-h-0">
        {attached && mainId ? (
          <>
            <ChatScreen />
            <LibraryOpenNotice sessionId={mainId} />
          </>
        ) : unavailable ? (
          <div className="flex h-full items-center justify-center px-[var(--space-3)]">
            <ErrorState message="Omnipus unavailable" onRetry={retry} />
          </div>
        ) : (
          <div
            className="flex h-full flex-col items-center justify-center gap-[var(--space-2-5)]"
            aria-live="polite"
            data-testid="omnipus-chat-opening"
          >
            <div
              className="h-8 w-8 rounded-full border-2 border-[var(--color-accent)] border-t-transparent animate-spin"
              aria-hidden="true"
            />
            <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">{mainId && !connected ? 'Connecting…' : 'Opening Omnipus…'}</p>
          </div>
        )}
      </div>
    </div>
  )
}
