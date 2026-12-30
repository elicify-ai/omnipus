import test, { after } from 'node:test'
import assert from 'node:assert/strict'
import { mkdtempSync, mkdirSync, writeFileSync, readFileSync, rmSync } from 'node:fs'
import { resolve, dirname, basename } from 'node:path'
import ts from 'typescript'
import {
  planGoalIndicatorNonActiveState,
  planGoalPillTrayIconAndPulse,
  planFileWriteConfirmTextClass,
  planTablePartInertProps,
  planSite,
  runCodemod,
  SITES,
} from './codemod-finite-branch.mjs'
import { parseSourceFile, applyEdits } from './codemod-lib.mjs'

const fixtureRoots = []
after(() => {
  for (const root of fixtureRoots) rmSync(root, { recursive: true, force: true })
})

function fixtureRepo() {
  // CI runs `node --test scripts/design-system/codemod-*.test.mjs` on a
  // fresh checkout with no dist/ at all — create the parent explicitly
  // rather than relying on another test file having created it first.
  mkdirSync(resolve('dist/design-system-baseline'), { recursive: true })
  const root = mkdtempSync(resolve('dist/design-system-baseline/codemod-finite-branch-'))
  fixtureRoots.push(root)
  return root
}

function write(root, relPath, content) {
  const abs = resolve(root, relPath)
  mkdirSync(dirname(abs), { recursive: true })
  writeFileSync(abs, content, 'utf8')
  return abs
}

// Pre-apply pinned fixtures (see scripts/design-system/fixtures/codemod-finite-branch/README.md)
// — the pre-commit-0650b3c23 shape of each real P8 site, so these tests stay
// independent of the live src/ tree's current (post-apply) state.
function readFixture(site) {
  return readFileSync(resolve('scripts/design-system/fixtures/codemod-finite-branch', `${basename(site.file)}.fixture`), 'utf8')
}

function editedText(text, edits) {
  return applyEdits(text, edits)
}

function assertParses(filePath, text) {
  const reparsed = parseSourceFile(filePath, text)
  const errors = (reparsed.parseDiagnostics ?? []).filter((d) => d.category === ts.DiagnosticCategory.Error)
  assert.equal(errors.length, 0, `expected valid TS/TSX after rewrite, got: ${errors.map((e) => ts.flattenDiagnosticMessageText(e.messageText, '\n')).join('; ')}`)
}

function plan(planFn, text, filePath = 'src/fixture.tsx') {
  const source = parseSourceFile(filePath, text)
  return { ...planFn(source, text), source, text, filePath }
}

// ════════════════════════════════════════════════════════════════════════
// Site 1 — GoalIndicator.tsx: destructuring off a dispatcher call
// ════════════════════════════════════════════════════════════════════════

const GOAL_INDICATOR_FIXTURE = `function Comp({ state }: { state: string }) {
  return (
    <div>
      {state !== 'active' && (() => {
        const { testId, text, className } = describeNonActiveState(state)
        return (
          <>
            <p className={className} data-testid={testId}>
              {text}
            </p>
          </>
        )
      })()}
    </div>
  )
}
`

test('MATCH (site 1): destructured describeNonActiveState() result becomes a named binding + property access', () => {
  const { ok, edits, text, filePath } = plan(planGoalIndicatorNonActiveState, GOAL_INDICATOR_FIXTURE)
  assert.equal(ok, true)
  assert.equal(edits.length, 4, 'declaration + className attr value + testId attr value + text child')
  const out = editedText(text, edits)
  assert.match(out, /const nonActiveState = describeNonActiveState\(state\)/)
  assert.match(out, /<p className=\{nonActiveState\.className\} data-testid=\{nonActiveState\.testId\}>/)
  assert.match(out, /\{nonActiveState\.text\}/)
  assert.doesNotMatch(out, /\bconst \{ testId, text, className \}/)
  assertParses(filePath, out)
})

test('NO-MATCH (site 1): a file with no describeNonActiveState destructuring is refused cleanly, not crashed', () => {
  const { ok, reason } = plan(planGoalIndicatorNonActiveState, `export function Comp() { return <div>hi</div> }\n`)
  assert.equal(ok, false)
  assert.match(reason, /could not find/)
})

