// Notifications spec §11.1 "Announcements", §11.2 rows 1 and 2 and §7.6, in the
// running app: a failed reply is announced once when it arrives, never again when
// it scrolls back into view or after a reload, and each line's action does what
// §7.6 says (S-54: Switch model opens the chat's model picker). #1604.
//
// The app, its router, stores and screens are real; only HTTP, the WebSocket and
// the browser layout are doubles.
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it } from 'vitest'
import type { Provider } from '@/lib/api'
import type { LLMError, ServerFrame } from '@/lib/api/generated/asyncapi-types'
import { llmErrorUserMessages } from '@/lib/api/generated/llm-error-messages'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { pendingRedirectSids } from '@/store/chat/runtime-state'
import { useSessionStore } from '@/store/session'
import { compactText, LIVE_REGIONS } from '@/test/errorLine'
import { json, MAIN_ID } from '../../../tests/l1-room-ui/harness'
import {
  emitFromGateway, mountStage1App, resetStage1App, settledMainChat, Stage1Network, stopStage1App,
} from '../../../tests/l1-room-ui/stage1-harness'
import { drainVirtualScrollTimer, entry, page, snapshot, STAMP } from '../../../tests/chat-history-paging/fixtures'
import { installHistoryLayout } from '../../../tests/chat-history-paging/measurement-layout'

// A slot-free catalogue sentence: the line reads it whether or not it is trusted.
const SENTENCE = llmErrorUserMessages.workspace_unavailable
const ANNOUNCED = `Error: ${SENTENCE}`
// §11.2 (2026-12-24): the one sentence a stopped turn shows.
const STOPPED = 'This turn was stopped before it finished.'
const PROVIDERS: Provider[] = [{
  id: 'openrouter', name: 'openrouter', display_name: 'OpenRouter', status: 'connected', auth_method: 'api_key',
  dependents: [], backs_default: true, models: ['z-ai/glm-5.2'],
}]

let layout: ReturnType<typeof installHistoryLayout> | undefined
let network: Stage1Network | undefined
let checkRequests = true
const observers: MutationObserver[] = []

afterEach(async () => {
  observers.splice(0).forEach((observer) => observer.disconnect())
  await stopStage1App()
  await drainVirtualScrollTimer()
  layout?.restore()
  layout = undefined
  if (checkRequests) expect(network?.unexpected, 'every request stays on a declared edge').toStrictEqual([])
  checkRequests = true
  network = undefined
})

/** The main chat, open and attached. With `reload`, the frames answer the attach. */
async function openMainChat(reload?: ServerFrame[]) {
  layout = installHistoryLayout({ virtual: true })
  resetStage1App()
  network = new Stage1Network()
  // The harness serves no provider, which would leave the composer's model button
  // a disabled placeholder.
  network.respond('GET', '/api/v1/providers', () => json(PROVIDERS))
  // A reload is answered over the socket; the competing history read stays open.
  if (reload) network.respond('GET', `/api/v1/sessions/${MAIN_ID}/messages`, () => new Promise<Response>(() => {}))
  const options = reload ? { initialAttachResponse: 'caller' as const } : {}
  const app = await mountStage1App(undefined, options)
  await settledMainChat(app.socket, options)
  for (const frame of reload ?? []) await emitFromGateway(app.socket, frame)
  // An empty chat shows the welcome screen instead of the message list, so a live
  // test starts with one message of the person's.
  if (!reload) await emitFromGateway(app.socket, { type: 'user_message', session_id: MAIN_ID, id: 'opening', content: 'Opening message', timestamp: STAMP })
  await settle()
  return { ...app, history: await screen.findByRole('region', { name: 'Conversation history' }) }
}

async function settle() {
  await act(async () => { layout?.flushResize() })
}

const failureFrame = (llm_error: LLMError): ServerFrame =>
  ({ type: 'error', session_id: MAIN_ID, message: llm_error.message, payload: { llm_error } })

const failed = (code: LLMError['code'], message: string = SENTENCE): LLMError =>
  ({ code, message, retryable: false, message_assembled: true })

