// #2340 R3: one subsection title and one explanation, through the real shell
// AND its real section body. Transport/browser facilities only use G1 doubles.
// Font sizes, bounds and --sandbox line wrapping are browser-only assertions.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, screen, waitFor, within } from '@testing-library/react'
import { SettingsScreen } from './SettingsScreen'
import { SETTINGS_SECTIONS, type SettingsSectionId } from '../settings/settingsSections'
import { BrowserSessionList, GatewayStatus, ImageModelList } from '@/lib/api/generated/schemas'
import { browserSessionsG1, renderG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'

// The fixed inventory comes from the approved Settings pages in the source
// report, not from whatever the current implementation happens to enumerate.
const sections = [
  ['providers', 'Providers'], ['memory', 'Memory & recaps'],
  ['system-agents', 'System agents'], ['third-party-agents', 'Third-party agents'],
  ['limits', 'Limits'], ['protection', 'Protection'], ['sandbox', 'Sandbox & network'],
  ['keys', 'Keys & secrets'], ['programs', 'Programs'], ['signin', 'Sign-in'],
  ['gateway', 'Gateway'], ['data', 'Data & retention'], ['about', 'About'],
] as const satisfies ReadonlyArray<readonly [SettingsSectionId, string]>
const clients: Array<ReturnType<typeof renderG1>['client']> = []
let originalUser: string | null
let originalCsrf: string | undefined

beforeEach(() => {
  originalUser = localStorage.getItem('omnipus_auth_username')
  originalCsrf = document.cookie.split('; ').find((cookie) => cookie.startsWith('csrf='))
})
afterEach(() => {
  cleanup()
  clients.splice(0).forEach((client) => client.clear())
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
  if (originalUser === null) localStorage.removeItem('omnipus_auth_username')
  else localStorage.setItem('omnipus_auth_username', originalUser)
  document.cookie = originalCsrf ? `${originalCsrf}; Path=/` : 'csrf=; Max-Age=0; Path=/'
})

async function open(section: SettingsSectionId) {
  const transport = transportG1()
  Object.assign(transport.defaults, {
    '/providers/image-models': ImageModelList.parse({ groups: [] }),
    '/programs': { entries: [], web_chat_allowed: false, revision: '2'.repeat(64) },
    // Complete response fields come from GatewayStatus.yaml, not the G1 stub.
    '/status': GatewayStatus.parse({ online: true, agent_count: 0, channel_count: 1, daily_cost: 0, version: '1.2.3' }),
    '/auth/browser-sessions': BrowserSessionList.parse({
      ...browserSessionsG1,
      // BrowserSession.yaml: exactly 16 base64url characters; synthetic ids only.
      sessions: browserSessionsG1.sessions.map((session, index) => ({
        ...session, id: `2340signin${String(index).padStart(6, '0')}`,
      })),
    }),
  })
  const view = renderG1(<SettingsScreen section={section} requestedTab={section} />)
  clients.push(view.client)
  const content = await waitFor(() => {
    const node = document.getElementById('settings-content')
    expect(node, 'the real Settings subsection body is mounted').not.toBeNull()
    return node as HTMLElement
  })
  await waitFor(() => expect(view.client.isFetching(), 'do not inspect an unloaded subsection').toBe(0))
  expect(view.client.getQueryCache().getAll().filter((query) => query.state.status === 'error')
    .map((query) => [query.queryKey, String(query.state.error)]), 'read-error placeholders cannot establish R3').toEqual([])
  if (section === 'signin') await within(content).findByRole('list', { name: 'Signed-in browsers' })
  return { ...view, content, transport }
}

function headingName(label: string) {
  // The repeated Memory & Recap topic in the source pictures is the SAME
  // subsection topic, despite the old singular wording/capitalization.
  return label === 'Memory & recaps' ? /^Memory & Recaps?$/i
    : new RegExp(`^${label.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}$`, 'i')
}
const text = (node: Element) => (node.textContent ?? '').replace(/\s+/g, ' ').trim()

describe('#2340 R3 — every Settings subsection introduction once', () => {
  it.each(sections)('%s has exactly one subsection-topic heading', async (section, label) => {
    const { content } = await open(section)
    expect(within(content).getAllByRole('heading', { name: headingName(label) }),
      `R3: ${label} is one subsection topic, not a repeated shell/body title`).toHaveLength(1)
    expect(within(content).getByRole('heading', { name: label, level: 2 })).toBeVisible()
  })

  it.each(sections.filter(([id]) => id !== 'about'))('%s prints its introductory explanation once', async (section) => {
    const { content } = await open(section)
    // Metadata supplies the locator's text, NOT the expected count: the
    // independent R3 oracle is always exactly one, even if the copy changes.
    const explanation = SETTINGS_SECTIONS.find((entry) => entry.id === section)!.description
    expect(explanation.length, 'instrument: a nonempty intro must actually be searched').toBeGreaterThan(0)
    const paragraphs = Array.from(content.querySelectorAll('p'))
    expect(paragraphs.filter((paragraph) => text(paragraph) === explanation),
      `R3: ${section} repeats its introductory explanation`).toHaveLength(1)
  })

  it('third-party agents prints the person-only restriction once, not again in a second introduction', async () => {
    const { content } = await open('third-party-agents')
    const restriction = 'Only a person can set these here; agents cannot change them.'
    expect(Array.from(content.querySelectorAll('p')).filter((paragraph) => text(paragraph).includes(restriction)),
      'R3: the same person-only explanation is not printed in both shell and body').toHaveLength(1)
  })

  it('Protection shows the prompt injection defense heading exactly once, regardless of case', async () => {
    const { content } = await open('protection')
    expect(within(content).getAllByRole('heading', { name: /^Prompt injection defense$/i }),
      'one prompt injection defense title in the real shell and body').toHaveLength(1)
  })

  it('Data and retention prints its storage explanation exactly once', async () => {
    const { content } = await open('data')
    const paragraphs = Array.from(content.querySelectorAll('p')).map(text)
    expect(paragraphs.filter((paragraph) => paragraph === 'What Omnipus stores on this server, and how long it keeps chats and memory.'),
      'one storage explanation in the section introduction').toHaveLength(1)
    expect(paragraphs.filter((paragraph) => paragraph === 'What Omnipus stores on this computer.'),
      'the old storage introduction is not repeated inside Storage').toHaveLength(0)
  })

  it('Providers shows one Voice input heading and label without a second Integrations title', async () => {
    const { content } = await open('providers')
    expect(within(content).getAllByRole('heading', { name: /^Voice input$/i })).toHaveLength(1)
    expect(within(content).getAllByText(/^Voice input$/i), 'the heading is the only Voice input label').toHaveLength(1)
    expect(within(content).queryAllByRole('heading', { name: /^Integrations$/i })).toEqual([])
    expect(within(content).getAllByRole('heading', { name: /^Model providers$/i })).toHaveLength(1)
  })

  it('Protection keeps the God Mode section title without the removed God-mode caption', async () => {
    const { content } = await open('protection')
    expect(within(content).getAllByRole('heading', { name: /^God Mode$/i })).toHaveLength(1)
    expect(within(content).queryAllByText(/^God-mode$/i), 'no second hyphenated God-mode caption').toEqual([])
  })

  it('CONTROL R3: preserves the Settings page title, section navigation and the one Limits introduction', async () => {
    const { content, transport } = await open('limits')
    expect(screen.getAllByRole('heading', { name: 'Settings' })).toHaveLength(1)
    const nav = screen.getByRole('navigation', { name: 'Settings sections' })
    expect(within(nav).getAllByRole('link').map((link) => link.textContent?.trim())).toEqual(sections.map(([, label]) => label))
    expect(within(content).getAllByRole('heading', { name: 'Limits' })).toHaveLength(1)
    expect(within(content).getByRole('button', { name: /^Agents and goals$/i })).toHaveAttribute('aria-expanded', 'false')
    expect(transport.writes(), 'reading section introductions must never save anything').toEqual([])
  })
})
