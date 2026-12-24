import { useEffect, useState } from 'react'
import type { ChatMessage } from '@/store/chat/types'
import { carrierToSystemLine } from '@/lib/system-line-adapter'
import { OutcomeDisclosure } from './OutcomeDisclosure'
import { ChatColumn } from './ChatColumn'
import { SystemLine, systemLineAnnouncement } from './SystemLine'

type HelperEvent = NonNullable<ChatMessage['helperEvent']>

// A live row can move between the live tail and the virtualized history. Keep
// its announcement receipt across that remount without retaining old payloads.
// Replay dedup preserves this payload object; cold/rebuilt history has no cue.
const announcedEvents = new WeakSet<HelperEvent>()

/**
 * A helper's event line (notifications spec §11.2, helper row): a thin
 * wrapper that folds long text, around the one system-line renderer. The
 * adapter picks the line type by kind; SystemLine draws the icon, the hidden
 * prefix and the text. The live region announces once per event, also when
 * the row remounts.
 */
export function HelperEventRow({ event, messageId, sessionId, announce = false, pending = false }: {
  event: HelperEvent
  messageId: string
  sessionId?: string
  announce?: boolean
  pending?: boolean
}) {
  const [live] = useState(() => announce && !announcedEvents.has(event))
  const [announcement, setAnnouncement] = useState('')
  const line = carrierToSystemLine({ type: 'helper_event', session_id: sessionId ?? '', message_id: messageId, helper_event: event })
  const announced = line ? systemLineAnnouncement(line) : ''
  useEffect(() => {
    if (!live) return
    announcedEvents.add(event)
    // Mount the empty live region before changing its content, so the
    // sentence is read as a change.
    setAnnouncement(announced)
  }, [event, live, announced])

  if (line === null) return null
  // #2059 F07 (hands-on VA-01b): a helper's line stands between messages, so
  // it fills the composer's centred column like every other chat notice. The
  // row wrappers in SystemMessageRows/MessageItem add no padding around it.
  return (
    <ChatColumn>
      <div className="py-[var(--space-2)]">
        <OutcomeDisclosure
          fill
          label={event.text}
          data-testid="helper-event-line"
          data-helper-event-kind={event.kind}
          data-repair-pending={pending || undefined}
        >
          <SystemLine
            line={line}
            provenance={live ? 'live' : 'history'}
            announcement={announcement}
            testId="helper-event-system-line"
            textClassName="flex-1 truncate group-open:whitespace-pre-wrap group-open:break-words"
          />
        </OutcomeDisclosure>
      </div>
    </ChatColumn>
  )
}
