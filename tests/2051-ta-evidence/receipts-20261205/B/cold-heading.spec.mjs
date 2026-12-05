// Diagnostic only: lead's 5 Dec 11:55Z commissioning, not a C timeout workaround.
// Polling for 60s is the requested observation budget; C/openPage remain unchanged.
import fs from 'node:fs'
import path from 'node:path'
import { performance } from 'node:perf_hooks'
import { expect } from '@playwright/test'
import { test, inventory, github, skillsToolsTab } from '../../../e2e/fixtures/skills-tools-native.ts'

const OUT = '/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/B/results/probes'
const cases = [
  { id: 'external-first', tabs: ['External tools'] },
  { id: 'skills-tools-external', tabs: ['Skills', 'Omnipus tools', 'External tools'] },
]
test.use({ storageState: { cookies: [], origins: [] } })
test.setTimeout(240_000) // Same as the existing skills-tools.spec.ts file override.
test.describe.configure({ retries: 0 })

// One atomic DOM sample. A title carrier is the FIRST visible element in DOM
// order whose normalized textContent is exactly the title, not a substring.
async function sample(page) {
  return page.evaluate(() => {
    const title = 'Skills & Tools'
    const exactText = (element) => (element.textContent ?? '').replace(/\s+/g, ' ').trim() === title
    const describe = (element) => {
      const style = getComputedStyle(element)
      const rect = element.getBoundingClientRect()
      let ancestorsVisible = true
      for (let ancestor = element; ancestor; ancestor = ancestor.parentElement) {
        const ancestorStyle = getComputedStyle(ancestor)
        if (ancestorStyle.display === 'none' || ancestorStyle.visibility === 'hidden' ||
            ancestorStyle.visibility === 'collapse' || Number(ancestorStyle.opacity) === 0 ||
            ancestorStyle.contentVisibility === 'hidden' || ancestor.hasAttribute('hidden')) ancestorsVisible = false
      }
      return { tag: element.tagName.toLowerCase(), role: element.getAttribute('role'),
        outerHTML: element.outerHTML, display: style.display, visibility: style.visibility,
        visible: ancestorsVisible && rect.width > 0 && rect.height > 0,
        rect: { x: rect.x, y: rect.y, width: rect.width, height: rect.height } }
    }
    const h1 = [...document.querySelectorAll('h1')].filter(exactText).map(describe)
    const titleElements = h1.length === 0
      ? [...document.querySelectorAll('body *')].filter(exactText).map(describe) : []
    return { url: location.href, width: innerWidth, height: innerHeight,
      coarse: matchMedia('(pointer: coarse)').matches, touch: navigator.maxTouchPoints,
      root: getComputedStyle(document.documentElement).fontSize,
      h1, firstVisibleTitleBeforeH1: titleElements.find((element) => element.visible) ?? null,
      firstExactTitleElementBeforeH1: titleElements[0] ?? null }
  })
}

