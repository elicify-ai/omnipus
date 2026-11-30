// notifications-harness.ts — PROVISIONAL test harness for the Notifications
// #1604 centre slice (WP-4 frontend). HARNESS ONLY: it contains NO feature
// assertions and implements NO production behaviour. It lets RED tests feed a
// notification feed and a preferences record to UI/store code without a
// running backend.
//
// ══ PROVISIONAL — SWAP POINT AT WP-0 ════════════════════════════════════════
// The wire shapes in the "PROVISIONAL WIRE SHAPES" section below are hand-
// written TypeScript transcriptions of the spec's contract sections
// (spec-snapshot-landing.md §7.1–§7.3 as of 2026-11-30, spec still in grill
// round 3; Q38 freezes the spec at build start). The contract YAML and the
// generated types (src/lib/api/generated/, Hard Constraint #8) DO NOT EXIST
// yet — WP-0 pushes them before any feature code.
//
// When WP-0 lands:
//   1. delete the "PROVISIONAL WIRE SHAPES" section,
//   2. re-export the same names from the generated modules
//      (`@/lib/api/generated/openapi-types` / `asyncapi-types`) in its place,
//   3. reconcile any field-name drift the grill's final round introduced.
// Everything below the section (builders, fakes, sink) consumes only the
// exported names, so the swap must not touch it. Until then this file is the
// ONE place these shapes live — no other test file may re-declare them.
//
// These declarations are wire-format shapes by intent (they mirror the future
// contract), temporarily hand-written because the contract push has not
// happened; they are test-only and never shipped in the app bundle
// (src/test/ is outside every app build entry).
// ════════════════════════════════════════════════════════════════════════════
//
// Scope notes, so tests do not expect more than the harness provides:
//   - The REST fake emulates the §7.3 response surface (status codes, bodies,
//     revision conflict, unreadable-file conflict) and one-shot failure
//     injection. It does NOT emulate §8.4 server internals (volatile tables,
//     live_seq arithmetic, batch splitting) — tests control the counters
//     explicitly, because what is under test is the browser's handling, not
//     the server's arithmetic.
//   - "Resolution" has no REST operation (§7.3): a server-side resolve arrives
//     as a `notification_changed` frame with `change: 'resolved'` (§8.3). The
//     fake's read/mark-all-read methods are the only REST state ops; a test
//     models a resolve by seeding `resolved_at_ms` or emitting a changed frame.
//   - The push fake is a synchronous in-process channel standing in for the
//     four §7.2 frame types arriving over the WebSocket; it models neither
//     connection lifecycle nor per-recipient delivery filtering (§7.2 — the
//     server filters; the browser seam under test starts at the decoded frame).
//
// Traces to: Notifications #1604 spec §6, §7.1–§7.3, §8.6, §9.1–§9.2.

// ═══ 1. PROVISIONAL WIRE SHAPES (swap point — see header) ════════════════════

/** §6 — Part 1 has exactly 19 kinds; the enum is closed (R-EV-1). */
export type NotificationKind =
  | 'approval_requested'
  | 'question_asked'
  | 'goal_paused'
  | 'task_started'
  | 'task_finished'
  | 'task_failed'
  | 'schedule_finished'
  | 'schedule_failed'
  | 'goal_reached'
  | 'goal_given_up'
  | 'provider_unreachable'
  | 'provider_error'
  | 'provider_quota_exhausted'
  | 'provider_rate_limited'
  | 'provider_connections_failing'
  | 'connection_restored'
  | 'resources_low'
  | 'concurrency_reduced'
  | 'knowledge_drift'

/** §7.1 `category` — new, required (R-NC-2). */
export type NotificationCategory = 'needs_you' | 'tasks_plans' | 'system_wide'

/** §7.1 `severity` (R-PU-1). */
export type NotificationSeverity = 'info' | 'success' | 'warning' | 'error' | 'needs_you'

/** §7.6 `NotificationTarget.screen` — every entry has a usable screen; no `none`. */
export type NotificationScreen =
  | 'chat'
  | 'task'
  | 'plan'
  | 'agent'
  | 'providers_settings'
  | 'performance_settings'
  | 'knowledge_base'

/** §7.6 `NotificationTarget`. */
export interface NotificationTarget {
  screen: NotificationScreen
  workspace_id?: string
  session_id?: string
  task_id?: string
  run_id?: string
  plan_id?: string
  agent_id?: string
  root_path?: string
  collection_id?: string
  provider_id?: string
}

/** §7.3 `FailureReason` (§14.1 classification vocabulary). */
export type FailureReason =
  | 'dns_failure'
  | 'connection_refused'
  | 'network_unreachable'
  | 'tls_failure'
  | 'timed_out'
  | 'connection_dropped'
  | 'http_status'
  | 'invalid_response'
  | 'unknown'

