// Builds the chat scroll-settle harness page from THIS checkout's src/ (the same
// tree the specs run against). Production mode, not minified, with source maps:
// React error ids and stack frames must be readable in the failure output.
// Output directory is set by the caller (the spec) through HARNESS_SCROLL_SETTLE_OUT;
// it lives outside the repo (a temp dir), never in git.
import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'
import { fileURLToPath } from 'node:url'
import { tmpdir } from 'node:os'
import { join } from 'node:path'

const here = fileURLToPath(new URL('.', import.meta.url))
const repoRoot = fileURLToPath(new URL('../../../../', import.meta.url))

export default defineConfig({
  root: here,
  plugins: [react(), tailwindcss()],
  resolve: { alias: { '@': join(repoRoot, 'src') } },
  define: { __APP_VERSION__: '"x"' },
  build: {
    minify: false,
    sourcemap: true,
    outDir: process.env.HARNESS_SCROLL_SETTLE_OUT || join(tmpdir(), 'harness-scroll-settle-out'),
    emptyOutDir: true,
  },
})
