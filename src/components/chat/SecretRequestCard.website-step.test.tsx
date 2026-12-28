// SecretRequestCard.website-step.test.tsx — the kind "Sign-in step" of the
// secure card (browser-agent-parity FR-052, "Screens", Accessibility; rows
// S-052.27 and the screen's half of S-052.13, .31 and .32).
//
// Oracle: the spec's two tables, never today's markup. Boundary: the REST
// functions are doubled; the store and the component are real.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { ApiError } from '@/lib/api-error'
import type { SecretRequestFrame, SessionStateSecretRequest } from '@/lib/api/generated/asyncapi-types'
import { useSecretRequestStore } from '@/store/secretRequests'
import { useSessionStore } from '@/store/session'
import { SecretRequestThreadTail } from './SecretRequestCard'

const api = vi.hoisted(() => ({ submit: vi.fn(), get: vi.fn() }))
vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  submitSecretRequest: api.submit,
  getSecretRequest: api.get,
}))

const SESSION = 'main-mia'
const CODE = '481516'
const AT = '2026-12-26T09:00:00Z'
const CODE_FIELD = [{ key: 'code', label: 'Code', plain: true }]

type EndState = Exclude<SessionStateSecretRequest['state'], 'pending'>

function step(fields: SecretRequestFrame['fields'], over: Partial<SecretRequestFrame> = {}): SecretRequestFrame {
  return {
    type: 'secret_request', request_id: 'step-1', session_id: SESSION,
    acting_agent_id: 'mia', acting_agent_name: 'Mia',
    purpose: fields.length > 0 ? 'The website sent a code to your phone.' : 'Approve on your phone and tap 47.',
    recipient: { kind: 'website_step', lines: ['Site: https://shop.example', 'Agent: Mia, workspace Office'] },
    fields, ...over,
  }
}

function open(...frames: SecretRequestFrame[]) {
  act(() => {
    useSessionStore.setState({ activeSessionId: SESSION })
    for (const frame of frames) useSecretRequestStore.getState().upsertFromFrame(frame)
  })
  return render(<SecretRequestThreadTail />)
}

function closeFromServer(state: EndState, requestId = 'step-1') {
  act(() => useSecretRequestStore.getState().markResolved({
    type: 'secret_request_resolved', request_id: requestId, state, session_id: SESSION,
  }))
}

const answer = (kind: 'accepted' | 'not-pending', state: EndState) => ({ kind, state: { request_id: 'step-1', state, updated_at: AT } })
const readOut = (element: HTMLElement) => (element.getAttribute('aria-describedby') ?? '').split(' ')
  .map((id) => document.getElementById(id)?.textContent ?? '').join(' ')

/** The one status inside the card. Each button brings its own for "in progress"; those stand outside the card. */
const cardStatus = () => within(screen.getByTestId('secret-request-card')).getByRole('status')

beforeEach(() => {
  api.submit.mockReset()
  api.get.mockReset()
  act(() => useSecretRequestStore.getState().reset())
})

