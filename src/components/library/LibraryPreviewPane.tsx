// LibraryPreviewPane — the Library preview + edit pane (library-spec.md D-5 /
// section 4; ADR-067 D15 / spec STAGE 1). Mounted by LibraryExplorer.tsx into
// its "PREVIEW/EDIT PANE PLACEHOLDER" slot.
//
// RENDER-FIRST (ADR-067 D15): the pane shows the ARTIFACT, not its source.
// Source appears only after pressing Edit. Owns the entry header (name +
// Close, plus the slot the editable bodies portal their view/edit/save
// controls into) and the content surface, chosen by `classifyLibraryEntry`:
//
//   image/video/audio -> plain <img>/<video controls>/<audio controls>, no
//                   content fetch needed (the raw download URL IS the source).
//   pdf          -> LibraryPdfPreview (PDF.js, drawn by our own SPA into a
//                   canvas — a PDF never becomes a browser document, D15.1).
//   office       -> OfficePreview (#2054 stage 1), which picks the viewer per
//                   format for a .docx/.xlsx/.pptx: the Word, PowerPoint and
//                   Excel viewers. The gateway's PDF conversion drawn by
//                   LibraryPdfPreview (source="office-pdf", epic #2034) is
//                   only the per-format rollback (OFFICE_VIEWER). View-only;
//                   Download still gives the original.
//   html         -> a SANDBOXED <iframe src> on the preview-token path, with
//                   Edit revealing the markup (US-1 AS-1/AS-2). See
//                   LibraryHtmlFrame below for the isolation contract.
//   markdown     -> LibraryMarkdownPreview (HistoricalMessageMarkdown + Mermaid)
//   mermaid      -> LibraryMermaidPreview (MermaidDiagram)
//   text         -> LibraryCodePreview (ShikiCodeBlock + CodeMirror)
//   other        -> LibraryDownloadCard
//
// THE DISPATCH IS AN EXHAUSTIVE SWITCH, NOT AN `&&` CHAIN. It used to be a
// chain of `{kind === 'x' && <X/>}` lines, which meant a widened
// `LibraryPreviewKind` compiled clean and rendered an EMPTY PANE — spec
// SC-017, the exact failure this stage would otherwise have shipped while
// adding three kinds at once. `renderBody`'s `default` branch assigns `kind`
// to `never`, so an unhandled member is now a compile error, and it still
// returns the download card at runtime so a hypothetical unhandled kind
// degrades to something honest rather than to blank space. Test 89
// (`TestLibraryPreviewPane_NoUnhandledKind`) guards the runtime half, because
// the `never` check disappears the moment someone reintroduces a chain.
//
// For the text kinds, GET .../content's `is_text`/`too_large` flags are the
// AUTHORITATIVE check (LibraryEntry.is_text_editable, used to reach "text" in
// the first place, is only a best-effort listing-time hint per its own schema
// doc) — either flag failing falls back to LibraryDownloadCard rather than
// rendering garbage. HTML deliberately does NOT take that fallback: the frame
// renders from the token path and needs no content at all, so a too-large or
// unreadable HTML file still RENDERS and merely loses its Edit affordance.