for (const scenario of cases) {
  test(`heading timing diagnostic: ${scenario.id}`, async ({ browser, native }, info) => {
    // Test-scoped native fixture starts a new gateway/home/login for EACH case.
    await inventory(native, [['f24-phone', 'tools']])
    await github(native)
    const context = await browser.newContext({
      storageState: await native.gateway.browserStorageState(),
      viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true,
    })
    const page = await context.newPage() // No app navigation/cache warming before timing.
    const directory = path.join(OUT, scenario.id)
    fs.mkdirSync(directory, { recursive: true })
    const report = { scenario: scenario.id, requestedTabOrder: scenario.tabs,
      probeBinaryCandidate: process.env.OMNIPUS_EXPECT_BUILD_SHA,
      testSourceCommit: '35e934e791295239c6095ad899e677d1ffe169f0',
      requestedIntervalMs: 500, observationBudgetMs: 60_000,
      existingCExpectationTimeoutMs: 15_000, productPassClaimed: false, navigations: [] }
    try {
      for (const [index, tab] of scenario.tabs.entries()) {
        const started = performance.now()
        const record = { tab, cold: index === 0, startedAt: new Date().toISOString(), samples: [],
          timeToH1Ms: null, firstVisibleTitleBeforeH1: null, navigationError: null,
          navigationCompletedMs: null, tabSelected: false }
        report.navigations.push(record)
        let navigationError
        const navigation = page.goto(`${native.gateway.baseURL}/#/skills`).then(() => {
          record.navigationCompletedMs = performance.now() - started
        }, (error) => {
          navigationError = error
          record.navigationError = String(error)
          record.navigationCompletedMs = performance.now() - started
        })
        let tick = 0
        while (performance.now() - started <= 60_000) {
          const began = performance.now() - started
          let value
          try { value = await sample(page) }
          catch (error) {
            // A navigation can destroy the old about:blank execution context.
            // Record only that specific transient; other instrument errors fail.
            if (!/Execution context was destroyed|Cannot find context with specified id/.test(String(error))) throw error
            value = { navigationInProgress: true, error: String(error) }
          }
          const elapsedMs = performance.now() - started
          const entry = { tick, beganMs: began, elapsedMs, utc: new Date().toISOString(), ...value }
          record.samples.push(entry)
          fs.appendFileSync(path.join(directory, 'samples.jsonl'), JSON.stringify({ navigation: index, tab, ...entry }) + '\n')
          console.log(`HEADING_SAMPLE ${scenario.id} nav=${index} tab=${tab} elapsed_ms=${elapsedMs.toFixed(1)} h1=${value.h1?.length ?? 'navigation'} title_carrier=${value.firstVisibleTitleBeforeH1?.tag ?? 'none'}`)
          if (!record.firstVisibleTitleBeforeH1 && value.firstVisibleTitleBeforeH1) {
            record.firstVisibleTitleBeforeH1 = { elapsedMs, ...value.firstVisibleTitleBeforeH1 }
          }
          if (value.h1?.length) {
            record.timeToH1Ms = elapsedMs
            record.h1VisibleWhenFirstObserved = value.h1.some((heading) => heading.visible)
            record.observedAfterBudget = elapsedMs > 60_000
            break
          }
          tick++
          const remaining = Math.min(tick * 500, 60_000) - (performance.now() - started)
          if (remaining > 0) await new Promise((resolve) => setTimeout(resolve, remaining))
        }
        record.observationEndedMs = performance.now() - started
        fs.writeFileSync(path.join(directory, 'timing.json'), JSON.stringify(report, null, 2) + '\n')
        await navigation
        if (navigationError) throw navigationError // Never turn a navigation error into success.
        const state = await sample(page)
        fs.writeFileSync(path.join(directory, `nav-${index}.dom.json`), JSON.stringify(state, null, 2) + '\n')
        fs.writeFileSync(path.join(directory, `nav-${index}.aria.yml`), await page.locator('body').ariaSnapshot())
        await page.screenshot({ path: path.join(directory, `nav-${index}.png`), fullPage: true })
        expect(record.timeToH1Ms, 'diagnostic: exact h1 must be observed within the commissioned60s, not an accepted C pass').not.toBeNull()
        expect(record.observedAfterBudget, 'diagnostic sampling must not pretend an observation after60s was in budget').toBe(false)
        expect({ width: state.width, height: state.height, coarse: state.coarse, touch: state.touch > 0 },
          'instrument: actual390×844 mobile/touch context').toEqual({ width: 390, height: 844, coarse: true, touch: true })
        // Same selectors and15s expectation budget as openPage; this is a
        // separate timed observation, never a replacement C execution.
        await expect(page.getByRole('heading', { name: 'Skills & Tools', exact: true })).toBeVisible()
        await skillsToolsTab(page, tab).click()
        await expect(skillsToolsTab(page, tab)).toHaveAttribute('aria-selected', 'true')
        record.tabSelected = true
        fs.writeFileSync(path.join(directory, 'timing.json'), JSON.stringify(report, null, 2) + '\n')
        console.log(`HEADING_TIME ${scenario.id} nav=${index} cold=${record.cold} time_to_h1_ms=${record.timeToH1Ms.toFixed(1)} default_root=${state.root} visible=${record.h1VisibleWhenFirstObserved}`)
      }
    } catch (error) {
      report.error = String(error)
      throw error
    } finally {
      fs.writeFileSync(path.join(directory, 'timing.json'), JSON.stringify(report, null, 2) + '\n')
      await info.attach(`heading-timing-${scenario.id}`, { contentType: 'application/json', body: Buffer.from(JSON.stringify(report)) })
      await context.close()
    }
  })
}
