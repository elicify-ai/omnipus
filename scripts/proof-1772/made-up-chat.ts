// Made-up saved chats, written while the server is stopped.
import { execFileSync } from 'node:child_process'
import path from 'node:path'
import type { GatewayProcess } from '../../tests/e2e/fixtures/gateway-process'

export type Entry = Record<string, unknown>

const PARAGRAPH = 'A made-up paragraph with enough words to wrap over several lines on a narrow screen and to give the message its height.'

/** An answer of this many paragraphs. */
export const answer = (paragraphs: number): Entry => ({
  type: 'message', role: 'assistant', content: Array.from({ length: paragraphs }, (_, i) => `${i + 1}. ${PARAGRAPH}`).join('\n\n'),
})
export const question = (n: number): Entry => ({ type: 'message', role: 'user', content: `Made-up question ${n}?` })
export const toolCard = (n: number): Entry => ({
  type: 'message', role: 'assistant',
  tool_calls: [{ id: `call-made-up-${n}`, tool: 'read_file', status: 'success', parameters: { path: `made-up-${n}.txt` }, result: { content: 'made-up line\n'.repeat(5) } }],
})

export function writeChat(gateway: GatewayProcess, sessionId: string, entries: Entry[]) {
  const seed = process.env.PROOF_SEED_BINARY
  if (!seed) throw new Error('SETUP: the tool that writes the made-up chat is missing')
  execFileSync(seed, [path.join(gateway.homeDir, 'sessions'), sessionId], { input: entries.map(entry => JSON.stringify(entry)).join('\n') })
}
