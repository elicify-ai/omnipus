// Import File step — spec order 24 (issue #1967 B1).
// Oracles: the upload refusal texts and the #1094 boundary shared with the server.
// The package API is mocked so the boundary only needs a file's declared length.
import { readFileSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { MAX_BUNDLE_BYTES } from '@/lib/api/packages'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, fireEvent, act } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { shouldRetryMutation, mutationRetryDelay } from '@/lib/queryClient'
import { ApiError } from '@/lib/api-error'
import type { PackageImportPreview } from '@/lib/api/packages'

let mockSearch: Record<string, string | undefined> = {}

const { navigateSpy, mockAgents, mockWorkspaces, mockUpload } = vi.hoisted(() => ({
  navigateSpy: vi.fn(),
  mockAgents: vi.fn(),
  mockWorkspaces: vi.fn(),
  mockUpload: vi.fn(),
}))

vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return {
    ...actual,
    createFileRoute: () => (opts: Record<string, unknown>) => ({ ...opts, useSearch: () => mockSearch }),
    useNavigate: () => navigateSpy,
  }
})

vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  fetchAgents: mockAgents,
  fetchWorkspaces: mockWorkspaces,
}))

vi.mock('@/lib/api/packages', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api/packages')>()),
  uploadPackageImport: mockUpload,
}))

import { Route } from '@/routes/_app/export-import'
import { rememberIdentityMode } from '@/lib/api/identityMode'
import { useUiStore } from '@/store/ui'
import { PackageImportPreviewSchema } from '@/lib/api/packages'

// Generated wire shape (CHECK F02); the expiry derives from Date.now() with a
// 30-minute window (CHECK F07 — no wall-clock-pinned fixture). A fixture that
// fails its own schema is a harness bug, so it is parsed here.
const preview: PackageImportPreview = PackageImportPreviewSchema.parse({
  staging_id: 'S1',
  expires_at: new Date(Date.now() + 30 * 60_000).toISOString(),
  manifest: {
    format: 'omnpkg',
    format_version: 1,
    scope: 'custom',
    elements: [{ type: 'agent', schema: 1, source_id: 'a-writer', name: 'Writer', files: ['agent.json'] }],
    counts: {},
    files: {},
    source_build: 'v0.1.1',
    created_at: new Date(Date.now() - 60_000).toISOString(),
    includes_sessions: false,
    needs_secrets: [],
  },
  will_add: [{ type: 'agent', source_id: 'a-writer', source_name: 'Writer', proposed_name: 'Writer', renamed: false }],
  skipped_elements: [],
  warnings: [],
  needs_secrets: [],
})

beforeEach(() => {
  mockSearch = { wizard: 'import' }
  navigateSpy.mockReset()
  mockAgents.mockResolvedValue([])
  mockWorkspaces.mockResolvedValue([])
  mockUpload.mockReset()
  rememberIdentityMode('local')
  useUiStore.setState({ addToast: vi.fn() as unknown as () => void })
})

afterEach(() => {
  sessionStorage.clear()
})

// The wizard mounts under the PRODUCTION mutation defaults (CHECK F04 round
// 2): every row observes the real upload-mutation configuration, so a GREEN
// wizard that omits retry:false on the upload fails the never-resend row
// below (the api-level control proves those defaults resend four times).
function renderPage() {
  const client = new QueryClient({
    defaultOptions: { mutations: { retry: shouldRetryMutation, retryDelay: mutationRetryDelay } },
  })
  const Component = (Route as unknown as { component: React.ComponentType }).component
  return render(
    <QueryClientProvider client={client}>
      <Component />
    </QueryClientProvider>,
  )
}

async function chooseFile(bytes = 128, name = 'bundle.omnpkg', sizeOnly = false) {
  const input = document.querySelector('input[type="file"]') as HTMLInputElement | null
  expect(input, 'the File step renders a bundle-file input before the change event fires').not.toBeNull()
  const file = new File([new Uint8Array(sizeOnly ? 1 : bytes)], name, { type: 'application/octet-stream' })
  if (sizeOnly) Object.defineProperty(file, 'size', { value: bytes })
  await act(async () => {
    fireEvent.change(input!, { target: { files: [file] } })
  })
  return file
}