describe('Sign-in step with a code', () => {
  it('shows heading, words of the agent, kind, site, agent, promise and the two buttons', () => {
    open(step(CODE_FIELD))
    expect(screen.getByTestId('secret-request-asker')).toHaveTextContent('Mia needs your help to sign in')
    expect(screen.getByTestId('secret-request-purpose')).toHaveTextContent('The website sent a code to your phone.')
    const details = screen.getByTestId('secret-request-recipient')
    expect(details).toHaveTextContent('Used only for · Sign-in step')
    expect(details).toHaveTextContent('Site: https://shop.example')
    expect(details).toHaveTextContent('Agent: Mia, workspace Office')
    expect(screen.queryByTestId('secret-request-owner')).not.toBeInTheDocument()
    expect(screen.getByTestId('secret-request-promise').textContent).toBe('Omnipus puts it straight into the open page and does not save it.')
    expect(screen.getAllByRole('button').map((button) => button.textContent)).toEqual(['Continue', 'Cancel'])
  })

  it('has one visible field "Code" with the focus, which reads out what to do, the site and the promise', () => {
    open(step(CODE_FIELD))
    const field = screen.getByLabelText(/^Code/)
    expect(field).toHaveAttribute('type', 'text')
    expect(field).toHaveAttribute('autocomplete', 'one-time-code')
    expect(field).toHaveFocus()
    expect(readOut(field)).toContain('The website sent a code to your phone.')
    expect(readOut(field)).toContain('Site: https://shop.example')
    expect(readOut(field)).toContain('does not save it')
  })

  it('by keyboard: shows "Submitting…" until the server answers, then "Sent to the page.", and sends the code once', async () => {
    let finish: (value: unknown) => void = () => {}
    api.submit.mockReturnValue(new Promise((resolve) => { finish = resolve }))
    open(step(CODE_FIELD))
    await userEvent.setup().keyboard(`${CODE}{Enter}`)
    expect(screen.getByTestId('secret-request-status')).toHaveTextContent('Submitting…')
    expect(screen.getByTestId('secret-request-submit')).toBeDisabled()
    expect(screen.queryByText('Sent to the page.')).not.toBeInTheDocument()
    expect(document.querySelector('input')?.value).toBe('')
    await act(async () => finish(answer('accepted', 'submitted')))
    expect(screen.getByTestId('secret-request-result').textContent).toBe('Sent to the page.')
    expect(api.submit).toHaveBeenCalledTimes(1)
    expect(api.submit).toHaveBeenCalledWith('step-1', { values: { code: CODE } })
    expect(JSON.stringify(useSecretRequestStore.getState())).not.toContain(CODE)
  })

  it.each([
    ['', 'Enter a value.'], ['123', 'at least 4 characters'], ['1'.repeat(201), 'at most 200 characters'],
  ])('refuses %j on the field and sends nothing', async (value, message) => {
    open(step(CODE_FIELD))
    const user = userEvent.setup()
    if (value) { await user.click(screen.getByLabelText(/^Code/)); await user.paste(value) }
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    expect(screen.getByRole('alert')).toHaveTextContent(message)
    expect(screen.getByLabelText(/^Code/)).toHaveFocus()
    expect(api.submit).not.toHaveBeenCalled()
  })

  it.each(['1234', '1'.repeat(200)])('takes a code of 4 and of 200 characters', async (value) => {
    api.submit.mockResolvedValue(answer('accepted', 'submitted'))
    open(step(CODE_FIELD))
    const user = userEvent.setup()
    await user.click(screen.getByLabelText(/^Code/))
    await user.paste(value)
    await user.keyboard('{Enter}')
    await waitFor(() => expect(api.submit).toHaveBeenCalledWith('step-1', { values: { code: value } }))
  })

  it('an answer that did not arrive in the page never shows "Sent to the page."', async () => {
    api.submit.mockResolvedValue(answer('not-pending', 'refused'))
    open(step(CODE_FIELD))
    await userEvent.setup().keyboard(`${CODE}{Enter}`)
    await waitFor(() => expect(screen.getByTestId('secret-request-result').textContent)
      .toBe('Closed — the page has changed or did not take the answer. The agent looks at it.'))
  })

  it('after a lost answer it asks for the true state and does not send the code again', async () => {
    api.submit.mockRejectedValue(new ApiError(0, 'offline'))
    api.get.mockResolvedValue({ request_id: 'step-1', state: 'submitted', updated_at: AT })
    open(step(CODE_FIELD))
    await userEvent.setup().keyboard(`${CODE}{Enter}`)
    await waitFor(() => expect(screen.getByTestId('secret-request-result').textContent).toBe('Sent to the page.'))
    expect(api.submit).toHaveBeenCalledTimes(1)
  })

  it('a refused request says "Not sent", never "Not saved"', async () => {
    api.submit.mockRejectedValue(new ApiError(400, 'The code is too short.'))
    open(step(CODE_FIELD))
    await userEvent.setup().keyboard(`${CODE}{Enter}`)
    await waitFor(() => expect(screen.getByTestId('secret-request-status')).toHaveTextContent(/^Not sent: /))
  })
})

describe('Sign-in step without a field', () => {
  it('shows the approval texts, no field, and the focus on "I\'ve confirmed it"', () => {
    open(step([]))
    expect(screen.getByTestId('secret-request-asker')).toHaveTextContent(/^Mia needs your help$/)
    expect(screen.getByTestId('secret-request-recipient')).toHaveTextContent(/^Sign-in step/)
    expect(screen.getByTestId('secret-request-promise').textContent).toBe('This closes by itself when the website goes on.')
    expect(screen.queryByRole('textbox')).not.toBeInTheDocument()
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    const confirm = screen.getByRole('button', { name: "I've confirmed it" })
    expect(confirm).toHaveFocus()
    expect(readOut(confirm)).toContain('Approve on your phone and tap 47.')
    expect(readOut(confirm)).toContain('Site: https://shop.example')
    expect(screen.getAllByRole('button').map((button) => button.textContent)).toEqual(["I've confirmed it", 'Cancel'])
  })

  it('by keyboard: the button answers without a value and the card says "Done."', async () => {
    api.submit.mockResolvedValue(answer('accepted', 'submitted'))
    open(step([]))
    await userEvent.setup().keyboard('{Enter}')
    await waitFor(() => expect(screen.getByTestId('secret-request-result').textContent).toBe('Done.'))
    expect(api.submit).toHaveBeenCalledWith('step-1', { values: {} })
  })

  it('closes by itself as "Done." and announces it in a status that was there before', () => {
    open(step([]))
    const status = cardStatus()
    closeFromServer('submitted')
    expect(status).toBeInTheDocument()
    expect(status.textContent).toBe('Done.')
  })
})

