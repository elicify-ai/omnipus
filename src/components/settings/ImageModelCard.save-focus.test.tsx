import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'
import type { ErrorResponse, ImageModel, ImageModelList } from '@/lib/api/generated/openapi-types'
import { Button } from '@/components/ui/button'
import { ImageModelCard } from './ImageModelCard'
import { SectionSaveScope, useSectionSavePart } from './SectionSaveScope'
import type { FormSavePart } from './useFormSaveBar'
import { useImageModelSetting } from './useImageModelSetting'

const IMAGE_PATH = '/api/v1/providers/image-model'
const SAVED: ImageModel = { provider: 'openrouter', model: 'image-fixture', state: 'ready' }

function ImageSetting() {
  const image = useImageModelSetting()
  return <ImageModelCard {...image.card} providers={[]} />
}

// Register a second section writer that loses its reply. The actual Save bar
// classifies the outcome, keeps its controls and offers a status check.
function OtherProviderEdit({ write }: { write: FormSavePart['write'] }) {
  useSectionSavePart({ id: 'other-provider-edit', count: 1, invalidCount: 0, write, discard() {} })
  return null
}

function holdRemoval() {
  let finish: (reply: Response) => void = () => { throw new Error('Missing removal response gate.') }
  const pending = new Promise<Response>(resolve => { finish = resolve })
  const writes: string[] = []
  let chosen = true
  vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = new URL(input instanceof Request ? input.url : String(input), window.location.origin).pathname
    const method = init?.method ?? 'GET'
    if (method === 'GET' && path === IMAGE_PATH) {
      return chosen ? Response.json(SAVED) : Response.json({ error: 'no image model' } satisfies ErrorResponse, { status: 404 })
    }
    if (method === 'GET' && path === `${IMAGE_PATH}s`) return Response.json({ groups: [] } satisfies ImageModelList)
    if (method === 'DELETE' && path === IMAGE_PATH) {
      writes.push(`${method} ${path}`)
      return pending
    }
    throw new Error(`Unexpected settings request: ${method} ${path}`)
  })
  return {
    writes,
    finish() {
      chosen = false
      finish(new Response(null, { status: 204 }))
    },
  }
}

afterEach(() => {
  cleanup()
  document.cookie = 'csrf=; Path=/; Max-Age=0'
  vi.unstubAllGlobals()
})

it.each([
  { name: 'keeps focus in the Save bar while another result is unknown', outcome: 'mixed' },
  { name: 'returns focus to Choose when the successful removal takes away Save', outcome: 'standalone' },
  { name: 'does not take focus from a control reached during the save', outcome: 'moved' },
])('image model removal $name', async ({ outcome }) => {
  document.cookie = 'csrf=image-save-focus-test; Path=/'
  const gateway = holdRemoval()
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const otherWrite = vi.fn<FormSavePart['write']>(async () => { throw new TypeError('The provider write reply was lost.') })
  const user = userEvent.setup()
  render(<QueryClientProvider client={client}>
    <SectionSaveScope>
      <ImageSetting />
      {outcome === 'mixed' && <OtherProviderEdit write={otherWrite} />}
    </SectionSaveScope>
    <Button type="button">Another settings control</Button>
  </QueryClientProvider>)

  await user.click(await screen.findByRole('button', { name: 'Remove image model' }))
  const choose = screen.getByRole('button', { name: 'Choose image model' })
  expect(choose).toHaveFocus()
  expect(gateway.writes).toEqual([])
  const bar = within(screen.getByTestId('settings-save-bar'))
  const save = await bar.findByRole('button', { name: 'Save changes' })
  save.focus()
  await user.keyboard('{Enter}')
  await waitFor(() => expect(gateway.writes).toEqual([`DELETE ${IMAGE_PATH}`]))
  expect(bar.getByRole('button', { name: 'Save changes' })).toBe(save)
  expect(save).toHaveAttribute('aria-disabled', 'true')
  expect(save).toHaveFocus()

  const otherControl = screen.getByRole('button', { name: 'Another settings control' })
  if (outcome === 'moved') {
    await user.click(otherControl)
    expect(otherControl).toHaveFocus()
  }
  await act(async () => { gateway.finish() })
  if (outcome === 'mixed') {
    expect(await bar.findByRole('button', { name: 'Retry' })).toBeEnabled()
    expect(otherWrite.mock.calls).toEqual([[{ reauthToken: undefined }]])
    expect(bar.getByRole('button', { name: 'Save changes' })).toBe(save)
    expect(save).toHaveFocus()
  } else {
    await waitFor(() => expect(save).not.toBeInTheDocument())
    expect(bar.queryByRole('button', { name: 'Retry' })).not.toBeInTheDocument()
    await waitFor(() => expect(outcome === 'moved' ? otherControl : choose).toHaveFocus())
    expect(otherWrite).not.toHaveBeenCalled()
  }
  expect(choose).toBeEnabled()
  expect(gateway.writes).toEqual([`DELETE ${IMAGE_PATH}`])
})
