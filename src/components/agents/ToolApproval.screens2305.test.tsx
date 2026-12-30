// #2305 specification: approval card screens. Expected text and order come
// from the specification, not from the implementation.
// Real panel/modal, stores and transport; only the fetch boundary is doubled.
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it } from 'vitest'
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import type { ComponentType } from 'react'
import { useToolApprovalStore, type PendingToolApproval } from '@/store/toolApproval'
import type { ToolApprovalRequiredFrame } from '@/lib/api/generated/asyncapi-types'
import {
  approvalPosts,
  cleanupApprovalState,
  installApprovalNetwork,
  loadApprovalPanel,
  renderWithClient,
  resetSharedState,
  setApprovalReply,
  toasts,
} from '../../../tests/l1-ui-red-u23/support'
import { ToolApprovalModal } from './ToolApprovalModal'

const DESTRUCTIVE_TITLE = 'This command deletes something or throws away git work.'
const UNKNOWN_TITLE = 'This command needs your approval.'
const WEBSITE_LOGIN_NOTICE =
  'If you approve, this task may use this website login now and in later runs of this task.'
const PERSON_SESSION_LINE = 'Only a signed-in person can answer this. Sign in and answer again.'
const ONE_REQUEST_NOTICE = 'This approval applies to this one request.'
const LONG_COMMAND_LABEL = 'Command (scroll to see all)'

const TARGETS = Array.from(
  { length: 10 },
  (_, i) => `/srv/customer-archive/2025/quarter-${i + 1}/exports-and-reports`,
)
const NOTE_LINES = [
  'This deletes outside the workspace, for good:',
  ...TARGETS.map((target) => `${target} (with everything in it)`),
  'This git command can throw work away for good: git reset --hard',
  'This git command can throw work away for good: git clean -fd',
]
const DESTRUCTIVE_NOTE = NOTE_LINES.join('\n')

let Panel: ComponentType

function baseCard(overrides: Partial<PendingToolApproval> = {}): PendingToolApproval {
  return {
    approvalId: 'screens-1',
    toolCallId: 'screens-call-1',
    toolName: 'bash',
    args: { command: 'make deploy' },
    agentId: 'mia',
    actingAgentName: 'Mia',
    sessionId: 'screens-chat',
    rootSessionId: 'screens-chat',
    turnId: 'screens-turn-1',
    expiresAt: Date.now() + 600_000,
    offeredActions: ['allow_once', 'deny', 'cancel'],
    allowDurations: [],
    ...overrides,
  }
}

function destructiveCard(overrides: Partial<PendingToolApproval> = {}): PendingToolApproval {
  return baseCard({
    args: {
      command: 'rm -rf /srv/customer-archive/2025',
      adr092_kind: 'destructive',
      note: DESTRUCTIVE_NOTE,
    },
    offeredActions: ['allow_once', 'deny', 'cancel'],
    allowDurations: [],
    ...overrides,
  })
}

function enqueue(card: PendingToolApproval) {
  act(() => useToolApprovalStore.setState({ queue: [card], resolvedIds: [] }))
}

function renderSurface(surface: 'panel' | 'modal') {
  return renderWithClient(surface === 'panel' ? <Panel /> : <ToolApprovalModal />)
}

// jsdom has no layout: give the command box a scroll height and a client
// height so the overflow check can run. Other elements report no overflow.
let commandScrollHeight = 20
let commandClientHeight = 20
let savedScrollHeight: PropertyDescriptor | undefined
let savedClientHeight: PropertyDescriptor | undefined

beforeAll(() => {
  savedScrollHeight = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'scrollHeight')
  savedClientHeight = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'clientHeight')
  Object.defineProperty(HTMLElement.prototype, 'scrollHeight', {
    configurable: true,
    get(this: HTMLElement) {
      return this.getAttribute('data-testid') === 'tool-approval-command' ? commandScrollHeight : 0
    },
  })
  Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
    configurable: true,
    get(this: HTMLElement) {
      return this.getAttribute('data-testid') === 'tool-approval-command' ? commandClientHeight : 0
    },
  })
  if (typeof window.ResizeObserver === 'undefined') {
    window.ResizeObserver = class {
      observe() {}
      unobserve() {}
      disconnect() {}
    } as unknown as typeof ResizeObserver
  }
})

