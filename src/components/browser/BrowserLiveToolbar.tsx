// Row B of the live-browser chrome: navigation, omnibox, identity, mode toggles.

import type { FormEvent, RefObject } from 'react'
import {
  ArrowsClockwise,
  CaretLeft,
  ChatCircleDots,
  Eye,
  Robot,
  SpeakerHigh,
  SpeakerSlash,
  SpinnerGap,
  WarningCircle,
  X,
} from '@phosphor-icons/react'
import { cn } from '@/lib/utils'
import { IconButton } from '@/components/ui/icon-button'
import { Input } from '@/components/ui/input'
import { AgentMark } from '@/components/agents/AgentMark'
import type { Agent } from '@/lib/api'
import type { LiveStatus, VisualState } from './browserLiveViewModel'

// Toolbar icon buttons share ONE shape (operator direction, 2026-08-04: "the
// buttons should be icons ... it needs to be flatter"). Back, refresh, annotate,
// mute and the degraded-retry all render as a bare 32px glyph with no border and
// no fill — the frames and pill backgrounds made a row of five controls read as
// five competing objects. Hover is the only chrome; active state is carried by
// COLOUR PLUS `aria-pressed`, never colour alone. The coarse-pointer floor keeps
// the WCAG 2.5.8 target even though the visual box shrank. Written literally at
// each JSX site below (not a shared constant referenced across files) — the
// design-system spacing/colour locks only verify a literal class string at its
// own className site.
const TOOLBAR_ICON_BTN =
  'shrink-0 flex h-8 w-8 items-center justify-center rounded-md transition-colors ' +
  'text-[var(--color-muted)] hover:bg-[var(--color-surface-2)] hover:text-[var(--color-secondary)] ' +
  'disabled:cursor-not-allowed disabled:opacity-40 ' +
  'pointer-coarse:min-h-[44px] pointer-coarse:min-w-[44px]'

type StatusChipKey = VisualState | 'watch-only' | 'connecting' | 'disconnected'

function statusChipKeyFor({ connected, visualState, statusState, watchOnly }: {
  connected: boolean
  visualState: VisualState
  statusState: LiveStatus
  watchOnly: boolean
}): StatusChipKey {
  if (watchOnly) return 'watch-only'
  if (visualState !== 'idle' || connected) return visualState
  return statusState === 'disconnected' ? 'disconnected' : 'connecting'
}

// Keep the literal class definitions local so the design-system locks can
// resolve them. Words and icons convey the status without relying on colour.
function resolveStatusChip(key: StatusChipKey, agentDisplayName: string) {
  switch (key) {
    case 'agent-working':
      return { label: `${agentDisplayName} is browsing…`, Icon: Robot, textClass: 'text-[var(--color-info)]', dotClass: 'bg-[var(--color-info)]', pulse: true }
    case 'annotating':
      return { label: "You're annotating", Icon: ChatCircleDots, textClass: 'text-[var(--color-accent)]', dotClass: 'bg-[var(--color-accent)]', pulse: false }
    case 'error':
      return { label: 'Error', Icon: WarningCircle, textClass: 'text-[var(--color-error)]', dotClass: 'bg-[var(--color-error)]', pulse: false }
    case 'connecting':
      return { label: 'Connecting…', Icon: SpinnerGap, textClass: 'text-[var(--color-muted)]', dotClass: 'bg-[var(--color-muted)]', pulse: false }
    case 'disconnected':
      return { label: 'Reconnecting…', Icon: SpinnerGap, textClass: 'text-[var(--color-muted)]', dotClass: 'bg-[var(--color-muted)]', pulse: false }
    case 'watch-only':
      return { label: 'Watch only', Icon: Eye, textClass: 'text-[var(--color-muted)]', dotClass: 'bg-[var(--color-muted)]', pulse: false }
    default:
      return { label: '', Icon: Eye, textClass: 'text-[var(--color-muted)]', dotClass: 'bg-[var(--color-muted)]', pulse: false }
  }
}

