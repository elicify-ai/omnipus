// composeAskMessage.test.ts — the ask message text (epic #2054,
// part-stage4.md M-9 / M-B6, test-plan row M-T08) — SECOND PASS, text-only.
//
// Rewritten per founder Q136 (3 Dec 10:54Z) and the Chief Architect's ruling
// (3 Dec 10:59Z, relayed in office-spec/dev/tc-logs/msg-content.txt): NO
// picture in stage 4. The ask message carries as text the file path, the
// exact place, the MARKED CONTENT itself, and the request. The old image
// framing note (M-9 as first written: "says an image of the marked area was
// sent…") has no anchor anymore — an ask that sends no image must not speak
// of one — so the note-ordering row of pass 1 is gone and M-B6 is tightened:
// for image-free inputs the composition introduces NO image/picture/screenshot
// wording at all (the UAT lesson's banned shapes all named the image).
//
// RECONCILIATION (second pass, same test author; implementation by lane C
// landed as 34af96d18/61e567c84/17e62e114): the pack's assumed content shape
// was string[]; the landed module takes the marked content as one STRING
// (lines separated by \n — the join lives in place.ts::formatExcelContent)
// and an optional context line. Rows below were reshaped to the landed
// signature; no oracle was weakened. The content CUT rows moved to
// place.test.ts (capMarkedContent) — the landed cut lives there, applied when
// the content is built, not inside composeAskMessage.
//
// Oracle (ruling relay, not implementation output at write time):
//   1. a file line carrying the workspace-relative path EXACTLY as
//      LibraryEntry.path carries it (forward-slash separated —
//      contracts/components/schemas/LibraryEntry.yaml::path),
//   2. a place line (M-9's pinned vocabulary — see place.test.ts),
//   3. a Content block: each line quoted with "> " (the ruling's exact
//      marker), ordered between the place and the request; no content (the
//      Word posture — "the place line already quotes the selected text") adds
//      no quoted block,
//   4. the person's request VERBATIM,
//   5. content is CUT at 8,000 characters with a visible note — asserted at
//      the cut's real seam, place.test.ts::capMarkedContent.
// Whether the MESSAGE also carries a cut marker is not said (the ruling's
// "visible note" location was ambiguous); the landed choice is the content
// text itself — see the report.
//
// Assumed module (landed): ./composeAskMessage.ts
//   composeAskMessage({ path: string, place: string, context?: string,
//                       content?: string, request: string }) → string

import { describe, it, expect } from 'vitest'
import { composeAskMessage } from './composeAskMessage'

// LibraryEntry.path shape: workspace-relative, forward-slash separated,
// including a directory component (LibraryEntry.yaml).
const PATH = 'reports/q4/plan.xlsx'
const PLACE = 'Sheet "Sales", cells B2:F11'
// The marked content as the wrapper hands it over: one line per row,
// cells separated by " | " (place.ts::formatExcelContent).
const CONTENT = 'Q1 | Q2 | Q3\n12 | 47 | 83'
const REQUEST = 'Move the totals row under the December column'

function compose(overrides: Partial<{ path: string; place: string; content: string; request: string }> = {}): string {
  return composeAskMessage({ path: PATH, place: PLACE, content: CONTENT, request: REQUEST, ...overrides })
}

describe('composeAskMessage — M-9 fixed message shape, text-only', () => {
  const msg = compose()

  it('carries the file path verbatim (workspace-relative, forward slashes, directories intact)', () => {
    expect(msg).toContain(PATH)
  })

  it('carries the place line exactly as specced (M-9 vocabulary)', () => {
    expect(msg).toContain(PLACE)
  })

  it("carries the person's request verbatim (no rewriting, no trimming into prose)", () => {
    expect(msg).toContain(REQUEST)
  })

  it('quotes every content line with the ruling\'s "> " marker', () => {
    for (const line of CONTENT.split('\n')) {
      expect(msg).toContain(`> ${line}`)
    }
  })

  it('orders the blocks: file line, place line, content block, request', () => {
    const [firstLine, secondLine] = CONTENT.split('\n')
    const iPath = msg.indexOf(PATH)
    const iPlace = msg.indexOf(PLACE)
    const iFirstContent = msg.indexOf(`> ${firstLine}`)
    const iReq = msg.indexOf(REQUEST)
    expect(iPath).toBeGreaterThanOrEqual(0)
    expect(iPlace).toBeGreaterThan(iPath)
    expect(iFirstContent).toBeGreaterThan(iPlace)
    expect(iReq).toBeGreaterThan(iFirstContent)
    // The content lines keep their own order between place and request.
    const iSecondContent = msg.indexOf(`> ${secondLine}`)
    expect(iSecondContent).toBeGreaterThan(iFirstContent)
    expect(iSecondContent).toBeLessThan(iReq)
  })

  it('no content (the Word posture) adds no quoted block, and the remaining blocks keep their order', () => {
    const wordMsg = compose({ content: undefined, place: 'Selected text: "Fix the third paragraph"' })
    expect(wordMsg).not.toMatch(/^> /m)
    const iPath = wordMsg.indexOf(PATH)
    const iPlace = wordMsg.indexOf('Selected text: "Fix the third paragraph"')
    const iReq = wordMsg.indexOf(REQUEST)
    expect(iPlace).toBeGreaterThan(iPath)
    expect(iReq).toBeGreaterThan(iPlace)
  })

  it('Q136: the composition introduces no image wording at all — no picture exists in stage 4 (M-B6 as amended)', () => {
    // Inputs are image-free, so any image/picture/screenshot word in the
    // output was ADDED by the composition — exactly what the removed picture
    // forbids (the old framing note claimed "an image was sent"; that claim
    // is now false in every case). The request travels verbatim, so this ban
    // deliberately does not extend to callers' own image-worded inputs — it
    // holds for every input the composer itself builds from.
    expect(msg).not.toMatch(/image|picture|screenshot/i)
  })

  it('the composition is constant — same input, same message, for every model', () => {
    expect(compose()).toBe(msg)
  })
})
