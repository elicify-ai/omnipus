// ActivityBar — compact, non-scrolling indicator showing live background
// agent/shell activity (native delegate spans, external-CLI 3rd-party
// delegate spans, and background `bash` runs). Click opens the ActivityPanel
// slide-out for full detail.
//
// Mounted once by OmnipusComposer (composer/OmnipusComposer.tsx), rendered BELOW the
// composer card, bare on the shell background. Renders NOTHING when there is
// no entry point and the sheet is closed — mirroring
// RateLimitIndicator's own precedent of conditional mounting rather than
// showing an empty/idle state (found via /visual-qa live inspection: an
// always-visible, full-width "No active background work" bar reads as
// noise, not signal, exactly the kind of ambient clutter the Activity Bar
// was designed to REPLACE, not reintroduce). When something is running, the
// indicator is a compact, content-sized pill (no forced full-width stretch)
// so a single running item doesn't visually dominate the composer area.
//
// Fix 1 (2026-07-16): the bar/panel pair now ALSO stays mounted while (a)
// panelOpen is true — an open panel must never vanish mid-inspection just
// because the last running item finished a beat earlier — or (b)
// recentlyFinished still retains any error/interrupted/timeout item, shown
// via a distinct failed-state pill variant (red dot + "N failed", no
// spinner). This replaces an earlier, now-false premise ("completion is
// already narrated in the chat itself, so the bar doesn't need to be the
// system of record for it") that died the moment delegation/background-bash
// cards were hidden from the thread by default (toolVisibility.ts) — a
// failed background span or bash session can now be genuinely invisible
// everywhere else at idle, so the panel is the designated failure-
// transparency surface and must stay reachable for it. When neither pill
// is visible, retained background work in the selected chat can instead
// make the sheet reachable through the quiet Open Activity control.
//
// Delegation chat surface (D5): two pills, one panel. Agents mounts for an
// open agent child (queued included) or a retained agent failure; its
// NUMBER is runningChildren (ADR-091 FR-E-005 — lifecycleState 'running'
// only, so bash and queued children are not counted). A judge verdict is
// not an agent failure, even when the goal was missed (status 'error').
// Commands mounts for background bash, a retained bash failure, or (F-a,
// 2026-12-05) a background command whose SUCCESSFUL finish (or deliberate
// stop) the client observed within FINISHED_COMMAND_RETENTION_MS — five
// minutes, documented in useRunningActivity.ts — shown as "N finished", so a
// just-finished command's done row stays readable after nothing is running
// any more (VA-11c on e305184d1: after one poll the pill vanished and the
// done row in the panel became unreachable). Once the window passes with
// nothing running and no failure retained, the quiet idle case unmounts the
// bar again exactly as before. Each pill also stays while the panel it
// opened is still open. Commands opens that same panel scrolled to the
// background-commands section, or to the retained failed command when none
// are still running.

import { useLayoutEffect, useRef, useState, type MouseEvent, type ReactNode, type RefObject } from 'react'
import { ArrowsClockwise, CaretRight, ClockCounterClockwise } from '@phosphor-icons/react'
import { ActivityAvatar } from './ActivityAvatar'
import { AvatarStack } from '@/components/ui/avatar-stack'
import { ActivityPanel } from './ActivityPanel'
import { Button } from '@/components/ui/button'
import { IconButton } from '@/components/ui/icon-button'
import { finishedObservedWithinRetention, useRunningActivity } from '@/hooks/useRunningActivity'
import type { ActivityItem } from '@/hooks/useRunningActivity'
import { workspaceEntryBlocksSend } from '@/lib/nav/workspaceEntry'
import { statusDot } from '@/lib/toolStatusConfig'
import { useAttachRefusalStore } from '@/store/attachRefusal'
import { useChatStore } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { useWorkspacesStore } from '@/store/workspacesStore'

const MAX_STACK_AVATARS = 4

/**
 * Status values, drawn from `recentlyFinished`, that keep the pill/panel
 * reachable at idle (Fix 1) — the failure-transparency surface now that
 * delegation/background-bash cards are hidden from the thread by default.
 * Deliberately excludes 'cancelled' (a deliberate user/operator stop, not a
 * failure) and 'success' — only genuine failure/interruption states count.
 */
