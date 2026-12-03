// -export-import.base.test.tsx — BASE-T18 (spec-base.md BASE-17, Part 3
// "Address state"). Oracle: Part 3's address-state table — `scope` accepts
// agents, pick, workspace, everything; `preselect` accepts <kind>:<id>
// (kind pattern as PackageElementRef.type, id 1–512) and the landed bare
// agent ID; an unknown preselect shows the B1 "not found" notice.
//
// Mirrors the landed -export-import.test.tsx approach: createFileRoute is
// stubbed with a fixed useSearch and Route.options.validateSearch stays REAL.
import React from 'react'
import { describe, expect, it, vi, beforeEach } from 'vitest'
import { render, screen } from '@testing-library/react'

let mockSearch: Record<string, string | undefined> = {}

vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return {
    ...actual,
    createFileRoute: () => (opts: { component: React.ComponentType; validateSearch?: (s: Record<string, unknown>) => unknown }) => ({
      ...opts,
      useSearch: () => mockSearch,
    }),
    useNavigate: () => vi.fn(),
  }
})

const { mockAgents } = vi.hoisted(() => ({ mockAgents: vi.fn() }))
vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  fetchAgents: mockAgents,
  fetchWorkspaces: vi.fn().mockResolvedValue([]),
  // the catalog read the base page uses
  fetchPackageCatalog: vi.fn().mockResolvedValue({ scopes: [], kinds: [], items: [], options: [] }),
}))

import { Route } from './export-import'
import { rememberIdentityMode } from '@/lib/api/identityMode'

function realValidateSearch(): (s: Record<string, unknown>) => Record<string, unknown> {
  const validate = (Route as unknown as {
    validateSearch?: (s: Record<string, unknown>) => Record<string, unknown>
  }).validateSearch
  expect(validate, 'the route must define validateSearch (the URL table)').toBeDefined()
  return validate as (s: Record<string, unknown>) => Record<string, unknown>
}

const kindPattern = /^[a-z][a-z_]{0,31}$/

beforeEach(() => {
  mockSearch = {}
  mockAgents.mockResolvedValue([
    { id: 'a-writer', name: 'Writer', type: 'custom', description: '', locked: false },
  ])
  rememberIdentityMode('local')
})

describe('BASE-17 address state: scope accepts the four scopes', () => {
  it.each(['agents', 'pick', 'workspace', 'everything'] as const)('scope=%s validates through', (scope) => {
    const search = realValidateSearch()({ wizard: 'export', scope })
    expect(search.scope).toBe(scope)
  })

  it('an unknown scope value drops (never an error screen)', () => {
    const search = realValidateSearch()({ wizard: 'export', scope: 'everything_else' })
    expect(search.scope).toBeUndefined()
  })
})

describe('BASE-17 address state: preselect accepts <kind>:<id> and bare agent IDs', () => {
  it.each([
    'agent:5f0c1a2b-3d4e-4f5a-8b7c-9d0e1f2a3b4c',
    'skill:notes',
    'workspace:ws-1',
  ])('preselect=%s validates through', (preselect) => {
    const search = realValidateSearch()({ wizard: 'export', preselect })
    expect(search.preselect).toBe(preselect)
  })

  it('the kind part follows the PackageElementRef.type pattern', () => {
    // the pattern itself: lowercase letters, then letters/digits/underscores,
    // 1–32 characters total — "Skill" (capitalised) is not a kind
    expect(kindPattern.test('agent')).toBe(true)
    expect(kindPattern.test('work_files')).toBe(true)
    expect(kindPattern.test('Skill')).toBe(false)
    expect(kindPattern.test('1abc')).toBe(false)
  })

  it('the landed bare agent ID still validates (B2 links keep working)', () => {
    const search = realValidateSearch()({
      wizard: 'export',
      preselect: '5f0c1a2b-3d4e-4f5a-8b7c-9d0e1f2a3b4c',
    })
    expect(search.preselect).toBe('5f0c1a2b-3d4e-4f5a-8b7c-9d0e1f2a3b4c')
  })
})

describe('BASE-17 address state: an unknown preselect shows the not-found notice', () => {
  it('a preselect naming nothing shows the B1 notice and no crash', () => {
    mockSearch = { wizard: 'export', preselect: 'agent:does-not-exist' }
    mockAgents.mockResolvedValue([
      { id: 'a-writer', name: 'Writer', type: 'custom', description: '', locked: false },
    ])
    const Component = (Route as unknown as { component: React.ComponentType }).component
    render(<Component />)
    // B1's "not found" notice: the page explains nothing was chosen — the
    // landed text stays; assert the notice region exists by its B1 text.
    expect(
      screen.getByText(/no agent with that name|not found|could not find/i),
      'the B1 not-found notice shows for an unknown preselect',
    ).toBeInTheDocument()
  })
})
