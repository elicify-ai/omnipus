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
 *  - TL-02b: the card for a task created in another workspace NAMES that
 *    workspace — the workspace's name as the user knows it from the sidebar,
 *    not its opaque id.
 *  - The SPA already knows the user's workspaces by name (the sidebar lists
 *    them); the card may resolve the name the way the rest of the app does,
 *    through the workspace records it can read. No name is ever invented: a
 *    workspace the app has no record for contributes no name.
 *  - The link rules (result workspace, never a guess) are pinned by
 *    TaskToolUI.result-workspace.test.tsx and are not re-tested here.
 *
 * Unit under test: the real exported TaskToolCardBlock, rendered under a real
 * TanStack router and a real QueryClient whose cache is seeded with the
 * workspace records (the data the signed-in app genuinely holds). No
 * component is mocked.
 *
 * RED on 15402c5d4: the card renders heading, title, schedule and links only —
 * no workspace name anywhere on the card.
 *
 * Mutations this suite must die under (deferred to CHECK): reading the name of
 * the FIRST cached workspace instead of the result's workspace; reading the
 * name from the call args; showing the name on the saved-envelope card only.
 */

import { describe, it, expect } from 'vitest'
import { act, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRouter, RouterProvider } from '@tanstack/react-router'
import type { ReactNode } from 'react'
import { workspacesQueryKeys } from '@/lib/api/workspaces'
import type { Workspace } from '@/lib/api/generated/openapi-types'
import { TaskToolCardBlock } from './TaskToolUI'

// The row's second workspace. The id shape mirrors the product's (the hands-on
// workspaces use ids like 01M93QSA819DWXBAHTY3RKTV6F); the NAME is what the
// row requires on the card.
const SECOND_WS_ID = '01M93QSA819DWXBAHTY3RKTV6F'
const SECOND_WS_NAME = 'TL-Second'
// A different workspace, seeded too: an implementation that shows the wrong
// workspace's name must fail with a distinguishable message.
const OTHER_WS = '01M93PR1B5ZXTSA7JT7612ME7G0'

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

// The create the row drives: "create a task 'TL-02 delivered' in workspace
// TL-Second, no schedule" — no trigger, the result names the target workspace.
const ARGS = {
  title: 'TL-02 delivered',
  prompt: 'receiver-local work',
  agent_id: 'agent_mia',
  workspace_id: SECOND_WS_ID,
}
const RESULT = JSON.stringify({
  task_id: 'task_tl02b',
  status: 'inbox',
  workspace_id: SECOND_WS_ID,
})

const COMPLETE = { type: 'complete' } as const

/** Real router + real query cache, seeded with the signed-in app's workspaces. */
async function renderCard(args: unknown, result: unknown, knownWorkspaces: Workspace[]) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  for (const ws of knownWorkspaces) {
    queryClient.setQueryData(workspacesQueryKeys.detail(ws.id), ws)
  }
  // The signed-in app holds the workspace list under the list keys (bare and
  // status-filtered); seed both so whichever record the card reads is present.
  queryClient.setQueryData(workspacesQueryKeys.list(), knownWorkspaces)
  queryClient.setQueryData(workspacesQueryKeys.list({ status: 'active' }), knownWorkspaces)
  const node: ReactNode = (
    <TaskToolCardBlock toolName="create_task" args={args} result={result} status={COMPLETE} />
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

describe('a create card for another workspace names that workspace (TL-02b)', () => {
  it('the card body names TL-Second, the workspace the result carries', async () => {
    await renderCard(ARGS, RESULT, [workspaceFixture(SECOND_WS_ID, SECOND_WS_NAME)])
    const card = screen.getByTestId('task-tool-card')
    expect(
      card.textContent,
      'TL-02b: "one create card naming TL-Second" — the workspace name must be on the card itself, ' +
        'not only in the surrounding narration or the link destination',
    ).toContain(SECOND_WS_NAME)
  })

  it('the card names the workspace the RESULT carries, never a different cached workspace', async () => {
    await renderCard(ARGS, RESULT, [
      workspaceFixture(SECOND_WS_ID, SECOND_WS_NAME),
      workspaceFixture(OTHER_WS, 'Other Place'),
    ])
    const card = screen.getByTestId('task-tool-card')
    expect(card.textContent, 'the card names the target workspace TL-Second').toContain(SECOND_WS_NAME)
    expect(
      card.textContent,
      'the card must not name a workspace the task was not delivered to',
    ).not.toContain('Other Place')
  })

  it('with no record for the result workspace the card invents no name (and still renders)', async () => {
    // The app has both workspaces EXCEPT the one the result names: whatever
    // the card shows, it must not paste a name it cannot know.
    await renderCard(ARGS, RESULT, [workspaceFixture(OTHER_WS, 'Other Place')])
    const card = screen.getByTestId('task-tool-card')
    expect(card, 'no crash on an unknown workspace: the card still renders').toBeTruthy()
    expect(
      card.textContent,
      'a workspace the app has no record for contributes no name — never a guessed or stale one',
    ).not.toContain(SECOND_WS_NAME)
  })

  it('the saved-transcript card (the reloaded chat card) names the workspace too', async () => {
    // TL-05 reload parity, scoped to this row's clause: the reloaded card is
    // rebuilt from the saved `{ text }` envelope and must keep the name.
    await renderCard(ARGS, { text: RESULT }, [workspaceFixture(SECOND_WS_ID, SECOND_WS_NAME)])
    const card = screen.getByTestId('task-tool-card')
    expect(
      card.textContent,
      'TL-05: the reloaded card shows the same text as live — the workspace name included',
    ).toContain(SECOND_WS_NAME)
  })
})
