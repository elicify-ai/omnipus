// notifications-harness.smoke.test.ts — smoke test for the Notifications
// landing-1 harness (src/test/notifications-harness.ts).
//
// This file proves ONE thing only: the harness plumbing itself works — a fed
// frame is received by a consumer, and the fake REST layer returns the §7.3
// response shapes with spec-derived failure codes. It asserts NOTHING about
// the notification centre feature: WP-4 UI/store behaviour is RED's subject in
// the dedicated test files, not here.
//
// Every expected value below is derived from the frozen spec
// (docs/internal/specs/notifications-spec.md, sections cited per assertion),
// never from running product code.

import { describe, expect, it } from 'vitest'

import {
  FakeApiError,
  FakeNotificationPushChannel,
  FakeNotificationsRestApi,
  NotificationStoreSink,
  LANDING1_KINDS,
  LANDING2_KINDS,
  makeClearedFrame,
  makeChangedFrame,
  makeCreatedFrame,
  makeDeletedFrame,
  makeNotification,
  makeNotificationList,
  makePreferences,
  makePreferencesUpdate,
} from './notifications-harness'

describe('notifications harness: fixture builders produce the frozen §7 shapes', () => {
  it('makeNotification fills every §7.1 required field with §6-derived category, severity and target', () => {
    // §6 catalogue row for task_failed: tasks_plans / error / On / task screen;
    // §7.6: a task target requires workspace_id + task_id.
    const n = makeNotification({ id: 'n1' })
    expect(n.id).toBe('n1')
    expect(n.type).toBe('task_failed')
    expect(n.category).toBe('tasks_plans')
    expect(n.severity).toBe('error')
    expect(n.read).toBe(false)
    expect(n.revision).toBe(1)
    expect(n.target.screen).toBe('task')
    expect(n.target.workspace_id).toBe('ws-fixture')
    expect(n.target.task_id).toBe('task-fixture')
    // Founder N2 = A: the volatile mode is gone — a fixture must not carry
    // `persisted` or `live_seq` (§7.1, §8.4.2 "Removed 2026-12-01").
    expect(Object.hasOwn(n, 'persisted')).toBe(false)
    expect(Object.hasOwn(n, 'live_seq')).toBe(false)
  })

  it('a needs_you kind gets the locked §6 row and a chat target with a session id inside target (G1)', () => {
    // §6: approval_requested — needs_you / needs_you severity; §7.6 + §7.1
    // line 599: session_id lives in `target`, schedule_id is removed.
    const n = makeNotification({ type: 'approval_requested' })
    expect(n.category).toBe('needs_you')
    expect(n.severity).toBe('needs_you')
    expect(n.target.screen).toBe('chat')
    expect(n.target.session_id).toBe('session-fixture')
    expect(Object.hasOwn(n, 'schedule_id')).toBe(false)
    expect(Object.hasOwn(n, 'session_id')).toBe(false)
  })

  it('exposes the 11 landing-1 kinds and the 8 landing-2 kinds separately (§1.6)', () => {
    expect(LANDING1_KINDS).toHaveLength(11)
    expect(LANDING2_KINDS).toHaveLength(8)
    // §6: stop_notice is removed (D68), notification_delivery_failed is Part-2
    // reserved — neither is a kind at all.
    expect(LANDING1_KINDS).not.toContain('stop_notice')
    expect(LANDING1_KINDS).not.toContain('notification_delivery_failed')
    // §1.6: the 8 incident/memory/disk kinds are landing 2.
    expect(LANDING2_KINDS).toContain('provider_unreachable')
    expect(LANDING2_KINDS).toContain('resources_low')
  })

  it('makeNotificationList derives unread_count from read:false items (§7.1)', () => {
    const list = makeNotificationList([
      makeNotification({ id: 'a' }),
      makeNotification({ id: 'b', read: true }),
    ])
    expect(list.items).toHaveLength(2)
    expect(list.unread_count).toBe(1)
    expect(list.revision).toBe(1)
    expect(Object.hasOwn(list, 'live_seq')).toBe(false) // N2 = A
  })

  it('makePreferences carries exactly 19 kinds, all eight added defaults and the three Needs-you locks (§6/S-L2-03)', () => {
    const prefs = makePreferences()
    expect(prefs.load_state).toBe('ok')
    const kinds = prefs.catalogue.map((row) => row.kind)
    expect(kinds).toHaveLength(19)
    expect([...kinds].sort()).toEqual([...LANDING1_KINDS, ...LANDING2_KINDS].sort())
    expect(kinds).not.toContain('stop_notice')
    for (const kind of LANDING2_KINDS) {
      expect(prefs.catalogue.find((row) => row.kind === kind), `§6: ${kind} is global-only, On/On and unlocked`).toEqual({
        kind, category: 'system_wide', workspace_overridable: false,
        default_notify: true, default_popup: true, notify_locked: false, popup_locked: false,
      })
      expect(prefs.global[kind]).toEqual({ notify: true, popup: true })
    }
    // §6: task_finished Off/Off, task_failed On/On, knowledge_drift On but pop-up Off.
    expect(prefs.global.task_finished).toEqual({ notify: false, popup: false })
    expect(prefs.global.task_failed).toEqual({ notify: true, popup: true })
    expect(prefs.global.knowledge_drift).toEqual({ notify: true, popup: false })
    // §6/D69: the three Needs-you kinds are locked.
    const locked = prefs.catalogue.filter((row) => row.notify_locked && row.popup_locked).map((row) => row.kind)
    expect(locked.sort()).toEqual(['approval_requested', 'goal_paused', 'question_asked'].sort())
    // §9.1: workspace overrides exist for Tasks & plans and Needs-you kinds only.
    const overridable = prefs.catalogue.filter((row) => row.workspace_overridable).map((row) => row.category)
    expect(overridable.every((c) => c !== 'system_wide')).toBe(true)
  })
})

