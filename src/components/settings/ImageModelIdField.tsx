// ImageModelIdField — types an image model id for a provider whose live list
// could not be loaded (spec create-and-change-images, FR-08, S-30). The id is
// not checked against anything; the card then says "Not checked".

import { useId, useState } from 'react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { imageModelListFailed } from './imageModelCopy'

/** The longest model id the server accepts. */
const MODEL_ID_MAX_LENGTH = 256

export interface ImageModelIdFieldProps { // not-wire-format: React props
  /** The provider's name as the lists show it, for the heading. */
  providerName: string
  /** The name used in a sentence. */
  shortName: string
  onUse: (modelId: string) => void
}

export function ImageModelIdField({ providerName, shortName, onUse }: ImageModelIdFieldProps) {
  const [value, setValue] = useState('')
  const id = useId()
  const modelId = value.trim()

  return (
    <form
      role="group"
      aria-labelledby={`${id}-provider`}
      className="space-y-[var(--space-2)]"
      data-testid="image-model-id-form"
      onSubmit={(event) => {
        event.preventDefault()
        if (modelId) onUse(modelId)
      }}
    >
      <div className="space-y-[var(--space-0-5)]">
        <p id={`${id}-provider`} className="text-[length:var(--type-caption-size)] font-semibold uppercase tracking-wider text-[var(--color-muted)]">
          {providerName}
        </p>
        <p id={`${id}-reason`} className="text-[length:var(--type-utility-xs-size)] text-[var(--color-warning)]" data-testid="image-model-list-failed">
          {imageModelListFailed(shortName)}
        </p>
      </div>
      <Label htmlFor={id}>Model id</Label>
      <div className="flex flex-wrap items-center gap-[var(--space-2)]">
        <Input
          id={id}
          value={value}
          onChange={(event) => setValue(event.target.value)}
          maxLength={MODEL_ID_MAX_LENGTH}
          aria-describedby={`${id}-reason`}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          className="min-w-[12rem] flex-1 font-mono text-[length:var(--type-body-compact-size)]"
          data-testid="image-model-id-input"
        />
        <Button type="submit" variant="outline" disabled={!modelId} data-testid="image-model-id-use">
          Use this model
        </Button>
      </div>
    </form>
  )
}
