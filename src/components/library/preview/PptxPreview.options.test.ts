// PptxPreview.options.test.ts — the renderer options pin and the not-shown
// marking contract (spec part P: P-5, P-2, P-11, P-6 tail / ruling 8, T2;
// chief's rulings 7 and 12).
//
// Oracles (never the implementation):
//   - P-5: the wrapper passes EXACTLY, in one place:
//       externalMedia: 'block'   (the README default is 'allow', so omitting
//                                 it silently enables external fetches),
//       zipLimits: RECOMMENDED_ZIP_LIMITS  (decompression-bomb bounds),
//       pdfjs: false             (the EMF-PDF fallback uses blob Workers and
//                                 remote PDF.js assets; disabled in stage 1 —
//                                 ruling 8/QA-7).
//     "A unit test asserts these three options; changing one fails the test."
//   - P-11 / ruling 7: the deck renders at the renderer's 'contain' fit, no
//     zoom UI; no bundled fonts (no fontFaces option).
//   - P-2: @aiden0z/pptx-renderer is imported by exactly one module
//     (src/office-render/pptx.ts) so the viewer can be swapped there — the
//     pane-side wrapper imports none of it.
//   - Ruling 8 (P-6 tail): every object the viewer cannot draw gets a visible
//     "Not shown in preview" mark — the renderer's own placeholder boxes are
//     rewritten to the product wording, and an empty picture-positioned box
//     (EMF/WMF vector with pdfjs off) is marked by position match.
//
// Seam contract as LANDED by A1 (dac145252) — the pack pins it:
//   the options live in src/office-render/pptx.ts as PPTX_VIEWER_OPTIONS
//   (exactly three keys; the 'contain' fit is applied by renderPptx, not
//   carried on the options object); the marking functions are
//   markRendererPlaceholders(root) and markSlide(slideEl, slide); the
//   product wording is NOT_SHOWN_IN_PREVIEW (src/office-render/protocol.ts).
//
// Baseline note: authored against f5fa94e1d against assumed names
// (PPTX_RENDERER_OPTIONS on the wrapper); adapted to A1's landed seam. With
// the pins landed (package installed), these rows are REGRESSION GUARDS for
// the options pin (green by design); the marking rows exercise real
// functions on a real DOM and stay meaningful whichever side lands first.

import { describe, it, expect } from 'vitest'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { markRendererPlaceholders, markSlide, PPTX_VIEWER_OPTIONS } from '@/office-render/pptx'
import { NOT_SHOWN_IN_PREVIEW } from '@/office-render/protocol'
import type { SlideNode } from '@aiden0z/pptx-renderer'

// Widened read of the options object: the assertions below own the shape
// contract, so the test does not depend on the export's static type.
const OPTS = PPTX_VIEWER_OPTIONS as Record<string, unknown>

describe('PptxPreview — the renderer options are pinned in one place (P-5, T2)', () => {
  it("the options are exactly { externalMedia: 'block', zipLimits: RECOMMENDED_ZIP_LIMITS, pdfjs: false } — nothing else on the object", async () => {
    // The renderer's own constant, imported from the pinned package — the
    // assertion is that the wrapper passes THE PACKAGE'S limits object, not
    // hand-copied numbers (P-5: "zipLimits: RECOMMENDED_ZIP_LIMITS").
    const renderer = (await import('@aiden0z/pptx-renderer')) as {
      RECOMMENDED_ZIP_LIMITS: Record<string, number>
    }
    expect(PPTX_VIEWER_OPTIONS).toEqual({
      externalMedia: 'block',
      zipLimits: renderer.RECOMMENDED_ZIP_LIMITS,
      pdfjs: false,
    })
  })

  it('externalMedia is the string "block" — the README default "allow" must not survive anywhere', () => {
    expect(OPTS.externalMedia, 'omitting it silently enables external fetches (P-5)').toBe('block')
  })

  it('pdfjs is exactly false — not undefined, not 0, not "false" (P-5: the EMF-PDF fallback is disabled)', () => {
    expect(OPTS.pdfjs).toBe(false)
  })

  it('zipLimits is the package’s RECOMMENDED_ZIP_LIMITS object (identity, not a copy with drifted numbers)', async () => {
    const renderer = (await import('@aiden0z/pptx-renderer')) as {
      RECOMMENDED_ZIP_LIMITS: Record<string, number>
    }
    expect(OPTS.zipLimits).toBe(renderer.RECOMMENDED_ZIP_LIMITS)
  })

  it('no fontFaces option is passed (ruling 7: no bundled fonts in stage 1)', () => {
    expect(
      Object.keys(OPTS),
      'font bundling is a later decision (ruling 7); the wrapper passes none',
    ).not.toContain('fontFaces')
  })

  it('no zoom or fit option rides on the pinned options object (P-11, ruling 7: no zoom control in stage 1)', () => {
    expect(
      Object.keys(OPTS),
      'no zoomPercent/zoom/fitMode key among the pinned options',
    ).not.toEqual(expect.arrayContaining([expect.stringMatching(/zoom|fit/i)]))
  })

  it("characterization test: the 'contain' fit is applied by renderPptx (P-11), not carried on the options object", () => {
    // P-11's fit decision has no runtime surface a jsdom unit can drive (the
    // viewer renders in the host frame), so the fit pin reads the one module
    // that applies it. Labelled characterization: it pins the landed
    // decision; the browser gate is the verification row.
    const root = resolve(process.cwd())
    const source = readFileSync(`${root}/src/office-render/pptx.ts`, 'utf8')
    expect(source, 'P-11: the deck renders at the renderer’s contain fit').toContain("fitMode: 'contain'")
  })
})

