// Natural saved-chat layout, built into a fresh output folder per invocation.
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
    outDir: process.env.HARNESS_SAVED_ROUNDTRIP_OUT || (() => { throw new Error('BLOCKED: every saved-chat run needs its own output folder') })(),
    emptyOutDir: true,
  },
})
