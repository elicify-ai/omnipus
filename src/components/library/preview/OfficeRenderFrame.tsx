// OfficeRenderFrame — the SPA side of the Office render host (#2054 stage 1).
//
// Word and PowerPoint draw HTML from the file, so they never draw in this
// document. This component reads the file's own bytes through the existing
// download read (downloadLibraryFileVersioned, GET .../download — no new
// route, no new wire type), loads the static render host page into a frame
// with the same isolation posture as the Library's HTML frame
// (sandbox="allow-scripts", no allow-same-origin → opaque origin,
// referrerPolicy="no-referrer", allow=""), and hands the bytes in by
// postMessage as a transferred ArrayBuffer. The host page draws them and
// answers with one of three fixed messages (src/office-render/protocol.ts).
//
// View-only by construction: nothing here edits or saves, and the version
// token the download read returns is dropped.

import { useCallback, useEffect, useRef, useState } from 'react'
import { DownloadSimple, SpinnerGap } from '@phosphor-icons/react'
import { Button } from '@/components/ui/button'
import { downloadLibraryFileVersioned, type LibraryEntry } from '@/lib/api'
import { isApiError } from '@/lib/api-error'
import { MarkAsk } from '@/components/library/mark-ask/MarkAsk'
import {
  OFFICE_RENDER_HOST_FILE,
  OFFICE_RENDER_SOURCE,
  parseHostMessage,
  type OfficeRenderFormat,
  type OfficeRenderRequest,
} from '@/office-render/protocol'

/** 50 MiB, the same limit the office-pdf route enforces today
 *  (pkg/preview/protocol::MaxInputPDF). Checked here from the entry's size
 *  before any byte is fetched (ruling 2), and again on the bytes received. */
export const OFFICE_PREVIEW_MAX_BYTES = 50 * 1024 * 1024

/** Today's sentence for an over-limit file (rest_library_office_pdf.go::officePDFMsgTooLarge). */
export const OFFICE_TOO_LARGE_MESSAGE = 'This file is larger than the 50 MB preview limit.'

/** The whole open — download plus drawing — must finish within this time,
 *  or the pane says so and offers Try again instead of spinning forever. */
export const OFFICE_RENDER_TIMEOUT_MS = 120_000

export const OFFICE_ERROR_HEADING = 'This document could not be displayed.'
export const OFFICE_CONTENT_MESSAGE =
  'Omnipus could not read this file. It may be damaged or password-protected. You can still download the original.'
export const OFFICE_STALL_MESSAGE = `This document did not finish loading within ${OFFICE_RENDER_TIMEOUT_MS / 1000} seconds. Try again; if it keeps failing, check your connection.`

/** URL of the render host page, relative to the SPA's base. */
export function officeRenderHostUrl(): string {
  return `${import.meta.env.BASE_URL}${OFFICE_RENDER_HOST_FILE}`
}

type Status = { phase: 'loading' } | { phase: 'ready'; notShown: number } | { phase: 'error'; message: string }

export interface OfficeRenderFrameProps {
  workspaceId: string
  entry: LibraryEntry
  format: OfficeRenderFormat
  onDownload: (entry: LibraryEntry) => void
}

/** The sentence for a failed download: the server's own sentence without a
 *  status number (#2035 1a), or the network sentence. */
function downloadErrorMessage(err: unknown): string {
  if (isApiError(err)) return err.userMessage
  return 'Omnipus could not download this file. Try again.'
}

