// browserAnnotate — orchestrates the annotate-a-region-and-discuss submit
// flow (ADR-039 D-B1/B2/B3): upload the cropped-region image, best-effort
// enrich the comment with the element text/tag at that point, then send the
// image+comment to the agent over the EXISTING upload → media:// →
// resolveMediaRefs → provider-vision pipeline (zero new agent/vision code).
//
// Deliberately a plain function (not inline in BrowserLiveView) so the
// upload/inspect/send sequencing — including the best-effort inspect
// fallback — is unit-testable without mounting a component or touching
// canvas/Image (which jsdom cannot rasterise; see media-actions.test.ts).
//
// BrowserLivePanel is mounted OUTSIDE the AssistantRuntimeProvider (see
// AppShell.tsx), so `composerRuntime.addAttachment()` is not reachable from
// here — this calls `uploadFiles` itself and hands the uploaded image to the
// send pipeline (src/lib/bound-send.ts), without needing the runtime.

import { uploadFiles, inspectBrowserElement } from '@/lib/api'
import { mediaRefURL } from '@/lib/library-attachment'
import { modelChoiceNow, sendToChat } from '@/lib/bound-send'
import { useChatStore } from '@/store/chat'
import { useDraftStore } from '@/store/chat/drafts'
import { loadedSessionWorkspaceId } from '@/store/chat/slices/outbound-lifecycle'
import { useSessionStore } from '@/store/session'
import { useWorkspacesStore } from '@/store/workspacesStore'

export interface SubmitAnnotationParams { // not-wire-format: local params for the annotate-submit orchestration, never serialized across the gateway/SPA boundary
  /** User's typed comment. Must be non-empty (caller validates before calling). */
  comment: string
  /** The cropped-region PNG, already built by the caller (canvas.toBlob → File). */
  file: File
  /** Device (CSS) pixel point — center of the annotated region — for the best-effort inspect call (ADR-039 D-B3). */
  point: { x: number; y: number } | null
  /** Recheck the original presented source across upload and inspection waits. */
  isPointCurrent?: () => boolean
  /** The live-browser panel's PINNED session/agent (BrowserLiveView's own
   *  props) — NOT re-read from useSessionStore, which reflects whatever
   *  chat is CURRENTLY active and may have changed since the panel was
   *  opened. Passed explicitly so the upload + inspect calls always target
   *  the browser being annotated. */
  sessionId: string
  agentId: string
}

/** Thrown when a send is attempted while the target session already has a
 *  turn streaming — `useChatStore.sendMessage` silently no-ops in that case
 *  (banner only, no send), so this must be checked BEFORE uploading/sending
 *  rather than letting the image upload and the message vanish together. */
export class AnnotationBusyError extends Error {}

function isForeground(sessionId: string): boolean {
  return useSessionStore.getState().activeSessionId === sessionId
}

/**
 * Whether the PANEL session has a turn running (spec 4.6.1, F11): its own
 * bucket, and the foreground flags only when the panel session is the one in
 * the foreground. Activity in an unrelated foreground chat never blocks it.
 */
function panelSessionBusy(sessionId: string): boolean {
  const chat = useChatStore.getState()
  if (chat.sessionsById[sessionId]?.isStreaming) return true
  return isForeground(sessionId) && chat.isStreaming
}

/**
 * The PANEL session's own workspace (spec 4.6.1, 4.3.7), never the ambient
 * one of another chat: its loaded metadata, else the workspace its new-chat
 * key was created in, else the active workspace only when the panel session
 * is the foreground chat. Unknown: no workspace, so the upload is routed by
 * the chat alone.
 */
function panelSessionWorkspaceId(sessionId: string): string | null {
  const loaded = loadedSessionWorkspaceId(sessionId)
  if (loaded !== undefined) return loaded
  const { keyBySession, newChats } = useDraftStore.getState()
  const key = keyBySession[sessionId]
  const created = key ? newChats[key] : undefined
  if (created) return created.workspaceId
  return isForeground(sessionId) ? useWorkspacesStore.getState().activeWorkspaceId ?? null : null
}

/**
 * Uploads the annotation image, sends it (+ the comment) to the agent via
 * `sessionId`/`agentId` — the live-browser panel's pinned pair, passed by
 * the caller (BrowserLiveView already has them as props) rather than
 * re-read from useSessionStore — best-effort enriching the comment with
 * the inspected element's tag/text first.
 *
 * #1428 step 2 (spec 4.6.1): the message is bound to that pinned session
 * through the send pipeline (bound-send.ts::sendToChat), so a chat switch
 * during the upload or inspection neither retargets nor refuses it.
 *
 * Also refuses (throws AnnotationBusyError) when the target session already
 * has a turn in flight — sendMessage would otherwise silently no-op (banner
 * only) after the image has already been uploaded, producing a false
 * "Annotation sent" success.
 *
 * Throws if `sessionId`/`agentId` are empty — callers must surface that to
 * the user.
 */
