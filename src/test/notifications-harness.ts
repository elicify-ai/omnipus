// notifications-harness.ts — test harness for the Notifications #1604 centre
// slice (landing 1, WP-4). HARNESS ONLY: it contains NO feature assertions and
// implements NO production behaviour. It lets tests feed a notification feed
// and a preferences record to UI/store code without a running backend.
//
// WIRE SHAPES: the provisional shapes from the 30 Nov prep are GONE. This
// module re-exports the generated contract types (Hard Constraint #8,
// contracts commit 0de100d6f, spec docs/internal/specs/notifications-spec.md
// §7.1–§7.3) as the single import point for notification fixtures. Founder
// N2 = A dropped the volatile mode (`persisted`, `live_seq` are not on the
// wire and MUST NOT be seeded or asserted anywhere); G1 moved `session_id`
// into `target` and removed `schedule_id`; G2 made
// `NotificationPreferencesConflict` the one 409 body, `current` present only
// for `preferences_changed`.
//
// Scope notes, so tests do not expect more than the harness provides:
//   - The REST fake emulates the §7.3 response surface (status codes, bodies,
//     revision conflict, unreadable-file conflict) and one-shot failure
//     injection. It does NOT emulate server-side revision arithmetic — tests
//     control the counters explicitly, because what is under test is the
//     browser's handling, not the server's. Landing 1 per §1.6: the fake's
//     catalogue carries ONLY the 11 produced kinds; the 8 incident, memory
//     and disk kinds are landing 2 and never appear in landing-1 data.
//   - "Resolution" has no REST operation (§7.3): a server-side resolve arrives
//     as a `notification_changed` frame with `change: 'resolved'` (§8.3). The
//     fake's read/mark-all-read methods are the only REST state ops; a test
//     models a resolve by seeding `resolved_at_ms` or emitting a changed frame.
//   - The push fake is a synchronous in-process channel standing in for the
//     four §7.2 frame types arriving over the WebSocket; it models neither
//     connection lifecycle nor per-recipient delivery filtering (§7.2 — the
//     server filters; the browser seam under test starts at the decoded frame).
//
// Traces to: notifications spec §1.6, §6, §7.1–§7.3, §7.6, §8.6, §9.1–§9.2.

// ═══ 1. Wire shapes — generated contract types (re-exported) ════════════════

export type {
  FailureReason,
  NotificationKind,
  NotificationList,
  NotificationPreferences,
  NotificationPreferencesConflict,
  NotificationPreferencesUpdate,
} from '@/lib/api/generated/openapi-types'
export type {
  Notification,
  NotificationChangedFrame,
  NotificationClearedFrame,
  NotificationCreatedFrame,
  NotificationDeletedFrame,
  NotificationTarget,
} from '@/lib/api/generated/asyncapi-types'

import type {
  NotificationKind,
  NotificationList,
  NotificationPreferences,
  NotificationPreferencesConflict,
  NotificationPreferencesUpdate,
} from '@/lib/api/generated/openapi-types'
import type { Notification } from '@/lib/api/generated/asyncapi-types'
import type {
  NotificationChangedFrame,
  NotificationClearedFrame,
  NotificationCreatedFrame,
  NotificationDeletedFrame,
} from '@/lib/api/generated/asyncapi-types'

/** §7.2 — the four strict frame types. A test pushes exactly these. */
export type NotificationPushFrame =
  | NotificationCreatedFrame
  | NotificationChangedFrame
  | NotificationDeletedFrame
  | NotificationClearedFrame

/** §7.3 catalogue row — derived from the generated preferences shape. */
export type NotificationCatalogueRow = NotificationPreferences['catalogue'][number]

/** §7.3 workspace override field value (tri-state; absent means inherit). */
export type WorkspacePreferenceValue = NotificationPreferences['workspaces'][string][NotificationKind]['notify']

// ═══ 2. §6 catalogue defaults + §1.6 landing-1 visibility (fixture data) ════

