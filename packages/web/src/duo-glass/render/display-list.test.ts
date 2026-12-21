import { expect, test } from 'vitest'
import type { BoxItem, Clip, DisplayListPatch } from '../protocol'
import type { Atlas } from './atlas'
import { DisplayList } from './display-list'
import type { Box } from './rect'

const rail: Box = [396, 478, 452, 534]
const menu: Box = [190, 162, 460, 548]
const clip: Clip = {
  id: 1,
  parent: 0,
  scroller: 0,
  rect: { x: 0, y: 76, width: 382, height: 594 },
  radii: [0, 0, 0, 0],
}
const row: BoxItem = {
  kind: 'box',
  key: 1,
  order: 1,
  owner: 0,
  opacity: 1,
  clip: 1,
  scroller: 2,
  rect: { x: 150, y: 500, width: 232, height: 50 },
  radii: clip.radii,
  border: clip.radii,
  fill: [1, 1, 1, 1],
  borderColor: [0, 0, 0, 0],
  shadows: [],
}

function patch(list: DisplayList, changes: Partial<DisplayListPatch>) {
  list.apply(
    {
      reset: false,
      remove: [],
      scrollers: [],
      upsert: [],
      clips: [],
      bitmaps: [],
      releaseBitmaps: [],
      backdrop: [0, 0, 0, 0],
      ...changes,
    },
    {} as Atlas,
  )
}

function signature(list: DisplayList, read: Box, y: number, viewport = 0) {
  const offsets = list.scrollOffsets(new Float32Array([0, 0, viewport, 2, 0, y]))
  const result = [list.pageStamp(read, offsets, 2)]
  list.hashScroll({ exact: (n) => result.push(n) }, read, offsets)
  return result
}

test('conversation scroll leaves the rail alone but updates an overlapping menu', () => {
  const list = new DisplayList()
  patch(list, { reset: true, clips: [clip], upsert: [row] })
  expect(signature(list, rail, 0)).toEqual(signature(list, rail, 16))
  expect(signature(list, menu, 0)).not.toEqual(signature(list, menu, 16))
  expect(signature(list, rail, 0)).not.toEqual(signature(list, rail, 16, 5))
  patch(list, { clips: [{ ...clip, rect: { ...clip.rect, width: 466 } }] })
  expect(signature(list, rail, 0)).not.toEqual(signature(list, rail, 16))
})

test('a moving clip, unclipped item or ninth clip cannot hide a redraw', () => {
  const list = new DisplayList()
  patch(list, {
    reset: true,
    clips: [clip, { ...clip, id: 2, scroller: 2, rect: { ...clip.rect, width: 466 } }],
    upsert: [{ ...row, scroller: 0, clip: 2 }],
  })
  expect(signature(list, rail, 0)).not.toEqual(signature(list, rail, 12))
  patch(list, { upsert: [row, { ...row, key: 2, clip: 0 }] })
  expect(signature(list, rail, 0)).not.toEqual(signature(list, rail, 12))
  patch(list, { remove: [2] })
  expect(signature(list, rail, 0)).toEqual(signature(list, rail, 12))
  patch(list, {
    clips: Array.from({ length: 8 }, (_, i) => ({
      ...clip,
      id: i + 2,
      parent: i + 1,
      rect: { ...clip.rect, width: 466 },
    })),
    upsert: [{ ...row, clip: 9 }],
  })
  expect(signature(list, rail, 0)).not.toEqual(signature(list, rail, 12))
})

test('box damage includes the three-sigma shadow and filter footprint', () => {
  const list = new DisplayList()
  patch(list, { reset: true, clips: [clip] })
  const before = signature(list, rail, 0)
  patch(list, { upsert: [row] })
  expect(signature(list, rail, 0)).toEqual(before)
  patch(list, {
    upsert: [
      { ...row, clip: 0, shadows: [{ x: 0, y: 0, blur: 10, spread: 0, color: [0, 0, 0, 1] }] },
    ],
  })
  expect(signature(list, rail, 0)).not.toEqual(before)
})
