/**
 * ProfileSection.wrongPassword.test.tsx — visual audit F68 (#2064).
 *
 * Oracle (issue #2064 and the Chief Architect's ruling): on Profile, Change
 * Password, a wrong current password made the server answer a plain 401
 * ("current password is incorrect", pkg/gateway/rest_auth.go
 * HandleChangePassword) while the session itself stayed valid. The screen
 * showed "Your session has expired". The fix belongs in this screen: it reads
 * its own 401 as "the current password is wrong" and does not hand that 401
 * to the app-wide signed-out path (the mutation-cache 401 handler in
 * src/lib/queryClient.ts, which re-checks the session and can force a
 * logout). A real sign-out still shows on the next session check.
 *
 * The test renders with the app's REAL query client, so the real app-wide
 * 401 handler is subscribed. Its first observable step is a session re-check
 * through validateToken; that call is the probe. The positive control below
 * proves the probe sees that path when a 401 does reach it.
 */
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MutationObserver, QueryClientProvider } from '@tanstack/react-query'

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchUserContext: vi.fn().mockResolvedValue({ content: '' }),
    updateUserContext: vi.fn().mockResolvedValue(undefined),
    changePassword: vi.fn(),
    validateToken: vi.fn().mockResolvedValue({ valid: true }),
  }
})

vi.mock('@/lib/authLogout', () => ({
  forceLogout: vi.fn(),
  isForceLoggingOut: vi.fn(() => false),
}))

const addToast = vi.fn()
vi.mock('@/store/ui', () => ({
  useUiStore: vi.fn(() => ({ addToast })),
}))

import { ProfileSection } from './ProfileSection'
import { ApiError, changePassword, validateToken } from '@/lib/api'
import { forceLogout } from '@/lib/authLogout'
import { queryClient } from '@/lib/queryClient'
import { resetTokenValidationCache } from '@/routes/authValidation'

globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver

function wrongPasswordError() {
  // The exact server answer for a wrong current password.
  return new ApiError(401, undefined, { body: JSON.stringify({ error: 'current password is incorrect' }) })
}

function fillAndSubmit() {
  fireEvent.change(screen.getByLabelText('Current password'), { target: { value: 'not-my-password' } })
  fireEvent.change(screen.getByLabelText('New password'), { target: { value: 'brand-new-pass' } })
  fireEvent.change(screen.getByLabelText('Confirm new password'), { target: { value: 'brand-new-pass' } })
  fireEvent.click(screen.getByRole('button', { name: /change password/i }))
}

// Lets any pending app-wide handler run to its session re-check.
async function settle() {
  for (let i = 0; i < 10; i++) await Promise.resolve()
  await new Promise((r) => setTimeout(r, 20))
}

beforeEach(() => {
  vi.clearAllMocks()
  queryClient.clear()
  resetTokenValidationCache()
  localStorage.clear()
})

describe('F68: a wrong current password is reported as a wrong password, not an expired session', () => {
  it('positive control: a 401 that reaches the app-wide handler triggers a session re-check (the probe can see the path)', async () => {
    const observer = new MutationObserver(queryClient, { mutationFn: () => Promise.reject(wrongPasswordError()), retry: false })
    await observer.mutate().catch(() => {})
    await waitFor(() => expect(validateToken).toHaveBeenCalledTimes(1))
  })

  it('shows "Current password is incorrect." and never the session-expired copy', async () => {
    vi.mocked(changePassword).mockRejectedValue(wrongPasswordError())
    render(
      <QueryClientProvider client={queryClient}>
        <ProfileSection />
      </QueryClientProvider>,
    )
    fillAndSubmit()

    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent(/^Current password is incorrect\.$/)
    expect(screen.queryByText(/session has expired/i)).toBeNull()
    expect(changePassword).toHaveBeenCalledTimes(1)
    expect(changePassword).toHaveBeenCalledWith('not-my-password', 'brand-new-pass')
    expect(addToast).not.toHaveBeenCalled()
  })

  it('does not hand the 401 to the app-wide signed-out path (no session re-check, no forced logout)', async () => {
    vi.mocked(changePassword).mockRejectedValue(wrongPasswordError())
    render(
      <QueryClientProvider client={queryClient}>
        <ProfileSection />
      </QueryClientProvider>,
    )
    fillAndSubmit()
    await screen.findByRole('alert')
    await settle()

    expect(validateToken).not.toHaveBeenCalled()
    expect(forceLogout).not.toHaveBeenCalled()
  })

  it.each([
    ['the auth middleware (expired or revoked session)', 'unauthorized: missing Bearer token'],
    ['the change-password handler itself', 'not authenticated'],
  ])('a session rejection 401 from %s is NOT called a wrong password and still reaches the signed-out path', async (_source, serverText) => {
    // Session rejections answer 401 before the password is ever checked
    // (pkg/gateway/auth.go::checkBearerAuth, rest_auth.go::HandleChangePassword).
    vi.mocked(changePassword).mockRejectedValue(new ApiError(401, undefined, { body: JSON.stringify({ error: serverText }) }))
    // The session re-check confirms the session is gone.
    vi.mocked(validateToken).mockRejectedValue(new ApiError(401))
    render(
      <QueryClientProvider client={queryClient}>
        <ProfileSection />
      </QueryClientProvider>,
    )
    fillAndSubmit()

    await waitFor(() => expect(validateToken).toHaveBeenCalledTimes(1))
    await waitFor(() => expect(forceLogout).toHaveBeenCalledTimes(1))
    expect(screen.queryByText(/current password is incorrect/i)).toBeNull()
  })

  it('after a wrong-password answer, correcting the current password changes it: one success notice, no error, fields cleared, no logout', async () => {
    vi.mocked(changePassword)
      .mockRejectedValueOnce(wrongPasswordError())
      .mockResolvedValueOnce({ success: true })
    render(
      <QueryClientProvider client={queryClient}>
        <ProfileSection />
      </QueryClientProvider>,
    )
    fillAndSubmit()
    expect(await screen.findByRole('alert')).toHaveTextContent(/^Current password is incorrect\.$/)

    fireEvent.change(screen.getByLabelText('Current password'), { target: { value: 'my-real-password' } })
    fireEvent.click(screen.getByRole('button', { name: /change password/i }))

    await waitFor(() => expect(addToast).toHaveBeenCalledTimes(1))
    expect(addToast).toHaveBeenCalledWith({ message: 'Password changed successfully', variant: 'success' })
    expect(changePassword).toHaveBeenCalledTimes(2)
    expect(changePassword).toHaveBeenLastCalledWith('my-real-password', 'brand-new-pass')
    expect(screen.queryByRole('alert')).toBeNull()
    expect(screen.getByLabelText('Current password')).toHaveValue('')
    expect(screen.getByLabelText('New password')).toHaveValue('')
    expect(screen.getByLabelText('Confirm new password')).toHaveValue('')
    await settle()
    expect(validateToken).not.toHaveBeenCalled()
    expect(forceLogout).not.toHaveBeenCalled()
  })

  it('other failures keep their own message (a rejected request is not called a wrong password)', async () => {
    vi.mocked(changePassword).mockRejectedValue(new ApiError(400, 'new password must be at least 8 characters'))
    render(
      <QueryClientProvider client={queryClient}>
        <ProfileSection />
      </QueryClientProvider>,
    )
    fillAndSubmit()

    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent(/^new password must be at least 8 characters$/)
  })
})