// Severity / notify / pop-up per §6's catalogue table; the three Needs-you
// kinds are locked on (D69, D67); `knowledge_drift` notifies but does NOT pop
// up. `workspace_overridable` is §9.1's rule: Tasks & plans and Needs-you
// kinds only. Default target screens are §6's "Target screen" column.
const KIND_CATALOGUE: Record<NotificationKind, {
  category: Notification['category']
  severity: Notification['severity']
  notify: boolean
  popup: boolean
  locked: boolean
  screen: Notification['target']['screen']
  /** §1.6: landing 1 produces exactly these 11 kinds; the other 8 are
   * landing 2 (incident, memory, disk) and never appear in landing-1 data. */
  landing1: boolean
}> = {
  approval_requested: { category: 'needs_you', severity: 'needs_you', notify: true, popup: true, locked: true, screen: 'chat', landing1: true },
  question_asked: { category: 'needs_you', severity: 'needs_you', notify: true, popup: true, locked: true, screen: 'chat', landing1: true },
  goal_paused: { category: 'needs_you', severity: 'needs_you', notify: true, popup: true, locked: true, screen: 'chat', landing1: true },
  task_started: { category: 'tasks_plans', severity: 'info', notify: false, popup: false, locked: false, screen: 'task', landing1: true },
  task_finished: { category: 'tasks_plans', severity: 'success', notify: false, popup: false, locked: false, screen: 'task', landing1: true },
  task_failed: { category: 'tasks_plans', severity: 'error', notify: true, popup: true, locked: false, screen: 'task', landing1: true },
  schedule_finished: { category: 'tasks_plans', severity: 'success', notify: true, popup: true, locked: false, screen: 'task', landing1: true },
  schedule_failed: { category: 'tasks_plans', severity: 'error', notify: true, popup: true, locked: false, screen: 'task', landing1: true },
  goal_reached: { category: 'tasks_plans', severity: 'success', notify: false, popup: false, locked: false, screen: 'chat', landing1: true },
  goal_given_up: { category: 'tasks_plans', severity: 'warning', notify: false, popup: false, locked: false, screen: 'chat', landing1: true },
  knowledge_drift: { category: 'system_wide', severity: 'warning', notify: true, popup: false, locked: false, screen: 'knowledge_base', landing1: true },
  // D68 (CA 12:05Z/12:35Z, restored at b59fd6956): stop_notice keeps working
  // in landing 1 — category system_wide, target chat via target.session_id,
  // never a pop-up (D31), notify on WITHOUT a switch, no preference row (GET
  // prefs leaves it out; PATCH naming it 400 unknown_notification_kind), no
  // coalesce key (every failed Stop is a new unread entry). Severity is
  // per-outcome today (warning for partial/latch/approved, error for a
  // settled/cancel failure — pkg/gateway/websocket_cancel.go); fixtures
  // default to warning and override per scenario. landing1 is true but it is
  // NOT one of the 11 produced kinds — excluded from LANDING1_KINDS below.
  stop_notice: { category: 'system_wide', severity: 'warning', notify: true, popup: false, locked: false, screen: 'chat', landing1: true },
  provider_unreachable: { category: 'system_wide', severity: 'error', notify: true, popup: true, locked: false, screen: 'providers_settings', landing1: false },
  provider_error: { category: 'system_wide', severity: 'error', notify: true, popup: true, locked: false, screen: 'providers_settings', landing1: false },
  provider_quota_exhausted: { category: 'system_wide', severity: 'error', notify: true, popup: true, locked: false, screen: 'providers_settings', landing1: false },
  provider_rate_limited: { category: 'system_wide', severity: 'warning', notify: true, popup: true, locked: false, screen: 'providers_settings', landing1: false },
  provider_connections_failing: { category: 'system_wide', severity: 'error', notify: true, popup: true, locked: false, screen: 'providers_settings', landing1: false },
  connection_restored: { category: 'system_wide', severity: 'success', notify: true, popup: true, locked: false, screen: 'providers_settings', landing1: false },
  resources_low: { category: 'system_wide', severity: 'warning', notify: true, popup: true, locked: false, screen: 'performance_settings', landing1: false },
  concurrency_reduced: { category: 'system_wide', severity: 'warning', notify: true, popup: true, locked: false, screen: 'performance_settings', landing1: false },
}

/** The 11 kinds landing 1 produces (§1.6), in §6 table order. `stop_notice`
 * is excluded on purpose: D68 keeps it working in landing 1, but it is not
 * one of the 11 produced kinds and has no preference row. */
