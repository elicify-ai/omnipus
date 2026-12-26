const LOGIN_RETURN_KEY = 'omnipus_login_return'

// signed-in-browsers-spec.md FR-104: the return place also lives in a
// module-level slot, so it survives the hash redirect (no page load happens)
// when session storage is unavailable. Only a page reloaded by hand without
// storage loses it; the sign-in then returns to the home page.
let memoryTarget: string | null = null

function validatedAppPath(value: unknown): string | null {
  if (
    typeof value !== 'string' ||
    !value.startsWith('/') ||
    value.startsWith('//') ||
    value.includes('\\')
  ) {
    return null
  }
  if (value === '/login' || value.startsWith('/login?')) return null
  return value
}

/** Return a same-origin app path, or the app root for an unsafe target. */
export function safeAppPath(value: unknown): string {
  return validatedAppPath(value) ?? '/'
}

function currentHashPath(): string | null {
  if (typeof window === 'undefined' || !window.location.hash.startsWith('#/')) return null
  return validatedAppPath(window.location.hash.slice(1))
}

/** Preserve the router's internal path before the auth gate redirects. */
export function captureLoginReturn(path: unknown): void {
  const target = validatedAppPath(path)
  if (target === null || typeof window === 'undefined') return
  memoryTarget = target
  try {
    window.sessionStorage.setItem(LOGIN_RETURN_KEY, target)
  } catch {
    // Storage denial degrades to the memory slot, then the current hash.
  }
}

/**
 * True when a return place is already saved and not yet consumed. Session
 * storage decides when it is readable; the memory slot only when it is not.
 */
export function hasLoginReturn(): boolean {
  if (typeof window === 'undefined') return false
  try {
    return validatedAppPath(window.sessionStorage.getItem(LOGIN_RETURN_KEY)) !== null
  } catch {
    return memoryTarget !== null
  }
}

/** Consume once so a later, unrelated sign-in cannot inherit a stale link. */
export function consumeLoginReturn(): string | null {
  if (typeof window === 'undefined') return null
  let stored: string | null = null
  try {
    stored = window.sessionStorage.getItem(LOGIN_RETURN_KEY)
    window.sessionStorage.removeItem(LOGIN_RETURN_KEY)
  } catch {
    // The memory slot and the hash fallback still cover it.
  }
  const remembered = memoryTarget
  memoryTarget = null
  return validatedAppPath(stored) ?? validatedAppPath(remembered) ?? currentHashPath()
}
