import { Fragment } from 'react'
import { useMessage } from '@assistant-ui/react'
import { useRouter } from '@tanstack/react-router'
import { openLibraryAt } from '@/components/library/openLibraryAt'
import { makeAssistantToolUI, resolvedToolPartError } from '@/lib/assistant-tool-status'
import { isCancelledStatus } from '@/lib/toolStatusConfig'
import type { ToolCall } from '@/lib/api'
import { useSessionStore } from '@/store/session'
import { CREATE_IMAGE_TOOL, useCreatedImageSlot, type CreatedImageSlot } from '../createdImageProjection'
import { CreatedImageFrame, CreatedImagePicture } from '../CreatedImageMedia'
import { useConversationKind } from '../conversationSource'
import { SystemLine, type SystemLineButton } from '../SystemLine'
import { retryImageCall } from '../useCreatedImageActions'
import { buildImageRetryMessage, imageFailureAction, imageOutcomes } from './createImageResult'

export function CreateImageToolBlock({ call, messageId, running }: {
  call: ToolCall
  messageId: string
  running: boolean
}) {
  const kind = useConversationKind()
  const slot = useCreatedImageSlot(messageId, call.id)
  if (kind === 'room') return null
  const current = slot?.call ?? call
  if (!slot?.media && running && current.status === 'running') return <CreatedImageFrame callId={call.id} params={current.params} messageId={messageId} />
  if (slot?.inRow && !slot.row) return null
  const pictures = slot?.row?.pictures ?? (slot?.media ? [{ callId: call.id, media: slot.media, messageId }] : [])
  const outcomes = slot?.row?.outcomes ?? [slot ?? { call, messageId }]
  return (
    <>
      <CreatedImagePicture pictures={pictures} params={current.params} turnId={slot?.turnId} />
      {outcomes.map(outcome => (
        <ImageCallLine key={JSON.stringify([outcome.messageId, outcome.call.id])} slot={outcome} />
      ))}
    </>
  )
}

export function ImageCallLine({ slot }: { slot: CreatedImageSlot }) {
  const router = useRouter({ warn: false })
  const inRoom = useConversationKind() === 'room'
  const activeSessionId = useSessionStore(s => inRoom ? null : s.activeSessionId)
  const sessionId = inRoom ? null : slot.sessionId ?? activeSessionId
  const { call, messageId } = slot
  return (
    <Fragment>
      {imageOutcomes(call, !!slot.media).map(outcome => {
        let button: SystemLineButton | undefined
        if (outcome.kind === 'failure') {
          const action = imageFailureAction(outcome.failureKind)
          if (action?.label === 'Try again') {
            const text = buildImageRetryMessage(call.params)
            if (sessionId && text) button = { label: action.label, onClick: () => retryImageCall(sessionId, messageId, call.id, text) }
          } else if (action) {
            const row = 'row' in action ? action.row : undefined
            const path = `/settings?tab=providers${row ? `&row=${row}` : ''}`
            button = {
              label: action.label,
              href: router?.history.createHref(path) ?? path,
              onClick: () => { void router?.navigate({ to: '/settings', search: { tab: 'providers', row } }) },
            }
          }
        } else if (outcome.kind === 'saved-not-shown' && outcome.libraryRef) {
          const ref = outcome.libraryRef
          button = { label: 'Open in Library', onClick: () => openLibraryAt({ workspaceId: ref.workspace_id, path: ref.path }) }
        }
        return (
          <SystemLine
            key={outcome.kind}
            line={{ line_id: `${messageId}:${call.id}:${outcome.kind}`, line_type: outcome.kind === 'failure' || outcome.kind === 'unrecognized-result' ? 'error' : 'info', text: outcome.text, min_level: 'normal' }}
            provenance="history"
            liveRegion={false}
            button={button}
            testId="create-image-line"
            dataAttributes={{ 'data-image-call-id': call.id, 'data-image-message-id': messageId, 'data-image-line': outcome.kind }}
          />
        )
      })}
    </Fragment>
  )
}

export const CreateImageToolUI = makeAssistantToolUI({
  toolName: CREATE_IMAGE_TOOL,
  render: function CreateImageLive({ toolCallId, args, result, status, isError, artifact }) {
    const message = useMessage()
    const call: ToolCall = {
      id: toolCallId,
      tool: CREATE_IMAGE_TOOL,
      params: args,
      result,
      error: resolvedToolPartError(artifact),
      status: status.type === 'running' ? 'running' : isCancelledStatus(status) ? 'cancelled'
        : isError || (status.type === 'incomplete' && status.reason === 'error') ? 'error' : 'success',
    }
    return <CreateImageToolBlock call={call} messageId={message.id} running={status.type === 'running'} />
  },
})