export const LANDING1_KINDS: NotificationKind[] = (Object.keys(KIND_CATALOGUE) as NotificationKind[]).filter((k) => KIND_CATALOGUE[k].landing1 && k !== 'stop_notice')

/** The 8 kinds landing 2 adds (§1.6); landing-1 screens must never show them. */
export const LANDING2_KINDS: NotificationKind[] = (Object.keys(KIND_CATALOGUE) as NotificationKind[]).filter((k) => !KIND_CATALOGUE[k].landing1)

// ═══ 3. Fixture builders ═════════════════════════════════════════════════════

// Fixed, deterministic epoch for every fixture timestamp (2025-12-16T00:00Z).
// No counter-based generation — same rule as factories.ts: explicit and
// deterministic beats unique-and-hidden-coupled.
export const FIXTURE_EPOCH_MS = 1_764_000_000_000

// §7.6 "Required ids per screen" — a fixture target must satisfy its screen's
// required ids, because target tests key off them (§7.6; DS-TARGET).
const SCREEN_DEFAULT_TARGET: Record<Notification['target']['screen'], Notification['target']> = {
  chat: { screen: 'chat', session_id: 'session-fixture' },
  task: { screen: 'task', workspace_id: 'ws-fixture', task_id: 'task-fixture' },
  plan: { screen: 'plan', workspace_id: 'ws-fixture', plan_id: 'plan-fixture' },
  agent: { screen: 'agent', agent_id: 'agent-fixture' },
  providers_settings: { screen: 'providers_settings', provider_id: 'provider-fixture' },
  performance_settings: { screen: 'performance_settings' },
  knowledge_base: {
    screen: 'knowledge_base',
    workspace_id: 'ws-fixture',
    root_path: 'kb-fixture',
    collection_id: 'collection-fixture',
  },
}

/** Builds a §7.1 `Notification`. Category, severity and target default from
 * §6's catalogue row for `type` (target: §6's screen column with §7.6's
 * required ids for that screen), so a fixture cannot silently pair a kind with
 * the wrong category, severity or target; pass overrides to vary one scenario
 * field at a time. Founder N2 = A: there is no `persisted`/`live_seq` to seed. */
export function makeNotification(overrides: Partial<Notification> = {}): Notification {
  const kind = overrides.type ?? 'task_failed'
  const row = KIND_CATALOGUE[kind]
  return {
    id: 'notif-fixture',
    type: kind,
    title: 'Task "fixture task" failed',
    read: false,
    created_at_ms: FIXTURE_EPOCH_MS,
    revision: 1,
    ...overrides,
    // Recomputed after the spread so a Partial override cannot desynchronise
    // kind and category/severity/target (the same guard factories.ts uses for
    // Agent). These three always win unless explicitly overridden.
    category: overrides.category ?? row.category,
    severity: overrides.severity ?? row.severity,
    target: overrides.target ?? SCREEN_DEFAULT_TARGET[row.screen],
  }
}

/** Builds a §7.1 `NotificationList`. `unread_count` defaults to the count of
 * `read: false` items (§7.1: "unread_count = items with read: false"); pass it
 * explicitly only to model a desynchronised server. */
export function makeNotificationList(items: Notification[], overrides: Partial<Omit<NotificationList, 'items'>> = {}): NotificationList {
  return {
    items,
    unread_count: items.filter((n) => !n.read).length,
    revision: 1,
    ...overrides,
  }
}

/** Builds the §7.3 catalogue rows — landing 1: exactly the 11 produced kinds
 * (§1.6), defaults from §6. */
export function makeCatalogue(): NotificationCatalogueRow[] {
  return LANDING1_KINDS.map((kind) => {
    const row = KIND_CATALOGUE[kind]
    return {
      kind,
      category: row.category,
      workspace_overridable: row.category !== 'system_wide',
      default_notify: row.notify,
      default_popup: row.popup,
      notify_locked: row.locked,
      popup_locked: row.locked,
    }
  })
}

/** Builds §7.3 `NotificationPreferences`: `load_state: 'ok'`, global set for
 * the landing-1 kinds to their §6 defaults, no workspace overrides.
 * `load_state` and the `workspaces` map are the fields the preferences tests
 * vary. */
