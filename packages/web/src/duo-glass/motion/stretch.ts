/**
 * Glass that a finger pulls past its edge. The pull is a rubber band towards the finger, carried
 * by springs so it eases in and snaps back; the glass grows towards the finger by the pull and
 * squeezes across it, as a drop of liquid would.
 */

import type { Rect } from '../protocol'
import type { Box } from '../core/geometry'
import { rubberBandPull } from '../core/rubber-band'
import { createSpring, springSet, springTo, stepSpring } from '../core/spring'
import type { Spring, SpringParams } from '../core/spring'
import { stretch } from './constants'

export interface Pull {
  readonly x: Spring
  readonly y: Spring
}

export const createPull = (): Pull => ({ x: createSpring(0), y: createSpring(0) })

/** Pull towards a point (rubber-banded outside `rect`, zero inside). */
export function pullToward(
  pull: Pull,
  point: { readonly x: number; readonly y: number },
  rect: Rect,
  params: SpringParams,
  limit: number = stretch.limit,
  crossLimit = limit,
): void {
  const target = rubberBandPull(point, rect, limit, stretch.resistance, crossLimit)
  if (target.x !== pull.x.target || pull.x.active) springTo(pull.x, target.x, params)
  if (target.y !== pull.y.target || pull.y.active) springTo(pull.y, target.y, params)
}

export function pullRelease(pull: Pull, params: SpringParams): void {
  springTo(pull.x, 0, params)
  springTo(pull.y, 0, params)
}

// Pull is in CSS pixels. Stop below visible displacement and speed instead
// of keeping the scene awake for the last thousandths of a pixel.
function stepAxis(axis: Spring, dt: number) {
  if (
    stepSpring(axis, dt) &&
    Math.abs(axis.value - axis.target) < 0.005 &&
    Math.abs(axis.velocity) < 0.1
  )
    springSet(axis, axis.target)
}

export function stepPull(pull: Pull, dt: number): void {
  stepAxis(pull.x, dt)
  stepAxis(pull.y, dt)
}

export const pullMoving = (pull: Pull): boolean => pull.x.active || pull.y.active

/** Preserve each corner's share of the short side, even when a pull swaps the axes. */
export function radiusScale(rest: Rect, body: Rect): number {
  const shortSide = Math.min(rest.width, rest.height)
  return shortSide > 0 ? Math.min(body.width, body.height) / shortSide : 1
}

/**
 * `rect` scaled by (sx, sy) about its centre, grown towards the pull by the pull's length and
 * squeezed across it: a pull of p along x makes it 1 / (1 + squeeze · |p| / width) as tall.
 */
export function stretchedBox(
  rect: Rect,
  pull: Pull,
  sx: number,
  sy: number,
  drift = 0.5,
  verticalDrift = 0.5,
): Box {
  const px = pull.x.value
  const py = pull.y.value
  const squeezeX = 1 / (1 + (Math.abs(py) / Math.max(rect.height, 1e-6)) * stretch.squeeze)
  const squeezeY = 1 / (1 + (Math.abs(px) / Math.max(rect.width, 1e-6)) * stretch.squeeze)
  return {
    x: rect.x + rect.width / 2 + px * drift,
    y: rect.y + rect.height / 2 + py * verticalDrift,
    width: (rect.width * sx + Math.abs(px)) * squeezeX,
    height: (rect.height * sy + Math.abs(py)) * squeezeY,
  }
}
