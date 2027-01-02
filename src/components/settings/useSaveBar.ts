// useSaveBar — the one save rule of Settings (Settings redesign #1519,
// FR-010 to FR-020, FR-026 to FR-028, FR-033/FR-034).
//
// A section declares its values as SaveBarFields (saved value, label, write
// target, restart and password marks, validation). Edits are drafts in page
// memory only; nothing is stored until Save changes. Save runs, in order:
// validation (focus moves to the first invalid field), the section's pre-save
// confirms, at most one password prompt for the password-marked values, then
// one write per target with only the changed fields. Each write ends in one
// of the four outcomes of saveOutcome.ts; an unknown result runs the
// saved-state check. A value whose outcome is saved (in use or not) stops
// being a draft; a refused or unknown one stays a draft.

import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useShellDrafts } from './useShellDrafts'
import { classifyWrite, displaySavedValue, savedStateCheck, sameValue, type WriteOutcome, type WriteResponse } from './saveOutcome'
import { useSettingsShell } from './SettingsShellContext'
import type { RestartOfferItem } from './restartOffer'
import { assertOneProtectedEndpointPerSection, planSectionSave, recordsFailedApplies } from './savePlanner'

export type SaveBarValue = string | number | boolean | null

export interface SaveBarField { // not-wire-format: screen-side description of one editable setting
  /** Dotted config key (also the key in the write body and in pending-restart). */
  key: string
  /**
   * The canonical config key GET /config/pending-restart names this value
   * by, when it differs from `key` (an endpoint member or a UI alias, such
   * as `gateway.bind_address` for `gateway.host`). The saved-state check
   * matches pending entries by this key (C-6, FR-020).
   */
  configKey?: string
  /** Visible label (names the setting in prompts, the bar and the restart window). */
  label: string
  /** The saved value as last read. */
  value: SaveBarValue
  kind?: 'select' | 'number' | 'text' | 'switch'
  options?: string[]
  description?: string
  /** Write target when one section writes to several endpoints (FR-015). */
  target?: string
  /** Needs restart badge (FR-037). */
  restart?: boolean
  /** Password badge (FR-025). */
  password?: boolean
  /** Returns the message to show, or null when the value is valid (FR-013). */
  validate?: (value: SaveBarValue) => string | null
  /** Whole-number range (FR-013, Dataset D-10): outside it, `rangeText` shows. */
  min?: number
  max?: number
  /** The range message, for example "Enter a whole number from 1,024 to 65,535." */
  rangeText?: string
  /** Disabled values are neither validated nor sent (FR-040). */
  disabled?: boolean
  /** Disabled while another value of the section (draft or saved) equals `equals` (FR-040). */
  disabledWhen?: { key: string; equals: SaveBarValue }
}

export interface SaveContext { // not-wire-format: per-write context handed to a section's writer
  target: string
  reauthToken?: string
}

export type SaveHandler = (body: Record<string, SaveBarValue>, ctx: SaveContext) => Promise<WriteResponse>

export type FieldMessage = // not-wire-format: screen-only per-field status line
  | { tone: 'error'; text: string }
  | { tone: 'warning'; text: string; keys?: string[] }

export interface UseSaveBarOptions { // not-wire-format: React hook options
  section: string
  fields: SaveBarField[]
  onSave: SaveHandler
  /** Reads the saved (running) value of one key for the saved-state check. */
  readBack?: (key: string) => Promise<unknown>
  /**
   * True while the read of this setting failed (FR-066): its draft stays and
   * is not sent. Asked before the first question and again right before the write.
   */
  blocked?: (key: string) => boolean
  /** The section has several reads: the bar then names the Retry above for a blocked change. */
  severalReads?: boolean
  /** Pre-save confirms (FR-016). Resolve false to stop the Save. */
  preSave?: (changed: SaveBarField[], drafts: Record<string, SaveBarValue>) => Promise<boolean>
  /** Called after a write ends saved (in use or not) for its keys. */
  onSaved?: (keys: string[]) => void
  onDiscard?: () => void
}

export const SAVED_SIGNAL_MS = 8000

