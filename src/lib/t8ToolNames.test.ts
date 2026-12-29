import { describe, expect, it } from 'vitest'
import { humanizeToolName } from './humanizeToolName'

// Oracle: tool-parity r17 17.4, FR-161/162, not inferred labels.
describe('T8 canonical labels and existing Ask groups', () => {
  it.each([
    ['get_task', 'Read task'],
    ['get_plan', 'Read plan'],
    ['get_goal', 'Read goal'],
    ['update_plan', 'Update plan'],
  ])('17.4 %s is %s', (name, label) => {
    expect(humanizeToolName(name)).toBe(label)
  })
})
