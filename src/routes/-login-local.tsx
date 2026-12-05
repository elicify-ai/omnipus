// -login-local.tsx — upstream's local (core-edition) password login
// screen, restored unchanged from the engine merge base (engine/PIN
// ENGINE_COMMIT, commit 184d724773789513a4a7fd404596115ea4ec55cf's
// src/routes/login.tsx) and moved to a per-mode file (ADR-0010 WP6).
//
// Reachable only when the running binary's identity.mode is 'local'
// (core edition) — chosen by login.tsx's dispatcher. POST /api/v1/auth/login
// is not registered at all in platform mode, so this screen's one API call
// 404s if it is ever reached on a desktop/hosted build; that cannot happen
// through the dispatcher, only through a direct, unsupported import.
//
// Content below is upstream's own screen — same markup and behavior, with
// the export shape changed (a plain component instead of a route — this
// file is not itself a TanStack Router route; login.tsx's dispatcher
// renders it) and every raw control/color/label onto the design-system
// catalog (Label, IconButton, --color-accent/-error tokens), matching the
// same screen's admin-account steps in onboarding.tsx.
//
// #1604 S1-R7-2 (founder decision 2026-12-03): the submit goes through
// src/lib/signIn.ts like login.tsx's (sign out first, one sign-in per tab,
// reload when it ends), so this screen no longer stores the username or
// navigates itself.

import { useEffect, useState } from 'react'
import { motion } from 'framer-motion'
import { Eye, EyeSlash, SpinnerGap, ArrowRight, User, Key, Info } from '@phosphor-icons/react'
import { Button } from '@/components/ui/button'
import { IconButton } from '@/components/ui/icon-button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Wordmark } from '@/components/shared/Wordmark'
import { signIn, SignInBusyError, SignOutFailedError, consumeSignInOutcome, useSignedInCheck, useSubmitAfterCheck } from '@/lib/signIn'
import { consumeLogoutReason, LOGOUT_REASON_MESSAGE } from '@/lib/authLogout'
import { OMNIPUS_MARK_URL as OmnipusAvatar } from '@/lib/brandAssets'

