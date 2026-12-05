/**
 * TaskToolUI.create-card-workspace-name.test.tsx — RED tests for hands-on row
 * TL-02b (#2084 hands-on re-run on 15402c5d4,
 * omnipus-coordination/task-links-2084/HANDSON-ROWS-RERUN-2084.md).
 *
 * SEEN IN HANDS-ON (validator report, TL-02b positive): delivery itself is
 * correct, but "the create card does not name TL-Second — the card body
 * contains the title and link only. TL-Second appears in surrounding
 * narration and in the link destination, not on the card itself." The row
 * requires: "one create card naming TL-Second with an 'Open tasks' link to
 * TL-Second's tasks".
 *
 * ORACLES (never the implementation):
 *  - TL-02b: the create card NAMES the workspace the task went to — the
 *    workspace's name as the user knows it from the sidebar, not its opaque
 *    id.
 *  - The brief (team-lead, 5 Dec 19:45Z): "The same workspace, or an unknown
 *    id, shows no line. Update, run and delete cards never show it." A name
 *    is never guessed: a workspace the app has no record for contributes no
 *    name.
 *  - The SPA knows the user's workspaces by name (the sidebar lists them);
 *    the card reads the same records. Which workspace is "the same" is the
 *    workspace the chat is open in (the app's open-workspace state).
 *  - The link rules (result workspace, never a guess) are pinned by
 *    TaskToolUI.result-workspace.test.tsx and are not re-tested here.
 *
 * Unit under test: the real exported TaskToolCardBlock, rendered under a real
 * TanStack router and a real QueryClient whose cache is seeded with the
 * workspace records the signed-in app holds, with the app's open-workspace
 * state set the way an open chat sets it. No component is mocked.
 *
 * RED on 15402c5d4: the card renders heading, title, schedule and links only —
 * no workspace name anywhere on the card (the two RED tests). The three
 * brief-negative guards pass at this head by construction (nothing names a
 * workspace today) and keep the contract pinned once the line exists.
 *
 * Mutations this suite must die under (deferred to CHECK): showing the name
 * on every card (same-workspace case dies); showing the FIRST cached
 * workspace's name (wrong-name case dies); showing the line on update/run/
 * delete cards (the tool-name case dies); pasting a name for an unknown id.
 */

import { describe, it, expect, afterEach } from 'vitest'
import { act, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRouter, RouterProvider } from '@tanstack/react-router'
import type { ReactNode } from 'react'
import { workspacesQueryKeys } from '@/lib/api/workspaces'
import { useWorkspacesStore } from '@/store/workspacesStore'
import type { Workspace } from '@/lib/api/generated/openapi-types'
import { TaskToolCardBlock } from './TaskToolUI'

// The chat's open workspace ("My Workspace" of the row's tester) and the
// delivery target ("TL-Second"). Ids are synthetic; the NAME is what the row
// requires on the card.
const OWN_WS_ID = 'ws_own'
const SECOND_WS_ID = 'ws_tl_second'
const SECOND_WS_NAME = 'TL-Second'
// A different workspace, seeded too: an implementation that shows the wrong
// workspace's name must fail with a distinguishable message.
const OTHER_WS = 'ws_other_place'

function workspaceFixture(id: string, name: string): Workspace {
  return {
    id,
    name,
    revision: '0'.repeat(64),
    status: 'active',
    pinned: false,
    pin_order: 0,
    task_count: 0,
    created_at: '2026-12-05T00:00:00Z',
    updated_at: '2026-12-05T00:00:00Z',
  }
}

const ACTIVE_WORKSPACES = [
  workspaceFixture(OWN_WS_ID, 'My Workspace'),
  workspaceFixture(SECOND_WS_ID, SECOND_WS_NAME),
  workspaceFixture(OTHER_WS, 'Other Place'),
]

// The create the row drives: "create a task 'TL-02 delivered' in workspace
// TL-Second, no schedule" — no trigger, the result names the target workspace.
const ARGS_CREATE = {
  title: 'TL-02 delivered',
  prompt: 'receiver-local work',
  agent_id: 'agent_mia',
  workspace_id: SECOND_WS_ID,
}
const RESULT_TL_SECOND = JSON.stringify({
  task_id: 'task_tl02b',
  status: 'inbox',
  workspace_id: SECOND_WS_ID,
})

const COMPLETE = { type: 'complete' } as const

afterEach(() => {
  // The open-workspace state is global app state: put it back so no other
  // test inherits this suite's chat context.
  useWorkspacesStore.getState().setActiveWorkspaceId(null)
})

/** Real router + real query cache, seeded with the signed-in app's workspaces. */
async function renderCard(
  args: unknown,
  result: unknown,
  toolName: 'create_task' | 'update_task' | 'run_task' | 'delete_task' = 'create_task',
) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  for (const ws of ACTIVE_WORKSPACES) {
    queryClient.setQueryData(workspacesQueryKeys.detail(ws.id), ws)
  }
  // The active-workspace list (the key the signed-in app's sidebar query
  // uses, bare and status-filtered), so whichever record the card reads is
  // present.
  queryClient.setQueryData(workspacesQueryKeys.list(), ACTIVE_WORKSPACES)
  queryClient.setQueryData(workspacesQueryKeys.list({ status: 'active' }), ACTIVE_WORKSPACES)
  const node: ReactNode = (
    <TaskToolCardBlock toolName={toolName} args={args} result={result} status={COMPLETE} />
  )
  const root = createRootRoute({
    component: () => <QueryClientProvider client={queryClient}>{node}</QueryClientProvider>,
  })
  const router = createRouter({
    routeTree: root,
    history: createMemoryHistory({ initialEntries: ['/'] }),
    defaultPendingMinMs: 0,
  })
  await act(async () => {
    await router.load()
  })
  return render(<RouterProvider router={router} />)
}

