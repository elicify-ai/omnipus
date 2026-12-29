// SecretRequestCard.website-login.test.tsx — the Website login card's screen
// rows (spec browser-agent-parity #2306: "Three places change, no screen is
// new. The secure card gets the kind 'Website login'"; FR-024 step 2;
// Accessibility).
//
// Oracle: the spec's card table and its Accessibility row, never today's
// markup —
//
//	Kind line `Used only for · Website login`; lines `Site: …` /
//	`Agent: …, workspace …` / `Name: Main account` (the name "Main
//	account" when no label was given — S-024.1). No line "Belongs to" and
//	no owner on the card; the agent line says it.
//	Fields `User name` (visible while typing) and `Password` (dots); the
//	user name field has autocomplete="off"; a plain field accepts 1 to 200
//	characters (tested at 0, 1, 200, 201).
//	Promise: "Omnipus types it only into the site shown here, never into
//	the chat, and hides it in output where possible. An agent working on
//	that page could still see it, for example with a script."
//	Accessibility: order site, user name, password, Save, Cancel; the
//	kind, site and promise are read out with the card's first field.
//
// Boundary: submitSecretRequest/getSecretRequest are doubled; the store and
// the component are real (the same stand as SecretRequestCard.behaviour.test.tsx).
import { describe, it, expect, beforeEach, vi } from 'vitest'
import { act, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { SecretRequestFrame } from '@/lib/api/generated/asyncapi-types'
import { useSecretRequestStore } from '@/store/secretRequests'
import { useSessionStore } from '@/store/session'
import { SecretRequestThreadTail } from './SecretRequestCard'

const api = vi.hoisted(() => ({ submit: vi.fn(), get: vi.fn() }))
vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  submitSecretRequest: api.submit,
  getSecretRequest: api.get,
}))

const SID = 'main-omnipus'

// The login card the gateway announces: kind website_login, the three
// display lines in the spec's order, the two fields, and the owner pair the
// card must NOT show as a "Belongs to" line.
function loginFrame(overrides: Partial<SecretRequestFrame> = {}): SecretRequestFrame {
  return {
    type: 'secret_request',
    request_id: 'req-login-1',
    session_id: SID,
    acting_agent_id: 'mia',
    acting_agent_name: 'Mia',
    purpose: 'Sign in to the shop so I can check your order',
    owner: { workspace_id: 'ws-office', agent_id: 'mia' },
    recipient: {
      kind: 'website_login',
      lines: ['Site: https://shop.example', 'Agent: Mia, workspace Office', 'Name: Main account'],
    },
    fields: [
      { key: 'username', label: 'User name', plain: true },
      { key: 'password', label: 'Password' },
    ],
    ...overrides,
  }
}

function setup(f = loginFrame()) {
  act(() => {
    useSecretRequestStore.getState().reset()
    useSessionStore.setState({ activeSessionId: SID })
    useSecretRequestStore.getState().upsertFromFrame(f)
  })
  return render(<SecretRequestThreadTail />)
}

