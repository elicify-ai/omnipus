import { useQuery } from '@tanstack/react-query'
import { Callout, CalloutDescription } from '@/components/ui/callout'
import { findServedRow, presentationOf } from '@/lib/effort/servedReasoning'
import { providersCatalogQueryOptions } from '@/lib/providersCatalogQuery'
import { noAnswerText } from '@/lib/truncation'
import { useChatStore } from '@/store/chat'
import { useConversationKind } from './conversationSource'

/**
 * Stands in place of an answer when the model reached its output limit before
 * it could answer (hasNoAnswerAtOutputLimit). It names the effort level exactly
 * when the message box below offers one: the same model and the same catalog
 * the box has already loaded, so nothing is fetched here. A status, not an
 * alert: nobody has to act at once, and an old one must not interrupt a screen
 * reader when the chat is opened again.
 */
export function NoAnswerNotice() {
  const session = useConversationKind() === 'session'
  const model = useChatStore((s) => s.nextModel)
  const provider = useChatStore((s) => s.nextModelProvider)
  const { data: catalog } = useQuery({ ...providersCatalogQueryOptions(), enabled: false })
  const hasLevel = session && presentationOf(findServedRow(catalog, provider ?? '', model ?? '')) === 'chip'
  return (
    <Callout variant="warning" role="status" data-testid="no-answer-notice">
      <CalloutDescription className="text-[var(--color-secondary)]">{noAnswerText(hasLevel)}</CalloutDescription>
    </Callout>
  )
}
