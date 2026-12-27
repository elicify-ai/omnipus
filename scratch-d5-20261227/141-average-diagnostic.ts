// Scratch only. Return every original DOM value unchanged. The virtualizer
// snapshot is diagnostic output only; no assertion uses it as an oracle.
import { useChatStore } from '@/store/chat'
import { VirtualizedMessageList } from '@/components/chat/ChatMessageList'

interface VirtualizerReadView {
  measurementsCache: Array<{ key: string | number; size: number }>
  itemSizeCache: Map<string | number, number>
  scrollElement: Element
  options: { count: number }
}
interface HookView { memoizedState: unknown; next?: HookView }
interface FiberView { type?: unknown; memoizedState?: HookView; return?: FiberView; alternate?: FiberView }

function findList(region: Element): FiberView | undefined {
  const prop = Object.keys(region).find(key => key.startsWith('__reactFiber$'))
  if (!prop) return undefined
  for (let fiber: FiberView | undefined = (region as unknown as Record<string, FiberView>)[prop]; fiber; fiber = fiber.return) {
    if (fiber.type === VirtualizedMessageList) return fiber
  }
  return undefined
}

function readAppliedAverage(fiber: FiberView | undefined): number | undefined {
  if (!fiber) return undefined
  const matches = new Set<{ current: number }>()
  function isAverageRef(value: unknown): value is { current: number } {
    return typeof value === 'object' && value !== null && 'current' in value && typeof value.current === 'number' && Number.isFinite(value.current)
  }
  for (const branch of [fiber, fiber.alternate]) {
    for (let hook = branch?.memoizedState; hook; hook = hook.next) {
      const readElements = hook.next?.memoizedState as { current?: unknown } | undefined
      const estimatedWith = hook.next?.next?.memoizedState
      const awaitsAverage = hook.next?.next?.next?.memoizedState as { current?: unknown } | undefined
      // Match the exact order measuredHeights / readElements / estimatedWith /
      // awaitsAverage in the actual F list, and reject ambiguous matches.
      if (hook.memoizedState instanceof Map && readElements?.current instanceof Set
        && [...readElements.current].every(node => node instanceof HTMLElement && node.hasAttribute('data-index'))
        && isAverageRef(estimatedWith) && typeof awaitsAverage?.current === 'boolean') matches.add(estimatedWith)
    }
  }
  return matches.size === 1 ? [...matches][0].current : undefined
}

// Read the actual instance attached to this DOM element. Do not call even
// its getters: their memoisation might change the measurement we observe.
function findInstance(region: Element): VirtualizerReadView | undefined {
  const prop = Object.keys(region).find(key => key.startsWith('__reactFiber$'))
  if (!prop) return undefined
  const attached = (region as unknown as Record<string, FiberView>)[prop]
  for (let fiber: FiberView | undefined = attached; fiber; fiber = fiber.return) {
    for (const branch of [fiber, fiber.alternate]) {
      for (let hook = branch?.memoizedState; hook; hook = hook.next) {
        const candidate = hook.memoizedState as Partial<VirtualizerReadView> | undefined
        if (candidate?.scrollElement === region && candidate.itemSizeCache instanceof Map && candidate.measurementsCache) return candidate as VirtualizerReadView
      }
    }
  }
  return undefined
}

let phase = 'startup'
let logicalRowsFor: (position: string) => number
let sequence = 0
const byPosition = new Map<string, Record<string, unknown>[]>()
const snapshots = new Map<string, { phase: string; size: number; key: string | number; mode: string }[]>()
const nodeIds = new WeakMap<Node, number>()
let nextNode = 0
const selector = '[data-index][data-history-position]'

function record(row: HTMLElement, event: string, meta: Record<string, unknown> = {}) {
  const position = row.dataset.historyPosition
  if (!position || !row.matches(selector)) return
  let node = nodeIds.get(row)
  if (node === undefined) { node = ++nextNode; nodeIds.set(row, node) }
  let events = byPosition.get(position)
  if (!events) { events = []; byPosition.set(position, events) }
  events.push({ seq: ++sequence, ms: Math.round(performance.now() * 100) / 100, phase, node, event, connected: row.isConnected, ...meta })
}

