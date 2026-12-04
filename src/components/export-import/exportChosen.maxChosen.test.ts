import { readFileSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { expect, it } from 'vitest'
import { parseDocument } from 'yaml'

// #1094 CA ruling 83, C-6 (2026-12-04): one request-code constant must
// equal BOTH schema caps. The YAML is the oracle, never an observed UI value.
// A scratch clone resolves its own schema, so a YAML-only mutant is observable.
const schemaPath = resolve(
  dirname(fileURLToPath(import.meta.url)),
  '../../../contracts/components/schemas/PackageExportPlanRequest.yaml',
)
const requestModules = import.meta.glob<{ MAX_CHOSEN: unknown }>('./exportChosen.ts')

it('MAX_CHOSEN equals both roots.maxItems and exclude.maxItems in the export request YAML [CA83 C-6]', async () => {
  const schema = parseDocument(readFileSync(schemaPath, 'utf8'))
  expect(schema.errors, 'The canonical request YAML must parse without errors').toEqual([])
  const rootsMax = schema.getIn(['properties', 'roots', 'maxItems'])
  const excludeMax = schema.getIn(['properties', 'exclude', 'maxItems'])
  for (const [field, value] of [['roots', rootsMax], ['exclude', excludeMax]] as const) {
    expect(value, `properties.${field}.maxItems must be a numeric schema limit`).toBeTypeOf('number')
    expect(Number.isInteger(value), `properties.${field}.maxItems must be an integer`).toBe(true)
    expect(value, `properties.${field}.maxItems must be positive`).toBeGreaterThan(0)
  }

  // Missing implementation is a named test failure, never an import-time error,
  // skip, hard-coded substitute constant, mock or silently accepted undefined.
  const load = requestModules['./exportChosen.ts']
  if (!load) {
    throw new Error('BLOCKED: exportChosen.ts with MAX_CHOSEN not implemented — required by #1094 CA83 C-6')
  }
  const requestCode = await load()
  if (!('MAX_CHOSEN' in requestCode)) {
    throw new Error('BLOCKED: exportChosen.ts must export MAX_CHOSEN — required by #1094 CA83 C-6')
  }
  expect(requestCode.MAX_CHOSEN, 'The real request-code MAX_CHOSEN must be numeric').toBeTypeOf('number')
  expect(
    { roots: requestCode.MAX_CHOSEN, exclude: requestCode.MAX_CHOSEN },
    'MAX_CHOSEN must equal BOTH properties.roots.maxItems and properties.exclude.maxItems',
  ).toEqual({ roots: rootsMax, exclude: excludeMax })
})
