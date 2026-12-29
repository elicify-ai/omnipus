import golden from '../contracts/testdata/browser-input-v2-packets.json'
import type { BrowserInputDroppedFrame, BrowserInputFinishedFrame, BrowserInputFrame } from '../src/lib/api/generated/asyncapi-types'

type Report = BrowserInputFinishedFrame | BrowserInputDroppedFrame
export type GoldenPacket = { name: string; length: number; hex: string; message: BrowserInputFrame | Report }

export const goldenPackets = golden.packets as GoldenPacket[]

export function packetBytes(hex: string): Uint8Array<ArrayBuffer> {
  if (!/^(?:[0-9a-f]{2})+$/i.test(hex)) throw new Error('test fixture must contain complete hex bytes')
  return Uint8Array.from(Buffer.from(hex, 'hex'))
}

// #2334 §3a: vary the three doubles in the shared golden report, without
// using the product codec to generate the report the product must read.
export function serverReport(report: Report): Uint8Array<ArrayBuffer> {
  const name = report.type === 'browser_input_finished' ? 'finished'
    : report.lost_unstarted ? 'dropped_unstarted_lost' : 'dropped_nothing_unstarted_lost'
  const golden = goldenPackets.find(packet => packet.name === name)
  if (!golden) throw new Error(`Missing shared test packet: ${name}`)
  const bytes = packetBytes(golden.hex)
  const view = new DataView(bytes.buffer)
  view.setFloat64(9, report.input_epoch, true)
  view.setFloat64(17, report.control_epoch, true)
  view.setFloat64(25, report.type === 'browser_input_finished' ? report.finished_through_seq : report.through_seq, true)
  return bytes
}
