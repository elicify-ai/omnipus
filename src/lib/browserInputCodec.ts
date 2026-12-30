import type { BrowserInputDroppedFrame, BrowserInputFinishedFrame, BrowserInputFrame } from './api/generated/asyncapi-types'

// Binary packets of the input protocol v2 (#2334). The input frame (kinds 1 to
// 7) goes panel -> server on both input channels; "inputs finished" (kind 8)
// and "inputs dropped" (kind 9) come server -> panel on the ordered channel.
// Header: "OBI", version 2, kind, 32-bit field mask (little-endian); then the
// present fields in bit order. Numbers are 64-bit floats, text is a 16-bit
// byte length and UTF-8, a yes/no is one byte (0 or 1), all little-endian.
export const browserInputProtocol = 'omnipus.input.v2'
const VERSION = 2
const HEADER = 9
const MAX_PACKET = 65536
const kinds = ['mouse_move', 'mouse_down', 'mouse_up', 'wheel', 'key_down', 'key_up', 'text'] as const
const FINISHED_KIND = 8
const DROPPED_KIND = 9
// Bit order of the input frame. Bits 13 and 14 held the picture number in
// version 1; they are refused when set. Bit 20 is another field in the reports
// below, which have their own masks.
const fields = ['x', 'y', 'capture_width', 'capture_height', 'button', 'delta_x', 'delta_y', 'key', 'code', 'key_code', 'text', 'modifiers', 'url', null, null, 'input_epoch', 'control_epoch', 'reliable_seq', 'hover_seq', 'gesture_barrier', 'tab_id'] as const
type FieldKey = Exclude<typeof fields[number], null>
const strings = new Set<string>(['button', 'key', 'code', 'text', 'url', 'tab_id'])
const INPUT_MASK = fields.reduce((mask, key, bit) => (key === null ? mask : mask | (1 << bit)), 0) >>> 0
// Reports have one fixed set of fields each.
const BIT_INPUT_EPOCH = 15
const BIT_CONTROL_EPOCH = 16
const BIT_FINISHED_THROUGH_SEQ = 20
const BIT_THROUGH_SEQ = 21
const BIT_LOST_UNSTARTED = 22
const FINISHED_MASK = ((1 << BIT_INPUT_EPOCH) | (1 << BIT_CONTROL_EPOCH) | (1 << BIT_FINISHED_THROUGH_SEQ)) >>> 0
const DROPPED_MASK = ((1 << BIT_INPUT_EPOCH) | (1 << BIT_CONTROL_EPOCH) | (1 << BIT_THROUGH_SEQ) | (1 << BIT_LOST_UNSTARTED)) >>> 0
const FINISHED_SIZE = HEADER + 3 * 8
const DROPPED_SIZE = HEADER + 3 * 8 + 1
const encoder = new TextEncoder()
const decoder = new TextDecoder('utf-8', { fatal: true, ignoreBOM: true })
const invalid = () => new Error('Invalid browser input binary packet')

function asBytes(data: ArrayBuffer | ArrayBufferView): Uint8Array {
  return ArrayBuffer.isView(data) ? new Uint8Array(data.buffer, data.byteOffset, data.byteLength) : new Uint8Array(data)
}

function hasHeader(bytes: Uint8Array): boolean {
  return bytes.length >= HEADER && bytes.length <= MAX_PACKET && bytes[0] === 79 && bytes[1] === 66 && bytes[2] === 73 && bytes[3] === VERSION
}

