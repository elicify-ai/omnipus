// Adapted from the author's 4 Dec diagnostic bootstrap: collection control,
// one explicit spec and grep, native fixture-owned gateway, serial execution.
// This S-68-only variant needs no bundled fixture imports or second gateway.
import fs from 'node:fs'
import path from 'node:path'
import { spawn, spawnSync } from 'node:child_process'

const ROOT = '/workspace/scratch/2051-ta-next'
const JOB = path.join(ROOT, 'tests/2051-ta-evidence/receipts-20261205/C')
const [phase, spec, grep] = process.argv.slice(2)
if (!/^S68_[12]$/.test(phase ?? '') || spec !== 'skills-tools.spec.ts' || grep !== 'S-68 overlap:') {
  throw new Error('Expected one named S-68 phase, skills-tools.spec.ts, and exact grep S-68 ')
}
const dir = path.join(JOB, 'results', phase)
fs.mkdirSync(dir, { recursive: true })
const env = { ...process.env, RECEIPT_PHASE: phase }
const selectionArgs = [
  'node_modules/@playwright/test/cli.js', 'test', `tests/e2e/${spec}`,
  '--config=tests/2051-ta-evidence/receipts-20261205/C/playwright.config.mjs', '--grep', grep,
  '--list', '--reporter=json', '--workers=1', '--retries=0',
]
let code = 1
try {
  fs.writeFileSync(path.join(dir, 'collection.command.json'), JSON.stringify([process.execPath, ...selectionArgs]) + '\n')
  const selection = spawnSync(process.execPath, selectionArgs, { cwd: ROOT, env, encoding: 'utf8' })
  fs.writeFileSync(path.join(dir, 'collection.json'), selection.stdout ?? '')
  fs.writeFileSync(path.join(dir, 'collection.stderr.log'), selection.stderr ?? '')
  fs.writeFileSync(path.join(dir, 'collection.exit'), `${selection.status ?? 1}\n`)
  if (selection.error || selection.status !== 0) {
    throw new Error(`Collection instrument failed: exit ${selection.status}; ${selection.error ?? selection.stderr}`)
  }
  const listed = JSON.parse(selection.stdout)
  const flatten = (suites) => (suites ?? []).flatMap((suite) => [ ...(suite.specs ?? []), ...flatten(suite.suites) ])
  const specs = flatten(listed.suites)
  if ((listed.errors ?? []).length || specs.length !== 1 || path.basename(String(specs[0].file)) !== spec ||
      specs[0].title !== 'S-68 overlap: service-header tap regions stay separate and the switch owns its 44x44 square at roots 12 and 14' ||
      specs[0].tests?.length !== 1 || specs[0].tests[0].expectedStatus !== 'passed') {
    throw new Error(`Selection must collect exactly one ordinary S-68 test: ${JSON.stringify(specs.map((item) => ({ file: item.file, title: item.title })))}`)
  }
  console.log(`positive_collection_control=1; file=${spec}; title=${specs[0].title}`)
  const args = selectionArgs.filter((arg) => arg !== '--list' && arg !== '--reporter=json')
  fs.writeFileSync(path.join(dir, 'execution.command.json'), JSON.stringify([process.execPath, ...args]) + '\n')
  console.log(`phase=${phase}; spec=${spec}; grep=${grep}; retries=0; workers=1`)
  code = await new Promise((resolve, reject) => {
    const child = spawn(process.execPath, args, { cwd: ROOT, env, stdio: 'inherit' })
    child.once('error', reject)
    child.once('exit', (status, signal) => {
      if (signal) { reject(new Error(`Playwright exited by signal ${signal}`)); return }
      resolve(status ?? 1)
    })
  })
} catch (error) {
  console.error(error)
  code = 1
} finally {
  fs.writeFileSync(path.join(dir, 'execution.exit'), `${code}\n`)
}
process.exitCode = code