export async function submitAnnotation({ comment, file, point, isPointCurrent, sessionId, agentId }: SubmitAnnotationParams): Promise<void> {
  if (!sessionId || !agentId) {
    throw new Error('No active chat session — open a chat before sending an annotation.')
  }
  if (panelSessionBusy(sessionId)) {
    throw new AnnotationBusyError('The agent is busy — wait for it to finish, then send.')
  }
  // #1428 step 2 (spec 4.6.1): the panel session, its agent, its workspace and
  // the model are frozen at submit, before the upload.
  const workspaceId = panelSessionWorkspaceId(sessionId)
  const model = modelChoiceNow(sessionId)

  // No client-side vision pre-send warning here (ADR-068 T068-05): the SPA's
  // only model-capability source is the registry-fed catalog
  // (fetchProvidersCatalog → CatalogModel.input_modalities); the pre-send
  // check is re-added on that source in a later B5 task. The reactive
  // server-side explanation (loop_media.go) is the backstop meanwhile.

  const uploadResult = await uploadFiles(sessionId, [file], workspaceId ?? undefined)
  const uploaded = uploadResult.files[0]
  if (!uploaded?.ref) {
    throw new Error('Upload failed — no media reference was returned.')
  }

  // Best-effort element enrichment (D-B3): a failure here — network error,
  // cross-origin frame, detached node, timeout, or a plain ok:false result —
  // must never block delivering the image + comment. Only a genuinely
  // resolved element with non-empty text contributes the extra context
  // clause folded into the framing note below.
  let autoContext = ''
  try {
    const inspectResult = point && (!isPointCurrent || isPointCurrent()) ? await inspectBrowserElement({
      session_id: sessionId,
      agent_id: agentId,
      x: point.x,
      y: point.y,
    }) : null
    if (inspectResult?.ok && (!isPointCurrent || isPointCurrent())) {
      const tag = inspectResult.tag?.trim()
      const text = inspectResult.text?.trim()
      if (text) {
        // UAT finding: the previous raw `Element: h1 — <text>` suffix read as
        // authoritative — the agent quoted the whole label (prefix included) as
        // "the exact text in the region" instead of reading the image. Framed
        // explicitly as auto-detected *context* below, folded into the SAME
        // framing block as every send (see the blank-region note below)
        // rather than its own separate bracket, and capped in length so a
        // large element doesn't dump a wall of text into the chat comment.
        const snippet = text.length > 280 ? `${text.slice(0, 280)}…` : text
        autoContext = ` Auto-detected context for this region${tag ? ` (<${tag}>)` : ''}: "${snippet}".`
      }
    }
  } catch (err) {
    // Best-effort — proceed with the image + comment alone, but trace it so
    // a systemic failure (e.g. contract drift on BrowserInspectRequest/
    // Response) doesn't degrade silently with zero diagnostic signal.
    console.debug('[browser] inspect enrichment failed:', err)
  }

  // UAT finding (Tester 2, blank-region false negative): a low-content crop
  // (a mostly-blank background/whitespace region) paired with a short
  // comment and no auto-detected element text left the model with nothing
  // but a bare image attachment — it sometimes replied "I don't see an
  // attached image" instead of describing the (genuinely sparse) region.
  // Every send now carries this short, constant framing note — appended
  // AFTER the user's own comment (never prepended/rewritten) — telling the
  // model an image WAS sent, IS a cropped screenshot region, and MAY be
  // mostly blank on purpose, so it should describe what it actually sees
  // rather than deny the attachment.
  //
  // Backend-investigation fix (live gateway-log proof, 2026-07-28): the
  // server can reject/strip the image before it ever reaches the model
  // (loop.go's outcome_fallback downgrade path logs "provider rejected
  // media input — retrying with downgraded media block") and replaces it
  // with its own honest "[attachment unavailable: ...]" marker
  // (media_downgrade.go). The client sends this note at upload time and
  // genuinely cannot know whether the image will survive that later,
  // server-side step — so the note must NOT assert the image arrived (the
  // old wording's "The attached image is the source of truth" was false
  // whenever the server had to strip it, and directly contradicted the
  // server's own marker in the very same message, producing a confused
  // model response). The wording below stays true in BOTH outcomes: it
  // only claims an image was sent, and defers to whichever signal the
  // model actually observes (the image itself, or the server's
  // unavailable-attachment note) rather than predicting which one wins.
  const finalComment = `${comment}\n\n[This is a cropped screenshot region from the live browser — it may be mostly blank.${autoContext} An image was sent with this message. If you can see it, treat it as the source of truth and describe exactly what you see rather than saying no image was attached. If instead this message contains a note that the attachment is unavailable, trust that note instead.]`

  // #1428 step 2 (spec 4.6.1): a non-navigation path. The message is bound to
  // the panel session captured above, so switching chats during the upload or
  // inspection never retargets or refuses it.
  //
  // D16 fix: the preview URL is built from the returned media ref
  // (mediaRefURL), not a hardcoded `/api/v1/uploads/${sessionId}/...` string:
  // a workspace-scoped upload returns a `media://workspace/<ws>/<id>` ref that
  // the legacy uploads route cannot serve.
  await sendToChat('Browser annotation', {
    text: finalComment,
    sessionId,
    agentId,
    workspaceId,
    model,
    files: [{ kind: 'uploaded', id: uploaded.ref, ref: uploaded.ref, workspaceId, name: file.name, mime: uploaded.content_type ?? file.type, previewUrl: mediaRefURL(uploaded.ref) }],
  })
}
