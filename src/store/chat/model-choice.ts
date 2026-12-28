// Per-session, per-browser model-choice memory (#1436).
//
// The latest model the user explicitly picked in a session's composer is kept
// here so returning to the session — by navigation or by a full reload —
// restores it. A session with NO explicit choice stores nothing and follows its
// agent's present model. An explicit choice of the default itself is stored
// like any other choice (the session keeps it until the user picks something
// else). An effort chosen without a model has a key of its own, so the entries
// of STORAGE_KEY keep the shape that an already open older page can read.
//
// Chief ruling 2026-10-24: this applies to EVERY chat — workspace chats and
// unfiled chats (no bound workspace) alike; the key is the session id alone.
//
// Same-browser only: this is a restore convenience keyed in localStorage, not
// a server-side preference. The wire already carries the model actually used
// per message (metadata.model_name); no contract change is involved here.
// not-wire-format: browser-local UI preference; never sent to the gateway.

import { useUiStore } from '@/store/ui'
import { logDiagnostic } from '@/lib/telemetry'

const STORAGE_KEY = 'omnipus.sessionModelChoice.v1'
const EFFORT_ONLY_KEY = 'omnipus.sessionEffortChoice.v1'

/** An explicit user pick: the (provider, model) pair the row was chosen under.
 *  provider null = recorded from a pick with no provider context (rare — the
 *  chat picker is catalogue-constrained and always emits a pair).
 *  model null = only an effort was chosen; the chat follows its agent's model. */
export interface SessionModelChoice { // not-wire-format: browser-local UI preference; never sent to the gateway
  model: string | null
  provider: string | null
  /**
   * Effort levels FR-055: the chat's effort for this pair, kept with the
   * model choice (same lifetime). Absent or '' = Not set.
   */
  effort?: string
  /** The effort was set by `/effort` in this conversation (S-41). */
  effortByCommand?: boolean
}

/** The person's choice in one chat; null when neither a model nor an effort was chosen. */
export function chosenInChat(
  model: string | null,
  provider: string | null | undefined,
  effort: string,
  effortByCommand: boolean,
): SessionModelChoice | null {
  if (!model && !effort) return null
  return {
    model: model || null,
    provider: (model && provider) || null,
    // Not set stores nothing extra: a choice without effort keeps its pre-effort shape.
    ...(effort ? { effort, ...(effortByCommand ? { effortByCommand: true } : {}) } : {}),
  }
}

/** The person's last choice in the open chat, with the key of the chat it was made in. */
export interface OpenChatChoice { // not-wire-format: in-memory UI state; never sent to the gateway
  chatKey: string | null
  choice: SessionModelChoice | null
}

/** The choice a new chat keeps: the last one made in that same chat, else the
 *  one its message was sent with. A choice made in another chat never counts. */
export function choiceOfNewChat(
  newChatKey: string | null | undefined,
  last: OpenChatChoice | null,
  sentWith: SessionModelChoice | null | undefined,
): SessionModelChoice | null {
  return newChatKey && last?.chatKey === newChatKey ? last.choice : sentWith ?? null
}

type StoredPick = SessionModelChoice & { model: string }
type StoredEffort = Required<Pick<SessionModelChoice, 'effort'>> & Pick<SessionModelChoice, 'effortByCommand'>

export interface ModelChoiceStorageFailure { // not-wire-format: browser persistence outcome only
  operation: 'read' | 'write'
  reason: 'unavailable' | 'invalid'
  errorName: string
}

