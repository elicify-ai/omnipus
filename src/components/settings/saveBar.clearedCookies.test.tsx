// The gateway clears cookies that a preview set and refuses that one request
// (403, planted_cookie_cleared). For a write of the Settings Save bar the
// refusal shows at the setting and Save changes sends the value again. There
// is no pop-up with its own Retry: that Retry could store an older value after
// a newer one, and the Save bar would not learn of it.
// Real screen and request code; HTTP edge only.
import { beforeEach, expect, it, vi } from 'vitest'
import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import {
  configureIntegrationProvider, putContextSettings, putDefaultModel, updateConfig, updateMemorySettings,
  updatePerformanceSettings, updatePromptGuardLevel, updateRateLimits, updateRetentionSettings,
  updateSandboxConfig, updateThirdPartyAgentSettings,
} from '@/lib/api'
import { request } from '@/lib/api/http'
import { useUiStore } from '@/store/ui'
import type { SettingsSectionId } from './settingsSections'
import { contextG1, jsonG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'
import { installR52, passwordR52 } from '../../../tests/helpers/settings-r52'

const open = installR52()
const REFUSAL = 'Omnipus cleared cookies set by a preview — please retry'
const cleared = () => jsonG1({ error: REFUSAL, code: 'planted_cookie_cleared' }, 403)

// The pop-up is held back for 5 seconds after the last one. Every test and
// every call below starts a minute later, so none is silent for that reason.
let ahead = 0
const aMinuteLater = () => { ahead += 60_000 }
beforeEach(() => {
  const now = Date.now.bind(Date)
  vi.spyOn(Date, 'now').mockImplementation(() => now() + ahead)
  aMinuteLater()
})

/** Every message raised from now on, also one that has gone again. */
function popups() {
  const seen = new Map<string, string>()
  const note = (toasts: { id: string; message: unknown }[]) => toasts.forEach((toast) => seen.set(toast.id, String(toast.message)))
  useUiStore.setState({ toasts: [] })
  const stop = useUiStore.subscribe((state) => note(state.toasts))
  return { messages: () => [...seen.values()], stop }
}
function asksBeforeLeaving() {
  const event = new Event('beforeunload', { cancelable: true })
  window.dispatchEvent(event)
  return event.defaultPrevented
}

it.each([
  {
    name: 'Protection, Model calls per hour', section: 'protection', path: '/security/rate-limits',
    field: { role: 'spinbutton', name: 'Model calls per hour' }, group: undefined, typed: '701',
    sent: { max_agent_llm_calls_per_hour: 701 },
    stored: { enabled: true, max_agent_llm_calls_per_hour: 701, max_agent_tool_calls_per_minute: 9 },
    answer: { saved: true, enabled: true, max_agent_llm_calls_per_hour: 701, max_agent_tool_calls_per_minute: 9 },
  },
  {
    name: 'Limits, MCP tool result cap', section: 'limits', path: '/settings/context',
    field: { role: 'textbox', name: 'MCP tool result cap' }, group: 'Context and tool results', typed: '22000',
    sent: { mcp_result_cap: 22000 },
    stored: { ...contextG1, mcp_result_cap: 22000 },
    answer: { ...contextG1, mcp_result_cap: 22000 },
  },
] as const)('$name: the refusal shows at the setting without a pop-up, and Save changes sends the value again', async ({ section, path, field, group, typed, sent, stored, answer }) => {
  const t = transportG1()
  t.on('PUT', path, cleared)
  const popup = popups()
  open(section)
  if (group) await userEvent.click(await screen.findByRole('button', { name: group }))
  fireEvent.change(await screen.findByRole(field.role, { name: field.name }), { target: { value: typed } })
  await userEvent.click(screen.getByRole('button', { name: 'Save changes' }))

  const bar = screen.getByTestId('settings-save-bar')
  await waitFor(() => expect(bar).toHaveTextContent('1 change could not be saved'))
  expect(screen.getByText(REFUSAL)).toBeVisible()
  expect(t.writes(path).map((call) => call.body)).toEqual([sent])
  expect.soft(popup.messages(), 'no pop-up with a Retry of its own').toEqual([])

  t.defaults[path] = stored
  t.on('PUT', path, () => jsonG1(answer))
  await userEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() => expect(screen.getByTestId('settings-save-bar')).toHaveTextContent(/Saved at \d{2}:\d{2}/))
  expect(t.writes(path).map((call) => call.body)).toEqual([sent, sent])
  expect(screen.queryByText(REFUSAL)).toBeNull()
  expect(screen.getByRole(field.role, { name: field.name })).toHaveDisplayValue(typed)
  expect(asksBeforeLeaving()).toBe(false)
  popup.stop()
})

