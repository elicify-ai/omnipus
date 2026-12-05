import fs from 'node:fs'
import path from 'node:path'
import { createHash } from 'node:crypto'

const ROOT = '/workspace/scratch/2051-ta-next'
const JOB = path.join(ROOT, 'tests/2051-ta-evidence/receipts-20261205/C')
const requirements = JSON.parse(fs.readFileSync(path.join(JOB, 'requirements.json'), 'utf8'))
const [mode, directory, rawExit] = process.argv.slice(2)
const digest = (file) => createHash('sha256').update(fs.readFileSync(file)).digest('hex')
const fail = (message) => { throw new Error(message) }
const emit = (file, report) => {
  fs.writeFileSync(file, JSON.stringify(report, null, 2) + '\n')
  console.log(JSON.stringify(report))
}
const flatten = (suites) => (suites ?? []).flatMap((suite) => [
  ...(suite.specs ?? []), ...flatten(suite.suites),
])

if (mode === 'files') {
  const manifest = path.join(JOB, 'source.sha256')
  const manifestHash = digest(manifest)
  if (manifestHash !== 'c60750451212aeb6a7698c89c4f65561a459f9f5d10f43c4542314d34a638cd6') fail('Pod-pinned source manifest differs')
  const lines = fs.readFileSync(manifest, 'utf8').trimEnd().split('\n')
  if (lines.length !== 15675) fail(`Expected 15675 committed files; got ${lines.length}`)
  const mismatches = []
  for (const line of lines) {
    const match = /^([a-f0-9]{64})  (.+)$/.exec(line)
    if (!match) fail(`Invalid source hash manifest record: ${line}`)
    try {
      const actual = digest(path.join(ROOT, match[2]))
      if (actual !== match[1]) mismatches.push({ file: match[2], expected: match[1], actual })
    } catch (error) { mismatches.push({ file: match[2], error: String(error) }) }
  }
  emit(path.join(directory, 'files.json'), {
    sha: requirements.sha, manifest_sha256: manifestHash, checked: lines.length, mismatches,
    instrument: 'File SHA-256 only; Git identity was recorded on the pod, not queried here',
  })
  if (mismatches.length) fail('Source file SHA-256 mismatch')
} else if (mode === 'go') {
  const text = fs.readFileSync(path.join(directory, 'GO_TEST.log'), 'utf8')
  const names = (kind) => Array.from(text.matchAll(new RegExp(`^--- ${kind}: (\\S+)`, 'gm')), (match) => match[1])
  const passed = names('PASS'), skipped = names('SKIP'), failed = names('FAIL')
  const starts = Array.from(text.matchAll(/^=== RUN\s+(\S+)/gm), (match) => match[1])
  const expected = [...requirements.go_tests].sort()
  const report = { sha: requirements.sha, raw_exit: Number(rawExit), started: starts.length,
    pass: passed.length, skip: skipped.length, fail: failed.length, passed, skipped, failed }
  emit(path.join(directory, 'go-census.json'), report)
  if (Number(rawExit) !== 0 || passed.length !== 20 || skipped.length !== 0 || failed.length !== 0 ||
      JSON.stringify([...passed].sort()) !== JSON.stringify(expected) ||
      JSON.stringify([...starts].sort()) !== JSON.stringify(expected)) fail('Required exact 20 PASS / 0 SKIP census not met')
} else if (mode === 'playwright') {
  const report = JSON.parse(fs.readFileSync(path.join(directory, 'playwright.json'), 'utf8'))
  const specs = flatten(report.suites)
  const tests = specs.flatMap((spec) => spec.tests ?? [])
  const results = tests.flatMap((test) => test.results ?? [])
  const counts = { passed: results.filter((result) => result.status === 'passed').length,
    skipped: results.filter((result) => result.status === 'skipped').length,
    failed: results.filter((result) => result.status !== 'passed' && result.status !== 'skipped').length }
  const versionReceipts = []
  for (const result of results) for (const attachment of result.attachments ?? []) {
    if (attachment.name !== 'F24-exact-version-setup-only') continue
    let value
    if (attachment.body) value = JSON.parse(Buffer.from(attachment.body, 'base64').toString('utf8'))
    else if (attachment.path) value = JSON.parse(fs.readFileSync(attachment.path, 'utf8'))
    else fail('Version attachment has no readable content')
    versionReceipts.push(value)
  }
  const census = { sha: requirements.sha, raw_exit: Number(rawExit), collected: specs.length,
    tests: tests.length, attempts: results.length, ...counts, report_errors: report.errors ?? [],
    stats: report.stats, expected_statuses: tests.map((test) => test.expectedStatus),
    result_statuses: results.map((result) => result.status),
    retries: results.map((result) => result.retry),
    titles: specs.map((spec) => spec.title),
    errors: results.flatMap((result) => result.errors ?? []), version_receipts: versionReceipts }
  emit(path.join(directory, 'census.json'), census)
  if (Number(rawExit) !== 0 || specs.length !== 1 || tests.length !== 1 || results.length !== 1 ||
      counts.passed !== 1 || counts.skipped !== 0 || counts.failed !== 0 ||
      (report.errors ?? []).length || tests[0].expectedStatus !== 'passed' || results[0].retry !== 0 ||
      specs[0].title !== requirements.s68_title) fail('S-68 did not pass exactly once without skip/retry')
  if (versionReceipts.length !== 1) fail('Exactly one actual native HTTP version receipt is required')
  const receipt = versionReceipts[0]
  if (receipt.candidate !== requirements.sha || !/^[a-f0-9]{7,40}$/.test(receipt.served?.build_sha ?? '') ||
      !requirements.sha.startsWith(receipt.served.build_sha) || receipt.binary_sha256 !== digest(process.env.OMNIPUS_BINARY)) {
    fail('Actual native version/binary receipt differs from the candidate')
  }
} else fail(`Unknown receipt mode: ${mode}`)
