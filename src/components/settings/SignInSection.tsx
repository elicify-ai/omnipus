// SignInSection — Settings → Sign-in (signed-in-browsers-spec.md, #1096;
// "UI Screens and States", "Accessibility and Keyboard", FR-074, FR-090,
// FR-106). Lists the browsers signed in to this account, marks this browser,
// and ends another browser or every other browser. End and Sign out other
// browsers act at once: they never register with the Save bar.
//
// Every operation (list, End, Sign out other browsers) ends on the
// client within 15 seconds (runWithClientLimit). A missing answer never says
// whether the action happened; the section then reloads the list once and
// says whether that reload worked.

import { useCallback, useEffect, useRef, useState } from 'react'
import { Browser, Desktop, DeviceMobile, DeviceTablet, Question } from '@phosphor-icons/react'
import type { BrowserSession, BrowserSessionList } from '@/lib/api/generated/openapi-types'
import {
  BROWSER_SESSION_NOT_FOUND,
  endBrowserSession,
  listBrowserSessions,
  signOutOtherBrowsers,
} from '@/lib/api'
import { runWithClientLimit, type LimitedOutcome } from '@/lib/api/clientLimit'
import { isApiError } from '@/lib/api-error'
import { handleAuthError } from '@/lib/queryClient'
import { isForceLoggingOut } from '@/lib/authLogout'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Callout, CalloutActions, CalloutDescription } from '@/components/ui/callout'
import { Card } from '@/components/ui/card'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { Empty, EmptyTitle } from '@/components/ui/empty'
import { Spinner } from '@/components/ui/spinner'
import { SectionLoading } from './SectionLoading'
import { settingsRow } from './settingsSections'

// ── Copy (exact, from the spec's UI tables) ─────────────────────────────────

const NO_ANSWER = 'no answer was received from the server'
const ERROR_ANSWER = 'the server answered with an error'

export const SIGN_IN_TEXT = {
  limit:
    'Up to 10 browsers stay signed in at once. Signing in on an 11th ends the one used longest ago. After the server restarts, browsers not used since then are ended first, earliest sign-in first.',
  noOthers: 'No other browsers are signed in',
  loadFailed: (reason: string) => `Signed-in browsers could not be loaded: ${reason}.`,
  stale: (reason: string) => `The list could not be refreshed: ${reason}. It may be out of date.`,
  checking: 'Checking the list…',
  thisBrowser: 'This browser',
  notUsed: 'Not used since the server restarted',
  endDone: (label: string) => `${label} is signed out.`,
  endGone: 'That browser was already signed out.',
  endError: (label: string) => `Ending ${label} answered with an error. The list below shows the current state.`,
  endNoAnswer: (label: string) => `No answer was received for ending ${label}. The list below has been refreshed.`,
  endNoAnswerStale: (label: string) =>
    `No answer was received for ending ${label}, and the list could not be refreshed. It may be out of date.`,
  bulkDone: (n: number) =>
    n === 0 ? 'No other browsers were signed in.' : n === 1 ? '1 other browser is signed out.' : `${n} other browsers are signed out.`,
  bulkError: 'Signing out other browsers answered with an error. The list below shows the current state.',
  bulkNoAnswer: 'No answer was received for signing out other browsers. The list below has been refreshed.',
  bulkNoAnswerStale:
    'No answer was received for signing out other browsers, and the list could not be refreshed. It may be out of date.',
} as const

// ── Relative time ───────────────────────────────────────────────────────────
//
// Local on purpose: the spec's row copy is the long word form ("Last used 5
// hours ago"), which the shared short formatter (src/lib/formatRelative.ts,
// "5h ago") does not produce, and a sign-in never lives past 24 hours, so no
// date fallback is needed.
function ago(iso: string, now: number): string {
  const at = Date.parse(iso)
  if (Number.isNaN(at)) return ''
  const minutes = Math.floor((now - at) / 60_000)
  if (minutes < 1) return 'just now'
  if (minutes < 60) return minutes === 1 ? '1 minute ago' : `${minutes} minutes ago`
  const hours = Math.floor(minutes / 60)
  if (hours < 24) return hours === 1 ? '1 hour ago' : `${hours} hours ago`
  const days = Math.floor(hours / 24)
  return days === 1 ? '1 day ago' : `${days} days ago`
}

const DEVICE_ICONS: Record<BrowserSession['device_kind'], typeof Desktop> = {
  desktop: Desktop,
  phone: DeviceMobile,
  tablet: DeviceTablet,
  unknown: Question,
}

// ── State ───────────────────────────────────────────────────────────────────

type ListState = // not-wire-format: client-side screen state
  | { status: 'loading' }
  | { status: 'failed'; reason: string }
  | { status: 'ready'; data: BrowserSessionList }

