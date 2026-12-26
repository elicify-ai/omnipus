// A refused send gives the text and attachments back without overwriting
// newer typing (#1839).
//
// Scenario: the send starts and the composer is emptied at once; the file
// upload is still running when the workspace-entry gate closes; the upload
// then finishes and the send is refused. The refused submission must come back
// into the draft: its text merged in front of anything typed meanwhile, and its
// file as the same uploaded record (id, reference, workspace and name).
//
// The order is the test: the upload mock signals the moment it is entered and
// then stays unresolved until the test releases it, so the gate closes while
// the upload is verifiably pending. No timer orders the steps; the only
// macro-task drain is settle(), which lets an already released chain finish
// and asserts nothing.
//
// Store-level scope: real stores and the real bound-send pipeline; only the
// socket sender and the upload call are replaced.
import { act } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import * as api from '@/lib/api'
import { submitDraft } from '@/lib/bound-send'
import { queryClient } from '@/lib/queryClient'
import type { WsConnection } from '@/lib/ws'
import { useChatStore } from '@/store/chat'
import { addDraftFiles, getDraft, setDraftText, useDraftStore } from '@/store/chat/drafts'
import { useConnectionStore } from '@/store/connection'
import { useSessionStore } from '@/store/session'
import { blockSendForWorkspaceEntry } from '@/store/session/workspaceSendGate'
import { useUiStore } from '@/store/ui'
import { useWorkspacesStore } from '@/store/workspacesStore'

vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  uploadFiles: vi.fn(),
}))

const DOCX = 'application/vnd.openxmlformats-officedocument.wordprocessingml.document'

function resetStores() {
  act(() => {
    useWorkspacesStore.setState(useWorkspacesStore.getInitialState(), true)
    useSessionStore.setState({
      ...useSessionStore.getInitialState(), activeSessionId: null, activeAgentId: 'mia', sessionByWorkspace: {},
    }, true)
    // Fresh containers: the shared initial state's own objects must not carry a previous test's chat bucket.
    useChatStore.setState({ ...useChatStore.getInitialState(), sessionsById: {}, abandonedFirstSendIds: [], pendingDrainQueue: [], outboundQueue: [] }, true)
    useConnectionStore.setState(useConnectionStore.getInitialState(), true)
    useUiStore.setState(useUiStore.getInitialState(), true)
    localStorage.clear()
    sessionStorage.clear()
  })
  queryClient.clear()
}
beforeEach(resetStores)
afterEach(resetStores)

/** Drain the async bound-send pipeline after a hand-released upload (real timers, macrotask turns).
 *  Ordering NEVER waits on this: every ordering fact is asserted from deferred-promise state before it runs. */
const settle = () => act(async () => {
  await new Promise((resolve) => setTimeout(resolve, 0))
  await new Promise((resolve) => setTimeout(resolve, 0))
})

type Sent = { type?: string; content?: string; session_id?: string; client_message_id?: string }
const messageFrames = (sender: { send: ReturnType<typeof vi.fn> }) =>
  sender.send.mock.calls.map(([frame]) => frame as Sent).filter((frame) => frame.type === 'message')
const held = () => [...useChatStore.getState().pendingDrainQueue, ...useChatStore.getState().outboundQueue]

function connect() {
  const sender = { send: vi.fn<WsConnection['send']>().mockReturnValue(true) }
  act(() => {
    useConnectionStore.getState().setConnection(sender as unknown as WsConnection)
    useConnectionStore.getState().setConnected(true)
  })
  return sender
}

/**
 * A hand-held upload at the @/lib/api edge: the mock resolves `entered` the
 * moment the pipeline calls it (the deterministic entry signal), then returns
 * an upload promise that stays pending until `releaseUpload` is called —
 * `releaseCalled` reports whether that has happened.
 */
