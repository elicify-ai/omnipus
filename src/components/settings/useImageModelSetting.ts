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
  // Counts the saved removals: the card then takes the focus back.
  const [removals, setRemovals] = useState(0)
  const changed = draft !== undefined && !sameChoice(draft, saved)
  // The server works out the state of a new choice when it is saved. Until
  // then it counts as usable, because only usable providers are offered.
  const shown: ImageModel | null = changed ? (draft ? { ...draft, state: 'ready' } : null) : saved

  /** A provider was connected, changed, signed out or removed. */
  const refresh = useCallback(() => {
    void queryClient.invalidateQueries({ queryKey: MODEL_KEY })
    void queryClient.invalidateQueries({ queryKey: LIST_KEY })
  }, [queryClient])

  // What the last Save sent and what was saved before it; null once it is
  // known what the server holds.
  const sent = useRef<{ choice: Choice; before: Choice } | null>(null)

  const choose = (choice: Choice) => {
    // The saved choice again is no change, so nothing is kept: a kept draft
    // would come back as an unsaved change when the saved one changes. While
    // a Save is open it is kept, because the saved one may be about to change.
    if (!sent.current && sameChoice(choice, saved)) {
      setDraft(undefined)
      // Nothing is sent then; read the state of the saved model afresh.
      void queryClient.invalidateQueries({ queryKey: MODEL_KEY })
      return
    }
    setDraft(choice)
  }

  /** The Save is over and the server holds `value`: a different draft stays. */
  const settle = (value: Choice) => {
    sent.current = null
    setDraft((d) => (d !== undefined && !sameChoice(d, value) ? d : undefined))
  }

  /** Stores what the server holds; a read still running could be older. */
  const store = (value: ImageModel | null) => {
    void queryClient.cancelQueries({ queryKey: MODEL_KEY })
    queryClient.setQueryData<ImageModel | null>(MODEL_KEY, value)
  }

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
      // Stays empty when the check did not need to read the model itself.
      const read: { model?: ImageModel | null } = {}
      const result = await checkFormPart(
        [{ key: 'agents.defaults.image_creation_model', label: IMAGE_MODEL_TITLE, draft: choiceText(choice), before: choiceText(before), recorded: false }],
        async () => {
          read.model = await readImageModel()
          return choiceText(read.model)
        },
      )
      if (result.kind === 'changed-elsewhere' && read.model !== undefined) {
        store(read.model)
        settle(read.model)
      }
      return result
    },
    onOutcome: (outcome) => {
      if (!sent.current || outcome.kind === 'unknown') return
      const { choice, before } = sent.current
      if (outcome.kind === 'not-saved') {
        settle(before)
        return
      }
      // The answer to PUT carries the state: a provider that was signed out
      // meanwhile shows as signed out at once. Without such an answer the card
      // shows what was sent.
      const answer = outcome.kind === 'saved' ? (outcome.body as ImageModel | undefined) : undefined
      store(choice && (answer ?? { ...choice, state: 'ready' }))
      settle(choice)
      if (!choice) setRemovals((n) => n + 1)
      // Saved but not in use: a read could still answer with the old model.
      if (outcome.kind === 'saved') void queryClient.invalidateQueries({ queryKey: MODEL_KEY })
      void queryClient.invalidateQueries({ queryKey: ['config'] })
      // The removal dialog reads from the provider rows what uses a provider.
      void queryClient.invalidateQueries({ queryKey: ['providers'] })
    },
    discard: () => {
      sent.current = null
      setDraft(undefined)
    },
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
      onChoose: (choice: ImageModelUpdateRequest) => choose(choice),
      onRemove: () => choose(null),
      removals,
    },
    refresh,
    outcome,
    ownBar,
  } as const
}
