// Candidate-built utility rules for task #2083's radioTarget re-aim
// (CHECK conditions W1/W4): compile the app stylesheet once, build with the
// candidate, and attribute emitted declarations to that candidate BY
// SELECTOR — the utility rule's selector contains the CSS-escaped class
// name, so declarations bind to the element's own class even though the
// build output also carries the whole @source-scanned utility set of the
// app (globals.css scans src/). jsdom cannot cascade or lay out; this reads
// the compiled output, never a rendered box.
//
// W2 NOTE: the Root returned by `compiledForCandidates` contains BOTH the
// candidate-emitted utility rules AND everything the app scan emits, plus
// Tailwind's `*, ::before, ::after { --tw-… }` plumbing. That scanned set is
// INTENDED, not noise: globals.css's `@source '../'` is what the app itself
// ships, so building through globals.css measures the app's real compiled
// output; declarations are bound to the candidate by exact selector match.
// It must NEVER be handed to the hit-region reader (`dsActionBox`) in the
// re-aimed test — that reader consumes `stylesheetU2()` only.
import { readFileSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { compile } from '@tailwindcss/node'
import { parse, type AtRule, type Document, type Root, type Rule } from 'postcss'

type Compiler = Awaited<ReturnType<typeof compile>>

const compilers = new Map<string, Promise<Compiler>>()
function compilerFor(name: string): Promise<Compiler> {
  if (!compilers.has(name)) {
    const entry = resolve('src/styles', name)
    compilers.set(name, compile(readFileSync(entry, 'utf8'), { base: dirname(entry), onDependency() {} }))
  }
  return compilers.get(name)!
}

const built = new Map<string, Promise<Root>>()
function compiledForCandidates(candidates: readonly string[], name = 'globals.css'): Promise<Root> {
  const key = `${name}::${[...candidates].sort().join('\u0000')}`
  if (!built.has(key)) {
    built.set(key, compilerFor(name).then((compiler) => parse(compiler.build([...candidates]))))
  }
  return built.get(key)!
}

export interface EmittedDeclarations {
  /** Declarations of rules inside a `(pointer: coarse)` media ancestor. */
  coarse: Record<string, string[]>
  /** Declarations of rules with no media ancestor. */
  plain: Record<string, string[]>
}

/** CSS-escape a candidate so it can be matched inside a compiled selector. */
function escapeCandidate(candidate: string): string {
  return candidate.replace(/[\\:.()[\]]/g, '\\$&')
}

function inCoarseMedia(rule: Rule): boolean {
  for (let parent: Root | Rule | AtRule | Document | undefined = rule.parent; parent; parent = parent.parent) {
    if (parent.type === 'atrule' && parent.name === 'media' && parent.params.replace(/\s+/g, '') === '(pointer:coarse)') {
      return true
    }
  }
  return false
}

function collectFor(root: Root, escaped: string): EmittedDeclarations {
  const coarse: Record<string, string[]> = {}
  const plain: Record<string, string[]> = {}
  root.walkRules((rule: Rule) => {
    // Bind by selector, EXACTLY (W-b): the whole comma-part must be this
    // candidate's class, so `gap-0` cannot match `.gap-0\.5` and `w-full`
    // cannot match `.md\:w-full` in the scanned output.
    const matchesCandidate = rule.selector.split(',').some((part) => part.trim() === `.${escaped}`)
    if (!matchesCandidate) return
    const bucket = inCoarseMedia(rule) ? coarse : plain
    for (const node of rule.nodes) {
      if (node.type !== 'decl') continue
      const declaration = node as { prop: string; value: string }
      // Custom properties are engine plumbing, not box declarations.
      if (declaration.prop.startsWith('--')) continue
      ;(bucket[declaration.prop] ??= []).push(declaration.value)
    }
  })
  return { coarse, plain }
}

/**
 * Build the app stylesheet with this candidate and collect the declarations
 * of the utility rule compiled for it (selector-bound, W1).
 */
export async function emittedFor(candidate: string, name = 'globals.css'): Promise<EmittedDeclarations> {
  return collectFor(await compiledForCandidates([candidate], name), escapeCandidate(candidate))
}