/** §7.1 `Notification` — strict, greenfield field set (no legacy top-level
 * schedule_id/session_id; they moved into `target`). */
export interface Notification {
  id: string
  type: NotificationKind
  category: NotificationCategory
  severity: NotificationSeverity
  title: string
  body?: string
  read: boolean
  /** New — set when handled anywhere / the condition cleared (R-NC-3). */
  resolved_at_ms?: number
  created_at_ms: number
  updated_at_ms?: number
  /** New — store revision of the item's last saved change; 0 if never saved (§8.4). */
  revision: number
  /** New — false while the latest change exists only in server memory (§8.4.2). */
  persisted: boolean
  /** New — 0 when the latest state is saved; else the volatile counter (§8.4.1). */
  live_seq: number
  workspace_id?: string
  target: NotificationTarget
  /** Provider id and display name for System-wide provider kinds. */
  provider_id?: string
  provider?: string
  /** int ≥ 0, updated on coalesce for provider incidents. */
  affected_chat_count?: number
  /** Only for `provider_connections_failing`: ≤ 10 observed causes (D64). */
  causes?: Array<{ provider: string; reason: FailureReason }>
  /** Only for `provider_connections_failing`; never silently truncated (R2-MAJ-004). */
  causes_omitted?: number
  /** Display only. */
  agent_id?: string
}

/** §7.1 `NotificationList` — saved and volatile items both travel in `items`. */
export interface NotificationList {
  items: Notification[]
  unread_count: number
  revision: number
  live_seq: number
}

/** §9.1 / §7.3 `NotificationPreferences` — workspace fields are tri-state; an
 * absent field means inherit. */
export type WorkspacePreferenceValue = 'inherit' | 'on' | 'off'

/** §7.3 catalogue row — read-only, every Part-1 kind. */
export interface NotificationCatalogueRow {
  kind: NotificationKind
  category: NotificationCategory
  workspace_overridable: boolean
  default_notify: boolean
  default_popup: boolean
  notify_locked: boolean
  popup_locked: boolean
}

/** §7.3 `NotificationPreferences`. */
export interface NotificationPreferences {
  revision: number
  load_state: 'ok' | 'defaults' | 'unreadable'
  catalogue: NotificationCatalogueRow[]
  global: Record<NotificationKind, { notify: boolean; popup: boolean }>
  workspaces: Record<string, Record<NotificationKind, {
    notify: WorkspacePreferenceValue
    popup: WorkspacePreferenceValue
  }>>
}

/** §7.3 `NotificationPreferencesUpdate` — field-level partial update. */
export interface NotificationPreferencesUpdate {
  base_revision: number
  replace_unreadable?: boolean
  global?: Partial<Record<NotificationKind, { notify?: boolean; popup?: boolean }>>
  workspaces?: Record<string, Record<NotificationKind, {
    notify?: WorkspacePreferenceValue
    popup?: WorkspacePreferenceValue
  }>>
}

/** §7.2 — the four strict frame types replace the single flat frame; none is
 * session-sequenced, and `notification_changed` has no `popup` field, so a
 * change can never raise a pop-up. */
export type NotificationPushFrame =
  | { type: 'notification_created'; notification: Notification; popup: boolean }
  | { type: 'notification_changed'; change: 'updated' | 'read' | 'resolved'; notification: Notification }
  | { type: 'notification_deleted'; id: string; revision: number; live_seq: number }
  | { type: 'notification_cleared'; cleared_ids: string[]; revision: number; live_seq: number }

// ═══ END PROVISIONAL WIRE SHAPES ═════════════════════════════════════════════

// ═══ 2. §6 catalogue defaults (fixture data transcribed from the spec) ═══════