function deferredUpload() {
  // vi.fn() keeps call history across tests; reset so "entered exactly once"
  // counts only this test's submission (fixture hygiene, not an oracle change).
  vi.mocked(api.uploadFiles).mockReset()
  let releaseUpload!: (result: unknown) => void
  let released = false
  const uploadPromise = new Promise((resolve) => {
    releaseUpload = (result: unknown) => { released = true; resolve(result) }
  })
  let enterUpload!: () => void
  const entered = new Promise<void>((resolve) => { enterUpload = resolve })
  vi.mocked(api.uploadFiles).mockImplementation(() => {
    enterUpload()
    return uploadPromise as never
  })
  return { entered, releaseUpload, releaseCalled: () => released }
}

const UPLOAD_RESULT = { files: [{ name: 'report.docx', path: 'uploads/sess-1839/report.docx', size: 1, content_type: DOCX, ref: 'media://r1839' }] }

describe('#1839 the gate closes while the upload is entered and still unresolved', () => {
  it('the refused send gives the text and attachment back, records Unsent, and sends nothing', async () => {
    const sender = connect()
    const upload = deferredUpload()
    const theFile = new File(['x'], 'report.docx', { type: DOCX })

    // 1. Text and file staged, gate open, submit.
    act(() => {
      useWorkspacesStore.setState({ activeWorkspaceId: 'ws-1839' })
      useSessionStore.setState({ activeSessionId: 'sess-1839', activeAgentId: 'mia' })
      setDraftText('sess-1839', 'read the attached file')
      addDraftFiles('sess-1839', [theFile])
    })
    // Capture: the staged attachment's own draft record — the local
    // arm holds the File itself, and its id is what the uploaded record that
    // comes back must carry.
    const staged = getDraft('sess-1839').files[0]
    expect(staged?.kind, 'fixture: the staged attachment is a local file record').toBe('local')
    expect(staged?.kind === 'local' ? staged.file : undefined, 'fixture: that record holds exactly the staged File').toBe(theFile)
    const stagedId = staged?.kind === 'local' ? staged.id : undefined
    expect(blockSendForWorkspaceEntry('send'), 'fixture: the gate is open at submit').toBe(false)
    let accepted = false
    act(() => { accepted = submitDraft('Composer Send') })
    expect(accepted, 'fixture: the submit was accepted').toBe(true)

    // 2. THE BARRIER: wait until the mock upload has actually been ENTERED,
    //    then prove the state the issue names: upload still pending, draft
    //    already emptied, nothing on the wire, no refusal yet. (Awaiting the
    //    entry promise is deterministic — no timer decides when the upload
    //    starts; the pipeline itself does, and says so through the signal.)
    await upload.entered
    expect(vi.mocked(api.uploadFiles).mock.calls, '#1839 barrier: the upload was entered exactly once').toHaveLength(1)
    expect(vi.mocked(api.uploadFiles).mock.calls[0]?.[0], '#1839 barrier: it uploads to the submitted chat').toBe('sess-1839')
    expect(vi.mocked(api.uploadFiles).mock.calls[0]?.[1]?.[0], '#1839 barrier: it uploads the staged file itself').toBe(theFile)
    expect(vi.mocked(api.uploadFiles).mock.calls[0]?.[2], '#1839 barrier: it uploads to the frozen workspace').toBe('ws-1839')
    expect(upload.releaseCalled(), '#1839 barrier: the upload is still unresolved').toBe(false)
    expect(getDraft('sess-1839').text, '#1839 barrier: the draft was already emptied at submit').toBe('')
    expect(getDraft('sess-1839').files, '#1839 barrier: the staged file left the draft at submit').toStrictEqual([])
    expect(messageFrames(sender), '#1839 barrier: nothing went on the wire while the upload runs').toStrictEqual([])
    expect(useUiStore.getState().toasts, '#1839 barrier: no refusal fired while the gate was open').toStrictEqual([])

    // 3. The gate closes (workspace entry blocked) — while the upload is pending.
    act(() => { useSessionStore.setState({ resolvingSessionForWorkspace: { 'ws-1839': true } }) })

    // 4./5. No newer input in this variant; the upload finishes.
    await act(async () => { upload.releaseUpload(UPLOAD_RESULT); await settle() })

    // 6. ORACLE (issue Expected): the refusal gives text and attachment back …
    expect(useUiStore.getState().toasts.map((toast) => toast.message), '#1839: the gate refused with its own warning').toContain('Restoring your conversation…')
    const draft = getDraft('sess-1839')
    expect(draft.text, '#1839: the text is given back').toBe('read the attached file')
    expect(draft.files, '#1839: the attachment is given back, exactly one record').toHaveLength(1)
    expect(draft.files[0]?.kind, '#1839: the upload finished before the refusal, so the attachment comes back as its uploaded record').toBe('uploaded')
    const restoredRecord = draft.files[0]
    // the identity fields are asserted each on its
    // own line, before the whole-record assertion below, so a wrong-field
    // mutant dies at its own assertion and never at the kind assertion above.
    expect(restoredRecord?.kind === 'uploaded' ? restoredRecord.id : undefined,
      '#1839: the returned record carries the staged draft-file id').toBe(stagedId)
    expect(restoredRecord?.kind === 'uploaded' ? restoredRecord.ref : undefined,
      '#1839: the returned record carries the released upload\'s media ref').toBe('media://r1839')
    expect(restoredRecord?.kind === 'uploaded' ? restoredRecord.workspaceId : undefined,
      '#1839: the returned record carries the owning workspace frozen at capture').toBe('ws-1839')
    expect(restoredRecord?.kind === 'uploaded' ? restoredRecord.name : undefined,
      '#1839: the returned record carries the uploaded name').toBe('report.docx')
    expect(restoredRecord?.kind === 'uploaded' ? {
      id: restoredRecord.id,                   // the staged draft-file's id, carried onto the upload record
      ref: restoredRecord.ref,                 // the known upload-result reference
      name: restoredRecord.name,
      workspaceId: restoredRecord.workspaceId, // the owning workspace frozen at capture
    } : undefined,
      '#1839: the returned record is the uploaded form OF the staged file — its draft id, the released upload\'s media ref, the owning workspace and the name')
      .toStrictEqual({ id: stagedId, ref: 'media://r1839', workspaceId: 'ws-1839', name: 'report.docx' })
    expect(useDraftStore.getState().unsent.some((item) => {
      const record = item.files[0]
      return item.kind === 'not_sent' && item.text === 'read the attached file' && item.files.length === 1
        && record?.kind === 'uploaded' && record.id === stagedId && record.ref === 'media://r1839'
    }),
      '#1839: an Unsent record keeps the refused send — with the same uploaded attachment record').toBe(true)
    expect(messageFrames(sender), '#1839: nothing was sent').toStrictEqual([])
    const bucket = useChatStore.getState().sessionsById['sess-1839']
    expect(bucket ? bucket.messageOrder : [], '#1839: no bubble was created').toStrictEqual([])
    expect(held(), '#1839: nothing parked in the queues either').toStrictEqual([])
  })

  it('keeps newer input typed after the gate closed; the refused text is restored first', async () => {
    const sender = connect()
    const upload = deferredUpload()
    const theFile = new File(['x'], 'report.docx', { type: DOCX })

    // 1. Text and file staged, gate open, submit.
    act(() => {
      useWorkspacesStore.setState({ activeWorkspaceId: 'ws-1839' })
      useSessionStore.setState({ activeSessionId: 'sess-1839', activeAgentId: 'mia' })
      setDraftText('sess-1839', 'read the attached file')
      addDraftFiles('sess-1839', [theFile])
    })
    // Capture: the staged attachment's own draft record — the local
    // arm holds the File itself, and its id is what the uploaded record that
    // comes back must carry.
    const staged = getDraft('sess-1839').files[0]
    expect(staged?.kind, 'fixture: the staged attachment is a local file record').toBe('local')
    expect(staged?.kind === 'local' ? staged.file : undefined, 'fixture: that record holds exactly the staged File').toBe(theFile)
    const stagedId = staged?.kind === 'local' ? staged.id : undefined
    expect(blockSendForWorkspaceEntry('send'), 'fixture: the gate is open at submit').toBe(false)
    let accepted = false
    act(() => { accepted = submitDraft('Composer Send') })
    expect(accepted, 'fixture: the submit was accepted').toBe(true)

    // 2. THE BARRIER: upload entered and still unresolved before anything else happens.
    await upload.entered
    expect(vi.mocked(api.uploadFiles).mock.calls, '#1839 barrier: the upload was entered exactly once').toHaveLength(1)
    expect(upload.releaseCalled(), '#1839 barrier: the upload is still unresolved').toBe(false)
    expect(getDraft('sess-1839').text, '#1839 barrier: the draft was already emptied at submit').toBe('')
    expect(getDraft('sess-1839').files, '#1839 barrier: the staged file left the draft at submit').toStrictEqual([])
    expect(messageFrames(sender), '#1839 barrier: nothing went on the wire while the upload runs').toStrictEqual([])
    expect(useUiStore.getState().toasts, '#1839 barrier: no refusal fired while the gate was open').toStrictEqual([])

    // 3. The gate closes (workspace entry blocked) — while the upload is pending.
    act(() => { useSessionStore.setState({ resolvingSessionForWorkspace: { 'ws-1839': true } }) })

    // 4. (this variant only) newer input typed now — the upload is STILL pending
    //    (its release is the next step), so this is input typed while it ran.
    act(() => { setDraftText('sess-1839', 'newer input') })
    expect(getDraft('sess-1839').text, 'fixture: the newer input sits in the draft before the upload resolves').toBe('newer input')
    expect(upload.releaseCalled(), 'fixture: the upload was pending the whole time the newer input was typed').toBe(false)

    // 5. The upload finishes.
    await act(async () => { upload.releaseUpload(UPLOAD_RESULT); await settle() })

    // 6. ORACLE (issue Expected: "without overwriting newer input").
    const draft = getDraft('sess-1839')
    expect(draft.text, '#1839: refused text and newer input both kept, refused block first').toBe('read the attached file\nnewer input')
    expect(draft.files, '#1839: the file is restored once, not duplicated').toHaveLength(1)
    expect(draft.files[0]?.kind, '#1839: the upload finished before the refusal, so the attachment comes back as its uploaded record').toBe('uploaded')
    const restoredRecord = draft.files[0]
    // the identity fields are asserted each on its
    // own line, before the whole-record assertion below, so a wrong-field
    // mutant dies at its own assertion and never at the kind assertion above.
    expect(restoredRecord?.kind === 'uploaded' ? restoredRecord.id : undefined,
      '#1839: the returned record carries the staged draft-file id').toBe(stagedId)
    expect(restoredRecord?.kind === 'uploaded' ? restoredRecord.ref : undefined,
      '#1839: the returned record carries the released upload\'s media ref').toBe('media://r1839')
    expect(restoredRecord?.kind === 'uploaded' ? restoredRecord.workspaceId : undefined,
      '#1839: the returned record carries the owning workspace frozen at capture').toBe('ws-1839')
    expect(restoredRecord?.kind === 'uploaded' ? restoredRecord.name : undefined,
      '#1839: the returned record carries the uploaded name').toBe('report.docx')
    expect(restoredRecord?.kind === 'uploaded' ? {
      id: restoredRecord.id,                   // the staged draft-file's id, carried onto the upload record
      ref: restoredRecord.ref,                 // the known upload-result reference
      name: restoredRecord.name,
      workspaceId: restoredRecord.workspaceId, // the owning workspace frozen at capture
    } : undefined,
      '#1839: the returned record is the uploaded form OF the staged file — its draft id, the released upload\'s media ref, the owning workspace and the name')
      .toStrictEqual({ id: stagedId, ref: 'media://r1839', workspaceId: 'ws-1839', name: 'report.docx' })
    expect(useDraftStore.getState().unsent.some((item) => {
      const record = item.files[0]
      return item.kind === 'not_sent' && item.text === 'read the attached file' && item.files.length === 1
        && record?.kind === 'uploaded' && record.id === stagedId && record.ref === 'media://r1839'
    }),
      '#1839: the refused send is recorded — with the same uploaded attachment record').toBe(true)
    expect(messageFrames(sender), '#1839: nothing was sent').toStrictEqual([])
    expect(held(), '#1839: nothing parked in the queues either').toStrictEqual([])
  })
})