/** Shared by picker actions and background first-message receipts. */
export function warnModelChoiceStorageFailure(failure: ModelChoiceStorageFailure | null | undefined): void {
  if (!failure) return
  console.warn('[chat] model choice storage failed', failure)
  logDiagnostic('sessionModelChoiceStorageFailed', { ...failure })
  const ui = useUiStore.getState()
  const message = failure.operation === 'write'
    ? 'Could not save your model choice. It is kept in this page, but may be lost on reload. Check browser storage space and permissions.'
    : failure.reason === 'invalid'
      ? 'Saved model choices could not be read because browser storage is invalid. Choices made in this page are kept until reload. Select a model to save it again.'
      : 'Could not read saved model choices. Choices made in this page are kept until reload. Check browser storage permissions.'
  if (!ui.toasts.some((toast) => toast.testId === 'model-choice-storage-warning')) {
    ui.addToast({ message, variant: 'warning', testId: 'model-choice-storage-warning', duration: 0 })
  }
}

// Saved choices are cached for failed reads; unsaved choices also outrank stale
// storage during ordinary navigation. Healthy reads still see other tabs' writes.
interface ChoiceStore<T> { // not-wire-format: one browser storage key with its page cache
  key: string
  isEntry: (value: unknown) => value is T
  page: Map<string, T | null>
  unsaved: Set<string>
}
const picks: ChoiceStore<StoredPick> = { key: STORAGE_KEY, isEntry: isChoice, page: new Map(), unsaved: new Set() }
const efforts: ChoiceStore<StoredEffort> = { key: EFFORT_ONLY_KEY, isEntry: isEffortOnly, page: new Map(), unsaved: new Set() }

interface ChoiceRead<T> { // not-wire-format: outcome of reading one browser storage key
  choices: Record<string, T>
  /** Chats whose own entry is damaged; every other entry stays usable. */
  damaged: ReadonlySet<string>
  /** The whole key could not be read, so nothing is known about its entries. */
  unreadable: boolean
  failure?: ModelChoiceStorageFailure
}

function storageFailure(operation: 'read' | 'write', reason: ModelChoiceStorageFailure['reason'], error: unknown): ModelChoiceStorageFailure {
  return { operation, reason, errorName: error instanceof Error ? error.name : 'UnknownError' }
}

function isChoice(value: unknown): value is StoredPick {
  if (!value || typeof value !== 'object') return false
  const choice = value as Partial<SessionModelChoice>
  return typeof choice.model === 'string' && choice.model.trim() !== ''
    && (choice.provider === null || (typeof choice.provider === 'string' && choice.provider.trim() !== ''))
    && (choice.effort === undefined || isEffort(choice))
    && (choice.effortByCommand === undefined || typeof choice.effortByCommand === 'boolean')
}

function isEffort(choice: Partial<SessionModelChoice>): boolean {
  return typeof choice.effort === 'string' && choice.effort.length <= 32
}

function isEffortOnly(value: unknown): value is StoredEffort {
  if (!value || typeof value !== 'object') return false
  const choice = value as Partial<StoredEffort>
  return isEffort(choice) && choice.effort !== ''
    && (choice.effortByCommand === undefined || typeof choice.effortByCommand === 'boolean')
}

function readAll<T>(store: ChoiceStore<T>): ChoiceRead<T> {
  let raw: string | null
  try {
    raw = localStorage.getItem(store.key)
  } catch (error) {
    return { choices: {}, damaged: new Set(), unreadable: true, failure: storageFailure('read', 'unavailable', error) }
  }
  if (raw === null) return { choices: {}, damaged: new Set(), unreadable: false }
  try {
    const parsed: unknown = JSON.parse(raw)
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) throw new TypeError('Invalid saved model choices')
    const entries = Object.entries(parsed)
    const damaged = new Set(entries.filter(([, value]) => !store.isEntry(value)).map(([id]) => id))
    return {
      choices: Object.fromEntries(entries.filter(([id]) => !damaged.has(id))) as Record<string, T>,
      damaged,
      unreadable: false,
      ...(damaged.size > 0 ? { failure: storageFailure('read', 'invalid', new TypeError('Invalid saved model choice')) } : {}),
    }
  } catch (error) {
    return { choices: {}, damaged: new Set(), unreadable: true, failure: storageFailure('read', 'invalid', error) }
  }
}

