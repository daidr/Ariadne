import type { ImageNote } from '@ariadne/core'

export type Box = Omit<ImageNote, 'note'>

const clamp = (n: number) => Math.max(0, Math.min(1, n))

// The DOM bounds already include pan, zoom and swapped axes. Undo the CSS
// mirror before the quarter turns when mapping client pixels back to the file.
export function projectSelection(
  rect: Box,
  bounds: Pick<DOMRect, 'x' | 'y' | 'width' | 'height'>,
  degrees: number,
  flip: { x: number; y: number },
  inverse: boolean,
): Box {
  const { x: left, y: top, width, height } = bounds

  const turns = ((((inverse ? -degrees : degrees) / 90) % 4) + 4) % 4
  function point(x: number, y: number) {
    if (inverse) {
      x = (x - left) / width
      y = (y - top) / height
      if (flip.x < 0) x = 1 - x
      if (flip.y < 0) y = 1 - y
    }
    for (let i = 0; i < turns; i++) [x, y] = [1 - y, x]
    if (inverse) return { x: clamp(x), y: clamp(y) }
    return {
      x: left + (flip.x < 0 ? 1 - x : x) * width,
      y: top + (flip.y < 0 ? 1 - y : y) * height,
    }
  }
  const a = point(rect.x, rect.y),
    b = point(rect.x + rect.w, rect.y + rect.h)
  return {
    x: Math.min(a.x, b.x),
    y: Math.min(a.y, b.y),
    w: Math.abs(a.x - b.x),
    h: Math.abs(a.y - b.y),
  }
}