function isFailedStatus(status: ActivityItem['status']): boolean {
  return status === 'error' || status === 'interrupted' || status === 'timeout'
}

/**
 * Pill status text, shared by both pills. Something still working wins, then
 * a retained failure, then whatever is left (a queue count, or "Activity"
 * when the pill is only held open).
 */
function activityLabel(activeCount: number, activeText: string, failedCount: number, idleText: string): string {
  if (activeCount > 0) return activeText
  if (failedCount > 0) return `${failedCount} failed`
  return idleText
}

const PILL_CLASS =
  'h-auto max-w-full justify-start self-start rounded-full border border-[var(--color-border)] bg-[var(--color-surface-1)] px-[var(--space-2-5)] py-[var(--space-1)] text-left text-[length:var(--type-utility-xs-size)] hover:bg-[var(--color-surface-3)] hover:text-[var(--color-secondary)]'

/** Which pill opened the panel — that pill stays mounted while the panel is open (Fix 1), the other does not (D5). */
type PillKind = 'agents' | 'commands'

function ActivityPill({
  testId,
  labelTestId,
  name,
  label,
  spinning,
  failed,
  expanded,
  onClick,
  leading,
}: {
  testId: string
  labelTestId: string
  name: string
  label: string
  spinning: boolean
  failed: boolean
  expanded: boolean
  onClick: (event: MouseEvent<HTMLButtonElement>) => void
  leading?: ReactNode
}) {
  return (
    <Button
      type="button"
      variant="ghost"
      data-testid={testId}
      onClick={onClick}
      aria-haspopup="dialog"
      aria-expanded={expanded}
      aria-label={`${name} — ${label}`}
      className={PILL_CLASS}
    >
      {leading}
      {spinning ? (
        <ArrowsClockwise size={12} className="shrink-0 animate-spin text-[var(--color-accent)]" aria-hidden="true" />
      ) : failed ? (
        statusDot('bg-[var(--color-error)]')
      ) : (
        statusDot('bg-[var(--color-muted)]')
      )}
      <span className="shrink-0 font-medium text-[var(--color-secondary)]">{name}</span>
      <span
        data-testid={labelTestId}
        className={`min-w-0 truncate font-medium ${failed && !spinning ? 'text-[var(--color-error)]' : 'text-[var(--color-secondary)]'}`}
      >
        {label}
      </span>
      <CaretRight size={12} className="shrink-0 text-[var(--color-muted)]" aria-hidden="true" />
    </Button>
  )
}

type ActivityBarProps = {
  messageInputRef?: RefObject<HTMLTextAreaElement | null>
  accessLost?: boolean
}

type ActivityOpening = { button: HTMLButtonElement; closing: boolean }

export function ActivityBar({ messageInputRef, accessLost = false }: ActivityBarProps = {}) {
  const sessionId = useSessionStore((s) => s.activeSessionId)
  const workspaceId = useWorkspacesStore((s) => s.activeWorkspaceId)
  const workspaceEntryBlocked = useSessionStore((s) => workspaceEntryBlocksSend(s, workspaceId))
  const refused = useAttachRefusalStore((s) => s.refusal !== null && s.refusal.sessionId === sessionId)
  if (refused) return null
  const accessBlocked = accessLost || workspaceEntryBlocked
  // Opening state belongs to this chat, not to the composer that hosts it.
  return <ChatActivityBar
    key={JSON.stringify([workspaceId, sessionId, accessBlocked])}
    sessionId={sessionId}
    workspaceId={workspaceId}
    accessLost={accessBlocked}
    messageInputRef={messageInputRef}
  />
}

