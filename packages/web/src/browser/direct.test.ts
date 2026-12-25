import { afterEach, expect, test, vi } from 'vitest'
import { records } from './direct'
import { frameHeader, supportedFormats } from './frames'
import { tabMedia } from './media'

afterEach(() => {
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

test('media records can straddle reads or share a read', () => {
  const received: number[][] = []
  const parse = records((kind, bytes) => received.push([kind, ...bytes]))
  parse(Uint8Array.of(0, 0))
  parse(Uint8Array.of(0, 3, 118))
  parse(Uint8Array.of(1, 2, 0, 0, 0, 2, 97, 3))
  expect(received).toEqual([
    [118, 1, 2],
    [97, 3],
  ])
  for (const size of [0, 1, 65538, 0xffffffff]) {
    const header = new DataView(new ArrayBuffer(4))
    header.setUint32(0, size)
    expect(() => records(vi.fn())(new Uint8Array(header.buffer))).toThrow()
  }
})

test('limit video formats to known codecs and probe the actual decoder mode', async () => {
  const frame = { w: 32, h: 32, seq: 1, bytes: 8, box: [0, 0, 32, 32], kind: 'key' }
  for (const codec of ['avc', 'hevc', 'av1']) {
    expect(frameHeader(JSON.stringify({ ...frame, codec }), 1, 0, 0)).toMatchObject({ codec })
  }
  for (const codec of ['vp99', 'toString', [], null])
    expect(() => frameHeader(JSON.stringify({ ...frame, codec }), 1, 0, 0)).toThrow()
  vi.stubGlobal('VideoDecoder', {
    isConfigSupported(config: VideoDecoderConfig) {
      if (config.codec.startsWith('hev')) throw Error('no HEVC')
      return {
        supported:
          config.codec.startsWith('av01') && config.hardwareAcceleration === 'prefer-software',
      }
    },
  })
  expect(await supportedFormats()).toEqual(['av1'])
})

test('drop stale probes, try WebSocket after WebTransport failure and stop on close', async () => {
  vi.useFakeTimers()
  for (const key of ['WebTransport', 'AudioDecoder', 'AudioContext', 'createImageBitmap'])
    vi.stubGlobal(key, vi.fn())
  vi.stubGlobal('VideoDecoder', { isConfigSupported: async () => ({ supported: true }) })
  vi.stubGlobal('location', { hostname: 'localhost' })
  const send = vi.fn(() => true)
  const media = tabMedia(send, () => ({ url: '', protocols: [] }))
  media.preferred.value = 'auto'
  media.start(1)
  media.start(2)
  await vi.advanceTimersByTimeAsync(1)
  expect(send).toHaveBeenCalledTimes(1)
  expect(send).toHaveBeenLastCalledWith(
    'mediaOffer',
    expect.objectContaining({ request: 2, text: 'webtransport' }),
  )
  media.offer({ transport: 'webtransport' })
  await vi.advanceTimersByTimeAsync(1)
  expect(send).toHaveBeenLastCalledWith(
    'mediaOffer',
    expect.objectContaining({ request: 2, text: 'websocket' }),
  )
  media.close()
  await vi.advanceTimersByTimeAsync(12000)
  expect(send).toHaveBeenCalledTimes(2)
})