describe('Focus when the card appears', () => {
  function withMessageBox(text: string) {
    const box = document.createElement('textarea')
    box.setAttribute('data-testid', 'chat-input')
    box.value = text
    document.body.append(box)
    box.focus()
    return box
  }

  it.each([
    ['a code', CODE_FIELD, 'Mia needs your help to sign in. '],
    ['an approval', [], 'Mia needs your help. '],
  ])('stays in a message that has been begun; the card is announced (%s)', async (_name, fields, heading) => {
    const box = withMessageBox('no SMS')
    try {
      open(step(fields))
      expect(box).toHaveFocus()
      expect(screen.getAllByRole('status').map((status) => status.textContent).join('')).toContain(heading)
      await userEvent.setup().keyboard(' came{Enter}')
      expect(box.value).toContain('no SMS came')
      expect(document.querySelector('input')?.value ?? '').toBe('')
      expect(api.submit).not.toHaveBeenCalled()
    } finally { box.remove() }
  })

  // Every other kind of card, with the label of its first field.
  const KINDS = [
    ['provider_key', 'API key'], ['mcp_env', 'Token'], ['channel_credential', 'Bot token'], ['mailbox_password', 'Mailbox password'],
    ['agent_private', 'Variable value'], ['program', 'Program token'], ['website_login', 'User name'], ['unbound', 'Value'],
  ] as const
  const cardOf = (kind: (typeof KINDS)[number][0], label: string) => step(
    [{ key: 'first', label, plain: true }, { key: 'second', label: 'Second field' }],
    { recipient: { kind, lines: ['Where it is used'] } },
  )

  it.each(KINDS)('%s: a begun message keeps the focus, its rest stays out of the card, and the card is announced', async (kind, label) => {
    const box = withMessageBox('no SMS')
    try {
      open(cardOf(kind, label))
      expect(box).toHaveFocus()
      expect(cardStatus().textContent).toBe('Mia needs a secret. The website sent a code to your phone.')
      await userEvent.setup().keyboard(' came')
      expect(box).toHaveValue('no SMS came')
      expect(screen.getByLabelText(new RegExp(`^${label}`))).toHaveValue('')
      expect(screen.getByLabelText(/^Second field/)).toHaveValue('')
      expect(api.submit).not.toHaveBeenCalled()
    } finally { box.remove() }
  })

  it.each(KINDS)('%s: with an empty message box the focus goes to the first field, without a second announcement', (kind, label) => {
    const box = withMessageBox('')
    try {
      open(cardOf(kind, label))
      expect(screen.getByLabelText(new RegExp(`^${label}`))).toHaveFocus()
      expect(cardStatus().textContent).toBe('')
    } finally { box.remove() }
  })

  it('goes to the card when the message box is empty, without a second announcement', () => {
    const box = withMessageBox('')
    try {
      open(step(CODE_FIELD))
      expect(screen.getByLabelText(/^Code/)).toHaveFocus()
      expect(screen.getAllByRole('status').map((status) => status.textContent).join('')).toBe('')
    } finally { box.remove() }
  })
})

describe('The one status of a card', () => {
  it('stays the same element from the announcement through a refusal to the end, with one text at a time', async () => {
    const box = document.createElement('textarea')
    box.setAttribute('data-testid', 'chat-input')
    box.value = 'no SMS'
    document.body.append(box)
    try {
      open(step(CODE_FIELD))
      const status = cardStatus()
      expect(status.textContent).toBe('Mia needs your help to sign in. The website sent a code to your phone.')
      let refuse: (error: Error) => void = () => {}
      api.submit.mockReturnValueOnce(new Promise((_resolve, reject) => { refuse = reject }))
      await userEvent.setup().type(screen.getByLabelText(/^Code/), `${CODE}{Enter}`)
      expect(cardStatus()).toBe(status)
      expect(status.textContent).toBe('Submitting…')
      await act(async () => refuse(new ApiError(400, 'refused')))
      expect(cardStatus()).toBe(status)
      expect(status.textContent).toMatch(/^Not sent: /)
      closeFromServer('expired')
      expect(cardStatus()).toBe(status)
      expect(status.textContent).toBe('Time is up — nothing was entered. Write to the agent to try again.')
    } finally { box.remove() }
  })
})

