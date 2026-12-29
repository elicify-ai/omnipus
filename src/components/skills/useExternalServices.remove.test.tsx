// Remove a service. Rule: the request is sent once, never repeated by itself;
// the page's lists are refreshed after every answer, because a failed answer
// can come after the service is already gone; the server's own text is shown.
// The Retry of an unfinished removal only finishes it: it never removes a
// service that was added again since.
// The query client has the app's own repeat rule. Only fetch is replaced.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRouter, RouterProvider } from '@tanstack/react-router'
import { ToastContainer } from '@/components/ui/toast-container'
import type { McpServer } from '@/lib/api'
import type { ErrorResponse } from '@/lib/api/generated/openapi-types'
import { queryClient } from '@/lib/queryClient'
import { useUiStore } from '@/store/ui'
import warningFixture from '../../../pkg/gateway/testdata/removal-undo-warnings.json'
import { serviceGroupId, useExternalServices } from './useExternalServices'

const SERVERS = '/api/v1/mcp-servers'
const NOTION: McpServer = {
  id: 'notion', name: 'Notion', transport: 'sse', status: 'connected', enabled: true, tool_count: 0, tools: [],
}
const NOT_REFRESHED = warningFixture.removalNotRefreshed satisfies ErrorResponse

let onServer: McpServer[]
/** Every request to delete; `finishes` are those that only finish a removal. */
let removals: number
let listReads: number
let answerRemove: () => Response
let finishes: number
/** Replaces the server's own rule for finishing a removal. */
let answerFinish: (() => Response) | undefined

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
/** The server is removed, but something is left to finish. */
const unfinished = (error: string) => json({ error, code: 'mcp_server_removal_unfinished' }, 500)

function Page() {
  const services = useExternalServices(false)
  return <>{services.addButton}{services.controls(serviceGroupId('notion'))}{services.dialogs}</>
}

async function removeNotion({ showToasts = false } = {}) {
  const user = userEvent.setup()
  const page = showToasts ? <RouterProvider router={createRouter({
    routeTree: createRootRoute({ component: () => <><Page /><ToastContainer /></> }),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })} /> : <Page />
  render(<QueryClientProvider client={queryClient}>{page}</QueryClientProvider>)
  await user.click(await screen.findByRole('button', { name: 'Remove Notion' }))
  await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Remove' }))
  await waitFor(() => expect(useUiStore.getState().toasts).toHaveLength(1), { timeout: 3_000 })
  return useUiStore.getState().toasts[0]
}

const originalDefaults = queryClient.getDefaultOptions()

beforeEach(() => {
  document.cookie = 'csrf=test; path=/'
  queryClient.clear()
  // The app's rule decides whether a request is repeated; the test only shortens the wait.
  queryClient.setDefaultOptions({ ...originalDefaults, mutations: { ...originalDefaults.mutations, retryDelay: 1 } })
  useUiStore.setState({ toasts: [] })
  onServer = [NOTION]
  removals = 0
  listReads = 0
  finishes = 0
  answerFinish = undefined
  vi.stubGlobal('fetch', vi.fn(async (input: string | URL, init?: RequestInit) => {
    const url = String(input)
    if (url === SERVERS && (init?.method ?? 'GET') === 'GET') {
      listReads += 1
      return json(onServer)
    }
    if (url === SERVERS && init?.method === 'POST') {
      onServer = [NOTION]
      return json(NOTION, 201)
    }
    if (url === `${SERVERS}/notion?cleanup_only=true` && init?.method === 'DELETE') {
      removals += 1
      finishes += 1
      if (answerFinish) return answerFinish()
      if (onServer.length > 0) return json({ error: 'a server named "notion" is set up, so it stays; nothing was changed', code: 'mcp_server_configured' }, 409)
      return finishes === 1 ? json({ status: 'removed', id: 'notion' }) : new Response(null, { status: 204 })
    }
    if (url === `${SERVERS}/notion` && init?.method === 'DELETE') {
      removals += 1
      return answerRemove()
    }
    if (url === '/api/v1/state') return json({
      onboarding_complete: true, dev_mode_bypass: false,
      identity: { mode: 'local', edition: 'core', signed_in: true },
    })
    throw new Error(`Unexpected request: ${init?.method ?? 'GET'} ${url}`)
  }))
})

