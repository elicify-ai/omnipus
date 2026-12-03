// MarkAskComposer.test.tsx — the ask composer (epic #2054, part-stage4.md
// M-6 / M-13 (focus parts), test-plan row M-T07).
//
// Oracle: part-stage4.md M-6 — a small composer shaped like the annotate
// flow's popover precedent (BrowserLiveAnnotatePopover.tsx): the auto-filled
// place line as EDITABLE text, a REQUIRED request textarea (Send disabled
// until the request has content), Cancel and Send; Escape or Cancel discards;
// while sending the controls are disabled and the button shows progress;
// failure leaves the draft intact with the reason shown (silent-failure rule:
// no failure without a visible sentence). M-11 adds the inline Refresh action
// when the send was blocked by file drift. Retry after failure is the
// boundary table's "Upload fails … retry by pressing Send again" (M-7).
//
// NOT tested here: a picture/thumbnail row — founder Q136 (3 Dec 10:54Z)
// removed the picture from stage 4 entirely (second pass; the pass-1 note
// "OUT until the founder answers" is resolved: the answer is NO).
//
// NEW in the second pass (Chief Architect ruling 3 Dec 10:59Z, relayed in
// office-spec/dev/tc-logs/msg-content.txt): the composer shows the marked
// content itself, READ-ONLY; content beyond the 8,000-character cap is cut
// with a VISIBLE note (the ruling's words; the note's wording stays the
// implementer's under omnipus-voice — asserted with a noun-level regex).
//
// Assumed component: ./MarkAskComposer.tsx (RED — does not exist yet;
// assumption listed in the lane C report):
//   export function MarkAskComposer(props: ComposerProps)
// Accessible names assumed (the design system requires them): "Place",
// "Request", "Send", "Cancel", "Refresh"; the Send button carries
// aria-busy="true" while sending (the "shows progress" contract the test can
// see — flagged as an assumption in the lane C report). The content is shown
// as element text or as a read-only/disabled field — both accepted (the
// read-only property is what the ruling pins, not the element kind).

import { describe, it, expect, vi } from 'vitest'
import { render, screen, fireEvent } from '@testing-library/react'
import { MarkAskComposer } from './MarkAskComposer'

interface ComposerProps {
  place: string
  content: string[]
  sending: boolean
  error?: string | null
  onCancel: () => void
  onSubmit: (draft: { place: string; request: string }) => void
  onRefresh?: () => void
}

const PLACE = 'Sheet "Sales", cells B2:F11'
const REQUEST = 'Move the totals row under the December column'

function renderComposer(overrides: Partial<ComposerProps> = {}) {
  const props: ComposerProps = {
    place: PLACE,
    content: [],
    sending: false,
    error: null,
    onCancel: vi.fn(),
    onSubmit: vi.fn(),
    ...overrides,
  }
  const utils = render(<MarkAskComposer {...props} />)
  return { ...utils, props }
}

function typeRequest(text: string) {
  fireEvent.change(screen.getByRole('textbox', { name: /request/i }), { target: { value: text } })
}

function getSendButton() {
  return screen.getByRole('button', { name: /send/i }) as HTMLButtonElement
}