import { useEffect, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { useQuery } from '@tanstack/react-query'
import { X, ArrowLeft, SpinnerGap, ShieldWarning, ArrowClockwise, WarningCircle } from '@phosphor-icons/react'
import { QueryErrorState } from '@/components/shared/QueryErrorState'
import {
  fetchLibraryContent,
  libraryQueryKeys,
  mintLibraryPreviewToken,
  revokeLibraryPreviewToken,
} from '@/lib/api'
import type { LibraryEntry } from '@/lib/api'
import type {
  LibraryPreviewTokenRequest,
  LibraryPreviewTokenResponse,
} from '@/lib/api/generated/openapi-types'
import { classifyLibraryEntry } from './preview/libraryPreviewKind'
import { BasePreview } from './preview/BasePreview'
import { LibraryImagePreview } from './preview/LibraryImagePreview'
import { LibraryVideoPreview } from './preview/LibraryVideoPreview'
import { LibraryAudioPreview } from './preview/LibraryAudioPreview'
import { LibraryPdfPreview } from './preview/LibraryPdfPreview'
import { OfficePreview } from './preview/OfficePreview'
import { LibraryMarkdownPreview } from './preview/LibraryMarkdownPreview'
import { LibraryMermaidPreview } from './preview/LibraryMermaidPreview'
import { LibraryCodePreview } from './preview/LibraryCodePreview'
import { LibraryTextPreview } from './preview/LibraryTextPreview'
import { LibraryDownloadCard } from './preview/LibraryDownloadCard'
import { PreviewHeaderSlotProvider } from './preview/previewHeaderSlot'
import { IconButton } from '@/components/ui/icon-button'
import { Button } from '@/components/ui/button'
import { isApiError } from '@/lib/api-error'
import { LibraryErrorBanner } from './LibraryErrorBanner'

// Every control in the single header row is a bare icon, matching the browser
// panel's toolbar treatment: no border, no fill, hover as the only chrome.

/**
 * Mints a preview token (`POST /api/v1/library/preview-token`,
 * LibraryPreviewTokenRequest/Response). Injected as a prop rather than called
 * directly so tests can substitute a stub without mocking `@/lib/api` —
 * production's real implementation is `mintLibraryPreviewToken`, assigned
 * below to PREVIEW_TOKEN_MINTER.
 */
export type MintLibraryPreviewToken = (
  request: LibraryPreviewTokenRequest,
) => Promise<LibraryPreviewTokenResponse>

/**
 * HP-1 fix (defect-list-html-preview-2026-09-08.md): the production minter.
 * `POST /api/v1/library/preview-token` has been complete and correct
 * end-to-end since wave 3 (spec FR-003f) — the backend, the isolation CSP
 * (ADR-067 §10.3) and the generated request/response types all shipped; the
 * only missing piece was this file's own wiring, which left every HTML
 * preview permanently rendering the "preview unavailable" state below even
 * though the endpoint worked. `mintLibraryPreviewToken` (`src/lib/api.ts`) is
 * a thin wrapper over that endpoint using the generated
 * LibraryPreviewTokenRequest/Response types — no hand-written wire type, no
 * contract change.
 *
 * This constant is still the injection seam, not a direct import at the call
 * site: production gets this function, and tests substitute their own via
 * the `mintPreviewToken` prop (including explicit `null`, to exercise the
 * "preview unavailable" state deliberately). A regression test
 * (`LibraryPreviewPane.test.tsx`, "uses the production preview-token minter
 * when no override is passed") fails if this constant is ever set back to
 * `null` or reassigned to anything other than `mintLibraryPreviewToken`.
 */
const PREVIEW_TOKEN_MINTER: MintLibraryPreviewToken = mintLibraryPreviewToken

export interface LibraryPreviewPaneProps {
  workspaceId: string
  entry: LibraryEntry
  onClose: () => void
  /** Still required: the download CARD (too-large / binary / unsupported
   *  fallbacks) is the only remaining download affordance inside the pane. */
  onDownload: (entry: LibraryEntry) => void
  /** Override for the preview-token minter. Production passes nothing and
   *  gets PREVIEW_TOKEN_MINTER; tests inject a stub. */
  mintPreviewToken?: MintLibraryPreviewToken | null
  /**
   * Open another file in place, workspace-relative (FR-012, US-7 AS-7).
   * Followed when a reader clicks a wikilink, a relative link or a linked
   * mention inside an open note. Omit and those links still render — they
   * simply do not swap the pane.
   */
  onOpenNote?: (workspacePath: string) => void
  /**
   * Phone width (#2054): the explorer shows ONE pane at a time, so the
   * preview replaces the file list instead of sitting beside it. True puts a
   * "Back to files" control at the start of the header in place of Close —
   * it calls the same `onClose`, and two controls doing one thing in a 375 px
   * header would only cost room.
   */
  backToList?: boolean
}

export function LibraryPreviewPane({
  workspaceId,
  entry,
  onClose,
  onDownload,
  mintPreviewToken = PREVIEW_TOKEN_MINTER,
  onOpenNote,
  backToList = false,
}: LibraryPreviewPaneProps) {
  const kind = classifyLibraryEntry(entry)
  // HTML is in this set for its EDIT side only — the rendered view comes from
  // the token path and never touches this response.
  const needsContent =
    kind === 'markdown' || kind === 'mermaid' || kind === 'text' || kind === 'html'

  // Tracks the entry's OWN display metadata (size/modified) so a successful
  // save updates the header immediately without waiting for the parent's
  // entries-list refetch to flow a fresh `entry` prop back down.
  const [liveEntry, setLiveEntry] = useState(entry)
  useEffect(() => {
    setLiveEntry(entry)
  }, [entry])

  const contentQuery = useQuery({
    queryKey: libraryQueryKeys.content(workspaceId, entry.path),
    queryFn: () => fetchLibraryContent(workspaceId, entry.path),
    enabled: needsContent,
    staleTime: 10_000,
  })

  const [headerSlot, setHeaderSlot] = useState<HTMLDivElement | null>(null)

  const loadingBody = (
    <div className="flex flex-1 items-center justify-center gap-[var(--space-2)] text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">
      <SpinnerGap size={16} className="animate-spin" /> Loading file…
    </div>
  )

  function renderBody(): ReactNode {
    switch (kind) {
      case 'image':
        return <LibraryImagePreview workspaceId={workspaceId} entry={liveEntry} />
      case 'video':
        return <LibraryVideoPreview workspaceId={workspaceId} entry={liveEntry} />
      case 'audio':
        return <LibraryAudioPreview workspaceId={workspaceId} entry={liveEntry} />
      case 'base':
        // A .base file renders as its views (tabs over evaluated view
        // results, view-kinds-design-2026-09-03 §7). BasePreview fetches the
        // file's own content itself (same query key, so react-query dedupes)
        // because it also needs the collection walk and per-view results.
        return (
          <BasePreview
            workspaceId={workspaceId}
            entry={liveEntry}
            {...(onOpenNote ? { onOpenNote } : {})}
          />
        )
      case 'pdf':
        return <LibraryPdfPreview workspaceId={workspaceId} entry={liveEntry} />
      case 'office':
        // No content fetch (needsContent excludes it): OfficePreview picks the
        // viewer per format (#2054) and each viewer reads its own bytes.
        return <OfficePreview workspaceId={workspaceId} entry={liveEntry} onDownload={onDownload} />
      case 'html': {
        // Wait for the content read to SETTLE before mounting the body, even
        // though the render itself needs none of those bytes. Without this the
        // tree flips from frame-only to the LibraryTextPreview shell the moment
        // the read lands, which unmounts and remounts the frame — mints a
        // second one-shot token, and reloads a page the reader may already be
        // looking at. The mint is in flight over the same window anyway, so
        // nothing is actually slower.
        if (contentQuery.isLoading) return loadingBody
        return (
          <LibraryHtmlBody
            workspaceId={workspaceId}
            entry={liveEntry}
            mintPreviewToken={mintPreviewToken ?? null}
            // Source for the Edit side only; `undefined` while the read is in
            // flight or after it failed, which costs Edit and never the render.
            content={
              contentQuery.isSuccess &&
              contentQuery.data.is_text &&
              !contentQuery.data.too_large
                ? contentQuery.data.content
                : undefined
            }
            onSaved={setLiveEntry}
          />
        )
      }
      case 'markdown':
      case 'mermaid':
      case 'text': {
        if (contentQuery.isLoading) return loadingBody
        // UAT D-98 (2026-09-13): the error state is for a file that could
        // not be loaded AT ALL, never for a background refetch that failed
        // while content is already on screen. With `isError` alone, a
        // refetch during a network outage (TanStack keeps `data` but flips
        // `isError`) replaced a live editor — and the reader's unsaved text
        // — with "Could not load this file. / Retry". Keyed on the ABSENCE
        // of data instead, so an editor is never torn down by a refresh it
        // did not ask for; a stale-but-present body keeps rendering and the
        // next successful refetch updates it.
        if (contentQuery.data === undefined) {
          if (contentQuery.isError) {
            return (
              <QueryErrorState
                layout="fill"
                message="Could not load this file."
                onRetry={() => void contentQuery.refetch()}
                testId="library-content-error"
              />
            )
          }
          return loadingBody
        }
        // R5-SF-1: a refresh that failed while a body is on screen keeps the
        // body (and any unsaved draft) but is never silent — a persistent
        // notice says the text is the earlier version, or that the file is
        // gone. Always the same two slots, so the notice appearing or
        // clearing never remounts the editor below it. No Retry (founder
        // Q10, R6-SF-1): a successful re-read would clear the notice while
        // the mounted editor still showed the old text; re-basing an open
        // editor is a separate future epic.
        return (
          <>
            {contentQuery.isError && (
              <ContentRefreshNotice
                missing={isApiError(contentQuery.error) && contentQuery.error.status === 404}
              />
            )}
            <LibraryTextBody
              workspaceId={workspaceId}
              entry={liveEntry}
              kind={kind}
              content={contentQuery.data}
              onDownload={onDownload}
              onSaved={setLiveEntry}
              {...(onOpenNote ? { onOpenNote } : {})}
            />
          </>
        )
      }
      case 'other':
        return <LibraryDownloadCard entry={liveEntry} reason="unsupported" onDownload={onDownload} />
      default: {
        // Exhaustiveness: a new LibraryPreviewKind reaching here is a COMPILE
        // error (`kind` is no longer `never`). The runtime fallback is the
        // download card rather than nothing, so even a chain-shaped regression
        // shows the reader something real.
        const unhandled: never = kind
        void unhandled
        return <LibraryDownloadCard entry={liveEntry} reason="unsupported" onDownload={onDownload} />
      }
    }
  }

  return (
    <div className="flex h-full min-h-0 flex-col" data-testid="library-preview-pane">
      {/* ONE header row (operator direction, 2026-08-04). Was three: a tall
          identity strip (40px type icon, name, size, modified), a row of
          outline buttons (Download / Rename / Move / Delete), and the
          view/edit/save toolbar inside the body — roughly 130px of chrome
          above a pane that already only gets half the panel's height.

          The four actions were not moved, they were REMOVED: every entry row
          already carries the identical set in its own DotsThree menu
          (LibraryEntryRow), so the strip was a second copy of a menu the user
          had just used to open the file. Size/modified went with it — the list
          row shows both, one click away.

          Close stays. It is the ONLY way to dismiss the pane (LibraryExplorer
          clears selectedEntry from here and from destructive mutations, not
          from a second click on the row), so dropping it would strand an open
          preview. It is an icon like the rest.

          The middle slot is filled by whichever body mounts an editor — see
          previewHeaderSlot for why that is a portal and not lifted state. */}
      <div className="flex h-9 shrink-0 items-center gap-[var(--space-2)] border-b border-[var(--color-border)] bg-[var(--color-surface-1)] px-[var(--space-2)]">
        {backToList && (
          <IconButton
            onClick={onClose}
            aria-label="Back to files"
            title="Back to files"
            data-testid="library-preview-back"
            className="flex h-7 w-7 shrink-0 items-center justify-center rounded transition-colors text-[var(--color-muted)] hover:bg-[var(--color-surface-2)] hover:text-[var(--color-secondary)] pointer-coarse:min-h-[44px] pointer-coarse:min-w-[44px]"
          >
            <ArrowLeft size={15} />
          </IconButton>
        )}
        <p
          className="min-w-0 flex-1 truncate text-[length:var(--type-utility-xs-size)] font-medium text-[var(--color-secondary)]"
          title={liveEntry.name}
          data-testid="library-preview-title"
        >
          {liveEntry.name}
        </p>
        <div ref={setHeaderSlot} className="flex shrink-0 items-center gap-[var(--space-0-5)]" />
        {!backToList && (
          <IconButton
            onClick={onClose}
            aria-label="Close preview"
            title="Close preview"
            data-testid="library-preview-close"
            className="flex h-7 w-7 shrink-0 items-center justify-center rounded transition-colors text-[var(--color-muted)] hover:bg-[var(--color-surface-2)] hover:text-[var(--color-secondary)] disabled:cursor-not-allowed disabled:opacity-40 pointer-coarse:min-h-[44px] pointer-coarse:min-w-[44px]"
          >
            <X size={15} />
          </IconButton>
        )}
      </div>

      {/* FR-007 — the untrusted-content boundary. It lives HERE, in the pane's
          own chrome between the header and the body, for two reasons a banner
          placed next to the frame would not satisfy:
            * outside the frame, so the page cannot draw it, move it or cover
              it — an opaque origin stops a page reading the session, it does
              NOT stop it painting a convincing login prompt inside itself;
            * outside the body's scroll container, so it stays put while the
              rendered page scrolls ("persistent", US-2 AS-4).
          Shown for `html` only: that is the sole kind the BROWSER executes.
          Everything else on this pane is drawn by our own components from
          bytes we parse (D15.1 / FR-017), and marking those "untrusted" would
          teach the reader to ignore the marker where it matters. */}
      {kind === 'html' && <UntrustedContentBoundary />}

      {/* Body — the actual preview/edit surface. */}
      <PreviewHeaderSlotProvider slot={headerSlot}>
        <div className="flex flex-1 min-h-0 flex-col overflow-hidden">{renderBody()}</div>
      </PreviewHeaderSlotProvider>
    </div>
  )
}

function UntrustedContentBoundary() {
  return (
    <div
      role="note"
      aria-label="Untrusted content"
      data-testid="library-preview-untrusted-boundary"
      className="flex shrink-0 items-center gap-[var(--space-2)] border-b border-[var(--color-warning)]/40 bg-[var(--color-warning)]/10 px-[var(--space-2-5)] py-[var(--space-1)]"
    >
      <ShieldWarning size={14} weight="fill" className="shrink-0 text-[var(--color-warning)]" />
      <p className="text-[length:var(--type-caption-size)] leading-snug text-[var(--color-warning)]">
        Untrusted content — Omnipus did not write this page. It runs isolated: it cannot read your
        session or reach the network.
      </p>
    </div>
  )
}

/**
 * R5-SF-1: shown above a text body whose latest read failed while an earlier
 * body is still on screen (TanStack keeps `data` on a failed refetch). A 404
 * means the file is gone, so the text must not pass for the current file;
 * any other failure means the text may be out of date. Stays until the file
 * is read successfully again (the banner has no dismiss and no Retry — see
 * the call site).
 */
function ContentRefreshNotice({ missing }: { missing: boolean }) {
  return (
    <div className="flex shrink-0 px-[var(--space-2-5)] pt-[var(--space-2)]">
      <LibraryErrorBanner
        className="flex-1"
        testId={missing ? 'library-content-missing' : 'library-content-refresh-failed'}
        message={missing
          ? 'This file is no longer in the Library — showing the earlier version.'
          : 'Could not refresh this file — showing the earlier version.'}
      />
    </div>
  )
}

// The HTML body: rendered page by default, source behind Edit (US-1 AS-1/AS-2).
//
// When the file's text is available it reuses LibraryTextPreview — the same
// view/edit/save shell markdown, mermaid and code already use, so Edit gives a
// real editor with the same portalled controls and dirty guard, and "view" is
// the live frame. When it is NOT available (still loading, read failed, too
// large, or not text) the frame renders on its own: the render path never
// depended on those bytes, so losing them must cost Edit and nothing else.
function LibraryHtmlBody({
  workspaceId,
  entry,
  content,
  mintPreviewToken,
  onSaved,
}: {
  workspaceId: string
  entry: LibraryEntry
  content: string | undefined
  mintPreviewToken: MintLibraryPreviewToken | null
  onSaved: (entry: LibraryEntry) => void
}) {
  const frame = <LibraryHtmlFrame workspaceId={workspaceId} entry={entry} mint={mintPreviewToken} />
  if (content === undefined) {
    return <div className="flex flex-1 min-h-0 flex-col overflow-auto">{frame}</div>
  }
  return (
    <LibraryTextPreview
      workspaceId={workspaceId}
      entry={entry}
      content={content}
      editorFilename={entry.name}
      onSaved={onSaved}
      renderView={() => frame}
    />
  )
}

/**
 * Builds the mint request for one file (spec §10.5).
 *
 * A page in a subdirectory is minted as a **bundle** rooted at that directory,
 * because that is the only scope under which its own relative stylesheet,
 * script, font and media resolve (FR-003 / US-1 AS-4) — the token is in the
 * URL, so subresources inherit it by being relative. A page sitting at the
 * work-tree root is minted as a **file**: "bundle" there would mean the whole
 * workspace, which §10.5 forbids outright.
 */
/**
 * Revoke a preview token from teardown (D-110). Fire-and-forget on purpose:
 * this runs when the pane is already gone, so there is no surface left to
 * report a failure on, and a token that could not be revoked still dies at
 * its own 15-minute expiry (FR-003m). Logged so the failure is not silent.
 */
function revokePreviewTokenQuietly(token: string): void {
  void revokeLibraryPreviewToken(token).catch((err: unknown) => {
    console.warn('[library] preview token revoke failed', err)
  })
}

function previewTokenRequestFor(workspaceId: string, path: string): LibraryPreviewTokenRequest {
  const slash = path.lastIndexOf('/')
  if (slash <= 0) {
    return { workspace_id: workspaceId, path, scope: 'file' }
  }
  return {
    workspace_id: workspaceId,
    path: path.slice(0, slash),
    scope: 'bundle',
    entry_path: path.slice(slash + 1),
  }
}

/**
 * The sandboxed frame. Isolation contract, spec §10.3 / §10.6 / FR-005b:
 *
 * `<iframe src>`, NEVER `srcdoc`. `srcdoc` resolves relative URLs against the
 * EMBEDDER, so not one stylesheet, script, font or media file of a bundle
 * would load — and it has no response of its own, so there is nothing to carry
 * the isolation policy the whole control depends on.
 *
 * The three attributes below are defence in depth for the header, not a
 * replacement for it. THE EFFECTIVE SANDBOX IS THE INTERSECTION OF THE
 * ATTRIBUTE AND THE `Content-Security-Policy: sandbox …` DIRECTIVE ON THE
 * RESPONSE — a capability exists only if BOTH grant it, which is the opposite
 * of what "add the token I need" intuition suggests. Adding `allow-same-origin`
 * to one side alone grants nothing; adding it to BOTH hands the page the
 * session cookie and voids the entire measurement this design rests on
 * (§10.3, "the load-bearing omission").
 *
 * `referrerpolicy="no-referrer"` keeps the URL-borne token out of `Referer`
 * (FR-003c). `allow=""` delegates no Permissions-Policy feature — camera,
 * microphone, or whatever is added to that list next.
 */
function LibraryHtmlFrame({
  workspaceId,
  entry,
  mint,
}: {
  workspaceId: string
  entry: LibraryEntry
  mint: MintLibraryPreviewToken | null
}) {
  // UAT D-110 / Codex #11 (2026-09-13): the token this frame is CURRENTLY
  // using, and whether the frame is still mounted. Closing the pane revokes
  // the credential (DELETE /library/preview-token/{token}) instead of leaving
  // it answering 200 until its 15-minute expiry. Two refs rather than state
  // because the cleanup runs after React has stopped rendering this
  // component, and because a mint that resolves AFTER unmount has no render
  // left to land in — it is revoked straight from the query function, which
  // is the only code that still runs at that point. Re-minting via Reload
  // invalidates the previous token server-side (FR-003m), so only the newest
  // one ever needs revoking here.
  const liveTokenRef = useRef<string | null>(null)
  const unmountedRef = useRef(false)
  useEffect(() => {
    // Reset on (re)mount: React StrictMode runs mount → cleanup → mount on
    // one instance in development, and the refs persist across that pair.
    unmountedRef.current = false
    return () => {
      unmountedRef.current = true
      const token = liveTokenRef.current
      liveTokenRef.current = null
      if (token !== null) revokePreviewTokenQuietly(token)
    }
  }, [])

  const tokenQuery = useQuery({
    queryKey: ['library', workspaceId, 'preview-token', entry.path],
    queryFn: async () => {
      // Non-null by `enabled` below; react-query never calls a disabled query.
      const doMint = mint as MintLibraryPreviewToken
      const minted = await doMint(previewTokenRequestFor(workspaceId, entry.path))
      if (unmountedRef.current) {
        // The reader closed the pane while the mint was in flight (D-110's
        // "late mint"): nothing will ever put this token in a frame, so it
        // must not stay live for fifteen minutes on nobody's behalf.
        revokePreviewTokenQuietly(minted.token)
      } else {
        liveTokenRef.current = minted.token
      }
      return minted
    },
    enabled: mint !== null,
    // A token is a one-shot 15-minute credential. `staleTime: Infinity` keeps
    // an ordinary re-render from silently minting a second one (re-minting
    // INVALIDATES the previous token, so a stray refetch would kill the frame
    // that is currently using it); `gcTime: 0` drops it the moment the pane
    // closes. Reload calls refetch(), which bypasses staleTime by design.
    staleTime: Infinity,
    gcTime: 0,
    retry: false,
  })

  const token = tokenQuery.data
  // FR-003m: expiry is announced, not detected. The frame is cross-origin,
  // opaque and sandboxed, so `onload` fires for the gateway's 404 page exactly
  // as it does for the document — the embedder CANNOT tell that the request
  // failed. The only honest signal is the expiry the mint already told us
  // about, and the only honest response is a visible notice plus an explicit
  // Reload. No timer-driven silent reload: that would throw away the reader's
  // scroll position and any in-document state, a decision nobody has made.
  const [expired, setExpired] = useState(false)
  useEffect(() => {
    setExpired(false)
    if (!token) return
    const ms = Math.max(0, token.expires_in_seconds) * 1000
    const timer = setTimeout(() => setExpired(true), ms)
    return () => clearTimeout(timer)
  }, [token])

  if (mint === null) {
    // Production never reaches this branch (PREVIEW_TOKEN_MINTER is always
    // mintLibraryPreviewToken, HP-1 fix) — it only fires when a caller passes
    // `mintPreviewToken={null}` explicitly, e.g. to deliberately disable HTML
    // preview. The copy reflects that: it is a disabled feature, not a
    // missing endpoint (the endpoint has shipped since ADR-067 wave 3).
    return (
      <PreviewUnavailable
        detail="HTML preview is disabled for this file. Rendering it needs the isolated preview endpoint, which is not enabled here."
        testId="library-html-preview-unavailable"
      />
    )
  }
  if (tokenQuery.isLoading) {
    return (
      <div
        className="flex flex-1 items-center justify-center gap-[var(--space-2)] p-[var(--space-3)] text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]"
        data-testid="library-html-preview-loading"
      >
        <SpinnerGap size={16} className="animate-spin" /> Preparing preview…
      </div>
    )
  }
  if (tokenQuery.isError || !token) {
    return (
      <PreviewUnavailable
        detail="Omnipus could not get a preview link for this page, so it cannot be rendered safely."
        testId="library-html-preview-unavailable"
        onRetry={() => void tokenQuery.refetch()}
      />
    )
  }

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-[var(--space-2)]">
      {expired && (
        <div
          role="status"
          data-testid="library-html-preview-expired"
          className="flex shrink-0 items-center gap-[var(--space-2)] rounded-md border border-[var(--color-warning)]/40 bg-[var(--color-warning)]/10 px-[var(--space-2-5)] py-[var(--space-2)]"
        >
          <WarningCircle size={14} weight="fill" className="shrink-0 text-[var(--color-warning)]" />
          <p className="flex-1 text-[length:var(--type-utility-xs-size)] leading-snug text-[var(--color-warning)]">
            This preview link has expired. Anything the page loads from now on will fail.
          </p>
          <Button
            variant="ghost"
            onClick={() => void tokenQuery.refetch()}
            data-testid="library-html-preview-reload"
            className="h-auto shrink-0 rounded px-[var(--space-2)] py-[var(--space-1)] text-[length:var(--type-utility-xs-size)] font-medium text-[var(--color-warning)] hover:bg-[var(--color-warning)]/20 hover:text-[var(--color-warning)]"
          >
            <ArrowClockwise size={12} className="mr-[var(--space-1)] inline" />
            Reload
          </Button>
        </div>
      )}
      {/* The height is explicit because this frame is often rendered inside
          LibraryTextPreview's view body — a padded, auto-height block in a
          file this component does not own — where a percentage height would
          collapse an iframe to its 150px intrinsic default. */}
      <iframe
        key={token.token}
        src={token.url}
        title={`Preview of ${entry.name}`}
        data-testid="library-html-preview-frame"
        sandbox="allow-scripts"
        referrerPolicy="no-referrer"
        allow=""
        className="h-[70vh] min-h-[20rem] w-full shrink-0 rounded-md border border-[var(--color-border)] bg-[var(--color-surface-paper)]"
      />
    </div>
  )
}

