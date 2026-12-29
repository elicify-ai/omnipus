// notifications-centre.contract.test.ts — notifications spec T-48 / DS-FRAME,
// centre half (landing 1, WP-0), SPA side: one positive and one negative
// fixture per notification frame variant and per new centre schema,
// validated by the generated Zod schemas and by the WsFrame discriminated
// union the SPA edge validator (ws.ts) drives. The Go half lives in
// pkg/api/generated/notifications_centre_contract_test.go. DS-FRAME rows 11
// and 17-19 belong to landing 2 and are not here. Founder N2 = A dropped the
// volatile mode (`persisted`, `live_seq`); the Chief Architect's landing-1
// check dropped the 1,000-id batching of notification_cleared.

import { describe, it, expect } from 'vitest'
import {
  FailureReason,
  Notification,
  NotificationChangedFrame,
  NotificationClearedFrame,
  NotificationCreatedFrame,
  NotificationDeletedFrame,
  NotificationKind,
  NotificationList,
  NotificationPreferences,
  NotificationPreferencesConflict,
  NotificationPreferencesUpdate,
  NotificationTarget,
  WsFrame,
} from '@/lib/api/generated/schemas'

const item = {
  id: 'n-1',
  type: 'schedule_failed',
  category: 'tasks_plans',
  severity: 'error',
  title: 'Scheduled task failed',
  read: false,
  created_at_ms: 1_760_000_000_000,
  revision: 7,
  target: { screen: 'chat', session_id: 'sess-1' },
}

const ids = (n: number) => Array.from({ length: n }, (_, i) => `n-${String(i).padStart(4, '0')}`)
const causes = (n: number) =>
  Array.from({ length: n }, (_, i) => ({ provider: `provider-${i}`, reason: 'dns_failure' }))

const preferences = {
  revision: 4,
  load_state: 'ok',
  catalogue: [{
    kind: 'approval_requested', category: 'needs_you', workspace_overridable: true,
    default_notify: true, default_popup: true, notify_locked: true, popup_locked: true,
  }],
  global: { task_failed: { notify: true, popup: false } },
  workspaces: { 'ws-1': { task_failed: { notify: 'inherit', popup: 'off' } } },
}

describe('notification_created (DS-FRAME rows 1, 4)', () => {
  const frame = { type: 'notification_created', notification: item, popup: true }
  it('accepts a created frame with popup true, in its own schema and the WsFrame union', () => {
    expect(NotificationCreatedFrame.safeParse(frame).success).toBe(true)
    expect(WsFrame.safeParse(frame).success).toBe(true)
  })
  it('rejects a notification carrying persisted or live_seq (N2 = A dropped them)', () => {
    expect(NotificationCreatedFrame.safeParse({ ...frame, notification: { ...item, persisted: false } }).success).toBe(false)
    expect(NotificationCreatedFrame.safeParse({ ...frame, notification: { ...item, live_seq: 1 } }).success).toBe(false)
    expect(WsFrame.safeParse({ ...frame, notification: { ...item, live_seq: 1 } }).success).toBe(false)
  })
  it('rejects a created frame without the notification object', () => {
    const missing: Record<string, unknown> = { ...frame }
    delete missing.notification
    expect(NotificationCreatedFrame.safeParse(missing).success).toBe(false)
    expect(WsFrame.safeParse(missing).success).toBe(false)
  })
})

describe('notification_changed (DS-FRAME rows 2, 3, 14)', () => {
  it('accepts a resolved change', () => {
    const frame = { type: 'notification_changed', change: 'resolved', notification: { ...item, read: true, resolved_at_ms: 1 } }
    expect(NotificationChangedFrame.safeParse(frame).success).toBe(true)
    expect(WsFrame.safeParse(frame).success).toBe(true)
  })
  it('rejects a read change carrying a popup field', () => {
    const frame = { type: 'notification_changed', change: 'read', notification: item, popup: true }
    expect(NotificationChangedFrame.safeParse(frame).success).toBe(false)
    expect(WsFrame.safeParse(frame).success).toBe(false)
  })
  it('rejects change: created', () => {
    const frame = { type: 'notification_changed', change: 'created', notification: item }
    expect(NotificationChangedFrame.safeParse(frame).success).toBe(false)
  })
})

