import { test as base, type APIRequestContext } from '@playwright/test'
import { newAdminApiContext, restoreAdminSession } from './admin-api'
import { runWithBypassOffForPersonSession } from './stub-external-cli'

/** Test-only options/resources; not a gateway wire format. */
interface SettingsPersonFixtures {
  settingsPersonSession: boolean
  personSessionWindow: void
  adminApi: APIRequestContext
}

// C-3 / part 58 T-B5: protected Settings routes deliberately refuse bypass.
// Reuse the established real non-bypass bracket and shared person cookie:
// no fresh login, new persistence stubs, weakened admin gate or paid call.
export const test = base.extend<SettingsPersonFixtures>({
  settingsPersonSession: [false, { option: true }],
  personSessionWindow: [async ({ page, settingsPersonSession }, use) => {
    if (!settingsPersonSession) {
      await use()
      return
    }
    await restoreAdminSession(page)
    // Automatic test fixtures surround beforeEach, body AND afterEach. Thus
    // snapshots and failure-safe restores run before bypass is restored too.
    await runWithBypassOffForPersonSession(page, async () => use())
  }, { auto: true }],
  adminApi: async ({ personSessionWindow }, use) => {
    // Keep this context inside the opt-in bracket, including its disposal.
    void personSessionWindow
    const api = await newAdminApiContext()
    try {
      await use(api)
    } finally {
      await api.dispose()
    }
  },
})