function PreviewUnavailable({
  detail,
  testId,
  onRetry,
}: {
  detail: string
  testId: string
  onRetry?: () => void
}) {
  return (
    <div
      role="alert"
      data-testid={testId}
      className="flex flex-1 min-h-0 flex-col items-center justify-center gap-[var(--space-2-5)] overflow-auto p-[var(--space-5)] text-center"
    >
      <WarningCircle size={28} weight="fill" className="text-[var(--color-warning)]" />
      <p className="text-[length:var(--type-body-compact-size)] font-medium text-[var(--color-secondary)]">Preview unavailable</p>
      <p className="max-w-sm text-[length:var(--type-utility-xs-size)] leading-relaxed text-[var(--color-muted)]">{detail}</p>
      {onRetry && (
        <Button
          variant="outline"
          onClick={onRetry}
          data-testid="library-html-preview-retry"
          className="h-auto rounded px-[var(--space-2-5)] py-[var(--space-1)] text-[length:var(--type-utility-xs-size)] font-[var(--font-weight-regular)]"
        >
          Try again
        </Button>
      )}
    </div>
  )
}

// Split out so the "honour is_text/too_large" branch reads as one clear
// decision rather than nesting inside the parent's already-busy render body.
function LibraryTextBody({
  workspaceId,
  entry,
  kind,
  content,
  onDownload,
  onSaved,
  onOpenNote,
}: {
  workspaceId: string
  entry: LibraryEntry
  kind: 'markdown' | 'mermaid' | 'text'
  content: { content?: string; is_text: boolean; too_large: boolean }
  onDownload: (entry: LibraryEntry) => void
  onSaved: (entry: LibraryEntry) => void
  onOpenNote?: (workspacePath: string) => void
}) {
  if (content.too_large) {
    return <LibraryDownloadCard entry={entry} reason="too_large" onDownload={onDownload} />
  }
  if (!content.is_text || content.content === undefined) {
    return <LibraryDownloadCard entry={entry} reason="binary" onDownload={onDownload} />
  }
  const text = content.content
  if (kind === 'markdown') {
    return (
      <LibraryMarkdownPreview
        workspaceId={workspaceId}
        entry={entry}
        content={text}
        onSaved={onSaved}
        {...(onOpenNote ? { onOpenNote } : {})}
      />
    )
  }
  if (kind === 'mermaid') {
    return <LibraryMermaidPreview workspaceId={workspaceId} entry={entry} content={text} onSaved={onSaved} />
  }
  return <LibraryCodePreview workspaceId={workspaceId} entry={entry} content={text} onSaved={onSaved} />
}