async function renderForeignCard(
  toolName: 'create_task' | 'update_task' | 'run_task' | 'delete_task' = 'create_task',
  result: unknown = RESULT_TL_SECOND,
) {
  // An open chat in My Workspace, the task delivered to TL-Second: the row's
  // situation.
  act(() => {
    useWorkspacesStore.getState().setActiveWorkspaceId(OWN_WS_ID)
  })
  return renderCard(ARGS_CREATE, result, toolName)
}

describe('a create card for another workspace names that workspace (TL-02b)', () => {
  it('the card body names TL-Second, the workspace the result carries, while My Workspace is open', async () => {
    await renderForeignCard()
    const card = screen.getByTestId('task-tool-card')
    expect(
      card.textContent,
      'TL-02b: "one create card naming TL-Second" — the workspace name must be on the card itself, ' +
        'not only in the surrounding narration or the link destination',
    ).toContain(SECOND_WS_NAME)
  })

  it('the saved-transcript card (the reloaded chat card) names the workspace too', async () => {
    // TL-05 reload parity, scoped to this row's clause: the reloaded card is
    // rebuilt from the saved `{ text }` envelope and must keep the name.
    await renderForeignCard('create_task', { text: RESULT_TL_SECOND })
    const card = screen.getByTestId('task-tool-card')
    expect(
      card.textContent,
      'TL-05: the reloaded card shows the same text as live — the workspace name included',
    ).toContain(SECOND_WS_NAME)
  })

  it('the card names the RESULT\'s workspace, never a different cached workspace', async () => {
    await renderForeignCard()
    const card = screen.getByTestId('task-tool-card')
    expect(card.textContent, 'the card names the target workspace TL-Second').toContain(SECOND_WS_NAME)
    expect(
      card.textContent,
      'the card must not name a workspace the task was not delivered to',
    ).not.toContain('Other Place')
    expect(
      card.textContent,
      'the card must not name the open workspace either — the line names where the task went',
    ).not.toContain('My Workspace')
  })

  it('the open workspace being the SAME workspace shows no name line', async () => {
    // The chat itself is open in TL-Second: the card names nothing (the
    // brief: "The same workspace ... shows no line").
    act(() => {
      useWorkspacesStore.getState().setActiveWorkspaceId(SECOND_WS_ID)
    })
    await renderCard(ARGS_CREATE, RESULT_TL_SECOND)
    const card = screen.getByTestId('task-tool-card')
    expect(
      card.textContent,
      'the brief: when the card\'s workspace is the one already open, no workspace line is shown',
    ).not.toContain(SECOND_WS_NAME)
    expect(screen.getByTestId('task-tool-card')).toBeTruthy()
  })

  it('an unknown workspace id shows no name line and does not crash (never a guessed name)', async () => {
    // Foreign chat (My Workspace open), but the app has no record for the
    // result's workspace: whatever the card shows, it must not paste a name
    // it cannot know.
    act(() => {
      useWorkspacesStore.getState().setActiveWorkspaceId(OWN_WS_ID)
    })
    const unknownResult = JSON.stringify({ task_id: 't', status: 'inbox', workspace_id: 'ws_unknown' })
    await renderCard({ ...ARGS_CREATE, workspace_id: 'ws_unknown' }, unknownResult)
    const card = screen.getByTestId('task-tool-card')
    expect(card, 'no crash on an unknown workspace: the card still renders').toBeTruthy()
    expect(
      card.textContent,
      'a workspace the app has no record for contributes no name — never a guessed or stale one',
    ).not.toContain(SECOND_WS_NAME)
    expect(card.textContent, 'and it does not fall back to another workspace\'s name').not.toContain(
      'Other Place',
    )
  })

  it('update_task cards never show the workspace line', async () => {
    await renderForeignCard(
      'update_task',
      JSON.stringify({ task_id: 'task_tl02b', status: 'inbox', workspace_id: SECOND_WS_ID }),
    )
    expect(
      screen.getByTestId('task-tool-card').textContent,
      'the brief: update cards never show the workspace line, even for a foreign workspace',
    ).not.toContain(SECOND_WS_NAME)
  })

  it('run_task cards never show the workspace line', async () => {
    await renderForeignCard(
      'run_task',
      JSON.stringify({ task_id: 'task_tl02b', status: 'in_progress', session_id: 's1', workspace_id: SECOND_WS_ID }),
    )
    expect(
      screen.getByTestId('task-tool-card').textContent,
      'the brief: run (start) cards never show the workspace line',
    ).not.toContain(SECOND_WS_NAME)
  })

  it('delete_task cards never show the workspace line', async () => {
    await renderForeignCard('delete_task', JSON.stringify({ deleted: true, workspace_id: SECOND_WS_ID }))
    expect(
      screen.getByTestId('task-tool-card').textContent,
      'the brief: delete cards never show the workspace line',
    ).not.toContain(SECOND_WS_NAME)
  })
})