describe('notification_deleted (DS-FRAME rows 5, 6)', () => {
  const frame = { type: 'notification_deleted', id: 'n-1', revision: 8 }
  it('accepts id and revision', () => {
    expect(NotificationDeletedFrame.safeParse(frame).success).toBe(true)
    expect(WsFrame.safeParse(frame).success).toBe(true)
  })
  it('rejects a deleted frame carrying live_seq (N2 = A)', () => {
    expect(NotificationDeletedFrame.safeParse({ ...frame, live_seq: 0 }).success).toBe(false)
    expect(WsFrame.safeParse({ ...frame, live_seq: 0 }).success).toBe(false)
  })
  it('rejects a deleted frame carrying a notification object', () => {
    expect(NotificationDeletedFrame.safeParse({ ...frame, notification: item }).success).toBe(false)
    expect(WsFrame.safeParse({ ...frame, notification: item }).success).toBe(false)
  })
})

describe('notification_cleared (DS-FRAME row 7; no batching)', () => {
  const frame = (cleared_ids: string[]) => ({ type: 'notification_cleared', cleared_ids, revision: 9 })
  it('accepts one frame with all of an operation\'s ids (no batch cap; 2,500 sits on no old boundary)', () => {
    expect(NotificationClearedFrame.safeParse(frame(ids(2500))).success).toBe(true)
    expect(WsFrame.safeParse(frame(ids(2500))).success).toBe(true)
  })
  it('rejects a cleared frame carrying live_seq (N2 = A)', () => {
    expect(NotificationClearedFrame.safeParse({ ...frame(['n-1']), live_seq: 0 }).success).toBe(false)
    expect(WsFrame.safeParse({ ...frame(['n-1']), live_seq: 0 }).success).toBe(false)
  })
  it('rejects 0 ids', () => {
    expect(NotificationClearedFrame.safeParse(frame([])).success).toBe(false)
  })
  it('rejects a repeated id (§7.2 unique)', () => {
    expect(NotificationClearedFrame.safeParse(frame(['n-1', 'n-1'])).success).toBe(false)
    expect(WsFrame.safeParse(frame(['n-1', 'n-1'])).success).toBe(false)
  })
})

describe('Notification (DS-FRAME rows 9, 10, 15, 16)', () => {
  const failing = {
    ...item, type: 'provider_connections_failing', category: 'system_wide',
    target: { screen: 'providers_settings' },
  }
  it('accepts 10 causes with causes_omitted 1', () => {
    expect(Notification.safeParse({ ...failing, causes: causes(10), causes_omitted: 1 }).success).toBe(true)
  })
  it('rejects 11 causes', () => {
    expect(Notification.safeParse({ ...failing, causes: causes(11) }).success).toBe(false)
  })
  it('rejects persisted (N2 = A)', () => {
    expect(Notification.safeParse({ ...item, persisted: true }).success).toBe(false)
  })
  it('rejects a top-level session_id (moved into target)', () => {
    expect(Notification.safeParse({ ...item, session_id: 'sess-1' }).success).toBe(false)
  })
  it('rejects target screen none', () => {
    expect(Notification.safeParse({ ...item, target: { screen: 'none' } }).success).toBe(false)
  })
  it('rejects stop_notice in the entry and frame contracts (§6/D68, FR-L2-3)', () => {
    const control = { ...item, type: 'goal_paused', category: 'needs_you', severity: 'needs_you', target: { screen: 'chat', session_id: 'sess-9' } }
    expect(Notification.safeParse(control).success, 'instrument: a current kind with a chat target is valid').toBe(true)
    expect(WsFrame.safeParse({ type: 'notification_created', notification: control, popup: false }).success).toBe(true)
    // Change only the kind: no unrelated malformed field can cause the red.
    const stop = { ...control, type: 'stop_notice' }
    expect(Notification.safeParse(stop).success, '§6: the removed kind is not a centre entry').toBe(false)
    expect(WsFrame.safeParse({ type: 'notification_created', notification: stop, popup: false }).success,
      'FR-L2-3: Stop cannot travel as notification_created').toBe(false)
  })
  it('rejects the Part-2-reserved notification_delivery_failed kind', () => {
    expect(Notification.safeParse({ ...item, type: 'notification_delivery_failed' }).success).toBe(false)
  })
})

