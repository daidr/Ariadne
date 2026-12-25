import { StreamMeter } from './meter'
const meter = new StreamMeter()
import { receiveFrames, type ReceiverConfig } from './receiver'
type Setup = ReceiverConfig & { canvas: OffscreenCanvas }
let muted = true
self.addEventListener('message', ({ data }: MessageEvent<Setup | boolean | 'stats'>) => {
  if (data === 'stats') {
    self.postMessage({ type: 'stats', sample: meter.sample() }, {})
    return
  }
  if (typeof data === 'boolean') {
    muted = data
    return
  }
  receiveFrames(
    data,
    data.canvas,
    (message) => {
      if (message.type === 'audio') {
        if (!muted) self.postMessage(message, { transfer: [message.packet.buffer] })
      } else self.postMessage(message, {})
    },
    meter,
  )
})