/** Whether this page's own copy of a chat's entry counts instead of the stored one. */
function pageCopyCounts<T>(store: ChoiceStore<T>, loaded: ChoiceRead<T>, sessionId: string): boolean {
  return loaded.unreadable || loaded.damaged.has(sessionId) || store.unsaved.has(sessionId)
}

function readEntry<T>(store: ChoiceStore<T>, sessionId: string): { choice: T | null; failure?: ModelChoiceStorageFailure } {
  const loaded = readAll(store)
  const choice = pageCopyCounts(store, loaded, sessionId)
    ? store.page.get(sessionId) ?? null
    : Object.hasOwn(loaded.choices, sessionId) ? loaded.choices[sessionId] : null
  store.page.set(sessionId, choice)
  return { choice, failure: loaded.failure }
}

/** A missing choice and an unreadable preference are different outcomes.
 *  The current page's cache preserves choices if persistence fails.
 *  A picked model always wins over an effort chosen without one. */
export function readSessionModelChoice(sessionId: string | null | undefined): {
  choice: SessionModelChoice | null
  failure?: ModelChoiceStorageFailure
} {
  if (!sessionId || sessionId === '__pending') return { choice: null }
  const pick = readEntry(picks, sessionId)
  if (pick.choice) return pick
  const effort = readEntry(efforts, sessionId)
  return {
    choice: effort.choice && { model: null, provider: null, ...effort.choice },
    failure: pick.failure ?? effort.failure,
  }
}

/** Saves a chat's choice under the key it belongs to. A picked model or a
 *  cleared choice also ends the chat's effort-only entry.
 *  A new chat's choice is saved by its correlated first-message receipt. */
export function writeSessionModelChoice(
  sessionId: string | null | undefined,
  choice: SessionModelChoice | null,
): ModelChoiceStorageFailure | null {
  if (!sessionId || sessionId === '__pending') return null
  if (choice && !choice.model && choice.effort) {
    const { effort, effortByCommand } = choice
    return writeEntry(efforts, sessionId, { effort, ...(effortByCommand ? { effortByCommand } : {}) })
  }
  const saved = writeEntry(picks, sessionId, choice?.model ? { ...choice, model: choice.model } : null)
  const ended = endEffortWithPick(sessionId)
  return saved ?? ended
}

/** A picked or cleared model also ends the chat's effort-only entry. Effort
 *  entries that cannot be read at all are left as they are: writing them now
 *  would discard the efforts of every other chat. */
function endEffortWithPick(sessionId: string): ModelChoiceStorageFailure | null {
  const { unreadable, failure } = readAll(efforts)
  if (!unreadable) return endEffortOnlyChoice(sessionId)
  efforts.page.set(sessionId, null)
  efforts.unsaved.add(sessionId)
  return failure ?? null
}

/** Ends a chat's effort-only entry and never touches a picked model, which
 *  another tab may have saved. Writes only when there is something to end or repair. */
export function endEffortOnlyChoice(sessionId: string | null | undefined): ModelChoiceStorageFailure | null {
  if (!sessionId || sessionId === '__pending') return null
  const { choice, failure } = readEntry(efforts, sessionId)
  return choice || failure ? writeEntry(efforts, sessionId, null) : null
}

/** Cache before saving so a failed write cannot discard the choice on A→B→A. */
function writeEntry<T>(store: ChoiceStore<T>, sessionId: string, choice: T | null): ModelChoiceStorageFailure | null {
  store.page.set(sessionId, choice)
  store.unsaved.add(sessionId)
  const loaded = readAll(store)
  const all = { ...loaded.choices }
  for (const [id, cached] of store.page) {
    if (!pageCopyCounts(store, loaded, id)) continue
    if (cached) all[id] = cached
    else delete all[id]
  }
  try {
    localStorage.setItem(store.key, JSON.stringify(all))
    store.unsaved.clear()
    return loaded.failure ?? null
  } catch (error) {
    return storageFailure('write', 'unavailable', error)
  }
}