export function OfficeRenderFrame({ workspaceId, entry, format, onDownload }: OfficeRenderFrameProps) {
  const frameRef = useRef<HTMLIFrameElement>(null)
  const [attempt, setAttempt] = useState(0)
  const [status, setStatus] = useState<Status>({ phase: 'loading' })

  useEffect(() => {
    setStatus({ phase: 'loading' })
    const abort = new AbortController()
    let settled = false
    let hostReady = false
    let bytes: ArrayBuffer | null = null

    const finish = (next: Status) => {
      if (settled || abort.signal.aborted) return
      settled = true
      window.clearTimeout(timer)
      setStatus(next)
    }

    const send = () => {
      const target = frameRef.current?.contentWindow
      if (!hostReady || bytes === null || !target) return
      const request: OfficeRenderRequest = { source: OFFICE_RENDER_SOURCE, type: 'render', format, bytes }
      const transfer = [bytes]
      bytes = null
      // The frame's origin is opaque, so it cannot be named; '*' is safe here
      // because the receiver is the frame element this component owns.
      target.postMessage(request, '*', transfer)
    }

    const onMessage = (event: MessageEvent) => {
      if (event.source !== frameRef.current?.contentWindow) return
      const message = parseHostMessage(event.data)
      if (!message) return
      if (message.type === 'ready') {
        hostReady = true
        send()
      } else if (message.type === 'rendered') {
        finish({ phase: 'ready', notShown: message.notShown })
      } else {
        finish({ phase: 'error', message: OFFICE_CONTENT_MESSAGE })
      }
    }
    window.addEventListener('message', onMessage)

    const timer = window.setTimeout(() => {
      finish({ phase: 'error', message: OFFICE_STALL_MESSAGE })
      abort.abort()
    }, OFFICE_RENDER_TIMEOUT_MS)

    downloadLibraryFileVersioned(workspaceId, entry.path, abort.signal)
      .then(({ data }) => {
        if (abort.signal.aborted) return
        // The size in the listing can be older than the file; the limit holds
        // on what actually arrived, before anything parses it.
        if (data.byteLength > OFFICE_PREVIEW_MAX_BYTES) {
          finish({ phase: 'error', message: OFFICE_TOO_LARGE_MESSAGE })
          return
        }
        bytes = data
        send()
      })
      .catch((err: unknown) => {
        if (abort.signal.aborted) return
        finish({ phase: 'error', message: downloadErrorMessage(err) })
      })

    return () => {
      abort.abort()
      window.clearTimeout(timer)
      window.removeEventListener('message', onMessage)
    }
  }, [workspaceId, entry.path, entry.modified_at, format, attempt])

  const retry = useCallback(() => setAttempt((n) => n + 1), [])

  return (
    <div className="relative flex min-h-0 flex-1 flex-col" data-testid="library-office-preview" data-format={format}>
      {/* Remounted whenever the effect above re-runs (same inputs in the key),
          so every open starts from a fresh host page: the host accepts
          exactly one render request per load. */}
      <iframe
        key={`${attempt}|${format}|${workspaceId}|${entry.path}|${entry.modified_at}`}
        ref={frameRef}
        src={officeRenderHostUrl()}
        title={`Preview of ${entry.name}`}
        data-testid="library-office-frame"
        sandbox="allow-scripts"
        referrerPolicy="no-referrer"
        allow=""
        className={`min-h-[20rem] w-full flex-1 border-0 ${status.phase === 'error' ? 'invisible' : ''}`}
      />
      <MarkAsk
        workspaceId={workspaceId}
        entry={entry}
        format={format}
        frameReady={status.phase === 'ready'}
        getFrameWindow={() => frameRef.current?.contentWindow ?? null}
      />
      {status.phase === 'loading' && (
        <div
          className="absolute inset-0 flex items-center justify-center gap-[var(--space-2)] bg-[var(--color-surface-1)] text-[length:var(--type-body-compact-size)] text-[var(--color-muted)]"
          data-testid="library-office-loading"
        >
          <SpinnerGap className="h-4 w-4 animate-spin" aria-hidden />
          <span>Opening {entry.name}…</span>
        </div>
      )}
      {status.phase === 'error' && (
        <div
          className="absolute inset-0 flex items-center justify-center p-[var(--space-4)]"
          data-testid="library-office-error"
        >
          <div
            role="alert"
            className="max-w-lg rounded-md border border-[var(--color-error)] bg-[var(--color-surface-1)] p-[var(--space-3)] text-[length:var(--type-body-compact-size)] text-[var(--color-secondary)]"
          >
            <p className="font-medium">{OFFICE_ERROR_HEADING}</p>
            <p className="mt-[var(--space-2)] text-[var(--color-error)]">{status.message}</p>
            <div className="mt-[var(--space-2-5)] flex flex-wrap gap-[var(--space-2)]">
              <Button
                variant="outline"
                onClick={retry}
                data-testid="library-office-retry"
                className="h-auto rounded px-[var(--space-2-5)] py-[var(--space-1)] text-[length:var(--type-utility-xs-size)] font-[var(--font-weight-regular)]"
              >
                Try again
              </Button>
              <Button
                variant="outline"
                onClick={() => onDownload(entry)}
                data-testid="library-office-download"
                className="h-auto gap-[var(--space-1)] rounded px-[var(--space-2-5)] py-[var(--space-1)] text-[length:var(--type-utility-xs-size)] font-[var(--font-weight-regular)]"
              >
                <DownloadSimple size={12} aria-hidden /> Download
              </Button>
            </div>
          </div>
        </div>
      )}
    </div>
  )
}
