// The generated context_window_unknown refusal sentence names the Settings
// location for the context-length box; the Settings page path and the box
// labels must stay coupled.
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, screen, within } from '@testing-library/react'
import { appG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'
import { browserEdgesU2 } from '../../../tests/helpers/settings-u2-navigation'
import { llmErrorUserMessages } from '@/lib/api/generated/llm-error-messages'

const clients: Array<Awaited<ReturnType<typeof appG1>>['client']> = []

function escapeRegExp(value: string): string {
  return value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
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

it('the context_window_unknown path matches the Settings page labels and the override box placeholder', async () => {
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
    await screen.findByRole('heading', { name: new RegExp(`^${escapeRegExp(pageTitle)}$`, 'i'), level: 2 }),
    `the Settings page must be titled "${pageTitle}" as the refusal path says`,
  ).toBeInTheDocument()
  expect(
    await screen.findByRole('heading', { name: new RegExp(`^${escapeRegExp(sectionName)}$`, 'i'), level: 2 }),
    `the section "${sectionName}" named by the refusal path must exist on the Settings page`,
  ).toBeInTheDocument()

  const groupToggle = await screen.findByRole('button', {
    name: new RegExp(`^${escapeRegExp(groupName)}$`, 'i'),
  })
  fireEvent.click(groupToggle)
  expect(groupToggle, `the group "${groupName}" must open so its box is reachable`).toHaveAttribute('aria-expanded', 'true')
  fireEvent.click(await screen.findByRole('button', { name: /^Add override$/i }))
  const groupSection = groupToggle.closest('section')
  expect(groupSection, `the group "${groupName}" must render as a section`).not.toBeNull()

  const boxes = await within(groupSection as HTMLElement).findAllByRole('textbox')
  const visibleBoxLabel = 'Context length (tokens)'
  const contextBox = boxes.find((box) => box.getAttribute('placeholder') === visibleBoxLabel)
  expect(contextBox, `the empty override box must show "${visibleBoxLabel}" as its placeholder`).toBeDefined()
  expect(contextBox!).toHaveValue('')

  const visibleBoxName = visibleBoxLabel.replace(/\s*\([^)]*\)\s*$/, '').trim()
  expect(
    boxName.toLowerCase(),
    `the refusal path's box name "${boxName}" must match the visible box label "${visibleBoxName}"`,
  ).toBe(visibleBoxName.toLowerCase())
  expect(contextBox!).toHaveAccessibleName(new RegExp(escapeRegExp(boxName), 'i'))
})
