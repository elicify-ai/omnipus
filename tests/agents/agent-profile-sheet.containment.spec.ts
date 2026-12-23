/**
 * agent-profile-sheet.containment.spec.ts — REAL BROWSER regression for the
 * #2132 checker finding F1 (locked-agent callouts overflow the profile
 * sheet). Test author lane, 2026-12-23; red on head 44389a3a4.
 *
 * F1, as measured by the checker (checker-fe-report-v2.md section F1, with
 * the geometry evidence in /workspace/logs/2132/checker-fe-evidence-
 * 20261223-v1/): in AgentProfile.tsx the two locked-agent Callouts
 * (data-testid="locked-banner", lines ~2371 and ~2379) pass
 * className="mx-[var(--space-5)] mt-[var(--space-3)]" while the shared
 * Callout (src/components/ui/callout.tsx:12) carries `flex w-full`. Inside
 * the sheet's flex column (AgentProfile.tsx ~2634) `w-full` resolves against
 * the sheet's content box and both side margins add on top, so the banner
 * box ends 32px (2 x space-5) beyond the sheet's right edge at every
 * measured width (375/390/410/1280), and at phone widths the note text is
 * clipped past the sheet edge (System note line to x=405, core note line to
 * x=391 at 390px, sheet ending at 390).
 *
 * What this spec asserts — on the real rendered DOM, with the real compiled
 * CSS (getBoundingClientRect and Range line rects, never class names), for
 * BOTH locked types (built-in core agent and System agent) at all four
 * widths the checker measured — phones 375/390/410 and desktop 1280:
 *   1. the banner box ends within the sheet (right edge, tolerance 0.5px)
 *      and starts within it (left edge);
 *   2. every rendered text line of the banner title and description sits
 *      inside the banner's own box (text-line containment, as the checker
 *      requires);
 *   3. no text line reaches past the sheet's right edge (the readability
 *      criterion the checker measured as noteOutside) nor left of it.
 *
 * The F61 oracles stay where they are: the role="status"/exact-text/no-alarm
 * colour assertions in src/components/agents/Finding-F61.locked-banner
 * .audit.test.tsx are untouched. This file only adds the containment
 * geometry, plus the minimal instrumentation (banner visible, role, exact
 * note text, Inter loaded) that keeps the measurements anchored to the real
 * informational Callout.
 *
 * Route: a component-harness page (sibling agent-profile-sheet.harness
 * .html/.tsx), built once by `vite build` and served by `vite preview` per
 * playwright.agent-profile-sheet.config.ts. The gateway API is answered by
 * the harness vite config's stub middleware (the same five-response stub set
 * the vitest audit suite mocks), so this spec does no page.route work and
 * the page needs no gateway.
 */

import { expect, test, type Page } from '@playwright/test'

type LockedKind = 'core' | 'system'

interface Rect {
  left: number
  top: number
  width: number
  height: number
  right: number
  bottom: number
}

interface Geometry {
  banner: Rect | null
  sheet: Rect | null
  titleLines: Rect[]
  descLines: Rect[]
  role: string | null
  text: string | null
  rootFont: string
  interLoaded: boolean
}

// The locked-agent fixtures (the same two agents the vitest audit suite
// mounts: Finding-F61.locked-banner.audit.test.tsx) live in the harness vite
// config, which serves them over the REAL fetchAgent zod contract
// (GET /api/v1/agents/:id). The spec keeps only the note strings: the
// containment assertions below must measure the real informational Callout
// with its real explanatory text, so the served payload and these literals
// cross-check each other.
const CORE_NOTE =
  'Identity and base instructions are protected. You can change the model, tool permissions, connectors and assigned skills.'
const SYSTEM_NOTE =
  'Identity and capabilities are fixed. Edit the instructions in Personality to change how this agent plans or reviews work.'

const HARNESS_PATH = '/tests/agents/agent-profile-sheet.harness.html'
// The tolerance the checker's geometry run used for containment comparisons.
const TOL = 0.5

// Both locked types at all four widths the checker measured — 375, 390,
// 410 (phones) and 1280 (desktop) — the eight F1 scenarios (CA ruling
// 2026-12-23 17:11Z extended the two-width brief to all four widths).
const SCENARIOS: Array<{ kind: LockedKind; width: number }> = [
  { kind: 'core', width: 375 },
  { kind: 'system', width: 375 },
  { kind: 'core', width: 390 },
  { kind: 'system', width: 390 },
  { kind: 'core', width: 410 },
  { kind: 'system', width: 410 },
  { kind: 'core', width: 1280 },
  { kind: 'system', width: 1280 },
]

