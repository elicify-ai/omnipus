// The effort level is named from what the message box has already loaded,
// and never where the message box has no level of its own.
import { afterEach, expect, it, vi } from 'vitest'
import type { ReactElement } from 'react'
import { act, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { PROVIDERS_CATALOG_QUERY_KEY } from '@/lib/providersCatalogQuery'
import { useChatStore } from '@/store/chat'
import { ConversationKindContext } from './conversationSource'
import { NoAnswerNotice } from './NoAnswerNotice'

const catalog = {
  providers: [
    { id: 'one', models: [{ id: 'shared', reasoning: { levels: ['low', 'high'], switch: false } }, { id: 'on-off', reasoning: { levels: [], switch: true } }] },
    { id: 'two', models: [{ id: 'shared', reasoning: null }] },
  ],
}

function show(ui: ReactElement, model: string | null, provider: string | null, loaded = true) {
  const fetched = vi.fn(async () => new Response('{}', { status: 500 }))
  vi.stubGlobal('fetch', fetched)
  act(() => { useChatStore.setState({ nextModel: model, nextModelProvider: provider }) })
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  if (loaded) client.setQueryData(PROVIDERS_CATALOG_QUERY_KEY, catalog)
  render(<QueryClientProvider client={client}>{ui}</QueryClientProvider>)
  return fetched
}
afterEach(() => { vi.unstubAllGlobals() })

it.each([
  ['the provider that offers levels', 'shared', 'one', true],
  ['the same name at a provider without levels', 'shared', 'two', false],
  ['the same name with no provider known', 'shared', null, false],
  ['a model that only switches thinking on or off', 'on-off', 'one', true],
])('%s', (_name, model, provider, named) => {
  const fetched = show(<NoAnswerNotice />, model, provider)
  const text = screen.getByTestId('no-answer-notice').textContent ?? ''
  expect(text.includes('Choose a lower effort level or another model, then')).toBe(named)
  expect(text.includes('Choose another model, then')).toBe(!named)
  expect(fetched, 'the notice loads nothing itself').not.toHaveBeenCalled()
})

it('is announced politely, never as an alert', () => {
  show(<NoAnswerNotice />, 'shared', 'one')
  expect(screen.getByRole('status')).toBe(screen.getByTestId('no-answer-notice'))
  expect(screen.queryByRole('alert')).toBeNull()
})

it('names no level before the model list is there', () => {
  show(<NoAnswerNotice />, 'shared', 'one', false)
  expect(screen.getByTestId('no-answer-notice')).toHaveTextContent('Choose another model, then send your message again.')
})

it('names no level where the message box has none', () => {
  show(<ConversationKindContext.Provider value="room"><NoAnswerNotice /></ConversationKindContext.Provider>, 'shared', 'one')
  expect(screen.getByTestId('no-answer-notice')).toHaveTextContent('Choose another model, then send your message again.')
})