it('Active transcriber: the Save bar raises no pop-up', async () => {
  const t = transportG1()
  t.on('PUT', '/integrations/providers/groq', cleared)
  const popup = popups()
  open('providers')
  await userEvent.selectOptions(await screen.findByRole('combobox', { name: 'Active transcriber' }), 'groq')
  await userEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await passwordR52()
  await waitFor(() => expect(screen.getByTestId('settings-save-bar')).toHaveTextContent('1 change could not be saved'))
  expect(t.writes('/integrations/providers/groq')).toHaveLength(1)
  expect(popup.messages()).toEqual([])
  popup.stop()
})

/** Every call the Save bar writes with, except the one that other buttons use too (Active transcriber, above). */
const SAVE_BAR_CALLS: Record<string, () => Promise<unknown>> = {
  updateSandboxConfig: () => updateSandboxConfig({ mode: 'off' }, 'consent'),
  updatePromptGuardLevel: () => updatePromptGuardLevel('high'),
  updateRateLimits: () => updateRateLimits({ max_agent_llm_calls_per_hour: 701 }),
  updateConfig: () => updateConfig({ tools: { exec: { enable_proxy: true } } }),
  updatePerformanceSettings: () => updatePerformanceSettings({ goal_max_rounds: 26 }, 'consent'),
  updateRetentionSettings: () => updateRetentionSettings({ session_days: 30 }),
  updateMemorySettings: () => updateMemorySettings({ auto_recap_enabled: false }),
  putContextSettings: () => putContextSettings({ mcp_result_cap: 22000 }),
  updateThirdPartyAgentSettings: () => updateThirdPartyAgentSettings({ clis: {} }),
  putDefaultModel: () => putDefaultModel({ provider: 'openrouter', model: 'g1-model-b' }),
}

type Drive = () => Promise<unknown>
const type = (role: string, name: string, value: string): Drive => async () =>
  fireEvent.change(await screen.findByRole(role, { name }), { target: { value } })
const click = (role: string, name: string): Drive => async () => userEvent.click(await screen.findByRole(role, { name }))
const inGroup = (group: string, then: Drive): Drive => async () => { await click('button', group)(); await then() }

/** The same writes, each from its own real setting. Active transcriber is above. */
const SAVED_ON_SCREEN: { call: string; section: SettingsSectionId; path: string; change: Drive; password?: true }[] = [
  { call: 'updateSandboxConfig', section: 'sandbox', path: '/security/sandbox-config', change: click('radio', 'Sandbox mode: Permissive'), password: true },
  { call: 'updatePromptGuardLevel', section: 'protection', path: '/security/prompt-guard', change: async () => fireEvent.click(await screen.findByRole('radio', { name: /^High/ })) },
  { call: 'updateRateLimits', section: 'protection', path: '/security/rate-limits', change: type('spinbutton', 'Model calls per hour', '701') },
  { call: 'updateConfig', section: 'gateway', path: '/config', change: type('combobox', 'Log level', 'debug') },
  { call: 'updatePerformanceSettings', section: 'limits', path: '/performance', change: inGroup('Agents and goals', type('spinbutton', 'Tries per goal', '26')), password: true },
  { call: 'updateRetentionSettings', section: 'data', path: '/settings/retention', change: type('spinbutton', 'Keep chat history for', '30') },
  { call: 'updateMemorySettings', section: 'memory', path: '/settings/memory', change: click('switch', 'Auto recap') },
  { call: 'putContextSettings', section: 'limits', path: '/settings/context', change: inGroup('Context and tool results', type('textbox', 'MCP tool result cap', '22000')) },
  { call: 'updateThirdPartyAgentSettings', section: 'third-party-agents', path: '/settings/third-party-agents', change: type('textbox', 'Codex parameters', '--profile Home') },
  {
    call: 'putDefaultModel', section: 'providers', path: '/providers/default-model',
    change: async () => {
      const card = (await screen.findByText('Default model', { selector: 'p' })).closest<HTMLElement>('[data-settings-row]')!
      await userEvent.click(within(card).getByRole('button', { name: 'Change' }))
      await userEvent.click(screen.getByRole('combobox', { name: /^Default model, currently / }))
      await userEvent.click(await screen.findByRole('option', { name: /g1-model-b/ }))
    },
  },
]

it('every write in the list has its setting on the screen', () => {
  expect(SAVED_ON_SCREEN.map(({ call }) => call).sort()).toEqual(Object.keys(SAVE_BAR_CALLS).sort())
})

it.each(SAVED_ON_SCREEN)('$call from its real setting: Save changes raises no pop-up', async ({ section, path, change, password }) => {
  const t = transportG1()
  t.on('PUT', path, cleared)
  const popup = popups()
  open(section)
  await change()
  await userEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  if (password) await passwordR52()
  await waitFor(() => expect(screen.getByTestId('settings-save-bar')).toHaveTextContent('1 change could not be saved'))
  expect(t.writes().filter((call) => call.method === 'PUT').map((call) => call.path)).toEqual([path])
  expect(popup.messages()).not.toContain(REFUSAL)
  popup.stop()
})

