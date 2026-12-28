/**
 * Screen measurement for a late send_message: feeds the frame lists the Go row
 * recorded from the open tab (LATE_FRAMES_DIR) into the real chat store and
 * prints what is visible without a reload. It judges nothing; it fails only
 * when there is nothing to measure.
 *
 * Two changes to the recorded list: the test's own probe frames (and the done
 * behind each) are left out, and seq is numbered again so that leaving them
 * out is not a gap.
 */

import { it, expect, vi } from 'vitest'
import { act } from 'react'
import { readFileSync, readdirSync } from 'node:fs'
import { join } from 'node:path'
import { useChatStore } from './chat'
import { useConnectionStore } from './connection'
import { useSessionStore } from './session'
import { useWorkspacesStore } from './workspacesStore'
import type { WsConnection } from '@/lib/ws'

const LATE = 'Here is the answer you asked for.'
const NEWER_START = 'The newer answer starts here.'
const NEWER_REST = 'And it goes on to its end.'

type Frame = Record<string, unknown> & { type: string; content?: string; session_id?: string }

function resetStores(sessionId: string) {
  act(() => {
    useChatStore.getState().clearStreamingState()
    useChatStore.setState({
      sessionsById: {},
      messages: [],
      isStreaming: false,
      toolCalls: {},
      toolCallOrder: [],
      textAtToolCallStart: {},
      sessionTokens: 0,
      sessionCost: 0,
      isReplaying: false,
      replayCompletedForSession: null,
      rateLimitEvent: null,
      lastUserMessageAt: null,
      cancelStage: null,
      outboundQueue: [],
      pendingDrainQueue: [],
    })
    useConnectionStore.setState({
      connection: {
        send: vi.fn().mockReturnValue(true),
        disconnect: vi.fn(),
        connect: vi.fn(),
        isConnected: true,
      } as unknown as WsConnection,
      isConnected: true,
      connectionError: null,
      reconnectPhase: null,
      reconnectAttempt: 0,
    })
    useSessionStore.setState({
      activeSessionId: sessionId,
      activeAgentId: 'mia',
      activeAgentType: null,
    })
    useWorkspacesStore.setState({ activeWorkspaceId: null })
  })
}

function bubbles() {
  return useChatStore
    .getState()
    .messages.filter((m) => m.role === 'assistant' && m.content !== '')
    .map((m) => ({ content: m.content, streaming: Boolean(m.isStreaming) }))
}

const count = (text: string, part: string) => text.split(part).length - 1

it('MEASURED: what the open tab shows after the recorded frames', () => {
  const dir = process.env.LATE_FRAMES_DIR ?? ''
  const version = process.env.LATE_VERSION ?? 'unknown'
  const files = dir ? readdirSync(dir).filter((f) => f.endsWith('.json')).sort() : []
  expect(files.length, 'instrument: recorded frame lists').toBeGreaterThan(0)
  const say = (line: string) => process.stdout.write(line + '\n')

  for (const file of files) {
    const frames = JSON.parse(readFileSync(join(dir, file), 'utf8')) as Frame[]
    const probe = frames.find((f) => f.type === '@@probe_text')?.content ?? ''
    expect(probe, 'instrument: the probe text').not.toBe('')
    const sessionId = frames.find((f) => f.type === 'token' && f.session_id)?.session_id ?? ''
    resetStores(sessionId)
    let seq = 0
    let dropDone = false
    let lateFrames = 0
    for (const frame of frames) {
      if (frame.type === '@@probe_text') continue
      if (frame.type === '@@client_send') {
        act(() => {
          useChatStore.getState().sendMessage(frame.content ?? '')
        })
        continue
      }
      if (frame.type === 'token' && frame.content?.startsWith(probe)) {
        dropDone = true
        continue
      }
      if (dropDone && frame.type === 'done' && !frame.turn_id) {
        dropDone = false
        continue
      }
      if (frame.type === 'token' && frame.content === LATE) lateFrames += 1
      const next = frame.seq === undefined ? frame : { ...frame, seq: ++seq }
      act(() => {
        useChatStore.getState().handleFrame(next as never)
      })
    }
    const shown = bubbles()
    expect(shown.length, `instrument: ${file} shows an answer`).toBeGreaterThan(0)
    shown.forEach((b, i) => say(`MEASURED ${version} ${file} bubble[${i}] streaming=${b.streaming} ${JSON.stringify(b.content)}`))
    const all = shown.map((b) => b.content).join('').split(LATE).join('')
    const before = count(all, NEWER_START)
    const after = count(all, NEWER_REST)
    const late = shown.reduce((n, b) => n + count(b.content, LATE), 0)
    say(`MEASURED ${version} ${file} late_token_frames=${lateFrames} newer_first_part_visible=${before} newer_last_part_visible=${after} late_text_visible=${late}`)
    say(`@@ SCREEN-RUN ${version} ${file} newer_answer_whole=${before > 0 && after > 0 ? 'yes' : 'no'} late_text_visible=${late > 0 ? 'yes' : 'no'}`)
  }
})