describe('SecretRequestCard — Website login (FR-024)', () => {
  beforeEach(() => {
    api.submit.mockReset()
    api.get.mockReset()
  })

  it('shows the kind line and the site, agent and name lines (S-024.1)', () => {
    setup()
    expect(screen.getByTestId('secret-request-recipient')).toHaveTextContent('Used only for · Website login')
    expect(screen.getByTestId('secret-request-recipient')).toHaveTextContent('Site: https://shop.example')
    expect(screen.getByTestId('secret-request-recipient')).toHaveTextContent('Agent: Mia, workspace Office')
    expect(screen.getByTestId('secret-request-recipient')).toHaveTextContent('Name: Main account')
  })

  it('never shows a "Belongs to" line on a website login card; the agent line says it', () => {
    setup()
    // Today the owner pair renders as "Belongs to Mia in Office" — the spec
    // removes that line for this kind and puts the agent in its own line.
    expect(screen.queryByTestId('secret-request-owner')).not.toBeInTheDocument()
    expect(screen.queryByText(/Belongs to/)).not.toBeInTheDocument()
  })

  it('carries the website login promise, not the integration wording', () => {
    setup()
    expect(screen.getByTestId('secret-request-promise')).toHaveTextContent(
      'Omnipus types it only into the site shown here, never into the chat, and hides it in output where possible.',
    )
    expect(screen.getByTestId('secret-request-promise')).toHaveTextContent(
      'An agent working on that page could still see it, for example with a script.',
    )
    expect(screen.queryByTestId('secret-request-promise')).not.toHaveTextContent(
      'can only be used for the destination shown here',
    )
  })

  it('the user name field shows what is typed; the password field stays dots', () => {
    setup()
    expect(screen.getByLabelText(/user name/i)).toHaveAttribute('type', 'text')
    expect(screen.getByLabelText(/password/i)).toHaveAttribute('type', 'password')
  })

  it('the user name field has autocomplete off', () => {
    setup()
    expect(screen.getByLabelText(/user name/i)).toHaveAttribute('autocomplete', 'off')
  })

  it('accepts a 1-character user name and submits it with the password (plain accepts 1 to 200)', async () => {
    api.submit.mockResolvedValue({
      kind: 'accepted',
      state: { request_id: 'req-login-1', state: 'submitted', reference_names: ['shop_login.v1'], updated_at: '2026-12-25T17:00:00Z' },
    })
    setup()
    const user = userEvent.setup()
    await user.type(screen.getByLabelText(/user name/i), 'm')
    await user.type(screen.getByLabelText(/password/i), 'hunter2')
    await user.click(screen.getByTestId('secret-request-submit'))
    expect(api.submit).toHaveBeenCalledWith('req-login-1', { values: { username: 'm', password: 'hunter2' } })
  })

  it('an empty user name is refused on its field and nothing is sent (0 of 1 to 200)', async () => {
    setup()
    const user = userEvent.setup()
    await user.type(screen.getByLabelText(/password/i), 'hunter2')
    await user.click(screen.getByTestId('secret-request-submit'))
    expect(api.submit).not.toHaveBeenCalled()
    expect(screen.getAllByRole('alert').length).toBeGreaterThan(0)
  })

  it('accepts a 200-character user name (boundary: 200 of 1 to 200)', async () => {
    api.submit.mockResolvedValue({
      kind: 'accepted',
      state: { request_id: 'req-login-1', state: 'submitted', reference_names: ['shop_login.v1'], updated_at: '2026-12-25T17:00:00Z' },
    })
    setup()
    const user = userEvent.setup()
    await user.type(screen.getByLabelText(/user name/i), 'a'.repeat(200))
    await user.type(screen.getByLabelText(/password/i), 'hunter2')
    await user.click(screen.getByTestId('secret-request-submit'))
    expect(api.submit).toHaveBeenCalledTimes(1)
  })

  it('refuses a 201-character user name on its field and sends nothing (boundary: 201 of 1 to 200)', async () => {
    setup()
    const user = userEvent.setup()
    await user.type(screen.getByLabelText(/user name/i), 'a'.repeat(201))
    await user.type(screen.getByLabelText(/password/i), 'hunter2')
    await user.click(screen.getByTestId('secret-request-submit'))
    expect(api.submit).not.toHaveBeenCalled()
    expect(screen.getAllByRole('alert').length).toBeGreaterThan(0)
  })

  it('keeps the Save secret / Cancel buttons', () => {
    setup()
    expect(screen.getByTestId('secret-request-submit')).toHaveTextContent('Save secret')
    expect(screen.getByTestId('secret-request-cancel')).toHaveTextContent('Cancel')
  })

  it('reads the kind, site and promise out with the card’s first field (accessibility)', () => {
    setup()
    const first = screen.getByLabelText(/user name/i)
    const described = first.getAttribute('aria-describedby')
    expect(described, 'the first field must describe the card (kind, site, promise)').toBeTruthy()
    const description = document.getElementById(described as string)
    expect(description?.textContent).toContain('Website login')
    expect(description?.textContent).toContain('https://shop.example')
    expect(description?.textContent).toContain('Omnipus types it only into the site shown here')
  })

  it('tab order is site-adjacent: user name, then password, then Save, then Cancel', async () => {
    setup()
    const user = userEvent.setup()
    const order: string[] = []
    // From the first field: the next tab stops are the password, then Save,
    // then Cancel (the card has no other focusable before its buttons).
    expect(screen.getByLabelText(/user name/i)).toHaveFocus()
    await user.tab()
    order.push(document.activeElement?.getAttribute('data-testid') ?? document.activeElement?.tagName ?? '')
    await user.tab()
    order.push(document.activeElement?.getAttribute('data-testid') ?? '')
    await user.tab()
    order.push(document.activeElement?.getAttribute('data-testid') ?? '')
    expect(order).toEqual(['secret-request-field-password', 'secret-request-submit', 'secret-request-cancel'])
  })
})