/** Counts each time a live region starts to hold `text` (one announcement). */
function watchAnnouncements(text: string): () => number {
  const wanted = compactText(text)
  const holding = new Set<Element>()
  let count = 0
  const check = () => {
    const now = new Set(Array.from(document.body.querySelectorAll(LIVE_REGIONS))
      .filter((region) => compactText(region.textContent ?? '').includes(wanted)))
    for (const region of now) if (!holding.has(region)) count += 1
    holding.clear()
    for (const region of now) holding.add(region)
  }
  const observer = new MutationObserver(check)
  observer.observe(document.body, { subtree: true, childList: true, characterData: true })
  observers.push(observer)
  check()
  return () => { check(); return count }
}

/** The elements of the message list that draw `text` themselves, outside any live region. */
function drawn(history: HTMLElement, text: string): Element[] {
  const wanted = compactText(text)
  const holds = (node: Element) => !node.closest(LIVE_REGIONS) && compactText(node.textContent ?? '').includes(wanted)
  return Array.from(history.querySelectorAll('*')).filter((node) => holds(node) && !Array.from(node.children).some(holds))
}

describe('announcing a failed reply', () => {
  it('announces "Error: " and the line once, and not again when it scrolls back', async () => {
    expect(SENTENCE, 'instrument: the sentence has no slot').not.toMatch(/\{[a-z_]+\}/)
    const { socket, history } = await openMainChat()
    for (let index = 1; index <= 30; index += 1) {
      await emitFromGateway(socket, { type: 'user_message', session_id: MAIN_ID, id: `fill-${index}`, content: `Fill message ${index}`, timestamp: STAMP })
    }
    const announced = watchAnnouncements(ANNOUNCED)
    await emitFromGateway(socket, failureFrame(failed('workspace_unavailable')))
    await settle()
    await waitFor(() => expect(drawn(history, SENTENCE), 'instrument: the line is drawn').not.toHaveLength(0))
    expect(announced(), 'announced once when it arrives').toBe(1)

    const line = drawn(history, SENTENCE)[0]!.closest('[data-line-type="error"]')
    expect(line, 'the failed reply is the error line').not.toBeNull()
    expect(line!.closest(LIVE_REGIONS), 'the line in the list sits in no live region').toBeNull()
    expect(line!.querySelector(LIVE_REGIONS), 'and holds none of its own').toBeNull()

    await act(async () => {
      fireEvent.wheel(history, { deltaY: -10_000 })
      history.scrollTop = 0
      fireEvent.scroll(history)
    })
    await settle()
    await waitFor(() => expect(drawn(history, SENTENCE), 'instrument: the line left the screen').toHaveLength(0))
    await act(async () => {
      fireEvent.wheel(history, { deltaY: 10_000 })
      history.scrollTop = history.scrollHeight
      fireEvent.scroll(history)
    })
    await settle()
    await waitFor(() => expect(drawn(history, SENTENCE), 'instrument: the line is back').not.toHaveLength(0))
    expect(announced(), 'scrolling back does not announce it again').toBe(1)
  })

  it('does not announce it after a reload', async () => {
    const saved = entry(1, { id: 'failed-entry', type: 'system', role: 'system', status: 'error', content: SENTENCE, timestamp: STAMP })
    const announced = watchAnnouncements('Error:')
    const { history } = await openMainChat([
      snapshot(page([saved], { sessionId: MAIN_ID })),
      { type: 'session_state', session_id: MAIN_ID, user_id: 'stage1-tester', emitted_at: STAMP, pending_approvals: [], history_state: { status: 'available' } },
      { type: 'replay_error', session_id: MAIN_ID, entry_id: saved.id, timestamp: STAMP, kind: 'error', message: SENTENCE,
        history_origin: { position: saved.history_position!, entry_id: saved.id, timestamp: STAMP },
        payload: { llm_error: { code: 'workspace_unavailable', message: SENTENCE, retryable: false, message_assembled: true } } },
      { type: 'done', session_id: MAIN_ID, stats: { frames_emitted: 1 } },
      { type: 'catch_up_complete', session_id: MAIN_ID, boot_id: 'history-boot', seq: 100, mode: 'snapshot' },
    ])
    await waitFor(() => expect(drawn(history, SENTENCE), 'instrument: the reloaded line is drawn').not.toHaveLength(0))
    expect(announced(), 'a replayed failure is never announced').toBe(0)
    const line = drawn(history, SENTENCE)[0]!.closest('[data-line-type="error"]')
    expect(line, 'the reloaded reply is the error line').not.toBeNull()
  })

  it('announces a live stopped turn once as information, and not again when it scrolls back', async () => {
    const { socket, history } = await openMainChat()
    for (let index = 1; index <= 30; index += 1) {
      await emitFromGateway(socket, { type: 'user_message', session_id: MAIN_ID, id: `fill-${index}`, content: `Fill message ${index}`, timestamp: STAMP })
    }
    const information = watchAnnouncements(`Info: ${STOPPED}`)
    const errors = watchAnnouncements('Error')
    await emitFromGateway(socket, failureFrame(failed('turn_canceled', STOPPED)))
    await settle()
    await waitFor(() => expect(drawn(history, STOPPED), 'instrument: the stop is shown').not.toHaveLength(0))
    expect(drawn(history, STOPPED)[0]!.closest('[data-line-type="info"]'), 'an info line').not.toBeNull()
    expect(history.querySelector('[data-line-type="error"]'), 'no error line').toBeNull()
    expect(information(), 'announced once when it appears').toBe(1)

    await act(async () => {
      fireEvent.wheel(history, { deltaY: -10_000 })
      history.scrollTop = 0
      fireEvent.scroll(history)
    })
    await settle()
    await waitFor(() => expect(drawn(history, STOPPED), 'instrument: the line left the screen').toHaveLength(0))
    await act(async () => {
      fireEvent.wheel(history, { deltaY: 10_000 })
      history.scrollTop = history.scrollHeight
      fireEvent.scroll(history)
    })
    await settle()
    await waitFor(() => expect(drawn(history, STOPPED), 'instrument: the line is back').not.toHaveLength(0))
    expect(information(), 'scrolling back does not announce it again').toBe(1)
    expect(errors(), 'the word "Error" is never announced').toBe(0)
  })

  it('draws no stop line and announces nothing when a redirect stops the turn', async () => {
    const { socket, history } = await openMainChat()
    const stopped = watchAnnouncements(STOPPED)
    const errors = watchAnnouncements('Error')
    await emitFromGateway(socket, { type: 'token', session_id: MAIN_ID, agent_id: 'mia', content: 'Half an answer' })
    await settle()
    // What the composer records when it hands over /stop-redirect for a running turn.
    pendingRedirectSids.add(MAIN_ID)
    await emitFromGateway(socket, failureFrame(failed('turn_canceled', STOPPED)))
    await emitFromGateway(socket, { type: 'done', session_id: MAIN_ID })
    await settle()
    await waitFor(() => expect(drawn(history, 'Half an answer'), 'instrument: the partial reply stays').not.toHaveLength(0))
    expect(drawn(history, '(interrupted)'), 'a redirected reply is not marked interrupted').toHaveLength(0)
    expect(drawn(history, STOPPED), 'no stop line').toHaveLength(0)
    expect(stopped(), 'nothing is announced').toBe(0)
    expect(errors()).toBe(0)
  })

  it('adds no stop line and announces nothing when a stop leaves a partial reply', async () => {
    const { socket, history } = await openMainChat()
    const stopped = watchAnnouncements(STOPPED)
    const errors = watchAnnouncements('Error')
    await emitFromGateway(socket, { type: 'token', session_id: MAIN_ID, agent_id: 'mia', content: 'Half an answer' })
    await settle()
    await emitFromGateway(socket, failureFrame(failed('turn_canceled', STOPPED)))
    await emitFromGateway(socket, { type: 'done', session_id: MAIN_ID })
    await settle()
    await waitFor(() => expect(drawn(history, '(interrupted)'), 'the partial reply is marked').not.toHaveLength(0))
    expect(drawn(history, STOPPED), 'no extra line').toHaveLength(0)
    expect(stopped(), 'nothing is announced').toBe(0)
    expect(errors()).toBe(0)
  })

  it('keeps a stopped turn an info line after a reload and announces nothing', async () => {
    const saved = entry(1, { id: 'stopped-entry', type: 'system', role: 'system', status: 'error', content: STOPPED, timestamp: STAMP })
    const announced = watchAnnouncements(STOPPED)
    const errors = watchAnnouncements('Error')
    const { history } = await openMainChat([
      snapshot(page([saved], { sessionId: MAIN_ID })),
      { type: 'session_state', session_id: MAIN_ID, user_id: 'stage1-tester', emitted_at: STAMP, pending_approvals: [], history_state: { status: 'available' } },
      { type: 'replay_error', session_id: MAIN_ID, entry_id: saved.id, timestamp: STAMP, kind: 'error', message: STOPPED,
        history_origin: { position: saved.history_position!, entry_id: saved.id, timestamp: STAMP },
        payload: { llm_error: { code: 'turn_canceled', message: STOPPED, retryable: false, message_assembled: true } } },
      { type: 'done', session_id: MAIN_ID, stats: { frames_emitted: 1 } },
      { type: 'catch_up_complete', session_id: MAIN_ID, boot_id: 'history-boot', seq: 100, mode: 'snapshot' },
    ])
    await waitFor(() => expect(drawn(history, STOPPED), 'instrument: the reloaded line is drawn').not.toHaveLength(0))
    expect(drawn(history, STOPPED)[0]!.closest('[data-line-type="info"]'), 'an info line after a reload').not.toBeNull()
    expect(history.querySelector('[data-line-type="error"]'), 'no error line after a reload').toBeNull()
    expect(announced(), 'a replayed stop is never announced').toBe(0)
    expect(errors()).toBe(0)
  })
})