it('a service key saved by its own button on the Providers page still raises it, with its Retry', async () => {
  const t = transportG1()
  t.on('PUT', '/integrations/providers/elevenlabs', cleared)
  const popup = popups()
  open('providers')
  await userEvent.click(await screen.findByTestId('addkey-elevenlabs'))
  fireEvent.change(await screen.findByTestId('key-input-elevenlabs'), { target: { value: 'test-only' } })
  await userEvent.click(screen.getByTestId('save-elevenlabs'))
  await passwordR52()
  await waitFor(() => expect(popup.messages()).toContain(REFUSAL))
  expect(useUiStore.getState().toasts.find((toast) => toast.message === REFUSAL)?.action?.label).toBe('Retry')
  expect(t.writes('/integrations/providers/elevenlabs')).toHaveLength(1)
  popup.stop()
})

async function refuse(call: () => Promise<unknown>): Promise<string[]> {
  aMinuteLater()
  vi.stubGlobal('fetch', vi.fn(async () => cleared()))
  document.cookie = 'csrf=settings-g1-proof; Path=/'
  const popup = popups()
  await expect(call()).rejects.toMatchObject({ status: 403 })
  popup.stop()
  return popup.messages()
}

it.each(Object.keys(SAVE_BAR_CALLS))('%s raises no pop-up when cookies were cleared', async (name) => {
  expect(await refuse(SAVE_BAR_CALLS[name])).toEqual([])
})

it('other calls still raise it: a Library folder, and a service key saved by its own button', async () => {
  expect(await refuse(() => request('/library/ws-1/mkdir', { method: 'POST', body: JSON.stringify({ path: 'a' }) }))).toEqual([REFUSAL])
  expect(await refuse(() => configureIntegrationProvider('brave', { kind: 'search', api_key: 'test-only' }, 'consent'))).toEqual([REFUSAL])
})

// Writes in the same files that have a button of their own.
const OWN_BUTTON = [
  'addCredential', 'configureProvider', 'deleteCredential', 'deleteProvider', 'rotateCredentials', 'rotateGatewayToken',
]
const READ = /^(fetch|get|is|parse|check|test|signOut|performancePendingApplyMessage)/

it('every write the Save bar uses is in the list above', () => {
  const sources = import.meta.glob<string>(['./*.tsx', '!./*.test.tsx', '!./*.stories.tsx'], { query: '?raw', import: 'default', eager: true })
  const found = new Set<string>()
  for (const source of Object.values(sources)) {
    if (!/\btoWriteResponse\(/.test(source)) continue
    for (const [, isType, names] of source.matchAll(/import\s+(type\s+)?\{([^}]*)\}\s+from\s+'@\/lib\/api(?:\/[^']*)?'/g)) {
      if (isType) continue
      for (const name of names.split(',').map((part) => part.trim())) {
        if (name && !name.startsWith('type ') && !READ.test(name) && !OWN_BUTTON.includes(name)) found.add(name)
      }
    }
  }
  expect([...found].sort()).toEqual([...Object.keys(SAVE_BAR_CALLS), 'configureIntegrationProvider'].sort())
})

// Writes elsewhere in Settings that have a button of their own.
const OWN_BUTTON_ELSEWHERE = [
  'changePassword', 'clearAllSessions', 'createProgram', 'deleteProgram', 'disconnectProgram', 'endBrowserSession',
  'gatewayRestart', 'reAuth', 'recheckProgram', 'runDoctor', 'saveProgramCredential', 'setGodMode',
  'updateNotificationPreferences', 'updateProgram', 'updateProgramSettings', 'updateUserContext',
]
const NOT_A_WRITE = ['buildHeaders', 'currentIdentityMode', 'listBrowserSessions', 'programsQueryKeys']

it('every write any Settings file imports is named here, however the file sends it', () => {
  const sources = import.meta.glob<string>(['./**/*.{ts,tsx}', '!./**/*.test.{ts,tsx}', '!./**/*.stories.tsx'], { query: '?raw', import: 'default', eager: true })
  const found = new Set<string>()
  for (const source of Object.values(sources)) {
    for (const [, isType, names] of source.matchAll(/import\s+(type\s+)?\{([^}]*)\}\s+from\s+'@\/lib\/api(?:\/[^']*)?'/g)) {
      if (isType) continue
      // A schema or a constant starts with a capital letter; a call does not.
      for (const name of names.split(',').map((part) => part.trim())) if (/^[a-z]/.test(name) && !name.startsWith('type ') && !READ.test(name)) found.add(name)
    }
  }
  const known = [...Object.keys(SAVE_BAR_CALLS), 'configureIntegrationProvider', ...OWN_BUTTON, ...OWN_BUTTON_ELSEWHERE, ...NOT_A_WRITE]
  expect([...found].sort()).toEqual(known.sort())
})
