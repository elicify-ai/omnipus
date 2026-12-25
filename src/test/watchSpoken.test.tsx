// The announcement watcher of errorLine.tsx, used by the chat line tests of
// notifications spec §11.1 "Announcements". #1604.
//
// A screen reader hears what is put into a live region, also when the page takes
// it away again at once, so the watcher must see such a passing sentence and
// must not hear a region that is switched off.
import { afterEach, describe, expect, it } from 'vitest'
import { llmErrorUserMessages } from '@/lib/api/generated/llm-error-messages'
import { watchSpoken } from '@/test/errorLine'

const SENTENCE = llmErrorUserMessages.turn_canceled
const stops: Array<() => void> = []

afterEach(() => {
  stops.splice(0).forEach((stop) => stop())
  document.body.innerHTML = ''
})

function watch(): () => string[] {
  const watcher = watchSpoken(SENTENCE)
  stops.push(watcher.stop)
  return watcher.heard
}

/** Puts an element with `attributes` in the page. */
function region(attributes: Record<string, string>): HTMLElement {
  const element = document.createElement('div')
  for (const [name, value] of Object.entries(attributes)) element.setAttribute(name, value)
  document.body.appendChild(element)
  return element
}

function sentence(): HTMLElement {
  const element = document.createElement('span')
  element.textContent = `Info: ${SENTENCE}`
  return element
}

describe('the announcement watcher', () => {
  it('hears a sentence that is put into a live region and removed again at once', () => {
    const live = region({ 'aria-live': 'polite' })
    const heard = watch()
    const line = sentence()
    live.appendChild(line)
    live.removeChild(line)
    expect(heard()).toEqual([`Info: ${SENTENCE}`])
  })

  it('hears a live region that arrives with the sentence and leaves at once', () => {
    const heard = watch()
    const status = region({ role: 'status' })
    status.appendChild(sentence())
    status.remove()
    expect(heard()).toEqual([`Info: ${SENTENCE}`])
  })

  it('does not hear a message log that is switched off', () => {
    const log = region({ role: 'log', 'aria-live': 'off' })
    const heard = watch()
    log.appendChild(sentence())
    expect(heard()).toEqual([])
  })

  it('does not hear text that only leaves a live region, or lands outside one', () => {
    const live = region({ 'aria-live': 'assertive' })
    const line = sentence()
    live.appendChild(line)
    const heard = watch()
    live.removeChild(line)
    document.body.appendChild(sentence())
    expect(heard()).toEqual([])
  })
})
