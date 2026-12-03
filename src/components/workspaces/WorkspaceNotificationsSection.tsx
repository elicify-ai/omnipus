// WorkspaceNotificationsSection — "Notifications for this workspace" in the
// workspace Settings tab (notifications spec §9.3, §9.1, §9.2; R-PREF-2,
// US-4 AC-6). Tasks & plans and Needs-you kinds only (System-wide kinds are
// global only); per field a three-option segmented control Use global · On ·
// Off. Needs-you fields are shown locked. Every PATCH carries this
// workspace's override map as the screen holds it; a field set back to
// "Use global" is sent as `inherit`, which removes that override (§9.2).

import { useCallback, useId } from 'react'

import { Skeleton } from '@/components/ui/skeleton'
import { QueryErrorState } from '@/components/ui/query-error-state'
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control'
import type { NotificationPreferences } from '@/lib/api/generated/openapi-types'
import { CATEGORY_LABEL, CATEGORY_ORDER, KIND_LABEL } from '@/components/notifications/notificationTargets'
import {
  LockedNote,
  PreferencesSaveFailure,
  PreferencesSaveStatus,
  UnreadableBanner,
  useFailurePlacement,
} from '@/components/settings/NotificationsSection'
import { useNotificationPreferences } from '@/components/settings/useNotificationPreferences'

type Override = NotificationPreferences['workspaces'][string][string]
type Tri = Override['notify']
type Field = 'notify' | 'popup'
type WorkspaceEdits = Record<string, Partial<Override>>

const NO_EDITS: WorkspaceEdits = {}

const FIELD_LABEL: Record<Field, string> = { notify: 'Notify me', popup: 'Also pop up' }

function FieldControl({ label, value, locked, onChange }: { label: string; value: Tri; locked: boolean; onChange: (v: Tri) => void }) {
  return (
    <SegmentedControl
      aria-label={label}
      value={value}
      onValueChange={(v) => onChange(v as Tri)}
      disabled={locked}
    >
      <SegmentedControlItem value="inherit">Use global</SegmentedControlItem>
      <SegmentedControlItem value="on">On</SegmentedControlItem>
      <SegmentedControlItem value="off">Off</SegmentedControlItem>
    </SegmentedControl>
  )
}

/**
 * Review gate U1: the section's state (unsaved edits, save status, failure
 * placement) belongs to one workspace. Keying the body by workspace starts a
 * fresh state when the tab switches to another workspace, so an edit made for
 * one workspace is never shown for, or sent to, another.
 */
export function WorkspaceNotificationsSection({ workspaceId }: { workspaceId: string }) {
  return <WorkspaceNotificationsBody key={workspaceId} workspaceId={workspaceId} />
}

function WorkspaceNotificationsBody({ workspaceId }: { workspaceId: string }) {
  const headingId = useId()
  const toUpdate = useCallback(
    (edits: WorkspaceEdits, saved: NotificationPreferences) => {
      const map: Record<string, Partial<Override>> = {}
      for (const [kind, fields] of Object.entries(saved.workspaces[workspaceId] ?? {})) map[kind] = { ...fields }
      for (const [kind, fields] of Object.entries(edits)) map[kind] = { ...map[kind], ...fields }
      return { workspaces: { [workspaceId]: map } }
    },
    [workspaceId],
  )
  const saver = useNotificationPreferences(NO_EDITS, toUpdate)
  const prefs = saver.query.data
  const placement = useFailurePlacement(
    <PreferencesSaveFailure saver={saver} />,
    prefs?.catalogue.filter((row) => row.workspace_overridable).map((row) => row.kind) ?? [],
    saver.failedKinds,
  )

  const value = (kind: string, field: Field): Tri =>
    saver.edits[kind]?.[field] ?? prefs?.workspaces[workspaceId]?.[kind]?.[field] ?? 'inherit'
  const change = (kind: string, field: Field, v: Tri) => {
    placement.markChanged(kind)
    saver.edit((edits) => ({ ...edits, [kind]: { ...edits[kind], [field]: v } }))
  }

  let body: React.ReactNode
  if (saver.query.isPending) {
    body = <Skeleton className="h-[var(--space-9)] w-full" />
  } else if (saver.query.isError || !prefs) {
    body = (
      <QueryErrorState
        layout="fill"
        message="Notification settings could not be loaded."
        onRetry={() => void saver.query.refetch()}
      />
    )
  } else {
    body = (
      <>
        {/* §9.3 `unreadable` covers both preference screens (visual check
            rerun M2): the same banner as Profile; the first save asks
            "Replace the saved settings?" through the shared saver. */}
        {prefs.load_state === 'unreadable' && <UnreadableBanner onRetry={() => void saver.query.refetch()} />}
        <PreferencesSaveStatus saver={saver} />
        {placement.atTop}
        {CATEGORY_ORDER.map((category) => {
          // §9.3 line 869: Tasks & plans and Needs-you kinds, grouped like the
          // global screen; System-wide kinds are global only.
          const rows = prefs.catalogue.filter((row) => row.workspace_overridable && row.category === category)
          if (rows.length === 0) return null
          return (
            <section key={category} className="flex flex-col">
              <h4 className="font-headline text-[length:var(--type-body-compact-size)] font-bold text-[var(--color-secondary)]">
                {CATEGORY_LABEL[category]}
              </h4>
              <ul className="divide-y divide-[var(--color-border)]">
                {rows.map((row) => (
                  <li key={row.kind} className="flex flex-col gap-[var(--space-1)] py-[var(--space-2)]">
                    <span className="text-[length:var(--type-body-compact-size)] text-[var(--color-secondary)]">
                      {KIND_LABEL[row.kind]}
                    </span>
                    {row.notify_locked && <LockedNote />}
                    {(['notify', 'popup'] as const).map((field) => {
                      const locked = field === 'notify' ? row.notify_locked : row.popup_locked
                      return (
                        <div key={field} className="flex flex-wrap items-center justify-between gap-[var(--space-2)]">
                          <span className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">{FIELD_LABEL[field]}</span>
                          <FieldControl
                            label={`${KIND_LABEL[row.kind]}: ${FIELD_LABEL[field]}`}
                            // §9.3 line 869 "Needs-you shown locked": a locked
                            // field shows its effective value, On.
                            value={locked ? 'on' : value(row.kind, field)}
                            locked={locked}
                            onChange={(v) => change(row.kind, field, v)}
                          />
                        </div>
                      )
                    })}
                    {placement.forRow(row.kind)}
                  </li>
                ))}
              </ul>
            </section>
          )
        })}
      </>
    )
  }

  return (
    <section aria-labelledby={headingId} className="flex flex-col gap-[var(--space-2)]">
      <h3 id={headingId} className="font-headline text-[length:var(--type-body-size)] font-bold text-[var(--color-secondary)]">
        Notifications for this workspace
      </h3>
      <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">
        Use global follows Profile → Notifications.
      </p>
      {body}
    </section>
  )
}