/** A declared whole-number range: the field's range message when the value is outside it. */
function rangeMessage(f: SaveBarField, value: SaveBarValue): string | null {
  if (f.min === undefined && f.max === undefined) return null
  const text = String(value ?? '').trim()
  const n = /^-?\d+$/.test(text) ? Number(text) : NaN
  const ok = Number.isInteger(n) && (f.min === undefined || n >= f.min) && (f.max === undefined || n <= f.max)
  if (ok) return null
  const range = f.rangeText ?? `Enter a whole number${f.min !== undefined ? ` from ${f.min.toLocaleString('en-US')}` : ''}${f.max !== undefined ? ` to ${f.max.toLocaleString('en-US')}` : ''}.`
  // S-12 (D-1 row 1): an emptied field says so first, then the range.
  return text === '' ? `This cannot be empty. ${range}` : range
}

export const NOT_IN_USE_MESSAGE = 'Saved, but not in use yet. Restart the gateway to apply it.'

/** What to do about a changed part whose values could not be loaded (FR-066). */
export const LOAD_FIRST_TEXT = 'Press Retry above, then save.'

const NOT_LOADED_MESSAGE = 'Nothing was saved. The settings could not be loaded; press Retry first.'

/**
 * Said to a screen reader when Retry still cannot tell what was stored. The
 * bar may have changed while Retry was checking, so the advice is the one
 * that holds at the moment it is said.
 */
export function useStillUnconfirmed(loadFirst: boolean): () => string {
  const now = useRef(loadFirst)
  now.current = loadFirst
  return useCallback(() => `Still not confirmed.${now.current ? ` ${LOAD_FIRST_TEXT}` : ''}`, [])
}

export function plural(n: number, one: string, many: string): string {
  return `${n} ${n === 1 ? one : many}`
}

export function fieldDomId(section: string, key: string): string {
  return `settings-${section}-${key}`.replace(/[^a-zA-Z0-9_-]/g, '-')
}

