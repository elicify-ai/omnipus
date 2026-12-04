/**
 * ChatSection — Settings → Chat tab.
 *
 * Local, per-device chat display preferences. One setting: the chat detail
 * level (notifications spec §12.1) — Normal · Verbose · Debug — which decides
 * how much of the agent's work the chat shows (src/lib/detail-level.ts).
 *
 * This is a pure client-side display preference (backed by
 * useChatPreferencesStore, persisted to localStorage). It does not cross the
 * gateway/API boundary, does not call any REST endpoint, and does not affect
 * what is stored in the session transcript — it only changes what is
 * rendered on this device.
 */

import { ChatCircleText } from '@phosphor-icons/react'
import { Card } from '@/components/ui/card'
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control'
import { isDetailLevel, type DetailLevel } from '@/lib/detail-level'
import { useChatPreferencesStore } from '@/store/chatPreferences'

const DETAIL_LEVEL_OPTIONS: ReadonlyArray<{ value: DetailLevel; label: string }> = [
  { value: 'normal', label: 'Normal' },
  { value: 'verbose', label: 'Verbose' },
  { value: 'debug', label: 'Debug' },
]

export function ChatSection(): React.ReactElement {
  const detailLevel = useChatPreferencesStore((s) => s.detailLevel)
  const setDetailLevel = useChatPreferencesStore((s) => s.setDetailLevel)

  return (
    <div className="space-y-[var(--space-3)]">
      {/* Header */}
      <div className="flex items-center gap-[var(--space-2)]">
        <ChatCircleText size={18} className="text-[var(--color-secondary)]" />
        <h2 className="text-[length:var(--type-body-compact-size)] font-semibold text-[var(--color-secondary)]">Chat display</h2>
      </div>

      {/* Detail level card */}
      <Card className="p-[var(--space-3)] space-y-[var(--space-2-5)]">
        <div className="flex items-start justify-between gap-[var(--space-3)]">
          <div className="flex-1 min-w-0">
            <p id="chat-detail-level-label" className="text-[length:var(--type-body-compact-size)] text-[var(--color-secondary)]">
              Detail level
            </p>
            <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)] mt-[var(--space-0-5)]">
              How much of the agent's work the chat shows. Normal shows the conversation, results,
              requests that need you and a short line for each tool call. Verbose adds tool results,
              every delegation step, timings and cost, and technical details on problems. Debug also
              shows internal IDs and the full failure details.
            </p>
          </div>
          <SegmentedControl
            aria-labelledby="chat-detail-level-label"
            value={detailLevel}
            onValueChange={(value) => {
              if (isDetailLevel(value)) setDetailLevel(value)
            }}
            data-testid="chat-detail-level"
          >
            {DETAIL_LEVEL_OPTIONS.map((option) => (
              <SegmentedControlItem key={option.value} value={option.value}>
                {option.label}
              </SegmentedControlItem>
            ))}
          </SegmentedControl>
        </div>

        {/* Helper text */}
        <p className="text-[length:var(--type-caption-size)] text-[var(--color-muted)] leading-relaxed">
          This is a local, per-device display preference — it is not synced across
          devices and does not change what is stored in the session transcript.
        </p>
      </Card>
    </div>
  )
}
