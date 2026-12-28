// The generated context_window_unknown refusal sentence names the Settings
// location for the context-length box; the Settings page path and the box
// label must stay coupled.
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, screen, within } from '@testing-library/react'
import { appG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'
import { browserEdgesU2 } from '../../../tests/helpers/settings-u2-navigation'
import { llmErrorUserMessages } from '@/lib/api/generated/llm-error-messages'

const clients: Array<Awaited<ReturnType<typeof appG1>>['client']> = []
const visibleBoxLabel = 'Context length (tokens)'
const visibleBoxName = visibleBoxLabel.replace(/\s*\([^)]*\)\s*$/, '').trim()

function escapeRegExp(value: string): string {
  return value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
}

function exactName(value: string): RegExp {
  return new RegExp(`^${escapeRegExp(value)}$`, 'i')
}

beforeEach(() => {
  browserEdgesU2()
  transportG1()
})

afterEach(() => {
  cleanup()
  clients.splice(0).forEach((client) => client.clear())
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

it('the context_window_unknown path matches the Settings page and the context-length label stays with its box', async () => {
  const sentence = llmErrorUserMessages.context_window_unknown
  const pathMatch = sentence.match(/Set it under (.+)\.$/)
  expect(
    pathMatch,
    `the generated context_window_unknown sentence must end with its Settings path; got: ${sentence}`,
  ).not.toBeNull()
  const pathParts = pathMatch?.[1].split(' → ') ?? []
  expect(pathParts, 'the generated refusal path must name page, section, group and box').toHaveLength(4)
  const [pageTitle, sectionName, groupName, boxName] = pathParts

  const view = await appG1('/settings?tab=limits')
  clients.push(view.client)

  expect(
    await screen.findByRole('heading', { name: exactName(pageTitle), level: 2 }),
    `the Settings page must be titled "${pageTitle}" as the refusal path says`,
  ).toBeInTheDocument()
  expect(
    await screen.findByRole('heading', { name: exactName(sectionName), level: 2 }),
    `the section "${sectionName}" named by the refusal path must exist on the Settings page`,
  ).toBeInTheDocument()

  const groupToggle = await screen.findByRole('button', { name: exactName(groupName) })
  fireEvent.click(groupToggle)
  expect(groupToggle, `the group "${groupName}" must open so its box is reachable`).toHaveAttribute('aria-expanded', 'true')
  fireEvent.click(await screen.findByRole('button', { name: /^Add override$/i }))
  const groupSection = groupToggle.closest('section')
  expect(groupSection, `the group "${groupName}" must render as a section`).not.toBeNull()
  const row = within(groupSection as HTMLElement).getByTestId('context-override-row')

  const box = within(row).getByRole('textbox', {
    name: new RegExp(escapeRegExp(boxName), 'i'),
  }) as HTMLInputElement
  expect(box.id, 'the context-length box needs an id for its visible label').not.toBe('')
  expect(box, `the box named by the refusal path "${boxName}" starts empty`).toHaveValue('')

  expect(
    boxName.toLowerCase(),
    `the refusal path's box name "${boxName}" must match the visible label "${visibleBoxName}"`,
  ).toBe(visibleBoxName.toLowerCase())

  const labelBefore = within(row).getByText(visibleBoxLabel)
  expect(labelBefore.tagName, `the visible label "${visibleBoxLabel}" must be a label element`).toBe('LABEL')
  expect(labelBefore, `the label "${visibleBoxLabel}" must point to its box`).toHaveAttribute('for', box.id)
  expect(labelBefore).toBeVisible()

  fireEvent.change(box, { target: { value: '128000' } })
  expect(box).toHaveValue('128000')
  const labelAfter = within(row).getByText(visibleBoxLabel)
  expect(labelAfter, 'the visible label must stay after a number is typed').toBeVisible()
  expect(labelAfter, 'the visible label must keep pointing to its box after a number is typed').toHaveAttribute('for', box.id)
  expect(box).toHaveAccessibleName(new RegExp(escapeRegExp(boxName), 'i'))
})
