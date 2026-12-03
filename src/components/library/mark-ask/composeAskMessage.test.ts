// composeAskMessage.test.ts — the ask message text (epic #2054,
// part-stage4.md M-9 / M-B6, test-plan row M-T08).
//
// Oracle: part-stage4.md M-9 — one fixed shape, appended in this order:
//   1. a file line carrying the workspace-relative path EXACTLY as
//      LibraryEntry.path carries it (forward-slash separated —
//      contracts/components/schemas/LibraryEntry.yaml::path),
//   2. a place line (M-9's pinned vocabulary — see place.test.ts),
//   3. the person's request VERBATIM,
//   4. a short constant framing note appended AFTER them that names the place
//      again.
// M-B6: the note must never assert the image arrived — the annotate flow's
// UAT lesson that M-9 cites (browserAnnotate.ts lines 160–186): the note may
// say an image was sent and defer to the server's unavailable-attachment
// note, but must not claim the model sees/sees-through/has received the
// image. The three banned unconditional claim shapes below are that lesson's
// false wordings (the old "attached image is the source of truth" wording and
// its siblings); exact wording itself stays the implementer's under the
// omnipus-voice skill and is NOT pinned here (see the lane C report).
//
// Per the Chief Architect's ruling the picture is OUT until the founder
// answers, so no row asserts image attachment plumbing — only the TEXT shape,
// which M-9 defines independently of whether the picture ships.
//
// Assumed module: ./composeAskMessage.ts (RED — does not exist yet;
// assumption listed in the lane C report).

import { describe, it, expect } from 'vitest'
import { composeAskMessage } from './composeAskMessage'

// LibraryEntry.path shape: workspace-relative, forward-slash separated,
// including a directory component and a space-free name (LibraryEntry.yaml).
const PATH = 'reports/q4/plan.docx'
const PLACE = 'Sheet "Sales", cells B2:F11'
const REQUEST = 'Move the totals row under the December column'

describe('composeAskMessage — M-9 fixed message shape', () => {
  const msg = composeAskMessage({ path: PATH, place: PLACE, request: REQUEST })

  it('carries the file path verbatim (workspace-relative, forward slashes, directories intact)', () => {
    expect(msg).toContain(PATH)
  })

  it('carries the place line exactly as specced (M-9 vocabulary)', () => {
    expect(msg).toContain(PLACE)
  })

  it("carries the person's request verbatim (no rewriting, no trimming into prose)", () => {
    expect(msg).toContain(REQUEST)
  })

  it('orders the blocks: file line, then place line, then request, with the place named again only after the request (the appended note)', () => {
    const iPath = msg.indexOf(PATH)
    const iPlace = msg.indexOf(PLACE)
    const iReq = msg.indexOf(REQUEST)
    expect(iPath).toBeGreaterThanOrEqual(0)
    expect(iPlace).toBeGreaterThan(iPath)
    expect(iReq).toBeGreaterThan(iPlace)
    const iPlaceAgain = msg.indexOf(PLACE, iReq)
    expect(iPlaceAgain).toBeGreaterThan(iReq)
  })

  it('M-B6: no unconditional arrival claim — the UAT-killed wordings are absent', () => {
    // The three false shapes the annotate UAT finding banned and M-9/M-B6
    // carry over: claiming the image shows something, is the source of truth,
    // or arrived. A conditional note ("if you can see it…") is the blessed
    // posture and matches none of these.
    expect(msg).not.toMatch(/the (attached |marked )?(image|picture|screenshot) (shows|is the source of truth|arrived)\b/i)
    expect(msg).not.toMatch(/\byou (can|will) see (the|exactly what is in the) (marked )?(image|picture|screenshot)\b/i)
  })

  it('M-B6: the composition is constant for every model — no model/vision input, same input same message', () => {
    expect(composeAskMessage({ path: PATH, place: PLACE, request: REQUEST })).toBe(msg)
  })
})
