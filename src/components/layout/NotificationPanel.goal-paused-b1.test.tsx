// SCRATCH DRAFT ONLY. Intended new primary:
// src/components/layout/NotificationPanel.goal-paused-b1.test.tsx.
// No generated future enum constant or handwritten wire interface; exercise runtime validation.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { NotificationCreatedFrame as NotificationFrameSchema } from '@/lib/api/generated/ws-schemas'
import { parseFrameSafe } from '@/lib/ws'
import { useChatStore } from '@/store/chat'
import { useNotificationsStore } from '@/store/notifications'
import { useUiStore } from '@/store/ui'
import { ApiError } from '@/lib/api-error'
import { NotificationPanel } from './NotificationPanel'

const mocks = vi.hoisted(() => ({ navigate: vi.fn(), markRead: vi.fn().mockResolvedValue(undefined), markAll: vi.fn().mockResolvedValue(undefined), fetchSessionDetail: vi.fn<(id: string) => Promise<object>>(() => Promise.resolve({})) }))
vi.mock('@tanstack/react-router', async (original) => {
  const actual = await original<typeof import('@tanstack/react-router')>()
  return { ...actual, useNavigate: () => mocks.navigate }
})
// §7.6 line 708: the chat target is loaded through the normal authenticated
// call BEFORE the move — the earlier whole-module factory lacked
// fetchSessionDetail, so the click died inside the check. Everything else in
// the module stays real.
vi.mock('@/lib/api', async (original) => {
  const actual = await original<typeof import('@/lib/api')>()
  return {
    ...actual,
    markNotificationRead: (id: string) => mocks.markRead(id),
    markAllNotificationsRead: () => mocks.markAll(),
    fetchSessionDetail: (id: string) => mocks.fetchSessionDetail(id),
  }
})

// WP-0 (notifications spec §7.2) mechanical retype: the flat `notification`
// frame became `notification_created` carrying the full Notification; the
// session click-through moved into `target` (§7.1). `fields` keeps the flat
// values the assertions below read.
function fields(kind: string) {
  return { id: 'b1-runtime-frame', kind,
    title: 'B1 paused fixture chat', body: 'blocked', severity: 'warning', read: false,
    created_at_ms: 42, session_id: 'b1-session', agent_id: 'b1-agent' }
}
function input(kind: string) {
  const f = fields(kind)
  return { type: 'notification_created', popup: false, notification: {
    id: f.id, type: f.kind, category: 'needs_you', title: f.title, body: f.body,
    severity: f.severity, read: f.read, created_at_ms: f.created_at_ms,
    revision: 1,
    target: { screen: 'chat', session_id: f.session_id }, agent_id: f.agent_id } }
}

describe('B1 generated closed enum to actual notification panel', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    useNotificationsStore.setState({ byId: {}, order: [], unreadCount: 0 })
    useUiStore.setState({ notificationPanelOpen: true })
  })
  it('positively validates an existing known notification before trusting the new-type test', () => {
    const raw = input('knowledge_drift')
    expect(NotificationFrameSchema.safeParse(raw).success).toBe(true)
    const parsed = parseFrameSafe(raw)
    expect(parsed).not.toBeNull()
    if (parsed === null || parsed.type !== 'notification_created') throw new Error('SETUP: actual validator did not accept known notification')
    useChatStore.getState().handleFrame(parsed)
    expect(useNotificationsStore.getState().order).toEqual(['b1-runtime-frame'])
  })
  it('accepts goal_paused at runtime then renders and links through the existing generic panel', async () => {
    const raw = fields('goal_paused')
    // Expected success comes from the B1 contract requirement, not today's generated enum.
    const validated = NotificationFrameSchema.safeParse(input('goal_paused'))
    expect(validated.success).toBe(true)
    const parsed = parseFrameSafe(input('goal_paused'))
    expect(parsed).not.toBeNull()
    if (parsed === null || parsed.type !== 'notification_created') throw new Error('B1 goal_paused rejected by actual generated runtime validator')
    useChatStore.getState().handleFrame(parsed)
    const state = useNotificationsStore.getState()
    expect(state.order).toEqual(['b1-runtime-frame'])
    expect(state.unreadCount).toBe(1)
    expect(state.byId['b1-runtime-frame']).toEqual({ id: raw.id, type: 'goal_paused', title: raw.title,
      body: raw.body, severity: 'warning', read: false, createdAtMs: 42,
      sessionId: raw.session_id, agentId: raw.agent_id, scheduleId: undefined })
    render(<NotificationPanel />)
    expect(screen.getByText(raw.title)).toBeInTheDocument()
    fireEvent.click(screen.getByText(raw.title))
    expect(mocks.markRead).toHaveBeenCalledWith(raw.id)
    // §7.6 line 708: the chat target is checked (authenticated load) before
    // the move, so the navigation lands after the check resolves.
    await waitFor(() => {
      expect(mocks.navigate).toHaveBeenCalledWith({ to: '/sessions/$sessionId', params: { sessionId: raw.session_id } })
    })
    expect(useNotificationsStore.getState().byId[raw.id].read).toBe(true)
  })

  it('a goal_paused chat target that is gone (404) says the §7.6 text and stays (§7.6 line 694)', async () => {
    mocks.fetchSessionDetail.mockRejectedValueOnce(new ApiError(404))
    const parsed = parseFrameSafe(input('goal_paused'))
    expect(parsed).not.toBeNull()
    if (parsed === null || parsed.type !== 'notification_created') throw new Error('B1 goal_paused rejected by actual generated runtime validator')
    useChatStore.getState().handleFrame(parsed)
    render(<NotificationPanel />)
    fireEvent.click(screen.getByText('B1 paused fixture chat'))

    // The gone-text is asserted in the ui store's toasts — the exact source
    // the real toast host renders. (The DOM-level pin of the same text lives
    // in NotificationPanel.test.tsx and popupHost.test.tsx, where the host is
    // mounted.) This file avoids the low-level ui import the design-system
    // locks require a ledger record for.
    await waitFor(() => {
      expect(
        useUiStore.getState().toasts.some((t) => t.message === 'This chat no longer exists.'),
        'BLOCKED: §7.6 target-gone not implemented — the centre says "This chat no longer exists." on a 404',
      ).toBe(true)
    })
    expect(mocks.navigate, '§7.6 line 694: stays on the current screen — nothing navigates').not.toHaveBeenCalled()
    expect(
      useNotificationsStore.getState().byId['b1-runtime-frame'],
      '§8.6 Target gone: the entry stays (not deleted)',
    ).toBeDefined()
  })
  it('rejects an unrelated unknown enum so success is not an always-accepting validator', () => {
    expect(NotificationFrameSchema.safeParse(input('b1-unknown-kind')).success).toBe(false)
    expect(parseFrameSafe(input('b1-unknown-kind'))).toBeNull()
  })
})
