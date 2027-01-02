// @vitest-environment node
// Notifications spec §13.5 "Independent inventory", as narrowed by the step
// spec section 3.5 (T-47, FR-054, SC-005), for this app: every string written
// at a message-emitting call site — the chat system line and its carrier
// adapter, the banner and page-indicator components and the pop-up host — is
// passed to the voice guard (scripts/check-system-message-voice.sh, §13.4), and
// a bad sentence in a source the guard does not list must still fail. The
// server side is checked in pkg/notifications.
//
// The pop-up call sites (`addToast`) are not read: the second step removes or
// rewrites them (step spec §3.2).
//
// The strings reach the guard as in its self-test: it reads under REPO_ROOT, so
// each check builds a root that links to the real tree and holds a private copy
// of the message catalogue with each string added as a sentence line of its own,
// in chat or outside. The guard's exact-sentence exceptions match a whole
// sentence only (notifications spec §13.4; #1604).

import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import ts from 'typescript'
import { afterAll, describe, expect, it } from 'vitest'

const REPO = process.cwd()
const GUARD = 'scripts/check-system-message-voice.sh'
const CATALOGUE = 'contracts/components/schemas/LLMError.yaml'
/** Attributes whose text a person sees or hears. */
const SHOWN_ATTRIBUTES = new Set(['aria-label', 'title', 'placeholder', 'alt', 'label'])

interface Emitted {
  file: string
  /** In-chat lines follow the in-chat rules, the rest the outside ones. */
  inChat: boolean
  text: string
}

const temporary: string[] = []
afterAll(() => {
  for (const dir of temporary) fs.rmSync(dir, { recursive: true, force: true })
})

function tempDir(prefix: string): string {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), prefix))
  temporary.push(dir)
  return dir
}

function sourceFiles(dir: string): string[] {
  if (!fs.existsSync(dir)) return []
  return fs.readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
    const full = path.join(dir, entry.name)
    if (entry.isDirectory()) return entry.name === 'test' ? [] : sourceFiles(full)
    if (!/\.tsx?$/.test(entry.name) || /\.(test|stories|d)\.tsx?$/.test(entry.name)) return []
    return full.includes(`${path.sep}generated${path.sep}`) ? [] : [full]
  })
}

/** Banner and page-indicator components, the pop-up host, and the system line. */
function isWholeFileSource(rel: string): boolean {
  const name = path.basename(rel)
  return /(Banner|Indicator)\.tsx$/.test(name)
    || name === 'ConnectionStatus.tsx'
    || rel === 'src/components/ui/toast-container.tsx'
    || name === 'SystemLine.tsx'
    || name === 'system-line-adapter.ts'
}