describe('Focus while the person is in another card', () => {
  const appear = (frame: SecretRequestFrame) => act(() => useSecretRequestStore.getState().upsertFromFrame(frame))
  const jim = { request_id: 'step-2', acting_agent_id: 'jim', acting_agent_name: 'Jim' }
  const announced = () => screen.getAllByRole('status').map((status) => status.textContent).join('')

  it('typing goes on in the first card when a second one appears, and Enter sends only the first', async () => {
    api.submit.mockResolvedValue(answer('accepted', 'submitted'))
    open(step(CODE_FIELD))
    const user = userEvent.setup()
    const code = screen.getByLabelText(/^Code/)
    await user.keyboard('4815')
    appear(step([], jim))
    expect(code).toHaveFocus()
    expect(code).toHaveValue('4815')
    expect(announced()).toContain('Jim needs your help. ')
    await user.keyboard('16{Enter}')
    await waitFor(() => expect(screen.getByTestId('secret-request-result').textContent).toBe('Sent to the page.'))
    expect(api.submit.mock.calls).toEqual([['step-1', { values: { code: CODE } }]])
  })

  it.each([
    ['an empty field', CODE_FIELD, 'secret-request-field-code'], ['a button', [], 'secret-request-submit'],
  ])('stays on %s of the first card, also when a login card appears', (_name, fields, control) => {
    open(step(fields))
    const first = screen.getByTestId(control)
    expect(first).toHaveFocus()
    appear(step([{ key: 'username', label: 'User name', plain: true }, { key: 'password', label: 'Password' }],
      { ...jim, recipient: { kind: 'website_login', lines: ['Site: https://shop.example'] } }))
    expect(first).toHaveFocus()
    expect(announced()).toContain('Jim needs a secret')
  })

  it('stays with its text in the second card when the first one finishes', async () => {
    const box = document.createElement('textarea')
    box.setAttribute('data-testid', 'chat-input')
    document.body.append(box)
    // A browser sends no blur event when the field with the focus is disabled; jsdom does, later.
    const noBlur = (event: Event) => { if ((event.target as HTMLInputElement).disabled) event.stopPropagation() }
    document.addEventListener('focusout', noBlur, true)
    try {
      let finish = () => {}
      api.submit.mockImplementationOnce(() => new Promise((resolve) => {
        finish = () => resolve(answer('accepted', 'submitted'))
      }))
      open(step(CODE_FIELD), step(CODE_FIELD, jim))
      const user = userEvent.setup()
      const [first, second] = screen.getAllByLabelText(/^Code/)
      await user.type(first, `${CODE}{Enter}`)
      await waitFor(() => expect(first).toBeDisabled())
      await user.type(second, '2342')
      await act(async () => finish())
      expect(screen.getByTestId('secret-request-result').textContent).toBe('Sent to the page.')
      expect(second).toHaveFocus()
      expect(second).toHaveValue('2342')
      expect(api.submit).toHaveBeenCalledTimes(1)
    } finally {
      document.removeEventListener('focusout', noBlur, true)
      box.remove()
    }
  })
})

describe('Focus after a refused answer', () => {
  it.each([
    ['the field', CODE_FIELD, 'Continue', 'secret-request-field-code'], ['the button', [], "I've confirmed it", 'secret-request-submit'],
  ])('comes back to %s', async (_name, fields, button, control) => {
    open(step(fields))
    const user = userEvent.setup()
    if (fields.length > 0) await user.keyboard(CODE)
    // The browser drops the focus of a control that is disabled; jsdom keeps it.
    api.submit.mockImplementationOnce(async () => {
      ;(document.activeElement as HTMLElement).blur()
      throw new ApiError(400, 'refused')
    })
    await user.click(screen.getByRole('button', { name: button }))
    await waitFor(() => expect(screen.getByTestId('secret-request-status')).toHaveTextContent(/^Not sent: /))
    expect(screen.getByTestId(control)).toHaveFocus()
  })

  it('comes back to the first field of a login card after "Not saved"', async () => {
    open(step([{ key: 'username', label: 'User name', plain: true }, { key: 'password', label: 'Password' }],
      { recipient: { kind: 'website_login', lines: ['Site: https://shop.example'] } }))
    const user = userEvent.setup()
    await user.type(screen.getByTestId('secret-request-field-username'), 'mia')
    await user.type(screen.getByTestId('secret-request-field-password'), 'example-only')
    api.submit.mockImplementationOnce(async () => {
      ;(document.activeElement as HTMLElement).blur()
      throw new ApiError(400, 'refused')
    })
    await user.click(screen.getByTestId('secret-request-submit'))
    await waitFor(() => expect(screen.getByTestId('secret-request-status')).toHaveTextContent(/^Not saved: /))
    expect(screen.getByTestId('secret-request-field-username')).toHaveFocus()
  })

  it('stays in the message box if the person has gone there meanwhile', async () => {
    const box = document.createElement('textarea')
    box.setAttribute('data-testid', 'chat-input')
    document.body.append(box)
    try {
      api.submit.mockImplementationOnce(async () => {
        box.focus()
        throw new ApiError(400, 'refused')
      })
      open(step(CODE_FIELD))
      await userEvent.setup().keyboard(`${CODE}{Enter}`)
      await waitFor(() => expect(screen.getByTestId('secret-request-status')).toHaveTextContent(/^Not sent: /))
      expect(box).toHaveFocus()
    } finally { box.remove() }
  })
})

