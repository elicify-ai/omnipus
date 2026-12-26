// SignInSection — Settings → Sign-in (#1096, signed-in-browsers-spec.md
// FR-090, FR-103, FR-106, "UI Screens and States" S1–S6 and the outcome
// table; dataset D-17).
//
// One card list of the browsers signed in to this account. The current
// browser is first with the "This browser" badge and no End button. End and
// "Sign out other browsers…" act at once after a confirmation; they are not
// Settings drafts, so nothing registers with the Save bar. Every operation
// ends on the client within 15 seconds (FR-106, lib/answerLimit.ts) and the
// list reloads after every action, success or not. The outcome is announced
// once, in this section's polite live region, after the reload finished.
// A 401 on the section's own request rides queryClient.ts::handleAuthError's
// fresh validity recheck, and only its verdict signs out (FR-097, CA ruling
// R2, 20 Dec 2026); a kept session reads it as an error answer.
//
// The list is local state rather than a cached query: it must reload after
// every action, keep the stale rows when a reload fails (S5a), and never
// show a cached list from another sign-in.

import { useCallback, useEffect, useRef, useState } from 'react'
import { Browser, CheckCircle, Desktop, DeviceMobile, DeviceTablet } from '@phosphor-icons/react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Callout, CalloutActions, CalloutDescription } from '@/components/ui/callout'
import { Card } from '@/components/ui/card'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { Empty, EmptyHeader, EmptyTitle } from '@/components/ui/empty'
import { Skeleton } from '@/components/ui/skeleton'
import { Spinner } from '@/components/ui/spinner'
import { ApiError } from '@/lib/api-error'
import {
  endBrowserSession,
  listBrowserSessions,
  signOutOtherBrowsers,
  type BrowserSession,
} from '@/lib/api/browserSessions'
import { failureKind, withAnswerLimit } from '@/lib/answerLimit'
import { isForceLoggingOut } from '@/lib/authLogout'
import { handleAuthError } from '@/lib/queryClient'
import { formatRelative } from '@/lib/formatRelative'
import { useSettingsShell } from './SettingsShellContext'
import { settingsRow } from './settingsSections'

const LIMIT_LINE =
  'Up to 10 browsers stay signed in at once. Signing in on an 11th ends the one used longest ago. After the server restarts, browsers not used since then are ended first, earliest sign-in first.'

// "UI Screens and States": the only two reasons an error line names.
const REASON_NO_ANSWER = 'no answer was received from the server'
const REASON_ERROR_ANSWER = 'the server answered with an error'

type Failure = 'no_answer' | 'error_answer'
type LoadResult = { ok: true; sessions: BrowserSession[] } | { ok: false; failure: Failure }

type Dialog = { kind: 'end'; id: string; label: string } | { kind: 'bulk' }

/** Where focus goes once the reload after an action finished (spec, Accessibility). */
type FocusTarget = { kind: 'after-end'; index: number } | { kind: 'heading' } | null

function reasonText(failure: Failure): string {
  return failure === 'no_answer' ? REASON_NO_ANSWER : REASON_ERROR_ANSWER
}

function staleText(failure: Failure): string {
  return `The list could not be refreshed: ${reasonText(failure)}. It may be out of date.`
}

/** One line of the S6 outcome region. */
type AnnouncementLine = { text: string; screenReaderOnly: boolean }

function outcomeLine(text: string): AnnouncementLine {
  return { text, screenReaderOnly: false }
}

/** The S5a text, announced in the region but drawn only by the warning Callout. */
function staleLine(failure: Failure): AnnouncementLine {
  return { text: staleText(failure), screenReaderOnly: true }
}

/**
 * How a failed request of this section ended (FR-097, CA ruling R2): a 401
 * first runs handleAuthError's fresh validity recheck, which signs out only
 * on an 'unauthorized' verdict. Returns 'signed_out' when this browser is
 * now being signed out; a kept session ('ok' or 'transient') reads the 401
 * as an error answer.
 */