test('REFUSAL (site 1): a renamed destructured field is refused, not silently mis-transformed', () => {
  const mutated = GOAL_INDICATOR_FIXTURE.replace(
    'const { testId, text, className } = describeNonActiveState(state)',
    'const { testId, text, labelClassName } = describeNonActiveState(state)',
  )
  const { ok, reason } = plan(planGoalIndicatorNonActiveState, mutated)
  assert.equal(ok, false)
  assert.match(reason, /no longer match/)
})

test('REFUSAL (site 1): a shadowed destructured name inside a nested scope is refused', () => {
  const mutated = GOAL_INDICATOR_FIXTURE.replace(
    '        return (',
    '        const helper = () => { const className = "shadow"; return className }\n        return (',
  )
  const { ok, reason } = plan(planGoalIndicatorNonActiveState, mutated)
  assert.equal(ok, false)
  assert.match(reason, /ambiguous/)
})

test('IDEMPOTENCY (site 1): a second run on the rewritten output is a clean no-op', () => {
  const first = plan(planGoalIndicatorNonActiveState, GOAL_INDICATOR_FIXTURE)
  const after1 = editedText(first.text, first.edits)
  const second = plan(planGoalIndicatorNonActiveState, after1)
  assert.equal(second.ok, true)
  assert.equal(second.alreadyApplied, true)
  assert.equal(editedText(after1, second.edits), after1)
})

// ════════════════════════════════════════════════════════════════════════
// Site 2 — GoalPillTray.tsx: Icon destructuring + boolean `&&` guard
// ════════════════════════════════════════════════════════════════════════

const GOAL_PILL_TRAY_FIXTURE = `function GoalPill({ frame }: { frame: any }) {
  const config = describePillState(frame.state)
  const { Icon } = config
  return (
    <button className={cn('flex', config.accentClass)}>
      <Icon
        size={13}
        className={cn('shrink-0', config.pulse && 'animate-pulse')}
      />
    </button>
  )
}
`

test('MATCH (site 2): Icon destructuring removed, JSX tag rewritten, pulse guard hardened', () => {
  const { ok, edits, text, filePath } = plan(planGoalPillTrayIconAndPulse, GOAL_PILL_TRAY_FIXTURE)
  assert.equal(ok, true)
  const out = editedText(text, edits)
  assert.doesNotMatch(out, /const \{ Icon \} = config/)
  assert.match(out, /<config\.Icon/)
  assert.match(out, /config\.pulse === true && 'animate-pulse'/)
  assertParses(filePath, out)
})

test('NO-MATCH (site 2): a file with neither Icon destructuring nor pulse guard is refused', () => {
  const { ok, reason } = plan(planGoalPillTrayIconAndPulse, `export function Comp() { return <div>hi</div> }\n`)
  assert.equal(ok, false)
  assert.match(reason, /could not find/)
})

test('REFUSAL (site 2): a renamed Icon destructure (`{ Icon: PillIcon }`) is refused, not guessed at', () => {
  const mutated = GOAL_PILL_TRAY_FIXTURE
    .replace('const { Icon } = config', 'const { Icon: PillIcon } = config')
    .replace('<Icon\n', '<PillIcon\n')
  const { ok, reason } = plan(planGoalPillTrayIconAndPulse, mutated)
  assert.equal(ok, false)
  assert.match(reason, /could not find/)
})

test('REFUSAL (site 2): Icon used as a plain (non-JSX-tag) expression is refused rather than mis-rewritten', () => {
  const mutated = GOAL_PILL_TRAY_FIXTURE.replace(
    '  return (',
    '  const displayName = Icon.displayName\n  return (',
  )
  const { ok, reason } = plan(planGoalPillTrayIconAndPulse, mutated)
  assert.equal(ok, false)
  assert.match(reason, /plain \(non-JSX-tag\) expression/)
})

test('IDEMPOTENCY (site 2): a second run on the rewritten output is a clean no-op', () => {
  const first = plan(planGoalPillTrayIconAndPulse, GOAL_PILL_TRAY_FIXTURE)
  const after1 = editedText(first.text, first.edits)
  const second = plan(planGoalPillTrayIconAndPulse, after1)
  assert.equal(second.ok, true)
  assert.equal(second.alreadyApplied, true)
})

