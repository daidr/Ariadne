import { expect, test } from 'vitest'
import { StreamMeter, rates } from './meter'

test('compute payload rates using elapsed time and detect superseded frame groups', () => {
  const meter = new StreamMeter()
  const first = { ...meter.sample(), time: 0 }
  meter.video = 250000
  meter.audio = 4000
  meter.present(1280, 800, 1, 'avc')
  meter.present(1280, 800, 4, 'png')
  const second = { ...meter.sample(), time: first.time + 2000 }
  expect(second.codec).toBe('H.264')
  expect(second.sequence - second.shown).toBe(2)
  expect(rates(second, first)).toEqual({ fps: 1, video: 1000000, audio: 16000 })
  expect(rates({ ...second, time: second.time + 1000 }, second)).toEqual({
    fps: 0,
    video: 0,
    audio: 0,
  })
  expect(rates({ ...first, time: second.time + 1000 }, second)).toBeUndefined()
})
