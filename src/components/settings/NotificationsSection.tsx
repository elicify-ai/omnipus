// NotificationsSection — Profile → Notifications (notifications spec §9.3,
// §9.1, §1.6; R-PREF-1, D69, D67): per kind one row with its §6 label and two
// switches, "Notify me" and "Also pop up", grouped by category. Only the kinds
// the server's catalogue lists are shown (landing 1: the 11 produced kinds).

import { useId, useState, type ReactNode } from 'react'
import { LockSimple } from '@phosphor-icons/react'

import { Switch } from '@/components/ui/switch'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { Callout, CalloutActions, CalloutDescription } from '@/components/ui/callout'
import { QueryErrorState } from '@/components/ui/query-error-state'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import type { NotificationKind, NotificationPreferences } from '@/lib/api/generated/openapi-types'
import { CATEGORY_LABEL, CATEGORY_ORDER, KIND_LABEL } from '@/components/notifications/notificationTargets'
import { useNotificationPreferences, type PreferencesSaver, type SaveStatus } from './useNotificationPreferences'

type CatalogueRow = NotificationPreferences['catalogue'][number]
type GlobalEdits = Record<string, { notify?: boolean; popup?: boolean }>

const NO_EDITS: GlobalEdits = {}
const toUpdate = (edits: GlobalEdits) => ({ global: edits })

export const LOCKED_COPY = 'Always on — an agent is waiting for you'

/** §9.3 line 868: the lock cue and its copy on every Needs-you row. */
export function LockedNote({ id }: { id?: string }) {
  return (
    // items-start + a nudge: on a narrow row the sentence wraps, and the lock
    // stays beside its first line instead of centring on the wrapped block.
    <span id={id} className="flex items-start gap-[var(--space-1)] text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">
      <LockSimple size={12} weight="fill" aria-hidden="true" className="mt-[var(--space-0-5)] shrink-0" />
      {LOCKED_COPY}
    </span>
  )
}

/**
 * The §9.3 progress state: "Saving…" / "Saved" in a polite live region at the
 * top of the section. It stays mounted, so the first change is announced.
 */
function SaveProgressLine({ status }: { status: SaveStatus }) {
  const text = status === 'saving' ? 'Saving…' : status === 'saved' ? 'Saved' : ''
  return (
    <span aria-live="polite" className="min-h-[var(--space-3)] text-[length:var(--type-caption-size)] text-[var(--color-muted)]">
      {text}
    </span>
  )
}

/** True when the last save left something the user must see (§9.3). */
export function hasSaveFailure<E>(saver: PreferencesSaver<E>): boolean {
  return saver.status === 'error' || saver.rejected !== null || saver.conflict
}

/**
 * Which failure lines to show: all of them, only the refusal reason, or only
 * the others ("Not saved." with Retry, the conflict line).
 */
type FailurePart = 'all' | 'rejected' | 'other'

/**
 * The §9.3 failure states of the last save: "Not saved." with Retry (Chief
 * Architect ruling 2026-12-02 17:02Z: the text names only the state), the
 * rejection reason, and the conflict line with Reload settings. The section
 * shows it once, next to the row whose control was changed (visual check
 * rerun I1: at 375 px the section top can be screens away from that row).
 * Each line is an alert, so it is announced once when it appears.
 */
export function PreferencesSaveFailure<E>({ saver, part = 'all' }: { saver: PreferencesSaver<E>; part?: FailurePart }) {
  const showError = part !== 'rejected' && saver.status === 'error'
  const showRejected = part !== 'other' && saver.rejected !== null
  const showConflict = part !== 'rejected' && saver.conflict
  if (!showError && !showRejected && !showConflict) return null
  return (
    <div data-testid="preferences-save-failure" className="flex flex-col gap-[var(--space-2)]">
      {showError && (
        <div className="flex items-center gap-[var(--space-2)]">
          <span role="alert" className="text-[length:var(--type-caption-size)] text-[var(--color-error)]">
            Not saved.
          </span>
          <Button type="button" variant="link" size="sm" onClick={saver.retry}>
            Retry
          </Button>
        </div>
      )}
      {showRejected && (
        <Callout variant="error">
          <CalloutDescription>{saver.rejected}</CalloutDescription>
        </Callout>
      )}
      {showConflict && (
        <Callout variant="error">
          <CalloutDescription>These settings changed in another tab.</CalloutDescription>
          <CalloutActions>
            <Button type="button" variant="outline" size="sm" onClick={saver.reload}>
              Reload settings
            </Button>
          </CalloutActions>
        </Callout>
      )}
    </div>
  )
}