// ════════════════════════════════════════════════════════════════════════
// Site 3 — FileWriteConfirm.tsx: mixed-value ternary split
// ════════════════════════════════════════════════════════════════════════

const FILE_WRITE_CONFIRM_FIXTURE = `function FileOpBlock({ isRefusal, isRunning, isError, isCancelled, reason }: any) {
  const statusConfig = isRefusal && !isRunning
    ? {
        indicator: <span className="dot" />,
        label: 'File already exists',
        textClass: 'text-[var(--color-warning)]',
      }
    : getToolBadgeStatusConfig(
        isRunning ? 'running' : isCancelled ? 'cancelled' : isError ? 'error' : 'success',
        { size: 12, cancelledVariant: 'muted' }
      )
  return (
    <div>
      {statusConfig.indicator}
      <span className={cn('a', statusConfig.textClass)}>{statusConfig.label}</span>
      {reason && <span className={cn('b', statusConfig.textClass)}>{reason}</span>}
    </div>
  )
}
`

test('MATCH (site 3): textClass split into an independent literal-vs-undefined const', () => {
  const { ok, edits, text, filePath } = plan(planFileWriteConfirmTextClass, FILE_WRITE_CONFIRM_FIXTURE)
  assert.equal(ok, true)
  assert.equal(edits.length, 3, 'declaration replacement + two `.textClass` reads')
  const out = editedText(text, edits)
  assert.match(out, /const isRefusalDisplay = isRefusal && !isRunning/)
  assert.match(out, /const textClass = isRefusalDisplay \? 'text-\[var\(--color-warning\)\]' : undefined/)
  assert.doesNotMatch(out, /textClass: 'text-\[var\(--color-warning\)\]'/, 'textClass removed from the object literal branch')
  assert.doesNotMatch(out, /cn\([^)]*statusConfig\.textClass/, 'no cn(...) call reads statusConfig.textClass anymore (a mention inside the explanatory comment is fine)')
  assert.match(out, /cn\('a', textClass\)/)
  assert.match(out, /cn\('b', textClass\)/)
  assertParses(filePath, out)
})

test('NO-MATCH (site 3): a file with no statusConfig ternary is refused cleanly', () => {
  const { ok, reason } = plan(planFileWriteConfirmTextClass, `export function Comp() { return <div>hi</div> }\n`)
  assert.equal(ok, false)
  assert.match(reason, /could not find/)
})

test('REFUSAL (site 3): a changed guard condition is refused rather than mis-split', () => {
  const mutated = FILE_WRITE_CONFIRM_FIXTURE.replace(
    'const statusConfig = isRefusal && !isRunning',
    'const statusConfig = isRefusal',
  )
  const { ok, reason } = plan(planFileWriteConfirmTextClass, mutated)
  assert.equal(ok, false)
  assert.match(reason, /could not find/)
})

test('IDEMPOTENCY (site 3): a second run on the rewritten output is a clean no-op', () => {
  const first = plan(planFileWriteConfirmTextClass, FILE_WRITE_CONFIRM_FIXTURE)
  const after1 = editedText(first.text, first.edits)
  const second = plan(planFileWriteConfirmTextClass, after1)
  assert.equal(second.ok, true)
  assert.equal(second.alreadyApplied, true)
})

// ════════════════════════════════════════════════════════════════════════
// Site 4 — TablePart.tsx: ternary-of-objects read through a template literal
// ════════════════════════════════════════════════════════════════════════

const TABLE_PART_FIXTURE = `function Cell({ inert }: { inert: boolean }) {
  const inertProps = inert
    ? { className: 'cursor-default', onClick: (event: any) => event.stopPropagation() }
    : { className: '' }
  return (
    <td
      className={\`base \${inertProps.className}\`}
      {...(inert ? { onClick: inertProps.onClick, 'data-inert': 'true' } : {})}
    >
      x
    </td>
  )
}
`

