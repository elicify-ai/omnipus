// ImageModelCard — the one image model all agents use (spec
// create-and-change-images, US-5, "Settings card"). It sits right below the
// "Default model" card and is built like it. What it says about the model
// comes from the server's `state` and from the list of models, never guessed:
// an absent `can_change` is unknown, so the card then only says what is sure.

import { useEffect, useMemo, useRef, useState } from 'react'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { ModelSelector } from '@/components/ui/model-selector'
import { catalogEntryById, catalogLabel } from '@/lib/catalogDisplay'
import { providerDisplayName, slugAsCatalogModel, type ModelCatalogGroup } from '@/lib/providerModelGroups'
import type {
  ImageModel,
  ImageModelList,
  ImageModelUpdateRequest,
  Provider,
  ProvidersCatalog,
} from '@/lib/api/generated/openapi-types'
import { ImageModelIdField } from './ImageModelIdField'
import * as copy from './imageModelCopy'
import { settingsRow } from './settingsSections'

type ReadStatus = 'loading' | 'ready' | 'error'
type Group = ImageModelList['groups'][number]

export interface ImageModelCardProps { // not-wire-format: React props
  /** The pair to show, a draft included. `null` = none chosen. */
  imageModel: ImageModel | null
  status: ReadStatus
  list?: ImageModelList
  listStatus: ReadStatus
  /** For the names Settings shows elsewhere. */
  providers: readonly Provider[]
  catalog?: ProvidersCatalog | null
  onChoose: (choice: ImageModelUpdateRequest) => void
  onRemove: () => void
  /** How many removals were saved. */
  removals?: number
  /** Reads the image model and the list again. */
  onRetry: () => void
  retrying?: boolean
}

/** The line under the model; the first case that fits counts. */
function statusLine(
  imageModel: ImageModel,
  providerName: string,
  group: Group | undefined,
  listStatus: ReadStatus,
): { text: string; warning: boolean } | null {
  if (imageModel.state === 'unavailable') {
    return imageModel.reason === 'not_connected'
      ? { text: copy.imageModelSignedOut(providerName), warning: true }
      : { text: copy.IMAGE_MODEL_UNUSABLE, warning: true }
  }
  if (listStatus === 'loading') return null
  if (listStatus === 'error' || !group || group.list_failed) return { text: copy.IMAGE_MODEL_NOT_CHECKED, warning: false }
  const model = group.models.find((m) => m.id === imageModel.model)
  if (!model) return { text: copy.imageModelNotInList(providerName), warning: true }
  return { text: model.can_change ? copy.IMAGE_MODEL_CREATES_AND_CHANGES : copy.IMAGE_MODEL_CREATES, warning: false }
}

