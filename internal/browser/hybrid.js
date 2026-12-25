// oxlint-disable-next-line no-unused-vars -- media.go injects this function into the offscreen capture document.
async function streamFrames(
  {
    channel,
    fps = 60,
    video,
    width,
    height,
    captureSize,
    surface: targetSize,
    restart,
    codecs = [],
  },
  reliable = false,
  stillDeltas = false,
) {
  const formats = {
    hevc: { codec: 'hev1.1.6.L153.B0', hevc: { format: 'annexb' } },
    av1: { codec: 'av01.0.13M.08' },
    avc: { codec: 'avc1.640034', avc: { format: 'annexb' } },
  }
  // Exhaust both AV1 paths before negotiating a different bitstream.
  const candidates = []
  if (codecs.includes('av1')) {
    candidates.push({ format: 'av1' }, { format: 'av1', software: true })
  }
  if (codecs.includes('hevc')) candidates.push({ format: 'hevc' })
  candidates.push({ format: 'avc' })
  let index = 0
  // Ordered transport. Each update is one JSON header followed by exactly "bytes"
  // binary bytes. Frames are dropped only BEFORE changing the shared reference.
  if (typeof MediaStreamTrackProcessor === 'undefined' || typeof VideoEncoder === 'undefined')
    throw Error('No WebCodecs')
  // Request changes only. A minimum frame rate would manufacture idle
  // frames, preventing the one-shot lossless refresh.
  await video.applyConstraints({ ...captureSize, frameRate: { min: 0, ideal: fps, max: fps } })
  if (channel.readyState > 1) return
  let reader = new MediaStreamTrackProcessor({
    track: video,
    maxBufferSize: 1,
  }).readable.getReader()
  let closed = false,
    processing = false,
    pending,
    last,
    settle,
    watchdog,
    invalidSurface,
    idleEncoder,
    encoder
  let w = 0,
    h = 0,
    seq = 0,
    ack = 0,
    recover = false
  let finish
  const done = new Promise((resolve) => {
    finish = resolve
  })
  const stop = () => {
    closed = true
    finish()
  }

  const png = location.protocol === 'chrome-extension:' ? new Worker('atlas.js') : undefined
  let stillSeq = 0
  async function compressPNG(source, base) {
    if (!png) {
      const surface = new OffscreenCanvas(w, h)
      surface.getContext('2d', { alpha: false }).drawImage(source, 0, 0)
      const bytes = await (await surface.convertToBlob({ type: 'image/png' })).arrayBuffer()
      return { bytes, rects: [[0, 0, w, h, 0, 0]] }
    }
    const image = source.clone()
    return new Promise((resolve, reject) => {
      png.addEventListener(
        'message',
        ({ data }) => (data ? resolve(data) : reject(Error('PNG encode failed'))),
        { once: true },
      )
      png.postMessage({ image, base }, [image])
    })
  }
  png?.addEventListener('error', stop)
  // Pace from cumulative feedback and preserve inter-frame dependencies.
  const inflight = new Map()
  let bytesPending = 0,
    rtt = 12,
    rate = fps,
    changed = 0,
    recovery = 0
  let referenceWidth = width,
    referenceHeight = height
  let warmup = performance.now() + 250
  let warmupTimer
  let resizeTimer,
    resizing = false
  function resize() {
    clearTimeout(resizeTimer)
    if (!targetSize || resizing || (targetSize.width === width && targetSize.height === height))
      return
    clearTimeout(invalidSurface)
    invalidSurface = undefined
    // Chrome fixes the source aspect ratio when tabCapture starts. Coalesce
    // drag events and replace only the local tracks, retaining both lanes.
    resizeTimer = setTimeout(() => {
      resizing = true
      reader.cancel().catch(stop)
    }, 140)
  }
  channel.addEventListener('resize', resize)
  resize()
  let lastAckTime = 0
  function deadline() {
    clearTimeout(watchdog)
    if (!seq) watchdog = setTimeout(stop, 3500)
    else if (inflight.size) {
      const oldest = inflight.values().next().value
      // WebSocket cannot skip a queued frame. Sending a new keyframe behind
      // it only grows the queue. Allow 4 s plus transfer at ~4 Mbps, bounded
      // even for a stalled peer. Start after the previous frame's ACK.
      if (reliable) {
        const budget = Math.min(30000, 4000 + oldest.size / 512)
        const due = Math.max(oldest.time, lastAckTime) + budget
        watchdog = setTimeout(stop, Math.max(1, due - performance.now()))
        return
      }
      watchdog = setTimeout(
        () => {
          if (!last || ++recovery > 3) return stop()
          inflight.clear()
          bytesPending = 0
          recover = true
          pump()
        },
        Math.max(1, oldest.time + Math.min(2200, Math.max(650, rtt * 5)) - performance.now()),
      )
    }
  }
  const active = () => !closed
  const writable = () =>
    active() &&
    !warmupTimer &&
    inflight.size < Math.min(8, Math.max(3, Math.ceil((rate * rtt) / 1000) + 2)) &&
    bytesPending < 4194304
  channel.addEventListener('close', stop)
  channel.addEventListener('error', stop)
  channel.addEventListener('message', ({ data }) => {
    if (data[0] === '{') return
    const n = Number(data)
    if (!Number.isSafeInteger(n) || n > seq || n <= ack) return stop()
    ack = n
    const now = performance.now(),
      sent = inflight.get(n)
    lastAckTime = now
    if (sent) {
      recovery = 0
      rtt += 0.15 * (now - sent.time - rtt)
      if (now - changed > 1800) {
        const target = rtt > 125 ? 30 : rtt > 55 ? 60 : rtt < 28 ? fps : rate
        if (rate !== target) {
          rate = target
          changed = now
          video
            .applyConstraints({ ...captureSize, frameRate: { min: 0, ideal: rate, max: rate } })
            .catch(() => {})
        }
      }
    }
    for (const [id, entry] of inflight) {
      if (id > n) break
      bytesPending -= entry.size
      inflight.delete(id)
    }
    deadline()
    pump()
  })
  deadline()
  async function send(meta, bytes) {
    if (closed) return
    if (bytes.length > 36 * 1024 * 1024) throw Error('Oversize update')
    // Only a video keyframe starts a new QUIC group. A still PNG
    // improves the displayed image but cannot seed the video decoder.
    const independent = meta.kind === 'key' && meta.box[2] === w && meta.box[3] === h
    // A new QUIC group can cancel an unacknowledged still.
    if (independent && stillSeq > ack) stillSeq = 0
    const time = performance.now()
    inflight.set(++seq, { time, size: bytes.length })
    bytesPending += bytes.length
    const surface = independent ? { width: referenceWidth, height: referenceHeight } : undefined
    channel.send(JSON.stringify({ ...meta, w, h, seq, bytes: bytes.length, independent, surface }))
    channel.send(bytes)
    deadline()
  }
  // Encode a still in the background. Never stall the next video frame
  // behind a PNG readback or let a late result overwrite newer content.
  let refining = false
  function scheduleStill() {
    clearTimeout(settle)
    settle = setTimeout(async () => {
      if (closed || !last || pending || recover || resizing) return
      if (refining || !writable()) return scheduleStill()
      const source = last
      if (stillDeltas) void prepareRegion(source)
      const base = stillDeltas ? (stillSeq <= ack ? stillSeq : 0) : undefined
      refining = true
      let commit = false
      try {
        const { bytes, rects } = await compressPNG(source, base)
        if (closed || source !== last || pending || recover || resizing) return
        if (!writable()) return scheduleStill()
        const meta = rects.length ? { kind: 'png', rects, base } : { kind: 'restore', base }
        await send(meta, new Uint8Array(bytes))
        if (stillDeltas) {
          resetRegion()
          stillSeq = seq
          commit = true
        }
      } catch {
        stop()
      } finally {
        if (!closed) png?.postMessage({ commit }, [])
        refining = false
      }
    }, 1000)
  }
  let retryHardwareAt = 0
  let retryDelay = 5000
  // A cold AV1 device on Windows can take seconds to return its first
  // picture. Use software AV1 until the device is ready so the receiver
  // keeps one decoder from the first frame, even on a cold start.
  // Each session has its own reference and at most one outstanding encode.
  function session(format, software, cw = w, ch = h, quantized = false) {
    let resolveFrame
    let count = 0
    let warm = false
    const codec = new VideoEncoder({
      output: (chunk) => resolveFrame?.(chunk),
      error: () => resolveFrame?.(),
    })
    const close = () => {
      resolveFrame?.()
      if (codec.state !== 'closed') codec.close()
    }
    try {
      codec.configure({
        ...formats[format],
        width: cw,
        height: ch,
        hardwareAcceleration: software ? 'prefer-software' : 'prefer-hardware',
        latencyMode: 'realtime',
        // Let capture pace frames. Some hardware rejects a fixed 60 Hz above 1080p.
        ...(quantized
          ? { bitrateMode: 'quantizer' }
          : {
              bitrate: Math.max(
                4000000,
                Math.min(48000000, w * h * (software ? 2.5 : format === 'avc' ? 1.8 : 6)),
              ),
            }),
      })
    } catch (error) {
      close()
      throw error
    }
    async function compress(frame, forceKey) {
      const result = new Promise((resolve) => {
        resolveFrame = resolve
      })
      const cold = !warm && format === 'av1' && !software
      // A late warm-up output must never resolve a later frame's promise.
      const timer = setTimeout(close, cold ? 3000 : 350)
      try {
        // Reliable WebSocket frames cannot overtake each other. Only QUIC
        // needs periodic independent groups to supersede a blocked stream.
        codec.encode(frame, {
          ...(quantized ? { av1: { quantizer: 28 } } : {}),
          keyFrame: forceKey || !count || (!reliable && count % (fps * 2) === 0),
        })
        count++
        warm = true
        return await result
      } catch {
        return undefined
      } finally {
        clearTimeout(timer)
        resolveFrame = undefined
      }
    }
    function resetReference() {
      count = 0
    }
    return { close, compress, format, resetReference }
  }
  let bootstrap, warming
  function releaseEncoder() {
    closeRegion()
    clearTimeout(idleEncoder)
    bootstrap?.close()
    bootstrap = undefined
    warming = undefined
    encoder?.close()
    encoder = undefined
  }
  function finishBootstrap() {
    bootstrap.close()
    bootstrap = undefined
    // The AV1 warm-up picture never reached the decoder.
    encoder.resetReference()
  }
  async function encodeWithBootstrap(frame, forceKey) {
    if (!encoder) {
      const { format, software } = candidates[index]
      encoder = session(format, software || !!retryHardwareAt)
      if (format === 'av1' && !software) {
        const startup = encoder.compress(frame, true)
        // Avoid starting a second encoder when the device is already warm.
        let timer
        const slow = new Promise((resolve) => {
          timer = setTimeout(() => resolve(true), 16)
        })
        const delayed = await Promise.race([startup.then(() => false), slow])
        clearTimeout(timer)
        if (closed || !delayed) return startup
        try {
          bootstrap = session('av1', true)
        } catch {
          return startup
        }
        warming = startup
        startup.then(() => {
          if (warming !== startup) return
          warming = undefined
          if (!processing && bootstrap) finishBootstrap()
        })
      }
    }
    if (bootstrap && warming) {
      const start = warming
      const chunk = await bootstrap.compress(frame, forceKey)
      if (chunk) return chunk
      await start
      warming = undefined
    }
    if (bootstrap) finishBootstrap()
    return encoder?.compress(frame, forceKey)
  }
  async function encode(frame, forceKey) {
    let chunk
    clearTimeout(idleEncoder)
    if (retryHardwareAt && performance.now() >= retryHardwareAt && !encoder) {
      retryHardwareAt = 0
      index = 0
    }
    // Capability probes do not guarantee a usable device for this size.
    while (active()) {
      chunk = await encodeWithBootstrap(frame, forceKey).catch(() => undefined)
      if (chunk || index === candidates.length - 1) break
      releaseEncoder()
      index++
    }
    if (!chunk && !closed) {
      releaseEncoder()
      retryHardwareAt = performance.now() + retryDelay
      retryDelay = Math.min(retryDelay * 2, 60000)
      chunk = await encodeWithBootstrap(frame, true)
    } else if (!retryHardwareAt) {
      retryDelay = 5000
    }
    if (closed) return
    if (!chunk) throw Error('No video encoder')
    // Keep a healthy encoder warm while watched. Retry failed hardware on idle.
    if (retryHardwareAt) idleEncoder = setTimeout(releaseEncoder, 10000)
    await sendVideo(chunk, (bootstrap ?? encoder).format, [0, 0, w, h])
    scheduleStill()
  }
  async function sendVideo(chunk, codec, box) {
    const bytes = new Uint8Array(chunk.byteLength)
    chunk.copyTo(bytes)
    await send({ kind: chunk.type, box, codec }, bytes)
  }
  // One prewarmed regional encoder per surface. Moving a crop changes only
  // its origin. Switching size on demand would stall the first interaction.
  let local, region, previous
  let needsKey = false
  let lag = 0
  function resetRegion() {
    lag = 0
    region = previous = undefined
  }
  function closeRegion() {
    resetRegion()
    local?.codec?.close()
    local = undefined
  }
  function cropFrame(frame, [x, y]) {
    const { cw, ch } = local
    return new VideoFrame(frame, {
      visibleRect: {
        x: x + frame.visibleRect.x,
        y: y + frame.visibleRect.y,
        width: cw,
        height: ch,
      },
      displayWidth: cw,
      displayHeight: ch,
    })
  }
  function canCompare(frame) {
    return (
      frame.format === 'I420' &&
      frame.visibleRect.width === w &&
      frame.visibleRect.height === h &&
      !frame.rotation &&
      !frame.flip
    )
  }
  async function prepareRegion(source) {
    if (local || encoder?.format !== 'av1' || !canCompare(source)) return
    // Keep the coded area under 1/8 of the screen and 256 Ki pixels.
    // A horizontal strip covers text edits and short UI animations.
    const limit = Math.min(262144, (w * h) / 8)
    const ch = h >= 720 ? 192 : 128
    const cw = Math.floor(Math.min(w, limit / ch) / 64) * 64
    if (cw < 128 || ch > h) return
    const slot = { cw, ch, ready: false }
    local = slot
    let crop
    try {
      crop = cropFrame(source, [0, 0])
      const bytes = await (await fetch('difference.wasm')).arrayBuffer()
      const { instance } = await WebAssembly.instantiate(bytes)
      if (slot !== local) return
      const { memory, __heap_base, difference } = instance.exports
      // The padded I420 strides allow word comparisons even on odd chroma widths.
      const stride = Math.ceil(w / 8) * 8
      const pixels = stride * h
      const size = pixels * 1.5
      const offset = Number(__heap_base)
      const extra = offset + 2 * size - memory.buffer.byteLength
      if (extra > 0) memory.grow(Math.ceil(extra / 65536))
      slot.frames = [0, 1].map((i) => new Uint8Array(memory.buffer, offset + i * size, size))
      slot.layout = [
        { offset: 0, stride },
        { offset: pixels, stride: stride / 2 },
        { offset: pixels * 1.25, stride: stride / 2 },
      ]
      slot.compare = (a, b) => {
        const ptr = difference(a.byteOffset, b.byteOffset, w, h, limit)
        if (ptr) return new Uint32Array(memory.buffer, ptr, 4)
      }
      // Probe the real encoder. A driver may reject constant quantization
      // even if the configuration probe succeeded. Never block a live frame.
      for (const quantized of [true, false]) {
        if (slot !== local) return
        try {
          slot.codec = session('av1', false, cw, ch, quantized)
          const first = await slot.codec.compress(crop, true)
          if (first && slot === local) {
            slot.ready = true
            return
          }
        } catch {
          /* Try the ordinary rate control once. */
        }
        slot.codec?.close()
      }
    } catch {
      // SIMD or a second encoder may be unavailable. Keep full-frame video.
    } finally {
      crop?.close()
      if (!slot.ready && local === slot) local = { ready: false }
    }
  }
  function cropBox(bounds, cw, ch) {
    if (!bounds) return
    const [left, top, right, bottom] = bounds
    if (!right) return null
    const edge = Math.min(w, right)
    if (edge - left > cw || bottom - top > ch) return
    if (
      region &&
      left >= region[0] &&
      top >= region[1] &&
      edge <= region[0] + cw &&
      bottom <= region[1] + ch
    )
      return region
    // Prefer stable tile boundaries, but keep both old and new pixels in
    // view, including right/bottom edges on non-multiple-of-64 viewports.
    const x = Math.min(w - cw, Math.max(edge - cw, Math.floor(left / 64) * 64))
    const y = Math.min(h - ch, Math.max(bottom - ch, Math.floor(top / 64) * 64))
    return [x, y, cw, ch]
  }
  async function localVideo(frame, before) {
    if (!canCompare(frame) || !canCompare(before)) return
    for (const k of ['matrix', 'transfer', 'primaries', 'fullRange'])
      if (before.colorSpace[k] !== frame.colorSpace[k]) return
    const { frames, layout, compare, cw, ch, codec } = local
    const a = previous ?? frames[0]
    const b = a === frames[0] ? frames[1] : frames[0]
    // Copy straight into the SIMD buffers. Keep the last transmitted
    // reference when a capture is identical or was dropped before encoding.
    if (!previous) await before.copyTo(a, { layout })
    await frame.copyTo(b, { layout })
    if (closed || recover) return
    const box = cropBox(compare(a, b), cw, ch)
    if (!box) return box
    const crop = cropFrame(frame, box)
    try {
      const chunk = await codec.compress(crop, !region)
      if (!chunk || closed) {
        codec.close()
        if (!closed) local = { ready: false }
        return
      }
      previous = b
      region = box
      return chunk
    } finally {
      crop.close()
    }
  }
  async function update(frame, forceKey) {
    if (
      w !== frame.displayWidth ||
      h !== frame.displayHeight ||
      referenceWidth !== width ||
      referenceHeight !== height
    ) {
      referenceWidth = width
      referenceHeight = height
      needsKey = false
      stillSeq = 0
      w = frame.displayWidth
      h = frame.displayHeight
      releaseEncoder()
    }
    clearTimeout(settle)
    const start = performance.now()
    const before = last
    last = frame.clone()
    let chunk
    if (
      lag < 3 &&
      !forceKey &&
      stillSeq &&
      stillSeq <= ack &&
      (seq === stillSeq || region) &&
      local?.ready
    ) {
      chunk = await localVideo(frame, before).catch(() => undefined)
    }
    before?.close()
    if (closed) return
    if (chunk === null) {
      if (region) scheduleStill()
      return
    }
    if (chunk) {
      await sendVideo(chunk, 'av1', region)
      // Accumulate missed frame time only while another capture waits.
      // Small fluctuations around the budget must not trigger a codec swap.
      const cost = ((performance.now() - start) * rate) / 1000
      lag = pending ? Math.max(0, lag + Math.min(1, cost - 1)) : 0
      needsKey = true
      scheduleStill()
      return
    }
    if (region) resetRegion()
    // A crop is a keyframe for its region only. Restart the decoder with
    // a full picture on any handoff, including a failed or cancelled crop.
    await encode(frame, forceKey || needsKey)
    needsKey = false
  }
  async function pump() {
    if (processing || !writable()) return
    processing = true
    try {
      while (writable() && (pending || recover)) {
        // A stalled QUIC group can only be superseded by a fresh keyframe.
        const frame = pending ?? last.clone()
        pending = undefined
        const forceKey = recover
        recover = false
        try {
          await update(frame, forceKey)
        } finally {
          frame.close()
        }
      }
    } catch {
      stop()
    } finally {
      processing = false
      if (bootstrap && !warming) finishBootstrap()
    }
  }
  async function read() {
    while (active()) {
      const { value: frame, done: ended } = await reader.read()
      if (ended) {
        if (!resizing || closed) break
        clearTimeout(warmupTimer)
        warmupTimer = undefined
        pending?.close()
        pending = undefined
        width = targetSize.width
        height = targetSize.height
        ;({ video, captureSize } = await restart(width, height))
        if (closed) break
        await video.applyConstraints({
          ...captureSize,
          frameRate: { min: 0, ideal: rate, max: rate },
        })
        reader = new MediaStreamTrackProcessor({
          track: video,
          maxBufferSize: 1,
        }).readable.getReader()
        warmup = performance.now() + 250
        resizing = false
        resize()
        continue
      }
      if (targetSize && (targetSize.width !== width || targetSize.height !== height)) {
        frame.close()
        continue
      }
      const x = frame.displayWidth,
        y = frame.displayHeight
      if (
        closed ||
        x < width - 1 ||
        y < height - 1 ||
        x % 2 ||
        y % 2 ||
        Math.abs(x * height - y * width) > 2 * (width + height)
      ) {
        frame.close()
        // Chrome can report a smaller transient frame while resizing.
        // Keep the last correct image, but fall back if capture stays invalid.
        if (seq > 0) invalidSurface ??= setTimeout(stop, 1000)
        continue
      }
      clearTimeout(invalidSurface)
      invalidSurface = undefined
      pending?.close()
      pending = frame
      // Prefer the requested density during startup, but keep the latest
      // valid frame. A static tab may never produce another one at min: 0.
      const remaining = warmup - performance.now()
      if (remaining > 0 && x < captureSize.width.max - 2) {
        warmupTimer ??= setTimeout(() => {
          warmupTimer = undefined
          pump()
        }, remaining)
        continue
      }
      if (warmupTimer) {
        clearTimeout(warmupTimer)
        warmupTimer = undefined
      }
      pump()
    }
    stop()
  }
  try {
    read().catch(stop)
    await done
  } finally {
    closed = true
    channel.removeEventListener('resize', resize)
    clearTimeout(resizeTimer)
    clearTimeout(warmupTimer)
    clearTimeout(settle)
    clearTimeout(watchdog)
    clearTimeout(invalidSurface)
    releaseEncoder()
    pending?.close()
    last?.close()
    png?.terminate()
    reader.cancel().catch(() => {})
    channel.close()
  }
}
