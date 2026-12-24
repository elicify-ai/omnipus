// Stored notifications of a kind the contract no longer has, browser half
// (#1604 step 1; notifications spec §8.5): the list endpoint leaves such an
// entry out. tests/fixtures/notifications-retired-kinds/list-answer.json is the
// answer it must give for a file holding one retired entry and one current one.
// pkg/gateway/notifications_retired_kind_test.go asserts the server gives
// exactly that answer; this file asserts the browser's generated schema
// accepts it. notifications-centre.contract.test.ts pins that stop_notice
// itself is refused.

import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import { NotificationList } from '@/lib/api/generated/schemas'

const answer = JSON.parse(readFileSync('tests/fixtures/notifications-retired-kinds/list-answer.json', 'utf8')) as {
  items: Record<string, unknown>[]
  unread_count: number
  revision: number
}

describe('NotificationList answer beside a retired stored kind (§8.5, #1604)', () => {
  it('accepts the answer holding only the current entry', () => {
    const parsed = NotificationList.safeParse(answer)
    expect(parsed.error?.issues ?? []).toEqual([])
    expect(parsed.success).toBe(true)
    expect(answer.items.map((item) => item.id)).toEqual(['n-keep'])
    expect(answer.unread_count).toBe(1)
  })

  it('refuses a list holding an entry of a kind outside the contract, so the check can fail', () => {
    const extra = { ...answer.items[0], id: 'n-unknown', type: 'a_kind_outside_the_contract' }
    expect(NotificationList.safeParse({ ...answer, items: [...answer.items, extra] }).success).toBe(false)
  })
})
