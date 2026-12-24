import { defineConfig } from '@playwright/test'

// playwright.agent-profile-sheet.config.ts — runner for the #2132 F1
// locked-banner geometry regression
// (tests/agents/agent-profile-sheet.containment.spec.ts).
//
// Why a dedicated config: the spec is a COMPONENT-HARNESS browser test, not
// an app e2e row and not a Storybook story. playwright.config.ts's testDir
// is ./tests/e2e and points at a built SPA behind a gateway; the
// design-system config points at a Storybook build. Neither applies here:
// the harness page mounts the real AgentProfile with the gateway API
// answered by the harness vite config's stub middleware, so it needs
// neither the built app nor a gateway.
//
// Why BUILD + preview, not `vite dev`: measured on the devpod, vite dev
// serves the AgentProfile module graph at ~1.5s per module (the
// phosphor-icons barrel alone is thousands of modules), so a page load
// takes minutes. The harness vite config (tests/agents/agent-profile-sheet
// .vite.config.ts) builds ONLY the harness entry — tree-shaking the same
// graph into one bundle with the same compiled globals.css and the same
// @fontsource Inter files — and `vite preview` then serves every page load
// instantly. The build cost is paid once per run inside the webServer step.
//
// Run (targeted file only, per the repo's targeted-test rule):
//   heavy --local npx playwright test tests/agents/agent-profile-sheet.containment.spec.ts \
//     --config=playwright.agent-profile-sheet.config.ts
//
// Not collected by any other suite: playwright.config.ts only matches
// tests/e2e and the e2e shard plan enumerates tests/e2e/*.spec.ts, so this
// spec runs exactly when this config names it.
//
// Chromium only: the assertions are geometry containment, not cross-engine
// rasterisation — the same scope choice the side-panel demo config made
// (see playwright.side-panel-demo.config.ts).

const port = 6119
const baseURL = `http://127.0.0.1:${port}`
const HARNESS_CONFIG = 'tests/agents/agent-profile-sheet.vite.config.ts'

export default defineConfig({
  testDir: './tests/agents',
  testMatch: ['agent-profile-sheet.containment.spec.ts'],
  outputDir: 'test-results/agent-profile-sheet-artifacts',
  timeout: 120_000,
  expect: { timeout: 15_000 },
  retries: 0,
  fullyParallel: false,
  workers: 1,
  reporter: [['list']],
  use: { baseURL, trace: 'retain-on-failure', screenshot: 'only-on-failure', video: 'off' },
  webServer: {
    command: `npx vite build --config ${HARNESS_CONFIG} && npx vite preview --config ${HARNESS_CONFIG} --host 127.0.0.1 --port ${port} --strictPort`,
    url: `${baseURL}/tests/agents/agent-profile-sheet.harness.html`,
    reuseExistingServer: !process.env.CI,
    // Show the build and preview output, so a start that never answers can be
    // diagnosed from the log.
    stdout: 'pipe',
    // Covers one harness build plus the preview start.
    timeout: 180_000,
  },
  projects: [{ name: 'chromium', use: { browserName: 'chromium' } }],
})