test('MATCH (site 4): inertProps ternary-of-objects split into independent literal ternaries', () => {
  const { ok, edits, text, filePath } = plan(planTablePartInertProps, TABLE_PART_FIXTURE)
  assert.equal(ok, true)
  const out = editedText(text, edits)
  assert.match(out, /const inertClassName = inert \? 'cursor-default' : ''/)
  assert.match(out, /const inertOnClick = inert \? \(event: any\) => event\.stopPropagation\(\) : undefined/)
  assert.doesNotMatch(out, /inertProps\.className/)
  assert.doesNotMatch(out, /inertProps\.onClick/)
  assert.match(out, /\$\{inertClassName\}/)
  assertParses(filePath, out)
})

test('NO-MATCH (site 4): a file with no inertProps ternary is refused cleanly', () => {
  const { ok, reason } = plan(planTablePartInertProps, `export function Comp() { return <div>hi</div> }\n`)
  assert.equal(ok, false)
  assert.match(reason, /could not find/)
})

test('REFUSAL (site 4): a third property on the false-branch is refused rather than guessed at', () => {
  const mutated = TABLE_PART_FIXTURE.replace(
    ": { className: '' }",
    ": { className: '', title: 'inert' }",
  )
  const { ok, reason } = plan(planTablePartInertProps, mutated)
  assert.equal(ok, false)
  assert.match(reason, /more than just/)
})

test('IDEMPOTENCY (site 4): a second run on the rewritten output is a clean no-op', () => {
  const first = plan(planTablePartInertProps, TABLE_PART_FIXTURE)
  const after1 = editedText(first.text, first.edits)
  const second = plan(planTablePartInertProps, after1)
  assert.equal(second.ok, true)
  assert.equal(second.alreadyApplied, true)
})

// ════════════════════════════════════════════════════════════════════════
// Mutation proof on isolated copies of the pre-apply production fixtures
// ════════════════════════════════════════════════════════════════════════
// For every one of the four remaining P8 sites: copy the PRE-APPLY fixture (the
// exact pre-commit-0650b3c23 shape of the real src/ file — see
// scripts/design-system/fixtures/codemod-finite-branch/README.md) into an
// isolated fixture repo, prove the codemod plans the expected edit count
// against it (sanity: the site shape this codemod targets is exactly the
// shape it was built and reviewed against), then mutate one distinguishing
// token in the isolated copy and prove the codemod's safety net refuses
// instead of silently mis-transforming — i.e. the suite would catch a real
// regression in any recipe's precision, not just in a synthetic fixture.
//
// These deliberately do NOT read the live src/ files: the codemod already
// applied and committed this exact rewrite (0650b3c23), so the live files no
// longer carry the pre-apply pattern these tests assert on — reading them
// here would make every one of these tests fail forever after a correct
// apply, and would make them fragile to any later, unrelated edit of the
// same files. The fixture pins the recipe's target shape independently of
// the live tree's current state; live-tree idempotence is proven separately
// below.

const REAL_SITE_EXPECTATIONS = [
  {
    id: 'goal-indicator-non-active-state',
    sanity: /const \{ testId, text, className \} = describeNonActiveState\(goalStatus\.state\)/,
    // A rename that KEEPS a simple (no propertyName-colon) binding pattern —
    // still matches the decl-finding predicate, but the bound names no
    // longer equal the expected set, exercising the "no longer match" path
    // rather than the "could not find the decl at all" path.
    mutate: (text) => text.replace(
      'const { testId, text, className } = describeNonActiveState(goalStatus.state)',
      'const { testId, text, labelClassName } = describeNonActiveState(goalStatus.state)',
    ),
    refusalMatch: /no longer match/,
  },
  {
    id: 'goal-pill-tray-icon-and-pulse',
    sanity: /const \{ Icon \} = config/,
    mutate: (text) => text.replace("const { Icon } = config", "const { Icon: PillIcon } = config"),
    refusalMatch: /could not find/,
  },
  {
    id: 'file-write-confirm-text-class',
    sanity: /const statusConfig = isRefusal && !isRunning/,
    mutate: (text) => text.replace(
      "textClass: 'text-[var(--color-warning)]',",
      "textClass: 'text-[var(--color-warning)]', extra: true,",
    ),
    refusalMatch: /could not find/,
  },
  {
    id: 'table-part-inert-props',
    sanity: /const inertProps = inert/,
    mutate: (text) => text.replace(": { className: '' }", ": { className: '', title: 'inert' }"),
    refusalMatch: /more than just/,
  },
]