/**
 * The section-level save parts: the progress line and the "Replace the saved
 * settings?" confirmation. The failure lines are placed by the section, next
 * to the changed row (PreferencesSaveFailure).
 */
export function PreferencesSaveStatus<E>({ saver }: { saver: PreferencesSaver<E> }) {
  return (
    <>
      <SaveProgressLine status={saver.status} />
      <ConfirmDialog
        open={saver.confirmReplace}
        onOpenChange={(open) => {
          if (!open) saver.confirmReplaceNo()
        }}
        title="Replace the saved settings?"
        description="The saved notification settings could not be read. Saving now replaces them with the settings shown here."
        confirmLabel="Replace"
        onConfirm={saver.confirmReplaceYes}
      />
    </>
  )
}

/** §9.3 `unreadable`: the banner above the rows; the switches stay usable. */
export function UnreadableBanner({ onRetry }: { onRetry: () => void }) {
  return (
    // A compact inline notice, not the page-sized error-state block.
    <Callout variant="warning">
      <CalloutDescription>Your saved notification settings could not be read. Defaults are in effect.</CalloutDescription>
      <CalloutActions>
        <Button type="button" variant="outline" size="sm" onClick={onRetry}>
          Retry
        </Button>
      </CalloutActions>
    </Callout>
  )
}

/**
 * Where the last save's failure lines go: next to a row the failed save
 * carried (the one changed last when it is among them, so a rejected edit's
 * reason never lands on a later, unrelated row), or at the section top when
 * no shown row matches. A refusal reason kept through a follow-up save goes
 * by the refused PATCH's kinds (`rejectedKinds`) and the other failure lines
 * by the last failed PATCH's kinds (`failedKinds`): a later save that fails
 * on row B shows "Not saved." under B while A's reason stays under A (round 9,
 * N2 variant; §9.3 keeps the two states apart). Returns the slot to render
 * for one row (`forRow`) and for the top (`atTop`).
 */
export function useFailurePlacement<E>(saver: PreferencesSaver<E>, shownKinds: readonly string[]) {
  const [changedKind, setChangedKind] = useState<string | null>(null)
  const rowFor = (kinds: readonly string[]): string | null => {
    let rowKind: string | null = changedKind
    if (kinds.length > 0 && (changedKind === null || !kinds.includes(changedKind))) {
      rowKind = [...kinds].reverse().find((kind) => shownKinds.includes(kind)) ?? null
    }
    return rowKind !== null && shownKinds.includes(rowKind) ? rowKind : null
  }
  const otherRow = rowFor(saver.failedKinds)
  const rejectedRow = saver.rejected !== null ? rowFor(saver.rejectedKinds) : otherRow
  const slot = (row: string | null): ReactNode => {
    if (otherRow === rejectedRow) return row === otherRow ? <PreferencesSaveFailure saver={saver} /> : null
    if (row === otherRow) return <PreferencesSaveFailure saver={saver} part="other" />
    if (row === rejectedRow) return <PreferencesSaveFailure saver={saver} part="rejected" />
    return null
  }
  return {
    markChanged: setChangedKind,
    forRow: (kind: string) => slot(kind),
    atTop: slot(null),
  }
}

interface KindRowProps {
  row: CatalogueRow
  notify: boolean
  popup: boolean
  onChange: (field: 'notify' | 'popup', value: boolean) => void
  /** The last save's failure lines when this row was changed last. */
  failure: ReactNode
}

