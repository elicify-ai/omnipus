// TaskWebsiteLogins.states.test.tsx: the field "Website logins" in the Calendar
// entry when the limit is reached, when a ticked login goes away before the save,
// and when the logins can't be checked (#2306).
//
// Boundary: the REST functions are doubled; the entry, the field and the query
// client are real. The limit is maxItems of approved_login_references.
import { beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { Task } from '@/lib/api'
import { ApiError } from '@/lib/api-error'
import type { SecretNameEntry, TaskApprovedLogin } from '@/lib/api/generated/openapi-types'
import { CalendarEventSlideOver } from '@/components/calendar/CalendarEventSlideOver'

beforeAll(() => {
  if (!Element.prototype.hasPointerCapture) Element.prototype.hasPointerCapture = () => false
  if (!Element.prototype.scrollIntoView) Element.prototype.scrollIntoView = () => {}
  window.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver
})

const api = vi.hoisted(() => ({ update: vi.fn(), logins: vi.fn() }))
vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  fetchAgents: vi.fn().mockResolvedValue([
    { figure: 'Omnipus', role: 'general', id: 'mia', name: 'Mia', type: 'core', locked: true, status: 'idle', soul: '' },
  ]),
  fetchWorkspaceDelegation: vi.fn(),
  fetchTaskRuns: vi.fn().mockResolvedValue([]),
  updateTask: api.update,
  listSecrets: api.logins,
}))
vi.mock('@/lib/calendar/useOccurrences', () => ({ useOccurrences: () => ({ data: [], isError: false, isLoading: false }) }))
vi.mock('@tanstack/react-router', () => ({ useNavigate: () => vi.fn() }))
vi.mock('@/store/ui', () => ({
  useUiStore: (selector?: (s: { addToast: () => void }) => unknown) => (selector ? selector({ addToast: () => {} }) : { addToast: () => {} }),
}))

const START = new Date(2026, 6, 20, 9, 0, 0)
const LIMIT = 'At most 20 website logins per task.'
const ENDED = /was replaced or deleted/i

function login(name: string, over: Partial<SecretNameEntry> = {}): SecretNameEntry {
  return {
    reference: `${name}.v1`, kind: 'website_login', version: 1, consumers: [], state: 'selected',
    recipient: { kind: 'website_login', lines: [`https://${name}.example`] },
    owner: { workspace_id: 'ws-1', agent_id: 'mia' }, site: `https://${name}.example`, label: 'Main', ...over,
  } as SecretNameEntry
}

const approval = (name: string, valid = true): TaskApprovedLogin => ({
  reference: `${name}.v1`, site: `https://${name}.example`, label: 'Main', approved_at: '2026-12-25T17:00:00Z', valid,
})

function openEntry(approved: TaskApprovedLogin[] = []) {
  const item = { kind: 'prose', judgment: 'boolean', text: 'Done', author: { kind: 'user', id: 'alice' }, status: 'pending' }
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  render(
    <QueryClientProvider client={client}>
      <CalendarEventSlideOver
        open onOpenChange={vi.fn()} workspaceId="ws-1" initialDate={START} selectedOccurrenceMs={null} selectedBucketDayRange={null}
        task={{
          id: 'task-1', title: 'Weekly report', action: 'llm', status: 'next', priority: 3, workspace_id: 'ws-1', agent_id: 'mia',
          owner: 'alice', created_by: 'alice', prompt: 'Summarize.', surface: 'user', criteria: [item], dod: [item],
          created_at: '2026-06-01T00:00:00Z', updated_at: '2026-06-01T00:00:00Z', approved_logins: approved,
          trigger: { type: 'recurring', config: { rrule: 'FREQ=WEEKLY;BYDAY=MO;COUNT=10', dtstart_ms: START.getTime(), tz: 'Europe/Berlin' } },
        } as unknown as Task}
      />
    </QueryClientProvider>,
  )
  // What happens when the person comes back to the window.
  return { loadAgain: () => act(() => client.refetchQueries({ queryKey: ['secrets'] })) }
}

const field = async () => within(await screen.findByRole('group', { name: 'Website logins' }))
const box = async (name: string) => (await field()).getByRole('checkbox', { name: new RegExp(`https://${name}\\.example`) })
const save = () => fireEvent.click(screen.getByRole('button', { name: /^save$/i }))
async function savedLogins() {
  await waitFor(() => expect(api.update).toHaveBeenCalledTimes(1))
  return api.update.mock.calls[0][1].approved_login_references
}