describe('MarkAskComposer — M-6', () => {
  it('opens with the place line auto-filled into the Place field', () => {
    renderComposer()
    expect(screen.getByRole('textbox', { name: /place/i })).toHaveValue(PLACE)
  })

  it('the place line is editable, not read-only', () => {
    renderComposer()
    const place = screen.getByRole('textbox', { name: /place/i })
    fireEvent.change(place, { target: { value: 'Sheet "Sales", cells C3:D4' } })
    expect(place).toHaveValue('Sheet "Sales", cells C3:D4')
  })

  it('Send stays disabled until the request has content (required request, M-6)', () => {
    renderComposer()
    expect(getSendButton()).toBeDisabled()
    typeRequest(REQUEST)
    expect(getSendButton()).toBeEnabled()
  })

  it('Send submits exactly the edited place and the typed request', () => {
    const { props } = renderComposer()
    fireEvent.change(screen.getByRole('textbox', { name: /place/i }), { target: { value: 'Slide 4, shape id 12' } })
    typeRequest(REQUEST)
    fireEvent.click(getSendButton())
    expect(props.onSubmit).toHaveBeenCalledTimes(1)
    expect(props.onSubmit).toHaveBeenCalledWith({ place: 'Slide 4, shape id 12', request: REQUEST })
  })

  it('Escape cancels (M-6: Escape or Cancel discards the mark)', () => {
    const { props } = renderComposer()
    typeRequest(REQUEST)
    fireEvent.keyDown(screen.getByRole('textbox', { name: /request/i }), { key: 'Escape' })
    expect(props.onCancel).toHaveBeenCalledTimes(1)
  })

  it('the Cancel button cancels', () => {
    const { props } = renderComposer()
    fireEvent.click(screen.getByRole('button', { name: /cancel/i }))
    expect(props.onCancel).toHaveBeenCalledTimes(1)
  })

  it('while sending, the controls are disabled and the Send button shows progress (aria-busy)', () => {
    renderComposer({ sending: true })
    expect(getSendButton()).toBeDisabled()
    expect(getSendButton()).toHaveAttribute('aria-busy', 'true')
    expect(screen.getByRole('button', { name: /cancel/i })).toBeDisabled()
    expect(screen.getByRole('textbox', { name: /place/i })).toBeDisabled()
    expect(screen.getByRole('textbox', { name: /request/i })).toBeDisabled()
  })

  it('a failure shows the reason sentence and leaves the draft intact (no silent failure, M-6)', () => {
    const { props, rerender } = renderComposer()
    typeRequest(REQUEST)
    const reason = 'The agent is busy — wait for it to finish, then send.'
    rerender(<MarkAskComposer {...props} error={reason} sending={true} />)
    expect(screen.getByText(reason)).toBeInTheDocument()
    // The draft survives the failed send (M-6: "failure leaves the draft intact"):
    expect(screen.getByRole('textbox', { name: /request/i })).toHaveValue(REQUEST)
    expect(screen.getByRole('textbox', { name: /place/i })).toHaveValue(PLACE)
  })

  it('after a failed send the composer returns to an enabled state so Send can be pressed again (retry, M-7)', () => {
    const { props, rerender } = renderComposer()
    typeRequest(REQUEST)
    rerender(<MarkAskComposer {...props} sending={true} />)
    expect(getSendButton()).toBeDisabled()
    rerender(<MarkAskComposer {...props} sending={false} error='Upload failed — nothing was sent.' />)
    expect(getSendButton()).toBeEnabled()
  })

  it('a drift refusal shows the inline Refresh action, and pressing it refreshes (M-11)', () => {
    const onRefresh = vi.fn()
    const { rerender } = renderComposer()
    rerender(<MarkAskComposer place={PLACE} content={[]} sending={false} error='The file changed since you opened it.' onCancel={vi.fn()} onSubmit={vi.fn()} onRefresh={onRefresh} />)
    fireEvent.click(screen.getByRole('button', { name: /refresh/i }))
    expect(onRefresh).toHaveBeenCalledTimes(1)
  })

  it('without a refresh handler there is no Refresh control (it is drift-specific)', () => {
    renderComposer({ error: null })
    expect(screen.queryByRole('button', { name: /refresh/i })).toBeNull()
  })

  it('shows the marked content, read-only (ruling 3 Dec 10:59Z: the composer shows it read-only)', () => {
    renderComposer({ content: ['Q1 | Q2 | Q3', '12 | 47 | 83'] })
    // The content is on screen — as element text (its own node or a block
    // holding all lines) or as a field value.
    const boxes = screen.getAllByRole('textbox') as HTMLTextAreaElement[]
    const asText = screen.queryByText(/Q1 \| Q2 \| Q3/)
    const asValue = boxes.find((b) => b.value?.includes('Q1 | Q2 | Q3'))
    expect(asText ?? asValue, 'the marked content is shown in the composer').toBeTruthy()
    // …and nothing EDITABLE carries it: any field holding a content line must
    // be read-only or disabled (the place and request fields are the only
    // editable ones the composer has).
    for (const box of boxes) {
      if (box.value?.includes('Q1 | Q2 | Q3')) {
        expect(box.hasAttribute('readonly') || box.hasAttribute('disabled')).toBe(true)
      }
    }
  })

  it('content beyond the 8,000-character cap shows a visible cut note (ruling: "cut at 8,000 characters with a visible note")', () => {
    renderComposer({ content: ['x'.repeat(9000)] })
    // Noun-level regex on purpose: the note's exact wording is the
    // implementer's under omnipus-voice; what the ruling pins is that the cut
    // is VISIBLE, not silent.
    expect(screen.getByText(/cut|truncat|8,?000|too long/i)).toBeInTheDocument()
  })

  it('content within the cap shows no cut note', () => {
    renderComposer({ content: ['Q1 | Q2 | Q3', '12 | 47 | 83'] })
    expect(screen.queryByText(/cut|truncat|8,?000|too long/i)).toBeNull()
  })
})