export function makePreferences(overrides: Partial<Omit<NotificationPreferences, 'catalogue' | 'global'>> = {}): NotificationPreferences {
  const global = {} as NotificationPreferences['global']
  for (const kind of LANDING1_KINDS) {
    global[kind] = { notify: KIND_CATALOGUE[kind].notify, popup: KIND_CATALOGUE[kind].popup }
  }
  return {
    revision: 0,
    load_state: 'ok',
    catalogue: makeCatalogue(),
    global,
    workspaces: {},
    ...overrides,
  }
}

/** Builds a §7.3 `NotificationPreferencesUpdate` against `base_revision` 0. */
export function makePreferencesUpdate(overrides: Partial<NotificationPreferencesUpdate> = {}): NotificationPreferencesUpdate {
  // §7.3: base_revision is REQUIRED on every update; the fixture always
  // carries one (0 unless overridden).
  return { base_revision: 0, ...overrides } as NotificationPreferencesUpdate
}

// ═══ 4. Frame builders (§7.2) ════════════════════════════════════════════════

export function makeCreatedFrame(notification: Notification, popup = false): NotificationCreatedFrame {
  return { type: 'notification_created', notification, popup }
}

export function makeChangedFrame(
  change: 'updated' | 'read' | 'resolved',
  notification: Notification,
): NotificationChangedFrame {
  return { type: 'notification_changed', change, notification }
}

/** Removal revision defaults to "right after the removal" of one item whose
 * last change was revision 1 (§7.2: removal frames carry the store revision as
 * it stands right after the removal). */
export function makeDeletedFrame(id: string, overrides: { revision?: number } = {}): NotificationDeletedFrame {
  return { type: 'notification_deleted', id, revision: overrides.revision ?? 2 }
}

/** §7.2: one frame per operation carrying ALL its ids (at least 1, unique; no
 * upper bound since founder N2 = A dropped batching). */
export function makeClearedFrame(
  clearedIds: string[],
  overrides: { revision?: number } = {},
): NotificationClearedFrame {
  return { type: 'notification_cleared', cleared_ids: clearedIds, revision: overrides.revision ?? 2 }
}

// ═══ 5. Fake push channel (§7.2 frames over the WebSocket seam) ══════════════

export class FakeNotificationPushChannel {
  private readonly listeners = new Set<(frame: NotificationPushFrame) => void>()
  private readonly log: NotificationPushFrame[] = []

  subscribe(listener: (frame: NotificationPushFrame) => void): () => void {
    this.listeners.add(listener)
    return () => {
      this.listeners.delete(listener)
    }
  }

  /** Delivers synchronously to every current subscriber, in subscription
   * order, and records the frame. Late subscribers do NOT receive past frames
   * — a test that wants a replay emits again (or reads `emitted`). */
  emit(frame: NotificationPushFrame): void {
    this.log.push(frame)
    for (const listener of this.listeners) listener(frame)
  }

  get emitted(): readonly NotificationPushFrame[] {
    return this.log
  }

  get subscriberCount(): number {
    return this.listeners.size
  }
}

// ═══ 6. Fake REST layer (§7.3) ═══════════════════════════════════════════════

/** Thrown by the fake's methods on every non-2xx answer. Per G2 there is one
 * 409 body shape, `NotificationPreferencesConflict`; `current` is present only
 * for `preferences_changed` (§7.3). */
export class FakeApiError extends Error {
  constructor(
    readonly status: number,
    readonly code?: string,
    readonly body?: unknown,
  ) {
    super(`fake REST error ${status}${code ? ` (${code})` : ''}`)
    this.name = 'FakeApiError'
  }
}

export type NotificationRestOp =
  | 'list'
  | 'markRead'
  | 'markAllRead'
  | 'delete'
  | 'clear'
  | 'getPreferences'
  | 'updatePreferences'

interface PlannedFailure {
  status: number
  code?: string
  body?: unknown
}

export interface RecordedApiCall {
  op: NotificationRestOp
  detail?: Record<string, unknown>
}

/** In-memory §7.3 surface over a seeded dataset. Mutations marked "saved" bump
 * `revision` by one (§8.4.1: one revision per saved change) — `revision` is
 * the only counter (founder N2 = A). */
