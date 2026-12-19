import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createElement, type ComponentType } from 'react'
import type { Mailbox } from '@/lib/api/generated/openapi-types'

// slot.mode picks what the Connectors screen slot is in each test: "real" is
// this repository's slot (no edition modules), "none" mounts nothing in its
// place (the screen as it was before the slot), "marker" mounts a stand-in so
// its position can be checked, and "throwing" is the real slot with one edition
// component that throws.
const slot = vi.hoisted(() => ({ mode: 'real' as 'real' | 'none' | 'marker' | 'throwing', throws: 0 }))

vi.mock('@/lib/editionSlots', async (importOriginal) => {
  const real = await importOriginal<typeof import('@/lib/editionSlots')>()
  const throwing = real.createEditionSlots({
    '/src/editions/throws/slots.tsx': {
      connectorsScreen: () => {
        slot.throws += 1
        throw new Error('edition component failed')
      },
    },
  })
  const ConnectorsScreenSlot: ComponentType = () => {
    if (slot.mode === 'none') return null
    if (slot.mode === 'marker') return <p data-testid="edition-slot-marker">slot</p>
    if (slot.mode === 'throwing') return createElement(throwing.ConnectorsScreenSlot)
    return createElement(real.ConnectorsScreenSlot)
  }
  return { ...real, ConnectorsScreenSlot }
})

// Process-edge API responses only; the screen itself stays real.
vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchChannels: vi.fn(),
    fetchMailboxes: vi.fn(),
    fetchAgents: vi.fn().mockResolvedValue([]),
    fetchWorkspaces: vi.fn().mockResolvedValue([]),
  }
})

import { fetchChannels, fetchMailboxes } from '@/lib/api'
import { ConnectorsScreen } from './ConnectorsScreen'

const mailbox: Mailbox = {
  agent_id: 'mail-agent',
  workspace_id: 'mail-workspace',
  enabled: true,
  configured: true,
  username: 'mail@example.invalid',
  status: 'ok',
}

let client: QueryClient

function renderScreen() {
  client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } })
  return render(<QueryClientProvider client={client}><ConnectorsScreen /></QueryClientProvider>)
}

// React's generated ids differ between two renders; nothing else should.
// React 19.2 writes them as _r_<n>_ or _R_<tree>_, earlier 19.x as :r<n>: or «r<n>».
function withoutGeneratedIds(html: string): string {
  return html.replace(/_[rR]_[0-9a-zA-Z]+_|[:«][rR][0-9a-zA-Z]+[:»]/g, 'ID')
}

beforeEach(() => {
  vi.clearAllMocks()
  slot.mode = 'real'
  slot.throws = 0
  vi.mocked(fetchChannels).mockResolvedValue([])
  vi.mocked(fetchMailboxes).mockResolvedValue([mailbox])
})

afterEach(() => {
  client?.clear()
  vi.restoreAllMocks()
})

describe('ConnectorsScreen — edition mount slot', () => {
  it('normalises every generated id form', () => {
    expect(withoutGeneratedIds('id="_r_1a_" for=":r2:" aria-x="«r3»" data-y="_R_5h_"')).toBe(
      'id="ID" for="ID" aria-x="ID" data-y="ID"',
    )
  })

  it('renders the screen exactly as before when no edition module is present', async () => {
    slot.mode = 'none'
    const before = renderScreen()
    await screen.findByTestId('mailbox-row-mail-agent-mail-workspace')
    const withoutSlot = withoutGeneratedIds(before.container.innerHTML)
    before.unmount()
    client.clear()

    slot.mode = 'real'
    const after = renderScreen()
    await screen.findByTestId('mailbox-row-mail-agent-mail-workspace')
    expect(withoutGeneratedIds(after.container.innerHTML)).toBe(withoutSlot)
  })

  it('mounts the slot above the Email section', async () => {
    slot.mode = 'marker'
    renderScreen()
    const email = await screen.findByRole('heading', { name: 'Email' })
    const marker = screen.getByTestId('edition-slot-marker')
    expect(marker.compareDocumentPosition(email) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  })

  it('keeps the slot mounted when the channel list fails to load', async () => {
    slot.mode = 'marker'
    vi.mocked(fetchChannels).mockRejectedValue(new Error('channels down'))
    renderScreen()
    expect(await screen.findByText('Could not load channels.')).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'Email' })).toBeNull()
    expect(screen.getByTestId('edition-slot-marker')).toBeInTheDocument()
  })

  it('keeps the screen rendered when an edition component throws', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    slot.mode = 'throwing'
    renderScreen()
    expect(await screen.findByRole('heading', { name: 'Email' })).toBeInTheDocument()
    expect(screen.getByTestId('mailbox-row-mail-agent-mail-workspace')).toBeInTheDocument()
    expect(slot.throws).toBeGreaterThan(0)
  })
})