export function BrowserLiveToolbar({
  connected,
  annotateMode,
  urlInput,
  onUrlChange,
  onUrlFocus,
  onUrlBlur,
  onOmniboxSubmit,
  onToolbarNav,
  addressBarRef,
  resolvedAgent,
  agentDisplayName,
  visualState,
  statusState,
  watchOnly,
  permissionPending,
  canAnnotate,
  onToggleAnnotate,
  showMute,
  videoMuted,
  onToggleMute,
}: {
  connected: boolean
  annotateMode: boolean
  urlInput: string
  onUrlChange: (value: string) => void
  onUrlFocus: () => void
  onUrlBlur: () => void
  onOmniboxSubmit: (e: FormEvent) => void
  onToolbarNav: (kind: 'navigate_back' | 'reload' | 'stop_loading') => void
  addressBarRef: RefObject<HTMLInputElement | null>
  resolvedAgent: Agent | undefined
  agentDisplayName: string
  visualState: VisualState
  statusState: LiveStatus
  watchOnly: boolean
  /** The server has not said yet whether this viewer may use the browser. */
  permissionPending?: boolean
  canAnnotate: boolean
  onToggleAnnotate: () => void
  showMute: boolean
  videoMuted: boolean
  onToggleMute: () => void
}) {
  const statusKey = statusChipKeyFor({ connected, visualState, statusState, watchOnly })
  const statusChip = resolveStatusChip(statusKey, agentDisplayName)
  const addressDisabled = watchOnly || permissionPending
  const navigationDisabled = !connected || addressDisabled
  return (
    /* == Row B: toolbar ============================================
        [back] [refresh] [address] then the status/identity chips and the
        mode toggles that used to occupy their own row above the tabs. The
        address field is deliberately no longer the full width of the panel;
        it gives that space to the controls, which is what removes the row.

        Only the address input is wrapped in the <form>. Enter-to-submit is
        all the form was ever for, and keeping the toggles outside it avoids
        implying they take part in submission. */
    <div className="flex min-h-chrome-header shrink-0 flex-wrap items-center gap-[var(--space-1)] px-[var(--space-2)]">
      <IconButton
        onClick={() => onToolbarNav('navigate_back')}
        disabled={navigationDisabled}
        aria-label="Go back"
        title="Back"
        className={TOOLBAR_ICON_BTN}
      >
        <CaretLeft size={16} weight="bold" />
      </IconButton>
      <IconButton
        onClick={() => onToolbarNav('reload')}
        disabled={navigationDisabled}
        aria-label="Refresh page"
        title="Refresh"
        className={TOOLBAR_ICON_BTN}
      >
        <ArrowsClockwise size={15} />
      </IconButton>
      <IconButton
        onClick={() => onToolbarNav('stop_loading')}
        disabled={navigationDisabled || annotateMode}
        aria-label="Stop loading"
        title="Stop loading"
        className={TOOLBAR_ICON_BTN}
      >
        <X size={15} />
      </IconButton>
      {/* min-w floor is load-bearing, not cosmetic: with `min-w-0 flex-1`
          alone the field collapsed to 23px on a 575px row (measured on UAT
          v59) once the chips and toggles were added beside it — flex happily
          takes a min-content:0 item to zero. The floor makes "the address bar
          stays usable" a guarantee instead of an arithmetic coincidence that
          holds only until the next control is added. */}
      <form
        onSubmit={(e) => {
          if (addressDisabled) e.preventDefault()
          else onOmniboxSubmit(e)
        }}
        className="flex min-w-[120px] flex-1 items-center"
      >
        <Input
          ref={addressBarRef}
          type="text"
          value={urlInput}
          disabled={addressDisabled}
          onChange={(e) => onUrlChange(e.target.value)}
          onFocus={onUrlFocus}
          onBlur={onUrlBlur}
          placeholder="Search or enter a URL…"
          aria-label="Address bar"
          className="h-8 flex-1 text-[length:var(--type-utility-xs-size)]"
        />
      </form>
      <div className="flex min-w-0 max-w-full shrink-0 items-center gap-[var(--space-1)]">
        <span
          data-testid="browser-live-agent-chip"
          title={`${agentDisplayName}'s browser`}
          className="flex shrink-0 items-center gap-[var(--space-1)] px-[var(--space-1)] text-[length:var(--type-caption-size)] font-medium text-[var(--color-secondary)] whitespace-nowrap"
        >
          <AgentMark agent={resolvedAgent} name={agentDisplayName} size={18} />
          {/* Avatar always; the NAME yields first when the row is tight —
              identity survives as the coloured avatar, and the full name is in
              this chip's own `title`. */}
          <span className="hidden max-w-[140px] truncate xl:inline">{agentDisplayName}</span>
        </span>
        {statusChip.label && (
          <span
            data-testid="browser-live-status-chip"
            className={cn('flex min-w-0 max-w-full items-center gap-[var(--space-1)] px-[var(--space-1)] text-[length:var(--type-caption-size)] font-medium', statusChip.textClass)}
          >
            <span
              aria-hidden="true"
              className={cn('h-1.5 w-1.5 shrink-0 rounded-full', statusChip.dotClass, statusChip.pulse && 'motion-safe:animate-pulse')}
            />
            <statusChip.Icon className="shrink-0" size={12} weight={statusChip.pulse ? 'fill' : 'regular'} />
            <span className="min-w-0 wrap-anywhere">{statusChip.label}</span>
          </span>
        )}
        {canAnnotate && (
          <IconButton
            onClick={onToggleAnnotate}
            disabled={!connected}
            aria-label={annotateMode ? 'Exit annotate mode' : 'Annotate a region'}
            title={annotateMode ? 'Exit annotate mode' : 'Drag a region (or click a spot) to comment on it'}
            aria-pressed={annotateMode}
            className={cn(TOOLBAR_ICON_BTN, annotateMode ? 'text-[var(--color-accent)]' : undefined)}
          >
            <ChatCircleDots size={16} weight={annotateMode ? 'fill' : 'regular'} />
          </IconButton>
        )}
        {showMute && (
          <IconButton
            onClick={onToggleMute}
            aria-label={videoMuted ? 'Unmute audio' : 'Mute audio'}
            title={videoMuted ? 'Unmute audio' : 'Mute audio'}
            aria-pressed={!videoMuted}
            data-testid="browser-live-mute-toggle"
            className={TOOLBAR_ICON_BTN}
          >
            {videoMuted ? <SpeakerSlash size={16} /> : <SpeakerHigh size={16} />}
          </IconButton>
        )}
      </div>
    </div>
  )
}