export function ImageModelCard({
  imageModel,
  status,
  list,
  listStatus,
  providers,
  catalog,
  onChoose,
  onRemove,
  removals = 0,
  onRetry,
  retrying = false,
}: ImageModelCardProps) {
  const [open, setOpen] = useState(false)
  const changeButton = useRef<HTMLButtonElement>(null)
  const card = useRef<HTMLDivElement>(null)

  // A choice brings up the Save bar, which on a phone covers the bottom of
  // the screen. The whole card, with the line on what is sent to the provider,
  // must be readable before the choice is saved.
  const [choices, setChoices] = useState(0)
  useEffect(() => {
    if (choices > 0) card.current?.scrollIntoView?.({ block: 'center' })
  }, [choices])

  // The Save bar loses its buttons once the removal is saved, and the focus
  // with them. That happens a moment after this effect, and not at all while
  // another change in the bar still needs attention. Someone who moved on
  // keeps their place.
  useEffect(() => {
    if (removals === 0) return
    const focused = document.activeElement
    const lost = () => !document.activeElement || document.activeElement === document.body
    if (lost()) changeButton.current?.focus()
    const bar = focused?.closest('[data-testid="settings-save-bar"]')
    if (!focused || !bar?.parentElement) return
    const moves = ['focusin', 'keydown', 'pointerdown']
    const stop = () => {
      watcher.disconnect()
      for (const event of moves) document.removeEventListener(event, stop)
    }
    const watcher = new MutationObserver(() => {
      if (focused.isConnected) return
      stop()
      if (lost()) changeButton.current?.focus()
    })
    watcher.observe(bar.parentElement, { childList: true, subtree: true })
    for (const event of moves) document.addEventListener(event, stop)
    return stop
  }, [removals])

  const groups = useMemo(() => list?.groups ?? [], [list])
  const nameOf = useMemo(() => {
    const names = new Map(groups.map((g) => [g.provider, g.name]))
    return (id: string) => {
      const entry = catalogEntryById(catalog?.providers ?? [], id)
      const row = providers.find((p) => p.id === id)
      if (row) return providerDisplayName(row, entry)
      return names.get(id) ?? (entry ? catalogLabel(entry) : id)
    }
  }, [groups, providers, catalog])

  const selectable = useMemo<ModelCatalogGroup[]>(
    () =>
      groups
        .filter((g) => g.models.length > 0)
        .map((g) => ({
          providerId: g.provider,
          providerName: nameOf(g.provider),
          models: g.models.map((m) => ({ ...slugAsCatalogModel(m.id), name: m.name })),
        })),
    [groups, nameOf],
  )
  const failed = groups.filter((g) => g.list_failed)
  const modelIn = (provider: string, id: string) =>
    groups.find((g) => g.provider === provider)?.models.find((m) => m.id === id)

  const choose = (choice: ImageModelUpdateRequest) => {
    onChoose(choice)
    setOpen(false)
    setChoices((n) => n + 1)
    // The control that was used is gone now, so the focus goes back here.
    changeButton.current?.focus()
  }

  const listedModel = imageModel ? modelIn(imageModel.provider, imageModel.model) : undefined
  const providerName = imageModel ? copy.imageModelProviderName(imageModel.provider, nameOf(imageModel.provider)) : ''
  const line = imageModel
    ? statusLine(imageModel, providerName, groups.find((g) => g.provider === imageModel.provider), listStatus)
    : null
  const buttonClass = 'h-7 shrink-0 px-[var(--space-2-5)] text-[length:var(--type-utility-xs-size)]'

  return (
    <Card
      ref={card}
      className="px-[var(--space-3)] py-[var(--space-2-5)]"
      data-testid="image-model-card"
      {...settingsRow(copy.IMAGE_MODEL_TITLE)}
    >
      <div className="flex items-start justify-between gap-[var(--space-2-5)]">
        <div className="min-w-0">
          <p className="text-[length:var(--type-utility-xs-size)] font-semibold uppercase tracking-wide text-[var(--color-muted)]">
            {copy.IMAGE_MODEL_TITLE}
          </p>

          {status === 'loading' ? (
            <div
              className="mt-[var(--space-1)] h-4 w-40 animate-pulse motion-reduce:animate-none rounded bg-[var(--color-surface-2)]"
              data-testid="image-model-loading"
            />
          ) : status === 'error' ? (
            <p className="mt-[var(--space-1)] text-[length:var(--type-body-compact-size)] text-[var(--color-text-error)]" data-testid="image-model-error">
              {copy.IMAGE_MODEL_READ_FAILED}
            </p>
          ) : imageModel ? (
            <p className="mt-[var(--space-1)] break-words text-[length:var(--type-body-compact-size)] text-[var(--color-secondary)]">
              <span data-testid="image-model-provider">{providerName}</span>
              {' · '}
              <span
                className={listedModel ? undefined : 'font-mono text-[length:var(--type-utility-xs-size)]'}
                title={imageModel.model}
                data-testid="image-model-model"
              >
                {listedModel?.name ?? imageModel.model}
              </span>
            </p>
          ) : (
            <p className="mt-[var(--space-1)] text-[length:var(--type-body-compact-size)] text-[var(--color-muted)]" data-testid="image-model-unset">
              {copy.IMAGE_MODEL_NOT_CHOSEN}
            </p>
          )}
        </div>

        {status === 'error' ? (
          <Button size="sm" variant="outline" className={buttonClass} onClick={onRetry} disabled={retrying} data-testid="image-model-retry">
            Retry
          </Button>
        ) : (
          <div className="flex shrink-0 flex-wrap justify-end gap-[var(--space-2)]">
            <Button
              ref={changeButton}
              size="sm"
              variant="outline"
              className={buttonClass}
              aria-label={imageModel ? 'Change image model' : 'Choose image model'}
              aria-expanded={open}
              onClick={() => setOpen(!open)}
              disabled={status === 'loading'}
              data-testid="image-model-change-btn"
            >
              {imageModel ? 'Change' : 'Choose'}
            </Button>
            {imageModel && (
              <Button
                size="sm"
                variant="outline"
                className={buttonClass}
                aria-label="Remove image model"
                onClick={() => {
                  onRemove()
                  setOpen(false)
                  changeButton.current?.focus()
                }}
                data-testid="image-model-remove-btn"
              >
                Remove
              </Button>
            )}
          </div>
        )}
      </div>

      {imageModel && status === 'ready' && (
        <>
          {line && (
            <p
              className={`mt-[var(--space-0-5)] text-[length:var(--type-utility-xs-size)] ${line.warning ? 'text-[var(--color-warning)]' : 'text-[var(--color-muted)]'}`}
              data-testid="image-model-status"
            >
              {line.text}
            </p>
          )}
          <p className="mt-[var(--space-0-5)] text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]" data-testid="image-model-data-note">
            {copy.IMAGE_MODEL_DATA_NOTE}
          </p>
        </>
      )}
      {!imageModel && status === 'ready' && (
        <p className="mt-[var(--space-0-5)] text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]" data-testid="image-model-data-note">
          {copy.IMAGE_MODEL_DATA_NOTE_UNSET}
        </p>
      )}

      {open && status === 'ready' && (
        <div className="mt-[var(--space-2-5)] space-y-[var(--space-3)]" data-testid="image-model-selector-wrap">
          {listStatus === 'error' ? (
            <div role="alert" className="flex items-center justify-between gap-[var(--space-2-5)]" data-testid="image-model-list-error">
              <p className="text-[length:var(--type-body-compact-size)] text-[var(--color-text-error)]">{copy.IMAGE_MODELS_READ_FAILED}</p>
              <Button size="sm" variant="outline" className={buttonClass} onClick={onRetry} disabled={retrying} data-testid="image-model-list-retry">
                Retry
              </Button>
            </div>
          ) : listStatus === 'ready' && selectable.length === 0 && failed.length === 0 ? (
            <p className="text-[length:var(--type-body-compact-size)] text-[var(--color-muted)]" data-testid="image-model-none-connected">
              {copy.IMAGE_MODELS_NONE_CONNECTED}
            </p>
          ) : (
            <>
              {(listStatus === 'loading' || selectable.length > 0) && (
                <ModelSelector
                  models={[]}
                  value={imageModel?.model ?? ''}
                  valueProvider={imageModel?.provider}
                  constrainToCatalog
                  catalogGroups={selectable}
                  catalogStatus={listStatus}
                  groupByProvider
                  showModelNames
                  modelNote={(model, provider) =>
                    modelIn(provider, model.id)?.can_change
                      ? copy.IMAGE_MODEL_NOTE_CREATE_AND_CHANGE
                      : copy.IMAGE_MODEL_NOTE_CREATE
                  }
                  label={copy.IMAGE_MODEL_TITLE}
                  triggerTestId="image-model-select"
                  itemTestIdPrefix="image-model-option-"
                  onChange={() => {
                    /* the pair is what matters: see onPairChange */
                  }}
                  onPairChange={choose}
                />
              )}
              {failed.map((g) => (
                <ImageModelIdField
                  key={g.provider}
                  providerName={nameOf(g.provider)}
                  shortName={copy.imageModelProviderName(g.provider, nameOf(g.provider))}
                  onUse={(model) => choose({ provider: g.provider, model })}
                />
              ))}
            </>
          )}
        </div>
      )}
    </Card>
  )
}
