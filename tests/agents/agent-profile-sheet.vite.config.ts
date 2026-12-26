import * as path from 'node:path'
import { fileURLToPath } from 'node:url'
import { defineConfig, type Plugin } from 'vite'
import base from '../../vite.config.ts'

/**
 * agent-profile-sheet.vite.config.ts — build/serve config for the #2132 F1
 * locked-banner geometry harness (agent-profile-sheet.harness.html/.tsx,
 * run by playwright.agent-profile-sheet.config.ts).
 *
 * Why a BUILD, not `vite dev`: measured on the devpod, `vite dev` serves the
 * AgentProfile module graph at roughly 1.5s per module (the phosphor-icons
 * barrel alone is thousands of modules, the tailwind plugin rescans on every
 * transform), so a single page load takes minutes and the component never
 * mounts inside a test budget. `vite build` tree-shakes the same graph into
 * one bundle (once per run), and `vite preview` then serves every page load
 * instantly — with the same compiled src/styles/globals.css and the same
 * @fontsource Inter files the shipped bundle uses, so getBoundingClientRect
 * and Range line rects measure the real layout.
 *
 * Differences from the app build, all scoped to this file:
 *   - input is ONLY the harness html (the app entry never builds here, so
 *     base.build is replaced wholesale rather than merged — merging would
 *     keep index.html and office-render.html in the input map);
 *   - minify off (geometry does not need it; cheaper on the shared pod);
 *   - outDir dist/agent-profile-sheet-harness, emptyOutDir off (nothing is
 *     deleted; a re-run only adds new hashed files);
 *   - the pdfjs runtime-asset and design-system provenance build plugins are
 *     dropped: the harness entry reaches none of their code and they must
 *     not emit PDF assets or write design evidence here;
 *   - the gateway API is answered by the stub middleware below (no gateway,
 *     no proxy): the same five responses the vitest audit suite mocks, with
 *     a loud 404 JSON for anything else. The spec asserts the exact note
 *     text against the DOM, so a payload drift between this file and the
 *     spec fails the test rather than measuring the wrong component.
 */
const HERE = path.dirname(fileURLToPath(import.meta.url))
const REPO_ROOT = path.resolve(HERE, '../..')

const CORE_AGENT = {
  revision: '0'.repeat(64),
  id: 'mia',
  name: 'Mia',
  type: 'core',
  locked: true,
  figure: 'Robot',
  role: 'general',
  needs_model: false,
  status: 'active',
  model: '',
  description: 'The chat colleague.',
  soul: '',
  max_tool_iterations: 20,
  max_tool_iterations_source: 'global',
  max_tool_iterations_override_ignored: false,
  memory_enabled: false,
  editable_fields: [],
}

const SYSTEM_AGENT = {
  ...CORE_AGENT,
  id: 'judge',
  name: 'Judge',
  type: 'system',
  description: 'Reviews what agents did.',
}

/**
 * Answer /api/v1 the way the harness mount needs. `use('/api/v1', ...)` gives
 * the handler req.url with the mount prefix already stripped. Registered for
 * both the dev server and the preview server.
 */
function apiStubPlugin(): Plugin {
  const respond = (res: import('node:http').ServerResponse, status: number, body: unknown) => {
    res.statusCode = status
    res.setHeader('Content-Type', 'application/json')
    res.end(JSON.stringify(body))
  }
  const handler = (req: import('node:http').IncomingMessage, res: import('node:http').ServerResponse) => {
    const route = (req.url ?? '').split('?')[0]
    if (route === '/agents/mia') return respond(res, 200, CORE_AGENT)
    if (route === '/agents/judge') return respond(res, 200, SYSTEM_AGENT)
    if (route === '/providers') return respond(res, 200, [])
    if (route === '/activity') return respond(res, 200, { events: [] })
    if (route === '/skills') return respond(res, 200, [])
    return respond(res, 404, { error: 'not stubbed for the locked-banner geometry harness' })
  }
  return {
    name: 'omnipus-tests:agent-profile-sheet-api-stub',
    configureServer(server) { server.middlewares.use('/api/v1', handler) },
    configurePreviewServer(server) { server.middlewares.use('/api/v1', handler) },
  }
}

// plugins named here never see the harness graph; everything else from the
// app config (tailwind scan/generate, react transform, route-tree generation)
// runs as usual.
const DROPPED_PLUGIN_NAMES = new Set([
  'omnipus:pdfjs-runtime-assets',
  'omnipus:design-system-production-provenance',
])

const keepPlugin = (plugin: unknown): boolean =>
  plugin !== null && !(typeof plugin === 'object' && 'name' in plugin &&
    typeof (plugin as Plugin).name === 'string' && DROPPED_PLUGIN_NAMES.has((plugin as Plugin).name as string))

export default defineConfig({
  ...base,
  resolve: {
    alias: { '@': path.join(REPO_ROOT, 'src') },
  },
  plugins: [
    apiStubPlugin(),
    ...(base.plugins ?? []).filter(keepPlugin),
  ],
  server: {
    port: 6119,
    strictPort: true,
  },
  preview: {
    port: 6119,
    strictPort: true,
  },
  build: {
    outDir: 'dist/agent-profile-sheet-harness',
    // R1: never delete — a re-run adds new hashed files, it removes nothing.
    emptyOutDir: false,
    minify: false,
    sourcemap: false,
    rollupOptions: {
      input: {
        harness: path.join(HERE, 'agent-profile-sheet.harness.html'),
      },
    },
  },
})
