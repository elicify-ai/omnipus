// RoomWorkingLines — the calm live view of a group chat (#1449 US-5; D5;
// FR-027, FR-028; ADR-20261028 A3.3, §11 C-I7), drawn with the shared
// system line (notifications spec §11.1 LK-1, LK-3, LK-4; §11.2).
//
// One line per member whose latest request in this group is admitted,
// working, waiting on the person or awaiting approval: "<Agent> is
// working..." with a muted clock sign. No partial answer text is ever shown
// — the finished answer replaces the line (the answer is an entry; the
// delivery moves to `answered`, which draws no line). A request that ended
// failed, interrupted, refused, unavailable, held or cancelled shows that
// state's existing label instead; an interrupted member's line offers
// **Ask again**, which only fills the message box. While the member waits
// on the person and the card is NOT in this group (a helper's card,
// unrelated work, a step that also answers other input or another group —
// D15, D23, D28), the line says so with a warning sign and links to its
// main chat when that chat is known.

import { useNavigate } from '@tanstack/react-router'
import type { RoomDeliveryState } from '@/lib/api/generated/asyncapi-types'
import type { Workspace } from '@/lib/api'
import { SystemLine } from '@/components/chat/SystemLine'
import { carrierToSystemLine } from '@/lib/system-line-adapter'
import { deliveryLabel, memberMainSessionId, ROOM_ASK_AGAIN_EVENT, type RoomAskAgainDetail } from './roomModel'
import { needsAttention } from './useRoomView'

const WORKING_STATES = new Set<RoomDeliveryState['state']>(['admitted', 'working', 'waiting_on_user', 'awaiting_approval'])
const LABELLED_STATES = new Set<RoomDeliveryState['state']>(['failed', 'interrupted', 'refused', 'unavailable', 'held', 'cancelled'])

function memberText(delivery: RoomDeliveryState, name: string, attention: boolean): string {
  if (attention) return `${name} is waiting for you in its main chat.`
  if (WORKING_STATES.has(delivery.state)) return `${name} is working...`
  return `${name} — ${deliveryLabel(delivery, name)}`
}

export function RoomWorkingLines({
  roomId,
  memberStates,
  agentName,
  workspace,
  groupCards,
}: {
  roomId: string
  memberStates: Record<string, RoomDeliveryState>
  agentName: (agentId: string) => string
  workspace: Workspace | undefined
  groupCards: ReadonlySet<string>
}) {
  const navigate = useNavigate()
  const lines = Object.entries(memberStates)
    .filter(([, delivery]) => WORKING_STATES.has(delivery.state) || LABELLED_STATES.has(delivery.state))
  return (
    // One polite live region for the whole view, like the normal chat's
    // status indicator; the lines themselves announce nothing.
    <div data-testid="room-working-lines" aria-live="polite" className="flex flex-col py-[var(--space-1)] empty:hidden">
      {lines.map(([agentId, delivery]) => {
        const name = agentName(agentId)
        const attention = needsAttention(delivery, groupCards)
        const line = carrierToSystemLine({
          type: 'room_member_line',
          room_id: roomId,
          agent_id: agentId,
          state: delivery.state,
          text: memberText(delivery, name, attention),
          attention,
        })
        if (!line) return null
        const mainChat = attention ? memberMainSessionId(workspace, agentId) : undefined
        const button = mainChat
          ? {
              // Spec U37: a real link to the member's main chat. The app uses
              // hash routing, so the address is the "#/" form other in-app
              // links use; a plain click still navigates through the router.
              label: `Open ${name}'s main chat`,
              href: `#/sessions/${encodeURIComponent(mainChat)}`,
              onClick: () => void navigate({ to: '/sessions/$sessionId', params: { sessionId: mainChat } }),
            }
          : delivery.state === 'interrupted'
            ? {
                label: 'Ask again',
                onClick: () => {
                  window.dispatchEvent(new CustomEvent<RoomAskAgainDetail>(ROOM_ASK_AGAIN_EVENT, { detail: { roomId, agentId } }))
                },
              }
            : undefined
        return (
          <SystemLine
            key={agentId}
            line={line}
            provenance="live"
            liveRegion={false}
            testId={`room-working-line-${agentId}`}
            dataAttributes={{ 'data-delivery-state': delivery.state }}
            textLayout="wrap"
            button={button}
          />
        )
      })}
    </div>
  )
}
