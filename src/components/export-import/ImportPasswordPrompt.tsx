import { useRef, useState, type ReactNode } from 'react'
import { ReAuthDialog } from '@/components/settings/ReAuthDialog'
import { currentIdentityMode } from '@/lib/api/identityMode'
import { isReauthRequired } from '@/lib/api/packages'
import { importErrorText } from './importErrors'

// The Import password step for Replace and Merge (and Undo this import):
// B8R-05, B8R-26, BASE-S-34, lead Q1 A (3 Dec 2026). It reuses the existing
// ReAuthDialog, which calls POST /auth/reauth, shows the wrong-password (401)
// and too-many-tries (429) texts inline and clears the typed password.
//
// The minted token is single-use, so every deliberate try asks for a fresh
// one. A coded refusal on apply (403 reauth_required) reopens the dialog with
// the B8 refused text; the page never resends by itself. Any other failure
// goes to the caller, which classifies it (FE1's packages.ts). In the platform
// edition there is no local password (the session is the guard), so `apply`
// runs at once with no token.

const ASK = 'Type your password to replace or merge items.'

export interface ImportPasswordOptions<T> { // not-wire-format: hook options, never sent
  /** Sends the request with the token in X-Reauth-Token (undefined: no password step). */
  apply: (token: string | undefined) => Promise<T>
  onApplied: (result: T) => void
  onFailed: (err: unknown) => void
  /** The dialog's text; Replace and Merge use the default, Undo this import its own (spec-b8 UI text). */
  ask?: string
}

export interface ImportPassword { // not-wire-format: hook result, never sent
  /** Starts one deliberate try: opens the dialog, or applies at once in the platform edition. */
  start: () => void
  /** The dialog; render it once next to the button that calls `start`. */
  prompt: ReactNode
}

export function useImportPassword<T>({ apply, onApplied, onFailed, ask = ASK }: ImportPasswordOptions<T>): ImportPassword {
  const [open, setOpen] = useState(false)
  const [refused, setRefused] = useState(false)
  // One request at a time: a second press while one runs does nothing.
  const busy = useRef(false)

  const run = async (token: string | undefined) => {
    if (busy.current) return
    busy.current = true
    try {
      const result = await apply(token)
      onApplied(result)
    } catch (err) {
      if (isReauthRequired(err)) {
        setRefused(true)
        setOpen(true)
      } else {
        onFailed(err)
      }
    } finally {
      busy.current = false
    }
  }

  const start = () => {
    if (busy.current) return
    if (currentIdentityMode() === 'platform') {
      void run(undefined)
      return
    }
    setRefused(false)
    setOpen(true)
  }

  const prompt = (
    <ReAuthDialog
      open={open}
      onOpenChange={setOpen}
      description={refused ? importErrorText.reauth_required : ask}
      onConfirmed={(token) => void run(token)}
    />
  )

  return { start, prompt }
}
