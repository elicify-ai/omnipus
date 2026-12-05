// #2054 AD-9 / CA 2026-12-05 D1: the actual host, not a copied message
// builder, carries the cache decision from real document/Excel drawing.
// Real main, real viewers and real Office bytes. Browser-edge postMessage and
// listener registration are observed with call-through spies for assertions
// and teardown; no production render/preparation module is mocked.
import { afterEach, describe, expect, it, vi } from 'vitest'
import { act } from '@testing-library/react'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { buildXlsxBytes } from '@/components/library/preview/testdata/xlsxTestBytes'
import { parseRenderRequest } from './protocol'

const source = 'omnipus-office-render' // the documented host/recorder protocol

function officeFixture(name: string): ArrayBuffer {
  const bytes = readFileSync(resolve(__dirname, '../../pkg/gateway/testdata/windowscheck', name))
  // Model the transferred bytes in this host window's realm, not a Node
  // Buffer's backing-store realm: parseRenderRequest validates ArrayBuffer.
  const transferred = new ArrayBuffer(bytes.byteLength)
  new Uint8Array(transferred).set(bytes)
  expect(Array.from(new Uint8Array(transferred)), 'instrument: the host receives the exact original fixture bytes').toEqual(Array.from(bytes))
  return transferred
}

async function excelFixture(volatile: boolean): Promise<ArrayBuffer> {
  const bytes = await buildXlsxBytes({ sheets: [{
    name: 'Values', rows: [[null]],
    extraCells: { A1: volatile ? '<f>RANDBETWEEN(7,7)</f>' : '<v>7</v>' },
  }] })
  return bytes.buffer.slice(0) as ArrayBuffer
}

afterEach(() => {
  vi.restoreAllMocks()
  document.body.replaceChildren()
  vi.resetModules()
})

describe('Office cache contract — actual rendered message at the browser edge', () => {
  for (const tc of [
    { name: 'Word', format: 'docx', noCache: false, text: 'Synthetic report', markers: ['1'] },
    { name: 'PowerPoint', format: 'pptx', noCache: false, text: 'Synthetic test text, slide 3', markers: ['1', '2', '3'] },
    { name: 'stable Excel', format: 'xlsx', noCache: false, text: '7', markers: ['1'] },
    { name: 'volatile Excel', format: 'xlsx', noCache: true, text: '7', markers: ['1'] },
  ] as const) {
    it(`${tc.name} sends the exact noCache=${tc.noCache} rendered message after real drawing`, async () => {
      const bytes = tc.format === 'xlsx' ? await excelFixture(tc.noCache)
        : officeFixture(tc.format === 'docx' ? 'report-synthetic.docx' : 'deck-synthetic.pptx')
      const root = document.createElement('main')
      root.id = 'office-render-root'
      document.body.appendChild(root)
      // A fixed clock prevents the small Excel fixture from acquiring an
      // unrelated budget stop. It does not choose the cache flag.
      if (tc.format === 'xlsx') vi.spyOn(performance, 'now').mockReturnValue(0)
      const add = vi.spyOn(window, 'addEventListener')
      const post = vi.spyOn(window.parent, 'postMessage')
      try {
        await import('./main')
        expect(post.mock.calls, 'instrument: the real module evaluated and announced readiness').toEqual([
          [{ source, type: 'ready' }, '*'],
        ])
        const request = { source, type: 'render', format: tc.format, bytes }
        expect(parseRenderRequest(request), 'instrument: the host accepts these transferred fixture bytes').toEqual(request)
        await act(async () => {
          window.dispatchEvent(new MessageEvent('message', {
            source: window.parent,
            data: request,
          }))
          expect(root.dataset.format, 'instrument: the real listener accepted the request').toBe(tc.format)
          // main starts the real format-specific imports in its listener.
          // Settle those imports before polling the exact outcome, rather
          // than racing module loading against the unchanged assertion timer.
          await vi.dynamicImportSettled()
        })
        await vi.waitFor(() => expect(post.mock.calls, 'D1: no dropped flag, failure shortcut or duplicate rendered report').toEqual([
          [{ source, type: 'ready' }, '*'],
          [{ source, type: 'rendered', notShown: 0, noCache: tc.noCache }, '*'],
        ]))
        expect(root.dataset.format).toBe(tc.format)
        expect(root.textContent, 'instrument: bytes reached the real viewer').toContain(tc.text)
        const pages = Array.from(root.querySelectorAll<HTMLElement>('[data-office-page]'))
        expect(pages, 'one picture per authored page or visible sheet').toHaveLength(tc.markers.length)
        if (tc.format === 'xlsx') {
          expect(pages.map((page) => page.dataset.sheetName)).toEqual(['Values'])
        } else {
          expect(pages.map((page) => page.dataset.officePage)).toEqual(tc.markers)
        }
      } finally {
        // Real renderer teardown first, then detach listeners registered by
        // this module load so the next fresh host cannot process this file.
        await act(async () => { window.dispatchEvent(new Event('pagehide')) })
        for (const [type, listener, options] of add.mock.calls) {
          window.removeEventListener(type, listener, options)
        }
      }
    })
  }
})
