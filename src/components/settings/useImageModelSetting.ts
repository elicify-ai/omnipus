// useImageModelSetting — reads the image model and the list of models, and
// holds the card's choice as a draft on the Providers Save bar (spec
// create-and-change-images, US-5). Save sends PUT or DELETE
// /providers/image-model; neither asks for the password.

import { useCallback, useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { deleteImageModel, getImageModel, isApiError, listImageModels, putImageModel } from '@/lib/api'
import type { ImageModel, ImageModelUpdateRequest } from '@/lib/api/generated/openapi-types'
import { IMAGE_MODEL_TITLE } from './imageModelCopy'
import { checkFormPart, toWriteResponse, type PartCheck } from './saveOutcome'
import type { FormSavePart } from './useFormSaveBar'
import { useSectionSavePart } from './SectionSaveScope'

const MODEL_KEY = ['image-model'] as const
const LIST_KEY = ['image-models'] as const

/** null = none chosen: the server answers 404 then, which is not a failure. */
async function readImageModel(): Promise<ImageModel | null> {
  try {
    return await getImageModel()
  } catch (err) {
    if (isApiError(err) && err.status === 404) return null
    throw err
  }
}

type Choice = ImageModelUpdateRequest | null

const sameChoice = (a: Choice, b: Choice) => a?.provider === b?.provider && a?.model === b?.model
const choiceText = (c: Choice) => (c ? `${c.provider}/${c.model}` : null)

export function useImageModelSetting() {
  const queryClient = useQueryClient()
  const modelQuery = useQuery({ queryKey: MODEL_KEY, queryFn: readImageModel })
  const listQuery = useQuery({ queryKey: LIST_KEY, queryFn: listImageModels })
  const saved = modelQuery.data ?? null

  // undefined = nothing changed; null = "Remove" was selected.
  const [draft, setDraft] = useState<Choice | undefined>(undefined)
  const changed = draft !== undefined && !sameChoice(draft, saved)
  // The server works out the state of a new choice when it is saved. Until
  // then it counts as usable, because only usable providers are offered.
  const shown: ImageModel | null = changed ? (draft ? { ...draft, state: 'ready' } : null) : saved

  /** A provider was connected, changed, signed out or removed. */
  const refresh = useCallback(() => {
    void queryClient.invalidateQueries({ queryKey: MODEL_KEY })
    void queryClient.invalidateQueries({ queryKey: LIST_KEY })
  }, [queryClient])

  // What the last Save sent and what was saved before it.
  const sent = useRef<{ choice: Choice; before: Choice } | null>(null)

  const part: FormSavePart = {
    id: 'image-model',
    count: changed ? 1 : 0,
    invalidCount: 0,
    write: () => {
      const choice = draft ?? null
      sent.current = { choice, before: saved }
      return toWriteResponse(() => (choice ? putImageModel(choice) : deleteImageModel()))
    },
    // Like the default model, this writer does not record a failed apply, so
    // reading the old value back proves nothing (`recorded: false`).
    check: async (): Promise<PartCheck> => {
      if (!sent.current) return { kind: 'unknown' }
      const { choice, before } = sent.current
      let fresh: ImageModel | null = null
      const result = await checkFormPart(
        [{ key: 'agents.defaults.image_creation_model', label: IMAGE_MODEL_TITLE, draft: choiceText(choice), before: choiceText(before), recorded: false }],
        async () => {
          fresh = await readImageModel()
          return choiceText(fresh)
        },
      )
      if (result.kind === 'changed-elsewhere') queryClient.setQueryData(MODEL_KEY, fresh)
      return result
    },
    onOutcome: (outcome) => {
      if (outcome.kind !== 'saved' && outcome.kind !== 'saved-not-in-use') return
      const choice = sent.current?.choice ?? null
      // The answer to PUT carries the state: a provider that was signed out
      // meanwhile shows as signed out at once. Without such an answer the card
      // shows what was sent.
      const answer = outcome.kind === 'saved' ? (outcome.body as ImageModel | undefined) : undefined
      queryClient.setQueryData<ImageModel | null>(MODEL_KEY, choice && (answer ?? { ...choice, state: 'ready' }))
      // A choice made while the Save was running stays a draft.
      setDraft((d) => (d !== undefined && !sameChoice(d, choice) ? d : undefined))
      // Saved but not in use: a read could still answer with the old model.
      if (outcome.kind === 'saved') void queryClient.invalidateQueries({ queryKey: MODEL_KEY })
      void queryClient.invalidateQueries({ queryKey: ['config'] })
      // The removal dialog reads from the provider rows what uses a provider.
      void queryClient.invalidateQueries({ queryKey: ['providers'] })
    },
    discard: () => setDraft(undefined),
  }
  const { outcome, ownBar } = useSectionSavePart(part)

  return {
    card: {
      imageModel: shown,
      status: modelQuery.isLoading ? 'loading' : modelQuery.isLoadingError ? 'error' : 'ready',
      list: listQuery.data,
      listStatus: listQuery.isError ? 'error' : listQuery.data ? 'ready' : 'loading',
      retrying: modelQuery.isFetching || listQuery.isFetching,
      onRetry: refresh,
      onChoose: (choice: ImageModelUpdateRequest) => {
        setDraft(choice)
        // Choosing the saved pair again sends nothing; read its state afresh.
        if (sameChoice(choice, saved)) void queryClient.invalidateQueries({ queryKey: MODEL_KEY })
      },
      onRemove: () => setDraft(null),
    },
    refresh,
    outcome,
    ownBar,
  } as const
}
