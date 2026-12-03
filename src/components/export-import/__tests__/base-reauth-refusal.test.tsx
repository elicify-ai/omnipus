/**
 * base-reauth-refusal.test.tsx — base T26 (BASE-17 reauth classification),
 * B8R-05, B8R-26, BASE-S-34, B8-UAT-07 (#1094, FE2).
 *
 * The Import password step reuses the existing ReAuthDialog (lead Q1 A,
 * 3 Dec 2026): POST /auth/reauth gives a single-use token; a wrong password
 * (401) and the rate limit (429) stay in the dialog; a refused token on apply
 * (403 reauth_required) reopens the dialog with the B8 text and never resends
 * by itself; every deliberate retry uses a fresh token. In platform mode there
 * is no password (the session is the guard), so apply runs with no token.
 *
 * Oracles come from the r-fix5 snapshots: spec-b8-replace-merge-undo.md UI
 * text table ("Password dialog", "Password refused") and spec-base.md Part 3.
 * The network edge is reAuth (mocked); ReAuthDialog itself stays real.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, waitFor, fireEvent } from '@testing-library/react'

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return { ...actual, reAuth: vi.fn() }
})

import * as api from '@/lib/api'
import { ApiError } from '@/lib/api'
import { rememberIdentityMode } from '@/lib/api/identityMode'
import { Button } from '@/components/ui/button'
import { useImportPassword } from '../ImportPasswordPrompt'

const ASK = 'Type your password to replace or merge items.'
const REFUSED = 'The password was not accepted. Nothing was changed. Type it again to continue.'

function Harness({
  apply,
  onApplied,
  onFailed,
}: {
  apply: (token: string | undefined) => Promise<unknown>
  onApplied: (result: unknown) => void
  onFailed: (err: unknown) => void
}) {
  const { start, prompt } = useImportPassword({ apply, onApplied, onFailed })
  return (
    <>
      <Button type="button" onClick={start}>
        Import
      </Button>
      {prompt}
    </>
  )
}

function setup(apply: (token: string | undefined) => Promise<unknown>) {
  const onApplied = vi.fn()
  const onFailed = vi.fn()
  render(<Harness apply={apply} onApplied={onApplied} onFailed={onFailed} />)
  return { onApplied, onFailed }
}

async function typeAndConfirm(password: string) {
  fireEvent.change(await screen.findByTestId('reauth-password-input'), { target: { value: password } })
  fireEvent.click(screen.getByTestId('reauth-confirm'))
}

const reauthRequired = () =>
  new ApiError(403, 'password confirmation refused', {
    code: 'reauth_required',
    body: JSON.stringify({ error: 'password confirmation refused', code: 'reauth_required' }),
  })

beforeEach(() => {
  vi.clearAllMocks()
  rememberIdentityMode('local')
})
afterEach(() => rememberIdentityMode(undefined))

describe('Import password step (self-hosted)', () => {
  it('Import opens the password dialog with the B8 text and sends nothing yet', async () => {
    const apply = vi.fn()
    setup(apply)
    fireEvent.click(screen.getByRole('button', { name: 'Import' }))
    expect(await screen.findByText(ASK)).toBeInTheDocument()
    expect(apply).not.toHaveBeenCalled()
    expect(api.reAuth).not.toHaveBeenCalled()
  })

  it('focus goes to the password field when the dialog opens', async () => {
    setup(vi.fn())
    const button = screen.getByRole('button', { name: 'Import' })
    button.focus()
    fireEvent.click(button)
    const field = await screen.findByTestId('reauth-password-input')
    await waitFor(() => expect(document.activeElement).toBe(field))
  })

  it('the right password sends apply once with the minted token and reports the result', async () => {
    vi.mocked(api.reAuth).mockResolvedValue({ verified: true, token: 'tok-1', expires_in: 300 } as never)
    const result = { staging_id: 'st-1' }
    const apply = vi.fn().mockResolvedValue(result)
    const { onApplied, onFailed } = setup(apply)
    fireEvent.click(screen.getByRole('button', { name: 'Import' }))
    await typeAndConfirm('pw')
    await waitFor(() => expect(onApplied).toHaveBeenCalledWith(result))
    expect(api.reAuth).toHaveBeenCalledWith('pw')
    expect(apply.mock.calls).toEqual([['tok-1']])
    expect(onFailed).not.toHaveBeenCalled()
    expect(screen.queryByText(ASK)).not.toBeInTheDocument()
  })

  it('a wrong password (401) stays in the dialog and sends no apply', async () => {
    vi.mocked(api.reAuth).mockRejectedValue(new ApiError(401, 'password is incorrect'))
    const apply = vi.fn()
    setup(apply)
    fireEvent.click(screen.getByRole('button', { name: 'Import' }))
    await typeAndConfirm('wrong')
    expect(await screen.findByText('The password is incorrect.')).toBeInTheDocument()
    expect(screen.getByText(ASK)).toBeInTheDocument()
    expect(apply).not.toHaveBeenCalled()
  })

  it('too many tries (429) stays in the dialog and sends no apply', async () => {
    vi.mocked(api.reAuth).mockRejectedValue(new ApiError(429, 'rate limited'))
    const apply = vi.fn()
    setup(apply)
    fireEvent.click(screen.getByRole('button', { name: 'Import' }))
    await typeAndConfirm('pw')
    expect(await screen.findByText('Too many tries. Wait a minute, then try again.')).toBeInTheDocument()
    expect(apply).not.toHaveBeenCalled()
  })

  it('reauth_required on apply reopens the dialog with the refused text, never resends, and a retry uses a fresh token', async () => {
    vi.mocked(api.reAuth)
      .mockResolvedValueOnce({ verified: true, token: 'tok-1', expires_in: 300 } as never)
      .mockResolvedValueOnce({ verified: true, token: 'tok-2', expires_in: 300 } as never)
    const result = { staging_id: 'st-1' }
    const apply = vi.fn().mockRejectedValueOnce(reauthRequired()).mockResolvedValueOnce(result)
    const { onApplied, onFailed } = setup(apply)
    fireEvent.click(screen.getByRole('button', { name: 'Import' }))
    await typeAndConfirm('pw')

    expect(await screen.findByText(REFUSED)).toBeInTheDocument()
    expect(screen.getByTestId('reauth-password-input')).toHaveValue('')
    expect(apply.mock.calls).toEqual([['tok-1']])
    expect(onFailed).not.toHaveBeenCalled()
    expect(onApplied).not.toHaveBeenCalled()

    await typeAndConfirm('pw')
    await waitFor(() => expect(onApplied).toHaveBeenCalledWith(result))
    expect(apply.mock.calls).toEqual([['tok-1'], ['tok-2']])
  })

  it('a new start after a refusal shows the normal text again', async () => {
    vi.mocked(api.reAuth).mockResolvedValue({ verified: true, token: 'tok-1', expires_in: 300 } as never)
    const apply = vi.fn().mockRejectedValueOnce(reauthRequired())
    setup(apply)
    fireEvent.click(screen.getByRole('button', { name: 'Import' }))
    await typeAndConfirm('pw')
    expect(await screen.findByText(REFUSED)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(screen.queryByText(REFUSED)).not.toBeInTheDocument())
    fireEvent.click(screen.getByRole('button', { name: 'Import' }))
    expect(await screen.findByText(ASK)).toBeInTheDocument()
    expect(screen.queryByText(REFUSED)).not.toBeInTheDocument()
  })

  it('any other apply failure goes to the caller and does not reopen the dialog', async () => {
    vi.mocked(api.reAuth).mockResolvedValue({ verified: true, token: 'tok-1', expires_in: 300 } as never)
    const err = new ApiError(409, 'plan changed', { code: 'plan_digest_mismatch' })
    const apply = vi.fn().mockRejectedValue(err)
    const { onApplied, onFailed } = setup(apply)
    fireEvent.click(screen.getByRole('button', { name: 'Import' }))
    await typeAndConfirm('pw')
    await waitFor(() => expect(onFailed).toHaveBeenCalledWith(err))
    expect(onApplied).not.toHaveBeenCalled()
    expect(screen.queryByText(ASK)).not.toBeInTheDocument()
    expect(screen.queryByText(REFUSED)).not.toBeInTheDocument()
  })

  it('an uncoded 403 (a proxy answer) is not a password refusal: it goes to the caller', async () => {
    vi.mocked(api.reAuth).mockResolvedValue({ verified: true, token: 'tok-1', expires_in: 300 } as never)
    const err = new ApiError(403, 'Forbidden')
    const apply = vi.fn().mockRejectedValue(err)
    const { onFailed } = setup(apply)
    fireEvent.click(screen.getByRole('button', { name: 'Import' }))
    await typeAndConfirm('pw')
    await waitFor(() => expect(onFailed).toHaveBeenCalledWith(err))
    expect(screen.queryByText(REFUSED)).not.toBeInTheDocument()
  })

  it('Cancel sends nothing', async () => {
    const apply = vi.fn()
    const { onApplied, onFailed } = setup(apply)
    fireEvent.click(screen.getByRole('button', { name: 'Import' }))
    await screen.findByText(ASK)
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(screen.queryByText(ASK)).not.toBeInTheDocument())
    expect(api.reAuth).not.toHaveBeenCalled()
    expect(apply).not.toHaveBeenCalled()
    expect(onApplied).not.toHaveBeenCalled()
    expect(onFailed).not.toHaveBeenCalled()
  })
})

describe('Import password step (platform edition)', () => {
  it('asks no password and applies once with no token', async () => {
    rememberIdentityMode('platform')
    const result = { staging_id: 'st-1' }
    const apply = vi.fn().mockResolvedValue(result)
    const { onApplied } = setup(apply)
    fireEvent.click(screen.getByRole('button', { name: 'Import' }))
    await waitFor(() => expect(onApplied).toHaveBeenCalledWith(result))
    expect(apply.mock.calls).toEqual([[undefined]])
    expect(screen.queryByText(ASK)).not.toBeInTheDocument()
    expect(api.reAuth).not.toHaveBeenCalled()
  })
})
