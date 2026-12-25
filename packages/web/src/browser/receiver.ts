import type { StreamMeter, Sample } from './meter'
import { directChannel, type DirectOffer } from './direct'
import { frameReceiver, type VideoFormat } from './frames'

export interface ReceiverConfig {
  description: DirectOffer
  url: string
  protocols: string[]
  software: boolean
}
export type Feedback =
  | { type: 'stats'; sample: Sample }
  | { type: 'size'; width: number; height: number }
  | { type: 'audio'; packet: Uint8Array<ArrayBuffer> }
  | { type: 'connected' | 'playing' }
  | { type: 'failed'; codec?: VideoFormat }

export function matchesSurface(w: number, h: number, expected: { width: number; height: number }) {
  return (
    w > 0 &&
    h > 0 &&
    Math.abs(w * expected.height - h * expected.width) <= 2 * (expected.width + expected.height)
  )
}

export function receiveFrames(
  { description, url, protocols, software }: ReceiverConfig,
  canvas: HTMLCanvasElement | OffscreenCanvas,
  notify: (message: Feedback) => void,
  meter: StreamMeter,
) {
  let size: { width: number; height: number } | undefined
  let playing = false
  const channel = directChannel(
    description,
    url,
    protocols,
    (width, height) => {
      size = { width, height }
      notify({ type: 'size', width, height })
    },
    (packet) => {
      meter.audio += Math.max(0, packet.byteLength - 8)
      notify({ type: 'audio', packet })
    },
    () => notify({ type: 'connected' }),
  )
  return frameReceiver(
    channel,
    () => canvas,
    (w, h, surface) => {
      const expected = surface ?? size
      if (!expected || !matchesSurface(w, h, expected)) return false
      if (surface && (surface.width !== size?.width || surface.height !== size?.height)) {
        size = surface
        notify({ type: 'size', width: surface.width, height: surface.height })
      }
      return true
    },
    () => {
      if (playing) return
      playing = true
      notify({ type: 'playing' })
    },
    (codec) => notify({ type: 'failed', codec }),
    software,
    meter,
  )
}