type DialogTarget = { kind: 'end'; id: string; label: string } | { kind: 'bulk' } // not-wire-format: client-side dialog target

interface Outcome { // not-wire-format: one live-region announcement
  seq: number
  text: string
}

/** Where focus goes once an action and its reload are finished. */
type FocusPlan = // not-wire-format: client-side focus target
  | { kind: 'heading' }
  | { kind: 'after-removal'; index: number }
  | { kind: 'row'; id: string }

function reasonOf(outcome: LimitedOutcome<unknown>): string {
  return outcome.kind === 'no-answer' ? NO_ANSWER : ERROR_ANSWER
}

function is401(outcome: LimitedOutcome<unknown>): boolean {
  return outcome.kind === 'error' && isApiError(outcome.error) && outcome.error.status === 401
}

/**
 * A 401 goes to the global sign-in check (FR-097, D-17 row 12): when the
 * check confirms the sign-in has ended, the app goes to the sign-in screen
 * and this section shows nothing more. Resolves true in that case.
 */
async function handedToSignIn(outcome: LimitedOutcome<unknown>): Promise<boolean> {
  if (!is401(outcome)) return false
  await handleAuthError((outcome as { error: unknown }).error)
  return isForceLoggingOut()
}

/** Runs `focus` once no confirmation dialog is left, so the dialog's own focus return cannot override it. */
function focusWhenDialogGone(focus: () => void): void {
  let frames = 0
  const attempt = () => {
    if (typeof document === 'undefined') return
    if (document.querySelector('[role="alertdialog"]') && frames < 60) {
      frames += 1
      requestAnimationFrame(attempt)
      return
    }
    focus()
  }
  attempt()
}

// ── Component ───────────────────────────────────────────────────────────────