async function classifyFailure(err: unknown): Promise<Failure | 'signed_out'> {
  const kind = failureKind(err)
  if (kind !== 'unauthorized') return kind
  await handleAuthError(err)
  return isForceLoggingOut() ? 'signed_out' : 'error_answer'
}

function DeviceIcon({ kind }: { kind: BrowserSession['device_kind'] }) {
  const className = 'size-[var(--icon-size-medium)] shrink-0 text-[var(--color-muted)]'
  if (kind === 'desktop') return <Desktop aria-hidden="true" className={className} />
  if (kind === 'phone') return <DeviceMobile aria-hidden="true" className={className} />
  if (kind === 'tablet') return <DeviceTablet aria-hidden="true" className={className} />
  return <Browser aria-hidden="true" className={className} />
}

function SessionRow({
  session,
  disabled,
  onEnd,
}: {
  session: BrowserSession
  disabled: boolean
  onEnd: (session: BrowserSession) => void
}) {
  return (
    <li className="flex items-center gap-[var(--space-3)] px-[var(--space-3)] py-[var(--space-2-5)]">
      <DeviceIcon kind={session.device_kind} />
      <div className="flex min-w-0 flex-1 flex-col gap-[var(--space-0-5)]">
        <div className="flex flex-wrap items-center gap-[var(--space-2)]">
          {/* The label is rendered as text, never as markup (D-16 row 13). */}
          <span className="truncate text-[length:var(--type-body-compact-size)] font-medium text-[var(--color-secondary)]">
            {session.label}
          </span>
          {session.current && (
            <Badge variant="secondary" className="gap-[var(--space-1)]">
              <CheckCircle aria-hidden="true" className="size-[var(--icon-size-small)]" />
              This browser
            </Badge>
          )}
        </div>
        <span className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">
          Signed in {formatRelative(session.signed_in_at)}
          {' · '}
          {session.last_used_at ? `Last used ${formatRelative(session.last_used_at)}` : 'Not used since the server restarted'}
        </span>
      </div>
      {!session.current && (
        <Button
          variant="outline"
          size="sm"
          disabled={disabled}
          data-end-id={session.id}
          aria-label={`End ${session.label}`}
          onClick={() => onEnd(session)}
        >
          End
        </Button>
      )}
    </li>
  )
}