function rowsWithin(node: Node) {
  if (!(node instanceof HTMLElement)) return []
  return [...(node.matches(selector) ? [node] : []), ...node.querySelectorAll<HTMLElement>(selector)]
}

function origin() {
  return new Error().stack?.split('\n').slice(3, 10).map(line => line.trim().replaceAll(process.cwd() + '/', '')) ?? []
}

export function installTrace(logicalRows: (position: string) => number) {
  logicalRowsFor = logicalRows
  byPosition.clear()
  snapshots.clear()
  phase = 'startup'
  sequence = 0
  nextNode = 0
  const descriptor = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'offsetHeight')!
  const rect = HTMLElement.prototype.getBoundingClientRect
  const computed = window.getComputedStyle
  const append = Node.prototype.appendChild
  const insert = Node.prototype.insertBefore
  const remove = Node.prototype.removeChild
  Object.defineProperty(HTMLElement.prototype, 'offsetHeight', {
    ...descriptor,
    get(this: HTMLElement) {
      const height = descriptor.get!.call(this)
      if (this.matches(selector)) record(this, 'offsetHeight', { height, origin: origin() })
      return height
    },
  })
  HTMLElement.prototype.getBoundingClientRect = function () {
    const result = rect.call(this)
    if (this.matches(selector)) record(this, 'getBoundingClientRect', { height: result.height, origin: origin() })
    return result
  }
  window.getComputedStyle = function (element, pseudo) {
    const result = computed.call(this, element, pseudo)
    if (element instanceof HTMLElement && element.matches(selector)) {
      const height = Number.parseFloat(result.height)
      const usedHeight = result.boxSizing === 'border-box' ? height : height + [result.paddingTop, result.paddingBottom, result.borderTopWidth, result.borderBottomWidth].reduce((sum, value) => sum + (Number.parseFloat(value) || 0), 0)
      record(element, 'getComputedStyle', { height: Number.isFinite(usedHeight) ? usedHeight : null, origin: origin() })
    }
    return result
  }
  Node.prototype.appendChild = function <T extends Node>(child: T): T {
    const result = append.call(this, child) as T
    if (child.isConnected) for (const row of rowsWithin(child)) record(row, 'drawn')
    return result
  }
  Node.prototype.insertBefore = function <T extends Node>(child: T, before: Node | null): T {
    const result = insert.call(this, child, before) as T
    if (child.isConnected) for (const row of rowsWithin(child)) record(row, 'drawn')
    return result
  }
  Node.prototype.removeChild = function <T extends Node>(child: T): T {
    const rows = child.isConnected ? rowsWithin(child) : []
    const result = remove.call(this, child) as T
    for (const row of rows) record(row, 'removed')
    return result
  }
  return () => {
    Node.prototype.removeChild = remove
    Node.prototype.insertBefore = insert
    Node.prototype.appendChild = append
    window.getComputedStyle = computed
    HTMLElement.prototype.getBoundingClientRect = rect
    Object.defineProperty(HTMLElement.prototype, 'offsetHeight', descriptor)
  }
}

export function markTrace(label: string) {
  phase = label
  const region = document.querySelector<HTMLElement>('[data-testid="virtualized-message-list"]')
  if (region) traceSizes(region, `${label}: before`)
}

export function traceReadingPlace(region: HTMLElement) {
  const viewport = region.getBoundingClientRect()
  for (const row of region.querySelectorAll<HTMLElement>(selector)) {
    const rowRect = row.getBoundingClientRect()
    if (row.isConnected && rowRect.height > 0 && rowRect.bottom > viewport.top && rowRect.top < viewport.bottom) {
      return { position: row.dataset.historyPosition!, top: rowRect.top - viewport.top }
    }
  }
  return null
}