export function LoginLocal() {
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [showPassword, setShowPassword] = useState(false)
  const [status, setStatus] = useState<'idle' | 'loading' | 'error'>('idle')
  const [error, setError] = useState('')

  // D2 fix: explain an INVOLUNTARY logout (forced by a 401/1008, stashed by
  // forceLogout() — see authLogout.ts). A manual Sidebar "Sign out" never
  // stashes a reason, so this stays null and no banner renders for that
  // path (per the D2 spec's "must not show a scary conflict message" rule).
  // Read via useEffect (not a useState lazy initializer) so React 19
  // StrictMode's double-invoked effects can't clobber the message: the
  // second invocation always finds the key already cleared and no-ops
  // (see consumeLogoutReason's own idempotency doc comment) rather than
  // overwriting the already-set banner with null.
  const [logoutNotice, setLogoutNotice] = useState<string | null>(null)
  useEffect(() => {
    const reason = consumeLogoutReason()
    if (reason) setLogoutNotice(LOGOUT_REASON_MESSAGE[reason])
  }, [])

  // The reason the last sign-in in this tab was refused, kept across the
  // reload that ends every sign-in (#1604 S1-R7-2).
  useEffect(() => {
    const outcome = consumeSignInOutcome()
    if (outcome) {
      setStatus('error')
      setError(outcome)
    }
  }, [])

  // #1604 S1-R7-2 (founder 2026-12-04, V4-2): ask the server who is
  // signed in before a sign-in can start; Retry when it cannot be asked.
  const { check, retry: retryCheck } = useSignedInCheck()
  // V4-3: the sign-out before the sign-in failed; Retry sends it again.
  const [signOutFailed, setSignOutFailed] = useState(false)

  const submit = async () => {
    if (!username.trim() || !password || check !== 'done') return
    setStatus('loading')
    setError('')
    setSignOutFailed(false)
    try {
      // #1604 S1-R7-2 (founder decisions 2026-12-03/04): signIn signs out on
      // the server first, allows one sign-in per tab, and reloads the page
      // when it ends. A refusal reason shows again after that reload.
      await signIn(username.trim(), password, () => '/')
    } catch (err) {
      setStatus('error')
      setSignOutFailed(err instanceof SignOutFailedError)
      setError(err instanceof SignInBusyError || err instanceof SignOutFailedError ? err.message : 'Login failed')
    }
  }

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault()
    void submit()
  }

  // Enter pressed while the check above still runs is kept and sent once
  // it is done (Mac hands-on 2026-12-05: it was lost before).
  const { waiting, onKeyDown } = useSubmitAfterCheck(
    check,
    Boolean(username.trim()) && Boolean(password) && status !== 'loading',
    () => void submit(),
  )

  return (
    <div
      className="min-h-screen flex flex-col items-center justify-center p-[var(--space-4)] relative overflow-hidden"
      style={{ backgroundColor: 'var(--color-primary)', color: 'var(--color-secondary)' }}
    >
      {/* Atmospheric depth */}
      <div
        aria-hidden
        className="absolute inset-0 pointer-events-none"
        style={{
          background: 'radial-gradient(ellipse 65% 55% at 50% 50%, color-mix(in srgb, var(--color-accent) 5.5%, transparent) 0%, transparent 68%)',
        }}
      />

      <motion.div
        initial={{ scale: 0.75, opacity: 0 }}
        animate={{ scale: 1, opacity: 1 }}
        transition={{ duration: 0.5, ease: [0.34, 1.56, 0.64, 1] }}
        className="relative mb-[var(--space-5)]"
      >
        <div
          aria-hidden
          className="absolute rounded-full blur-3xl pointer-events-none"
          style={{ inset: '-40%', background: 'color-mix(in srgb, var(--color-accent) 14%, transparent)' }}
        />
        <img
          src={OmnipusAvatar}
          alt="Omnipus"
          className="relative h-20 w-20 drop-shadow-2xl"
        />
      </motion.div>

      <motion.div
        initial={{ y: 14, opacity: 0 }}
        animate={{ y: 0, opacity: 1 }}
        transition={{ delay: 0.18, duration: 0.38 }}
        className="w-full max-w-sm z-10"
      >
        <h1 className="font-headline text-3xl font-bold text-center mb-[var(--space-2)]"
          style={{ color: 'var(--color-secondary)' }}>
          Sign in to <Wordmark />
        </h1>
        <p className="text-[length:var(--type-body-compact-size)] text-center mb-[var(--space-5)]" style={{ color: 'var(--color-muted)' }}>
          Enter your username and password
        </p>

        {logoutNotice && (
          <div
            data-testid="logout-notice"
            role="status"
            aria-live="polite"
            className="mb-[var(--space-4)] flex items-start gap-[var(--space-2)] rounded-lg px-[var(--space-2-5)] py-[var(--space-2)] text-[length:var(--type-utility-xs-size)]"
            style={{
              backgroundColor: 'color-mix(in srgb, var(--color-accent) 8%, transparent)',
              border: '1px solid color-mix(in srgb, var(--color-accent) 25%, transparent)',
              color: 'var(--color-secondary)',
            }}
          >
            <Info size={14} weight="bold" className="mt-[var(--space-0-5)] shrink-0" style={{ color: 'var(--color-accent)' }} />
            <span>{logoutNotice}</span>
          </div>
        )}

        <form onSubmit={handleSubmit} onKeyDown={onKeyDown} className="space-y-[var(--space-3)]">
          <div>
            <Label htmlFor="login-username" className="mb-[var(--space-2)] block">
              Username
            </Label>
            <div className="relative">
              <User size={14} className="absolute left-[var(--space-2-5)] top-1/2 -translate-y-1/2" style={{ color: 'var(--color-muted)' }} />
              <Input
                id="login-username"
                type="text"
                value={username}
                onChange={(e) => setUsername(e.target.value)}
                placeholder="admin"
                autoComplete="username"
                className="pl-[var(--space-5)]"
                autoFocus
              />
            </div>
          </div>

          <div>
            <Label htmlFor="login-password" className="mb-[var(--space-2)] block">
              Password
            </Label>
            <div className="relative">
              <Key size={14} className="absolute left-[var(--space-2-5)] top-1/2 -translate-y-1/2" style={{ color: 'var(--color-muted)' }} />
              <Input
                id="login-password"
                type={showPassword ? 'text' : 'password'}
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                placeholder="Password"
                autoComplete="current-password"
                className="pl-[var(--space-5)] pr-[var(--space-5)]"
              />
              <IconButton
                type="button"
                onClick={() => setShowPassword((v) => !v)}
                // Padded 44x44 mobile tap target without enlarging the 14px icon.
                className="absolute right-1 sm:right-2.5 top-1/2 -translate-y-1/2 inline-flex items-center justify-center min-h-11 min-w-11 sm:min-h-0 sm:min-w-0 transition-colors hover:bg-transparent"
                style={{ color: 'var(--color-muted)' }}
                aria-label={showPassword ? 'Hide password' : 'Show password'}
              >
                {showPassword ? <EyeSlash size={14} /> : <Eye size={14} />}
              </IconButton>
            </div>
          </div>

          {check === 'failed' && (
            <div
              data-testid="signed-in-check-error"
              role="alert"
              className="flex flex-col items-center gap-[var(--space-1)] text-[length:var(--type-body-compact-size)] text-center"
              style={{ color: 'var(--color-error)' }}
            >
              <span>Could not confirm who is signed in here, so signing in is paused. Check your connection and press Retry.</span>
              <Button type="button" variant="link" size="sm" onClick={retryCheck}>
                Retry
              </Button>
            </div>
          )}

          {status === 'error' && error && (
            <div
              data-testid="login-error"
              role="alert"
              aria-live="assertive"
              className="flex flex-col items-center gap-[var(--space-1)] text-[length:var(--type-body-compact-size)] text-center"
              style={{ color: 'var(--color-error)' }}
            >
              <span>{error}</span>
              {signOutFailed && (
                <Button type="button" variant="link" size="sm" onClick={() => void submit()}>
                  Retry
                </Button>
              )}
            </div>
          )}

          <Button
            type="submit"
            className="w-full h-11 gap-[var(--space-2)] font-headline font-bold"
            disabled={!username.trim() || !password || status === 'loading' || check !== 'done'}
          >
            {status === 'loading' || waiting ? (
              <>
                <SpinnerGap size={16} className="animate-spin" />
                Signing in...
              </>
            ) : (
              <>
                Sign in
                <ArrowRight size={16} weight="bold" />
              </>
            )}
          </Button>
        </form>

      </motion.div>
    </div>
  )
}
