// McpServerModal.confirmDialog.r8.test.tsx — R8 RED (V-7 screen part).
//
// Oracle: the lead's steer (Mac hands-on V-7): the "runs a program"
// warning dialog clips its text at 1440 — the kit AlertDialog caps the box
// at max-w-md (448px) and the sm+ footer lays the two long buttons
// ("Use a network address instead" / "I understand, continue") out in one
// non-wrapping row, wider than the box. The steer's allowance applies:
// jsdom cannot measure layout, so this pins the class rule — this dialog's
// box must not stay capped at the 448px default (a wider content class) or
// its footer must stop being a row inside that cap (drop `sm:flex-row`;
// the kit's DEFAULT footer already carries `flex flex-col … sm:flex-row`,
// which stacks only below sm and rows inside the 448px box at sm+ — the
// clipped shape itself, so a plain flex-col check would pass the defect).
// The measured 1440px fact stays with the frontend visual pass — listed
// "needs visual check" in the round-8 report.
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

    // Either remedy removes the 1440 clip:
    //  - the box is widened past the bare 448px cap (max-w-lg or larger);
    //  - or the footer no longer lays the two long buttons out in a row
    //    inside that cap — the kit's default footer IS `flex flex-col …
    //    sm:flex-row …`, which stacks only below sm and rows from sm inside
    //    the 448px box: exactly the clipped shape the Mac saw, so a plain
    //    "has flex-col" check would pass the defect. The stacking remedy
    //    therefore requires the footer to drop its `sm:flex-row`.
    const widened = /max-w-(lg|xl|2xl|3xl|4xl|\[)/.test(classes) || /max-w-\[[^"]*px\]/.test(classes)
    const footer = dialog.querySelector('[class*="flex-col"], [class*="sm\\:flex-row"]')
    const footerIsRowInsideCap =
      footer !== null && /(?:^|\s)sm:flex-row(?:\s|$)/.test(footer.className)
    expect(
      widened || (footer !== null && !footerIsRowInsideCap),
      `V-7: the "runs a program" dialog clips its text at 1440 under the bare max-w-md + sm:flex-row footer; the box must be widened past 448px or the footer must stop being a row inside that cap, got dialog classes: ${classes}`,
    ).toBe(true)
  })
})
