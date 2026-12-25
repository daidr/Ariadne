import { expect, test, vi } from 'vitest'
import { frameHeader, frameReceiver, type FrameChannel } from './frames'

const key = { w: 2560, h: 1600, seq: 1, kind: 'key', box: [0, 0, 2560, 1600], bytes: 80 }
const patch = {
  w: 2560,
  h: 1600,
  seq: 2,
  kind: 'png',
  dx: 0,
  dy: 40,
  rects: [[0, 1560, 2560, 40, 0, 0]],
  bytes: 80,
}
test('allow a complete reference followed by scroll repair and partial video', () => {
  const first = { ...patch, seq: 1, dy: 0, rects: [[0, 0, 2560, 1600, 0, 0]] }
  expect(frameHeader(JSON.stringify(first), 1, 0, 0)).toEqual(first)
  expect(() => frameHeader(JSON.stringify(patch), 2, 0, 0)).toThrow()
  expect(frameHeader(JSON.stringify(key), 1, 0, 0)).toEqual(key)
  expect(frameHeader(JSON.stringify(patch), 2, 2560, 1600)).toEqual(patch)
  const next = { ...key, seq: 3, box: [32, 32, 800, 600] }
  expect(frameHeader(JSON.stringify(next), 3, 2560, 1600)).toEqual(next)
})
test('only an independent frame can change the logical capture surface', () => {
  const surface = { width: 1280, height: 800 }
  const next = { ...key, surface }
  expect(frameHeader(JSON.stringify(next), 1, 0, 0)).toEqual(next)
  for (const input of [
    { ...patch, surface },
    { ...next, seq: 2, kind: 'delta' },
    { ...next, seq: 2, surface: { width: 4097, height: 800 } },
    { ...next, seq: 2, surface: null },
  ]) {
    expect(() => frameHeader(JSON.stringify(input), 2, 2560, 1600)).toThrow()
  }
})
test('acknowledge only complete packets and apply patches in order', async () => {
  const ch = Object.assign(new EventTarget(), { close: vi.fn(), send: vi.fn() })
  const drawImage = vi.fn(),
    present = vi.fn(),
    restore = vi.fn()
  const canvas = {
    width: 0,
    height: 0,
    getContext: () => ({ drawImage }),
  } as unknown as HTMLCanvasElement
  const bitmap = { close: vi.fn() }
  vi.stubGlobal('createImageBitmap', async () => bitmap)
  const close = frameReceiver(
    ch as unknown as FrameChannel,
    () => canvas,
    () => true,
    present,
    restore,
  )
  const feed = (data: unknown) => ch.dispatchEvent(new MessageEvent('message', { data }))
  try {
    const png = new DataView(new ArrayBuffer(80))
    png.setUint32(0, 0x89504e47)
    png.setUint32(16, 2560)
    png.setUint32(20, 1600)
    feed(JSON.stringify({ ...patch, seq: 1, dy: 0, rects: [[0, 0, 2560, 1600, 0, 0]] }))
    feed(png.buffer.slice(0, 10))
    expect(ch.send).not.toHaveBeenCalled()
    feed(png.buffer.slice(10))
    await vi.waitFor(() => expect(ch.send).toHaveBeenCalledWith('1'))
    feed(JSON.stringify(patch))
    png.setUint32(20, 40)
    feed(png.buffer)
    await vi.waitFor(() => expect(ch.send).toHaveBeenCalledWith('2'))
    await vi.waitFor(() => expect(present).toHaveBeenCalledTimes(2))
    expect(drawImage).toHaveBeenNthCalledWith(2, canvas, -0, -40)
    expect(drawImage).toHaveBeenLastCalledWith(bitmap, 0, 0, 2560, 40, 0, 1560, 2560, 40)
    expect(present).toHaveBeenCalledTimes(2)
    expect(bitmap.close).toHaveBeenCalledTimes(2)
    // Simulate a QUIC reset during an incomplete update.
    feed(JSON.stringify({ ...patch, seq: 3 }))
    feed(png.buffer.slice(0, 12))
    ch.dispatchEvent(new Event('group'))
    png.setUint32(20, 1600)
    feed(JSON.stringify({ ...patch, seq: 8, dy: 0, rects: [[0, 0, 2560, 1600, 0, 0]] }))
    feed(new Uint8Array(png.buffer))
    await vi.waitFor(() => expect(present).toHaveBeenCalledTimes(3))
    expect(ch.send).toHaveBeenLastCalledWith('8')
    ch.dispatchEvent(new Event('group'))
    feed(JSON.stringify({ ...patch, seq: 12 }))
    expect(restore).toHaveBeenCalledTimes(1)
  } finally {
    close()
    vi.unstubAllGlobals()
  }
})
test('never reuse an incorrect surface, gap or unbounded update', () => {
  for (const m of [
    { ...key, kind: 'delta' },
    { ...key, box: [0, 0, 800, 600] },
    { ...key, w: 8192 },
    { ...key, seq: 2 },
    { ...key, bytes: 2 ** 30 },
    { ...key, bytes: -1 },
    { ...key, box: [0, 0, 2560, 1601] },
    { ...key, kind: 'video' },
  ])
    expect(() => frameHeader(JSON.stringify(m), 1, 0, 0)).toThrow()
  for (const m of [
    { ...patch, dy: 0.5 },
    { ...patch, dx: -4096 },
    { ...patch, rects: [] },
    { ...patch, rects: [[0, 0, 2560, 1600, 0, -1]] },
    { ...patch, rects: Array.from({ length: 97 }, () => [0, 0, 16, 16, 0, 0]) },
    {
      ...patch,
      rects: [
        [0, 0, 2560, 1600, 0, 0],
        [0, 0, 1, 1, 0, 0],
      ],
    },
  ])
    expect(() => frameHeader(JSON.stringify(m), 2, 2560, 1600)).toThrow()
})
test('reassemble before decoding and restore fallback after a truncated packet', () => {
  const ch = Object.assign(new EventTarget(), { close: vi.fn(), send: vi.fn() })
  const present = vi.fn(),
    restore = vi.fn()
  const close = frameReceiver(
    ch as unknown as FrameChannel,
    () => null,
    () => true,
    present,
    restore,
  )
  for (const data of [JSON.stringify(key), new ArrayBuffer(47), JSON.stringify(patch)]) {
    ch.dispatchEvent(new MessageEvent('message', { data }))
  }
  close()
  expect(restore).toHaveBeenCalledOnce()
  expect(ch.close).toHaveBeenCalledOnce()
  expect(ch.send).not.toHaveBeenCalled()
  expect(present).not.toHaveBeenCalled()
})

