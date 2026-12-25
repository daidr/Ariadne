// oxlint-disable-next-line no-unused-vars -- evaluated in the isolated media world
async function sendDirect(
  streamId,
  width,
  height,
  local,
  captureTab,
  frames,
  address,
  secret,
  codecs,
  fps,
  recapture,
) {
  if (!isSecureContext || !navigator.mediaDevices?.getUserMedia || !globalThis.AudioEncoder)
    throw Error('WebCodecs capture unavailable')
  let stream,
    encoder,
    reader,
    closed = false
  const channel = new WebSocket(address)
  await new Promise((resolve, reject) => {
    channel.addEventListener(
      'open',
      () => {
        channel.send(secret)
        resolve()
      },
      { once: true },
    )
    channel.addEventListener('error', () => reject(Error('Media socket unavailable')), {
      once: true,
    })
  })
  channel.addEventListener('close', close, { once: true })
  function close() {
    if (closed) return
    closed = true
    removeEventListener('pagehide', close)
    channel.close()
    reader?.cancel().catch(() => {})
    if (encoder && encoder.state !== 'closed') encoder.close()
    stream?.getTracks().forEach((t) => t.stop())
  }
  async function audio(track) {
    const source = new MediaStreamTrackProcessor({ track, maxBufferSize: 4 }).readable.getReader()
    reader = source
    for (;;) {
      const { value: data, done } = await source.read()
      if (done || closed || source !== reader) {
        data?.close()
        return
      }
      try {
        if (!encoder) {
          encoder = new AudioEncoder({
            error: close,
            output(chunk) {
              const packet = new Uint8Array(8 + chunk.byteLength)
              new DataView(packet.buffer).setFloat64(0, chunk.timestamp)
              chunk.copyTo(packet.subarray(8))
              if (!closed && channel.readyState === 1) channel.send(packet)
            },
          })
          encoder.configure({
            codec: 'opus',
            sampleRate: data.sampleRate,
            numberOfChannels: data.numberOfChannels,
            bitrate: 128000,
          })
        }
        if (encoder.encodeQueueSize < 5) encoder.encode(data)
      } finally {
        data.close()
      }
    }
  }
  // A resize can arrive while getUserMedia is still resolving.
  const surface = { width, height }
  channel.addEventListener('message', ({ data }) => {
    if (data[0] !== '{') return
    const size = JSON.parse(data)
    if (size.width === surface.width && size.height === surface.height) return
    surface.width = size.width
    surface.height = size.height
    channel.dispatchEvent(new Event('resize'))
  })
  async function start(id, w, h) {
    const { capture, captureSize } = captureTab(id, w, h, local, fps)
    stream = await capture
    if (closed) {
      stream.getTracks().forEach((t) => t.stop())
      throw Error('Capture closed')
    }
    const video = stream.getVideoTracks()[0],
      sound = stream.getAudioTracks()[0]
    if (!video || !sound) throw Error('Missing tab tracks')
    video.contentHint = 'detail'
    const current = stream
    const ended = () => {
      if (stream === current) close()
    }
    audio(sound).then(ended, ended)
    return { video, captureSize }
  }
  async function restart(w, h) {
    const previous = stream
    stream = undefined
    previous.getTracks().forEach((track) => track.stop())
    reader?.cancel().catch(() => {})
    reader = undefined
    for (let n = 0; n < 4; n++) {
      if (n) await new Promise((resolve) => setTimeout(resolve, 60))
      if (closed) break
      const id = await recapture()
      if (id && !closed) return start(id, w, h)
    }
    throw Error('Tab capture could not resize')
  }
  addEventListener('pagehide', close, { once: true })
  try {
    const tracks = await start(streamId, width, height)
    frames({ channel, fps, ...tracks, width, height, surface, restart, codecs: codecs ?? [] }).then(
      close,
      close,
    )
    return true
  } catch (err) {
    close()
    throw err
  }
}
