import { describe, expect, it } from 'vitest'
import { goldenPackets, packetBytes, serverReport } from '../../tests/browser-input-v2-packet-fixture'
import type { BrowserInputDroppedFrame, BrowserInputFinishedFrame } from './api/generated/asyncapi-types'
import * as codec from './browserInputCodec'

type Report = BrowserInputFinishedFrame | BrowserInputDroppedFrame

function reportReader() {
  const read = Reflect.get(codec, 'decodeBrowserInputReport') as ((data: Uint8Array) => Report) | undefined
  if (typeof read !== 'function') throw new Error('BLOCKED: decodeBrowserInputReport not implemented — required by #2334 §3a')
  return read
}

function golden(name: string) {
  const packet = goldenPackets.find(row => row.name === name)
  if (!packet) throw new Error(`Missing #2334 golden packet: ${name}`)
  return packetBytes(packet.hex)
}

function changeByte(bytes: Uint8Array<ArrayBuffer>, offset: number, value: number) {
  bytes[offset] = value
  return bytes
}

function changeMask(bytes: Uint8Array<ArrayBuffer>, change: (mask: number) => number) {
  const view = new DataView(bytes.buffer)
  view.setUint32(5, change(view.getUint32(5, true)), true)
  return bytes
}

// #2334 §3a: include a complete value for the forbidden bit so refusal
// cannot be credited merely to the packet ending before a value is read.
function withReservedField(bit: number, offset: number, payload: string) {
  const bytes = changeMask(golden('mouse_down'), mask => mask | (1 << bit))
  return Uint8Array.from([...bytes.slice(0, offset), ...packetBytes(payload), ...bytes.slice(offset)])
}

// #2334 §3a: shared independent golden bytes; no product round-trip oracle.
describe('dedicated input v2 binary contract', () => {
  it('uses the literal v2 subprotocol and all four golden packets', () => {
    expect(codec.browserInputProtocol).toBe('omnipus.input.v2')
    expect(goldenPackets.map(({ name, length }) => [name, length])).toEqual([
      ['finished', 33], ['dropped_unstarted_lost', 34], ['dropped_nothing_unstarted_lost', 34], ['mouse_down', 79],
    ])
  })

  it.each(goldenPackets)('decodes $name at exactly $length bytes', ({ hex, length, message }) => {
    const bytes = packetBytes(hex)
    expect(bytes.byteLength, 'shared packet length').toBe(length)
    const read = message.type === 'browser_input' ? codec.decodeBrowserInput : reportReader()
    expect(read(bytes)).toStrictEqual(message)
  })

  // #2334 M1/M2 are server-to-panel only; the panel encodes M3.
  it.each(goldenPackets.filter(({ message }) => message.type === 'browser_input'))('encodes $name byte-for-byte', ({ hex, message }) => {
    if (message.type !== 'browser_input') throw new Error('expected an M3 input packet')
    expect(codec.encodeBrowserInput(message)).toStrictEqual(packetBytes(hex))
  })

  it.each(goldenPackets.filter(({ message }) => message.type !== 'browser_input'))('independent report fixture emits the unchanged $name golden', ({ hex, message }) => {
    if (message.type === 'browser_input') throw new Error('fixture case must name a report')
    expect(serverReport(message)).toStrictEqual(packetBytes(hex))
  })

  it.each([
    ['version 01', () => changeByte(golden('mouse_down'), 3, 1)],
    ['kind 10', () => changeByte(golden('mouse_down'), 4, 10)],
    ['finish report', () => golden('finished')],
    ['drop report', () => golden('dropped_unstarted_lost')],
    ['missing byte', () => golden('mouse_down').slice(0, -1)],
    ['extra byte', () => Uint8Array.from([...golden('mouse_down'), 0])],
    // Bits 13 and 14 would follow button and precede input_epoch; bit 20
    // would follow the last present field, gesture_barrier.
    ['reserved bit 13', () => withReservedField(13, 47, '000000000000f03f')],
    ['reserved bit 14', () => withReservedField(14, 47, '010061')],
    ['reserved bit 20', () => withReservedField(20, 79, '000000000000f03f')],
  ] as const)('input reader refuses %s', (_case, bytes) => {
    const packet = bytes()
    expect(() => codec.decodeBrowserInput(packet)).toThrow(Error)
  })

  it.each([
    ['version 01', () => changeByte(golden('finished'), 3, 1)],
    ['kind 10', () => changeByte(golden('finished'), 4, 10)],
    ['wrong M1 mask bit', () => changeMask(golden('finished'), mask => (mask ^ (1 << 20)) | (1 << 21))],
    ['extra M2 mask bit', () => changeMask(golden('dropped_unstarted_lost'), mask => mask | (1 << 20))],
    ['lost boolean byte 02', () => changeByte(golden('dropped_unstarted_lost'), 33, 2)],
    ['missing M2 byte', () => golden('dropped_unstarted_lost').slice(0, 33)],
    ['extra M1 byte', () => Uint8Array.from([...golden('finished'), 0])],
    ['valid input packet', () => golden('mouse_down')],
  ] as const)('report reader refuses %s', (_case, bytes) => {
    const read = reportReader()
    const packet = bytes()
    expect(() => read(packet)).toThrow(Error)
  })

  it('input encoder refuses a runtime capture_id instead of silently ignoring it', () => {
    const legacy = { type: 'browser_input', kind: 'text', text: 'a', capture_id: 'a'.repeat(64) } as const
    expect(() => codec.encodeBrowserInput(legacy)).toThrow(Error)
  })
})
