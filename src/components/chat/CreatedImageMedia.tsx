import { ImageSquare } from '@phosphor-icons/react'
import { cva } from 'class-variance-authority'
import { Card } from '@/components/ui/card'
import { cn } from '@/lib/utils'
import { Button } from '@/components/ui/button'
import { openLibraryAt } from '@/components/library/openLibraryAt'
import type { LibraryRef } from '@/lib/api/generated/asyncapi-types'
import type { MediaAttachment } from '@/store/chat/types'
import { ChatImage } from './ChatImage'
import type { CreatedImagePictureEntry } from './createdImageProjection'
import { useCreatedImageActions } from './useCreatedImageActions'
import { createdImageShape, MAKING_PICTURE } from './tools/createImageResult'

// Picture geometry, not spacing tokens: sizes are specified by S-01.
const createdImageFootprint = cva('', {
  variants: {
    shape: {
      square: 'w-full max-w-[300px] aspect-square',
      landscape: 'w-full max-w-[300px] aspect-[3/2]',
      portrait: 'w-full max-w-[200px] aspect-[2/3]',
    },
    thumbnail: { true: 'size-[92px] max-w-full' },
  },
})

export function CreatedImageFrame({ callId, params, messageId }: { callId: string; params: unknown; messageId?: string }) {
  return (
    <Card
      variant="inset"
      data-testid="create-image-frame"
      data-image-call-id={callId}
      data-image-shape={createdImageShape(params)}
      data-image-message-id={messageId}
      data-created-image-focus="frame"
      tabIndex={-1}
      className={cn(createdImageFootprint({ shape: createdImageShape(params) }), 'grid place-content-center justify-items-center text-center text-[var(--color-muted)]')}
    >
      <ImageSquare size={20} aria-hidden="true" />
      <span className="text-[length:var(--type-caption-size)]">{MAKING_PICTURE}</span>
    </Card>
  )
}

const PICTURE_FIT = 'size-full [&>img]:size-full [&>img]:object-contain'

export function CreatedImageActions({ media }: { media: MediaAttachment }) {
  const { change } = useCreatedImageActions(media)
  const ref = media.libraryRef
  return (
    <>
      {ref && (
        <Button type="button" variant="link" size="sm" data-testid="create-image-open-library"
          onClick={() => openLibraryAt({ workspaceId: ref.workspace_id, path: ref.path })}>
          Open in Library
        </Button>
      )}
      {change && (
        <Button type="button" variant="link" size="sm" data-testid="create-image-change" onClick={change}>
          Change this picture
        </Button>
      )}
    </>
  )
}

/** Keep the same picture control keyed by call in single and row layouts. */
function CreatedPictureControl({ picture, small }: { picture: CreatedImagePictureEntry; small: boolean }) {
  const { callId, media } = picture
  const { openViewer } = useCreatedImageActions(media)
  return (
    <ChatImage
      src={media.url}
      alt={media.filename}
      filename={media.filename}
      label={small ? media.filename : undefined}
      thumbnail={small}
      onEnlarge={openViewer}
      viewerActionsOnly
      className={PICTURE_FIT}
      dataAttributes={{
        'data-testid': small ? 'create-image-thumbnail' : 'create-image-enlarge',
        'data-image-call-id': callId,
        ...(picture.messageId ? { 'data-image-message-id': picture.messageId } : {}),
        'data-created-image-focus': 'picture',
      }}
    />
  )
}

function firstLibraryFolder(pictures: readonly CreatedImagePictureEntry[]): LibraryRef | undefined {
  const ref = pictures.find(picture => picture.media.libraryRef)?.media.libraryRef
  if (!ref) return undefined
  const slash = ref.path.lastIndexOf('/')
  return slash > 0 ? { ...ref, path: ref.path.slice(0, slash) } : undefined
}

export function CreatedImagePicture({ pictures, params, turnId }: {
  pictures: readonly CreatedImagePictureEntry[]
  params: unknown
  turnId?: string
}) {
  const small = pictures.length > 1
  const first = pictures[0]
  if (!first) return null
  return (
    <div
      data-testid={small ? 'create-image-row' : 'create-image-picture'}
      data-image-turn-id={turnId}
      data-image-call-id={small ? undefined : first.callId}
      className="min-w-0"
    >
      <div className="flex flex-wrap gap-[var(--space-2)]">
        {pictures.map(picture => (
          <div key={JSON.stringify([picture.messageId, picture.callId])} className={createdImageFootprint(small ? { thumbnail: true } : { shape: createdImageShape(params) })}>
            <CreatedPictureControl picture={picture} small={small} />
          </div>
        ))}
      </div>
      {small ? <CreatedImageRow pictures={pictures} /> : (
        <div className="flex flex-wrap items-center gap-x-[var(--space-2)]">
          <span className="min-w-0 break-words text-[length:var(--type-caption-size)] text-[var(--color-muted)]">{first.media.filename}</span>
          <CreatedImageActions media={first.media} />
        </div>
      )}
    </div>
  )
}

export function CreatedImageRow({ pictures }: { pictures: readonly CreatedImagePictureEntry[] }) {
  const folder = firstLibraryFolder(pictures)
  return (
    <div className="flex flex-wrap items-center gap-x-[var(--space-2)]">
      <span className="text-[length:var(--type-caption-size)] text-[var(--color-muted)]">{pictures.length} pictures</span>
      {folder && (
        <Button type="button" variant="link" size="sm" data-testid="create-image-row-open-library"
          onClick={() => openLibraryAt({ workspaceId: folder.workspace_id, path: folder.path })}>
          Open in Library
        </Button>
      )}
    </div>
  )
}