/**
 * Measure the settled layout. The kit Sheet slides in with a CSS transition,
 * so wait until two consecutive samples (150ms apart) of the banner and
 * sheet rects agree, and wait for fonts first — text-line rects are only
 * meaningful with the real Inter metrics loaded.
 */
async function measureWhenSettled(page: Page): Promise<Geometry> {
  await page.evaluate(() => document.fonts.ready)
  await page.waitForFunction(
    () => {
      const key = () => {
        const banner = document.querySelector('[data-testid="locked-banner"]')
        const sheet = document.querySelector('[data-testid="agent-profile-sheet"]')
        if (!banner || !sheet) return ''
        const edge = (el: Element) => {
          const r = el.getBoundingClientRect()
          return [r.x, r.y, r.right, r.bottom].join(',')
        }
        return `${edge(banner)}|${edge(sheet)}`
      }
      const w = window as unknown as { __f1StableKey?: string }
      const now = key()
      if (now && w.__f1StableKey === now) return true
      w.__f1StableKey = now
      return false
    },
    undefined,
    { polling: 150, timeout: 15_000 },
  )
  return page.evaluate(() => {
    const rect = (el: Element | null): Rect | null => {
      if (!el) return null
      const r = el.getBoundingClientRect()
      return { left: r.x, top: r.y, width: r.width, height: r.height, right: r.right, bottom: r.bottom }
    }
    const lines = (el: Element | null): Rect[] => {
      if (!el) return []
      const range = document.createRange()
      range.selectNodeContents(el)
      return Array.from(range.getClientRects())
        .filter((r) => r.width > 0 || r.height > 0)
        .map((r) => ({ left: r.x, top: r.y, width: r.width, height: r.height, right: r.right, bottom: r.bottom }))
    }
    const banner = document.querySelector('[data-testid="locked-banner"]')
    const sheet = document.querySelector('[data-testid="agent-profile-sheet"]')
    return {
      banner: rect(banner),
      sheet: rect(sheet),
      titleLines: lines(banner?.querySelector('[data-slot="callout-title"]') ?? null),
      descLines: lines(banner?.querySelector('[data-slot="callout-description"]') ?? null),
      role: banner?.getAttribute('role') ?? null,
      text: banner?.textContent ?? null,
      rootFont: getComputedStyle(document.documentElement).fontSize,
      interLoaded: document.fonts.check('14px Inter'),
    }
  })
}

