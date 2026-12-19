// MarkAsk — the mark-and-ask layer of an Office preview (#2054 stage 4,
// part-stage4.md M-1 … M-13). One per open Office file. It owns:
//
// - the "Mark & ask" control in the preview header row (PreviewHeaderPortal),
//   shown only when the edition gate passes (markAskGate.ts, M-1) and only
//   for docx/xlsx/pptx (M-2);
// - marking: Word and PowerPoint mark inside the render frame (markHost.ts,
//   told to start and stop over markBridge.ts); Excel marks with the viewer's
//   own selection, which its wrapper passes in as `excelSelection`;
// - the polite live region that announces each mark (M-13);
// - the composer (MarkAskComposer) and the send (submitMarkAsk.ts, M-7).
//
// Closing the pane or switching files unmounts this layer: marking stops and
// an in-flight send is aborted (M-12). There is no preview token in this
// design (static host page, Chief Architect ruling), so no expiry case.
//
// No picture (founder, Q136, 3 Dec 10:54Z): the ask is text only — file,
// place, a context line where it helps (Word: text around the selection;
// PowerPoint: the shape's name), the marked content as text (Excel: the cell
// values; PowerPoint: the shape's text; Word: the place line quotes it) and
// the request (Chief Architect, 3 Dec 10:59Z).
//
// Renders into the nearest positioned ancestor (the composer is anchored to
// its bottom, like the annotate popover).