describe('PptxPreview — the renderer is imported by exactly one module (P-2)', () => {
  it('the pane-side wrapper imports none of @aiden0z/pptx-renderer; src/office-render/pptx.ts owns the import', () => {
    const root = resolve(process.cwd())
    const wrapper = readFileSync(`${root}/src/components/library/preview/PptxPreview.tsx`, 'utf8')
    expect(wrapper, 'P-2: swapping the viewer must not touch the pane component').not.toMatch(
      /^\s*import\s[^;]*@aiden0z\/pptx-renderer/m,
    )
    const owner = readFileSync(`${root}/src/office-render/pptx.ts`, 'utf8')
    expect(owner, 'the swap point is src/office-render/pptx.ts').toContain('@aiden0z/pptx-renderer')
  })
})

describe('PptxPreview — objects the viewer cannot draw get the visible not-shown mark (ruling 8)', () => {
  it('the renderer’s own placeholder box ("Image not found") is rewritten to the product wording', () => {
    const root = document.createElement('div')
    const box = document.createElement('div')
    box.textContent = 'Image not found'
    root.appendChild(box)
    expect(markRendererPlaceholders(root), 'one box rewritten').toBe(1)
    expect(box.textContent, 'the person sees the product wording, not the renderer’s').toBe(NOT_SHOWN_IN_PREVIEW)
    expect(markRendererPlaceholders(root), 'an already-marked box is not counted twice').toBe(0)
  })

  it('a whole-slide renderer failure ("Slide 3: Render Error …") becomes "Slide 3: not shown in preview"', () => {
    const root = document.createElement('div')
    const box = document.createElement('div')
    box.textContent = 'Slide 3: Render Error - unsupported format'
    root.appendChild(box)
    expect(markRendererPlaceholders(root)).toBe(1)
    expect(box.textContent).toBe('Slide 3: not shown in preview')
  })

  it('ordinary content is left untouched (no false marks)', () => {
    const root = document.createElement('div')
    const text = document.createElement('div')
    text.textContent = 'Quarterly review'
    root.appendChild(text)
    expect(markRendererPlaceholders(root), 'normal slide text is never marked').toBe(0)
    expect(text.textContent).toBe('Quarterly review')
  })

  it('an empty box at a picture’s position (EMF/WMF vector, pdfjs off) is marked by position match', () => {
    const slideEl = document.createElement('div')
    const emptyPictureBox = document.createElement('div')
    emptyPictureBox.style.position = 'absolute'
    emptyPictureBox.style.left = '10px'
    emptyPictureBox.style.top = '20px'
    emptyPictureBox.style.width = '30px'
    emptyPictureBox.style.height = '40px'
    slideEl.appendChild(emptyPictureBox)
    const slide = {
      nodes: [
        {
          nodeType: 'picture',
          position: { x: 10, y: 20 },
          size: { w: 30, h: 40 },
        },
      ],
    } as unknown as { nodes: readonly SlideNode[] }
    expect(markSlide(slideEl, slide), 'the undrawn picture is marked').toBe(1)
    expect(emptyPictureBox.textContent).toBe(NOT_SHOWN_IN_PREVIEW)
  })

  it('a positioned box with a background image or content is NOT marked (only truly empty picture boxes are)', () => {
    const slideEl = document.createElement('div')
    const withBackground = document.createElement('div')
    withBackground.style.position = 'absolute'
    withBackground.style.left = '10px'
    withBackground.style.top = '20px'
    withBackground.style.width = '30px'
    withBackground.style.height = '40px'
    // The row's predicate is "the box HAS a background image", so any URL
    // form tests it; a plain path URL is used because the design-system
    // colour lock refuses image data: URLs in TypeScript outright
    // (ts-colors/unsupported cannot be baselined).
    withBackground.style.backgroundImage = 'url(/slide-media/picture-bg.png)'
    slideEl.appendChild(withBackground)
    const withContent = document.createElement('div')
    withContent.style.position = 'absolute'
    withContent.style.left = '10px'
    withContent.style.top = '20px'
    withContent.style.width = '30px'
    withContent.style.height = '40px'
    withContent.appendChild(document.createElement('span'))
    slideEl.appendChild(withContent)
    const slide = {
      nodes: [{ nodeType: 'picture', position: { x: 10, y: 20 }, size: { w: 30, h: 40 } }],
    } as unknown as { nodes: readonly SlideNode[] }
    expect(markSlide(slideEl, slide), 'drawn boxes are never marked').toBe(0)
    expect(withBackground.textContent).toBe('')
    expect(withContent.querySelector('span')).not.toBeNull()
  })

  it('a picture node with no matching empty box is not marked (the count counts real marks only)', () => {
    const slideEl = document.createElement('div')
    const slide = {
      nodes: [{ nodeType: 'picture', position: { x: 500, y: 500 }, size: { w: 100, h: 100 } }],
    } as unknown as { nodes: readonly SlideNode[] }
    expect(markSlide(slideEl, slide)).toBe(0)
  })
})