describe('notifications harness: fake push channel delivers §7.2 frames to a consumer', () => {
  it('feeds a notification_created frame and the consumer store receives the item', () => {
    const channel = new FakeNotificationPushChannel()
    const sink = new NotificationStoreSink()
    channel.subscribe((frame) => sink.applyFrame(frame))

    const item = makeNotification({ id: 'created-1' })
    channel.emit(makeCreatedFrame(item, true))

    expect(sink.items.get('created-1')).toBeDefined()
    expect(sink.items.get('created-1')?.title).toBe(item.title)
    expect(sink.unreadCount).toBe(1)
    expect(channel.emitted).toHaveLength(1)
    expect(channel.emitted[0]?.type).toBe('notification_created')
  })

  it('a notification_changed frame updates the item in place and carries no popup field (§7.2)', () => {
    const channel = new FakeNotificationPushChannel()
    const sink = new NotificationStoreSink()
    channel.subscribe((frame) => sink.applyFrame(frame))

    channel.emit(makeCreatedFrame(makeNotification({ id: 'chg-1' })))
    const resolved = makeNotification({ id: 'chg-1', read: true, resolved_at_ms: 1234 })
    channel.emit(makeChangedFrame('resolved', resolved))

    const stored = sink.items.get('chg-1')
    expect(stored?.read).toBe(true)
    expect(stored?.resolved_at_ms).toBe(1234)
    expect(sink.unreadCount).toBe(0)
    // §7.2: notification_changed "has no popup field, so a change can never
    // raise a pop-up" — the builder must not invent one.
    const frame = makeChangedFrame('updated', resolved)
    expect(Object.hasOwn(frame, 'popup')).toBe(false)
  })

  it('a notification_cleared frame removes exactly its ids and a duplicate emit is a safe no-op (§7.2 idempotence)', () => {
    const channel = new FakeNotificationPushChannel()
    const sink = new NotificationStoreSink()
    channel.subscribe((frame) => sink.applyFrame(frame))

    channel.emit(makeCreatedFrame(makeNotification({ id: 'c-1' })))
    channel.emit(makeCreatedFrame(makeNotification({ id: 'c-2' })))
    channel.emit(makeCreatedFrame(makeNotification({ id: 'c-3', read: true })))

    channel.emit(makeClearedFrame(['c-1', 'c-2'], { revision: 7 }))
    expect(sink.items.has('c-1')).toBe(false)
    expect(sink.items.has('c-2')).toBe(false)
    expect(sink.items.has('c-3')).toBe(true)
    expect(sink.removals).toEqual(['c-1', 'c-2'])

    // §7.2: "removing an absent id is a no-op, so a replayed or duplicated
    // frame changes nothing."
    expect(() => channel.emit(makeClearedFrame(['c-1', 'c-2']))).not.toThrow()
    expect(sink.items.has('c-3')).toBe(true)
    expect(sink.removals).toEqual(['c-1', 'c-2', 'c-1', 'c-2']) // recorded, not fatal
  })

  it('a notification_deleted frame removes one item and carries only id + revision (§7.2, N2 = A)', () => {
    const channel = new FakeNotificationPushChannel()
    const sink = new NotificationStoreSink()
    channel.subscribe((frame) => sink.applyFrame(frame))

    channel.emit(makeCreatedFrame(makeNotification({ id: 'd-1' })))
    // The item must be present BEFORE the removal frame — otherwise the
    // removal assertion below could hold vacuously (nothing was ever there).
    expect(sink.items.has('d-1')).toBe(true)
    channel.emit(makeDeletedFrame('d-1', { revision: 9 }))
    expect(sink.items.has('d-1')).toBe(false)

    const frame = makeDeletedFrame('d-1', { revision: 9 })
    expect(frame.type).toBe('notification_deleted')
    expect(frame.revision).toBe(9)
    // N2 = A: no live_seq on removal frames.
    expect(Object.hasOwn(frame, 'live_seq')).toBe(false)
    const cleared = makeClearedFrame(['x'], { revision: 3 })
    expect(Object.hasOwn(cleared, 'live_seq')).toBe(false)
  })
})

