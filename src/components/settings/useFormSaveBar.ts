// useFormSaveBar — the Save bar for a section whose drafts live in whole
// forms rather than flat key/value rows (Settings redesign #1519, FR-010 to
// FR-020): Limits (Context and tool results with its Model overrides list,
// plus Agents and goals) and Third-party agents.
//
// A section passes one "part" per endpoint it writes. Each part keeps its own
// form state and says how many values changed, how many are invalid, and how
// to write and discard them. This hook supplies the shared behaviour:
//   - one Save bar for the whole section (FR-019) with the page's leave
//     prompt and gold-button rule (FR-014, FR-017);
//   - pre-save confirms before the password prompt (FR-016);
//   - one password prompt per Save (FR-026), the token handed only to the
//     part that holds the password-marked values (FR-027);
//   - the protected part writes first; a refusal that asks for a new confirm
//     (the lowering 409) stops every other write of that Save (FR-031);
//   - the four outcomes of FR-020 per part, with the saved-state check after
//     an unknown result;
//   - "Saved at HH:MM" for 8 seconds and the restart offer (FR-018, FR-033).

import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { classifyWrite, type PartCheck, type WriteOutcome, type WriteResponse } from './saveOutcome'
import { useSettingsShell } from './SettingsShellContext'
import type { RestartOfferItem } from './restartOffer'
import { useShellDrafts } from './useShellDrafts'
import {
  alone,
  formatTime,
  NOT_IN_USE_MESSAGE,
  plural,
  SAVED_SIGNAL_MS,
  useStillUnconfirmed,
  type Busy,
  type FieldMessage,
  type SaveBarPanelProps,
} from './useSaveBar'
import { assertOneProtectedEndpointPerSection } from './savePlanner'

function isRecordLike(v: unknown): v is Record<string, unknown> {
  return typeof v === 'object' && v !== null
}

/**
 * A part that names restart-gated changes also names their config keys
 * (T-02, round U): the shell offers a restart only for the saved settings the
 * server's pending-restart list still names after the Save, so a value saved
 * back to the one the gateway runs offers none. A part with no
 * restart-gated values declares neither.
 */
export type FormSavePartRestart = // not-wire-format: restart declaration of one Save part
  | { restartLabels?: undefined; restartKeys?: undefined }
  | {
      /** Visible labels of the changed values that need a gateway restart. */
      restartLabels: string[]
      /**
       * The label and config key (as GET /config/pending-restart names it)
       * of each restart-gated change of the last write.
       */
      restartKeys: () => { label: string; key: string }[]
    }

export type FormSavePart = FormSavePartFields & FormSavePartRestart

interface FormSavePartFields { // not-wire-format: one endpoint's share of a section Save
  /** Stable name of the part (its endpoint). */
  id: string
  /** Number of changed values in the part. */
  count: number
  /**
   * True while the part's read failed (FR-066). Its drafts stay (they still
   * count for the leave guard), but Save leaves the part out. Asked again
   * right before the part's write, so a read that fails during the password
   * prompt still blocks it.
   */
  blocked?: () => boolean
  /** Number of changed or shown values that fail the screen's own checks. */
  invalidCount: number
  /**
   * True when this part's write reply says whether a restart is still
   * needed (`requires_restart`): a saved reply with `requires_restart: false`
   * then offers no restart (S-15 F8: the value went back to the running one).
   */
  restartFromReply?: boolean
  /** Visible labels of the changed values whose write needs the password (FR-026). */
  passwordLabels?: string[]
  /** Pre-save confirm (FR-016). Resolve false to stop the whole Save. */
  preSave?: () => Promise<boolean>
  /** Sends this part's one write. */
  write: (ctx: { reauthToken?: string }) => Promise<WriteResponse>
  /**
   * True when a refused write needs a new confirm (FR-031): no other write
   * of this Save is sent.
   */
  stopsSave?: (outcome: WriteOutcome) => boolean
  /**
   * Saved-state check after an unknown result (C-6, FR-020 outcome 4): the
   * part classifies its sent values with GET /config/pending-restart plus its
   * section read (`checkFormPart`). On "changed somewhere else" the part
   * itself takes the read values as its saved values and keeps its drafts.
   * A failed read throws (the result stays unknown).
   */
  check?: () => Promise<PartCheck>
  /**
   * Runs after this part's write reached an outcome. On a refusal it may
   * report how many of the part's changes it took back out of the drafts
   * (FR-015a: a refused new sandbox path returns to its add input); those
   * are no longer unsaved changes and are not counted as failed. `shown`
   * says the part already shows the refusal itself (U10-F5), so the Save
   * adds no second copy of it.
   */
  onOutcome?: (outcome: WriteOutcome) => { recovered: number; shown?: boolean } | void
  /** Moves focus to the part's first invalid value. */
  focusInvalid?: () => void
  /** Puts every value of the part back to its saved value. */
  discard: () => void
}