for (const { kind, width } of SCENARIOS) {
  const note = kind === 'system' ? SYSTEM_NOTE : CORE_NOTE

  test(`F1: the locked ${kind} agent callout and its text lines stay inside the profile sheet at ${width}px`, async ({
    browser,
  }) => {
    // Context options mirror the checker's geometry run: real phone/desktop
    // viewport, dark scheme, reduced motion so the sheet transition settles.
    const context = await browser.newContext({
      viewport: { width, height: 900 },
      hasTouch: width < 600,
      reducedMotion: 'reduce',
      colorScheme: 'dark',
      deviceScaleFactor: 1,
    })
    const page = await context.newPage()
    try {
      await page.goto(`${HARNESS_PATH}?kind=${kind}`)

      const banner = page.getByTestId('locked-banner')
      await expect(banner).toBeVisible()

      // Instrumentation before the geometry: the containment assertions are
      // only meaningful for the real informational Callout with its real
      // note. (The F61 role/text/colour oracles live in the audit test file
      // and are deliberately not duplicated as gates here.)
      expect(
        await banner.getAttribute('role'),
        `instrument: the locked ${kind} banner must be the informational Callout (role="status") for the geometry below to mean anything`,
      ).toBe('status')
      expect(
        await banner.textContent(),
        `instrument: the locked ${kind} banner must carry its exact explanatory note`,
      ).toContain(note)

      const m = await measureWhenSettled(page)

      // Preconditions the measurement itself depends on.
      expect(
        m.banner,
        `instrument: the ${kind} locked banner must be measurable at ${width}px — without it there is nothing to assert`,
      ).not.toBeNull()
      expect(
        m.sheet,
        `instrument: the agent profile sheet ([data-testid="agent-profile-sheet"]) must be measurable at ${width}px`,
      ).not.toBeNull()
      expect(
        m.interLoaded,
        `instrument: Inter must load in the harness page (root font ${m.rootFont}) — text-line rects measured with fallback fonts would not be the shipped layout`,
      ).toBe(true)

      const bannerEl = m.banner as Rect
      const sheetEl = m.sheet as Rect

      // Criterion 1 — the banner BOX is contained in the sheet. On the F1
      // head this is the failing assertion: the box ends 32px beyond the
      // sheet's right edge at every width.
      const rightOverflow = bannerEl.right - sheetEl.right
      expect(
        rightOverflow,
        `F1: the locked ${kind} banner's right edge must end within the profile sheet (tolerance ${TOL}px) at ${width}px — it ends ${rightOverflow.toFixed(2)}px beyond the sheet's right edge, so the box overflows the sheet`,
      ).toBeLessThanOrEqual(TOL)
      const leftInset = bannerEl.left - sheetEl.left
      expect(
        leftInset,
        `F1: the locked ${kind} banner's left edge must start within the profile sheet (tolerance ${TOL}px) at ${width}px — it starts ${leftInset.toFixed(2)}px left of the sheet's left edge`,
      ).toBeGreaterThanOrEqual(-TOL)

      // Criteria 2 + 3 — every rendered text line of the title and the
      // description sits inside the banner's own box, and no line reaches
      // past the sheet's edges (at phone width the F1 head clips the note
      // text past the sheet's right edge).
      const lineSets: Array<{ label: string; lines: Rect[] }> = [
        { label: 'title', lines: m.titleLines },
        { label: 'description', lines: m.descLines },
      ]
      for (const { label, lines } of lineSets) {
        expect(
          lines.length,
          `instrument: the locked ${kind} note's ${label} must render at least one text line at ${width}px — no lines means the element never laid out`,
        ).toBeGreaterThan(0)
        for (const [index, line] of lines.entries()) {
          const outsideBannerRight = line.right - bannerEl.right
          expect(
            outsideBannerRight,
            `F1: ${label} line ${index + 1} of the locked ${kind} note must end inside the banner's own box (tolerance ${TOL}px) at ${width}px — it ends ${outsideBannerRight.toFixed(2)}px beyond the banner's right edge`,
          ).toBeLessThanOrEqual(TOL)
          const outsideBannerLeft = bannerEl.left - line.left
          expect(
            outsideBannerLeft,
            `F1: ${label} line ${index + 1} of the locked ${kind} note must start inside the banner's own box (tolerance ${TOL}px) at ${width}px — it starts ${outsideBannerLeft.toFixed(2)}px left of the banner's left edge`,
          ).toBeLessThanOrEqual(TOL)
          const belowBanner = line.bottom - bannerEl.bottom
          expect(
            belowBanner,
            `F1: ${label} line ${index + 1} of the locked ${kind} note must end above the banner's own bottom (tolerance ${TOL}px) at ${width}px — it ends ${belowBanner.toFixed(2)}px below the banner`,
          ).toBeLessThanOrEqual(TOL)
          const aboveBanner = bannerEl.top - line.top
          expect(
            aboveBanner,
            `F1: ${label} line ${index + 1} of the locked ${kind} note must start below the banner's own top (tolerance ${TOL}px) at ${width}px — it starts ${aboveBanner.toFixed(2)}px above the banner`,
          ).toBeLessThanOrEqual(TOL)

          const outsideSheetRight = line.right - sheetEl.right
          expect(
            outsideSheetRight,
            `F1: ${label} line ${index + 1} of the locked ${kind} note must end within the profile sheet (tolerance ${TOL}px) at ${width}px — it ends ${outsideSheetRight.toFixed(2)}px beyond the sheet's right edge, so the text is clipped`,
          ).toBeLessThanOrEqual(TOL)
          const outsideSheetLeft = sheetEl.left - line.left
          expect(
            outsideSheetLeft,
            `F1: ${label} line ${index + 1} of the locked ${kind} note must start within the profile sheet (tolerance ${TOL}px) at ${width}px — it starts ${outsideSheetLeft.toFixed(2)}px left of the sheet's left edge`,
          ).toBeLessThanOrEqual(TOL)
        }
      }
    } finally {
      await context.close()
    }
  })
}
