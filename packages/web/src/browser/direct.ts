import type { FrameChannel } from './frames'

export type DirectKind = 'webtransport' | 'websocket'
export interface DirectOffer {
  transport: DirectKind
  ticket?: string
  port?: number
  pin?: string
}

// Stream reads are not message boundaries. Cap allocations before copying
// payload bytes and handle both fragmented and coalesced transport records.
export function records(
  consume: (kind: number, bytes: Uint8Array<ArrayBuffer>) => void,
  limit = 65537,
) {
  const prefix = new Uint8Array(4)
  let packet: Uint8Array<ArrayBuffer> | undefined
  let used = 0
  return (chunk: Uint8Array) => {
    for (let pos = 0; pos < chunk.length;) {
      const target = packet ?? prefix
      const n = Math.min(target.length - used, chunk.length - pos)
      target.set(chunk.subarray(pos, pos + n), used)
      pos += n
      used += n
      if (used !== target.length) continue
      used = 0
      if (packet) {
        consume(packet[0]!, packet.subarray(1))
        packet = undefined
      } else {
        const size = new DataView(prefix.buffer).getUint32(0)
        if (size < 2 || size > limit) throw Error('Invalid media record')
        packet = new Uint8Array(size)
      }
    }
  }
}

// Opus packets are timestamped in microseconds. Keep a small jitter buffer,
// rebase on discontinuity and discard stale audio instead of accumulating lag.
export function audioPlayer(failed: () => void) {
  let context: AudioContext | undefined, decoder: AudioDecoder | undefined
  let offset = 0,
    next = 0
  function close() {
    if (decoder && decoder.state !== 'closed') decoder.close()
    decoder = undefined
    if (context) void context.close().catch(() => {})
    context = undefined
    next = offset = 0
  }
  function enable() {
    if (context) return
    const ctx = (context = new AudioContext({ latencyHint: 'interactive' }))
    void ctx.resume().catch(() => {
      if (context === ctx) failed()
    })
    decoder = new AudioDecoder({
      error: () => {
        if (context === ctx) failed()
      },
      output(frame) {
        try {
          if (context !== ctx || ctx.state !== 'running') return
          const now = ctx.currentTime,
            stamp = frame.timestamp / 1e6
          if (next > now + 0.2) return
          if (!next || stamp + offset < now - 0.04 || stamp + offset > now + 0.2)
            offset = now + 0.04 - stamp
          const at = Math.max(next, now, stamp + offset)
          const buffer = ctx.createBuffer(
            frame.numberOfChannels,
            frame.numberOfFrames,
            frame.sampleRate,
          )
          for (let i = 0; i < frame.numberOfChannels; i++)
            frame.copyTo(buffer.getChannelData(i), { planeIndex: i, format: 'f32-planar' })
          const source = ctx.createBufferSource()
          source.buffer = buffer
          source.connect(ctx.destination)
          source.start(at)
          next = at + buffer.duration
        } finally {
          frame.close()
        }
      },
    })
    decoder.configure({ codec: 'opus', sampleRate: 48000, numberOfChannels: 2 })
  }
  function receive(bytes: Uint8Array<ArrayBuffer>) {
    if (!decoder || decoder.decodeQueueSize > 6) return
    const timestamp = new DataView(bytes.buffer, bytes.byteOffset, bytes.length).getFloat64(0)
    if (!Number.isSafeInteger(timestamp) || bytes.length <= 8) throw Error('Invalid audio packet')
    decoder.decode(new EncodedAudioChunk({ type: 'key', timestamp, data: bytes.subarray(8) }))
  }
  return { receive, enable, close }
}

