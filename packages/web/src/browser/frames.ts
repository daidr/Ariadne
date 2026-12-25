import type { StreamMeter } from './meter'
// The peer is untrusted. Limit both reassembly and draw commands before
// allocating canvas surfaces or dispatching any work to the decoder.
const codecNames = { vp8: 'VP8', hevc: 'H.265', av1: 'AV1', avc: 'H.264' }
export type VideoFormat = keyof typeof codecNames
function config(format: VideoFormat, software = false): VideoDecoderConfig {
  return {
    codec: { vp8: 'vp8', avc: 'avc1.640034', av1: 'av01.0.13M.08', hevc: 'hev1.1.6.L153.B0' }[
      format
    ],
    optimizeForLatency: true,
    // Hardware AVC decoders can wait for more pictures before emitting a keyframe.
    hardwareAcceleration:
      format === 'avc' || format === 'vp8' || software ? 'prefer-software' : 'prefer-hardware',
  }
}

export async function supportedFormats() {
  const formats = ['hevc', 'av1', 'vp8'] as const
  const supported = await Promise.all(
    formats.map(async (name) => {
      for (const software of [false, true]) {
        try {
          if ((await VideoDecoder.isConfigSupported(config(name, software))).supported) return true
        } catch {
          /* unsupported acceleration */
        }
      }
      return false
    }),
  )
  return formats.filter((_, i) => supported[i])
}

type Rect = [number, number, number, number]
type Surface = { width: number; height: number }
type Update = { w: number; h: number; seq: number; bytes: number; surface?: Surface } & (
  | { kind: 'restore'; base: number }
  | { kind: 'png'; base?: number; rects: [...Rect, number, number][]; dx?: number; dy?: number }
  | { kind: 'key' | 'delta'; box: Rect; codec?: VideoFormat }
)
const uint = (x: number, max: number) => Number.isSafeInteger(x) && x >= 0 && x <= max
export function frameHeader(message: string, next: number, width: number, height: number): Update {
  if (message.length > 8192) throw Error('Frame metadata too large')
  const m: Update = JSON.parse(message)
  const { w, h, bytes } = m
  if (
    !uint(w, 4096) ||
    !uint(h, 2400) ||
    !w ||
    !h ||
    m.seq !== next ||
    !uint(bytes, 36 * 1024 * 1024) ||
    !bytes
  )
    throw Error('Invalid frame size')
  const rect = (r: [...Rect, ...number[]], len: number) =>
    Array.isArray(r) &&
    r.length === len &&
    r.every((n) => uint(n, 8192)) &&
    r[2] > 0 &&
    r[3] > 0 &&
    r[0] + r[2] <= w &&
    r[1] + r[3] <= h
  if (
    m.surface !== undefined &&
    (!m.surface ||
      !uint(m.surface.width, 4096) ||
      !m.surface.width ||
      !uint(m.surface.height, 4096) ||
      !m.surface.height)
  )
    throw Error('Invalid capture surface')
  // A new logical surface always starts from an independent reference,
  // even when its physical pixel dimensions happen to match the old one.
  const resize = width !== w || height !== h || m.surface !== undefined
  if (m.kind === 'restore') {
    if (resize || m.bytes !== 1 || !m.base || !uint(m.base, next - 1))
      throw Error('Invalid still reference')
  } else if (m.kind === 'png') {
    if (
      !Array.isArray(m.rects) ||
      !m.rects.length ||
      m.rects.length > 96 ||
      !Number.isInteger(m.dx ?? 0) ||
      Math.abs(m.dx ?? 0) > w ||
      !Number.isInteger(m.dy ?? 0) ||
      Math.abs(m.dy ?? 0) > h ||
      !m.rects.every((r) => rect(r, 6) && r[4] + r[2] <= w && r[5] + r[3] <= 8192) ||
      m.rects.reduce((n, r) => n + r[2] * r[3], 0) > w * h ||
      (m.base !== undefined && (!uint(m.base, next - 1) || m.dx || m.dy)) ||
      ((resize || m.base === 0) &&
        (m.rects.length !== 1 || m.dx || m.dy || m.rects[0]![2] !== w || m.rects[0]![3] !== h))
    )
      throw Error('Invalid tile update')
  } else if (
    (m.kind !== 'key' && m.kind !== 'delta') ||
    (m.codec !== undefined &&
      (typeof m.codec !== 'string' || !Object.hasOwn(codecNames, m.codec))) ||
    !rect(m.box, 4) ||
    (resize && (m.kind !== 'key' || m.box[2] !== w || m.box[3] !== h))
  )
    throw Error('Missing reference frame')
  return m
}

