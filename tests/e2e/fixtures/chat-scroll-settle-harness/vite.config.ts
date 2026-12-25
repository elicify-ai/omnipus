// Builds the chat scroll-settle harness page from THIS checkout's src/ (the same
// tree the specs run against). Production mode, not minified, with source maps:
// React error ids and stack frames must be readable in the failure output.
// Output directory is set by the caller (the spec) through HARNESS_SCROLL_SETTLE_OUT;
// it lives outside the repo (a temp dir), never in git, and is unique per run so two
// concurrent runs cannot serve each other's files. The run's HARNESS_BUILD_ID is
// compiled into the page as __HARNESS_BUILD_ID__, and the spec asserts the page it
// drives was built by its own run.
import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'
import { fileURLToPath } from 'node:url'
import { join } from 'node:path'

const here = fileURLToPath(new URL('.', import.meta.url))
const repoRoot = fileURLToPath(new URL('../../../../', import.meta.url))

export default defineConfig({
  root: here,
  plugins: [react(), tailwindcss()],
  resolve: { alias: { '@': join(repoRoot, 'src') } },
  define: { __APP_VERSION__: '"x"', __HARNESS_BUILD_ID__: JSON.stringify(process.env.HARNESS_BUILD_ID ?? 'unmarked') },
  build: {
    minify: false,
    sourcemap: true,
    // A run without HARNESS_SCROLL_SETTLE_OUT has no caller; fail instead of
    // silently sharing the historical fixed tmp folder across runs.
    outDir: process.env.HARNESS_SCROLL_SETTLE_OUT || (() => { throw new Error('HARNESS_SCROLL_SETTLE_OUT is not set: every run must build into its own unique output folder') })(),
    emptyOutDir: true,
  },
})