afterAll(() => {
  if (savedScrollHeight) Object.defineProperty(HTMLElement.prototype, 'scrollHeight', savedScrollHeight)
  else Reflect.deleteProperty(HTMLElement.prototype, 'scrollHeight')
  if (savedClientHeight) Object.defineProperty(HTMLElement.prototype, 'clientHeight', savedClientHeight)
  else Reflect.deleteProperty(HTMLElement.prototype, 'clientHeight')
})

beforeEach(async () => {
  commandScrollHeight = 20
  commandClientHeight = 20
  resetSharedState('screens-chat')
  installApprovalNetwork()
  Panel = await loadApprovalPanel()
})

afterEach(async () => {
  await cleanupApprovalState()
})

describe('#2305 approval screens', () => {
  it('panel destructive card orders command, warning and buttons, and keeps the whole note in the scrolling part', () => {
    enqueue(destructiveCard())
    renderSurface('panel')
    const panel = screen.getByTestId('tool-approval-panel')
    const details = within(panel).getByTestId('tool-approval-details')
    const command = within(panel).getByTestId('tool-approval-command')
    const warning = within(panel).getByTestId('auto-escalation-explanation')
    const approve = within(panel).getByRole('button', { name: /^Approve Once$/i })

    expect(command.compareDocumentPosition(warning) & Node.DOCUMENT_POSITION_FOLLOWING).toBe(
      Node.DOCUMENT_POSITION_FOLLOWING,
    )
    expect(warning.compareDocumentPosition(approve) & Node.DOCUMENT_POSITION_FOLLOWING).toBe(
      Node.DOCUMENT_POSITION_FOLLOWING,
    )
    expect(details.contains(command)).toBe(true)
    expect(details.contains(warning)).toBe(true)

    expect(within(panel).getByText(DESTRUCTIVE_TITLE)).toBeVisible()
    expect(within(panel).queryByText(/What approving does/i)).not.toBeInTheDocument()

    const noteElement = Array.from(details.querySelectorAll('p')).find(
      (p) => p.textContent === DESTRUCTIVE_NOTE,
    )
    expect(noteElement).toBeTruthy()
    expect(noteElement?.textContent?.split('\n')).toEqual(NOTE_LINES)
    for (const target of TARGETS) {
      expect(noteElement?.textContent?.split('\n')).toContain(`${target} (with everything in it)`)
    }
    expect(details.contains(noteElement!)).toBe(true)
    expect(within(panel).getByText(ONE_REQUEST_NOTICE)).toBeVisible()
    expect(within(panel).queryByRole('button', { name: /^Allow for /i })).not.toBeInTheDocument()
    expect(within(panel).queryByRole('radio')).not.toBeInTheDocument()
  })

  for (const surface of ['panel', 'modal'] as const) {
    it(`${surface} destructive card shows the approved title`, () => {
      enqueue(destructiveCard({ args: { command: 'rm -rf /tmp/x', adr092_kind: 'destructive', note: 'This deletes /tmp/x for good.' } }))
      renderSurface(surface)
      expect(screen.getByText(DESTRUCTIVE_TITLE)).toBeVisible()
    })

    it(`${surface} unknown kind shows the neutral title and the whole server note`, () => {
      const kinds = [
        'a_kind_the_server_never_sends',
        'fs_preflight',
        'network_preflight',
        'blind_preflight',
      ]
      for (const kind of kinds) {
        const note = [
          'This delete is outside the workspace:',
          '/srv/one',
          '/srv/two',
          `Last target for ${kind}: /srv/last`,
        ].join('\n')
        enqueue(
          baseCard({
            args: { command: 'rm -rf /srv/one', adr092_kind: kind, note },
          }),
        )
        const view = renderSurface(surface)
        const neutral = screen.queryByText(UNKNOWN_TITLE)
        expect(
          neutral?.textContent ?? null,
          `${surface} ${kind} card must show the neutral title This command needs your approval.`,
        ).toBe(UNKNOWN_TITLE)
        expect(neutral).toBeVisible()
        const noteElement = Array.from(document.querySelectorAll('p')).find((p) => p.textContent === note)
        expect(noteElement).toBeTruthy()
        expect(noteElement?.textContent).toBe(note)
        view.unmount()
      }
    })

    it(`${surface} destructive card shows the one-request sentence and no time choice`, () => {
      enqueue(destructiveCard({ args: { command: 'rm -rf /tmp/x', adr092_kind: 'destructive', note: 'This deletes /tmp/x for good.' } }))
      renderSurface(surface)
      expect(screen.getByText(ONE_REQUEST_NOTICE)).toBeVisible()
      expect(screen.queryByRole('button', { name: /^Allow for /i })).not.toBeInTheDocument()
      expect(screen.queryByRole('radio')).not.toBeInTheDocument()
    })

    it(`${surface} website login shows the exact task-wide login notice`, () => {
      enqueue(
        baseCard({
          toolName: 'browser_type',
          args: { saved_login: 'bank-login.v1' },
          offeredActions: ['allow_once', 'deny', 'cancel'],
          allowDurations: [],
        }),
      )
      renderSurface(surface)
      expect(screen.getByText(WEBSITE_LOGIN_NOTICE)).toBeVisible()
      expect(screen.queryByText(ONE_REQUEST_NOTICE)).not.toBeInTheDocument()
    })

    const loginField = { selector: '#password', saved_login: 'password' }
    const plainField = { selector: '#label', text: 'Display name' }
    for (const { name, fields, notice } of [
      { name: 'one saved login', fields: [loginField], notice: WEBSITE_LOGIN_NOTICE },
      { name: 'saved login and plain text', fields: [loginField, plainField], notice: WEBSITE_LOGIN_NOTICE },
      { name: 'plain text only', fields: [plainField], notice: ONE_REQUEST_NOTICE },
    ]) {
      it(`${surface} website login fields: ${name}`, () => {
        enqueue(baseCard({ toolName: 'browser_type', args: { fields } }))
        renderSurface(surface)
        const reach = screen.getByTestId('tool-approval-reach')
        expect(reach).toBeVisible()
        expect(reach.textContent).toBe(notice)
      })
    }
  }

  it('panel card with no expires_in_ms has no countdown and never expires', () => {
    const frame = {
      type: 'tool_approval_required',
      approval_id: 'screens-no-expiry',
      tool_call_id: 'screens-no-expiry-call',
      tool_name: 'bash',
      args: { command: 'ls' },
      agent_id: 'mia',
      acting_agent_name: 'Mia',
      session_id: 'screens-chat',
      root_session_id: 'screens-chat',
      workspace_id: 'ws-1',
      turn_id: 'screens-no-expiry-turn',
      offered_actions: ['allow_once', 'deny', 'cancel'],
      allow_durations: [],
    } as unknown as ToolApprovalRequiredFrame
    act(() => useToolApprovalStore.getState().enqueue(frame))
    expect(useToolApprovalStore.getState().queue[0].expiresAt).toBe(Infinity)
    renderSurface('panel')
    const countdown = screen.queryByText(/Expires in/i)
    expect(
      countdown?.textContent ?? null,
      'tool-approval-panel must not draw the Expires in countdown when the card has no time limit',
    ).toBeNull()
    const progress = screen.queryByRole('progressbar')
    expect(
      progress,
      'tool-approval-panel must not draw a countdown progress bar when the card has no time limit',
    ).toBeNull()
    expect(screen.queryByText(/Approval expired/i)).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: /^Approve Once$/i })).toBeEnabled()
    expect(screen.queryByRole('button', { name: /^Approve$/i })).not.toBeInTheDocument()
  })

  it('CommandBox long command says scroll to see all, is reachable with Tab, and keeps the whole text', () => {
    commandScrollHeight = 400
    commandClientHeight = 64
    const longCommand = Array.from({ length: 60 }, (_, i) =>
      i === 0 ? 'rm -rf /srv/customer-archive/2025' : i === 59 ? 'git clean -fd' : `echo step ${i}`,
    ).join('\n')
    enqueue(baseCard({ args: { command: longCommand } }))
    renderSurface('panel')
    const label = screen.getByText(LONG_COMMAND_LABEL)
    expect(label).toBeVisible()
    const pre = label.nextElementSibling as HTMLElement
    expect(pre.tagName).toBe('PRE')
    expect(pre.getAttribute('role')).toBe('region')
    expect(pre.tabIndex).toBe(0)
    expect(pre.getAttribute('aria-labelledby')).toBe(label.id)
    expect(pre.textContent).toBe(longCommand)
  })

  it('CommandBox short command says Command and adds no extra Tab stop', () => {
    commandScrollHeight = 20
    commandClientHeight = 20
    enqueue(baseCard({ args: { command: 'ls -la' } }))
    renderSurface('panel')
    const label = screen.getByText('Command', { exact: true })
    const pre = label.nextElementSibling as HTMLElement
    expect(pre.tagName).toBe('PRE')
    expect(pre.getAttribute('role')).toBeNull()
    expect(pre.hasAttribute('tabindex')).toBe(false)
    expect(pre.textContent).toBe('ls -la')
  })

  it('panel 403 person_session_required keeps the card and says a signed-in person must answer', async () => {
    setApprovalReply({ error: 'A signed-in person is required.', code: 'person_session_required' }, 403)
    enqueue(
      baseCard({
        toolName: 'browser_type',
        args: { saved_login: 'bank-login.v1' },
        offeredActions: ['allow_once', 'deny', 'cancel'],
        allowDurations: [],
      }),
    )
    renderSurface('panel')
    fireEvent.click(screen.getByRole('button', { name: /^Approve$/i }))
    await waitFor(() => {
      const found = screen.queryByTestId('tool-approval-refused')
      expect(
        found,
        '[data-testid="tool-approval-refused"] must be shown after the person_session_required 403',
      ).not.toBeNull()
    })
    const refused = screen.getByTestId('tool-approval-refused')
    expect(refused).toHaveAttribute('role', 'alert')
    expect(
      refused.textContent,
      'tool-approval-refused must say Only a signed-in person can answer this. Sign in and answer again.',
    ).toContain(PERSON_SESSION_LINE)
    expect(screen.getByTestId('tool-approval-panel')).toBeInTheDocument()
    expect(useToolApprovalStore.getState().queue.map((a) => a.approvalId)).toEqual(['screens-1'])
    expect(toasts()).toEqual([{ message: PERSON_SESSION_LINE, variant: 'error' }])
    expect(screen.queryByText(/You must be an admin/i)).not.toBeInTheDocument()
    expect(approvalPosts()).toEqual([{ id: 'screens-1', body: { action: 'allow_once' } }])
  })

  it('panel other 403 keeps the admin text and the pending card', async () => {
    setApprovalReply({ error: 'Forbidden' }, 403)
    enqueue(baseCard())
    renderSurface('panel')
    fireEvent.click(screen.getByRole('button', { name: /^Approve Once$/i }))
    await waitFor(() =>
      expect(
        toasts(),
        'other 403 toast must keep You must be an admin to approve this tool.',
      ).toEqual([{ message: 'You must be an admin to approve this tool.', variant: 'error' }]),
    )
    expect(useToolApprovalStore.getState().queue.map((a) => a.approvalId)).toEqual(['screens-1'])
    expect(screen.queryByText(PERSON_SESSION_LINE)).not.toBeInTheDocument()
    expect(screen.getByTestId('tool-approval-panel')).toBeInTheDocument()
  })

})
