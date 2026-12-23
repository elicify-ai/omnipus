// permissionSaveQueue.loadOrder.test.ts — FE-C1 red tests for
// PermissionSaveQueue.load() read ordering (#1963).
//
// CA ruling, 23 Dec 2026 18:19Z: each load() numbers its read. A read's
// result is taken only if its number is HIGHER than the number of the last
// result taken, and no save was answered since the read started (the
// existing `writes` guard stays). A late OLDER read may neither overwrite
// the newer result, nor set or clear the newer read's error, nor end
// `loading` while a newer read still runs. "Only the very last counts" is
// NOT the rule: if the newest read fails, a successful older read may still
// apply its map.
//
// Tests 1-5 are RED on purpose at this head: today's load() takes whichever
// read answers last, so each of them fails on exactly the missing ordering
// (never on a mock error). The three controls in the second describe block
// are green today and must stay green after the fix; each control has a
// planted-mistake probe in .scratch-fec1/ showing it can go red.
//
// Only the transport module `@/lib/api/permissions` is mocked, with one
// deferred promise per call so a test decides the answer order of
// overlapping reads. The queue class runs for real and is asserted through
// its public state (`stored`, `loadError`, `loading`) and its subscriber
// notifications. No product file is changed by these tests.

import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { PermissionSettings, ToolPolicy } from '@/lib/api/generated/openapi-types'
import { PermissionSaveQueue } from './permissionSaveQueue'

// One deferred promise per transport call. `reads` and `saves` are indexed
// by call order, which is the START order of the reads — the thing under
// test — while the test decides in which order they ANSWER.
const transport = vi.hoisted(() => {
  type Answer = { resolve: (value: unknown) => void; reject: (reason: unknown) => void }
  const reads: Answer[] = []
  const saves: Answer[] = []
  return {
    reads,
    saves,
    nextRead: (): Promise<unknown> =>
      new Promise((resolve, reject) => {
        reads.push({ resolve, reject })
      }),
    nextSave: (): Promise<unknown> =>
      new Promise((resolve, reject) => {
        saves.push({ resolve, reject })
      }),
  }
})

vi.mock('@/lib/api/permissions', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api/permissions')>()
  return {
    ...actual,
    fetchPermissionSettings: (): Promise<PermissionSettings> =>
      transport.nextRead() as Promise<PermissionSettings>,
    // Mocked at the same transport boundary only so the writes-guard control
    // can have a save answered while a read is still out; the save path is
    // not otherwise exercised by these tests.
    patchPermissionSettings: (): Promise<PermissionSettings> =>
      transport.nextSave() as Promise<PermissionSettings>,
  }
})

/** A whole stored state whose skill_policies carry the given marker values. */
function storedState(skillPolicies: Record<string, ToolPolicy>): PermissionSettings {
  return {
    policies: { bash: 'ask' },
    skill_policies: skillPolicies,
    visibility: { bash: 'full' },
    skill_visibility: {},
    skill_trust: 'ask',
  }
}

/** Let every microtask of a settled transport promise run to ground. */
async function flushRead() {
  for (let round = 0; round < 20; round++) await Promise.resolve()
}

/** Let the queue's own setTimeout(0) (the save send) fire, then drain. */
async function flushSaveSend() {
  await new Promise((resolve) => setTimeout(resolve, 0))
  await flushRead()
}

function pendingAnswer(kind: 'reads' | 'saves', index: number, label: string) {
  const list = kind === 'reads' ? transport.reads : transport.saves
  const call = list[index]
  if (!call) throw new Error(`${label} #${index + 1} has not started`)
  return call
}

/** Answer read #index+1 (1 = oldest start) with `value` and settle the queue. */
async function deliverRead(index: number, value: PermissionSettings) {
  pendingAnswer('reads', index, 'read').resolve(value)
  await flushRead()
}

/** Fail read #index+1 with `reason` and settle the queue. */
async function failRead(index: number, reason: unknown) {
  pendingAnswer('reads', index, 'read').reject(reason)
  await flushRead()
}

