import { useState, useEffect, useMemo, useRef } from 'react'
import { ArrowsClockwise, LockKey } from '@phosphor-icons/react'
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { Button } from '@/components/ui/button'
import { useAutoSave } from '@/hooks/useAutoSave'
import { AutoSaveIndicator } from '@/components/ui/AutoSaveIndicator'
import { Card } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Slider } from '@/components/ui/slider'
import { Textarea } from '@/components/ui/textarea'
import { SmartSelect } from '@/components/ui/smart-select'
import { Separator } from '@/components/ui/separator'
import { useUiStore } from '@/store/ui'
import { fetchUserContext, updateUserContext, changePassword, getErrorMessage, isApiError } from '@/lib/api'
import { parseServerErrorField } from '@/lib/api-error'
import { usePrimaryVariant } from './SaveBar'

// F72 (#2065): offer every time zone the browser knows, searchable, instead of
// a hand-picked short list (which had no Africa zone at all). The browser's
// list leaves out UTC (the default) and may name a zone differently from a
// value saved earlier (Asia/Calcutta vs Asia/Kolkata), so UTC and the saved
// value are always offered too.
function timezoneOptions(current: string): string[] {
  const zones = Intl.supportedValuesOf('timeZone')
  const extra = ['UTC', current].filter((tz, i, all) => tz !== '' && all.indexOf(tz) === i && !zones.includes(tz))
  return [...extra, ...zones]
}

// F68 (#2064): the change-password call answers 401 with exactly this error
// text when the CURRENT password is wrong
// (pkg/gateway/rest_auth.go::HandleChangePassword); the session is fine. Other
// 401s on the same call are real session rejections (checkBearerAuth's
// missing/expired session, the handler's own "not authenticated") and must
// keep the app-wide signed-out path, so only this exact answer is matched.
const SERVER_WRONG_CURRENT_PASSWORD = 'current password is incorrect'
const WRONG_CURRENT_PASSWORD_MESSAGE = 'Current password is incorrect.'

function isWrongCurrentPassword(err: unknown): boolean {
  return isApiError(err) && err.status === 401 && parseServerErrorField(err.body) === SERVER_WRONG_CURRENT_PASSWORD
}

type PasswordChangeOutcome = 'changed' | 'wrong-current-password'

const LS_PREFIX = 'omnipus_pref_'

function loadPref<T>(key: string, fallback: T): T {
  try {
    const raw = localStorage.getItem(`${LS_PREFIX}${key}`)
    return raw !== null ? (JSON.parse(raw) as T) : fallback
  } catch (err) {
    console.warn('[profile] localStorage read failed:', key, err)
    return fallback
  }
}

function savePref(key: string, value: unknown): boolean {
  try {
    localStorage.setItem(`${LS_PREFIX}${key}`, JSON.stringify(value))
    return true
  } catch (err) {
    console.warn('[profile] localStorage write failed:', key, err)
    return false
  }
}

