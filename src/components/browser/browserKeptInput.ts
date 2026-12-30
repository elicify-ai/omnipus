import type { BrowserFrameGate } from '@/lib/browserFrameGate'
import { mapClientToBrowserCss } from '@/lib/browserFrameCoords'
import type { RectLike } from '@/lib/browserLiveCoords'
import type { BrowserInputFrame } from '@/lib/api/generated/asyncapi-types'

type Input = Omit<BrowserInputFrame, 'type' | 'tab_id'>
type Size = { width: number; height: number }
export type KeptPointer = {
  input: Input
  pointerId: number
  x: number
  y: number
  rect: RectLike
  video: Size
}
type Click = { rtp: number; shownCss?: Size; down: KeptPointer; held: boolean; events: (Input | KeptPointer)[] }

// The move/wheel pacer only holds the latest position (and cannot hold presses).
// This is one short-lived ordered batch, before anything enters the transport.
export class BrowserKeptInput {
  readonly deadline = performance.now() + 1_000
  private clicks: Click[] = []
  private count = 0
  private timer: ReturnType<typeof setTimeout>

  constructor(readonly tab: string, readonly gate: BrowserFrameGate, readonly stream: MediaStream, expire: () => void, readonly waitingForTab = true) {
    this.timer = setTimeout(expire, 1_000)
  }

  get pointerHeld(): boolean { return this.clicks.at(-1)?.held ?? false }

  press(rtp: number, event: KeptPointer, shownCss?: Size): boolean {
    if (this.pointerHeld || this.count >= 512) return false
    this.clicks.push({ rtp, shownCss, down: event, held: true, events: [event] })
    this.count++
    return true
  }

  append(event: Input | KeptPointer): boolean {
    const click = this.clicks.at(-1)
    if (!click || this.count >= 512) return false
    if ('input' in event && event.input.kind === 'mouse_up') {
      if (event.pointerId !== click.down.pointerId || event.input.button !== click.down.input.button) return true
      click.held = false
    }
    click.events.push(event)
    this.count++
    return true
  }

  clear(): void { clearTimeout(this.timer) }

  /** Map everything before sending the first press, so it has a valid release. */
  prepare(css: Size): { inputs: Input[]; lastClickDropped: boolean } {
    const inputs: Input[] = []
    let lastClickDropped = false
    for (const click of this.clicks) {
      { const w = window as unknown as { __tl?: string[]; __t0?: number }; const g = this.gate as unknown as { marker: number | null; latestFrame: { rtpTimestamp?: number } | null }; w.__tl?.push(`${Math.round(performance.now() - (w.__t0 ?? 0))}:KEPT[press=${click.rtp} marker=${g.marker} diffMs=${g.marker === null ? 'none' : Math.round((((click.rtp - g.marker) << 0)) / 90)} css=${!!click.shownCss}]`) }
      lastClickDropped = !click.shownCss && !this.gate.matchesBoundary(click.rtp)
      if (lastClickDropped) continue
      const { width, height } = click.shownCss ?? css
      const mapped = click.events.map((event) => {
        if (!('input' in event)) return event
        const { input, x, y, rect, video } = event
        const point = mapClientToBrowserCss(x, y, rect, video.width, video.height, width, height, input.kind !== 'mouse_down')
        return point && { ...input, ...point, capture_width: width, capture_height: height }
      })
      lastClickDropped = mapped.some((input) => input === null)
      if (!lastClickDropped) for (const input of mapped) if (input) inputs.push(input)
    }
    return { inputs, lastClickDropped }
  }
}
