// SCRATCH DIAGNOSTIC — ta round 4 debugging aid. NEVER committed (listed in
// the report as uncommitted scratch). Not part of the deliverable; asserts
// nothing about the product. It navigates the same deep links the deliverable
// spec uses and DUMPS what the real SPA renders and every API read it makes
// beyond the stubs, so the missing fixture edge is named by evidence, not
// guessed. Runs against OMNIPUS_BINARY exactly like the deliverable spec.
import { once } from 'node:events'
import { expect, test, type Page } from '@playwright/test'
import { getFreePort, startGateway, stopGateway, type GatewayHandle } from '../e2e/setup'

const WORKSPACE = 'ws-1604'

const STATE = {
  onboarding_complete: true,
  identity: { mode: 'platform', edition: 'hosted', signed_in: true },
}

async function stubEdges(page: Page, origin: string, unexpected: string[]): Promise<void> {
  await page.route('**/*', async (route) => {
    const request = route.request()
    const url = new URL(request.url())
    const path = url.pathname
    const method = request.method()
    if (url.origin !== origin) {
      unexpected.push(`${method} external ${url.origin}`)
      await route.abort('blockedbyclient')
      return
    }
    if (!path.startsWith('/api/')) {
      await route.continue()
      return
    }
    let body: unknown
    let status = 200
    if (method === 'GET') {
      switch (path) {
        case '/api/v1/state': body = STATE; break
        case '/api/v1/auth/validate': body = { username: 'qa-1604' }; break
        case '/api/v1/notifications': body = { items: [], unread_count: 0, revision: 0 }; break
        case '/api/v1/tasks': body = []; break
        case '/api/v1/tasks/occurrences': body = []; break
        case '/api/v1/agents': body = []; break
        case '/api/v1/workspaces': body = []; break
        case '/api/v1/sessions': body = { sessions: [] }; break
        case '/api/v1/version': body = { version: '0.1.1', build_sha: 'dev' }; break
        case '/api/v1/about':
          body = {
            version: '0.1.1', go_version: 'fixture', os: 'linux', arch: 'amd64',
            uptime: '0s', uptime_seconds: 0, pid: 1, preview_enabled: true,
            warmup_timeout_seconds: 60, frame_ancestors_fallback: false, device_pairing_enabled: false,
          }
          break
        default:
          unexpected.push(`GET ${path}`)
          body = {}
      }
    } else {
      unexpected.push(`${method} ${path}`)
      body = { error: `unspecified ${method} ${path}` }
      status = 500
    }
    await route.fulfill({ status, contentType: 'application/json', body: JSON.stringify(body) })
  })
}

async function dump(tag: string, page: Page, unexpected: string[], consoleLines: string[], pageErrors: string[]): Promise<void> {
  const info = await page.evaluate(() => ({
    url: location.href,
    title: document.title,
    testids: [...document.querySelectorAll('[data-testid]')]
      .map((n) => n.getAttribute('data-testid'))
      .slice(0, 80),
    fcNodeCount: document.querySelectorAll('[class*="fc-"]').length,
    dialogCount: document.querySelectorAll('[role="dialog"]').length,
    bodyText: document.body.innerText.replace(/\s+/g, ' ').slice(0, 500),
  }))
  console.log(`\n════ ${tag} ════`)
  console.log(JSON.stringify({ ...info, unexpected: [...new Set(unexpected)] }, null, 1))
  console.log('console tail:', JSON.stringify(consoleLines.slice(-25), null, 1))
  console.log('pageerrors:', JSON.stringify(pageErrors, null, 1))
}

test('diagnose what renders on the calendar deep link', async ({ page }) => {
  let gateway: GatewayHandle | undefined
  const unexpected: string[] = []
  const consoleLines: string[] = []
  const pageErrors: string[] = []
  page.on('console', (m) => consoleLines.push(`[${m.type()}] ${m.text().slice(0, 200)}`))
  page.on('pageerror', (e) => pageErrors.push(e.message.slice(0, 300)))
  try {
    gateway = await startGateway({
      port: await getFreePort(), skipOnboarding: true,
      fixtureConfig: { gateway: { host: '127.0.0.1' } },
    })
    await stubEdges(page, gateway.baseURL, unexpected)

    await page.goto(`${gateway.baseURL}/#/`)
    await page.waitForTimeout(2500)
    await dump('root #/', page, unexpected, consoleLines, pageErrors)

    await page.goto(`${gateway.baseURL}/#/workspaces/${WORKSPACE}/chat`)
    await page.waitForTimeout(2500)
    await dump('chat no-panel', page, unexpected, consoleLines, pageErrors)

    await page.goto(`${gateway.baseURL}/#/workspaces/${WORKSPACE}/chat?panel=calendar`)
    await page.waitForTimeout(3500)
    await dump('chat ?panel=calendar', page, unexpected, consoleLines, pageErrors)

    // Probes, not assertions: record what exists so the log carries it.
    const grid = page.getByTestId('calendar-grid')
    console.log('calendar-grid count:', await grid.count())
    expect(true).toBe(true)
  } finally {
    await page.close()
    if (gateway) {
      if (gateway.process.exitCode === null && gateway.process.signalCode === null) {
        const exited = once(gateway.process, 'exit')
        gateway.process.kill('SIGTERM')
        await exited
      }
      await stopGateway(gateway)
    }
  }
})