/** Does the string read as words a person sees rather than a key or a class? */
function isSentence(text: string): boolean {
  const trimmed = text.trim()
  return /^["“]?\p{Lu}/u.test(trimmed) && (/\s/.test(trimmed) || /[.!?…]$/.test(trimmed))
}

function strings(node: ts.Node, out: string[]): void {
  if (ts.isImportDeclaration(node) || ts.isTypeNode(node)) return
  if (ts.isCallExpression(node) && node.expression.getText().startsWith('console.')) return
  if (ts.isNewExpression(node) && node.expression.getText() === 'Error') return
  if (ts.isJsxText(node)) {
    if (/\p{L}/u.test(node.text)) out.push(node.text.trim())
    return
  }
  if (ts.isStringLiteralLike(node)) {
    const shown = ts.isJsxAttribute(node.parent) && SHOWN_ATTRIBUTES.has(node.parent.name.getText())
    if (/\p{L}/u.test(node.text) && (shown || isSentence(node.text))) out.push(node.text)
    return
  }
  if (ts.isTemplateExpression(node)) {
    const combined = node.head.text + node.templateSpans.map((span) => `{x}${span.literal.text}`).join('')
    if (isSentence(combined)) out.push(combined)
    for (const span of node.templateSpans) strings(span.expression, out)
    return
  }
  ts.forEachChild(node, (child) => strings(child, out))
}

/** The call sites of the system line inside a file that is not itself one. */
function lineCallSites(source: ts.SourceFile, out: string[]): void {
  const visit = (node: ts.Node): void => {
    const element = ts.isJsxElement(node)
      ? node.openingElement.tagName
      : ts.isJsxSelfClosingElement(node) ? node.tagName : undefined
    const adapterCall = ts.isCallExpression(node) && /SystemLine$/.test(node.expression.getText())
    if (element?.getText() === 'SystemLine' || adapterCall) {
      strings(node, out)
      return
    }
    ts.forEachChild(node, visit)
  }
  visit(source)
}

function inventory(root: string): Emitted[] {
  const found: Emitted[] = []
  for (const file of sourceFiles(path.join(root, 'src'))) {
    const rel = path.relative(root, file).split(path.sep).join('/')
    const content = fs.readFileSync(file, 'utf-8')
    const kind = file.endsWith('.tsx') ? ts.ScriptKind.TSX : ts.ScriptKind.TS
    const source = ts.createSourceFile(file, content, ts.ScriptTarget.Latest, true, kind)
    const texts: string[] = []
    if (isWholeFileSource(rel)) strings(source, texts)
    else if (/SystemLine|system-line-adapter/.test(content)) lineCallSites(source, texts)
    const inChat = rel.startsWith('src/components/chat/') || /system-line-adapter/.test(rel)
    for (const text of texts) found.push({ file: rel, inChat, text })
  }
  return found
}

/** A root that links to the real tree, with a private copy of the catalogue. */
function guardRoot(): string {
  const root = tempDir('voice-root-')
  const parts = CATALOGUE.split('/')
  let source = REPO
  let mirror = root
  parts.forEach((part, index) => {
    for (const entry of fs.readdirSync(source)) {
      if (entry !== part) fs.symlinkSync(path.join(source, entry), path.join(mirror, entry))
    }
    source = path.join(source, part)
    mirror = path.join(mirror, part)
    if (index < parts.length - 1) fs.mkdirSync(mirror)
  })
  fs.copyFileSync(source, mirror)
  return root
}

function runGuard(found: Emitted[]): { passed: boolean; output: string } {
  const root = guardRoot()
  const catalogue = path.join(root, CATALOGUE)
  let text = fs.readFileSync(catalogue, 'utf-8')
  for (const [key, inChat] of [['message', true], ['neutral', false]] as const) {
    const lines = found.filter((item) => item.inChat === inChat)
      .map((item) => `    ${key}: ${JSON.stringify(item.text)}\n`)
    if (lines.length === 0) continue
    const at = new RegExp(`^    ${key}: "`, 'm').exec(text)
    if (!at) throw new Error(`setup: no ${key} sentence in ${CATALOGUE}`)
    text = `${text.slice(0, at.index)}${lines.join('')}${text.slice(at.index)}`
  }
  fs.writeFileSync(catalogue, text)
  try {
    const output = execFileSync('bash', [path.join(REPO, GUARD)], {
      env: { ...process.env, REPO_ROOT: root }, encoding: 'utf-8', stdio: 'pipe',
    })
    return { passed: true, output }
  } catch (error) {
    const failed = error as { status?: number; stdout?: string; stderr?: string }
    if (typeof failed.status !== 'number') throw error
    return { passed: false, output: `${failed.stdout ?? ''}${failed.stderr ?? ''}` }
  }
}

/** All at once first; on a rejection, one at a time to name the sentences. */
function violations(found: Emitted[]): string[] {
  const all = runGuard(found)
  if (all.passed) return []
  const bad = found.filter((item) => !runGuard([item]).passed)
    .map((item) => `${item.file}: ${JSON.stringify(item.text)}`)
  return bad.length > 0 ? bad : [`rejected only together:\n${all.output}`]
}

function requireGuard(): void {
  if (!fs.existsSync(path.join(REPO, GUARD))) {
    throw new Error('BLOCKED: the voice guard is not implemented — required by notifications spec §13.4 (FR-052)')
  }
  const clean = runGuard([])
  if (!clean.passed) throw new Error(`the guard must pass the real sources first:\n${clean.output}`)
}

describe('T-47: every message string this app writes passes the voice guard', () => {
  it('finds the message sources (the instrument)', () => {
    const files = new Set(inventory(REPO).map((item) => item.file))
    expect(files).toContain('src/components/chat/ConnectionStatus.tsx')
    expect(files).toContain('src/components/ui/toast-container.tsx')
  })

  it('passes every found string to the guard', () => {
    requireGuard()
    expect(violations(inventory(REPO))).toEqual([])
  }, 300_000)

  it.each([
    ['catches a planted sentence that breaks the rules', 'Sorry, we lost the connection!', true],
    ['lets a planted sentence that keeps them pass', 'The connection is back.', false],
  ])('%s in a source the guard does not list', (_name, sentence, caught) => {
    requireGuard()
    const root = tempDir('voice-planted-')
    const dir = path.join(root, 'src', 'components', 'planted')
    fs.mkdirSync(dir, { recursive: true })
    fs.writeFileSync(
      path.join(dir, 'PlantedBanner.tsx'),
      `export function PlantedBanner() {\n  return <div role="status">${sentence}</div>\n}\n`,
    )
    const planted = inventory(root)
    expect(planted.map((item) => item.text)).toEqual([sentence])
    expect(violations(planted).length > 0).toBe(caught)
  }, 60_000)
})