function ChatActivityBar({ sessionId, workspaceId, accessLost, messageInputRef }: ActivityBarProps & {
  sessionId: string | null
  workspaceId: string | null
}) {
  // The Agents NUMBER is runningChildren (isRunningAgentChild: kind 'agent'
  // and lifecycleState 'running'). The mount gate is wider: any open agent
  // span, including queued — a queued launch emits subagent_start then
  // subagent_state(queued), so runningChildren stays 0 until Dispatch
  // (steer_launcher.go::publishSteeredLaunch). Bash never enters that count.
  const { runningChildren, runningChildItems, running, recentlyFinished } = useRunningActivity()
  const [panelOpen, setPanelOpen] = useState(false)
  const [heldByPanel, setHeldByPanel] = useState<PillKind | null>(null)
  const [scrollRequest, setScrollRequest] = useState<{ section: 'commands'; nonce: number } | null>(null)
  const scrollNonce = useRef(0)
  const [opening, setOpening] = useState<ActivityOpening | null>(null)
  const currentOpening = useRef<ActivityOpening | null>(null)
  useLayoutEffect(() => () => {
    // Key changes and access loss unmount this chat's sheet. Its close event
    // can arrive afterwards, even if the same chat has since been reselected.
    currentOpening.current = null
  }, [])
  const ownsForeground = useChatStore((s) => {
    if (!sessionId || sessionId === '__pending') return false
    const bucket = s.sessionsById[sessionId]
    // The activity hook reads the flat mirror; prove it belongs to this chat.
    return !!bucket && bucket.messagesById === s.messagesById && bucket.toolCalls === s.toolCalls &&
      s.messages.every((message) => bucket.messagesById[message.id] === message)
  })

  const agentOpen = running.some((item) => item.kind === 'agent') ||
    recentlyFinished.some((item) => item.kind === 'agent' && item.lifecycleState === 'stopped')
  const queuedAgents = running.filter((item) => item.kind === 'agent' && item.lifecycleState === 'queued').length
  // R2 (fix round 2): only a session whose status is literally 'running'
  // counts as a running command. An unresolved row (status 'unknown' — its
  // only observed result failed the schema) is open work that holds the pill
  // open on its own, but must never be counted — or labelled — as running
  // or as finished.
  const bashRunning = running.filter((item) => item.kind === 'bash' && item.status === 'running').length
  const unresolvedCommands = running.filter((item) => item.kind === 'bash' && item.status === 'unknown').length
  // kind === 'agent' on purpose. An unmet judge verdict is also status 'error',
  // and the old `kind !== 'bash'` filter counted it as an agent failure.
  const failedAgents = recentlyFinished.filter((item) => item.kind === 'agent' && isFailedStatus(item.status))
  const failedCommands = recentlyFinished.filter((item) => item.kind === 'bash' && isFailedStatus(item.status))
  // F-a (2026-12-05): successfully-finished (or deliberately stopped)
  // background commands whose finish was observed within the retention
  // window. Date.now() is re-read every render — the hook's 1 Hz tick
  // guarantees the window re-evaluates, so the pill expires on its own.
  const recentFinishedCommands = recentlyFinished.filter(
    (item) =>
      item.kind === 'bash' &&
      !isFailedStatus(item.status) &&
      finishedObservedWithinRetention(item.key, Date.now()),
  )

  const showAgents = agentOpen || failedAgents.length > 0 || (panelOpen && heldByPanel === 'agents')
  const showCommands =
    bashRunning > 0 ||
    unresolvedCommands > 0 ||
    failedCommands.length > 0 ||
    recentFinishedCommands.length > 0 ||
    (panelOpen && heldByPanel === 'commands')
  const showIdle = !showAgents && !showCommands && ownsForeground && recentlyFinished.some(
    (item) => item.kind === 'agent'
      ? item.lifecycleState === 'completed' || item.lifecycleState === 'failed' || item.lifecycleState === 'stopped'
      : item.kind === 'bash' && (item.status === 'success' || item.status === 'error' || item.status === 'cancelled'),
  )
  // Keep the idle-opened sheet mounted without displaying a stale projection.
  const hideUnownedChatWork = panelOpen && heldByPanel === null && !ownsForeground

  const agentLabel = activityLabel(
    runningChildren,
    `${runningChildren} running`,
    failedAgents.length,
    queuedAgents > 0 ? `${queuedAgents} queued` : 'Activity',
  )
  const commandLabel = activityLabel(
    bashRunning,
    `${bashRunning} background ${bashRunning === 1 ? 'command' : 'commands'}`,
    failedCommands.length,
    // F-a: a retained fresh finish is the idle text — "N finished" — so the
    // pill names what it is holding the bar open for. Still beats plain
    // "Activity"; a retained failure wins over it via failedCount above.
    // R2: an unresolved command outranks both — its honest label is
    // "N unknown", never a finished count (unreadable status is unresolved,
    // not completed) — and holds the pill open without a window.
    unresolvedCommands > 0
      ? `${unresolvedCommands} unknown`
      : recentFinishedCommands.length > 0
        ? `${recentFinishedCommands.length} finished`
        : 'Activity',
  )

  const stackItems = runningChildItems.slice(0, MAX_STACK_AVATARS)

  function openActivity(event: MouseEvent<HTMLButtonElement>, pill: PillKind | null) {
    if (!currentOpening.current || currentOpening.current.closing) {
      const nextOpening = { button: event.currentTarget, closing: false }
      currentOpening.current = nextOpening
      setOpening(nextOpening)
    }
    setHeldByPanel(pill)
    setScrollRequest(pill === 'commands' ? { section: 'commands', nonce: ++scrollNonce.current } : null)
    setPanelOpen(true)
  }

  function changePanelOpen(open: boolean) {
    if (!open && currentOpening.current) currentOpening.current.closing = true
    setPanelOpen(open)
  }

  function restoreOpener(event: Event) {
    event.preventDefault()
    // Radix can deliver this after unmount, including after a newer opening.
    if (!opening?.closing || currentOpening.current !== opening) return
    currentOpening.current = null
    const selection = useSessionStore.getState()
    if (
      !sessionId || sessionId === '__pending' || accessLost ||
      selection.activeSessionId !== sessionId ||
      useWorkspacesStore.getState().activeWorkspaceId !== workspaceId ||
      useAttachRefusalStore.getState().refusal?.sessionId === sessionId ||
      workspaceEntryBlocksSend(selection, workspaceId)
    ) return

    const { button } = opening
    const owner = button.ownerDocument
    const sheet = event.currentTarget
    const focusIsUnclaimed = () => {
      const active = owner.activeElement
      return !active || active === owner.body || (sheet instanceof Node && sheet.contains(active))
    }
    if (!focusIsUnclaimed()) return

    if (button.isConnected && !button.matches(':disabled') && button.getAttribute('aria-disabled') !== 'true') {
      button.focus({ preventScroll: true })
      if (!focusIsUnclaimed()) return
    }
    // Only the owning composer's live input is a fallback, never another pill.
    const input = messageInputRef?.current
    if (input?.isConnected && !input.matches(':disabled') && input.getAttribute('aria-disabled') !== 'true') {
      input.focus({ preventScroll: true })
    }
  }

  return (
    <>
      {(showAgents || showCommands || showIdle) && <div className="flex flex-wrap items-center gap-[var(--space-2)]">
        {showAgents && (
          <ActivityPill
            testId="activity-bar"
            labelTestId="activity-bar-label"
            name="Agents"
            label={agentLabel}
            spinning={runningChildren > 0}
            failed={failedAgents.length > 0 && runningChildren === 0}
            expanded={panelOpen}
            onClick={(event) => openActivity(event, 'agents')}
            leading={
              // #1449: the shared AvatarStack (design-system composite). The
              // pill's count label carries the true total; the stack shows
              // exactly the capped avatars, with no overflow marker of its own.
              <AvatarStack
                size="md"
                max={stackItems.length}
                items={stackItems.map((item) => ({ key: item.key, node: <ActivityAvatar item={item} size="sm" /> }))}
              />
            }
          />
        )}
        {showCommands && (
          <ActivityPill
            testId="activity-pill-commands"
            labelTestId="activity-pill-commands-label"
            name="Commands"
            label={commandLabel}
            spinning={bashRunning > 0}
            failed={failedCommands.length > 0 && bashRunning === 0}
            expanded={panelOpen}
            onClick={(event) => openActivity(event, 'commands')}
          />
        )}
        {showIdle && (
          <IconButton
            type="button"
            size="sm"
            aria-label="Open Activity"
            aria-haspopup="dialog"
            aria-expanded={panelOpen}
            onClick={(event) => openActivity(event, null)}
          >
            <ClockCounterClockwise size={16} className="text-[var(--color-muted)]" aria-hidden="true" />
          </IconButton>
        )}
      </div>}
      <ActivityPanel
        open={panelOpen}
        onOpenChange={changePanelOpen}
        onCloseAutoFocus={restoreOpener}
        running={hideUnownedChatWork ? running.filter((item) => item.kind === 'task') : running}
        recentlyFinished={hideUnownedChatWork ? recentlyFinished.filter((item) => item.kind === 'judge') : recentlyFinished}
        scrollRequest={scrollRequest}
      />
    </>
  )
}
