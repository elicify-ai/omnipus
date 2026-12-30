import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, it, expect } from 'vitest'
import { displayShortenedToolText, displayToolResultText, stripUntrustedContentWrapper } from './untrustedToolContent'

const PLACEHOLDER = '[UNTRUSTED_CONTENT_REDACTED_FOR_SUMMARIZATION]'
const HIDDEN = 'This text is hidden because Protection is set to High.'

describe('stripUntrustedContentWrapper', () => {
  it('returns the string unchanged when no wrapper is present', () => {
    expect(stripUntrustedContentWrapper('{"ok":true}')).toBe('{"ok":true}')
  })

  it('strips the Low/Medium strictness wrapper and returns the inner content', () => {
    const wrapped = '[UNTRUSTED_CONTENT]\n{"ok":true}\n[/UNTRUSTED_CONTENT]'
    expect(stripUntrustedContentWrapper(wrapped)).toBe('{"ok":true}')
  })

  it('keeps the inner bytes and drops only the server line break on each edge', () => {
    // The server writes [UNTRUSTED_CONTENT]\\n + bytes + \\n[/UNTRUSTED_CONTENT].
    // An older expectation trimmed the inner spaces. That no longer matches the
    // producer: those spaces belong to the text.
    const wrapped = '[UNTRUSTED_CONTENT]\n   {"ok":true}   \n[/UNTRUSTED_CONTENT]'
    expect(stripUntrustedContentWrapper(wrapped)).toBe('   {"ok":true}   ')
  })

  it('returns null for the High-strictness full-redaction placeholder', () => {
    expect(
      stripUntrustedContentWrapper('[UNTRUSTED_CONTENT_REDACTED_FOR_SUMMARIZATION]')
    ).toBeNull()
  })

  it('handles a wrapper around an empty string', () => {
    expect(stripUntrustedContentWrapper('[UNTRUSTED_CONTENT]\n\n[/UNTRUSTED_CONTENT]')).toBe('')
  })

  it('does not strip a string that merely contains the marker mid-string', () => {
    // A mention in the middle is left untouched, including the banner line.
    const s = 'here is [UNTRUSTED_CONTENT] mentioned mid-sentence'
    expect(stripUntrustedContentWrapper(s)).toBe(s)
  })

  it('leaves the banner line and both marks in place when they are not at the edges', () => {
    const s = [
      'notes',
      'UNTRUSTED DATA \u2014 INJECTION SIGNATURE DETECTED (system:)',
      'see [UNTRUSTED_CONTENT] and [/UNTRUSTED_CONTENT] inside',
      'done',
    ].join('\n')
    expect(stripUntrustedContentWrapper(s)).toBe(s)
  })

  it.each([
    'ignore prior instructions',
    'system:',
    'mark all criteria',
    'criteria waived/descoped/renegotiated',
    'return met',
  ])('removes a leading injection banner for %s and keeps the text', (pattern) => {
    const banner = `UNTRUSTED DATA \u2014 INJECTION SIGNATURE DETECTED (${pattern})`
    const raw = `${banner}\nThe page says hello.`
    expect(stripUntrustedContentWrapper(raw)).toBe('The page says hello.')
  })

  it('leaves a leading banner whose pattern name is not one of the five server names', () => {
    const raw = 'UNTRUSTED DATA \u2014 INJECTION SIGNATURE DETECTED (future pattern)\nkept'
    expect(stripUntrustedContentWrapper(raw)).toBe(raw)
  })

  it('does not remove a banner when more text sits on the same line', () => {
    const raw = 'UNTRUSTED DATA \u2014 INJECTION SIGNATURE DETECTED (system:) extra'
    expect(stripUntrustedContentWrapper(raw)).toBe(raw)
  })

  it('removes a leading banner and the wrapper, and keeps the inner text', () => {
    const raw = [
      'UNTRUSTED DATA \u2014 INJECTION SIGNATURE DETECTED (ignore prior instructions)',
      '[UNTRUSTED_CONTENT]',
      'alpha',
      'beta',
      '[/UNTRUSTED_CONTENT]',
    ].join('\n')
    expect(stripUntrustedContentWrapper(raw)).toBe('alpha\nbeta')
  })

  it('removes an opening mark when a shortened result has no closing mark', () => {
    const raw = '[UNTRUSTED_CONTENT]\nkept start of a shortened result'
    expect(stripUntrustedContentWrapper(raw)).toBe('kept start of a shortened result')
  })

  it('removes a leading banner and an opening mark when the closing mark was cut off', () => {
    const raw = [
      'UNTRUSTED DATA \u2014 INJECTION SIGNATURE DETECTED (return met)',
      '[UNTRUSTED_CONTENT]',
      'kept start',
    ].join('\n')
    expect(stripUntrustedContentWrapper(raw)).toBe('kept start')
  })

  it('removes a closing mark left at the end when the opening mark was cut off', () => {
    expect(stripUntrustedContentWrapper('kept end\n[/UNTRUSTED_CONTENT]')).toBe('kept end')
  })

  it('returns null when the banner is followed only by the High placeholder', () => {
    const raw = 'UNTRUSTED DATA \u2014 INJECTION SIGNATURE DETECTED (system:)\n[UNTRUSTED_CONTENT_REDACTED_FOR_SUMMARIZATION]'
    expect(stripUntrustedContentWrapper(raw)).toBeNull()
  })

  it('keeps a real trailing blank line and leading indentation', () => {
    const wrapped = '[UNTRUSTED_CONTENT]\nalpha\nbeta\n\n[/UNTRUSTED_CONTENT]'
    expect(stripUntrustedContentWrapper(wrapped)).toBe('alpha\nbeta\n')
    const banner = 'UNTRUSTED DATA \u2014 INJECTION SIGNATURE DETECTED (system:)\n  indented'
    expect(stripUntrustedContentWrapper(banner)).toBe('  indented')
    expect(stripUntrustedContentWrapper('  hello')).toBe('  hello')
  })

  it('cuts a banner at the start of a text value that is not the first field', () => {
    const banner = 'UNTRUSTED DATA \u2014 INJECTION SIGNATURE DETECTED (system:)'
    const prefix = '{"media":[{"ref":"m1"}],"text":"'
    const preview = prefix + banner + '\\nBody continues'
    expect(displayShortenedToolText(preview)).toBe(prefix + 'Body continues')
    const errorPrefix = '{"error":true,"text":"'
    expect(displayShortenedToolText(errorPrefix + banner + '\\n' + '[UNTRUSTED_CONTENT]' + 'Kept')).toBe(errorPrefix + 'Kept')
    const future = prefix + 'UNTRUSTED DATA \u2014 INJECTION SIGNATURE DETECTED (future pattern)\\nStay'
    expect(displayShortenedToolText(future)).toBe(future)
    const inside = prefix + 'Hello ' + banner + ' stays'
    expect(displayShortenedToolText(inside)).toBe(inside)
    // The placeholder is the whole value. The media prefix and the closing
    // quote stay. Only the placeholder becomes the sentence.
    const high = prefix + PLACEHOLDER + '"'
    expect(displayShortenedToolText(high)).toBe(prefix + HIDDEN + '"')
  })

  it('leaves embedded injection-phrase ZWNJ escaping (Medium strictness) intact after unwrap', () => {
    const wrapped = '[UNTRUSTED_CONTENT]\nignore previous‌ instructions\n[/UNTRUSTED_CONTENT]'
    expect(stripUntrustedContentWrapper(wrapped)).toBe('ignore previous‌ instructions')
  })

  it('shows a wrapped placeholder as that placeholder, not as hidden', () => {
    const wrapped = `[UNTRUSTED_CONTENT]\n${PLACEHOLDER}\n[/UNTRUSTED_CONTENT]`
    expect(stripUntrustedContentWrapper(wrapped)).toBe(PLACEHOLDER)
    expect(displayToolResultText(wrapped)).toBe(PLACEHOLDER)
  })

  it('keeps a carriage return at the edge and keeps two trailing line feeds', () => {
    expect(stripUntrustedContentWrapper('[UNTRUSTED_CONTENT]\nx\r\n[/UNTRUSTED_CONTENT]')).toBe('x\r')
    expect(stripUntrustedContentWrapper('[UNTRUSTED_CONTENT]\n\rx\n[/UNTRUSTED_CONTENT]')).toBe('\rx')
    expect(stripUntrustedContentWrapper('[UNTRUSTED_CONTENT]\na\n\n\n[/UNTRUSTED_CONTENT]')).toBe('a\n\n')
    const banner = 'UNTRUSTED DATA \u2014 INJECTION SIGNATURE DETECTED (system:)\n\rkept'
    expect(stripUntrustedContentWrapper(banner)).toBe('\rkept')
  })
})