interface PartResult { // not-wire-format: screen state of one part after a Save
  failed: number
  unknown: number
  /** For an unknown result: whether the gateway answered the write (Retry needs it). */
  gatewayAnswered?: boolean
  message: FieldMessage | null
}

const EMPTY: PartResult = { failed: 0, unknown: 0, message: null }

/** A part's outcome after a Save: a write outcome, or a value changed elsewhere. */
type PartOutcome = WriteOutcome | { kind: 'changed-elsewhere'; text: string }

/** A part with drafts whose read has not failed: Save writes it. */
function writable(p: FormSavePart): boolean {
  return p.count > 0 && !p.blocked?.()
}

/** The wrong values that stop a Save: a blocked part is not sent, so its own do not (FR-066). */
function invalidIn(p: FormSavePart): number {
  return p.blocked?.() ? 0 : p.invalidCount
}

const NOT_LOADED_MESSAGE = 'Nothing was saved. The changed settings could not be loaded; load them again first.'

/**
 * `unsaved` is what this hook reports to the page as its unsaved changes. Left
 * out, that is every change of `parts`. SectionSaveScope sets it, because there
 * each component reports its own part.
 */
export function useFormSaveBar(parts: FormSavePart[], unsaved?: number) {
  const shell = useSettingsShell()
  const [saving, setSaving] = useState(false)
  // One Save or one Retry at a time, from the first question to the last
  // read: a part keeps only what its last write sent, so a late answer must
  // never meet a newer write (FR-020).
  const busy: Busy = useRef<object | null>(null)
  const [savedAt, setSavedAt] = useState<string | null>(null)
  const [results, setResults] = useState<Record<string, PartResult>>({})

  const count = parts.reduce((n, p) => n + p.count, 0)
  const invalidCount = parts.reduce((n, p) => n + invalidIn(p), 0)
  const restartLabels = useMemo(() => parts.flatMap((p) => (writable(p) ? p.restartLabels ?? [] : [])), [parts])
  const passwordLabels = useMemo(() => parts.flatMap((p) => (writable(p) ? p.passwordLabels ?? [] : [])), [parts])
  const failedCount = Object.values(results).reduce((n, r) => n + r.failed, 0)
  const unknownCount = Object.values(results).reduce((n, r) => n + r.unknown, 0)
  const loadFirst = parts.some((p) => p.count > 0 && !writable(p))
  const stillUnconfirmed = useStillUnconfirmed(loadFirst)

  useShellDrafts(unsaved ?? count)

  // A new edit ends the saved signal.
  useEffect(() => {
    if (count > 0) setSavedAt(null)
  }, [count])
  useEffect(() => {
    if (!savedAt) return
    const t = setTimeout(() => setSavedAt(null), SAVED_SIGNAL_MS)
    return () => clearTimeout(t)
  }, [savedAt])

  const resultOf = (outcome: PartOutcome, n: number): PartResult => {
    switch (outcome.kind) {
      case 'changed-elsewhere':
        // The draft stays an unsaved change; the field names the saved value.
        return { failed: 0, unknown: 0, message: { tone: 'error', text: outcome.text } }
      case 'saved':
        return EMPTY
      case 'saved-not-in-use':
        return { failed: 0, unknown: 0, message: { tone: 'warning', text: NOT_IN_USE_MESSAGE, keys: outcome.keys.length ? outcome.keys : undefined } }
      case 'not-saved':
        return { failed: n, unknown: 0, message: { tone: 'error', text: outcome.message } }
      case 'unknown':
        return { failed: 0, unknown: n, gatewayAnswered: outcome.gatewayAnswered, message: null }
    }
  }

  const checkUnknown = useCallback(async (part: FormSavePart, gatewayAnswered: boolean): Promise<PartOutcome | null> => {
    if (!part.check) return null
    try {
      const state = await part.check()
      switch (state.kind) {
        case 'saved':
          return state.inUse
            ? { kind: 'saved', body: undefined }
            : { kind: 'saved-not-in-use', keys: [], body: undefined, requiresRestart: true }
        case 'not-saved':
          // FR-020: without the gateway's answer the write may still be running.
          if (!gatewayAnswered) return null
          return { kind: 'not-saved', message: 'These changes were not saved. Save them again.', status: 0, body: undefined }
        case 'changed-elsewhere':
          return { kind: 'changed-elsewhere', text: state.text }
        case 'unknown':
          return null
      }
    } catch {
      return null
    }
  }, [])

  const finish = useCallback(
    (outcomes: { part: FormSavePart; outcome: PartOutcome; n: number }[]) => {
      const next: Record<string, PartResult> = {}
      let restart = false
      let notInUse = false
      // Only the parts this Save stored and that still name a restart.
      const items: RestartOfferItem[] = []
      for (const { part, outcome, n } of outcomes) {
        const effect = outcome.kind !== 'changed-elsewhere' ? part.onOutcome?.(outcome) : undefined
        const result = resultOf(outcome, Math.max(0, n - (effect?.recovered ?? 0)))
        next[part.id] = effect?.shown && outcome.kind === 'not-saved' ? { ...result, message: null } : result
        if (outcome.kind === 'saved' || outcome.kind === 'saved-not-in-use') {
          const replySaysNoRestart = part.restartFromReply === true && outcome.kind === 'saved' &&
            isRecordLike(outcome.body) && outcome.body.requires_restart === false
          if (part.restartLabels?.length && !replySaysNoRestart) {
            restart = true
            const keyed = part.restartKeys?.() ?? []
            items.push(...(keyed.length ? keyed : part.restartLabels.map((label) => ({ label }))))
          }
          if (outcome.kind === 'saved-not-in-use') {
            notInUse = true
            if (outcome.requiresRestart) restart = true
          }
        }
      }
      setResults((prev) => ({ ...prev, ...next }))
      shell.refreshPendingRestart()
      // A part this Save did not send can still be unconfirmed from before.
      const unconfirmed = Object.entries(results).some(([id, r]) => r.unknown > 0 && !(id in next))
      const allSaved = outcomes.length > 0 && !unconfirmed &&
        outcomes.every(({ outcome }) => outcome.kind === 'saved' || outcome.kind === 'saved-not-in-use')
      if (allSaved) {
        setSavedAt(formatTime(new Date()))
        shell.announce('Changes saved.' + (!restart && notInUse ? ` ${NOT_IN_USE_MESSAGE}` : ''), { saved: true })
      }
      // The shell decides from the pending list read after this Save (round
      // U) and adds the restart sentence to the announcement when it opens.
      if (restart) {
        shell.offerRestart(items, { saved: allSaved, notApplied: notInUse })
      }
    },
    [shell, results],
  )

  const runSave = useCallback(async (changed: FormSavePart[], mine: () => boolean) => {
    // FR-016: every pre-save confirm runs before the password prompt. Discard
    // may have ended this Save while one of them was still loading.
    for (const p of changed) if (p.preSave && (!(await p.preSave()) || !mine())) return
    // FR-030 / C-4: one Save has one consent token, so the password-marked
    // values may come from one part (one protected endpoint) only.
    try {
      assertOneProtectedEndpointPerSection({ form: changed.filter((p) => p.passwordLabels?.length).map((p) => p.id) })
    } catch (err) {
      shell.announce(`Nothing was saved. ${err instanceof Error ? err.message : String(err)}`)
      return
    }
    let reauthToken: string | undefined
    if (passwordLabels.length && shell.requestPassword) {
      const got = await shell.requestPassword(passwordLabels)
      if (got === null) return // Cancel stores nothing and keeps every draft (FR-029).
      reauthToken = got
    }
    // The protected part writes first so a refusal that needs a new confirm
    // stops the rest (FR-031).
    const ordered = [...changed].sort((a, b) => Number(!!b.passwordLabels?.length) - Number(!!a.passwordLabels?.length))
    setSaving(true)
    try {
      const outcomes: { part: FormSavePart; outcome: PartOutcome; n: number }[] = []
      for (const part of ordered) {
        if (part.blocked?.()) continue
        const usesToken = !!part.passwordLabels?.length
        const written = await classifyWrite(() => part.write({ reauthToken: usesToken ? reauthToken : undefined }))
        const outcome: PartOutcome = written.kind === 'unknown' ? ((await checkUnknown(part, written.gatewayAnswered)) ?? written) : written
        outcomes.push({ part, outcome, n: part.count })
        if (outcome.kind !== 'changed-elsewhere' && part.stopsSave?.(outcome)) break
      }
      // Every read failed while a question was open: nothing was sent.
      if (outcomes.length) finish(outcomes)
      else shell.announce(NOT_LOADED_MESSAGE)
    } finally {
      setSaving(false)
    }
  }, [passwordLabels, shell, checkUnknown, finish])

  const save = useCallback(async () => {
    if (busy.current) return
    // A Save that sends nothing ends here, before the lock: it must not hold
    // up the next one.
    if (invalidCount > 0) {
      parts.find((p) => invalidIn(p) > 0)?.focusInvalid?.()
      shell.announce(`Fix ${plural(invalidCount, 'value', 'values')} before saving.`)
      return
    }
    // FR-066: a part whose read failed is left out; its drafts stay.
    const changed = parts.filter(writable)
    if (!changed.length) {
      if (parts.some((p) => p.count > 0)) shell.announce(NOT_LOADED_MESSAGE)
      return
    }
    await alone(busy, (mine) => runSave(changed, mine))
  }, [runSave, invalidCount, parts, shell])

  const retry = useCallback(async () => {
    const pending = parts.filter((p) => (results[p.id]?.unknown ?? 0) > 0)
    if (!pending.length || busy.current) return
    setSaving(true)
    await alone(busy, async () => {
      const outcomes: { part: FormSavePart; outcome: PartOutcome; n: number }[] = []
      for (const part of pending) {
        const outcome = await checkUnknown(part, results[part.id].gatewayAnswered === true)
        if (outcome) outcomes.push({ part, outcome, n: results[part.id].unknown })
      }
      if (outcomes.length) finish(outcomes)
      else shell.announce(stillUnconfirmed())
    }).finally(() => setSaving(false))
  }, [parts, results, checkUnknown, finish, shell, stillUnconfirmed])

  const discard = useCallback(() => {
    // Nothing is sent yet: a Save that still prepares its question ends here.
    if (!saving) busy.current = null
    for (const p of parts) p.discard()
    setSavedAt(null)
    setResults((prev) => {
      const next: Record<string, PartResult> = {}
      for (const [id, r] of Object.entries(prev)) if (r.message?.tone === 'warning') next[id] = { ...EMPTY, message: r.message }
      return next
    })
  }, [parts, saving])

  const bar: SaveBarPanelProps = {
    visible: count > 0 || savedAt !== null || unknownCount > 0,
    count,
    restartCount: restartLabels.length,
    passwordCount: passwordLabels.length,
    loadFirst,
    invalidCount,
    failedCount,
    unknownCount,
    saving,
    savedAt,
    onSave: save,
    onDiscard: discard,
    onRetry: retry,
  }

  return {
    bar,
    /** The latest outcome line of one part (an error or "Saved, but not in use yet"). */
    message: (id: string): FieldMessage | null => results[id]?.message ?? null,
    save,
  }
}
