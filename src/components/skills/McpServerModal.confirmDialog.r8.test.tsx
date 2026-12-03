// McpServerModal.confirmDialog.r8.test.tsx — R8 RED (V-7 screen part).
//
// Oracle: the lead's steer (Mac hands-on V-7): the "runs a program"
// warning dialog clips its text at 1440 — the kit AlertDialog caps the box
// at max-w-md (448px) and the sm+ footer lays the two long buttons
// ("Use a network address instead" / "I understand, continue") out in one
// non-wrapping row, wider than the box. The steer's allowance applies:
// jsdom cannot measure layout, so this pins the class rule — this dialog's
// box must not stay capped at the 448px default (a wider content class) or
// its footer must stack from sm (flex-col). The measured 1440px fact stays
// with the frontend visual pass — listed "needs visual check" in the
// round-8 report.
//
// RED today: McpServerModal renders the ConfirmDialog with no content
// className at all, so the kit's bare max-w-md + sm:flex-row footer apply.
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'

const addToast = vi.fn()

vi.mock('@/store/ui', () => ({
  useUiStore: () => ({ addToast }),
}))

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    addMcpServer: vi.fn(),
    updateMcpServer: vi.fn(),
    testMcpServer: vi.fn(),
    fetchMcpServers: vi.fn(async () => []),
    fetchSkills: vi.fn(async () => []),
    fetchTools: vi.fn(async () => []),
    deleteSkill: vi.fn(),
    deleteMcpServer: vi.fn(),
    isApiError: actual.isApiError,
  }
})

import { McpServerModal } from './McpServerModal'

function makeClient() {
  return new QueryClient({ defaultOptions: { queries: { retry: false } } })
}

async function openConfirmDialog() {
  const user = userEvent.setup()
  render(
    <QueryClientProvider client={makeClient()}>
      <McpServerModal open={true} onOpenChange={() => {}} />
    </QueryClientProvider>,
  )
  await user.click(screen.getByTestId('mode-local'))
  return user
}

beforeEach(() => {
  vi.clearAllMocks()
})

describe('V-7 — the runs-a-program confirm dialog keeps its text and buttons readable at 1440', () => {
  it('the dialog renders with both long buttons (instrument)', async () => {
    await openConfirmDialog()
    expect(await screen.findByRole('alertdialog')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Use a network address instead' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'I understand, continue' })).toBeInTheDocument()
  })

  it('the dialog box is not left at the bare 448px cap for its two long buttons', async () => {
    await openConfirmDialog()
    const dialog = await screen.findByRole('alertdialog')
    await waitFor(() => expect(dialog.className).toBeTruthy())
    const classes = dialog.className

    const widened = /max-w-(lg|xl|2xl|3xl|4xl|\[)/.test(classes) || /max-w-\[[^"]*px\]/.test(classes)
    const footer = dialog.querySelector('.sm\\:flex-row, [class*="sm:flex-row"]')
    const footerStacksFromSm = footer !== null && /flex-col/.test(footer.className)
    expect(
      widened || footerStacksFromSm,
      `V-7: the "runs a program" dialog clips its text at 1440 under the bare max-w-md + sm:flex-row footer; the box must be widened or the footer stacked from sm, got dialog classes: ${classes}`,
    ).toBe(true)
  })
})
