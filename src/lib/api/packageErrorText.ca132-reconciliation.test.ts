// Oracle: CA128/132, B1 "UI text for codes" (element_not_creatable and
// agent_file_unreadable), and docs/export-import.md troubleshooting table
// (export_too_large). Empty server error text never makes a built-text code
// unknown. Real discriminator and text builder; no module mocks.
// Independent CHECK mutant P3: remove the BUILT_TEXT_CODES early return in
// hasUnknownPackageCode. Each row must then fail its exact false assertion.
import { describe, expect, it } from 'vitest'
import { ApiError } from '../api-error'
import { hasUnknownPackageCode, packageErrorMessage } from './packages'

const cases = [
  {
    code: 'element_not_creatable', side: 'import',
    bodyParts: { field: 'description' },
    expected: 'The agent in this bundle breaks a rule for new agents: description',
  },
  {
    code: 'agent_file_unreadable', side: 'export',
    bodyParts: { details: { file: 'SOUL.md', check: 'too_large' } },
    expected: 'A file of this agent could not be read safely (SOUL.md). It is over 1 MB.',
  },
  {
    code: 'export_too_large', side: 'export',
    bodyParts: {},
    // No measured size travels in this refusal (B2A-07); keep the exact text.
    expected: 'This bundle would be more than the 64 MB an import accepts. Choose fewer agents, or remove large files from their instructions.',
  },
] as const

describe('CA132 reconciliation — built-text codes are known even with empty error text', () => {
  it.each(cases)('[P3] $code keeps its exact built text, not the CA128 status sentence', ({ code, side, bodyParts, expected }) => {
    // B1's export/apply refusal tables use 422 for these three codes.
    const error = new ApiError(422, undefined, {
      code,
      body: JSON.stringify({ code, error: '', ...bodyParts }),
    })

    expect(hasUnknownPackageCode(error), `P3 / CA132: ${code} is a known built-text code`).toBe(false)
    expect(packageErrorMessage(error, side), `B1 text table: ${code} builds its full message despite error: ''`).toBe(expected)
  })
})
