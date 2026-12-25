// Notifications spec §11.2: a group member's line goes through the one
// adapter table. Running members are grey and in progress; a member waiting
// on the person here needs them; a failed or interrupted member is red; every
// other ending is grey and still. The text passes through unchanged.
import { describe, expect, it } from 'vitest'
import { carrierToSystemLine } from './system-line-adapter'
import type { RoomDeliveryState } from '@/lib/api/generated/asyncapi-types'

const TEXT = 'Mia is working on the report.'

function member(state: RoomDeliveryState['state'], attention = false) {
  return carrierToSystemLine({ type: 'room_member_line', room_id: 'room-7', agent_id: 'mia', state, text: TEXT, attention })
}

describe('room_member_line', () => {
  it.each([
    ['working', false],
    ['admitted', false],
    ['waiting_on_user', false],
    ['awaiting_approval', false],
  ] as const)('%s (attention %s) is an info line in progress', (state, attention) => {
    expect(member(state, attention)).toEqual({
      line_id: 'room-member:room-7:mia',
      line_type: 'info',
      in_progress: true,
      text: TEXT,
      min_level: 'normal',
    })
  })

  it.each(['waiting_on_user', 'awaiting_approval'] as const)('%s with attention needs the person and is not in progress', (state) => {
    expect(member(state, true)).toMatchObject({ line_type: 'needs_you', in_progress: false, text: TEXT })
  })

  it.each(['failed', 'interrupted'] as const)('%s is an error line without an action of its own', (state) => {
    const line = member(state)
    expect(line).toMatchObject({ line_type: 'error', in_progress: false, text: TEXT })
    expect(line?.action).toBeUndefined()
  })

  it.each(['refused', 'unavailable', 'held', 'cancelled'] as const)('%s is a still info line', (state) => {
    expect(member(state, true)).toMatchObject({ line_type: 'info', in_progress: false, text: TEXT })
  })
})
