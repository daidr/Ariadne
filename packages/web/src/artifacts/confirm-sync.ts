import { messageSync } from 'y-websocket'
import { messageYjsSyncStep1, messageYjsSyncStep2 } from 'y-protocols/sync'
import { encodeStateVector } from 'yjs'
import type { SharedArtifact } from './shared'

// Once initial sync completes this provider does no periodic resync. The room
// processes frames in order, so its Step2 reply acknowledges the preceding edits
// (including deletions). A second request must never consume a late first reply.
const pending = new WeakSet<WebSocket>()

export async function confirmRoomSync(shared: SharedArtifact): Promise<boolean> {
  const provider = shared.provider.value
  const socket = provider.ws
  if (!provider.synced || !socket || socket.readyState !== WebSocket.OPEN || pending.has(socket))
    return false

  const vector = encodeStateVector(shared.doc)
  // y-websocket SyncStep1 wraps a length-prefixed state vector (varUint).
  const header: number[] = [messageSync, messageYjsSyncStep1]
  let n = vector.length
  while (n >= 128) {
    header.push((n & 127) | 128)
    n >>>= 7
  }
  header.push(n)
  const frame = new Uint8Array(header.length + vector.length)
  frame.set(header)
  frame.set(vector, header.length)

  return new Promise((resolve) => {
    pending.add(socket)
    const timer = setTimeout(() => resolve(false), 5000)
    function finish(ok: boolean) {
      clearTimeout(timer)
      pending.delete(socket!)
      socket!.removeEventListener('message', receive)
      socket!.removeEventListener('close', close)
      resolve(ok)
    }
    function close() {
      finish(false)
    }
    function receive(event: MessageEvent<ArrayBuffer>) {
      const reply = new Uint8Array(event.data)
      if (reply[0] === messageSync && reply[1] === messageYjsSyncStep2)
        finish(provider.ws === socket && provider.synced)
    }
    socket.addEventListener('message', receive)
    socket.addEventListener('close', close)
    try {
      socket.send(frame)
    } catch {
      finish(false)
    }
  })
}
