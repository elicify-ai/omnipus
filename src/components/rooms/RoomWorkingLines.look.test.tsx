// Notifications spec §11.1 look rules LK-1 to LK-5 for a group chat's member
// lines, #1604. A member line is drawn by the one system-line component: one
// line with a small sign and grey text, no frame or background. Only the sign
// carries colour while the problem is open; the text is brighter only for a
// member who could not answer or who waits for the person. The existing test
// ids and sentences stay; Ask again on an interrupted member only fills the
// message box, and the person sends.
//
// Real RoomScreen; only the socket and fetch are doubled.
import { afterEach, beforeAll, beforeEach, describe, expect, it } from 'vitest'
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import { Clock, Warning, XCircle } from '@phosphor-icons/react'
import { iconsOf, LIVE_REGIONS } from '@/test/errorLine'
import type { RoomDeliveryState } from '@/lib/api/generated/asyncapi-types'
import type { WsConnection } from '@/lib/ws'
import { useToolApprovalStore } from '@/store/toolApproval'
import { MAIN_ID, Network, ROOM_ID, delivery, loadRoomScreen, openRoom, resetRealStores, snapshot, stopHarness, workspace } from '../../../tests/l1-room-ui/harness'

let net: Network
let connection: WsConnection | undefined

// As in the other room suites: the RoomScreen import uses the hook budget.
beforeAll(async () => { await loadRoomScreen() })

beforeEach(() => {
  resetRealStores()
  act(() => { useToolApprovalStore.setState(useToolApprovalStore.getInitialState(), true) })
  net = new Network()
  connection = undefined
})
afterEach(() => stopHarness(connection))

async function showMember(state: RoomDeliveryState['state']) {
  const harness = await openRoom(net, snapshot({
    seq: 2,
    member_states: [delivery(state, { agent_id: 'jim', request_id: 'jim-1' })],
  }))
  connection = harness.connection
  return screen.getByTestId('room-working-line-jim')
}

/** The shared system line of a member row: the row itself, or the line inside it. */
function lineOf(row: HTMLElement): HTMLElement {
  const line = row.matches('[data-line-type]') ? row : row.querySelector<HTMLElement>('[data-line-type]')
  expect(line, 'the member line is drawn by the shared chat line (LK-1)').not.toBeNull()
  return line!
}

/** The text colour class that applies to `node`: its own, else the nearest one up to `root`. */
function colourOf(node: Element, root: Element): string | undefined {
  for (let current: Element | null = node; current; current = current.parentElement) {
    const colour = /(?:^|\s)text-\[var\((--color-[a-z-]+)\)\](?=\s|$)/.exec(current.getAttribute('class') ?? '')?.[1]
    if (colour) return colour
    if (current === root) break
  }
  return undefined
}

/** The visually hidden type prefixes, outside any live region. */
function hiddenPrefixes(line: Element): string[] {
  return Array.from(line.querySelectorAll('.sr-only'))
    .filter((node) => !node.matches(LIVE_REGIONS))
    .map((node) => node.textContent?.trim() ?? '')
}

/** What a sighted person reads on the line, without hidden parts and buttons. */
function visibleSentence(line: Element): string {
  const copy = line.cloneNode(true) as Element
  copy.querySelectorAll('.sr-only, button, a').forEach((node) => node.remove())
  return (copy.textContent ?? '').trim()
}