describe('PermissionSaveQueue.load() read ordering (#1963 FE-C1)', () => {
  let queue: PermissionSaveQueue

  beforeEach(() => {
    transport.reads.length = 0
    transport.saves.length = 0
    queue = new PermissionSaveQueue()
  })

  describe('a result is taken by read order (CA ruling 23 Dec 2026, 18:19Z) — RED today', () => {
    it('1. keeps the newer read result when an older read answers later', async () => {
      const newerMap = storedState({ 'skill-new': 'ask' })
      const olderMap = storedState({ 'skill-old': 'allow' })
      let notified = false
      queue.subscribe(() => {
        notified = true
      })

      void queue.load() // read A (older)
      void queue.load() // read B (newer)
      expect(transport.reads.length).toBe(2)

      await deliverRead(1, newerMap) // B (newer) answers first
      expect(queue.stored).toEqual(newerMap)
      expect(queue.stored?.skill_policies['skill-new']).toBe('ask')

      await deliverRead(0, olderMap) // A (older) answers late
      expect(notified, 'the subscriber was notified during the reads').toBe(true)
      expect(
        queue.stored?.skill_policies['skill-new'],
        'the new skill at ask must survive the late older read',
      ).toBe('ask')
      expect(queue.stored).toEqual(newerMap)
      expect(queue.loadError).toBeUndefined()
      expect(queue.loading).toBe(false)
    })

    it('2. stores the last-started read map when three install reads answer in reverse order', async () => {
      const firstRead = storedState({ 'skill-first': 'allow' })
      const secondRead = storedState({ 'skill-second': 'ask' })
      const thirdRead = storedState({ 'skill-third': 'deny' })

      void queue.load() // R1 (oldest)
      void queue.load() // R2
      void queue.load() // R3 (newest)
      expect(transport.reads.length).toBe(3)

      await deliverRead(2, thirdRead)
      await deliverRead(1, secondRead)
      await deliverRead(0, firstRead)

      expect(queue.stored, 'the stored map must be R3 (newest start), not the last answer').toEqual(thirdRead)
      expect(queue.stored?.skill_policies['skill-third']).toBe('deny')
      expect(queue.loadError).toBeUndefined()
      expect(queue.loading).toBe(false)
    })

    it('3. applies an older success after a newer failure but keeps the newer error', async () => {
      const olderMap = storedState({ 'skill-older': 'allow' })
      const newerError = new Error('newer read failed')

      void queue.load() // read A (older)
      void queue.load() // read B (newer)

      await failRead(1, newerError) // B (newer) rejects first
      expect(queue.loadError).toBe(newerError)

      await deliverRead(0, olderMap) // A (older) succeeds late
      expect(queue.stored, 'an older success may still apply its map').toEqual(olderMap)
      expect(
        queue.loadError,
        'the late older success must not clear the newer read error',
      ).toBe(newerError)
      expect(queue.loading).toBe(false)
    })

    it('4. does not report an older read error after a newer read succeeded', async () => {
      const newerMap = storedState({ 'skill-newer': 'ask' })
      const olderError = new Error('older read failed')

      void queue.load() // read A (older)
      void queue.load() // read B (newer)

      await deliverRead(1, newerMap) // B (newer) succeeds first
      expect(queue.stored).toEqual(newerMap)
      expect(queue.loadError).toBeUndefined()

      await failRead(0, olderError) // A (older) fails late
      expect(queue.stored, 'the newer map must stay').toEqual(newerMap)
      expect(queue.loadError, 'a late older error must not set the page error').toBeUndefined()
      expect(queue.loading).toBe(false)
    })

    it('5. keeps loading true until the newest still-running read has ended', async () => {
      const olderMap = storedState({ 'skill-older': 'allow' })
      const newerMap = storedState({ 'skill-newer': 'ask' })
      let notified = false
      queue.subscribe(() => {
        notified = true
      })

      void queue.load() // read A (older)
      void queue.load() // read B (newer)
      expect(queue.loading).toBe(true)

      await deliverRead(0, olderMap) // older answers first
      expect(queue.loading, 'loading must stay true while the newer read still runs').toBe(true)
      expect(notified, 'the subscriber was notified during the reads').toBe(true)

      await deliverRead(1, newerMap) // newest answers
      expect(queue.loading).toBe(false)
      expect(queue.stored).toEqual(newerMap)
    })
  })

  describe('controls: green today and after the fix', () => {
    it('6a. control: a single read applies its map', async () => {
      const map = storedState({ 'skill-only': 'ask' })
      let notified = false
      queue.subscribe(() => {
        notified = true
      })

      void queue.load()
      expect(transport.reads.length).toBe(1)
      await deliverRead(0, map)

      expect(queue.stored).toEqual(map)
      expect(queue.stored?.skill_policies['skill-only']).toBe('ask')
      expect(queue.loadError).toBeUndefined()
      expect(queue.loading).toBe(false)
      expect(notified, 'the subscriber was notified during the read').toBe(true)
    })

    it('6b. control: a read overtaken by an answered save is not applied, a later read is', async () => {
      const readBeforeSave = storedState({ 'skill-stale': 'allow' })
      const savedMap = storedState({ 'skill-saved': 'deny' })
      savedMap.policies.bash = 'deny'
      const readAfterSave = storedState({ 'skill-fresh': 'ask' })

      void queue.load() // starts before the save is answered
      queue.change([{ section: 'policies', name: 'bash', value: 'deny' }])
      await flushSaveSend() // the PATCH goes out while the read is still out
      pendingAnswer('saves', 0, 'save').resolve(savedMap) // the save is answered first
      await flushRead()
      expect(queue.stored).toEqual(savedMap)

      await deliverRead(0, readBeforeSave) // the overtaken read answers late
      expect(queue.stored, 'the writes guard keeps the save result').toEqual(savedMap)

      void queue.load() // a later read applies
      await deliverRead(1, readAfterSave)
      expect(queue.stored).toEqual(readAfterSave)
      expect(queue.stored?.skill_policies['skill-fresh']).toBe('ask')
    })

    it('6c. control: sequential reads apply in start order', async () => {
      const first = storedState({ 'skill-first': 'allow' })
      const second = storedState({ 'skill-second': 'ask' })

      void queue.load()
      await deliverRead(0, first)
      expect(queue.stored).toEqual(first)

      void queue.load()
      await deliverRead(1, second)
      expect(queue.stored).toEqual(second)
      expect(queue.stored?.skill_policies['skill-second']).toBe('ask')
      expect(queue.loadError).toBeUndefined()
      expect(queue.loading).toBe(false)
    })

    it('7. control: an older read that fails while a newer read runs changes nothing', async () => {
      const earlierMap = storedState({ 'skill-earlier': 'allow' })
      const newerMap = storedState({ 'skill-newer': 'ask' })
      const olderError = new Error('older read failed')

      void queue.load() // the earlier read stores what the page shows now
      await deliverRead(0, earlierMap)
      expect(queue.stored).toEqual(earlierMap)

      void queue.load() // read A (older)
      void queue.load() // read B (newer)
      expect(transport.reads.length).toBe(3)

      await failRead(1, olderError) // A (older) fails while B (newer) is still out
      expect(queue.stored, 'the shown permissions stay as they were before the failed read').toEqual(earlierMap)
      expect(queue.loadError, 'the older read error is not shown while the newer read still runs').toBeUndefined()
      expect(queue.loading, 'loading must stay true while the newer read still runs').toBe(true)

      await deliverRead(2, newerMap) // B (newer) answers
      expect(queue.stored, 'the newer map is stored').toEqual(newerMap)
      expect(queue.stored?.skill_policies['skill-newer']).toBe('ask')
      expect(queue.loadError).toBeUndefined()
      expect(queue.loading).toBe(false)
    })
  })
})