export function encodeBrowserInput(frame: BrowserInputFrame): Uint8Array<ArrayBuffer> {
  const kind = kinds.indexOf(frame.kind as typeof kinds[number]) + 1
  if (frame.type !== 'browser_input' || !kind || Object.keys(frame).some(key => key !== 'type' && key !== 'kind' && !fields.includes(key as FieldKey))) throw invalid()
  const values: (Uint8Array | number | undefined)[] = []
  let mask = 0, size = HEADER
  fields.forEach((key, bit) => {
    if (key === null) return
    const value = frame[key]
    if (value === undefined) return
    mask |= 1 << bit
    if (strings.has(key)) {
      if (typeof value !== 'string') throw invalid()
      const bytes = encoder.encode(value)
      // TextEncoder replaces lone UTF-16 surrogates; never silently change input.
      if (bytes.length > 65535 || decoder.decode(bytes) !== value) throw invalid()
      values[bit] = bytes; size += 2 + bytes.length
    } else {
      if (typeof value !== 'number' || !Number.isFinite(value)) throw invalid()
      values[bit] = value; size += 8
    }
  })
  if (size > MAX_PACKET) throw invalid()
  const bytes = new Uint8Array(size), view = new DataView(bytes.buffer)
  bytes.set([79, 66, 73, VERSION, kind]); view.setUint32(5, mask >>> 0, true)
  let offset = HEADER
  values.forEach(value => {
    if (value !== undefined && typeof value !== 'number') {
      view.setUint16(offset, value.length, true); offset += 2
      bytes.set(value, offset); offset += value.length
    } else if (value !== undefined) { view.setFloat64(offset, value, true); offset += 8 }
  })
  return bytes
}

export function decodeBrowserInput(data: ArrayBuffer | ArrayBufferView): BrowserInputFrame {
  const bytes = asBytes(data)
  if (!hasHeader(bytes) || !kinds[bytes[4] - 1]) throw invalid()
  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength), mask = view.getUint32(5, true)
  if ((mask & ~INPUT_MASK) >>> 0) throw invalid()
  const frame: Record<string, unknown> = { type: 'browser_input', kind: kinds[bytes[4] - 1] }
  let offset = HEADER
  fields.forEach((key, bit) => {
    if (key === null || !(mask & (1 << bit))) return
    if (strings.has(key)) {
      if (offset + 2 > bytes.length) throw invalid()
      const length = view.getUint16(offset, true); offset += 2
      if (offset + length > bytes.length) throw invalid()
      frame[key] = decoder.decode(bytes.subarray(offset, offset + length)); offset += length
    } else {
      if (offset + 8 > bytes.length) throw invalid()
      const value = view.getFloat64(offset, true); offset += 8
      if (!Number.isFinite(value)) throw invalid()
      frame[key] = value
    }
  })
  if (offset !== bytes.length) throw invalid()
  return frame as unknown as BrowserInputFrame
}

function readWhole(view: DataView, offset: number, min: number): number {
  const value = view.getFloat64(offset, true)
  if (!Number.isSafeInteger(value) || value < min) throw invalid()
  return value
}

/** Reads a report the server sends on the ordered input channel: "inputs
 * finished" or "inputs dropped". Anything else throws. */
export function decodeBrowserInputReport(data: ArrayBuffer | ArrayBufferView): BrowserInputFinishedFrame | BrowserInputDroppedFrame {
  const bytes = asBytes(data)
  if (!hasHeader(bytes)) throw invalid()
  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength), mask = view.getUint32(5, true)
  if (bytes[4] === FINISHED_KIND) {
    if (mask !== FINISHED_MASK || bytes.length !== FINISHED_SIZE) throw invalid()
    return {
      type: 'browser_input_finished',
      input_epoch: readWhole(view, 9, 1),
      control_epoch: readWhole(view, 17, 0),
      finished_through_seq: readWhole(view, 25, 1),
    }
  }
  if (bytes[4] === DROPPED_KIND) {
    if (mask !== DROPPED_MASK || bytes.length !== DROPPED_SIZE) throw invalid()
    const lost = bytes[33]
    if (lost !== 0 && lost !== 1) throw invalid()
    return {
      type: 'browser_input_dropped',
      input_epoch: readWhole(view, 9, 1),
      control_epoch: readWhole(view, 17, 0),
      through_seq: readWhole(view, 25, 1),
      lost_unstarted: lost === 1,
    }
  }
  throw invalid()
}
