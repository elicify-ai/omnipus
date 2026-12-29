// Oracle: notifications spec §11.1 LK-1, LK-3, LK-4 and the §11.2 row for a
// group member (#1604, 25 Dec 2026; landing-2 spec U37): each member line is
// drawn by SystemLine. Working: a muted clock sign, "<name> is working...".
// Waiting for the person outside this group: warning-coloured needs-you
// line, secondary text, "<name> is waiting for you in its main chat." with
// "Open <name>'s main chat" (no link when that chat is not known); with the
// card in this group the line stays "<name> is working...". Failed and
// interrupted: error sign, secondary text; only interrupted offers
// "Ask again", which only fills the message box. Refused, unavailable, held
// and cancelled: muted sign and text. Recorded, answered and unknown draw
// nothing. The lines announce nothing themselves; the list keeps its one
// polite live region.
import { afterEach, describe, expect, it, vi } from 'vitest'
import { cleanup, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { RoomDeliveryState } from '@/lib/api/generated/asyncapi-types'
import type { Workspace } from '@/lib/api'
import { ROOM_ASK_AGAIN_EVENT, type RoomAskAgainDetail } from './roomModel'
import { RoomWorkingLines } from './RoomWorkingLines'

const mockNavigate = vi.fn()

vi.mock('@tanstack/react-router', () => ({
  useNavigate: () => mockNavigate,
}))

const ROOM = 'room-wl-sl'
const NAMES: Record<string, string> = { ray: 'Ray', jim: 'Jim', mia: 'Mia' }
const agentName = (id: string) => NAMES[id] ?? id
const WORKSPACE = { member_configs: { ray: { main_session_id: 'ray-main' } } } as unknown as Workspace

function state(agentId: string, s: RoomDeliveryState['state'], extra: Partial<RoomDeliveryState> = {}): RoomDeliveryState {
  return { agent_id: agentId, request_id: `req-${agentId}`, state: s, ...extra }
}

function renderLines(memberStates: Record<string, RoomDeliveryState>, groupCards: ReadonlySet<string> = new Set(), workspace: Workspace | undefined = WORKSPACE) {
  render(<RoomWorkingLines roomId={ROOM} memberStates={memberStates} agentName={agentName} workspace={workspace} groupCards={groupCards} />)
}

function sign(line: HTMLElement) {
  return line.querySelector('[data-phosphor-icon]')
}

afterEach(() => {
  cleanup()
  mockNavigate.mockReset()
})

describe('group member lines are system lines (§11.2)', () => {
  it('working: info line in progress with a muted clock sign, muted text, no action', () => {
    renderLines({ jim: state('jim', 'working') })
    const line = screen.getByTestId('room-working-line-jim')
    expect(line).toHaveAttribute('data-line-type', 'info')
    expect(line).toHaveAttribute('data-in-progress', 'true')
    expect(line).toHaveAttribute('data-delivery-state', 'working')
    expect(line).toHaveAttribute('data-line-id', `room-member:${ROOM}:jim`)
    expect(sign(line)).toHaveAttribute('data-phosphor-icon', 'Clock')
    expect(sign(line)).toHaveClass('text-[var(--color-muted)]')
    expect(line).toHaveClass('text-[var(--color-muted)]')
    expect(within(line).getByText('Jim is working...', { exact: true })).toBeInTheDocument()
    expect(within(line).queryByRole('button')).toBeNull()
  })

  it('waiting outside this group with a known main chat: needs-you line, secondary text, link opens that chat', async () => {
    renderLines({ ray: state('ray', 'waiting_on_user') })
    const line = screen.getByTestId('room-working-line-ray')
    expect(line).toHaveAttribute('data-line-type', 'needs_you')
    expect(line).not.toHaveAttribute('data-in-progress')
    expect(sign(line)).toHaveClass('text-[var(--color-warning)]')
    expect(line).toHaveClass('text-[var(--color-secondary)]')
    expect(within(line).getByText('Ray is waiting for you in its main chat.', { exact: true })).toBeInTheDocument()
    const link = within(line).getByRole('link', { name: "Open Ray's main chat" })
    expect(link).toHaveAttribute('href', '#/sessions/ray-main')
    await userEvent.click(link)
    expect(mockNavigate).toHaveBeenCalledWith({ to: '/sessions/$sessionId', params: { sessionId: 'ray-main' } })
  })

  it('waiting outside this group without a known main chat: same sentence, no link', () => {
    renderLines({ mia: state('mia', 'waiting_on_user') })
    const line = screen.getByTestId('room-working-line-mia')
    expect(line).toHaveAttribute('data-line-type', 'needs_you')
    expect(within(line).getByText('Mia is waiting for you in its main chat.', { exact: true })).toBeInTheDocument()
    expect(within(line).queryByRole('button')).toBeNull()
  })

  it('CONTROL: waiting with the card in this group stays "is working..." with the muted clock', () => {
    renderLines({ ray: state('ray', 'waiting_on_user') }, new Set(['req-ray']))
    const line = screen.getByTestId('room-working-line-ray')
    expect(line).toHaveAttribute('data-line-type', 'info')
    expect(line).toHaveAttribute('data-in-progress', 'true')
    expect(sign(line)).toHaveAttribute('data-phosphor-icon', 'Clock')
    expect(within(line).getByText('Ray is working...', { exact: true })).toBeInTheDocument()
    expect(within(line).queryByRole('button')).toBeNull()
  })

  it('failed: error sign, secondary text, no action', () => {
    renderLines({ jim: state('jim', 'failed') })
    const line = screen.getByTestId('room-working-line-jim')
    expect(line).toHaveAttribute('data-line-type', 'error')
    expect(sign(line)).toHaveClass('text-[var(--color-error)]')
    expect(line).toHaveClass('text-[var(--color-secondary)]')
    expect(within(line).getByText('Jim — failed', { exact: true })).toBeInTheDocument()
    expect(within(line).queryByRole('button'), 'no Ask again on a failed member').toBeNull()
  })

  it('interrupted: error sign, secondary text, Ask again only fills the message box for this member', async () => {
    const heard: RoomAskAgainDetail[] = []
    const listener = (e: Event) => heard.push((e as CustomEvent<RoomAskAgainDetail>).detail)
    window.addEventListener(ROOM_ASK_AGAIN_EVENT, listener)
    try {
      renderLines({ jim: state('jim', 'interrupted') })
      const line = screen.getByTestId('room-working-line-jim')
      expect(line).toHaveAttribute('data-line-type', 'error')
      expect(line).toHaveClass('text-[var(--color-secondary)]')
      expect(within(line).getByText('Jim — interrupted', { exact: true })).toBeInTheDocument()
      await userEvent.click(within(line).getByRole('button', { name: 'Ask again' }))
      expect(heard).toEqual([{ roomId: ROOM, agentId: 'jim' }])
      expect(mockNavigate).not.toHaveBeenCalled()
    } finally {
      window.removeEventListener(ROOM_ASK_AGAIN_EVENT, listener)
    }
  })

  it.each(['refused', 'unavailable', 'held', 'cancelled'] as const)('%s: muted sign and muted text, no action', (s) => {
    renderLines({ jim: state('jim', s) })
    const line = screen.getByTestId('room-working-line-jim')
    expect(line).toHaveAttribute('data-line-type', 'info')
    expect(line).not.toHaveAttribute('data-in-progress')
    expect(sign(line)).toHaveClass('text-[var(--color-muted)]')
    expect(line).toHaveClass('text-[var(--color-muted)]')
    expect(within(line).queryByRole('button')).toBeNull()
  })

  it.each(['recorded', 'answered', 'unknown'] as const)('%s draws no line', (s) => {
    renderLines({ jim: state('jim', s) })
    expect(screen.queryByTestId('room-working-line-jim')).toBeNull()
  })

  it('the lines announce nothing themselves; the list keeps one polite live region', () => {
    renderLines({ jim: state('jim', 'interrupted'), ray: state('ray', 'waiting_on_user'), mia: state('mia', 'working') })
    const list = screen.getByTestId('room-working-lines')
    expect(list).toHaveAttribute('aria-live', 'polite')
    expect(list.querySelectorAll('[role="status"], [role="alert"], [aria-live]')).toHaveLength(0)
  })
})