export function SignInSection() {
  const shell = useSettingsShell()
  const containerRef = useRef<HTMLDivElement>(null)

  const [sessions, setSessions] = useState<BrowserSession[] | null>(null)
  const [initialFailure, setInitialFailure] = useState<Failure | null>(null)
  const [loadingInitial, setLoadingInitial] = useState(true)
  const [staleFailure, setStaleFailure] = useState<Failure | null>(null)
  const [checkingList, setCheckingList] = useState(false)
  // `seq` re-keys the lines, so the same text twice in a row is announced again.
  // A `screenReaderOnly` line is the S5a text: the warning Callout already
  // shows it, so it is announced but not drawn a second time.
  const [announcement, setAnnouncement] = useState<{ seq: number; lines: AnnouncementLine[] }>({ seq: 0, lines: [] })
  const [dialog, setDialog] = useState<Dialog | null>(null)
  const [pending, setPending] = useState(false)
  const pendingRef = useRef(false)
  const [focusTarget, setFocusTarget] = useState<FocusTarget>(null)
  const mountedRef = useRef(true)

  useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
    }
  }, [])

  /** null: this browser is being signed out (a confirmed 401); stop here. */
  const fetchList = useCallback(async (): Promise<LoadResult | null> => {
    try {
      const list = await withAnswerLimit((signal) => listBrowserSessions(signal))
      return { ok: true, sessions: list.sessions }
    } catch (err) {
      const failure = await classifyFailure(err)
      return failure === 'signed_out' ? null : { ok: false, failure }
    }
  }, [])

  // S1 → S2 / S3.
  const loadInitial = useCallback(async () => {
    setLoadingInitial(true)
    setInitialFailure(null)
    const result = await fetchList()
    if (!mountedRef.current || !result) return
    setLoadingInitial(false)
    if (result.ok) setSessions(result.sessions)
    else setInitialFailure(result.failure)
  }, [fetchList])

  useEffect(() => {
    void loadInitial()
  }, [loadInitial])

  /**
   * S5: reload with the rows kept; a failure keeps them and shows S5a.
   * Nothing is applied until the caller calls `apply`, so the list, the S5a
   * warning and the announcement land in one render (CA ruling R4: the
   * warning and its announcement appear together).
   */
  const reload = useCallback(async (): Promise<{ failure: Failure | null; apply: () => void } | 'signed_out'> => {
    const result = await fetchList()
    if (!result) return 'signed_out'
    if (result.ok) {
      return {
        failure: null,
        apply: () => {
          setSessions(result.sessions)
          setStaleFailure(null)
        },
      }
    }
    return { failure: result.failure, apply: () => setStaleFailure(result.failure) }
  }, [fetchList])

  // One announcement: the outcome line, plus the S5a text when the reload
  // failed and no outcome line already says so (CA ruling R4). Each line is
  // its own element inside the one polite status region.
  const announce = (lines: AnnouncementLine[]) => {
    setAnnouncement((prev) => ({ seq: prev.seq + 1, lines }))
  }

  // S6: the text of the last outcome stays until the next action starts.
  const clearAnnouncement = () => {
    setAnnouncement((prev) => ({ seq: prev.seq, lines: [] }))
  }

  const retryReload = async () => {
    clearAnnouncement()
    const refreshed = await reload()
    if (refreshed === 'signed_out' || !mountedRef.current) return
    refreshed.apply()
    if (refreshed.failure) announce([staleLine(refreshed.failure)])
  }

  const finishPending = () => {
    pendingRef.current = false
    setPending(false)
    setDialog(null)
  }

  const runEnd = async (id: string, label: string) => {
    pendingRef.current = true
    setPending(true)
    clearAnnouncement()
    const index = sessions?.findIndex((s) => s.id === id) ?? -1
    let outcome: 'done' | 'gone' | Failure
    let failedWith: unknown = null
    try {
      await withAnswerLimit((signal) => endBrowserSession(id, signal))
      outcome = 'done'
    } catch (err) {
      if (err instanceof ApiError && err.status === 404 && err.code === 'browser_session_not_found') outcome = 'gone'
      else {
        outcome = 'error_answer'
        failedWith = err
      }
    }
    if (failedWith !== null) {
      // A 401 waits for the recheck's verdict (CA ruling R2).
      const failure = await classifyFailure(failedWith)
      if (failure === 'signed_out') {
        if (mountedRef.current) finishPending()
        return
      }
      outcome = failure
    }
    if (!mountedRef.current) return
    finishPending()

    if (outcome === 'no_answer') setCheckingList(true)
    const refreshed = await reload()
    if (!mountedRef.current || refreshed === 'signed_out') return
    const refreshFailure = refreshed.failure
    refreshed.apply()
    setCheckingList(false)

    if (outcome === 'no_answer') {
      announce([
        outcomeLine(
          refreshFailure
            ? `No answer was received for ending ${label}, and the list could not be refreshed. It may be out of date.`
            : `No answer was received for ending ${label}. The list below has been refreshed.`,
        ),
      ])
    } else {
      const line =
        outcome === 'done'
          ? `${label} is signed out.`
          : outcome === 'gone'
            ? 'That browser was already signed out.'
            : `Ending ${label} answered with an error. The list below shows the current state.`
      announce(refreshFailure ? [outcomeLine(line), staleLine(refreshFailure)] : [outcomeLine(line)])
    }

    if (outcome === 'gone') setFocusTarget({ kind: 'heading' })
    else setFocusTarget({ kind: 'after-end', index })
  }

  const runBulk = async () => {
    pendingRef.current = true
    setPending(true)
    clearAnnouncement()
    let outcome: { ended: number } | Failure
    try {
      const answer = await withAnswerLimit((signal) => signOutOtherBrowsers(signal))
      outcome = { ended: answer.ended }
    } catch (err) {
      // A 401 waits for the recheck's verdict (CA ruling R2).
      const failure = await classifyFailure(err)
      if (failure === 'signed_out') {
        if (mountedRef.current) finishPending()
        return
      }
      outcome = failure
    }
    if (!mountedRef.current) return
    finishPending()

    if (outcome === 'no_answer') setCheckingList(true)
    const refreshed = await reload()
    if (!mountedRef.current || refreshed === 'signed_out') return
    const refreshFailure = refreshed.failure
    refreshed.apply()
    setCheckingList(false)

    if (outcome === 'no_answer') {
      announce([
        outcomeLine(
          refreshFailure
            ? 'No answer was received for signing out other browsers, and the list could not be refreshed. It may be out of date.'
            : 'No answer was received for signing out other browsers. The list below has been refreshed.',
        ),
      ])
    } else {
      let line: string
      if (typeof outcome === 'object') {
        const n = outcome.ended
        line = n === 0 ? 'No other browsers were signed in.' : n === 1 ? '1 other browser is signed out.' : `${n} other browsers are signed out.`
      } else {
        line = 'Signing out other browsers answered with an error. The list below shows the current state.'
      }
      announce(refreshFailure ? [outcomeLine(line), staleLine(refreshFailure)] : [outcomeLine(line)])
    }
    setFocusTarget({ kind: 'heading' })
  }

  // Focus after a completed action (spec, Accessibility): the End button of
  // the row now at the removed row's place, else the previous row's End,
  // else "Sign out other browsers…", else the section heading. A row that is
  // still listed keeps the focus the dialog returned to its End button.
  useEffect(() => {
    if (!focusTarget || pending) return
    setFocusTarget(null)
    const container = containerRef.current
    if (!container) return
    const heading = () => shell.focusHeading?.()
    if (focusTarget.kind === 'heading') {
      heading()
      return
    }
    const rows = sessions ?? []
    const active = document.activeElement
    if (active instanceof HTMLElement && active.isConnected && container.contains(active)) return
    const endButton = (row: BrowserSession | undefined): HTMLElement | null => {
      if (!row || row.current) return null
      const el = container.querySelector<HTMLButtonElement>(`[data-end-id="${CSS.escape(row.id)}"]`)
      return el && !el.disabled ? el : null
    }
    const target =
      endButton(rows[focusTarget.index]) ??
      endButton(rows[focusTarget.index - 1]) ??
      container.querySelector<HTMLButtonElement>('[data-bulk-sign-out]:not(:disabled)')
    if (target) target.focus()
    else heading()
  }, [focusTarget, pending, sessions, shell])

  const others = (sessions ?? []).filter((s) => !s.current)

  const onDialogOpenChange = (open: boolean) => {
    // S4: Escape and Cancel do nothing while the request is pending.
    if (!open && pendingRef.current) return
    if (!open) setDialog(null)
  }

  return (
    <div ref={containerRef} className="space-y-[var(--space-4)]">
      <p className="text-[length:var(--type-body-compact-size)] text-[var(--color-muted)]">{LIMIT_LINE}</p>

      {/* FR-075: the search row "Signed-in browsers" exists in every state
          (loading, failed, loaded), so a search jump always finds and marks it. */}
      <div {...settingsRow('Signed-in browsers')} className="space-y-[var(--space-3)]">
        <div>
          <p className="text-[length:var(--type-body-compact-size)] font-medium text-[var(--color-secondary)]">
            Signed-in browsers
          </p>
          {/* S6: one polite announcement per action, after the reload; no toast.
              The outcome text is drawn here, above the list it refers to ("The
              list below …"). The region stays mounted, empty between outcomes,
              so a screen reader hears the first message too. Each drawn line
              carries its own top gap, so an empty region adds no space. */}
          <div role="status" aria-live="polite">
            {announcement.lines.map((line) => (
              <p
                key={`${announcement.seq}-${line.text}`}
                className={
                  line.screenReaderOnly
                    ? 'sr-only'
                    : 'mt-[var(--space-2)] text-[length:var(--type-body-compact-size)] text-[var(--color-secondary)]'
                }
              >
                {line.text}
              </p>
            ))}
          </div>
        </div>

        {loadingInitial && (
          <div className="space-y-[var(--space-3)]">
            <Spinner label="Loading Sign-in…" />
            <Card>
              <ul aria-busy="true" aria-label="Signed-in browsers" className="divide-y divide-[var(--color-border)]">
                {[0, 1, 2].map((i) => (
                  <li key={i} className="px-[var(--space-3)] py-[var(--space-2-5)]">
                    <Skeleton className="h-[var(--space-5)] w-full" />
                  </li>
                ))}
              </ul>
            </Card>
          </div>
        )}

        {!loadingInitial && initialFailure && (
          <Callout variant="error">
            <CalloutDescription>Signed-in browsers could not be loaded: {reasonText(initialFailure)}.</CalloutDescription>
            <CalloutActions>
              <Button variant="outline" size="sm" onClick={() => void loadInitial()}>
                Retry
              </Button>
            </CalloutActions>
          </Callout>
        )}

        {!loadingInitial && sessions && (
          <>
            {/* S5a: role="note" — never an alert; it is announced once through
                the status region above when no outcome line says it (#1096,
                signed-in-browsers-spec.md outcome table). */}
            {staleFailure && (
              <Callout variant="warning" role="note">
                <CalloutDescription>{staleText(staleFailure)}</CalloutDescription>
                <CalloutActions>
                  <Button variant="outline" size="sm" onClick={() => void retryReload()}>
                    Retry
                  </Button>
                </CalloutActions>
              </Callout>
            )}
            {checkingList && <Spinner label="Checking the list…" />}
            <Card>
              <ul aria-label="Signed-in browsers" className="divide-y divide-[var(--color-border)]">
                {sessions.map((session) => (
                  <SessionRow
                    key={session.id}
                    session={session}
                    disabled={pending}
                    onEnd={(s) => setDialog({ kind: 'end', id: s.id, label: s.label })}
                  />
                ))}
              </ul>
            </Card>
            {/* FR-075: the "Sign out other browsers" row holds the button, or the
                line that says there is nothing to sign out. */}
            <div {...settingsRow('Sign out other browsers')}>
              {others.length === 0 ? (
                <Empty>
                  <EmptyHeader>
                    <EmptyTitle>No other browsers are signed in</EmptyTitle>
                  </EmptyHeader>
                </Empty>
              ) : (
                <Button variant="outline" data-bulk-sign-out="" disabled={pending} onClick={() => setDialog({ kind: 'bulk' })}>
                  Sign out other browsers…
                </Button>
              )}
            </div>
          </>
        )}
      </div>

      <ConfirmDialog
        open={dialog?.kind === 'end'}
        onOpenChange={onDialogOpenChange}
        destructive
        title="End this browser's sign-in?"
        description={dialog?.kind === 'end' ? `${dialog.label} will be signed out. You stay signed in here.` : ''}
        cancelLabel="Cancel"
        confirmLabel={pending ? 'Ending…' : 'End sign-in'}
        pending={pending}
        onConfirm={() => {
          if (dialog?.kind === 'end' && !pendingRef.current) void runEnd(dialog.id, dialog.label)
        }}
      />
      <ConfirmDialog
        open={dialog?.kind === 'bulk'}
        onOpenChange={onDialogOpenChange}
        destructive
        size="wide"
        title="Sign out other browsers?"
        description="Every browser except this one will be signed out. You stay signed in here."
        cancelLabel="Cancel"
        confirmLabel={pending ? 'Signing out…' : 'Sign out other browsers'}
        pending={pending}
        onConfirm={() => {
          if (!pendingRef.current) void runBulk()
        }}
      />
    </div>
  )
}