export function ProfileSection() {
  const primaryVariant = usePrimaryVariant()
  const { addToast } = useUiStore()
  const queryClient = useQueryClient()

  const [name, setName] = useState(() => loadPref<string>('name', ''))
  const [timezone, setTimezone] = useState(() => loadPref<string>('timezone', 'UTC'))
  const [fontSize, setFontSize] = useState(() => {
    const v = loadPref<number>('font_size', 14)
    // Persist the loaded (or default) value immediately so the preference is
    // always present in localStorage — avoids a gap where the auto-save hasn't
    // fired yet (it skips the initial render by design).
    savePref('font_size', v)
    return v
  })
  const [userContent, setUserContent] = useState('')

  // Change password form state
  const [currentPassword, setCurrentPassword] = useState('')
  const [newPassword, setNewPassword] = useState('')
  const [confirmPassword, setConfirmPassword] = useState('')
  const [passwordError, setPasswordError] = useState<string | null>(null)

  const { data: userContextData, isError: userContextError, refetch: refetchUserContext } = useQuery({
    queryKey: ['user-context'],
    queryFn: fetchUserContext,
  })

  // Draft-ownership rule (see useAutoSave's `onSaved` doc comment): a dirty
  // field is never overwritten by server data. Set on every onChange below;
  // cleared only when `onSaved` confirms the save snapshot still equals the
  // live draft. The hydration effect skips entirely while dirty.
  const contextDirtyRef = useRef(false)
  const markContextDirty = () => { contextDirtyRef.current = true }

  // D3 / UAT spurious-PUT fix: reactive readiness flag for the userContent
  // group's useAutoSave. `userContextError` alone (the previous `disabled`
  // value) left the group enabled for the entire duration of the initial
  // GET, so useAutoSave captured the hardcoded '' default as its baseline
  // on mount — the later hydration commit then looked like a genuine edit
  // and fired a spurious PUT echoing the fetched content back.
  // `contextHydrated` is set at the END of this hydration effect (below),
  // decoupled from the dirty check so a user who starts typing before the
  // GET resolves doesn't leave useAutoSave disabled forever (see the
  // matching comment in WorkspaceSettingsTab's instructions effect for the
  // same reasoning) — the `<Textarea>` below is disabled until hydrated so
  // that race can't happen in practice.
  const [contextHydrated, setContextHydrated] = useState(false)

  useEffect(() => {
    if (userContextData === undefined) return
    if (!contextDirtyRef.current) {
      setUserContent(userContextData.content)
    }
    setContextHydrated(true)
  }, [userContextData])

  // Item 4 (pagehide flush): the tracked `data` must match the wire body
  // exactly (`{content: string}`, per `updateUserContext`) so the hook's
  // built-in single-`flushUrl` keepalive fetch — which just
  // `JSON.stringify`s whatever `data` is — sends the right shape. A bare
  // string would keepalive-PUT a JSON string literal, not an object.
  const contextFormData = useMemo(() => ({ content: userContent }), [userContent])

  const { status: contextSaveStatus, error: contextSaveError } = useAutoSave(
    contextFormData,
    async (data) => {
      await updateUserContext(data.content)
      queryClient.invalidateQueries({ queryKey: ['user-context'] })
    },
    {
      // D3 fix: see `contextHydrated`'s doc comment above.
      disabled: userContextError || !contextHydrated,
      // Long-form surface — raised from the 500ms default so a normal
      // typing cadence doesn't fire a save (and its own invalidate/refetch
      // echo) on nearly every pause.
      debounceMs: 1500,
      onSaved: (_saved, isCurrent) => {
        // Draft-ownership rule — see useAutoSave onSaved docs; clear only
        // when isCurrent.
        if (isCurrent) contextDirtyRef.current = false
      },
      // Item 4: best-effort flush on tab close / page hide / backgrounding.
      // The hook's keepalive fetch carries the CSRF double-submit header
      // (hotfix/v0.1.1 retired the flushAuthToken bearer mechanism).
      flushUrl: '/api/v1/user-context',
    },
  )

  const { mutate: submitPasswordChange, isPending: isChangingPassword } = useMutation({
    mutationFn: async (): Promise<PasswordChangeOutcome> => {
      try {
        await changePassword(currentPassword, newPassword)
        return 'changed'
      } catch (err) {
        // F68: the confirmed wrong-password answer is returned as a result,
        // not thrown, so it never reaches the app-wide 401 handler
        // (src/lib/queryClient.ts). Every other error, including a session
        // rejection 401, is rethrown and takes the normal path.
        if (isWrongCurrentPassword(err)) return 'wrong-current-password'
        throw err
      }
    },
    onSuccess: (outcome) => {
      if (outcome === 'wrong-current-password') {
        setPasswordError(WRONG_CURRENT_PASSWORD_MESSAGE)
        return
      }
      addToast({ message: 'Password changed successfully', variant: 'success' })
      setCurrentPassword('')
      setNewPassword('')
      setConfirmPassword('')
      setPasswordError(null)
    },
    onError: (err: Error) => {
      setPasswordError(getErrorMessage(err, 'Password change failed'))
    },
  })

  function handlePasswordChange() {
    setPasswordError(null)
    if (!currentPassword) {
      setPasswordError('Current password is required.')
      return
    }
    if (newPassword.length < 8) {
      setPasswordError('New password must be at least 8 characters.')
      return
    }
    if (newPassword !== confirmPassword) {
      setPasswordError('New passwords do not match.')
      return
    }
    submitPasswordChange()
  }

  // Keep document font-size in sync for preview
  useEffect(() => {
    document.documentElement.style.setProperty('--user-font-size', `${fontSize}px`)
  }, [fontSize])

  const timezoneItems = useMemo(
    () => timezoneOptions(timezone).map((tz) => ({ value: tz, label: tz })),
    [timezone],
  )

  const prefsData = useMemo(() => ({ name, timezone, fontSize }), [name, timezone, fontSize])

  const { status: prefSaveStatus, error: prefSaveError } = useAutoSave(
    prefsData,
    async (prefs) => {
      const ok =
        savePref('name', prefs.name) &&
        savePref('timezone', prefs.timezone) &&
        savePref('font_size', prefs.fontSize)
      if (!ok) {
        throw new Error('Some preferences could not be saved — storage may be full or restricted.')
      }
    },
  )

  return (
    <div className="space-y-[var(--space-4)]">
      <div className="flex items-center justify-between">
        <div>
          <h2 className="font-headline font-bold text-base text-[var(--color-secondary)]">Profile & Preferences</h2>
          <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)] mt-[var(--space-0-5)]">
            Personal preferences stored in this browser.
          </p>
        </div>
        <AutoSaveIndicator status={prefSaveStatus} error={prefSaveError} />
      </div>

      {/* Identity */}
      <section className="space-y-[var(--space-2-5)]">
        <h3 className="text-[length:var(--type-utility-xs-size)] font-semibold text-[var(--color-muted)] uppercase tracking-wider">Identity</h3>
        <Card className="p-[var(--space-3)] space-y-[var(--space-3)]">
          <div className="flex items-center justify-between gap-[var(--space-3)]">
            <Label htmlFor="pref-name" className="shrink-0">
              Display name
            </Label>
            <Input
              id="pref-name"
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="Your name"
              className="h-8 text-[length:var(--type-utility-xs-size)] max-w-xs"
            />
          </div>
        </Card>
      </section>

      {/* Locale */}
      <section className="space-y-[var(--space-2-5)]">
        <h3 className="text-[length:var(--type-utility-xs-size)] font-semibold text-[var(--color-muted)] uppercase tracking-wider">Locale</h3>
        <Card className="p-[var(--space-3)] space-y-[var(--space-3)]">
          <div className="flex items-center justify-between">
            <div>
              <p className="text-[length:var(--type-body-compact-size)] text-[var(--color-secondary)]">Timezone</p>
            </div>
            <SmartSelect
              value={timezone}
              onValueChange={setTimezone}
              triggerClassName="w-[200px] h-8 text-xs font-mono"
              ariaLabel="Timezone"
              items={timezoneItems}
              popupFit="field"
            />
          </div>

        </Card>
      </section>

      {/* Appearance */}
      <section className="space-y-[var(--space-2-5)]">
        <h3 className="text-[length:var(--type-utility-xs-size)] font-semibold text-[var(--color-muted)] uppercase tracking-wider">Appearance</h3>
        <Card className="p-[var(--space-3)] space-y-[var(--space-3)]">
          <div className="flex items-center justify-between">
            <div>
              <p className="text-[length:var(--type-body-compact-size)] text-[var(--color-secondary)]">Theme</p>
              <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">Omnipus uses the Sovereign Deep dark theme.</p>
            </div>
            <span className="text-[length:var(--type-body-compact-size)] text-[var(--color-secondary)]">
              Dark <span className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">(only dark theme is supported)</span>
            </span>
          </div>

          <Separator />

          <div className="space-y-[var(--space-2-5)]">
            <div className="flex items-center justify-between">
              <p className="text-[length:var(--type-body-compact-size)] text-[var(--color-secondary)]">Font size</p>
              <span className="text-[length:var(--type-utility-xs-size)] font-mono text-[var(--color-muted)]">{fontSize}px</span>
            </div>
            <Slider
              min={12}
              max={20}
              step={1}
              value={[fontSize]}
              onValueChange={([v]) => setFontSize(v)}
              className="w-full"
              aria-label="Font size"
            />
            <div className="flex justify-between text-[length:var(--type-caption-size)] text-[var(--color-muted)]">
              <span>12px</span>
              <span>20px</span>
            </div>
          </div>
        </Card>
      </section>

      {/* Change Password */}
      <section className="space-y-[var(--space-2-5)]">
        <h3 className="text-[length:var(--type-utility-xs-size)] font-semibold text-[var(--color-muted)] uppercase tracking-wider">Security</h3>
        <Card className="p-[var(--space-3)] space-y-[var(--space-3)]">
          <div className="space-y-[var(--space-1)]">
            <h4 className="text-[length:var(--type-body-compact-size)] font-medium text-[var(--color-secondary)]">Change Password</h4>
            <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">Update your login password. Must be at least 8 characters.</p>
          </div>

          <form
            className="space-y-[var(--space-2-5)]"
            onSubmit={(e) => {
              e.preventDefault()
              handlePasswordChange()
            }}
          >
            <div className="space-y-[var(--space-2)]">
              <Label htmlFor="current-password">
                Current password
              </Label>
              <Input
                id="current-password"
                type="password"
                value={currentPassword}
                onChange={(e) => setCurrentPassword(e.target.value)}
                placeholder="Current password"
                className="h-8 text-[length:var(--type-utility-xs-size)]"
                autoComplete="current-password"
              />
            </div>

            <div className="space-y-[var(--space-2)]">
              <Label htmlFor="new-password">
                New password
              </Label>
              <Input
                id="new-password"
                type="password"
                value={newPassword}
                onChange={(e) => setNewPassword(e.target.value)}
                placeholder="New password (min 8 chars)"
                className="h-8 text-[length:var(--type-utility-xs-size)]"
                autoComplete="new-password"
              />
            </div>

            <div className="space-y-[var(--space-2)]">
              <Label htmlFor="confirm-password">
                Confirm new password
              </Label>
              <Input
                id="confirm-password"
                type="password"
                value={confirmPassword}
                onChange={(e) => setConfirmPassword(e.target.value)}
                placeholder="Confirm new password"
                className="h-8 text-[length:var(--type-utility-xs-size)]"
                autoComplete="new-password"
              />
            </div>

            {passwordError && (
              <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-error)]" role="alert">{passwordError}</p>
            )}

            <Button
              variant={primaryVariant}
              type="submit"
              size="sm"
              disabled={isChangingPassword}
              className="gap-[var(--space-1)]"
            >
              <LockKey size={13} weight="bold" />
              {isChangingPassword ? 'Changing...' : 'Change Password'}
            </Button>
          </form>
        </Card>
      </section>

      {/* Workspace Context (USER.md) */}
      <section className="space-y-[var(--space-2-5)]">
        <div className="flex items-center justify-between">
          <h3 className="text-[length:var(--type-utility-xs-size)] font-semibold text-[var(--color-muted)] uppercase tracking-wider" id="workspace-context-heading">
            Workspace Context
          </h3>
          {!userContextError && (
            <AutoSaveIndicator status={contextSaveStatus} error={contextSaveError} />
          )}
        </div>
        <Card className="p-[var(--space-3)] space-y-[var(--space-2-5)]">
          <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]" id="workspace-context-desc">
            Shared context available to all agents — your role, preferences, and workspace information.
          </p>
          {userContextError ? (
            <div className="flex flex-col items-center gap-[var(--space-2-5)] py-[var(--space-3)] text-center">
              <p className="text-[length:var(--type-body-compact-size)] text-[var(--color-error)]">Could not load workspace context.</p>
              <Button
                size="sm"
                variant="outline"
                onClick={() => refetchUserContext()}
                className="gap-[var(--space-1)]"
              >
                <ArrowsClockwise size={13} />
                Retry
              </Button>
            </div>
          ) : (
            <Textarea
              id="workspace-context-content"
              aria-labelledby="workspace-context-heading"
              aria-describedby="workspace-context-desc"
              value={userContent}
              onChange={(e) => { markContextDirty(); setUserContent(e.target.value) }}
              placeholder={"# About Me\n\nDescribe your role, expertise, and preferences..."}
              rows={8}
              className="text-[length:var(--type-utility-xs-size)] font-mono resize-none"
              // D3 fix: inert until hydrated — see `contextHydrated`'s doc
              // comment above.
              disabled={!contextHydrated}
            />
          )}
        </Card>
      </section>
    </div>
  )
}
