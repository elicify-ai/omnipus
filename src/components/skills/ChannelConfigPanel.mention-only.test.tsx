/**
 * RED for #2183 A4 — the Discord "Mention only" panel field.
 *
 * Oracle: decisions/2026-12-10-ca-2183-discord-save-fix.md item 2 — the
 * settings panel writes group_trigger.mention_only, not the legacy flat
 * mention_only key, and reads a saved nested value back. The legacy flat key
 * is what makes the saved and running copies of an existing connection differ
 * forever (the saved_live_mismatch refusal in issue #2183).
 *
 * Harness: the U7 Allow From pattern (ChannelConfigPanel.allow-from.test.tsx).
 * Panel, field catalog, controls, client and serialization stay real; only
 * HTTP is replaced, and the raw request body is captured unnormalised.
 */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { ChannelConfigPanel } from './ChannelConfigPanel'

const clients = new Set<QueryClient>()
const configureBodies: Array<Record<string, unknown>> = []
const unexpectedRequests: string[] = []
let savedConfig: Record<string, unknown>

function jsonResponse(body: unknown) {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
  })
}

beforeEach(() => {
  configureBodies.length = 0
  unexpectedRequests.length = 0
  savedConfig = { token: '[configured]', allow_from: [] }
  document.cookie = 'csrf=m2183-synthetic-csrf; path=/'
  vi.stubGlobal('fetch', vi.fn<typeof fetch>(async (input, init) => {
    const url = new URL(input instanceof Request ? input.url : String(input), 'http://localhost')
    const method = init?.method ?? (input instanceof Request ? input.method : 'GET')
    if (method === 'PUT' && url.pathname === '/api/v1/channels/discord/configure') {
      expect(init?.credentials).toBe('include')
      expect(typeof init?.body).toBe('string')
      configureBodies.push(JSON.parse(String(init?.body)))
      return jsonResponse({ apply_outcome: 'no_reload_needed' })
    }
    if (method === 'GET' && url.pathname === '/api/v1/channels/discord') {
      return jsonResponse(savedConfig)
    }
    if (method === 'GET' && url.pathname === '/api/v1/channels/discord/routing') {
      return jsonResponse({ default_agent_id: '', workspace_id: '', bound: false })
    }
    if (method === 'GET' && url.pathname === '/api/v1/channels/discord/outbound') {
      return jsonResponse({
        outbound: { policy: 'agent_may_start', targets: [] },
        revision: 'm2183-synthetic-revision',
        availability: { state: 'running' },
        start_supported: true,
      })
    }
    if (method === 'GET' && (url.pathname === '/api/v1/agents' || url.pathname === '/api/v1/workspaces')) {
      return jsonResponse([])
    }
    unexpectedRequests.push(`${method} ${url.pathname}${url.search}`)
    throw new Error(`#2183 HTTP fixture has no response for ${method} ${url.pathname}`)
  }))
})

afterEach(async () => {
  cleanup()
  for (const client of clients) {
    await client.cancelQueries()
    client.clear()
  }
  clients.clear()
  vi.unstubAllGlobals()
  document.cookie = 'csrf=; Max-Age=0; path=/'
  expect(unexpectedRequests, 'instrument: no real-client dependency was silently left without an HTTP response').toEqual([])
})

function renderPanel(config: Record<string, unknown> = {}) {
  savedConfig = { token: '[configured]', allow_from: [], ...config }
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  clients.add(client)
  const onOpenChange = vi.fn()
  const panel = (open: boolean) => (
    <QueryClientProvider client={client}>
      <ChannelConfigPanel channelId="discord" channelName="discord" enabled={false} open={open} onOpenChange={onOpenChange} />
    </QueryClientProvider>
  )
  render(panel(true))
}

async function openAdvanced(user: ReturnType<typeof userEvent.setup>) {
  await user.click(await screen.findByRole('button', { name: /^Advanced$/ }))
  return screen.getByRole('switch', { name: /^Mention only$/ })
}

async function save(user: ReturnType<typeof userEvent.setup>) {
  const outbound = await screen.findByRole('region', { name: /^Starting messages$/ })
  const configureSaves = screen.getAllByRole('button', { name: /^Save$/ })
    .filter((button) => !outbound.contains(button))
  expect(configureSaves, 'instrument: select Configure Save, not the separate outbound Save').toHaveLength(1)
  await user.click(configureSaves[0])
  await waitFor(() => expect(configureBodies).toHaveLength(1))
}

describe('#2183 Discord mention-only field key', () => {
  it('toggling Mention only submits group_trigger.mention_only and never a flat mention_only key', async () => {
    const user = userEvent.setup()
    renderPanel()
    const toggle = await openAdvanced(user)
    expect(toggle).not.toBeChecked()
    await user.click(toggle)
    expect(toggle).toBeChecked()

    await save(user)

    expect(configureBodies).toEqual([{ allow_from: [], group_trigger: { mention_only: true } }])
    for (const body of configureBodies) {
      expect(Object.prototype.hasOwnProperty.call(body, 'mention_only')).toBe(false)
    }
  })

  it('a saved nested group_trigger.mention_only reopens switched on and survives an untouched save', async () => {
    const user = userEvent.setup()
    renderPanel({ group_trigger: { mention_only: true } })
    const toggle = await openAdvanced(user)
    // The read side: a saved nested value must show the switch ON. RED today —
    // the descriptor reads the legacy flat key, so a converted file shows OFF.
    expect(toggle).toBeChecked()

    await save(user)

    for (const body of configureBodies) {
      const nested = body.group_trigger as Record<string, unknown> | undefined
      expect(nested?.mention_only).toBe(true)
      expect(Object.prototype.hasOwnProperty.call(body, 'mention_only')).toBe(false)
    }
  })

  it('switching a saved-on Mention only off submits group_trigger.mention_only false', async () => {
    // Oracle: issue #2183 — saving the switch OFF must reach the server as an
    // effective off value. The real control switches the saved-on state off,
    // and the submitted body carries group_trigger.mention_only false, never
    // a flat mention_only key; a body that dropped the false or sent true
    // would leave the bot mention-only with the switch showing off.
    const user = userEvent.setup()
    renderPanel({ group_trigger: { mention_only: true } })
    const toggle = await openAdvanced(user)
    expect(toggle).toBeChecked()
    await user.click(toggle)
    expect(toggle).not.toBeChecked()

    await save(user)

    expect(configureBodies).toEqual([{ allow_from: [], group_trigger: { mention_only: false } }])
    for (const body of configureBodies) {
      const nested = body.group_trigger as Record<string, unknown> | undefined
      expect(nested?.mention_only).toBe(false)
      expect(Object.prototype.hasOwnProperty.call(body, 'mention_only')).toBe(false)
    }
  })
})
