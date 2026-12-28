import { CreateImageResult as CreateImageResultSchema } from '@/lib/api/generated/ws-schemas'
import type { CreateImageResult, ImageFailed, LibraryRef } from '@/lib/api/generated/asyncapi-types'
import type { ToolCall } from '@/lib/api'
import { readImageFailure } from './toolResultSentinels'

/** An image call's agent-facing success record is one line, not the whole result. */
export function parseCreateImageResult(result: unknown): CreateImageResult | undefined {
  const text = typeof result === 'object' && result !== null && 'text' in result ? result.text : result
  if (typeof text !== 'string') return undefined
  for (const line of text.split('\n')) {
    if (!line.trimStart().startsWith('{')) continue
    let candidate: unknown
    try {
      candidate = JSON.parse(line)
    } catch {
      // A note or truncated JSON line before the status record isn't the record.
      continue
    }
    const parsed = CreateImageResultSchema.safeParse(candidate)
    if (parsed.success) return parsed.data
  }
  return undefined
}

export function buildImageRetryMessage(params: unknown): string | undefined {
  if (!params || typeof params !== 'object' || !('prompt' in params) || typeof params.prompt !== 'string' || !params.prompt.trim()) return undefined
  const lines = ['Make this picture again:', params.prompt]
  if ('shape' in params && typeof params.shape === 'string' && params.shape) lines.push(`Shape: ${params.shape}`)
  if ('quality' in params && typeof params.quality === 'string' && params.quality) lines.push(`Quality: ${params.quality}`)
  if ('name' in params && typeof params.name === 'string' && params.name) lines.push(`Name: ${params.name}`)
  if ('images' in params && Array.isArray(params.images)) {
    for (const path of params.images) {
      if (typeof path === 'string' && path) lines.push(`Starting picture: ${path}`)
    }
  }
  return lines.join('\n')
}

export function imageFailureAction(kind: ImageFailed['kind'] | undefined) {
  switch (kind) {
    case 'not_set_up':
    case 'no_credit':
    case 'plan_used_up':
      return { label: 'Choose an image model', row: 'image-model' } as const
    case 'sign_in_again':
      return { label: 'Open provider settings' } as const
    case 'connection_dropped':
      return { label: 'Try again' } as const
    default:
      return undefined
  }
}

export const MAKING_PICTURE = 'Making the picture…'
export const PICTURE_READY = 'Picture ready.'
export const UNKNOWN_PICTURE_RESULT = "I couldn't read the picture result."
export const STOPPED_PICTURE = 'Stopped. The picture may still be charged. If it was finished and saved, it is in the folder "images".'

// Approval refusals are saved in an envelope and sent live as plain text.
// Match only the known reader-facing sentences, not arbitrary result text.
const IMAGE_APPROVAL_REFUSALS = new Set([
  'Not run: the approval request was denied.',
  'Not run: the approval request expired before anyone answered it.',
  'Not run: the turn was cancelled while the approval request was open.',
  'Not run: the session was cancelled, which auto-denied this pending approval request.',
  'Not run: the gateway was shutting down when the approval request was cancelled.',
])

function readImageApprovalRefusal(result: unknown): string | undefined {
  const text = result && typeof result === 'object' && 'error' in result && result.error === true &&
    'reason' in result && typeof result.reason === 'string' && 'text' in result ? result.text : result
  return typeof text === 'string' && IMAGE_APPROVAL_REFUSALS.has(text) ? text : undefined
}

type ImageOutcome =
  | { kind: 'failure'; text: string; failureKind?: ImageFailed['kind'] }
  | { kind: 'saved-not-shown'; text: string; libraryRef?: LibraryRef }
  | { kind: 'stopped' | 'saved-as' | 'unrecognized-result'; text: string }

/** Plain user-facing outcomes only. Do not pass the result object into the line. */
export function imageOutcomes(call: ToolCall, hasPicture: boolean): ImageOutcome[] {
  if (call.status === 'running') return []
  if (call.status === 'error' || call.status === 'cancelled') {
    const refusal = readImageApprovalRefusal(call.result)
    if (refusal) return [{ kind: 'failure', text: refusal }]
  }
  if (call.status === 'cancelled') return [{ kind: 'stopped', text: STOPPED_PICTURE }]
  const failure = readImageFailure(call.result) ?? (call.status === 'error' ? readImageFailure(call.error) : undefined)
  if (failure) return [{ kind: 'failure', text: failure.reason, failureKind: failure.kind }]
  const result = call.status === 'success' ? parseCreateImageResult(call.result) : undefined
  if (!result) return hasPicture && call.status === 'success' ? [] : [{ kind: 'unrecognized-result', text: UNKNOWN_PICTURE_RESULT }]

  const lines: ImageOutcome[] = []
  if (!result.shown && !hasPicture) {
    lines.push({ kind: 'saved-not-shown', text: `The picture is ready, but I could not show it here. It is saved as ${result.path}.`, libraryRef: result.library_ref })
  }
  if (result.saved_as) {
    const file = result.path.split('/').at(-1)
    lines.push({ kind: 'saved-as', text: `The provider sent a ${result.saved_as}, so I saved it as ${file}.` })
  }
  return lines
}

export function createdImageShape(params: unknown): 'square' | 'landscape' | 'portrait' {
  if (typeof params === 'object' && params !== null && 'shape' in params) {
    if (params.shape === 'landscape' || params.shape === 'portrait') return params.shape
  }
  return 'square'
}