for (const expectation of REAL_SITE_EXPECTATIONS) {
  const site = SITES.find((s) => s.id === expectation.id)
  test(`MUTATION PROOF (${expectation.id}): isolated copy of the pre-apply fixture for ${site.file} plans as predicted, and a mutated copy is refused instead of silently mis-transformed`, () => {
    const root = fixtureRepo()
    const fixtureText = readFixture(site)
    assert.match(fixtureText, expectation.sanity, `sanity: the pre-apply fixture for ${site.file} still has the exact shape this recipe targets`)

    write(root, site.file, fixtureText)
    const cleanPlan = planSite(root, site)
    assert.equal(cleanPlan.ok, true, `expected the isolated fixture copy to plan cleanly: ${cleanPlan.reason ?? ''}`)
    assert.ok(cleanPlan.edits.length > 0, 'expected at least one edit against the fixture, unmutated')

    const mutated = expectation.mutate(fixtureText)
    assert.notEqual(mutated, fixtureText, 'sanity: mutation actually changed the fixture')
    write(root, site.file, mutated)
    const mutatedPlan = planSite(root, site)
    assert.equal(mutatedPlan.ok, false, 'the mutated copy must be refused, not mis-transformed')
    assert.match(mutatedPlan.reason, expectation.refusalMatch)
  })
}

// ════════════════════════════════════════════════════════════════════════
// End-to-end (a): runCodemod dry-run against a fixture tree — the four
// pre-apply fixtures placed at their original relative paths under a fresh
// temp root — plans exactly the four sites with zero refusals, and --apply
// there is idempotent. This is the fixture-pinned equivalent of what the old
// "against the real repo" test proved before the codemod was committed.
// ════════════════════════════════════════════════════════════════════════

test('END-TO-END (a) dry-run against a fixture tree: runCodemod plans all 4 sites with zero refusals, and --apply is idempotent', () => {
  const root = fixtureRepo()
  for (const site of SITES) write(root, site.file, readFixture(site))

  const dryRun = runCodemod({ repoRoot: root, apply: false })
  assert.equal(dryRun.totalSites, 4)
  assert.equal(dryRun.totalRefused, 0, JSON.stringify(dryRun.results.filter((r) => !r.ok).map((r) => ({ id: r.id, reason: r.reason }))))
  assert.equal(dryRun.totalApplied, 4)
  for (const r of dryRun.results) {
    assertParses(r.filePath, r.after)
  }

  const applied = runCodemod({ repoRoot: root, apply: true })
  assert.equal(applied.totalRefused, 0)
  assert.equal(applied.totalApplied, 4)

  const secondRun = runCodemod({ repoRoot: root, apply: true })
  assert.equal(secondRun.totalRefused, 0)
  assert.equal(secondRun.totalApplied, 0, '--apply is idempotent: a second run over already-applied output makes no further edits')
  assert.equal(secondRun.totalAlreadyApplied, 4)
})

// ════════════════════════════════════════════════════════════════════════
// End-to-end (b): runCodemod dry-run against the REAL, live repo. The
// codemod was already applied and committed (0650b3c23), so this proves
// idempotence on the live tree — zero sites still need the rewrite, zero
// refusals. It does NOT assert the pre-apply pattern (that's (a) and the
// mutation proofs above, both fixture-pinned), so it stays true regardless
// of the live tree's current state, the same way the other codemods'
// "idempotent over an already-fixed tree" tests do.
// ════════════════════════════════════════════════════════════════════════

test('END-TO-END (b) dry-run against the real repo: already applied, plans ZERO sites (idempotent on the live tree)', () => {
  const repoRoot = resolve('.')
  const dryRun = runCodemod({ repoRoot, apply: false })
  assert.equal(dryRun.totalSites, 4, 'the site registry has 4 entries')
  assert.equal(dryRun.totalRefused, 0, JSON.stringify(dryRun.results.filter((r) => !r.ok).map((r) => ({ id: r.id, reason: r.reason }))))
  assert.equal(dryRun.totalApplied, 0, 'zero sites should still need the rewrite — it was already applied and committed in 0650b3c23')
  assert.equal(dryRun.totalAlreadyApplied, 4)
})