export function formatTime(d: Date): string {
  return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`
}

type FieldsByKey = ReadonlyMap<string, SaveBarField>
type WriteResult = { keys: string[]; outcome: WriteOutcome } // not-wire-format: one write's classified outcome

/**
 * One write per target with only the changed fields (FR-015); each ends in
 * one C-6 outcome. A read may fail while a question or an earlier write is
 * open, so each field is asked for right before its request: a blocked one is
 * not sent and has no outcome (FR-066).
 */
async function writeByTarget(
  changed: SaveBarField[],
  sentDrafts: Record<string, SaveBarValue>,
  blocked: UseSaveBarOptions['blocked'],
  onSave: SaveHandler,
  token: string | undefined,
): Promise<WriteResult[]> {
  const targets = new Map<string, SaveBarField[]>()
  for (const f of changed) {
    const t = f.target ?? 'default'
    targets.set(t, [...(targets.get(t) ?? []), f])
  }
  const outcomes: WriteResult[] = []
  for (const [target, fields] of targets) {
    const group = fields.filter((f) => !blocked?.(f.key))
    if (!group.length) continue
    const body: Record<string, SaveBarValue> = {}
    // A number field's draft is the typed text; it is sent as a number.
    for (const f of group) body[f.key] = f.kind === 'number' ? Number(sentDrafts[f.key]) : sentDrafts[f.key]
    const usesToken = group.some((f) => f.password)
    const outcome = await classifyWrite(() => onSave(body, { target, reauthToken: usesToken ? token : undefined }))
    outcomes.push({ keys: group.map((f) => f.key), outcome })
  }
  return outcomes
}

/** Maps each write's outcome onto its keys: saved values, field lines, restart labels. */
function applyOutcomes(outcomes: WriteResult[], byKey: FieldsByKey, sentDrafts: Record<string, SaveBarValue>) {
  const nextKnown: Record<string, SaveBarValue> = {}
  const nextMessages: Record<string, FieldMessage> = {}
  const resolved: string[] = []
  let failed = 0
  const unknown: string[] = []
  const restartItems: RestartOfferItem[] = []
  for (const { keys, outcome } of outcomes) {
    for (const key of keys) {
      const field = byKey.get(key)
      switch (outcome.kind) {
        case 'saved':
          nextKnown[key] = sentDrafts[key]
          resolved.push(key)
          if (field?.restart) restartItems.push(restartItem(key, byKey))
          break
        case 'saved-not-in-use':
          nextKnown[key] = sentDrafts[key]
          resolved.push(key)
          nextMessages[key] = { tone: 'warning', text: NOT_IN_USE_MESSAGE, keys: outcome.keys.length ? outcome.keys : undefined }
          if (field?.restart || outcome.requiresRestart) restartItems.push(restartItem(key, byKey))
          break
        case 'not-saved':
          failed += 1
          nextMessages[key] = { tone: 'error', text: outcome.message }
          break
        case 'unknown':
          unknown.push(key)
          break
      }
    }
  }
  return { nextKnown, nextMessages, resolved, failed, unknown, restartItems }
}

/** A saved restart-gated value for the restart offer; T-02: the pending list names it by configKey, else by its key. */
function restartItem(key: string, byKey: FieldsByKey): RestartOfferItem {
  const field = byKey.get(key)
  return { label: field?.label ?? key, key: field ? field.configKey ?? field.key : undefined }
}

interface CheckScope { // not-wire-format: what the saved-state check needs from the hook
  section: string
  byKey: FieldsByKey
  before: Record<string, SaveBarValue>
  /** The keys whose write the gateway answered (FR-020: only then can a read prove "not saved"). */
  answered: ReadonlySet<string>
  readBack?: (key: string) => Promise<unknown>
}

/** The saved-state check (C-6) for keys whose write result is unknown. */
async function checkUnknownKeys(keys: string[], sentDrafts: Record<string, SaveBarValue>, scope: CheckScope) {
  const { section, byKey, before, answered, readBack } = scope
  try {
    const states = await savedStateCheck(
      keys.map((key) => {
        const f = byKey.get(key)
        return {
          key,
          pendingKey: f?.configKey,
          draft: sentDrafts[key],
          before: before[key],
          recorded: recordsFailedApplies(section, { key, value: sentDrafts[key], password: f?.password, target: f?.target }),
        }
      }),
      readBack,
    )
    const known: Record<string, SaveBarValue> = {}
    const msgs: Record<string, FieldMessage> = {}
    const resolved: string[] = []
    const unknown: string[] = []
    // SFH-04-R: a recovered saved-not-in-use value still gets the restart offer.
    const restartItems: RestartOfferItem[] = []
    let failed = 0
    for (const key of keys) {
      const st = states[key]
      if (st.kind === 'unknown' || (st.kind === 'not-saved' && !answered.has(key))) {
        unknown.push(key)
      } else if (st.kind === 'saved') {
        known[key] = sentDrafts[key]
        resolved.push(key)
        if (!st.inUse) {
          msgs[key] = { tone: 'warning', text: NOT_IN_USE_MESSAGE }
          restartItems.push(restartItem(key, byKey))
        }
      } else if (st.kind === 'not-saved') {
        failed += 1
        msgs[key] = { tone: 'error', text: 'This change was not saved. Save it again.' }
      } else {
        known[key] = st.savedValue as SaveBarValue
        msgs[key] = {
          tone: 'error',
          text: `This setting was changed somewhere else while you were saving. Saved value: ${displaySavedValue(st.savedValue)}.`,
        }
      }
    }
    return { ok: true as const, known, msgs, resolved, failed, unknown, restartItems }
  } catch {
    return { ok: false as const }
  }
}

/** The message of every enabled field whose value is wrong. */
function invalidMessages(fields: SaveBarField[], valueOf: (key: string) => SaveBarValue, isDisabled: (key: string) => boolean): Record<string, string> {
  const out: Record<string, string> = {}
  for (const f of fields) {
    if (isDisabled(f.key)) continue
    const msg = f.validate?.(valueOf(f.key)) ?? rangeMessage(f, valueOf(f.key))
    if (msg) out[f.key] = msg
  }
  return out
}

function focusField(section: string, key: string) {
  document.querySelector<HTMLElement>(`[data-settings-field="${fieldDomId(section, key)}"]`)?.focus()
}

/** Which Save or Retry runs now; null when none does. */
export type Busy = { current: object | null }

/**
 * Holds the lock while one Save or one Retry runs (FR-020). `mine` turns false
 * when the run was ended from outside (Discard before anything was sent); the
 * lock is then another run's, or free.
 */
export async function alone(busy: Busy, run: (mine: () => boolean) => Promise<void>): Promise<void> {
  const me = {}
  busy.current = me
  try {
    await run(() => busy.current === me)
  } finally {
    if (busy.current === me) busy.current = null
  }
}

/**
 * FR-030 / C-4: one Save has one consent token, so every password-marked value
 * of the section must reach the section's one protected endpoint. Returns the
 * reason when they do not.
 */
function consentConflict(section: string, changed: SaveBarField[], sentDrafts: Record<string, SaveBarValue>): string | null {
  try {
    const plan = planSectionSave(section, changed.map((f) => ({ key: f.key, value: sentDrafts[f.key], password: f.password, target: f.target })))
    assertOneProtectedEndpointPerSection({ [section]: plan.filter((w) => w.password).map((w) => w.endpoint) })
    return null
  } catch (err) {
    return err instanceof Error ? err.message : String(err)
  }
}

export function useSaveBar({ section, fields, onSave, readBack, blocked, severalReads = false, preSave, onSaved, onDiscard }: UseSaveBarOptions) {
  const shell = useSettingsShell()
  const [drafts, setDrafts] = useState<Record<string, SaveBarValue>>({})
  const [knownSaved, setKnownSaved] = useState<Record<string, SaveBarValue>>({})
  const [messages, setMessages] = useState<Record<string, FieldMessage>>({})
  const [failedCount, setFailedCount] = useState(0)
  const [unknownKeys, setUnknownKeys] = useState<string[]>([])
  const [saving, setSaving] = useState(false)
  // One Save or one Retry at a time, from the first question to the last read (FR-020).
  const busy: Busy = useRef<object | null>(null)
  const [savedAt, setSavedAt] = useState<string | null>(null)
  const beforeRef = useRef<Record<string, SaveBarValue>>({})
  // What the last Save sent for each key whose result is still unknown, so
  // Retry checks the sent value, not a newer draft.
  const unknownSentRef = useRef<Record<string, SaveBarValue>>({})
  // The keys of the last Save whose write the gateway answered with an
  // unknown result; Retry needs the same answer.
  const answeredRef = useRef<ReadonlySet<string>>(new Set())

  const byKey = useMemo(() => new Map(fields.map((f) => [f.key, f])), [fields])

  const savedValue = useCallback(
    (key: string): SaveBarValue => (key in knownSaved ? knownSaved[key] : (byKey.get(key)?.value ?? null)),
    [knownSaved, byKey],
  )
  const currentValue = useCallback(
    (key: string): SaveBarValue => (key in drafts ? drafts[key] : savedValue(key)),
    [drafts, savedValue],
  )

  const isDisabled = useCallback(
    (key: string): boolean => {
      const f = byKey.get(key)
      if (!f) return false
      if (f.disabled) return true
      return !!f.disabledWhen && sameValue(currentValue(f.disabledWhen.key), f.disabledWhen.equals)
    },
    [byKey, currentValue],
  )

  const changedKeys = useMemo(
    () => Object.keys(drafts).filter((k) => byKey.has(k) && !isDisabled(k) && !sameValue(drafts[k], savedValue(k))),
    [drafts, byKey, savedValue, isDisabled],
  )

  const invalid = useMemo(() => invalidMessages(fields, currentValue, isDisabled), [fields, currentValue, isDisabled])
  const invalidKeys = Object.keys(invalid)
  // A blocked change is not sent, so its own wrong value stops no other one.
  const stoppingKeys = invalidKeys.filter((k) => !blocked?.(k))

  const setDraft = useCallback(
    (key: string, value: SaveBarValue) => {
      setSavedAt(null)
      setDrafts((prev) => {
        const next = { ...prev }
        if (sameValue(value, savedValue(key))) delete next[key]
        else next[key] = value
        return next
      })
      setMessages((prev) => {
        if (!(key in prev) || prev[key].tone === 'warning') return prev
        const next = { ...prev }
        delete next[key]
        return next
      })
    },
    [savedValue],
  )

  const n = changedKeys.length
  // A stored value outside its range (hand-edited config) also shows the bar,
  // with Save unavailable until it is fixed (FR-046, Dataset D-1 row 10).
  const visible = n > 0 || savedAt !== null || unknownKeys.length > 0 || invalidKeys.length > 0

  // FR-014 leave guard: the shell's in-app prompt and the browser's own.
  useShellDrafts(n)

  // FR-018: the saved signal stays 8 seconds.
  useEffect(() => {
    if (!savedAt) return
    const t = setTimeout(() => setSavedAt(null), SAVED_SIGNAL_MS)
    return () => clearTimeout(t)
  }, [savedAt])

  const runCheck = useCallback(
    (keys: string[], sentDrafts: Record<string, SaveBarValue>) =>
      checkUnknownKeys(keys, sentDrafts, { section, byKey, before: beforeRef.current, answered: answeredRef.current, readBack }),
    [readBack, byKey, section],
  )

  const finish = useCallback(
    (
      known: Record<string, SaveBarValue>,
      msgs: Record<string, FieldMessage>,
      resolved: string[],
      failed: number,
      unknown: string[],
      restartItems: RestartOfferItem[],
      sentDrafts: Record<string, SaveBarValue>,
    ) => {
      setKnownSaved((prev) => ({ ...prev, ...known }))
      setMessages((prev) => {
        const next = { ...prev }
        for (const k of resolved) delete next[k]
        return { ...next, ...msgs }
      })
      // A key is cleared only when its draft is still what this Save sent: a
      // newer value typed while the Save was on its way stays a draft
      // (FR-010, FR-011).
      setDrafts((prev) => {
        const next = { ...prev }
        for (const k of resolved) if (k in next && sameValue(next[k], sentDrafts[k])) delete next[k]
        return next
      })
      setFailedCount(failed)
      // An earlier value that this Save did not send is still unconfirmed,
      // whatever a read says now: its write may still be running.
      const leftOut = Object.entries(unknownSentRef.current).filter(([k]) => !(k in sentDrafts))
      unknownSentRef.current = Object.fromEntries([...leftOut, ...unknown.map((k) => [k, sentDrafts[k]])])
      const unconfirmed = Object.keys(unknownSentRef.current)
      setUnknownKeys(unconfirmed)
      if (resolved.length) onSaved?.(resolved)
      shell.refreshPendingRestart()
      const saved = failed === 0 && !unconfirmed.length && !Object.values(msgs).some((m) => m.tone === 'error')
      if (saved) {
        setSavedAt(formatTime(new Date()))
        shell.announce('Changes saved.', { saved: true })
      }
      // The restart offer waits until no value of this Save is still unknown.
      // The shell decides from the pending list read after this Save (round
      // U, restartOfferLabels) and adds the restart sentence when it opens.
      if (restartItems.length && unknown.length === 0) {
        const notApplied = Object.values(msgs).some((m) => m.text === NOT_IN_USE_MESSAGE)
        shell.offerRestart(restartItems, { saved, notApplied })
      }
    },
    [onSaved, shell, byKey],
  )

  const sendableKeys = changedKeys.filter((k) => !blocked?.(k))
  const loadFirst = severalReads && sendableKeys.length < changedKeys.length
  const stillUnconfirmed = useStillUnconfirmed(loadFirst)

  const runSave = useCallback(async () => {
    const changed = sendableKeys.map((k) => byKey.get(k)!)
    const toSend = Object.fromEntries(changed.map((f) => [f.key, drafts[f.key]]))
    const before = Object.fromEntries(changed.map((f) => [f.key, savedValue(f.key)]))
    if (preSave && !(await preSave(changed, toSend))) return
    const text = consentConflict(section, changed, toSend)
    if (text !== null) {
      setMessages((prev) => {
        const next = { ...prev }
        for (const f of changed) if (f.password) next[f.key] = { tone: 'error', text }
        return next
      })
      shell.announce('Nothing was saved.')
      return
    }
    let token: string | undefined
    const protectedFields = changed.filter((f) => f.password)
    if (protectedFields.length && shell.requestPassword) {
      const got = await shell.requestPassword(protectedFields.map((f) => f.label))
      if (got === null) return // Cancel stores nothing and keeps every draft (FR-029).
      token = got
    }
    setSaving(true)
    setUnknownKeys((prev) => prev.filter((k) => !(k in toSend) || blocked?.(k)))
    try {
      const outcomes = await writeByTarget(changed, toSend, blocked, onSave, token)
      if (!outcomes.length) {
        shell.announce(NOT_LOADED_MESSAGE)
        return
      }
      // Only what was really sent counts from here on.
      const sentDrafts = Object.fromEntries(outcomes.flatMap(({ keys }) => keys.map((k) => [k, toSend[k]])))
      for (const k of Object.keys(sentDrafts)) beforeRef.current[k] = before[k]
      answeredRef.current = new Set([
        ...[...answeredRef.current].filter((k) => !(k in sentDrafts)),
        ...outcomes.flatMap(({ keys, outcome }) => (outcome.kind === 'unknown' && outcome.gatewayAnswered ? keys : [])),
      ])
      const a = applyOutcomes(outcomes, byKey, sentDrafts)
      const c = a.unknown.length ? await runCheck(a.unknown, sentDrafts) : null
      if (c?.ok) {
        finish({ ...a.nextKnown, ...c.known }, { ...a.nextMessages, ...c.msgs }, [...a.resolved, ...c.resolved], a.failed + c.failed, c.unknown, [...a.restartItems, ...c.restartItems], sentDrafts)
      } else {
        finish(a.nextKnown, a.nextMessages, a.resolved, a.failed, a.unknown, a.restartItems, sentDrafts)
      }
    } finally {
      setSaving(false)
    }
  }, [sendableKeys, byKey, drafts, savedValue, blocked, preSave, section, shell, onSave, runCheck, finish])

  const save = useCallback(async () => {
    if (busy.current) return
    // A Save that sends nothing ends here, before the lock: it must not hold
    // up the next one.
    if (stoppingKeys.length) {
      focusField(section, stoppingKeys[0])
      shell.announce(`Fix ${plural(stoppingKeys.length, 'value', 'values')} before saving.`)
      return
    }
    if (!sendableKeys.length) {
      if (changedKeys.length) shell.announce(NOT_LOADED_MESSAGE)
      return
    }
    await alone(busy, runSave)
  }, [runSave, stoppingKeys, sendableKeys, changedKeys, shell])

  const retry = useCallback(async () => {
    const keys = unknownKeys
    if (!keys.length || busy.current) return
    setSaving(true)
    await alone(busy, async () => {
      const sentDrafts = unknownSentRef.current
      const c = await runCheck(keys, sentDrafts)
      if (c.ok) finish(c.known, c.msgs, c.resolved, failedCount + c.failed, c.unknown, c.restartItems, sentDrafts)
      if (!c.ok || c.unknown.length === keys.length) shell.announce(stillUnconfirmed())
    }).finally(() => setSaving(false))
  }, [unknownKeys, runCheck, finish, failedCount, shell, stillUnconfirmed])

  const discard = useCallback(() => {
    setDrafts({})
    setSavedAt(null)
    setMessages((prev) => Object.fromEntries(Object.entries(prev).filter(([, m]) => m.tone === 'warning')))
    setFailedCount(0)
    unknownSentRef.current = {}
    setUnknownKeys([])
    onDiscard?.()
  }, [onDiscard])

  const restartCount = sendableKeys.filter((k) => byKey.get(k)?.restart).length
  const passwordCount = sendableKeys.filter((k) => byKey.get(k)?.password).length

  return {
    section,
    drafts,
    value: currentValue,
    savedValue,
    setDraft,
    message: (key: string): FieldMessage | undefined =>
      invalid[key] && byKey.has(key) ? { tone: 'error', text: invalid[key] } : messages[key],
    isDraft: (key: string) => changedKeys.includes(key),
    isDisabled,
    changedKeys,
    invalidKeys,
    save,
    discard,
    retry,
    bar: {
      visible,
      count: n,
      restartCount,
      passwordCount,
      /** A changed part cannot be saved until its values load again (FR-066). */
      loadFirst,
      invalidCount: stoppingKeys.length,
      failedCount,
      unknownCount: unknownKeys.length,
      saving,
      savedAt,
      onSave: save,
      onDiscard: discard,
      onRetry: retry,
    },
  }
}

export type SaveBarState = ReturnType<typeof useSaveBar>
export type SaveBarPanelProps = SaveBarState['bar']
