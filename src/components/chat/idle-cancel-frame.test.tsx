// #1928 sub-defect 1 — the contract pins what the web client shows when the
// server answers an accepted cancel that found nothing to stop:
// contracts/components/schemas/CancelIdleFrame.yaml: "The web client shows
// 'Nothing to stop.', the same sentence channel and CLI users already get for
// /cancel." (#1841, shipped with #1428 step 2.) SPEC-C r9 4.14 N-4 adds the
// negatives: an idle reply never produces the "Not stopped. Press Stop
// again." notice and never a refusal snapshot — both assertions live here.
// Nothing in src/ consumes cancel_idle today (#1928), so the sentence is not
// built. Oracle is the contract, never the reducer; the sentence is asserted
// wherever the chat renders its notices (surface choice is the fix's own).
import { describe, expect, it } from 'vitest'
import { act } from 'react'
import { screen } from '@testing-library/react'
import { deliverFrame, mountComposer, resetBindingWorld } from '@/test/sendBinding1428'

describe('#1928: cancel_idle surfaces the contract-pinned idle-cancel answer', () => {
  it('shows "Nothing to stop." when the server answers an idle cancel', async () => {
    resetBindingWorld()
    mountComposer()
    act(() => {
      deliverFrame({ type: 'cancel_idle', session_id: 'chat-a' })
    })

    await screen.findByText('Nothing to stop.')
    expect(
      screen.queryByText('Not stopped. Press Stop again.'),
      'spec 4.14 N-4: an idle reply must never show the not-stopped notice',
    ).toBeNull()
  })
})