export interface FrameChannel extends EventTarget {
  binaryType: BinaryType
  send(value: string): void
  close(): void
}

export function frameReceiver(
  channel: FrameChannel,
  target: () => HTMLCanvasElement | OffscreenCanvas | null,
  valid: (w: number, h: number, surface?: Surface) => boolean,
  present: () => void,
  restore: (failedCodec?: VideoFormat) => void,
  software = false,
  meter?: StreamMeter,
) {
  channel.binaryType = 'arraybuffer'
  let canvas: HTMLCanvasElement | OffscreenCanvas | null = null
  let header: Update | undefined
  let packet: Uint8Array<ArrayBuffer> | undefined
  let width = 0,
    height = 0,
    queuedBytes = 0
  let offset = 0,
    seq = 0,
    backlog = 0
  let work = Promise.resolve()
  let decoder: VideoDecoder | undefined
  let format: VideoFormat | undefined
  let decodeTimeout: ReturnType<typeof setTimeout> | undefined
  let decoded: ((frame: VideoFrame | undefined) => void) | undefined
  // Video replaces the entire output, including pixels unchanged at the
  // source. Apply still deltas only to the last exact, separately held image.
  let still: OffscreenCanvas | undefined
  let stillSeq = 0
  let closed = false
  function decodeFailed() {
    close(true)
  }
  function close(failed = false) {
    if (closed) return
    closed = true
    still = undefined
    clearTimeout(decodeTimeout)
    channel.close()
    if (decoder && decoder.state !== 'closed') decoder.close()
    decoded?.(undefined)
    restore(failed ? format : undefined)
  }
  async function draw(m: Update, data: Uint8Array<ArrayBuffer>) {
    if (closed) return
    const out = target()
    if (!out || (canvas && canvas !== out)) throw Error('Detached surface')
    if (!canvas || out.width !== m.w || out.height !== m.h) {
      canvas = out
      out.width = m.w
      out.height = m.h
    }
    const ctx = out.getContext('2d', { alpha: false }) as
      CanvasRenderingContext2D | OffscreenCanvasRenderingContext2D | null
    if (!ctx) throw Error('Canvas missing')
    if ((m.kind === 'restore' || m.kind === 'png') && m.base) {
      if (!still || m.base !== stillSeq || still.width !== m.w || still.height !== m.h)
        throw Error('Missing still reference')
    }
    if (m.kind === 'restore') {
      ctx.drawImage(still!, 0, 0)
      stillSeq = m.seq
    } else if (m.kind === 'png') {
      const view = new DataView(data.buffer, data.byteOffset, data.byteLength)
      const aw = view.getUint32(16),
        ah = view.getUint32(20)
      if (
        view.getUint32(0) !== 0x89504e47 ||
        aw > m.w ||
        ah > 8192 ||
        aw * ah > m.w * m.h ||
        m.rects.some((r) => r[4] + r[2] > aw || r[5] + r[3] > ah)
      )
        throw Error('Invalid patch atlas')
      const image = await createImageBitmap(new Blob([data], { type: 'image/png' }))
      try {
        if (closed) return
        const dx = m.dx ?? 0,
          dy = m.dy ?? 0
        if (dx || dy) ctx.drawImage(out, -dx, -dy)
        if (m.base === 0) still = new OffscreenCanvas(m.w, m.h)
        const dest = m.base === undefined ? ctx : still?.getContext('2d', { alpha: false })
        if (!dest) throw Error('Missing still canvas')
        for (const [x, y, w, h, u, v] of m.rects) dest.drawImage(image, u, v, w, h, x, y, w, h)
        if (m.base !== undefined) {
          stillSeq = m.seq
          ctx.drawImage(still!, 0, 0)
        }
      } finally {
        image.close()
      }
    } else {
      const next = m.codec ?? 'avc'
      if (!decoder || format !== next) {
        if (m.kind !== 'key') throw Error('Missing video keyframe')
        decoder?.close()
        format = next

        decoder = new VideoDecoder({
          error: decodeFailed,
          output: (frame) => {
            if (closed || !decoded) frame.close()
            else decoded(frame)
          },
        })
        try {
          decoder.configure(config(next, software))
        } catch {
          return decodeFailed()
        }
      }
      const result = new Promise<VideoFrame | undefined>((resolve) => {
        decoded = resolve
      })
      try {
        decoder.decode(new EncodedVideoChunk({ type: m.kind, timestamp: m.seq * 16667, data }))
      } catch {
        return decodeFailed()
      }
      decodeTimeout = setTimeout(decodeFailed, 1500)
      const frame = await result
      clearTimeout(decodeTimeout)
      decoded = undefined
      if (!frame) return
      try {
        const [x, y, w, h] = m.box
        if (frame.displayWidth !== w || frame.displayHeight !== h)
          throw Error('Incorrect video region')
        if (closed) return
        ctx.drawImage(frame, x, y, w, h)
      } finally {
        frame.close()
      }
    }
    meter?.present(
      m.w,
      m.h,
      m.seq,
      m.kind === 'png' || m.kind === 'restore' ? m.kind : (m.codec ?? 'avc'),
    )
    present()
    confirm(m.seq)
  }
  // Accept complete packets while decode is keeping up. Withhold feedback
  // on backlog so a slow client cannot grow the reference queue unbounded.
  let acknowledged = 0
  const confirm = (n: number) => {
    if (n > acknowledged && !closed) {
      acknowledged = n
      channel.send(String(n))
    }
  }
  let reset = false
  channel.addEventListener('group', () => {
    header = undefined
    packet = undefined
    reset = true
  })

  let group = 0
  channel.addEventListener('close', () => close())
  channel.addEventListener('error', () => close())
  channel.addEventListener('message', (event) => {
    const { data } = event as MessageEvent
    if (closed) return
    try {
      if (typeof data === 'string') {
        if (header || backlog >= 12) throw Error('Unexpected frame header')
        if (reset) {
          const first = JSON.parse(data).seq
          if (!uint(first, 0xffffffff) || first <= seq) throw Error('Invalid group')
          seq = first - 1
          width = height = 0
          reset = false
          group++
        }
        header = frameHeader(data, ++seq, width, height)
        if (
          !valid(header.w, header.h, header.surface) ||
          queuedBytes + header.bytes > 72 * 1024 * 1024
        )
          throw Error('Invalid surface or queue')
        width = header.w
        height = header.h
        offset = 0
        return
      }
      if (
        !header ||
        (!(data instanceof ArrayBuffer) && !(data instanceof Uint8Array)) ||
        !data.byteLength
      )
        throw Error('Unexpected payload')
      const chunk = data instanceof Uint8Array ? data : new Uint8Array(data)
      if (chunk.byteLength + offset > header.bytes) throw Error('Oversize payload')
      if (chunk.byteLength === header.bytes && chunk.buffer instanceof ArrayBuffer)
        packet = new Uint8Array(chunk.buffer, chunk.byteOffset, chunk.length)
      else {
        packet ??= new Uint8Array(header.bytes)
        packet.set(chunk, offset)
      }
      offset += chunk.byteLength
      if (offset === header.bytes) {
        const m = header,
          bytes = packet!,
          generation = group
        packet = header = undefined
        backlog++
        if (meter) meter.video += bytes.length
        queuedBytes += bytes.length
        // A skipped QUIC group may never draw its last still. Only ACK a
        // reference after drawing, and never let an early ACK pass it.
        if (backlog <= 2 && acknowledged === m.seq - 1 && m.kind !== 'png' && m.kind !== 'restore')
          confirm(m.seq)
        work = work
          .then(async () => {
            if (generation === group) await draw(m, bytes)
            backlog--
            queuedBytes -= bytes.length
          })
          .catch(() => close())
      }
    } catch {
      close()
    }
  })
  return close
}
