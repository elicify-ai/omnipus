// #1094, export-memory-and-full-backup-spec FR-21: a refused memory note "is
// refused and names the note". The File step shows that name, not the sentence
// about an agent that is not valid.
import React from 'react'
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, fireEvent, act } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { ApiError } from '@/lib/api-error'

const { mockUpload } = vi.hoisted(() => ({ mockUpload: vi.fn() }))

vi.mock('@tanstack/react-router', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@tanstack/react-router')>()),
  createFileRoute: () => (opts: Record<string, unknown>) => ({ ...opts, useSearch: () => ({ wizard: 'import' }) }),
  useNavigate: () => vi.fn(),
}))

vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  fetchAgents: vi.fn().mockResolvedValue([]),
  fetchWorkspaces: vi.fn().mockResolvedValue([]),
}))

vi.mock('@/lib/api/packages', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api/packages')>()),
  uploadPackageImport: mockUpload,
}))

import { Route } from '@/routes/_app/export-import'
import { rememberIdentityMode } from '@/lib/api/identityMode'

beforeEach(() => {
  mockUpload.mockReset()
  rememberIdentityMode('local')
})

describe('Import File step, a refused memory note (#1094)', () => {
  it('names the note and does not blame an agent', async () => {
    const answer = {
      error: 'The memory note odd-header-note.md could not be imported.',
      code: 'invalid_element',
      details: { element_type: 'agent_memory', file: 'omnipus/memory/agent/mia/memories/odd-header-note.md', reason: 'note' },
    }
    mockUpload.mockRejectedValue(
      new ApiError(422, answer.error, { code: answer.code, body: JSON.stringify(answer) }),
    )
    const client = new QueryClient({ defaultOptions: { mutations: { retry: false } } })
    const Component = (Route as unknown as { component: React.ComponentType }).component
    render(
      <QueryClientProvider client={client}>
        <Component />
      </QueryClientProvider>,
    )
    const input = document.querySelector('input[type="file"]') as HTMLInputElement | null
    expect(input, 'the File step renders a bundle-file input').not.toBeNull()
    await act(async () => {
      fireEvent.change(input!, { target: { files: [new File(['x'], 'bundle.omnpkg')] } })
    })

    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('odd-header-note.md')
    expect(alert).not.toHaveTextContent('The agent in this bundle is not valid.')
  })
})