test('restore the saved lossless canvas and reject unexpected reference IDs', async () => {
  const ch = Object.assign(new EventTarget(), { close: vi.fn(), send: vi.fn() })
  const draw = vi.fn(),
    save = vi.fn(),
    restore = vi.fn()
  const canvas = { width: 0, height: 0, getContext: () => ({ drawImage: draw }) }
  class Still {
    width = 2560
    height = 1600
    getContext() {
      return { drawImage: save }
    }
  }
  vi.stubGlobal('OffscreenCanvas', Still)
  vi.stubGlobal('createImageBitmap', async () => ({ close() {} }))
  const close = frameReceiver(
    ch as unknown as FrameChannel,
    () => canvas as unknown as HTMLCanvasElement,
    () => true,
    vi.fn(),
    restore,
  )
  const feed = (data: unknown) => ch.dispatchEvent(new MessageEvent('message', { data }))
  try {
    const png = new DataView(new ArrayBuffer(80))
    png.setUint32(0, 0x89504e47)
    png.setUint32(16, 2560)
    png.setUint32(20, 1600)
    feed(JSON.stringify({ ...patch, seq: 1, base: 0, dy: 0, rects: [[0, 0, 2560, 1600, 0, 0]] }))
    feed(png.buffer)
    expect(ch.send).not.toHaveBeenCalled()
    await vi.waitFor(() => expect(ch.send).toHaveBeenCalledWith('1'))
    const reference = draw.mock.calls[0]![0]
    expect(reference).toBeInstanceOf(Still)
    feed(JSON.stringify({ ...patch, base: 1, dy: 0 }))
    feed(png.buffer)
    await vi.waitFor(() => expect(ch.send).toHaveBeenCalledWith('2'))
    expect(save).toHaveBeenCalledTimes(2)
    expect(draw).toHaveBeenLastCalledWith(reference, 0, 0)
    const reuse = { w: 2560, h: 1600, kind: 'restore', bytes: 1, base: 2, seq: 3 }
    feed(JSON.stringify(reuse))
    feed(Uint8Array.of(0))
    await vi.waitFor(() => expect(ch.send).toHaveBeenCalledWith('3'))
    expect(draw).toHaveBeenCalledTimes(3)
    expect(save).toHaveBeenCalledTimes(2)
    feed(JSON.stringify({ ...reuse, seq: 4 }))
    feed(Uint8Array.of(0))
    await vi.waitFor(() => expect(restore).toHaveBeenCalledTimes(1))
    expect(ch.send).not.toHaveBeenCalledWith('4')
  } finally {
    close()
    vi.unstubAllGlobals()
  }
})