export function SignInSection() {
  const [list, setList] = useState<ListState>({ status: 'loading' })
  const [stale, setStale] = useState<{ reason: string; announce: boolean } | null>(null)
  const [checking, setChecking] = useState(false)
  const [outcome, setOutcome] = useState<Outcome | null>(null)
  const [dialog, setDialog] = useState<DialogTarget | null>(null)
  const [pending, setPending] = useState<'end' | 'bulk' | null>(null)
  const [now, setNow] = useState(() => Date.now())

  const pendingRef = useRef(false)
  const mountedRef = useRef(true)
  const seqRef = useRef(0)
  const headingRef = useRef<HTMLHeadingElement>(null)
  const bulkRef = useRef<HTMLButtonElement>(null)
  const listRef = useRef<HTMLUListElement>(null)
  const rowsRef = useRef<BrowserSession[]>([])

  useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
    }
  }, [])

  const rows = list.status === 'ready' ? list.data.sessions : []
  rowsRef.current = rows

  /** Loads the list. Resolves true when it loaded; a first load that fails shows S3, a reload S5a. */
  const load = useCallback(async (initial: boolean): Promise<{ ok: boolean; reason?: string }> => {
    const result = await runWithClientLimit((signal) => listBrowserSessions(signal))
    if (!mountedRef.current) return { ok: false }
    if (result.kind === 'answer') {
      setList({ status: 'ready', data: result.value })
      setStale(null)
      setNow(Date.now())
      return { ok: true }
    }
    if (await handedToSignIn(result)) return { ok: false }
    if (!mountedRef.current) return { ok: false }
    const reason = reasonOf(result)
    if (initial) setList({ status: 'failed', reason })
    return { ok: false, reason }
  }, [])

  useEffect(() => {
    void load(true)
  }, [load])

  const announce = useCallback((text: string) => {
    seqRef.current += 1
    setOutcome({ seq: seqRef.current, text })
  }, [])

  const applyFocus = useCallback((plan: FocusPlan) => {
    focusWhenDialogGone(() => {
      if (!mountedRef.current) return
      const heading = () => headingRef.current?.focus()
      const rowAction = (id: string) =>
        listRef.current?.querySelector<HTMLButtonElement>(`[data-session-action="${CSS.escape(id)}"]:not(:disabled)`) ?? null
      if (plan.kind === 'heading') return heading()
      if (plan.kind === 'row') {
        const button = rowAction(plan.id)
        return button ? button.focus() : heading()
      }
      const current = rowsRef.current
      const candidates = [current[plan.index], current[plan.index - 1]]
      for (const row of candidates) {
        const button = row ? rowAction(row.id) : null
        if (button) return button.focus()
      }
      if (bulkRef.current && !bulkRef.current.disabled) return bulkRef.current.focus()
      heading()
    })
  }, [])

  /** The reload after an action. Shows "Checking the list…" after a missing answer. */
  const reconcile = useCallback(
    async (afterNoAnswer: boolean): Promise<boolean> => {
      if (afterNoAnswer) setChecking(true)
      const result = await load(false)
      if (!mountedRef.current) return false
      setChecking(false)
      if (!result.ok && result.reason) setStale({ reason: result.reason, announce: !afterNoAnswer })
      return result.ok
    },
    [load],
  )

  const begin = (kind: 'end' | 'bulk'): boolean => {
    if (pendingRef.current) return false
    pendingRef.current = true
    setPending(kind)
    setOutcome(null)
    return true
  }

  const finish = () => {
    pendingRef.current = false
    if (!mountedRef.current) return
    setPending(null)
    setDialog(null)
  }

  /** End one other browser, held by its id. */
  const runEnd = async (id: string, label: string) => {
    if (!begin('end')) return
    const indexBefore = rowsRef.current.findIndex((r) => r.id === id)
    const result = await runWithClientLimit((signal) => endBrowserSession(id, signal))
    finish()
    if (!mountedRef.current) return
    if (await handedToSignIn(result)) return
    let text: string
    let plan: FocusPlan = { kind: 'row', id }
    if (result.kind === 'answer') {
      text = SIGN_IN_TEXT.endDone(label)
    } else if (result.kind === 'no-answer') {
      const refreshed = await reconcile(true)
      if (!mountedRef.current) return
      announce(refreshed ? SIGN_IN_TEXT.endNoAnswer(label) : SIGN_IN_TEXT.endNoAnswerStale(label))
      applyFocus(rowsRef.current.some((r) => r.id === id) ? plan : { kind: 'after-removal', index: Math.max(indexBefore, 0) })
      return
    } else if (isApiError(result.error) && result.error.code === BROWSER_SESSION_NOT_FOUND) {
      text = SIGN_IN_TEXT.endGone
      plan = { kind: 'heading' }
    } else {
      text = SIGN_IN_TEXT.endError(label)
    }
    await reconcile(false)
    if (!mountedRef.current) return
    announce(text)
    if (plan.kind === 'row' && !rowsRef.current.some((r) => r.id === id)) {
      plan = { kind: 'after-removal', index: Math.max(indexBefore, 0) }
    }
    applyFocus(plan)
  }

  /** Sign out other browsers. */
  const runBulk = async () => {
    if (!begin('bulk')) return
    const result = await runWithClientLimit((signal) => signOutOtherBrowsers(signal))
    finish()
    if (!mountedRef.current) return
    if (await handedToSignIn(result)) return
    if (result.kind === 'no-answer') {
      const refreshed = await reconcile(true)
      if (!mountedRef.current) return
      announce(refreshed ? SIGN_IN_TEXT.bulkNoAnswer : SIGN_IN_TEXT.bulkNoAnswerStale)
      applyFocus({ kind: 'heading' })
      return
    }
    const text = result.kind === 'answer' ? SIGN_IN_TEXT.bulkDone(result.value.ended) : SIGN_IN_TEXT.bulkError
    await reconcile(false)
    if (!mountedRef.current) return
    announce(text)
    applyFocus({ kind: 'heading' })
  }

  const retryLoad = async () => {
    if (list.status === 'failed') {
      setList({ status: 'loading' })
      await load(true)
      return
    }
    await reconcile(false)
  }

  // While a request is pending, Escape and Cancel do nothing (FR-106): the
  // section ignores the dialog's close request; the shared dialog is unchanged.
  const onDialogOpenChange = (open: boolean) => {
    if (!open && pendingRef.current) return
    if (!open) setDialog(null)
  }

  if (list.status === 'loading') {
    return <SectionLoading label="Sign-in" data-testid="signin-loading" />
  }

  const headingEl = (
    <h3
      ref={headingRef}
      tabIndex={-1}
      className="text-[length:var(--type-body-compact-size)] font-semibold text-[var(--color-secondary)] outline-none"
      {...settingsRow('Signed-in browsers')}
    >
      Signed-in browsers
    </h3>
  )

  if (list.status === 'failed') {
    return (
      <div className="space-y-[var(--space-3)]" data-testid="signin-section">
        {headingEl}
        <Callout variant="error" data-testid="signin-load-error">
          <CalloutDescription>{SIGN_IN_TEXT.loadFailed(list.reason)}</CalloutDescription>
          <CalloutActions>
            <Button variant="outline" size="sm" onClick={() => void retryLoad()}>
              Retry
            </Button>
          </CalloutActions>
        </Callout>
      </div>
    )
  }

  const others = rows.filter((r) => !r.current)
  const busy = pending !== null
  const dialogLabel = dialog?.kind === 'end' ? dialog.label : ''

  return (
    <div className="space-y-[var(--space-3)]" data-testid="signin-section">
      {headingEl}
      <p className="text-[length:var(--type-body-compact-size)] text-[var(--color-muted)]">{SIGN_IN_TEXT.limit}</p>

      {checking && (
        <div className="flex items-center gap-[var(--space-2)] text-[length:var(--type-body-compact-size)] text-[var(--color-muted)]">
          <Spinner decorative />
          {SIGN_IN_TEXT.checking}
        </div>
      )}

      {stale && (
        <Callout
          variant="warning"
          data-testid="signin-stale"
          // After a no-answer action the outcome line already says the list may
          // be out of date; the warning shows without a second announcement.
          role={stale.announce ? 'alert' : undefined}
        >
          <CalloutDescription>{SIGN_IN_TEXT.stale(stale.reason)}</CalloutDescription>
          <CalloutActions>
            <Button variant="outline" size="sm" disabled={busy} onClick={() => void retryLoad()}>
              Retry
            </Button>
          </CalloutActions>
        </Callout>
      )}

      <div role="status" aria-live="polite" data-testid="signin-outcome">
        {outcome && (
          <p key={outcome.seq} className="text-[length:var(--type-body-compact-size)] text-[var(--color-secondary)]">
            {outcome.text}
          </p>
        )}
      </div>

      <ul
        ref={listRef}
        aria-label="Signed-in browsers"
        aria-busy={checking || undefined}
        className="space-y-[var(--space-2)]"
        data-testid="signin-list"
      >
        {rows.map((row) => (
          <SessionRow
            key={row.id}
            row={row}
            now={now}
            busy={busy}
            onEnd={() => setDialog({ kind: 'end', id: row.id, label: row.label })}
          />
        ))}
      </ul>

      {others.length === 0 ? (
        // With no other browser there is nothing to sign out; a search for
        // "Sign out other browsers" lands on this line, which says so (FR-075).
        <Empty data-testid="signin-no-others" {...settingsRow('Sign out other browsers')}>
          <EmptyTitle>{SIGN_IN_TEXT.noOthers}</EmptyTitle>
        </Empty>
      ) : (
        <div {...settingsRow('Sign out other browsers')}>
          <Button ref={bulkRef} variant="outline" disabled={busy} onClick={() => setDialog({ kind: 'bulk' })}>
            Sign out other browsers…
          </Button>
        </div>
      )}

      <ConfirmDialog
        open={dialog?.kind === 'end'}
        onOpenChange={onDialogOpenChange}
        title="End this browser's sign-in?"
        description={`${dialogLabel} will be signed out. You stay signed in here.`}
        confirmLabel={pending === 'end' ? 'Ending…' : 'End sign-in'}
        destructive
        pending={pending === 'end'}
        onConfirm={() => {
          if (dialog?.kind === 'end') void runEnd(dialog.id, dialog.label)
        }}
      />
      <ConfirmDialog
        open={dialog?.kind === 'bulk'}
        onOpenChange={onDialogOpenChange}
        title="Sign out other browsers?"
        description="Every browser except this one will be signed out. You stay signed in here."
        confirmLabel={pending === 'bulk' ? 'Signing out…' : 'Sign out other browsers'}
        destructive
        pending={pending === 'bulk'}
        onConfirm={() => void runBulk()}
      />
    </div>
  )
}

