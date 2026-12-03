// #1936 — Open on an Unsent item whose chat the server has since deleted has
// no failure state. Spec C r9 4.9: "States: Open failure keeps the item with
// an inline error; loading disables Open with 'Loading…'" (BR-19 lists
// "deleted" origins with "Open success/failure"). The real failure shape
// (#1936, source-verified in the issue): the socket write succeeds, the
// server later answers "session not found" — and today the person is left in
// the dead chat with the row gone from the notice (useRows filters the item
// whose key is the open chat) and no inline failure anywhere; at most a
// transient toast elsewhere (#1929's class).
//
// Oracle: the spec 4.9 sentence above. It pins the STATES, not the copy —
// the failure wording is the fix's (voice skill), so the inline-error match
// is semantic, not a quoted sentence. The loading state is pinned with the
// spec's own words ('Loading…', Open disabled).
//
// Real: the composer harness (sendBinding1428), the real Open path
// (openSavedChat), the real frame reducer; the FakeWebSocket write always
// succeeds, which is exactly the shape #1936 describes. Repro copied from
// UnsentNotice.open-workspace.test.tsx (upload held, send refused as
// switched, item for the saved chat-x).
import { describe, expect, it } from 'vitest'
import { act } from 'react'
import { fireEvent, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import {
  apiMocks, deliverFrame, framesOf, makeAgent, makeSession, makeWorkspace,
  mountComposer, resetBindingWorld, sent, typeIntoComposer,
} from '@/test/sendBinding1428'
import { useSessionStore } from '@/store/session'
import { useWorkspacesStore } from '@/store/workspacesStore'

const ITEM_TEXT = 'for the doomed chat'
// Spec 4.9 pins the inline-failure STATE, not its wording; the fix chooses
// the copy. These alternatives cover the failure's semantics (server answer,
// deletion, open refused).
const FAILURE_TEXT = /session not found|no longer exists|was deleted|couldn['’]t (be )?opened|failed to open|not available|did not arrive/i

function drop(name: string): void {
  const zone = screen.getByTestId('composer-card').parentElement
  if (!zone) throw new Error('drop zone missing')
  fireEvent.drop(zone, { dataTransfer: { files: [new File(['x'], name, { type: 'text/plain' })] } })
}

/** Hold an upload in chat-x (w1), switch to chat-n (w2), release: the send is
 *  refused as switched and chat-x gets an Unsent item (the #1428 flow). */
async function parkedItemForChatX(): Promise<void> {
  resetBindingWorld()
  apiMocks.fetchWorkspaces.mockResolvedValue([makeWorkspace({ id: 'w1', name: 'W1' }), makeWorkspace({ id: 'w2', name: 'W2' })])
  apiMocks.fetchAgents.mockResolvedValue([makeAgent({ id: 'mia', name: 'Mia' }), makeAgent({ id: 'nova', name: 'Nova' })])
  apiMocks.fetchSessions.mockResolvedValue([
    makeSession({ id: 'chat-x', agent_id: 'mia', workspace_id: 'w1', title: 'Doomed chat' }),
    makeSession({ id: 'chat-n', agent_id: 'nova', workspace_id: 'w2', title: 'Nova chat' }),
  ])
  mountComposer()
  drop('x.txt')
  let release: (value: unknown) => void = () => {}
  apiMocks.uploadFiles.mockImplementation(() => new Promise((resolve) => { release = resolve }))
  const user = userEvent.setup()
  await typeIntoComposer(ITEM_TEXT)
  await user.click(screen.getByRole('button', { name: 'Send message' }))
  act(() => {
    useWorkspacesStore.getState().setActiveWorkspaceId('w2')
    useSessionStore.getState().setActiveSession('chat-n', 'nova', 'core')
  })
  await act(async () => {
    release({ files: [{ ref: 'media://workspace/w1/x', name: 'x.txt', content_type: 'text/plain' }] })
  })
  expect(await screen.findByText(ITEM_TEXT), 'fixture: the item is listed in chat-n\'s notice').toBeTruthy()
}

describe('#1936: Open on a deleted chat shows spec 4.9\'s failure states', () => {
  it('a failed Open (server: session not found) keeps the item with an inline error', async () => {
    await parkedItemForChatX()

    // Open: the socket write succeeds (#1936's shape — the client cannot
    // know yet); the server then answers "session not found" for the attach.
    const attachesBefore = framesOf('attach_session', sent()).length
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: 'Open' }))
    expect(framesOf('attach_session', sent()).length, 'fixture: the Open write reached the socket').toBeGreaterThan(attachesBefore)
    act(() => {
      deliverFrame({ type: 'error', session_id: 'chat-x', message: 'session not found' })
    })

    // Spec 4.9: "Open failure keeps the item with an inline error" — in the
    // Unsent notice region itself, not only a transient toast.
    const region = screen.getByTestId('unsent-notice')
    expect(
      within(region).queryByText(ITEM_TEXT),
      '#1936 (spec 4.9 "Open failure keeps the item"): after the failed Open the item must still be listed in the Unsent notice — today it vanishes from it',
    ).toBeTruthy()
    await within(region).findByText(FAILURE_TEXT, undefined, { timeout: 2000 }).catch(() => {
      throw new Error('#1936 (spec 4.9 "Open failure keeps the item with an inline error"): the row shows no inline Open-failure state — at most a toast elsewhere')
    })
  })

  it('an in-flight Open shows the row\'s loading state: Open disabled, "Loading…"', async () => {
    await parkedItemForChatX()

    // The Open write is in flight; the fake server never answers during this
    // window, so the loading state is stable and observable.
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: 'Open' }))
    const region = screen.getByTestId('unsent-notice')
    const loading = await within(region)
      .findByRole('button', { name: /Loading/i }, { timeout: 2000 })
      .catch(() => null)
    expect(
      loading,
      '#1936 (spec 4.9 "loading disables Open with \'Loading…\'"): while the Open is in flight the row must keep its Open control disabled with a Loading label — today the row disappears instead',
    ).toBeTruthy()
    expect(loading, 'spec 4.9: the in-flight Open is disabled').toBeDisabled()
  })
})