const framed = (line: Element) =>
  [line, ...line.querySelectorAll('*')]
    .filter((element) => !element.closest('button'))
    .filter((element) => /(^|\s)(border|bg)(-|\[|\s|$)/.test(element.getAttribute('class') ?? ''))

/** Every live region that holds `text`: more than one means it is read twice. */
const announcedBy = (text: string) =>
  Array.from(document.body.querySelectorAll(LIVE_REGIONS)).filter((region) => region.textContent?.includes(text))

describe('a group member who could not answer (LK-3, LK-4)', () => {
  it.each([['failed', 'Jim — failed'], ['interrupted', 'Jim — interrupted']] as const)(
    'draws a %s member as a red error line with brighter text',
    async (state, sentence) => {
      const line = lineOf(await showMember(state))

      expect(line).toHaveAttribute('data-line-type', 'error')
      const signs = iconsOf(line, XCircle)
      expect(signs, 'the error sign').toHaveLength(1)
      expect(colourOf(signs[0]!, line)).toBe('--color-error')
      expect(visibleSentence(line)).toBe(sentence)
      expect(colourOf(within(line).getByText(sentence), line)).toBe('--color-secondary')
      expect(hiddenPrefixes(line)).toEqual(['Error:'])
      expect(framed(line), 'no frame or background').toEqual([])
      expect(announcedBy(sentence), 'announced once').toHaveLength(1)
    },
  )

  it('offers Ask again on an interrupted member as a link right after the text', async () => {
    const line = lineOf(await showMember('interrupted'))

    const buttons = within(line).getAllByRole('button')
    expect(buttons.map((button) => button.textContent)).toEqual(['Ask again'])
    const link = buttons[0]!
    // LK-5: the existing link-style button, not a framed or filled one.
    expect(link.className).toContain('underline-offset-4')
    expect(link.className).toContain('hover:underline')
    expect(link.className).not.toMatch(/hover:bg-|(^|\s)border/)
    const sentence = within(line).getByText('Jim — interrupted')
    expect(sentence.compareDocumentPosition(link) & Node.DOCUMENT_POSITION_FOLLOWING, 'after the text').toBeTruthy()
  })

  it('Ask again only fills the message box; nothing is sent', async () => {
    const row = await showMember('interrupted')
    const box = screen.getByRole<HTMLTextAreaElement>('combobox', { name: 'Message the group' })
    expect(box).toHaveValue('')

    fireEvent.click(within(row).getByRole('button', { name: 'Ask again' }))

    await waitFor(() => expect(box.value).toContain('@Jim'))
    expect(net.writes().filter((request) => request.path.includes(`/rooms/${ROOM_ID}/messages`))).toEqual([])
  })

  it('offers no action on a failed member: no Ask again and no model link', async () => {
    const line = lineOf(await showMember('failed'))

    expect(within(line).queryAllByRole('button')).toEqual([])
  })
})

describe('the other group member lines (LK-3, LK-4)', () => {
  it.each(['refused', 'unavailable', 'held', 'cancelled'] as const)('draws a %s member muted', async (state) => {
    const line = lineOf(await showMember(state))

    const signs = Array.from(line.querySelectorAll('svg'))
    expect(signs.length, 'the line has a sign').toBeGreaterThan(0)
    expect(signs.map((sign) => colourOf(sign, line))).toEqual(signs.map(() => '--color-muted'))
    const text = Array.from(line.querySelectorAll('span')).find((span) => span.textContent?.startsWith('Jim — '))
    expect(text, 'the member sentence').toBeDefined()
    expect(colourOf(text!, line)).toBe('--color-muted')
    expect(within(line).queryAllByRole('button')).toEqual([])
  })

  it('draws a working member with a muted clock sign and its sentence unchanged', async () => {
    const line = lineOf(await showMember('working'))

    const signs = iconsOf(line, Clock)
    expect(signs, 'the clock sign').toHaveLength(1)
    expect(colourOf(signs[0]!, line)).toBe('--color-muted')
    expect(visibleSentence(line)).toBe('Jim is working...')
    expect(colourOf(within(line).getByText('Jim is working...'), line)).toBe('--color-muted')
    expect(framed(line), 'no frame or background').toEqual([])
    expect(announcedBy('Jim is working...'), 'announced once').toHaveLength(1)
  })
})

// §11.2 row "Group member waiting for the person outside this group": a
// warning line with brighter text that says where to answer, with a link to
// the member's main chat. With its card in this group the member still reads
// as working.
describe('a member waiting for the person outside this group (§11.2)', () => {
  const SENTENCE = 'Jim is waiting for you in its main chat.'

  it('says so on a warning line with brighter text and a link to its main chat', async () => {
    const row = await showMember('waiting_on_user')
    const line = lineOf(row)

    const signs = iconsOf(line, Warning)
    expect(signs, 'the warning sign').toHaveLength(1)
    expect(colourOf(signs[0]!, line)).toBe('--color-warning')
    expect(visibleSentence(line)).toBe(SENTENCE)
    expect(colourOf(within(line).getByText(SENTENCE), line)).toBe('--color-secondary')
    const link = within(row).getByRole('link', { name: "Open Jim's main chat" })
    expect(link.getAttribute('href')).toContain('/sessions/main-jim-sales')
    expect(framed(line), 'no frame or background').toEqual([])
    expect(announcedBy(SENTENCE), 'announced once').toHaveLength(1)
  })

  it('says the same with no link when its main chat is not known', async () => {
    net.workspaces = [workspace({
      member_configs: { mia: { main_session_id: MAIN_ID }, jim: {}, researcher2: { main_session_id: 'main-researcher2-sales' } },
    })]

    const line = lineOf(await showMember('waiting_on_user'))

    expect(visibleSentence(line)).toBe(SENTENCE)
    expect(colourOf(iconsOf(line, Warning)[0]!, line)).toBe('--color-warning')
    expect(within(line).queryByRole('link')).not.toBeInTheDocument()
    expect(within(line).queryByRole('button')).not.toBeInTheDocument()
  })

  it('stays "Jim is working..." with a muted clock when its card is in this group', async () => {
    await showMember('waiting_on_user')
    act(() => {
      useToolApprovalStore.getState().enqueue({
        type: 'tool_approval_required', approval_id: 'approval-1', tool_call_id: 'call-1', tool_name: 'bash',
        args: { command: 'ls' }, agent_id: 'jim', session_id: 'main-jim-sales', turn_id: 'turn-1',
        expires_in_ms: 600_000, offered_actions: ['allow_once', 'deny'], allow_durations: [],
        room_ref: { room_id: ROOM_ID, room_name: 'Launch', request_id: 'jim-1', role: 'request' },
      })
    })

    const row = screen.getByTestId('room-working-line-jim')
    const line = lineOf(row)
    const signs = iconsOf(line, Clock)
    expect(signs, 'the clock sign').toHaveLength(1)
    expect(colourOf(signs[0]!, line)).toBe('--color-muted')
    expect(visibleSentence(line)).toBe('Jim is working...')
    expect(colourOf(within(line).getByText('Jim is working...'), line)).toBe('--color-muted')
    expect(within(row).queryByRole('link', { name: "Open Jim's main chat" })).not.toBeInTheDocument()
    expect(within(row).queryByRole('button', { name: "Open Jim's main chat" })).not.toBeInTheDocument()
  })
})