export function directChannel(
  offer: DirectOffer,
  url: string,
  protocols: string[],
  size: (width: number, height: number) => void,
  audio: (packet: Uint8Array<ArrayBuffer>) => void,
  connected: () => void,
) {
  const abort = new AbortController()
  const text = new TextDecoder()
  let acknowledge: ((bytes: Uint8Array<ArrayBuffer>) => void) | undefined
  function close() {
    if (abort.signal.aborted) return
    abort.abort()
    channel.dispatchEvent(new Event('close'))
  }
  const channel: FrameChannel = Object.assign(new EventTarget(), {
    binaryType: 'arraybuffer' as const,
    close,
    send(seq: string) {
      if (!acknowledge) throw Error('No media stream')
      const packet = new Uint8Array(4)
      new DataView(packet.buffer).setUint32(0, Number(seq))
      acknowledge(packet)
    },
  })
  let newest = 0
  let ready: () => void
  const metadata = new Promise<void>((resolve) => {
    ready = resolve
  })
  abort.signal.addEventListener('abort', () => ready(), { once: true })
  function lane(kind: 'a' | 'v', group = false) {
    let first = 0
    const parse = records(
      (tag, bytes) => {
        if (abort.signal.aborted) return
        const label = String.fromCharCode(tag)
        if (kind === 'a' && label === 'a') return audio(bytes)
        if (kind !== 'v') throw Error('Unexpected media record')
        if (!group && label === 's') {
          const { width, height } = JSON.parse(text.decode(bytes))
          if (
            !Number.isInteger(width) ||
            !Number.isInteger(height) ||
            width < 1 ||
            height < 1 ||
            width > 4096 ||
            height > 2400
          )
            throw Error('Invalid surface')
          size(width, height)
          ready()
          return
        }
        if (label !== 'h' && label !== 'v') throw Error('Invalid video record')
        if (label === 'h' && bytes.length > 8192) throw Error('Large header')
        const data = label === 'h' ? text.decode(bytes) : bytes
        if (group) {
          if (!first) {
            if (typeof data !== 'string') throw Error('Missing group header')
            const head = JSON.parse(data)
            if (!head.independent || !Number.isSafeInteger(head.seq) || head.seq < 1)
              throw Error('Invalid group')
            first = head.seq
            if (first > newest) {
              newest = first
              channel.dispatchEvent(new Event('group'))
            }
          }
          if (first !== newest) return
        }
        channel.dispatchEvent(new MessageEvent('message', { data }))
      },
      kind === 'v' ? (36 << 20) + 1 : 65537,
    )
    return (chunk: Uint8Array) => {
      try {
        parse(chunk)
      } catch {
        close()
      }
    }
  }
  const hello = (kind: string) => new TextEncoder().encode(kind + offer.ticket)
  async function open() {
    if (!offer.ticket || offer.ticket.length !== 32) throw Error('No media ticket')
    const lanes = ['v', 'a'] as const
    if (offer.transport === 'websocket') {
      let openCount = 0
      for (const kind of lanes) {
        const socket = new WebSocket(url, protocols)
        socket.binaryType = 'arraybuffer'
        const receive = lane(kind)
        socket.addEventListener('message', (e) => receive(new Uint8Array(e.data)))
        socket.addEventListener('close', close)
        socket.addEventListener('error', close)
        abort.signal.addEventListener('abort', () => socket.close(), { once: true })
        socket.addEventListener('open', () => {
          if (abort.signal.aborted) return
          if (socket.protocol !== 'ariadne.media') return close()
          if (kind === 'v') acknowledge = (b) => socket.send(b)
          socket.send(hello(kind))
          if (++openCount === 2) connected()
        })
      }
      return
    }
    if (!offer.pin || !offer.port) throw Error('No WebTransport endpoint')
    const pin = Uint8Array.from(atob(offer.pin), (c) => c.charCodeAt(0))
    const transport = new WebTransport(
      'https://' + location.hostname + ':' + offer.port + '/browser-media',
      {
        serverCertificateHashes: [{ algorithm: 'sha-256', value: pin }],
      },
    )
    abort.signal.addEventListener('abort', () => transport.close(), { once: true })
    void transport.closed.then(close, close)
    await transport.ready
    if (abort.signal.aborted) return
    connected()
    const groups = transport.incomingUnidirectionalStreams.getReader()
    async function consumeGroup(stream: ReadableStream<Uint8Array>) {
      const reader = stream.getReader(),
        receive = lane('v', true)
      try {
        while (!abort.signal.aborted) {
          const { done, value } = await reader.read()
          if (done) return
          receive(value)
        }
      } catch {
        /* A reset discards this group. The next starts at a full reference. */
      }
    }
    async function readGroups() {
      await metadata
      while (!abort.signal.aborted) {
        const { done, value } = await groups.read()
        if (done) return close()
        void consumeGroup(value)
      }
    }
    void readGroups().catch(close)
    await Promise.all(
      lanes.map(async (kind) => {
        const stream = await transport.createBidirectionalStream()
        const writer = stream.writable.getWriter()
        if (kind === 'v')
          acknowledge = (b) => {
            void writer.write(b).catch(close)
          }
        await writer.write(hello(kind))
        const reader = stream.readable.getReader(),
          receive = lane(kind)
        while (!abort.signal.aborted) {
          const { done, value } = await reader.read()
          if (done) return close()
          receive(value)
        }
      }),
    )
  }
  void open().catch(close)
  return channel
}
