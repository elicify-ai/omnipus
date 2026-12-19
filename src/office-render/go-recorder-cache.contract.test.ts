// #2054 AD-9 / CA 2026-12-05 D1. Execute the actual Go-owned browser
// recorder, not a copied implementation or source-substring assertion.
// Complements the real Go renderer/CDP test, whose external Chrome fixture
// supplies poll values and therefore cannot execute this message listener.
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

type RecorderState = { ready: boolean; outcome: string; noCache: boolean }
type RecorderWindow = EventTarget & { __omnipusOfficeRender?: RecorderState }

function actualRecorderWindow(): RecorderWindow {
  const go = readFileSync(resolve(__dirname, '../../pkg/tools/browser/office_render.go'), 'utf8')
  const match = /const officeRenderRecorder = `([\s\S]*?)`/.exec(go)
  if (!match) throw new Error('BLOCKED: Go-owned Office recorder not found — required by AD-9/D1 recorder transport')
  const target = new EventTarget() as RecorderWindow
  // Project precedent: browserEncoderDiagnostics.test.ts executes embedded
  // browser JavaScript in the same way. This string is repository code, not
  // document content. Assertions below inspect runtime state, not its source.
  new Function('window', match[1])(target)
  expect(target.__omnipusOfficeRender, 'instrument: real recorder installed its state').toEqual({
    ready: false, outcome: '', noCache: false,
  })
  return target
}

function deliver(target: RecorderWindow, data: unknown): void {
  target.dispatchEvent(new MessageEvent('message', { data }))
}

describe('Office cache contract — actual recorder JavaScript', () => {
  it.each([
    { name: 'true', flag: true, want: true },
    { name: 'false', flag: false, want: false },
    { name: 'absent', flag: undefined, want: false },
    { name: 'string-true', flag: 'true', want: false },
    { name: 'number-one', flag: 1, want: false },
  ])('only a boolean true rendered flag prevents caching ($name)', ({ flag, want }) => {
    const target = actualRecorderWindow()
    deliver(target, { source: 'omnipus-office-render', type: 'ready' })
    expect(target.__omnipusOfficeRender).toEqual({ ready: true, outcome: '', noCache: false })
    deliver(target, {
      source: 'omnipus-office-render', type: 'rendered',
      ...(flag === undefined ? {} : { noCache: flag }),
    })
    expect(target.__omnipusOfficeRender, 'D1: runtime message-to-recorder assignment preserves only the boolean flag').toEqual({
      ready: true, outcome: 'rendered', noCache: want,
    })
  })

  it('unrelated or wrong-source messages cannot replace the cache decision', () => {
    const target = actualRecorderWindow()
    for (const data of [
      null, 'rendered', { source: 'other-frame', type: 'ready' },
      { source: 'other-frame', type: 'rendered', noCache: true },
      { source: 'omnipus-office-render', type: 'unrelated', noCache: true },
    ]) {
      deliver(target, data)
      expect(target.__omnipusOfficeRender, `ignored message: ${JSON.stringify(data)}`).toEqual({
        ready: false, outcome: '', noCache: false,
      })
    }
  })

  it('a failed outcome replaces a previous volatile flag rather than retaining stale state', () => {
    const target = actualRecorderWindow()
    deliver(target, { source: 'omnipus-office-render', type: 'ready' })
    deliver(target, { source: 'omnipus-office-render', type: 'rendered', noCache: true })
    expect(target.__omnipusOfficeRender).toEqual({ ready: true, outcome: 'rendered', noCache: true })
    deliver(target, { source: 'omnipus-office-render', type: 'failed' })
    expect(target.__omnipusOfficeRender).toEqual({ ready: true, outcome: 'failed', noCache: false })
  })
})
