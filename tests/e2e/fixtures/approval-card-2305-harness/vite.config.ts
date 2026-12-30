// Builds the #2305 approval-card harness from this checkout's src/.
// Output goes to a unique temp folder chosen by the spec, never into git.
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
  define: {
    __APP_VERSION__: '"x"',
    __HARNESS_BUILD_ID__: JSON.stringify(process.env.HARNESS_BUILD_ID ?? 'unmarked'),
  },
  build: {
    minify: false,
    sourcemap: true,
    outDir: process.env.HARNESS_APPROVAL_CARD_OUT || (() => {
      throw new Error('HARNESS_APPROVAL_CARD_OUT is not set')
    })(),
    emptyOutDir: true,
  },
})
