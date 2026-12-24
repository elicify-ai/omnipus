/**
 * ProviderFallbackNoteLine — provider-messages spec §6 (US-5, D12): the grey
 * event-line rendering the failover note — exact server-assembled text,
 * "Answered by the Fallback model ({X}) because {Y} was unavailable."
 * (never "backup"), plus the D12 hint ONLY for
 * `unavailable_code === 'model_retired'`.
 *
 * Grammar matches `DelegationEventLine.tsx` (muted caption line, Phosphor
 * mark, no card): this is the same family of system event line. Unlike a
 * one-line event, the note WRAPS (never truncates): its reason is the point
 * of the note and there is no hover tooltip (train 3 hands-on row F6).
 *
 * Notifications spec §7.4 / §11.2: the note quotes why the first model failed
 * (`providerSays`, masked by the server, cut at 300 code points) when the note
 * text does not already carry those words. §12.2 L8 (D75 b): the note shows at
 * every level while its reply runs, and only at Verbose and Debug once the
 * reply has ended (`replyRunning === false`).
 */
import { ArrowRight } from '@phosphor-icons/react'
import { providerSaysForMainLine } from '@/lib/llm-error'
import { showsDetailRow } from '@/lib/detail-level'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { ChatColumn } from './ChatColumn'

const MODEL_SETTINGS_HINT = "Pick a new model in the agent's settings."

export function ProviderFallbackNoteLine({
  message,
  pickNewModelHint,
  providerSays,
  replyRunning,
}: {
  message: string
  pickNewModelHint?: boolean
  /** §7.4: the provider's own words on why the first model failed. */
  providerSays?: string
  /**
   * §12.2 L8: false once the reply this note belongs to has ended. Undefined
   * when the caller does not know, which keeps the note visible.
   */
  replyRunning?: boolean
}) {
  const detailLevel = useChatPreferencesStore((s) => s.detailLevel)
  if (replyRunning === false && !showsDetailRow(detailLevel, 'L8', { inProgress: false })) return null
  // Stored retired notes already end with the hint; live notes carry it as
  // a flag. Preserve the stored message in state and present both carriers
  // with one shared hint line, without rewriting saved copy or model facts.
  const noteText = pickNewModelHint && message.endsWith(MODEL_SETTINGS_HINT)
    ? message.slice(0, -MODEL_SETTINGS_HINT.length).trimEnd()
    : message
  const quote = providerSaysForMainLine(providerSays, message)
  // #2059 F07: the note sits in the composer's centred column (ChatColumn),
  // not the wider message column, on the live and the history path alike.
  return (
    <ChatColumn inset={false}>
      <div
        data-testid="provider-fallback-note"
        className="flex min-w-0 flex-col gap-[var(--space-0-5)] px-[var(--space-3)] py-[var(--space-0-5)]"
      >
        <div className="flex min-w-0 items-center gap-[var(--space-1)]">
          <ArrowRight size={12} weight="bold" aria-hidden className="shrink-0" />
          <span className="min-w-0 wrap-break-word text-[length:var(--type-caption-size)] text-[var(--color-muted)]">
            {noteText}
            {quote !== undefined && (
              <>
                {' '}
                <q data-testid="provider-fallback-note-provider-says" className="whitespace-pre-wrap">{quote}</q>
              </>
            )}
          </span>
        </div>
        {pickNewModelHint && (
          <span className="min-w-0 wrap-break-word pl-[var(--space-3)] text-[length:var(--type-caption-size)] text-[var(--color-muted)]">
            {MODEL_SETTINGS_HINT}
          </span>
        )}
      </div>
    </ChatColumn>
  )
}