function KindRow({ row, notify, popup, onChange, failure }: KindRowProps) {
  const labelId = useId()
  const lockId = useId()
  const locked = row.notify_locked
  const describedBy = locked ? `${labelId} ${lockId}` : labelId
  return (
    <li className="flex flex-wrap items-center justify-between gap-[var(--space-2)] py-[var(--space-2)]">
      <div className="min-w-0 flex-1">
        <span id={labelId} className="block text-[length:var(--type-body-compact-size)] text-[var(--color-secondary)]">
          {KIND_LABEL[row.kind]}
        </span>
        {locked && <LockedNote id={lockId} />}
      </div>
      <label className="flex items-center gap-[var(--space-1)] text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">
        <Switch
          aria-label="Notify me"
          aria-describedby={describedBy}
          checked={locked || notify}
          // §15.3 line 1524: a locked switch stays focusable and says so
          // with aria-disabled; activating it changes nothing.
          aria-disabled={locked || undefined}
          onCheckedChange={(v) => {
            if (!locked) onChange('notify', v)
          }}
        />
        <span aria-hidden="true">Notify me</span>
      </label>
      <label className="flex items-center gap-[var(--space-1)] text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">
        <Switch
          aria-label="Also pop up"
          aria-describedby={describedBy}
          checked={row.popup_locked || (notify && popup)}
          aria-disabled={row.popup_locked || undefined}
          // §9.1: pop-up is effective only when Notify me is on.
          disabled={!row.popup_locked && !notify}
          onCheckedChange={(v) => {
            if (!row.popup_locked) onChange('popup', v)
          }}
        />
        <span aria-hidden="true">Also pop up</span>
      </label>
      {failure && <div className="basis-full">{failure}</div>}
    </li>
  )
}

function SectionSkeleton() {
  return (
    <div className="flex flex-col gap-[var(--space-2)]" aria-busy="true">
      {[0, 1, 2, 3].map((i) => (
        <Skeleton key={i} className="h-[var(--space-8)] w-full" />
      ))}
    </div>
  )
}

export function NotificationsSection() {
  const saver = useNotificationPreferences(NO_EDITS, toUpdate)
  const prefs = saver.query.data
  const placement = useFailurePlacement(
    saver,
    prefs?.catalogue.map((row) => row.kind) ?? [],
  )

  if (saver.query.isPending) return <SectionSkeleton />
  if (saver.query.isError || !prefs) {
    return (
      <QueryErrorState
        layout="fill"
        message="Notification settings could not be loaded."
        onRetry={() => void saver.query.refetch()}
      />
    )
  }

  const value = (kind: NotificationKind, field: 'notify' | 'popup', fallback: boolean): boolean =>
    saver.edits[kind]?.[field] ?? prefs.global[kind]?.[field] ?? fallback

  const change = (kind: NotificationKind, field: 'notify' | 'popup', v: boolean) => {
    placement.markChanged(kind)
    saver.edit((edits) => ({ ...edits, [kind]: { ...edits[kind], [field]: v } }))
  }

  return (
    <div className="flex flex-col gap-[var(--space-3)]">
      {prefs.load_state === 'unreadable' && <UnreadableBanner onRetry={() => void saver.query.refetch()} />}
      <PreferencesSaveStatus saver={saver} />
      {placement.atTop}
      {CATEGORY_ORDER.map((category) => {
        const rows = prefs.catalogue.filter((row) => row.category === category)
        if (rows.length === 0) return null
        return (
          <section key={category} className="flex flex-col">
            <h3 className="font-headline text-[length:var(--type-body-size)] font-bold text-[var(--color-secondary)]">
              {CATEGORY_LABEL[category]}
            </h3>
            <ul className="divide-y divide-[var(--color-border)]">
              {rows.map((row) => (
                <KindRow
                  key={row.kind}
                  row={row}
                  notify={value(row.kind, 'notify', row.default_notify)}
                  popup={value(row.kind, 'popup', row.default_popup)}
                  onChange={(field, v) => change(row.kind, field, v)}
                  failure={placement.forRow(row.kind)}
                />
              ))}
            </ul>
          </section>
        )
      })}
    </div>
  )
}