// ── One row ─────────────────────────────────────────────────────────────────

function SessionRow({
  row,
  now,
  busy,
  onEnd,
}: {
  row: BrowserSession
  now: number
  busy: boolean
  onEnd: () => void
}) {
  const Icon = DEVICE_ICONS[row.device_kind] ?? Question
  return (
    <li>
      <Card
        className="flex flex-wrap items-center gap-[var(--space-2-5)] p-[var(--space-2-5)]"
        data-testid="signin-row"
        data-session-id={row.id}
      >
        <Icon aria-hidden="true" className="size-[var(--icon-size-prominent)] shrink-0 text-[var(--color-muted)]" />
        <div className="min-w-0 flex-1 space-y-[var(--space-0-5)]">
          <div className="flex flex-wrap items-center gap-[var(--space-2)]">
            <span className="break-words font-medium text-[var(--color-secondary)]">{row.label}</span>
            {row.current && (
              <Badge variant="outline" data-testid="signin-this-browser">
                <Browser aria-hidden="true" className="size-[var(--icon-size-small)]" />
                {SIGN_IN_TEXT.thisBrowser}
              </Badge>
            )}
          </div>
          <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">
            {`Signed in ${ago(row.signed_in_at, now)}`}
            {' · '}
            {row.last_used_at ? `Last used ${ago(row.last_used_at, now)}` : SIGN_IN_TEXT.notUsed}
          </p>
        </div>
        {!row.current && (
          <Button
            variant="outline"
            size="sm"
            disabled={busy}
            aria-label={`End ${row.label}`}
            data-session-action={row.id}
            onClick={onEnd}
          >
            End
          </Button>
        )}
      </Card>
    </li>
  )
}