describe('NotificationTarget (§7.6, DS-TARGET)', () => {
  it('accepts a task target with workspace_id and task_id', () => {
    expect(NotificationTarget.safeParse({ screen: 'task', workspace_id: 'ws-1', task_id: 't-1' }).success).toBe(true)
  })
  it('rejects a screen whose required id is missing', () => {
    expect(NotificationTarget.safeParse({ screen: 'chat' }).success).toBe(false)
    expect(NotificationTarget.safeParse({ screen: 'task', task_id: 't-1' }).success).toBe(false)
  })
})

describe('NotificationList (§7.1)', () => {
  const list = { items: [item], unread_count: 1, revision: 7 }
  it('accepts items with the snapshot counters', () => {
    expect(NotificationList.safeParse(list).success).toBe(true)
  })
  it('rejects a list carrying live_seq (N2 = A)', () => {
    expect(NotificationList.safeParse({ ...list, live_seq: 0 }).success).toBe(false)
  })
  it('rejects a list without revision', () => {
    const missing: Record<string, unknown> = { ...list }
    delete missing.revision
    expect(NotificationList.safeParse(missing).success).toBe(false)
  })
})

describe('NotificationKind and FailureReason (§6, §7.3)', () => {
  it('accepts catalogue members', () => {
    expect(NotificationKind.safeParse('approval_requested').success).toBe(true)
    expect(FailureReason.safeParse('connection_refused').success).toBe(true)
  })
  it('rejects non-members', () => {
    expect(NotificationKind.safeParse('notification_delivery_failed').success).toBe(false)
    expect(FailureReason.safeParse('network').success).toBe(false)
  })
})

describe('notification preferences (§7.3, DS-FRAME row 12)', () => {
  it('accepts preferences, an update and a conflict body', () => {
    expect(NotificationPreferences.safeParse(preferences).success).toBe(true)
    expect(NotificationPreferencesUpdate.safeParse({ base_revision: 4, global: { task_failed: { popup: false } } }).success).toBe(true)
    expect(NotificationPreferencesConflict.safeParse({ error: 'changed', code: 'preferences_changed', current: preferences }).success).toBe(true)
  })
  it('G2 (CHECK C1-12): both spec-legal conflict bodies parse on the real client schema — current present in the preferences_changed body, absent from the preferences_unreadable body', () => {
    // §7.3 line 638 / CA ruling 05:55Z: ONE shape `{ error, code, current? }`;
    // "current is present for preferences_changed and absent for
    // preferences_unreadable". These are assertions on the REAL parser the
    // client uses (the generated Zod schema), not on
    // FakeNotificationsRestApi: the changed body must carry `current` and
    // still parse, and the unreadable body — the spec-legal shape WITHOUT
    // `current` — must parse too. The conditional itself (never send
    // `current` for unreadable) is the server's obligation, one shape being
    // the ruled design; it is pinned server-side by the Go contract tests
    // (out of this SPA pack), and the UI-side consequence — the 409 flow
    // applying `current` on Reload — is pinned by
    // NotificationsSection.saveflow.test.tsx. What the shared shape can pin
    // here is that neither legal body is rejected by the client.
    expect(NotificationPreferencesConflict.safeParse({ error: 'changed', code: 'preferences_changed', current: preferences }).success).toBe(true)
    expect(NotificationPreferencesConflict.safeParse({ error: 'unreadable', code: 'preferences_unreadable' }).success).toBe(true)
  })
  it('rejects bad preferences, an update without base_revision and a non-409 code', () => {
    expect(NotificationPreferences.safeParse({ ...preferences, load_state: 'broken' }).success).toBe(false)
    expect(NotificationPreferencesUpdate.safeParse({ global: { task_failed: { popup: false } } }).success).toBe(false)
    expect(NotificationPreferencesConflict.safeParse({ error: 'x', code: 'notification_switch_locked' }).success).toBe(false)
  })
  it('rejects an unknown top-level field on each preferences shape (strict)', () => {
    expect(NotificationPreferences.safeParse({ ...preferences, live_seq: 0 }).success).toBe(false)
    expect(NotificationPreferencesUpdate.safeParse({ base_revision: 4, external: true }).success).toBe(false)
    expect(NotificationPreferencesConflict.safeParse({ error: 'changed', code: 'preferences_changed', retry: true }).success).toBe(false)
  })
})
