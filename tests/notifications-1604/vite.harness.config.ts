// Vite config for the #1604 RED-test harness ONLY (tests/notifications-1604/).
// It deliberately does NOT extend the repo's vite.config.ts: that config wires
// the TanStack router plugin and route-tree generation over src/routes, the
// design-system provenance gate and the PDF.js asset plugin — none of which a
// component-level harness needs, and running the router plugin here would
// regenerate src/routeTree.gen.ts as a build side effect. Only what the real
// components require is wired: React and Tailwind v4 (the classes live in the
// real src/ components, which src/styles/globals.css scans via its own
// `@source` line), plus the same `@` → src alias the app uses.
import { fileURLToPath, URL } from 'node:url'
import { defineConfig } from 'vite'
import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'

const harnessDir = fileURLToPath(new URL('./harness', import.meta.url))
// Build output lands under test-results/ (repo .gitignore line 88) so no
// build artefact ever reaches git.
const outDir = fileURLToPath(
  new URL('../../test-results/notifications-1604-harness', import.meta.url),
)

export default defineConfig({
  root: harnessDir,
  plugins: [tailwindcss(), react()],
  resolve: {
    alias: {
      '@': fileURLToPath(new URL('../../src', import.meta.url)),
    },
  },
  build: {
    outDir,
    emptyOutDir: true,
  },
})
