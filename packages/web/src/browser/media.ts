import { StreamMeter, type Sample } from './meter'
import { nextTick, shallowRef } from 'vue'
import { supportedFormats } from './frames'
import { audioPlayer, type DirectOffer, type DirectKind } from './direct'
import { receiveFrames, type Feedback } from './receiver'
export { matchesSurface } from './receiver'
export type Transport = DirectKind | 'auto'
export const transportKey = 'ariadne.browser.transport'
function preference(): Transport {
  try {
    const name = localStorage.getItem(transportKey)
    if (name === 'websocket' || name === 'webtransport') return name
  } catch {
    /* private browsing */
  }
  return 'auto'
}

type Send = (name: string, options: Record<string, unknown>) => boolean
export function loopback(host: string) {
  return /^(localhost|127(?:\.\d+){3}|\[::1\])$/i.test(host)
}

// Sample the display clock once, outside the playback loop.
function displayRate() {
  if (typeof requestAnimationFrame === 'undefined') return Promise.resolve(60)
  return new Promise<number>((resolve) => {
    let previous = 0,
      fast = 0,
      count = 0
    const timer = setTimeout(() => resolve(fast > 0 || count < 7 ? 120 : 60), 350)
    function sample(t: number) {
      if (previous && t > previous && t - previous < 10.5) fast++
      previous = t
      if (++count < 15 && fast < 2) requestAnimationFrame(sample)
      else {
        clearTimeout(timer)
        resolve(fast > 0 ? 120 : 60)
      }
    }
    requestAnimationFrame(sample)
  })
}
export function tabMedia(send: Send, endpoint: () => { url: string; protocols: string[] }) {
  const preferred = shallowRef<Transport>(preference())
  const direct = shallowRef<DirectKind>()
  const active = shallowRef<Exclude<Transport, 'auto'> | ''>('')
  let meter = new StreamMeter()
  const stats = shallowRef<Sample>()
  function sampleStats() {
    if (worker) worker.postMessage('stats', [])
    else stats.value = meter.sample()
  }
  function jpegBytes(bytes: number) {
    if (!direct.value) meter.video += bytes
  }
  function jpegDrawn(width: number, height: number) {
    if (!direct.value) meter.present(width, height, meter.sequence + 1, 'jpeg')
  }
  let player: ReturnType<typeof audioPlayer> | undefined
  let attempts: DirectKind[] = []
  let attempt = 0
  let baseline = false
  let rate: Promise<number> | undefined
  const surfaceKey = shallowRef(0)
  let mainThread = false,
    software = false
  let worker: Worker | undefined
  const size = shallowRef<{ width: number; height: number }>()
  const muted = shallowRef(true)
  const playing = shallowRef(false)
  const canvas = shallowRef<HTMLCanvasElement | null>(null)

  let closeFrames: (() => void) | undefined
  const fallback = shallowRef(false)
  let generation = 0
  let timeout: ReturnType<typeof setTimeout> | undefined
  function close() {
    attempt++
    meter = new StreamMeter()
    stats.value = undefined
    if (worker) {
      worker.terminate()
      worker = undefined
      surfaceKey.value++
    }
    direct.value = undefined
    player?.close()
    player = undefined
    active.value = ''
    closeFrames?.()
    closeFrames = undefined
    clearTimeout(timeout)
    size.value = undefined
    playing.value = false
    fallback.value = false
  }
  function toggleSound() {
    muted.value = !muted.value
    worker?.postMessage(muted.value, [])
    if (muted.value) player?.close()
    else player?.enable()
  }
  function start(request: number) {
    generation = request
    attempts = []
    baseline = false
    if (
      typeof VideoDecoder !== 'undefined' &&
      typeof AudioDecoder !== 'undefined' &&
      typeof AudioContext !== 'undefined' &&
      typeof createImageBitmap !== 'undefined'
    ) {
      if (
        typeof WebTransport !== 'undefined' &&
        (preferred.value === 'auto' || preferred.value === 'webtransport')
      )
        attempts.push('webtransport')
      if (preferred.value === 'auto' || preferred.value === 'websocket') attempts.push('websocket')
    }
    nextTransport()
  }
  function nextTransport() {
    close()
    const kind = attempts.shift()
    if (!kind) {
      fallback.value = true
      if (typeof VideoDecoder !== 'undefined') send('watch', { request: generation, delta: true })
      return
    }
    direct.value = kind
    timeout = setTimeout(nextTransport, 4000)
    const id = attempt
    void Promise.all([
      baseline ? Promise.resolve([]) : supportedFormats(),
      (rate ??= displayRate()),
    ]).then(([codecs, fps]) => {
      if (attempt !== id) return
      send('mediaOffer', {
        request: generation,
        text: kind,
        delta: typeof OffscreenCanvas !== 'undefined',
        codecs,
        local: loopback(location.hostname),
        fps,
      })
    })
  }
  async function offer(description: DirectOffer) {
    const kind = direct.value
    if (!kind || kind !== description.transport || player) return
    if (!description.ticket) return nextTransport()
    const id = attempt
    const config = { description, ...endpoint(), software }
    clearTimeout(timeout)
    timeout = setTimeout(nextTransport, kind === 'webtransport' ? 2500 : 4000)
    const sound = (player = audioPlayer(() => {
      if (id === attempt) nextTransport()
    }))
    const notify = (message: Feedback) => {
      if (id !== attempt) return
      switch (message.type) {
        case 'stats':
          stats.value = message.sample
          break
        case 'size':
          size.value = { width: message.width, height: message.height }
          // Capture has started. The first keyframe can take longer
          // than the connection timeout on a slow uplink.
          if (kind === 'websocket' && !playing.value) {
            clearTimeout(timeout)
            timeout = setTimeout(nextTransport, 30000)
          }
          break
        case 'audio':
          try {
            sound.receive(message.packet)
          } catch {
            nextTransport()
          }
          break
        case 'connected':
          clearTimeout(timeout)
          timeout = setTimeout(nextTransport, 9000)
          break
        case 'playing':
          clearTimeout(timeout)
          playing.value = true
          active.value = kind
          send('mediaReady', { request: generation })
          if (!muted.value) sound.enable()
          break
        case 'failed':
          if (message.codec && !software) {
            software = true
            attempts.unshift(kind)
          } else if (!baseline && message.codec && message.codec !== 'avc') {
            baseline = true
            attempts.unshift(kind)
          }
          nextTransport()
      }
    }
    await nextTick()
    if (id !== attempt) return
    const out = canvas.value
    if (!out) return nextTransport()
    if (
      !mainThread &&
      typeof Worker !== 'undefined' &&
      typeof out.transferControlToOffscreen === 'function'
    ) {
      const failed = () => {
        if (id !== attempt) return
        mainThread = true
        attempts.unshift(kind)
        nextTransport()
      }
      try {
        worker = new Worker(new URL('./media-worker.ts', import.meta.url), { type: 'module' })
        worker.addEventListener('error', failed)
        worker.addEventListener('message', ({ data }: MessageEvent<Feedback>) => notify(data))
        const surface = out.transferControlToOffscreen()
        worker.postMessage({ ...config, canvas: surface }, [surface])
        worker.postMessage(muted.value, [])
      } catch {
        failed()
      }
    } else closeFrames = receiveFrames(config, out, notify, meter)
  }
  return {
    stats,
    sampleStats,
    jpegBytes,
    jpegDrawn,
    size,
    playing,
    muted,
    fallback,
    close,
    start,
    canvas,
    surfaceKey,
    offer,
    toggleSound,
    direct,
    preferred,
    active,
  }
}
