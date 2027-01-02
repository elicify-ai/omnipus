// Builds the create-image chat browser fixture page from THIS checkout's src/
// (the same tree the spec runs against). Output goes outside the repo, to a
// unique folder per run set by HARNESS_CREATE_IMAGE_OUT.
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
    outDir: process.env.HARNESS_CREATE_IMAGE_OUT || (() => { throw new Error('HARNESS_CREATE_IMAGE_OUT is not set') })(),
    emptyOutDir: true,
  },
})
