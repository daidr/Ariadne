import { expect, test } from 'vitest'
import { EMPTY, placeholderDamage, type Box } from './rect'

const canvas: Box = [0, 0, 1200, 1800]
const panel: Box = [70, 80, 1130, 1580]
const button: Box = [945, 1400, 1150, 1610]

test('opening and closing erase the old shadow without copying unused margins', () => {
  const both = [70, 80, 1150, 1610]
  expect(placeholderDamage(canvas, button, panel)).toEqual(both)
  expect(placeholderDamage(canvas, panel, button)).toEqual(both)
  expect(placeholderDamage(canvas, EMPTY, button)).toEqual(button)
})

test('a partial update only touches dirty pixels within the old or new drawing bounds', () => {
  const lifted: Box = [945, 1300, 1150, 1510]
  expect(placeholderDamage([900, 1350, 1200, 1800], lifted, button)).toEqual([
    945, 1350, 1150, 1610,
  ])
  expect(placeholderDamage([0, 0, 400, 400], button, button)).toEqual(EMPTY)
})

test('resize clears old pixels while a forgotten same-size canvas needs a full refresh', () => {
  expect(placeholderDamage(canvas, button, panel, true)).toEqual(button)
  expect(placeholderDamage(canvas, EMPTY, panel, true)).toEqual(canvas)
  expect(placeholderDamage(canvas, button, undefined)).toEqual(canvas)
})
