// Run only after capture has settled. Compare exact RGBA pixels here, never
// in the video loop. Retain the last sent image until a candidate is committed.
let reference, candidate
function changes(current, old) {
  const { width: w, height: h } = current
  const full = [[0, 0, w, h, 0, 0]]
  if (!old || old.width !== w || old.height !== h) return full
  const a = new Uint32Array(current.data.buffer)
  const b = new Uint32Array(old.data.buffer)
  // Pack disjoint runs side by side within each band. The atlas can
  // never exceed the source width or height. Trim even one-pixel edits.
  function scan(tileWidth, tileHeight) {
    const rects = []
    let v = 0
    for (let y = 0; y < h; y += tileHeight) {
      let u = 0,
        rowHeight = 0
      const end = Math.min(h, y + tileHeight)
      let run
      for (let x = 0; x < w; x += tileWidth) {
        const edge = Math.min(w, x + tileWidth)
        let left = edge,
          right = x,
          top = end,
          bottom = y
        for (let j = y; j < end; j++) {
          const row = j * w
          let i = x
          while (i < edge && a[row + i] === b[row + i]) i++
          if (i === edge) continue
          left = Math.min(left, i)
          i = edge
          while (a[row + i - 1] === b[row + i - 1]) i--
          right = Math.max(right, i)
          top = Math.min(top, j)
          bottom = j + 1
        }
        if (left === edge) {
          run = undefined
          continue
        }
        if (!run) {
          if (rects.length === 96) return null
          run = [left, top, right - left, bottom - top, u, v]
          rects.push(run)
        } else {
          bottom = Math.max(bottom, run[1] + run[3])
          run[1] = Math.min(top, run[1])
          run[2] = right - run[0]
          run[3] = bottom - run[1]
        }
        u = run[4] + run[2]
        rowHeight = Math.max(rowHeight, run[3])
      }
      v += rowHeight
    }
    return rects
  }
  // The receiver accepts up to 96 rectangles. Coarsen highly fragmented
  // changes to at most 12 x 8 cells without discarding a single dirty pixel.
  return scan(32, 32) ?? scan(Math.ceil(w / 12), Math.ceil(h / 8))
}
self.addEventListener('message', async ({ data }) => {
  if ('commit' in data) {
    if (data.commit) reference = candidate
    candidate = undefined
    return
  }
  const { image, base } = data
  try {
    const w = image.displayWidth
    const h = image.displayHeight
    const source = new OffscreenCanvas(w, h)
    const ctx = source.getContext('2d', { alpha: false, willReadFrequently: true })
    ctx.drawImage(image, 0, 0)
    image.close()
    candidate = base === undefined ? undefined : ctx.getImageData(0, 0, w, h)
    const rects = candidate
      ? changes(candidate, base ? reference : undefined)
      : [[0, 0, w, h, 0, 0]]
    let output = source
    if (base && rects.length && !(rects.length === 1 && rects[0][2] === w && rects[0][3] === h)) {
      const width = Math.max(...rects.map((r) => r[4] + r[2]))
      const height = Math.max(...rects.map((r) => r[5] + r[3]))
      output = new OffscreenCanvas(width, height)
      const atlas = output.getContext('2d', { alpha: false })
      for (const [x, y, rw, rh, u, v] of rects) atlas.drawImage(source, x, y, rw, rh, u, v, rw, rh)
    }
    // With no pixel changes a one-byte record restores the saved still.
    const bytes = rects.length
      ? await (await output.convertToBlob({ type: 'image/png' })).arrayBuffer()
      : new ArrayBuffer(1)
    self.postMessage({ bytes, rects }, { transfer: [bytes] })
  } catch {
    image.close()
    self.postMessage(null, {})
  }
})
