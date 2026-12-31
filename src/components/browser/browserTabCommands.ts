import type { BrowserInputControlAckFrame, BrowserTabActionFrame, BrowserTabsFrame } from '@/lib/api/generated/asyncapi-types'

type TabAction = BrowserTabActionFrame['action']
type Control = Pick<BrowserInputControlAckFrame, 'input_epoch' | 'control_epoch'>

/** Tracks the latest tab intent; an older command's answer cannot settle it. */
export class BrowserTabCommands {
  private latestTabs: BrowserTabsFrame | null = null
  private pending: {
    action: TabAction
    tabId?: string
    control: Control
    before: BrowserTabsFrame | null
    accepted: boolean
  } | null = null

  get busy(): boolean { return this.pending !== null }

  clearPending(): void { this.pending = null }

  reset(): void {
    this.clearPending()
    this.latestTabs = null
  }

  sent(action: TabAction, tabId: string | undefined, { input_epoch, control_epoch }: Pick<BrowserTabActionFrame, keyof Control>): void {
    if (input_epoch === undefined || control_epoch === undefined) return
    this.pending = { action, tabId, control: { input_epoch, control_epoch }, before: this.latestTabs, accepted: false }
  }

  acknowledge({ input_epoch, control_epoch, ok }: BrowserInputControlAckFrame): void {
    const p = this.pending
    if (!p || p.control.input_epoch !== input_epoch || p.control.control_epoch !== control_epoch) return
    if (!ok || this.listMatches()) this.pending = null
    else p.accepted = true
  }

  updateTabs(frame: BrowserTabsFrame): void {
    this.latestTabs = frame
    // The first list after a yes is authoritative even if another viewer changed it again.
    if (this.pending?.accepted) this.pending = null
  }

  awaitingPicture(shownTab: string | null): boolean {
    const p = this.pending
    if (!p) return false
    const before = p.before?.tabs[p.before.active_index]?.id
    if (p.action === 'switch') return p.tabId !== before && p.tabId !== shownTab
    if (p.action === 'close') return p.tabId === before && (!shownTab || shownTab === before)
    return !shownTab || !!p.before?.tabs.some(tab => tab.id === shownTab)
  }

  private listMatches(): boolean {
    const p = this.pending
    const list = this.latestTabs
    if (!p || !list || list === p.before) return false
    const active = list.tabs[list.active_index]?.id
    if (p.action === 'switch') return active === p.tabId
    if (p.action === 'close') return !list.tabs.some(tab => tab.id === p.tabId)
    return !!active && !p.before?.tabs.some(tab => tab.id === active)
  }
}