// Severity / notify / pop-up / locks per §6's catalogue table; the three
// Needs-you kinds are locked on (D69, D67); `knowledge_drift` notifies but does
// NOT pop up. `workspace_overridable` is §9.1's rule: Tasks & plans and
// Needs-you kinds only. Default target screens are §6's "Target screen" column;
// kinds listed as "task / plan" default to `task`.
const KIND_CATALOGUE: Record<NotificationKind, {
  category: NotificationCategory
  severity: NotificationSeverity
  notify: boolean
  popup: boolean
  locked: boolean
  screen: NotificationScreen
}> = {
  approval_requested: { category: 'needs_you', severity: 'needs_you', notify: true, popup: true, locked: true, screen: 'chat' },
  question_asked: { category: 'needs_you', severity: 'needs_you', notify: true, popup: true, locked: true, screen: 'chat' },
  goal_paused: { category: 'needs_you', severity: 'needs_you', notify: true, popup: true, locked: true, screen: 'chat' },
  task_started: { category: 'tasks_plans', severity: 'info', notify: false, popup: false, locked: false, screen: 'task' },
  task_finished: { category: 'tasks_plans', severity: 'success', notify: false, popup: false, locked: false, screen: 'task' },
  task_failed: { category: 'tasks_plans', severity: 'error', notify: true, popup: true, locked: false, screen: 'task' },
  schedule_finished: { category: 'tasks_plans', severity: 'success', notify: true, popup: true, locked: false, screen: 'task' },
  schedule_failed: { category: 'tasks_plans', severity: 'error', notify: true, popup: true, locked: false, screen: 'task' },
  goal_reached: { category: 'tasks_plans', severity: 'success', notify: false, popup: false, locked: false, screen: 'chat' },
  goal_given_up: { category: 'tasks_plans', severity: 'warning', notify: false, popup: false, locked: false, screen: 'chat' },
  provider_unreachable: { category: 'system_wide', severity: 'error', notify: true, popup: true, locked: false, screen: 'providers_settings' },
  provider_error: { category: 'system_wide', severity: 'error', notify: true, popup: true, locked: false, screen: 'providers_settings' },
  provider_quota_exhausted: { category: 'system_wide', severity: 'error', notify: true, popup: true, locked: false, screen: 'providers_settings' },
  provider_rate_limited: { category: 'system_wide', severity: 'warning', notify: true, popup: true, locked: false, screen: 'providers_settings' },
  provider_connections_failing: { category: 'system_wide', severity: 'error', notify: true, popup: true, locked: false, screen: 'providers_settings' },
  connection_restored: { category: 'system_wide', severity: 'success', notify: true, popup: true, locked: false, screen: 'providers_settings' },
  resources_low: { category: 'system_wide', severity: 'warning', notify: true, popup: true, locked: false, screen: 'performance_settings' },
  concurrency_reduced: { category: 'system_wide', severity: 'warning', notify: true, popup: true, locked: false, screen: 'performance_settings' },
  knowledge_drift: { category: 'system_wide', severity: 'warning', notify: true, popup: false, locked: false, screen: 'knowledge_base' },
}

export const ALL_NOTIFICATION_KINDS: NotificationKind[] = Object.keys(KIND_CATALOGUE) as NotificationKind[]

// §7.6 "Required ids per screen" — a fixture target must satisfy its screen's
// required ids, because RED's target tests (T-43, DS-TARGET) key off them.
const SCREEN_DEFAULT_TARGET: Record<NotificationScreen, NotificationTarget> = {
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

// ═══ 3. Fixture builders ═════════════════════════════════════════════════════

// Fixed, deterministic epoch for every fixture timestamp (2025-12-16T00:00Z).
// No counter-based generation — same rule as factories.ts: explicit and
// deterministic beats unique-and-hidden-coupled.
export const FIXTURE_EPOCH_MS = 1_764_000_000_000

/** Builds a §7.1 `Notification`. Category, severity and target default from
 * §6's catalogue row for `type` (target: §6's screen column with §7.6's
 * required ids for that screen), so a fixture cannot silently pair a kind with
 * the wrong category, severity or target; pass overrides to vary one scenario
 * field at a time. */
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
    persisted: true,
    live_seq: 0,
    ...overrides,
    // Recomputed after the spread so a Partial override cannot desynchronise
    // kind and category/severity/target (the same guard factories.ts uses for
    // Agent's revision/figure/role). Kept out of the literal above so the key
    // is not duplicated (TS1117) — these three always win unless overridden.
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
    live_seq: 0,
    ...overrides,
  }
}

