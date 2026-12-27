/**
 * The Protection card's help sentence. Oracle: the decided sentence, not the
 * previous "untrusted tool output" line.
 */
import { describe, it, expect, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { PromptGuardSection } from './PromptGuardSection'

vi.mock('@/lib/api', () => ({
  fetchPromptGuardLevel: vi.fn(async () => 'medium'),
}))

describe('PromptGuardSection — help sentence', () => {
  it('says how text from outside is checked, and does not say untrusted', async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <QueryClientProvider client={client}>
        <PromptGuardSection draft={{ value: 'medium', onChange: () => {}, fieldId: 'protection-level' }} />
      </QueryClientProvider>,
    )
    expect(
      await screen.findByText(
        'Controls how text from web pages and files is checked before an agent reads it.',
      ),
    ).toBeInTheDocument()
    expect(document.body.textContent ?? '').not.toMatch(/untrusted/i)
  })
})