describe('notifications harness: fake REST layer answers the §7.3 surface', () => {
  it('lists the seeded dataset and reports 404 when deleting an unknown id (§7.3)', async () => {
    const api = new FakeNotificationsRestApi()
    const seeded = makeNotificationList([makeNotification({ id: 'kept-1' })], { revision: 4 })
    api.seed(seeded)

    const listed = await api.listNotifications()
    expect(listed.items.map((n) => n.id)).toEqual(['kept-1'])
    expect(listed.unread_count).toBe(1)
    expect(listed.revision).toBe(4)

    const err = await api.deleteNotification('never-existed').then(
      () => null,
      (e: unknown) => e,
    )
    expect(err).toBeInstanceOf(FakeApiError)
    expect((err as FakeApiError).status).toBe(404)
  })

  it('mark-read mutates the dataset and delete of a seeded id succeeds with 204 semantics (§7.3)', async () => {
    const api = new FakeNotificationsRestApi()
    api.seed(makeNotificationList([makeNotification({ id: 'r-1' })]))
    await expect(api.markNotificationRead('r-1')).resolves.toBeUndefined()
    const listed = await api.listNotifications()
    expect(listed.items[0]?.read).toBe(true)
    expect(listed.unread_count).toBe(0)

    await expect(api.deleteNotification('r-1')).resolves.toBeUndefined()
    const after = await api.listNotifications()
    expect(after.items).toHaveLength(0)
  })

  it('rejects a stale base_revision with the ONE 409 body, current present (G2, §7.3)', async () => {
    const prefs = makePreferences({ revision: 5 })
    const api = new FakeNotificationsRestApi(prefs)
    const err = await api.updateNotificationPreferences(makePreferencesUpdate({ base_revision: 4 })).then(
      () => null,
      (e: unknown) => e,
    )
    expect(err).toBeInstanceOf(FakeApiError)
    const conflict = err as FakeApiError
    expect(conflict.status).toBe(409)
    expect(conflict.code).toBe('preferences_changed')
    // G2: body is NotificationPreferencesConflict; `current` present here and
    // carries the current preferences.
    const body = conflict.body as { code: string; current?: unknown }
    expect(body.code).toBe('preferences_changed')
    expect(body.current).toBe(prefs)
  })

  it('refuses an update while unreadable without replace_unreadable (no current), and accepts it with the flag (§9.1, §9.2, G2)', async () => {
    const prefs = makePreferences({ revision: 2, load_state: 'unreadable' })
    const api = new FakeNotificationsRestApi(prefs)

    const refused = await api
      .updateNotificationPreferences(makePreferencesUpdate({ base_revision: 2 }))
      .then(
        () => null,
        (e: unknown) => e,
      )
    expect(refused).toBeInstanceOf(FakeApiError)
    expect((refused as FakeApiError).status).toBe(409)
    expect((refused as FakeApiError).code).toBe('preferences_unreadable')
    // G2: `current` is ABSENT for preferences_unreadable.
    expect(((refused as FakeApiError).body as { current?: unknown }).current).toBeUndefined()

    const accepted = await api.updateNotificationPreferences(
      makePreferencesUpdate({ base_revision: 2, replace_unreadable: true, global: { task_failed: { notify: false } } }),
    )
    expect(accepted.revision).toBe(3)
    expect(accepted.global.task_failed).toEqual({ notify: false, popup: true }) // field-level partial (§7.3)
    expect(accepted.load_state).toBe('unreadable') // the fake flips nothing server-side; the UI owns that flow
  })

  it('failNext injects a one-shot 500 notification_store_unwritable, then the op recovers (§7.3 mark-read failure)', async () => {
    const api = new FakeNotificationsRestApi()
    api.seed(makeNotificationList([makeNotification({ id: 'mr-1' })]))
    api.failNext('markRead', 500, 'notification_store_unwritable')

    const err = await api.markNotificationRead('mr-1').then(
      () => null,
      (e: unknown) => e,
    )
    expect(err).toBeInstanceOf(FakeApiError)
    expect((err as FakeApiError).status).toBe(500)
    expect((err as FakeApiError).code).toBe('notification_store_unwritable')
    // §7.3: "nothing changed, nothing pushed" — the item stays unread.
    expect((await api.listNotifications()).items[0]?.read).toBe(false)
  })

  it('records every call so tests can assert what the code under test invoked', async () => {
    const api = new FakeNotificationsRestApi()
    api.seed(makeNotificationList([]))
    await api.listNotifications()
    await api.clearNotifications()
    await api.getNotificationPreferences()
    expect(api.calls.map((c) => c.op)).toEqual(['list', 'clear', 'getPreferences'])
  })
})