export class FakeNotificationsRestApi {
  private items = new Map<string, Notification>()
  private listRevision = 0
  private preferences: NotificationPreferences
  private readonly planned: Partial<Record<NotificationRestOp, PlannedFailure[]>> = {}
  private readonly alwaysFail = new Map<NotificationRestOp, PlannedFailure>()
  readonly calls: RecordedApiCall[] = []

  constructor(preferences: NotificationPreferences = makePreferences()) {
    this.preferences = preferences
  }

  /** Seeds the dataset the way a snapshot would arrive; also resets the call
   * log and the failure plans so each test starts clean. */
  seed(list: NotificationList): void {
    this.items = new Map(list.items.map((n) => [n.id, n]))
    this.listRevision = list.revision
    this.calls.length = 0
    for (const op of Object.keys(this.planned) as NotificationRestOp[]) delete this.planned[op]
    this.alwaysFail.clear()
  }

  seedPreferences(preferences: NotificationPreferences): void {
    this.preferences = preferences
  }

  /** One-shot failure for the op's NEXT call only. `body` is the §7.3 conflict
   * payload (e.g. a `NotificationPreferencesConflict`). */
  failNext(op: NotificationRestOp, status: number, code?: string, body?: unknown): void {
    const queue = this.planned[op] ?? []
    queue.push({ status, code, body })
    this.planned[op] = queue
  }

  /** Failures for every subsequent call of the op, until `stopFailing`. */
  failAlways(op: NotificationRestOp, status: number, code?: string): void {
    this.alwaysFail.set(op, { status, code })
  }

  stopFailing(op: NotificationRestOp): void {
    this.alwaysFail.delete(op)
  }

  private takeFailure(op: NotificationRestOp): PlannedFailure | undefined {
    const always = this.alwaysFail.get(op)
    if (always) return always
    const queue = this.planned[op]
    return queue?.shift()
  }

  private record(op: NotificationRestOp, detail?: Record<string, unknown>): void {
    this.calls.push(detail ? { op, detail } : { op })
  }

  /** GET /notifications → 200 `NotificationList`. */
  async listNotifications(): Promise<NotificationList> {
    this.record('list')
    const failure = this.takeFailure('list')
    if (failure) throw new FakeApiError(failure.status, failure.code, failure.body)
    const items = [...this.items.values()]
    return {
      items,
      unread_count: items.filter((n) => !n.read).length,
      revision: this.listRevision,
    }
  }

  /** POST read-one (§7.3 `markNotificationRead`): 204; 404 for an unknown id;
   * 500 `notification_store_unwritable` (injected) leaves the item unread
   * server-side — nothing changed, nothing pushed. */
  async markNotificationRead(id: string): Promise<void> {
    this.record('markRead', { id })
    const failure = this.takeFailure('markRead')
    if (failure) throw new FakeApiError(failure.status, failure.code, failure.body)
    const item = this.items.get(id)
    if (!item) throw new FakeApiError(404)
    if (!item.read) {
      this.items.set(id, { ...item, read: true })
      this.listRevision += 1
    }
  }

  /** POST read-all (§7.3 `markAllNotificationsRead`): 204; 500 injectable. */
  async markAllNotificationsRead(): Promise<void> {
    this.record('markAllRead')
    const failure = this.takeFailure('markAllRead')
    if (failure) throw new FakeApiError(failure.status, failure.code, failure.body)
    for (const [id, item] of this.items) {
      if (!item.read) this.items.set(id, { ...item, read: true })
    }
    this.listRevision += 1
  }

  /** DELETE /notifications/{id}: 204; 404 unknown id; 500
   * `notification_store_unwritable` (injected) removes nothing. No 409 — a
   * waiting Needs-you entry may be deleted (D80). */
  async deleteNotification(id: string): Promise<void> {
    this.record('delete', { id })
    const failure = this.takeFailure('delete')
    if (failure) throw new FakeApiError(failure.status, failure.code, failure.body)
    if (!this.items.delete(id)) throw new FakeApiError(404)
    this.listRevision += 1
  }

  /** DELETE /notifications (`clearNotifications`): 204, everything removed,
   * waiting entries included (D80), one store change = one `notification_cleared`
   * frame with all ids (§7.2 — no batching since founder N2 = A). */
  async clearNotifications(): Promise<void> {
    this.record('clear')
    const failure = this.takeFailure('clear')
    if (failure) throw new FakeApiError(failure.status, failure.code, failure.body)
    this.items.clear()
    this.listRevision += 1
  }

