// The live view's notices drawn over the picture (#2334). Display only: the
// panel decides which notice shows (pickBrowserLiveNotice in
// browserLiveNotice.ts) and passes the text in.
// - BrowserLiveWaitingOverlay: in the centre, over the picture. Opening
//   (spinner), or "not connected" / "reload" / a kept error as the message,
//   with Retry when onRetry is given.
// - BrowserLiveInputsDroppedNotice: one line at the bottom, for dropped inputs.

import { BrowserLiveRetryStatus } from './BrowserLiveRetryStatus'
import { BROWSER_LIVE_NOTICE_TEXT } from './browserLiveNotice'

export function BrowserLiveWaitingOverlay({
  message,
  onRetry,
}: {
  /** The message to show; null shows the opening spinner and text. */
  message: string | null
  /** Without it no Retry is shown (the reload message). */
  onRetry?: () => void
}) {
  return (
    <div
      data-testid="browser-live-waiting-overlay"
      className="pointer-events-none absolute inset-0 z-20 flex flex-col items-center justify-center gap-[var(--space-2)] bg-[color-mix(in_srgb,var(--color-primary)_70%,transparent)] p-[var(--space-4)] text-center text-[length:var(--type-body-compact-size)] text-[var(--color-muted)]"
    >
      <BrowserLiveRetryStatus
        displayError={message}
        idleMessage={BROWSER_LIVE_NOTICE_TEXT.opening}
        onRetry={onRetry}
        retryTestId="browser-live-retry-overlay"
        retryButtonPointerEventsAuto
      />
    </div>
  )
}

export function BrowserLiveInputsDroppedNotice({ message = BROWSER_LIVE_NOTICE_TEXT['inputs-dropped'] }: { message?: string }) {
  return (
    <div role="status" data-testid="browser-live-inputs-dropped" className="pointer-events-none absolute inset-x-0 bottom-0 z-40 [overflow-wrap:anywhere] bg-[color-mix(in_srgb,var(--color-primary)_80%,transparent)] px-[var(--space-3)] py-[var(--space-2)] text-[length:var(--type-utility-xs-size)] text-[color:var(--color-secondary)]">
      {message}
    </div>
  )
}