describe('the action on a failed reply', () => {
  const picker = () => screen.queryByLabelText('Select model')

  it('CONTROL: the composer\'s own model button opens the picker here', async () => {
    await openMainChat()
    expect(picker()).toBeNull()
    // Until the providers load, the test id belongs to a disabled placeholder.
    await waitFor(() => expect(screen.getByTestId('composer-model-selector').getAttribute('role')).toBe('combobox'))
    await userEvent.setup().click(screen.getByTestId('composer-model-selector'))
    expect(await screen.findByLabelText('Select model')).toBeVisible()
  })

  it('Switch model on a retired model opens the chat\'s model picker (S-54)', async () => {
    const { socket, history } = await openMainChat()
    await emitFromGateway(socket, failureFrame(failed('model_retired', 'Fixture sentence for a retired model.')))
    await settle()
    expect(picker(), 'the picker starts closed').toBeNull()
    await userEvent.setup().click(await within(history).findByRole('button', { name: 'Switch model' }))
    await waitFor(() => expect(picker(), 'the model picker opens').not.toBeNull())
    expect(picker()).toBeVisible()
    expect(useSessionStore.getState().activeSessionId, 'the same chat').toBe(MAIN_ID)
  })

  it('Open provider settings goes to the providers settings', async () => {
    const { socket, history, router } = await openMainChat()
    await emitFromGateway(socket, failureFrame(failed('provider_auth_failed', 'Fixture sentence for a rejected key.')))
    await settle()
    expect(network!.unexpected, 'instrument: every request so far was declared').toStrictEqual([])
    await userEvent.setup().click(await within(history).findByRole('button', { name: 'Open provider settings' }))
    await waitFor(() => expect(router.state.location.pathname).toBe('/settings'))
    expect(router.state.location.search).toMatchObject({ tab: 'providers' })
    // The settings screen reads endpoints this fixture does not serve.
    checkRequests = false
  })

  it('Pick a new model on a backup-model note opens the chat\'s model picker (§11.2 row 2)', async () => {
    const { socket, history } = await openMainChat()
    act(() => { useChatPreferencesStore.getState().setDetailLevel('verbose') })
    await emitFromGateway(socket, {
      type: 'provider_fallback', session_id: MAIN_ID, turn_id: 'fallback-turn', answered_model: 'fallback-x',
      unavailable_model: 'primary-y', unavailable_code: 'model_retired',
      text: "Answered by the Fallback model (fallback-x) because primary-y was unavailable. Pick a new model in the agent's settings.",
    })
    await settle()
    expect(picker(), 'the picker starts closed').toBeNull()
    await userEvent.setup().click(await within(history).findByRole('button', { name: 'Pick a new model' }))
    await waitFor(() => expect(picker(), 'the model picker opens').not.toBeNull())
    expect(useSessionStore.getState().activeSessionId, 'the same chat').toBe(MAIN_ID)
  })
})