beforeEach(() => {
  api.update.mockReset().mockResolvedValue({})
  api.logins.mockReset().mockResolvedValue([])
})

describe('At most 20 website logins', () => {
  const names = Array.from({ length: 21 }, (_, i) => `site${String(i).padStart(2, '0')}`)

  it('locks the other boxes at 20 and says why; one tick less opens them again', async () => {
    api.logins.mockResolvedValue(names.map((name) => login(name)))
    openEntry(names.slice(0, 19).map((name) => approval(name)))
    await waitFor(async () => expect(await box('site18')).toBeChecked())
    expect(await box('site20')).toBeEnabled()
    expect(screen.queryByText(LIMIT)).not.toBeInTheDocument()

    fireEvent.click(await box('site19'))
    expect(screen.getByText(LIMIT)).toBeInTheDocument()
    expect(await box('site20')).toBeDisabled()
    expect(await box('site00')).toBeEnabled()

    fireEvent.click(await box('site00'))
    expect(screen.queryByText(LIMIT)).not.toBeInTheDocument()
    fireEvent.click(await box('site20'))
    save()
    expect(await savedLogins()).toEqual(names.slice(1).map((name) => `${name}.v1`))
  })
})

describe('A ticked login that is gone before the save', () => {
  it.each([
    ['replaced', [login('shop', { state: 'superseded' }), login('shop', { reference: 'shop.v2', version: 2 }), login('bank')]],
    ['deleted', [login('bank')]],
  ])('stays visible when it was %s, and nothing is saved without a choice', async (_how, now) => {
    api.logins.mockResolvedValueOnce([login('shop'), login('bank')]).mockResolvedValue(now)
    const { loadAgain } = openEntry()
    fireEvent.click(await box('shop'))
    fireEvent.click(await box('bank'))
    await loadAgain()
    expect(await screen.findByText(/since you ticked it/)).toBeInTheDocument()
    save()
    expect(await screen.findByText(/A website login you ticked was replaced or deleted/)).toBeInTheDocument()
    expect(api.update).not.toHaveBeenCalled()

    fireEvent.click(screen.getByRole('button', { name: 'Remove' }))
    expect(screen.queryByText(/since you ticked it/)).not.toBeInTheDocument()
    save()
    expect(await savedLogins()).toEqual(['bank.v1'])
  })

  it('gives its place to the new login of the same name when that is ticked', async () => {
    api.logins.mockResolvedValueOnce([login('shop')]).mockResolvedValue([login('shop', { reference: 'shop.v2', version: 2 })])
    const { loadAgain } = openEntry()
    fireEvent.click(await box('shop'))
    await loadAgain()
    const boxes = (await field()).getAllByRole('checkbox')
    expect(boxes).toHaveLength(2)
    expect(boxes[0]).toBeDisabled()
    expect(boxes[1]).not.toBeChecked()
    fireEvent.click(boxes[1])
    expect((await field()).getAllByRole('checkbox')).toHaveLength(1)
    save()
    expect(await savedLogins()).toEqual(['shop.v2'])
  })
})

describe('Logins that can’t be checked', () => {
  it('doesn’t call a saved login replaced or deleted, and keeps it in the next save', async () => {
    api.logins.mockResolvedValueOnce([login('shop'), login('bank')]).mockRejectedValueOnce(new ApiError(503, 'store locked'))
    // The server can't read its store: it says "not valid" for every approval.
    const { loadAgain } = openEntry([approval('shop', false)])
    await box('shop')
    await loadAgain()
    expect(await screen.findByText(/can’t be checked right now/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Retry' })).toBeInTheDocument()
    expect(screen.queryByText(ENDED)).not.toBeInTheDocument()
    expect(await box('shop')).toBeChecked()

    fireEvent.click(await box('bank'))
    save()
    expect(await savedLogins()).toEqual(['shop.v1', 'bank.v1'])
  })

  it('says it once a list that did load shows the login as gone', async () => {
    api.logins
      .mockResolvedValueOnce([login('shop')]).mockRejectedValueOnce(new ApiError(503, 'store locked')).mockResolvedValue([])
    const { loadAgain } = openEntry([approval('shop', false)])
    await box('shop')
    await loadAgain()
    fireEvent.click(await screen.findByRole('button', { name: 'Retry' }))
    expect(await screen.findByText('No longer valid: this login was replaced or deleted.')).toBeInTheDocument()
    expect(screen.queryByText(/can’t be checked right now/)).not.toBeInTheDocument()
  })
})
