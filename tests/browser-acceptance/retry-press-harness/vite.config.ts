// Builds the Retry-press harness page from this checkout's src/. Output goes
// to the unique folder the spec passes in RETRY_PRESS_OUT (outside git), never
// into the repo. The three transport modules are redirected to the edge stubs
// in this folder; everything else, including BrowserLiveView and globals.css,
// is the real source.
import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'
import { fileURLToPath } from 'node:url'
import { join } from 'node:path'

const here = fileURLToPath(new URL('.', import.meta.url))
const repoRoot = fileURLToPath(new URL('../../../', import.meta.url))

const STUBS: Record<string, string> = {
  '@/lib/browserLiveWs': join(here, 'browserLiveWsStub.ts'),
  '@/lib/browserWebRTC': join(here, 'browserWebRTCStub.ts'),
  '@/lib/browserInputWebRTC': join(here, 'browserInputWebRTCStub.ts'),
}

export default defineConfig({
  root: here,
  plugins: [react(), tailwindcss()],
  // Order matters: the three transport modules are matched before '@'.
  resolve: {
    alias: [
      ...Object.entries(STUBS).map(([source, replacement]) => ({
        find: new RegExp(`^${source}$`),
        replacement,
      })),
      { find: '@', replacement: join(repoRoot, 'src') },
    ],
  },
  define: { __APP_VERSION__: '"x"' },
  build: {
    minify: false,
    sourcemap: true,
    outDir: process.env.RETRY_PRESS_OUT || (() => {
      throw new Error('RETRY_PRESS_OUT is not set: every run must build into its own unique output folder')
    })(),
    emptyOutDir: false,
  },
})
