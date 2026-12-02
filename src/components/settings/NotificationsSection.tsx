// NotificationsSection — Profile → Notifications (notifications spec §9.3,
// §9.1, §1.6; R-PREF-1, D69, D67): per kind one row with its §6 label and two
// switches, "Notify me" and "Also pop up", grouped by category. Only the kinds
// the server's catalogue lists are shown (landing 1: the 11 produced kinds).

import { useId } from 'react'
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
 * The §9.3 save state: "Saving…" / "Saved" in a polite live region that stays
 * mounted (so the first change is announced), "Not saved." as an alert,
 * followed by the Retry button (Chief Architect ruling 2026-12-02 17:02Z: the
 * text names only the state wherever a Retry button is shown).
 */
function SaveStateLine({ status }: { status: SaveStatus }) {
  const text = status === 'saving' ? 'Saving…' : status === 'saved' ? 'Saved' : ''
  // One inline box, so the empty live region adds no gap before the alert.
  return (
    <span className="text-[length:var(--type-caption-size)]">
      <span aria-live="polite" className="text-[var(--color-muted)]">
        {text}
      </span>
      {status === 'error' && (
        <span role="alert" className="text-[var(--color-error)]">
          Not saved.
        </span>
      )}
    </span>
  )
}

/** The save state line, the rejection reason and the conflict line (§9.3). */
export function PreferencesSaveStatus<E>({ saver }: { saver: PreferencesSaver<E> }) {
  return (
    <>
      <div className="flex flex-col gap-[var(--space-2)]">
        <div className="flex min-h-[var(--space-3)] items-center gap-[var(--space-2)]">
          <SaveStateLine status={saver.status} />
          {saver.status === 'error' && (
            <Button type="button" variant="link" size="sm" onClick={saver.retry}>
              Retry
            </Button>
          )}
        </div>
        {saver.rejected && (
          <Callout variant="error">
            <CalloutDescription>{saver.rejected}</CalloutDescription>
          </Callout>
        )}
        {saver.conflict && (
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

interface KindRowProps {
  row: CatalogueRow
  notify: boolean
  popup: boolean
  onChange: (field: 'notify' | 'popup', value: boolean) => void
}

function KindRow({ row, notify, popup, onChange }: KindRowProps) {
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

  const change = (kind: NotificationKind, field: 'notify' | 'popup', v: boolean) =>
    saver.edit((edits) => ({ ...edits, [kind]: { ...edits[kind], [field]: v } }))

  return (
    <div className="flex flex-col gap-[var(--space-3)]">
      {prefs.load_state === 'unreadable' && (
        // §9.3 banner: a compact inline notice above the rows, not the
        // page-sized error-state block (the switches below stay usable).
        <Callout variant="warning">
          <CalloutDescription>Your saved notification settings could not be read. Defaults are in effect.</CalloutDescription>
          <CalloutActions>
            <Button type="button" variant="outline" size="sm" onClick={() => void saver.query.refetch()}>
              Retry
            </Button>
          </CalloutActions>
        </Callout>
      )}
      <PreferencesSaveStatus saver={saver} />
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
                />
              ))}
            </ul>
          </section>
        )
      })}
    </div>
  )
}