export function traceRest(region: HTMLElement, label: string, before: ReturnType<typeof traceReadingPlace>) {
  const after = traceReadingPlace(region)
  const same = before && [...region.querySelectorAll<HTMLElement>(selector)].find(row => row.dataset.historyPosition === before.position)
  const sameTop = same ? same.getBoundingClientRect().top - region.getBoundingClientRect().top : null
  const delta = before && sameTop !== null ? sameTop - before.top : null
  console.info('D5_SCROLL_REST', JSON.stringify({ label, before, after, sameTop, delta, moved: delta === null ? null : Math.abs(delta) > 2 }))
}

export function traceSizes(region: HTMLElement, label: string) {
  const instance = findInstance(region)
  const { readerPositions, viewMode } = useChatStore.getState().history
  const heldPerLogicalRow = new Map<number, number>()
  let unreadWithoutSize = 0
  let neverRead = 0
  for (const [index, position] of readerPositions.entries()) {
    const item = instance?.measurementsCache[index]
    const readConnected = byPosition.get(position)?.some(event => event.connected && typeof event.height === 'number') ?? false
    if (!readConnected) {
      neverRead++
      if (!item) unreadWithoutSize++
      else {
        const ratio = item.size / logicalRowsFor(position)
        heldPerLogicalRow.set(ratio, (heldPerLogicalRow.get(ratio) ?? 0) + 1)
      }
    }
    if (!item) continue
    let changes = snapshots.get(position)
    if (!changes) { changes = []; snapshots.set(position, changes) }
    if (changes.at(-1)?.size !== item.size) changes.push({ phase: label, size: item.size, key: item.key, mode: viewMode })
  }
  const appliedAverageRef = readAppliedAverage(findList(region))
  const refMatchesRatios = appliedAverageRef === undefined || heldPerLogicalRow.size === 0 || unreadWithoutSize > 0
    ? null : [...heldPerLogicalRow.keys()].every(ratio => ratio === appliedAverageRef)
  console.info('D5_AVERAGE', JSON.stringify({ label, viewMode, appliedAverageRef: appliedAverageRef ?? 'UNKNOWN: no unique matching F hook sequence', refMatchesRatios, neverRead, unreadWithoutSize, heldPerLogicalRow: [...heldPerLogicalRow] }))
}

export function traceMissing(positions: readonly string[], witness: ReadonlyMap<string, number>, logicalRows: (position: string) => number) {
  const region = document.querySelector<HTMLElement>('[data-testid="virtualized-message-list"]')!
  const instance = findInstance(region)
  traceSizes(region, phase)
  const usedSizes = positions.map((_, index) => instance?.measurementsCache[index]?.size)
  const spacer = Number.parseFloat(region.querySelector<HTMLElement>('[data-history-content]')!.style.height)
  console.info('D5_TOTAL', JSON.stringify({ phase, spacer, usedSum: usedSizes.every(size => size !== undefined) ? (usedSizes as number[]).reduce((sum, size) => sum + size, 0) : null, witnessTotal: positions.reduce((sum, p) => sum + (witness.get(p) ?? logicalRows(p) * 80), 0), usedCacheCount: instance?.measurementsCache.length, optionCount: instance?.options.count, mode: useChatStore.getState().history.viewMode }))
  for (const [index, position] of positions.entries()) {
    if (witness.has(position)) continue
    const item = instance?.measurementsCache[index]
    const key = item?.key
    const events = byPosition.get(position) ?? []
    const reads = events.filter(event => event.connected && typeof event.height === 'number')
    console.info('D5_MISSING', JSON.stringify({ phase, index, position, key, held: logicalRows(position) * 80, used: item?.size, itemCache: key === undefined ? undefined : instance?.itemSizeCache.get(key), connectedReads: reads.length, events, observedSizeChanges: snapshots.get(position) ?? [] }))
  }
}
