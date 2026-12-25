import type { VideoFormat } from './frames'

const codecNames = { vp8: 'VP8', av1: 'AV1', hevc: 'H.265', avc: 'H.264', jpeg: 'JPEG' }

export type Sample = ReturnType<StreamMeter['sample']>
// Plain counters stay on the receiving thread. Only the open panel polls
// them, so normal playback never posts a message or updates Vue per frame.
export class StreamMeter {
  video = 0
  audio = 0
  shown = 0
  sequence = 0
  width = 0
  height = 0
  codec = ''
  png = 0
  present(
    width: number,
    height: number,
    seq: number,
    format: VideoFormat | 'png' | 'jpeg' | 'restore',
  ) {
    this.width = width
    this.height = height
    this.shown++
    this.sequence = seq
    if (format === 'png') this.png++
    else if (format !== 'restore') this.codec = codecNames[format]
  }
  sample() {
    const { video, audio, shown, sequence, width, height, codec, png } = this
    return { time: performance.now(), video, audio, shown, sequence, width, height, codec, png }
  }
}
export function rates(current: Sample, prev: Sample) {
  const elapsed = (current.time - prev.time) / 1000
  if (
    elapsed <= 0 ||
    current.shown < prev.shown ||
    current.video < prev.video ||
    current.audio < prev.audio
  )
    return
  return {
    fps: (current.shown - prev.shown) / elapsed,
    video: ((current.video - prev.video) * 8) / elapsed,
    audio: ((current.audio - prev.audio) * 8) / elapsed,
  }
}