import { useCallback, useEffect, useRef, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { Crosshair } from '@phosphor-icons/react'
import { IconButton } from '@/components/ui/icon-button'
import type { LibraryEntry } from '@/lib/api'
import { useSessionStore } from '@/store/session'
import { PreviewHeaderPortal } from '../preview/previewHeaderSlot'
import { useMarkAskEnabled } from './markAskGate'
import { MARK_BRIDGE_SOURCE, parseHostMarkMessage, type ParentMarkMessage } from './markBridge'
import { capMarkedContent, formatExcelContent, formatExcelPlace, formatPptxContext, formatPptxPlace, formatWordContext, formatWordPlace } from './place'
import { EXCEL_TOO_LARGE_MESSAGE, WORD_TOO_LONG_MESSAGE, isExcelSelectionTooLarge, isWordSelectionTooLong } from './limits'
import { MarkAskComposer } from './MarkAskComposer'
import { MarkAskDriftError, submitMarkAsk } from './submitMarkAsk'

export type MarkAskFormat = 'docx' | 'xlsx' | 'pptx'

export interface MarkAskProps {
  workspaceId: string
  entry: LibraryEntry
  format: MarkAskFormat
  /** Word / PowerPoint: true once the render frame has drawn the document. */
  frameReady?: boolean
  /** Word / PowerPoint: reads the render frame's window. A getter, never the
   *  Window itself as a prop: the frame is cross-origin (opaque), and React's
   *  development prop diff reads `$$typeof` on object props, which throws on
   *  a cross-origin Window and breaks the render. */
  getFrameWindow?: () => Window | null
  /** Excel: the viewer's current selection (onSelectionChange) and the
   *  displayed values of its cells, row by row (the marked content sent as
   *  text; Chief Architect, Q136). Keep `values` stable per selection. */
  excelSelection?: { sheet: string; range: string; values?: ReadonlyArray<ReadonlyArray<string>> } | null
}

export const MARK_ASK_HINT: Record<MarkAskFormat, string> = {
  docx: 'Select the text you want to ask about.',
  pptx: 'Click a shape on a slide to mark it.',
  xlsx: 'Select the cells you want to ask about.',
}
export const NO_SHAPE_HINT = 'There is no shape there. Click a shape to mark it.'

interface Mark {
  place: string
  /** Context line sent with the place ('' = none). */
  context: string
  /** The marked content as text ('' = none). */
  content: string
  /** Set when the mark is over a limit (M-10): shown, never sent. */
  limit: string | null
}

type SendState =
  | { phase: 'idle' }
  | { phase: 'sending' }
  | { phase: 'failed'; message: string; drift: boolean }

function sessionTitle(queryClient: ReturnType<typeof useQueryClient>, sessionId: string): string {
  const sessions = queryClient.getQueryData<Array<{ id: string; title?: string }>>(['sessions'])
  const title = Array.isArray(sessions) ? sessions.find((s) => s.id === sessionId)?.title?.trim() : undefined
  return title ? `“${title}”` : 'the open chat'
}

export function MarkAsk({ workspaceId, entry, format, frameReady: frameDrawn = false, getFrameWindow, excelSelection = null }: MarkAskProps) {
  const enabled = useMarkAskEnabled()
  const queryClient = useQueryClient()
  const [marking, setMarking] = useState(false)
  const [mark, setMark] = useState<Mark | null>(null)
  const [hint, setHint] = useState<string | null>(null)
  const [send, setSend] = useState<SendState>({ phase: 'idle' })
  const [notice, setNotice] = useState<string | null>(null)
  const [announcement, setAnnouncement] = useState('')
  const abortRef = useRef<AbortController | null>(null)
  const triggerRef = useRef<HTMLButtonElement>(null)
  const getFrameWindowRef = useRef(getFrameWindow)
  useEffect(() => {
    getFrameWindowRef.current = getFrameWindow
  })
  const hasFrame = format !== 'xlsx' && frameDrawn

  const postToFrame = useCallback(
    (type: ParentMarkMessage['type']) => {
      // The frame's origin is opaque and cannot be named; the receiver is
      // the frame element of this preview (stage-1 posture).
      getFrameWindowRef.current?.()?.postMessage({ source: MARK_BRIDGE_SOURCE, type } satisfies ParentMarkMessage, '*')
    },
    [],
  )

  const takeMark = useCallback((place: string, context: string, content: string, limit: string | null) => {
    setMark({ place, context, content, limit })
    setHint(null)
    setSend({ phase: 'idle' })
    setAnnouncement(limit ? `${limit}` : `Marked: ${place}`)
  }, [])

  const stopMarking = useCallback(
    (returnFocus: boolean) => {
      abortRef.current?.abort()
      abortRef.current = null
      setMarking(false)
      setMark(null)
      setHint(null)
      setSend({ phase: 'idle' })
      if (format !== 'xlsx') postToFrame('mark-stop')
      if (returnFocus) triggerRef.current?.focus()
    },
    [format, postToFrame],
  )

  // A new file (or a new version of it) starts clean; unmount aborts (M-12).
  useEffect(() => {
    return () => {
      abortRef.current?.abort()
      abortRef.current = null
      setMarking(false)
      setMark(null)
      setHint(null)
      setSend({ phase: 'idle' })
      setNotice(null)
    }
  }, [entry.path, entry.modified_at])

  // Word / PowerPoint: marks reported by the render host.
  useEffect(() => {
    if (!marking || !hasFrame) return
    const onMessage = (event: MessageEvent) => {
      const frameWindow = getFrameWindowRef.current?.() ?? null
      if (!frameWindow || event.source !== frameWindow) return
      const message = parseHostMarkMessage(event.data)
      if (!message) return
      if (message.type === 'no-shape') {
        setHint(NO_SHAPE_HINT)
      } else if (message.type === 'marked-shape') {
        takeMark(formatPptxPlace(message.slide, message.shapeId), formatPptxContext(message.name), capMarkedContent(message.text), null)
      } else {
        const tooLong = isWordSelectionTooLong(message.length)
        takeMark(formatWordPlace(message.text), formatWordContext(message.before, message.text, message.after), '', tooLong ? WORD_TOO_LONG_MESSAGE : null)
      }
    }
    window.addEventListener('message', onMessage)
    return () => window.removeEventListener('message', onMessage)
  }, [marking, hasFrame, takeMark])

  // Excel: the viewer's selection is the mark; a new selection replaces it.
  const sheet = excelSelection?.sheet
  const range = excelSelection?.range
  const values = excelSelection?.values
  useEffect(() => {
    if (!marking || format !== 'xlsx' || sheet === undefined || range === undefined) return
    const tooLarge = isExcelSelectionTooLarge(range)
    takeMark(formatExcelPlace(sheet, range), '', !tooLarge && values ? formatExcelContent(values) : '', tooLarge ? EXCEL_TOO_LARGE_MESSAGE : null)
  }, [marking, format, sheet, range, values, takeMark])

  // The frame went away (reload, Try again): marking cannot continue there.
  useEffect(() => {
    if (format !== 'xlsx' && !frameDrawn && marking) stopMarking(false)
  }, [format, frameDrawn, marking, stopMarking])

  if (!enabled) return null
  const frameReady = format === 'xlsx' || frameDrawn

  const toggle = () => {
    if (marking) {
      stopMarking(false)
      return
    }
    setNotice(null)
    setMarking(true)
    setHint(MARK_ASK_HINT[format])
    if (format !== 'xlsx') postToFrame('mark-start')
  }

  const onSubmit = async ({ place, request }: { place: string; request: string }) => {
    if (!mark || mark.limit) return
    const { activeSessionId, activeAgentId } = useSessionStore.getState()
    const sessionId = activeSessionId ?? ''
    const controller = new AbortController()
    abortRef.current = controller
    setSend({ phase: 'sending' })
    try {
      await submitMarkAsk({ entry, place, context: mark.context || undefined, content: mark.content || undefined, request, sessionId, agentId: activeAgentId ?? '', workspaceId, signal: controller.signal })
      if (controller.signal.aborted) return
      abortRef.current = null
      const sentTo = `Sent to ${sessionTitle(queryClient, sessionId)}.`
      stopMarking(true)
      setNotice(sentTo)
      setAnnouncement(sentTo)
    } catch (err) {
      if (controller.signal.aborted) return
      abortRef.current = null
      const message = err instanceof Error && err.message ? err.message : 'The ask could not be sent. Try again.'
      setSend({ phase: 'failed', message, drift: err instanceof MarkAskDriftError })
      setAnnouncement(message)
    }
  }

  const refresh = () => {
    // The listing refetch brings the new size/modified_at; the preview reloads
    // for the new version and this layer starts clean (the effect above). A
    // file that is gone leaves the listing and the pane closes.
    stopMarking(false)
    void queryClient.invalidateQueries({ queryKey: ['library', workspaceId, 'entries'] })
  }

  const failed = send.phase === 'failed' ? send : null
  const statusLine = marking && !mark ? hint : notice

  return (
    <>
      <PreviewHeaderPortal>
        <IconButton
          ref={triggerRef}
          onClick={toggle}
          disabled={!frameReady}
          aria-pressed={marking}
          aria-label={marking ? 'Stop marking' : 'Mark & ask'}
          title={marking ? 'Stop marking' : 'Mark an area and ask the agent to change it'}
          data-testid="mark-ask-toggle"
          className={`flex h-7 w-7 shrink-0 items-center justify-center rounded transition-colors hover:bg-[var(--color-surface-2)] hover:text-[var(--color-secondary)] disabled:cursor-not-allowed disabled:opacity-40 pointer-coarse:min-h-[44px] pointer-coarse:min-w-[44px] ${marking ? 'bg-[var(--color-surface-2)] text-[var(--color-accent)]' : 'text-[var(--color-muted)]'}`}
        >
          <Crosshair size={15} />
        </IconButton>
      </PreviewHeaderPortal>

      <p aria-live="polite" className="sr-only" data-testid="mark-ask-announcer">
        {announcement}
      </p>

      {statusLine && !mark && (
        <p
          role="status"
          data-testid="mark-ask-status"
          className="absolute inset-x-0 bottom-0 z-20 border-t border-[var(--color-border)] bg-[var(--color-surface-1)] px-[var(--space-2-5)] py-[var(--space-2)] text-[length:var(--type-utility-xs-size)] text-[var(--color-secondary)]"
        >
          {statusLine}
        </p>
      )}

      {marking && mark && (
        <MarkAskComposer
          place={mark.place}
          context={mark.context}
          content={mark.content}
          sending={send.phase === 'sending'}
          blocked={mark.limit !== null}
          error={mark.limit ?? failed?.message ?? null}
          onCancel={() => stopMarking(true)}
          onSubmit={(draft) => void onSubmit(draft)}
          onRefresh={failed?.drift ? refresh : undefined}
        />
      )}
    </>
  )
}