describe('Import File step (US-4.1)', () => {
  it('shows the file button with its hint', async () => {
    renderPage()
    expect(await screen.findByRole('button', { name: 'Choose a bundle file' })).toBeInTheDocument()
    expect(screen.getByText('Bundle files end in .omnpkg')).toBeInTheDocument()
  })

  it('announces "Checking the bundle…" while the upload runs', async () => {
    let release: (p: PackageImportPreview) => void = () => {}
    mockUpload.mockReturnValue(
      new Promise<PackageImportPreview>((resolve) => {
        release = resolve
      }),
    )
    renderPage()
    await chooseFile()
    expect(screen.getByText('Checking the bundle…')).toBeInTheDocument()
    act(() => release(preview))
  })

  it('a valid bundle moves to the Preview step', async () => {
    mockUpload.mockResolvedValue(preview)
    renderPage()
    await chooseFile()
    expect(await screen.findByText('Will be added')).toBeInTheDocument()
    expect(mockUpload).toHaveBeenCalledTimes(1)
  })

  describe('Upload refusals (US-5.1, D2)', () => {
    const rows: Array<[string, string, string]> = [
      ['notes.txt (text)', 'not_a_package', 'This file is not an Omnipus bundle.'],
      ['empty file', 'not_a_package', 'This file is not an Omnipus bundle.'],
      ['format_version 2', 'package_too_new', 'This bundle was made by a newer Omnipus. Update this install to import it.'],
      ['element schema 2', 'element_schema_too_new', 'Part of this bundle was made by a newer Omnipus. Update this install to import it.'],
      ['one changed byte in SOUL.md', 'checksum_mismatch', 'This bundle is damaged: a file does not match its record. Export it again.'],
      // B2A-09/10: formats 1 and 2 import 1 to 500 agents (founder Q125, base r7 I28), so the refusal row
      // is the new upper boundary and the r7 text replaces the B1 one-agent
      // sentence.
      ['501 agents', 'too_many_agents', 'This bundle holds more than 500 agents. This version imports up to 500 agents per bundle.'],
      [
        'sixth upload while five are kept',
        'too_many_staged_imports',
        'Too many imports are waiting. Each one expires 30 minutes after upload; finish or cancel one, then try again.',
      ],
    ]

    for (const [fileDesc, code, text] of rows) {
      it(`${fileDesc}: the refusal text shows in an alert and the step stays`, async () => {
        mockUpload.mockRejectedValue(new ApiError(422, 'refused', { code }))
        renderPage()
        await chooseFile(64, fileDesc.endsWith('.txt') ? 'notes.txt' : 'bundle.omnpkg')
        const alert = await screen.findByRole('alert')
        expect(alert).toHaveTextContent(text)
        // Still on the File step.
        expect(screen.getByRole('button', { name: 'Choose a bundle file' })).toBeInTheDocument()
        expect(screen.queryByText('Will be added')).toBeNull()
      })
    }
  })

  // CHECK F04 round 2: the upload call site's never-resend oracle through the
  // PRODUCTION mutation configuration (an uncoded 503 is retryable, so the
  // production defaults would dispatch four times if GREEN omits retry:false
  // on the wizard's upload mutation — the api-level control pins that).
  describe('the upload is never resent through the production retryer (US-5, D2-14; CHECK F04)', () => {
    const DID_NOT_CONFIRM =
      'Omnipus did not confirm the upload. Choose the file again. If the upload did arrive, it can no longer be used after 30 minutes, and Omnipus will try to remove its temporary files at a later upload.'

    it('an uncoded 503 upload answer: the did-not-confirm text and exactly one upload request', async () => {
      mockUpload.mockRejectedValue(new ApiError(503, 'service unavailable'))
      renderPage()
      await chooseFile()
      expect(await screen.findByText(DID_NOT_CONFIRM)).toBeInTheDocument()
      expect(mockUpload, 'exactly one upload request, never resent through the production defaults').toHaveBeenCalledTimes(1)
    })
  })

  describe('Size check before upload (US-5.3, D2-10/11)', () => {
    it('a file of exactly 8,589,934,592 bytes is sent', async () => {
      mockUpload.mockResolvedValue(preview)
      renderPage()
      const file = await chooseFile(8_589_934_592, 'bundle.omnpkg', true)
      await screen.findByText('Will be added')
      expect(file.size).toBe(8_589_934_592)
      expect(mockUpload).toHaveBeenCalledTimes(1)
      expect(mockUpload.mock.calls[0]?.[0]).toBe(file)
    })

    it('a file of 8,589,934,593 bytes is not sent and shows the too-large text', async () => {
      renderPage()
      const file = await chooseFile(8_589_934_593, 'bundle.omnpkg', true)
      expect(file.size).toBe(8_589_934_593)
      expect(
        screen.getByText('This bundle is too large for this version (most is 8 GB, 32 GB unpacked).'),
      ).toBeInTheDocument()
      expect(mockUpload, 'nothing above the limit reaches the server').not.toHaveBeenCalled()
    })

    it('uses the same 8 GiB limit in the import screen and the server', () => {
      const here = dirname(fileURLToPath(import.meta.url))
      const caps = readFileSync(resolve(here, '../../../pkg/omnpkg/caps.go'), 'utf8')
      const declaration = caps.match(/^\s*CapBundleBytes\s+int64\s*=\s*([\d_]+)(?:\s*<<\s*(\d+))?\s*(?:\/\/[^\n]*)?$/m)
      if (!declaration) throw new Error('Expected the server bundle cap declaration in caps.go')
      const serverCap = Number(declaration[1].replaceAll('_', '')) * 2 ** Number(declaration[2] ?? '0')
      expect(serverCap).toBe(8_589_934_592)
      expect(MAX_BUNDLE_BYTES).toBe(8_589_934_592)
    })
  })
})
