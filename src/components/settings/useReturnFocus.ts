import { useCallback, useRef } from 'react'
import { useSettingsShell } from './SettingsShellContext'

const FOCUSABLE =
  'button:not([disabled]), [href], input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])'

const DIALOG = '[role="dialog"], [role="alertdialog"]'

/**
 * What identifies an opener when React has replaced its element by an equal
 * one (the Save bar redraws its buttons while a password prompt is open).
 */
interface OpenerIdentity {
  tag: string
  id: string
  testId: string | null
  label: string
}

function identify(el: HTMLElement): OpenerIdentity {
  return {
    tag: el.tagName,
    id: el.id,
    testId: el.getAttribute('data-testid'),
    label: (el.getAttribute('aria-label') ?? el.textContent ?? '').trim(),
  }
}

function usable(el: HTMLElement): boolean {
  return el.isConnected && !el.closest('[inert]') && !el.closest(DIALOG) && !(el as HTMLButtonElement).disabled
}

/** The element now on the page that is the same control as `who`, if exactly one is. */
function refind(who: OpenerIdentity): HTMLElement | null {
  if (who.id) {
    const byId = document.getElementById(who.id)
    if (byId && usable(byId)) return byId
  }
  const same = Array.from(document.getElementsByTagName(who.tag)).filter(
    (el): el is HTMLElement =>
      el instanceof HTMLElement &&
      usable(el) &&
      el.getAttribute('data-testid') === who.testId &&
      (el.getAttribute('aria-label') ?? el.textContent ?? '').trim() === who.label,
  )
  return same.length === 1 ? same[0] : null
}

// S-09: the last opener outside any dialog. A dialog that opens as another
// closes (a password prompt handing on to Rotate master key) finds focus in
// the closing dialog; its opener is then this one.
let lastOutsideOpener: { el: HTMLElement; who: OpenerIdentity } | null = null

// S-09: the control that last had focus outside any dialog. Radix skips
// onOpenAutoFocus when a field inside the dialog takes focus first (an
// autoFocus password or key field), so the opener is then known only from
// here.
let lastOutsideFocus: { el: HTMLElement; who: OpenerIdentity } | null = null
if (typeof document !== 'undefined') {
  document.addEventListener(
    'focusin',
    (event) => {
      const target = event.target
      if (target instanceof HTMLElement && target !== document.body && !target.closest(DIALOG)) {
        lastOutsideFocus = { el: target, who: identify(target) }
      }
    },
    true,
  )
}

/**
 * FR-069 focus return for a Settings Sheet or Dialog that opens from state,
 * not from a Radix Trigger. Radix's modal close handler cancels the default
 * focus restore and focuses its trigger ref, which is empty without a
 * Trigger, so focus would fall to the page body. Spread the two handlers on
 * the Content element:
 * - on open, the control that has focus is remembered as the opener; when
 *   focus is inside another (closing) dialog, the last opener outside a
 *   dialog is used (S-09);
 * - on close, focus goes back to that opener, or to the control that has
 *   replaced it with the same name (S-09: the Save bar redraws its buttons);
 *   when it is gone, to the first focusable control of a dialog that is
 *   still open; when none is open, to the section heading.
 * `handOff()` is for a surface that closes by moving on to another one (the
 * provider picker opening the configure sheet): the closing surface leaves
 * focus to the next one and returns its opener, so the next surface can use
 * it as its own outermost opener.
 */
export function useReturnFocus() {
  const shell = useSettingsShell()
  const openerRef = useRef<HTMLElement | null>(null)
  const identityRef = useRef<OpenerIdentity | null>(null)
  const handedOff = useRef(false)

  const onOpenAutoFocus = useCallback(() => {
    const active = document.activeElement
    let opener = active instanceof HTMLElement && active !== document.body ? active : null
    if (opener && !opener.closest(DIALOG)) {
      lastOutsideOpener = { el: opener, who: identify(opener) }
    } else if (opener && lastOutsideOpener && opener.closest(DIALOG)?.getAttribute('data-state') !== 'open') {
      // Opened from inside a closing dialog: its opener is the outer one.
      opener = lastOutsideOpener.el
    }
    openerRef.current = opener
    identityRef.current = opener === lastOutsideOpener?.el ? lastOutsideOpener.who : opener ? identify(opener) : null
    handedOff.current = false
  }, [])

  const onCloseAutoFocus = useCallback(
    (event: Event) => {
      // No onOpenAutoFocus ran (focus went straight to a field inside the
      // dialog): the opener is the control focused last outside a dialog.
      const fallback = openerRef.current === null ? lastOutsideFocus : null
      const opener = openerRef.current ?? fallback?.el ?? null
      const who = identityRef.current ?? fallback?.who ?? null
      openerRef.current = null
      identityRef.current = null
      // Stops Radix's own handler, which would focus an empty trigger ref.
      event.preventDefault()
      if (handedOff.current) {
        handedOff.current = false
        return
      }
      if (opener?.isConnected && !opener.closest('[inert]')) {
        opener.focus()
        return
      }
      const replacement = who ? refind(who) : null
      if (replacement) {
        replacement.focus()
        return
      }
      const stillOpen = Array.from(
        document.querySelectorAll<HTMLElement>('[role="dialog"][data-state="open"], [role="alertdialog"][data-state="open"]'),
      ).pop()
      if (stillOpen) {
        stillOpen.querySelector<HTMLElement>(FOCUSABLE)?.focus()
        return
      }
      shell.focusHeading?.()
    },
    [shell],
  )

  const handOff = useCallback((): HTMLElement | null => {
    handedOff.current = true
    return openerRef.current
  }, [])

  return { onOpenAutoFocus, onCloseAutoFocus, handOff }
}