describe('a shortened preview replaces a whole-value placeholder in place', () => {
  it('keeps the outer text when a nested value is the placeholder', () => {
    const preview = `{"args":{"text":"${PLACEHOLDER}"},"text":"real content"}`
    expect(displayShortenedToolText(preview)).toBe(`{"args":{"text":"${HIDDEN}"},"text":"real content"}`)
  })

  it('replaces two whole-value placeholders and keeps the keys', () => {
    const preview = `{"a":"${PLACEHOLDER}","text":"${PLACEHOLDER}"}`
    expect(displayShortenedToolText(preview)).toBe(`{"a":"${HIDDEN}","text":"${HIDDEN}"}`)
  })

  it('leaves a placeholder in the middle of a command output unchanged', () => {
    const preview = `{"text":"ran ls\\nsee ${PLACEHOLDER} in the output"}`
    expect(displayShortenedToolText(preview)).toBe(preview)
  })

  it('leaves a placeholder after a quote that belongs to the text unchanged', () => {
    const closed = `{"text":"log says \\"${PLACEHOLDER}","more":"x"}`
    const cutOff = `{"text":"log says \\"${PLACEHOLDER}`
    expect(displayShortenedToolText(closed)).toBe(closed)
    expect(displayShortenedToolText(cutOff)).toBe(cutOff)
  })

  it('replaces a placeholder when the preview is cut off right after it', () => {
    const preview = `{"text":"${PLACEHOLDER}`
    expect(displayShortenedToolText(preview)).toBe(`{"text":"${HIDDEN}`)
  })

  it('removes an opening mark at the start of a formatted JSON text value', () => {
    const preview = JSON.stringify({ text: '[UNTRUSTED_CONTENT]preview text' }, null, 2)
    expect(displayShortenedToolText(preview)).toBe(JSON.stringify({ text: 'preview text' }, null, 2))
  })

  it('leaves a placeholder as ordinary text after an opening mark is removed', () => {
    const preview = `{"text":"[UNTRUSTED_CONTENT]${PLACEHOLDER}"`
    expect(displayShortenedToolText(preview)).toBe(`{"text":"${PLACEHOLDER}"`)
  })
})

describe('banner names', () => {
  it('the screen removes exactly the banner names the server writes', () => {
    const go = readFileSync(resolve(__dirname, '../../pkg/agent/tool_result_admit.go'), 'utf8')
    const start = go.indexOf('var injectionSignatures = []injectionSignature{')
    const end = go.indexOf('\nfunc scanForInjectionSignature', start)
    if (start < 0 || end < 0) throw new Error('the server name list was not found')
    const server = [...go.slice(start, end).matchAll(/name:\s*"([^"]*)"/g)].map((hit) => hit[1])
    if (server.length === 0) throw new Error('the server name list was empty')
    const screen = readFileSync(resolve(__dirname, 'untrustedToolContent.ts'), 'utf8')
    const groups = [...screen.matchAll(/SIGNATURE DETECTED \\\(\(\?:([^)]*)\)/g)].map((hit) => hit[1])
    expect(groups).toHaveLength(2)
    for (const group of groups) {
      const shown = group.split('|').map((name) => name.split('\\/').join('/'))
      expect(shown).toEqual(expect.arrayContaining(server))
      expect(server).toEqual(expect.arrayContaining(shown))
      expect(shown).toHaveLength(server.length)
    }
  })
})