  /** GET /notification-preferences → 200 `NotificationPreferences` (landing 1:
   * catalogue of the 11 produced kinds, §1.6). */
  async getNotificationPreferences(): Promise<NotificationPreferences> {
    this.record('getPreferences')
    const failure = this.takeFailure('getPreferences')
    if (failure) throw new FakeApiError(failure.status, failure.code, failure.body)
    return this.preferences
  }

  /** PATCH /notification-preferences (§9.2 update protocol): 200 with the new
   * preferences; 409 with the ONE conflict body `NotificationPreferencesConflict`
   * — `current` only for `preferences_changed` (G2, §7.3). The other 400 codes
   * of §9.2 are server-side validation — a test models them with `failNext`. */
  async updateNotificationPreferences(update: NotificationPreferencesUpdate): Promise<NotificationPreferences> {
    this.record('updatePreferences', { base_revision: update.base_revision })
    const failure = this.takeFailure('updatePreferences')
    if (failure) throw new FakeApiError(failure.status, failure.code, failure.body)
    if (update.base_revision !== this.preferences.revision) {
      // G2: one 409 body shape; `current` present only here.
      throw new FakeApiError(409, 'preferences_changed', {
        error: 'notification preferences changed elsewhere',
        code: 'preferences_changed',
        current: this.preferences,
      } satisfies NotificationPreferencesConflict)
    }
    if (this.preferences.load_state === 'unreadable' && update.replace_unreadable !== true) {
      // G2: no `current` for `preferences_unreadable`.
      throw new FakeApiError(409, 'preferences_unreadable', {
        error: 'saved notification settings could not be read',
        code: 'preferences_unreadable',
      } satisfies NotificationPreferencesConflict)
    }
    const global = { ...this.preferences.global }
    for (const [kind, fields] of Object.entries(update.global ?? {})) {
      const current = global[kind as NotificationKind] ?? { notify: false, popup: false }
      global[kind as NotificationKind] = { ...current, ...fields }
    }
    const workspaces = { ...this.preferences.workspaces }
    for (const [workspaceId, kinds] of Object.entries(update.workspaces ?? {})) {
      const merged = { ...(workspaces[workspaceId] ?? {}) }
      for (const [kind, fields] of Object.entries(kinds)) {
        const current = merged[kind as NotificationKind] ?? { notify: 'inherit', popup: 'inherit' }
        merged[kind as NotificationKind] = { ...current, ...fields }
      }
      workspaces[workspaceId] = merged
    }
    this.preferences = {
      ...this.preferences,
      revision: this.preferences.revision + 1,
      global,
      workspaces,
    }
    return this.preferences
  }
}

// ═══ 7. Dumb frame sink (smoke-test consumer — NOT the production rule) ══════

/** A deliberately dumb in-memory consumer that records what frames delivered.
 * It applies every upsert and every removal unconditionally — it implements
 * NONE of §8.4.3's ordering rule (revision gating, the refetch floor): that
 * rule is feature code, written in RED and tested against the real store
 * (src/store/notifications.reconcile.test.tsx, T-40). This sink exists only so
 * the harness smoke test can prove that a fed frame is received. */
export class NotificationStoreSink {
  readonly items = new Map<string, Notification>()
  readonly removals: string[] = []
  lastSnapshot: NotificationList | undefined

  applyFrame(frame: NotificationPushFrame): void {
    switch (frame.type) {
      case 'notification_created':
      case 'notification_changed':
        this.items.set(frame.notification.id, frame.notification)
        break
      case 'notification_deleted':
        this.items.delete(frame.id)
        this.removals.push(frame.id)
        break
      case 'notification_cleared':
        for (const id of frame.cleared_ids) {
          this.items.delete(id)
          this.removals.push(id)
        }
        break
    }
  }

  applySnapshot(list: NotificationList): void {
    this.items.clear()
    for (const item of list.items) this.items.set(item.id, item)
    this.lastSnapshot = list
  }

  get unreadCount(): number {
    let count = 0
    for (const item of this.items.values()) if (!item.read) count += 1
    return count
  }
}
