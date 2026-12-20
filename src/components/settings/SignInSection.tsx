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
import { forceLogout } from '@/lib/authLogout'
import { formatRelative } from '@/lib/formatRelative'
import { useSettingsShell } from './SettingsShellContext'
import { settingsRow } from './settingsSections'

const LIMIT_LINE =
  'Up to 10 browsers stay signed in at once. Signing in on an 11th ends the one used longest ago. After the server restarts, browsers not used since then are ended first, earliest sign-in first.'

// "UI Screens and States": the only two reasons an error line names.
const REASON_NO_ANSWER = 'no answer was received from the server'
const REASON_ERROR_ANSWER = 'the server answered with an error'

type Failure = 'no_answer' | 'error_answer'
type LoadResult = { ok: true; sessions: BrowserSession[] } | { ok: false; failure: Failure | 'unauthorized' }

type Dialog = { kind: 'end'; id: string; label: string } | { kind: 'bulk' }

/** Where focus goes once the reload after an action finished (spec, Accessibility). */
type FocusTarget = { kind: 'after-end'; index: number } | { kind: 'heading' } | null

function reasonText(failure: Failure): string {
  return failure === 'no_answer' ? REASON_NO_ANSWER : REASON_ERROR_ANSWER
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
  const [staleFailure, setStaleFailure] = useState<{ failure: Failure; silent: boolean } | null>(null)
  const [checkingList, setCheckingList] = useState(false)
  const [announcement, setAnnouncement] = useState('')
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

  const fetchList = useCallback(async (): Promise<LoadResult> => {
    try {
      const list = await withAnswerLimit((signal) => listBrowserSessions(signal))
      return { ok: true, sessions: list.sessions }
    } catch (err) {
      return { ok: false, failure: failureKind(err) }
    }
  }, [])

  // S1 → S2 / S3.
  const loadInitial = useCallback(async () => {
    setLoadingInitial(true)
    setInitialFailure(null)
    const result = await fetchList()
    if (!mountedRef.current) return
    if (result.ok) {
      setLoadingInitial(false)
      setSessions(result.sessions)
      return
    }
    if (result.failure === 'unauthorized') {
      forceLogout()
      return
    }
    setLoadingInitial(false)
    setInitialFailure(result.failure)
  }, [fetchList])

  useEffect(() => {
    void loadInitial()
  }, [loadInitial])

  /** S5: reload with the rows kept; a failure keeps them and shows S5a. */
  const reload = useCallback(
    async (silentWarning: boolean): Promise<'ok' | 'failed' | 'unauthorized'> => {
      const result = await fetchList()
      if (!mountedRef.current) return 'failed'
      if (result.ok) {
        setSessions(result.sessions)
        setStaleFailure(null)
        return 'ok'
      }
      if (result.failure === 'unauthorized') {
        forceLogout()
        return 'unauthorized'
      }
      setStaleFailure({ failure: result.failure, silent: silentWarning })
      return 'failed'
    },
    [fetchList],
  )

  const announce = (text: string) => {
    // Cleared first, so the same text twice in a row is announced again.
    setAnnouncement('')
    setTimeout(() => {
      if (mountedRef.current) setAnnouncement(text)
    }, 0)
  }

  const finishPending = () => {
    pendingRef.current = false
    setPending(false)
    setDialog(null)
  }

  const runEnd = async (id: string, label: string) => {
    pendingRef.current = true
    setPending(true)
    const index = sessions?.findIndex((s) => s.id === id) ?? -1
    let outcome: 'done' | 'gone' | Failure | 'unauthorized'
    try {
      await withAnswerLimit((signal) => endBrowserSession(id, signal))
      outcome = 'done'
    } catch (err) {
      if (err instanceof ApiError && err.status === 404 && err.code === 'browser_session_not_found') outcome = 'gone'
      else outcome = failureKind(err)
    }
    if (!mountedRef.current) return
    finishPending()
    // A 401: this browser's own sign-in ended meanwhile (FR-097).
    if (outcome === 'unauthorized') {
      forceLogout()
      return
    }

    if (outcome === 'no_answer') setCheckingList(true)
    const refreshed = await reload(outcome === 'no_answer')
    if (!mountedRef.current || refreshed === 'unauthorized') return
    setCheckingList(false)

    if (outcome === 'done') announce(`${label} is signed out.`)
    else if (outcome === 'gone') announce('That browser was already signed out.')
    else if (outcome === 'error_answer') announce(`Ending ${label} answered with an error. The list below shows the current state.`)
    else if (refreshed === 'ok') announce(`No answer was received for ending ${label}. The list below has been refreshed.`)
    else announce(`No answer was received for ending ${label}, and the list could not be refreshed. It may be out of date.`)

    if (outcome === 'gone') setFocusTarget({ kind: 'heading' })
    else setFocusTarget({ kind: 'after-end', index })
  }

  const runBulk = async () => {
    pendingRef.current = true
    setPending(true)
    let outcome: { ended: number } | Failure | 'unauthorized'
    try {
      const answer = await withAnswerLimit((signal) => signOutOtherBrowsers(signal))
      outcome = { ended: answer.ended }
    } catch (err) {
      outcome = failureKind(err)
    }
    if (!mountedRef.current) return
    finishPending()
    // A 401: this browser's own sign-in ended meanwhile (FR-097).
    if (outcome === 'unauthorized') {
      forceLogout()
      return
    }

    if (outcome === 'no_answer') setCheckingList(true)
    const refreshed = await reload(outcome === 'no_answer')
    if (!mountedRef.current || refreshed === 'unauthorized') return
    setCheckingList(false)

    if (typeof outcome === 'object') {
      const n = outcome.ended
      announce(n === 0 ? 'No other browsers were signed in.' : n === 1 ? '1 other browser is signed out.' : `${n} other browsers are signed out.`)
    } else if (outcome === 'error_answer') {
      announce('Signing out other browsers answered with an error. The list below shows the current state.')
    } else if (refreshed === 'ok') {
      announce('No answer was received for signing out other browsers. The list below has been refreshed.')
    } else {
      announce('No answer was received for signing out other browsers, and the list could not be refreshed. It may be out of date.')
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
          {staleFailure && (
            <Callout variant="warning" role={staleFailure.silent ? 'note' : undefined}>
              <CalloutDescription>
                The list could not be refreshed: {reasonText(staleFailure.failure)}. It may be out of date.
              </CalloutDescription>
              <CalloutActions>
                <Button variant="outline" size="sm" onClick={() => void reload(false)}>
                  Retry
                </Button>
              </CalloutActions>
            </Callout>
          )}
          {checkingList && <Spinner label="Checking the list…" />}
          <Card {...settingsRow('Signed-in browsers')}>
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
          {others.length === 0 ? (
            <Empty>
              <EmptyHeader>
                <EmptyTitle>No other browsers are signed in</EmptyTitle>
              </EmptyHeader>
            </Empty>
          ) : (
            <div {...settingsRow('Sign out other browsers')}>
              <Button variant="outline" data-bulk-sign-out="" disabled={pending} onClick={() => setDialog({ kind: 'bulk' })}>
                Sign out other browsers…
              </Button>
            </div>
          )}
        </>
      )}

      {/* S6: one polite announcement per action, after the reload; no toast. */}
      <div role="status" aria-live="polite" className="sr-only">
        {announcement}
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