/** Builds the §7.3 catalogue rows — every Part-1 kind, defaults from §6. */
export function makeCatalogue(): NotificationCatalogueRow[] {
  return ALL_NOTIFICATION_KINDS.map((kind) => {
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

/** Builds §7.3 `NotificationPreferences`: `load_state: 'ok'`, global set to
 * every kind's §6 defaults, no workspace overrides. `load_state` and the
 * `workspaces` map are the fields the preferences tests vary. */
export function makePreferences(overrides: Partial<Omit<NotificationPreferences, 'catalogue' | 'global'>> = {}): NotificationPreferences {
  const global = {} as Record<NotificationKind, { notify: boolean; popup: boolean }>
  for (const kind of ALL_NOTIFICATION_KINDS) {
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
  return { base_revision: 0, ...overrides }
}

// ═══ 4. Frame builders (§7.2) ════════════════════════════════════════════════

export function makeCreatedFrame(notification: Notification, popup = false): NotificationPushFrame {
  return { type: 'notification_created', notification, popup }
}

export function makeChangedFrame(
  change: 'updated' | 'read' | 'resolved',
  notification: Notification,
): NotificationPushFrame {
  return { type: 'notification_changed', change, notification }
}

/** Removal counters default to "right after the removal" of one saved item
 * (§7.2: removal frames carry both counters as they stand after the removal). */
export function makeDeletedFrame(id: string, overrides: { revision?: number; live_seq?: number } = {}): NotificationPushFrame {
  return { type: 'notification_deleted', id, revision: overrides.revision ?? 2, live_seq: overrides.live_seq ?? 0 }
}

export function makeClearedFrame(
  clearedIds: string[],
  overrides: { revision?: number; live_seq?: number } = {},
): NotificationPushFrame {
  return { type: 'notification_cleared', cleared_ids: clearedIds, revision: overrides.revision ?? 2, live_seq: overrides.live_seq ?? 0 }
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

/** Thrown by the fake's methods on every non-2xx answer; `body` carries the
 * 409 conflict payloads of §7.3 / §9.2 (`preferences_changed` returns the
 * current preferences). */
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

/** In-memory §7.3 surface over a seeded dataset. Mutations marked "saved"
 * bump `revision` by one (§8.4.1: one revision per saved change); `live_seq`
 * is never touched — volatile arithmetic is server-internal and stays under
 * the test's explicit control. */
export class FakeNotificationsRestApi {
  private items = new Map<string, Notification>()
  private listRevision = 0
  private listLiveSeq = 0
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
    this.listLiveSeq = list.live_seq
    this.calls.length = 0
    for (const op of Object.keys(this.planned) as NotificationRestOp[]) delete this.planned[op]
    this.alwaysFail.clear()
  }

  seedPreferences(preferences: NotificationPreferences): void {
    this.preferences = preferences
  }

  /** One-shot failure for the op's NEXT call only. `body` is the 409 conflict
   * payload (e.g. current preferences). */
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
      live_seq: this.listLiveSeq,
    }
  }

  /** POST read-one (§7.3 `markNotificationRead`): 204; 404 for an unknown id.
   * A read state that cannot be written is a volatile change, not a failure —
   * inject one only to model the volatile path (§8.4.2). */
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

  /** POST read-all (§7.3 `markAllNotificationsRead`): 204. */
  async markAllNotificationsRead(): Promise<void> {
    this.record('markAllRead')
    const failure = this.takeFailure('markAllRead')
    if (failure) throw new FakeApiError(failure.status, failure.code, failure.body)
    for (const [id, item] of this.items) {
      if (!item.read) this.items.set(id, { ...item, read: true })
    }
    this.listRevision += 1
  }

  /** DELETE /notifications/{id}: 204; 404 only when the id is neither saved
   * nor volatile; no 409 — a waiting Needs-you entry may be deleted (D80). */
  async deleteNotification(id: string): Promise<void> {
    this.record('delete', { id })
    const failure = this.takeFailure('delete')
    if (failure) throw new FakeApiError(failure.status, failure.code, failure.body)
    if (!this.items.delete(id)) throw new FakeApiError(404)
    this.listRevision += 1
  }

  /** DELETE /notifications (`clearNotifications`): 204, everything removed,
   * waiting entries included (D80). */
  async clearNotifications(): Promise<void> {
    this.record('clear')
    const failure = this.takeFailure('clear')
    if (failure) throw new FakeApiError(failure.status, failure.code, failure.body)
    this.items.clear()
    this.listRevision += 1
  }

  /** GET /notification-preferences → 200 `NotificationPreferences`. */
  async getNotificationPreferences(): Promise<NotificationPreferences> {
    this.record('getPreferences')
    const failure = this.takeFailure('getPreferences')
    if (failure) throw new FakeApiError(failure.status, failure.code, failure.body)
    return this.preferences
  }

  /** PATCH /notification-preferences (§9.2 update protocol): 200 with the new
   * preferences; 409 `preferences_changed` (body = current) when
   * `base_revision` is stale; 409 `preferences_unreadable` when the file is
   * unreadable and `replace_unreadable` is not set. The other 400 codes of
   * §9.2 are server-side validation — a test models them with `failNext`. */
  async updateNotificationPreferences(update: NotificationPreferencesUpdate): Promise<NotificationPreferences> {
    this.record('updatePreferences', { base_revision: update.base_revision })
    const failure = this.takeFailure('updatePreferences')
    if (failure) throw new FakeApiError(failure.status, failure.code, failure.body)
    if (update.base_revision !== this.preferences.revision) {
      throw new FakeApiError(409, 'preferences_changed', this.preferences)
    }
    if (this.preferences.load_state === 'unreadable' && update.replace_unreadable !== true) {
      throw new FakeApiError(409, 'preferences_unreadable')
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
 * NONE of §8.4.3's ordering rule (known revisions, tombstones, snapshot
 * floors): that rule is feature code, written in RED and tested against the
 * real store. This sink exists only so the harness smoke test can prove that
 * a fed frame is received. */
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