describe('How a sign-in step ends', () => {
  const ends: [EndState, string][] = [
    ['cancelled', 'Closed — nothing was entered.'],
    ['refused', 'Closed — the page has changed or did not take the answer. The agent looks at it.'],
    ['expired', 'Time is up — nothing was entered. Write to the agent to try again.'],
    ['interrupted', 'Request unavailable — Omnipus was restarted. The agent can ask again.'],
  ]
  it.each(ends)('%s, with and without a field', (state, text) => {
    for (const fields of [CODE_FIELD, []]) {
      act(() => useSecretRequestStore.getState().reset())
      const { unmount } = open(step(fields))
      closeFromServer(state)
      expect(screen.getByTestId('secret-request-result').textContent).toBe(text)
      expect(screen.queryByTestId('secret-request-submit')).not.toBeInTheDocument()
      unmount()
    }
  })

  // Stop can come while the code is being typed: the state is the same, so the
  // sentence has to be true whether the code had been sent or not.
  it.each([
    ['with a field', CODE_FIELD, 'Stopped. If you had already sent the code, part of it may be on the page.'],
    ['without a field', [], 'Stopped — nothing was entered.'],
  ] as const)('stopped, %s: live and loaded again', (_name, fields, text) => {
    const { unmount } = open(step([...fields]))
    closeFromServer('stopped')
    expect(screen.getByTestId('secret-request-result').textContent).toBe(text)
    expect(screen.queryByTestId('secret-request-submit')).not.toBeInTheDocument()
    unmount()
    const { type: _type, ...request } = step([...fields])
    void _type
    act(() => {
      useSecretRequestStore.getState().reset()
      useSessionStore.setState({ activeSessionId: SESSION })
      useSecretRequestStore.getState().reconcileSession(SESSION, [{ ...request, state: 'stopped', updated_at: AT }])
    })
    render(<SecretRequestThreadTail />)
    expect(screen.getByTestId('secret-request-result').textContent).toBe(text)
  })

  it('a chat that is loaded again shows the same end from the state alone', () => {
    const { type: _type, ...request } = step(CODE_FIELD)
    void _type
    act(() => {
      useSessionStore.setState({ activeSessionId: SESSION })
      useSecretRequestStore.getState().reconcileSession(SESSION, [{ ...request, state: 'expired', updated_at: AT }])
    })
    render(<SecretRequestThreadTail />)
    expect(screen.getByTestId('secret-request-result').textContent).toBe('Time is up — nothing was entered. Write to the agent to try again.')
  })

  it('Cancel is reached with Tab and sends the cancel', async () => {
    api.submit.mockResolvedValue(answer('accepted', 'cancelled'))
    open(step([]))
    await userEvent.setup().keyboard('{Tab}{Enter}')
    await waitFor(() => expect(screen.getByTestId('secret-request-result').textContent).toBe('Closed — nothing was entered.'))
    expect(api.submit).toHaveBeenCalledWith('step-1', { cancel: true })
  })

  it('cards of several agents stand below each other, each with its agent', () => {
    open(step(CODE_FIELD), step([], { request_id: 'step-2', acting_agent_id: 'jim', acting_agent_name: 'Jim' }))
    expect(screen.getAllByTestId('secret-request-asker').map((line) => line.textContent))
      .toEqual(['Mia needs your help to sign in', 'Jim needs your help'])
  })
})

it('a card of another kind without a field still can not be filled in', () => {
  open(step([], { recipient: { kind: 'website_login', lines: ['Site: https://shop.example'] } }))
  expect(screen.getByTestId('secret-request-form-error')).toBeInTheDocument()
  expect(screen.getByTestId('secret-request-submit')).toBeDisabled()
})