afterEach(() => {
  cleanup()
  document.cookie = 'csrf=; max-age=0; path=/'
  for (const toast of useUiStore.getState().toasts) useUiStore.getState().removeToast(toast.id)
  queryClient.clear()
  queryClient.setDefaultOptions(originalDefaults)
  vi.unstubAllGlobals()
})

describe('removing a service', () => {
  it('a service that is gone while the agents were not refreshed: says so, sends nothing again and drops the row', async () => {
    answerRemove = () => {
      onServer = []
      return json(NOT_REFRESHED, 500)
    }
    const toast = await removeNotion({ showToasts: true })
    const message = `Removing Notion did not finish: ${NOT_REFRESHED.error}.`
    expect(toast.variant).toBe('error')
    expect(toast.message).toBe(message)
    expect(await screen.findByText(message)).toBeVisible()
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Remove Notion' })).not.toBeInTheDocument())
    expect({ removals, listReads }).toEqual({ removals: 1, listReads: 2 })
  })

  it('a removal that left something behind can be finished from its message, with one more request', async () => {
    answerRemove = () => {
      onServer = []
      return unfinished('the server was removed, but its downloads could not be deleted; try again to finish')
    }
    const toast = await removeNotion()
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Remove Notion' })).not.toBeInTheDocument())
    expect(toast.duration, 'the row is gone, so the message stays until it is used or closed').toBe(0)
    expect(toast.action?.label).toBe('Retry')
    expect(removals).toBe(1)
    answerRemove = () => json({ status: 'removed', id: 'notion' })
    act(() => {
      useUiStore.getState().removeToast(toast.id)
      toast.action?.onClick()
    })
    await waitFor(() => expect(useUiStore.getState().toasts).toHaveLength(1))
    expect(useUiStore.getState().toasts[0]).toMatchObject({ variant: 'success', message: 'Removed Notion.' })
    expect(removals).toBe(2)
  })

  it('a refused removal offers no Retry, because its row is still there', async () => {
    answerRemove = () => json({ error: 'not allowed' }, 403)
    const toast = await removeNotion()
    expect(toast.variant).toBe('error')
    expect(toast.action).toBeUndefined()
    expect(screen.getByRole('button', { name: 'Remove Notion' })).toBeInTheDocument()
  })

  it('a service that is already gone counts as removed', async () => {
    answerRemove = () => {
      onServer = []
      return json({ error: 'MCP server not found' }, 404)
    }
    const toast = await removeNotion()
    expect(toast).toMatchObject({ variant: 'success', message: 'Notion was already removed.' })
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Remove Notion' })).not.toBeInTheDocument())
    expect({ removals, listReads }).toEqual({ removals: 1, listReads: 2 })
  })

  it('a removal that worked reads the list once more', async () => {
    answerRemove = () => {
      onServer = []
      return json({ status: 'removed', id: 'notion' })
    }
    const toast = await removeNotion()
    expect(toast).toMatchObject({ variant: 'success', message: 'Removed Notion.' })
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Remove Notion' })).not.toBeInTheDocument())
    expect({ removals, listReads }).toEqual({ removals: 1, listReads: 2 })
  })

  /** The service is gone, but its removal did not finish; the message with Retry is on the screen. */
  async function unfinishedRemoval() {
    answerRemove = () => {
      onServer = []
      return unfinished('the server was removed, but its downloads could not be deleted; try again to finish')
    }
    const toast = await removeNotion()
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Remove Notion' })).not.toBeInTheDocument())
    expect(toast.action?.label).toBe('Retry')
    return toast
  }
  /** What the message does when its button is pressed: it closes, and its action runs. */
  const press = (toast: Awaited<ReturnType<typeof removeNotion>>) => act(() => {
    useUiStore.getState().removeToast(toast.id)
    toast.action?.onClick()
  })
  const messages = () => useUiStore.getState().toasts.map(({ message }) => message)

  it('an old Retry only finishes the removal, so a service that was added again elsewhere stays', async () => {
    const toast = await unfinishedRemoval()
    onServer = [NOTION]
    press(toast)
    await waitFor(() => expect(useUiStore.getState().toasts).toHaveLength(1))
    const refusal = useUiStore.getState().toasts[0]
    expect(refusal.message).toBe('Nothing was removed, because Notion is in the list again. To remove it, use its Remove button.')
    expect(refusal.variant).toBe('default')
    expect(refusal.action, 'nothing is left to retry').toBeUndefined()
    expect(await screen.findByRole('button', { name: 'Remove Notion' }), 'the list shows the service again').toBeInTheDocument()
    expect({ removals, finishes, onServer }).toEqual({ removals: 2, finishes: 1, onServer: [NOTION] })
  })

  it('pressing Retry twice finishes once and finds nothing left the second time', async () => {
    const toast = await unfinishedRemoval()
    press(toast)
    press(toast)
    await waitFor(() => expect(messages()).toEqual(['Removed Notion.', 'Removed Notion.']))
    expect({ removals, finishes }).toEqual({ removals: 3, finishes: 2 })
  })

  it('a Retry that cannot finish says so again and can be pressed again', async () => {
    const toast = await unfinishedRemoval()
    answerFinish = () => unfinished('the server was removed, but it could not be disconnected; try again to finish')
    press(toast)
    await waitFor(() => expect(messages()).toEqual([
      'Removing Notion did not finish: the server was removed, but it could not be disconnected; try again to finish.',
    ]))
    answerFinish = undefined
    press(useUiStore.getState().toasts[0])
    await waitFor(() => expect(messages()).toEqual(['Removed Notion.']))
    expect({ removals, finishes }).toEqual({ removals: 3, finishes: 2 })
  })

  it.each([
    ['the server could not save it', () => json({ error: 'could not save config' }, 500), /^Removing Notion did not finish: could not save config\.$/],
    ['a server in front of it failed', () => new Response('Internal Server Error', { status: 500 }), /^Removing Notion did not finish: /],
  ])('a removal without a clear answer (%s) offers no Retry: the list is read again, and its Remove button is there', async (_name, answer, message) => {
    answerRemove = answer
    const toast = await removeNotion()
    expect(toast.variant).toBe('error')
    expect(toast.message).toMatch(message)
    expect(toast.action, 'an old Retry could remove a service that was added again since').toBeUndefined()
    await waitFor(() => expect(listReads).toBe(2))
    expect(screen.getByRole('button', { name: 'Remove Notion' })).toBeInTheDocument()
    expect({ removals, finishes }, 'nothing is sent again by itself').toEqual({ removals: 1, finishes: 0 })
  })

  it('an error from in front of the server does not say whether the service is gone, and offers no Retry', async () => {
    answerRemove = () => new Response('Bad gateway', { status: 502 })
    const toast = await removeNotion()
    expect(toast.message).toMatch(/^Removing Notion did not finish: /)
    expect(toast.action).toBeUndefined()
    expect(screen.getByRole('button', { name: 'Remove Notion' })).toBeInTheDocument()
  })

  it('adding the service again on this page closes the message of its unfinished removal', async () => {
    await unfinishedRemoval()
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: 'Add service' }))
    await user.type(await screen.findByLabelText(/^Name/), 'notion')
    await user.type(screen.getByLabelText(/URL/), 'https://notion.example/sse')
    await user.click(screen.getByRole('button', { name: 'Add server' }))
    expect(await screen.findByRole('button', { name: 'Remove Notion' })).toBeInTheDocument()
    expect(messages()).toEqual(['MCP server added'])
    expect({ removals, finishes }).toEqual({ removals: 1, finishes: 0 })
  })
})
