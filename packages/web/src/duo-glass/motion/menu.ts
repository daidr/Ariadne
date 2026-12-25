import type { Rect } from '../protocol'

import {
  createSpring as spring,
  springTo as aim,
  stepSpring as advance,
  springSet,
  type Spring,
} from '../core/spring'

const OPEN_SPRING = { dampingRatio: 0.74, response: 0.36 }
const CLOSE_SPRING = { dampingRatio: 0.86, response: 0.435 }
const TRAVEL_OPEN = { dampingRatio: 1, response: 0.2 }
const TRAVEL_CLOSE = { dampingRatio: 0.74, response: 0.33 }
const KICK_OPEN = { dampingRatio: 0.64, response: 0.41 }
const KICK_CLOSE = { dampingRatio: 0.75, response: 0.41 }
const CORNERS = { dampingRatio: 0.92, response: 0.4 }
const CONTENT_SCALE = { dampingRatio: 0.76, response: 0.54 }
const CONTENT_FROM = 1.24

export interface Morph {
  readonly open: Spring
  readonly travel: Spring
  readonly kick: Spring
  readonly scale: Spring
  readonly round: Spring
  readonly label: Spring
  readonly trigger: Spring
}

export function createMorph(): Morph {
  return {
    open: spring(0),
    travel: spring(0),
    kick: spring(0),
    scale: spring(CONTENT_FROM),
    round: spring(1),
    label: spring(0),
    trigger: spring(1),
  }
}

export function retarget(m: Morph, opening: boolean, instant: boolean) {
  const end = opening ? 1 : 0
  aim(m.open, end, opening ? OPEN_SPRING : CLOSE_SPRING)
  aim(m.travel, end, opening ? TRAVEL_OPEN : TRAVEL_CLOSE)
  // A reversal preserves the velocity of the drop already in flight.
  const atRest = Math.abs(m.open.value - end) >= 0.999 && Math.abs(m.kick.velocity) < 0.01
  aim(m.kick, 0, opening ? KICK_OPEN : KICK_CLOSE, atRest ? (opening ? 6.6 : 5.6) : undefined)
  aim(m.scale, opening ? 1 : 0.86, CONTENT_SCALE)
  aim(m.round, 1 - end, CORNERS)
  aim(m.label, end, { dampingRatio: 1, response: opening ? 0.28 : 0.114 })
  aim(
    m.trigger,
    1 - end,
    opening ? { dampingRatio: 0.78, response: 0.165 } : { dampingRatio: 0.66, response: 0.235 },
  )
  if (instant) {
    for (const s of Object.values(m)) {
      springSet(s, s.target)
    }
  }
}

export function stepMorph(m: Morph, dt: number): boolean {
  const before = m.open.value
  let moving = advance(m.open, dt)
  for (const s of [m.travel, m.kick, m.scale, m.label]) moving = advance(s, dt) || moving
  // Split a frame at each threshold so a slow frame can't skip the start
  // of the corner relaxation or advance the returning button a full tick.
  const after = m.open.value
  const elapsed = (threshold: number) =>
    before === after ? dt : dt * clamp01((after - threshold) / (after - before))
  if (!m.open.target || after > 0.78)
    moving = advance(m.round, !m.open.target || before >= 0.78 ? dt : elapsed(0.78)) || moving
  if (m.open.target || after < 0.44)
    moving = advance(m.trigger, m.open.target || before <= 0.44 ? dt : elapsed(0.44)) || moving
  return moving
}

const lerp = (a: number, b: number, t: number) => a + (b - a) * t
const clamp01 = (x: number) => Math.min(1, Math.max(0, x))

export function morphFrame(
  m: Morph,
  at: {
    panel: Rect
    button: Rect
    pressed?: Rect
    seedless: boolean
    listbox?: boolean
    side: 'top' | 'bottom' | 'left' | 'right'
    radius: number
  },
) {
  const { panel: p, button: b, seedless } = at
  const vertical = at.side === 'top' || at.side === 'bottom'
  const bx = b.x + b.width / 2
  const by = b.y + b.height / 2
  const dx = p.x + p.width / 2 - bx
  const dy = p.y + p.height / 2 - by
  const h = Math.max(0, m.open.value)
  const seed = seedless ? 0 : (18 / 56) * Math.min(b.width, b.height)
  const width = lerp(seed, p.width, h)
  const height = width * lerp(1, p.height / Math.max(1, p.width), h)
  const travel = seedless ? 0 : 0.25 * m.travel.value
  // Ease the tail into the button as the two rims merge. Keep the trajectory
  // continuous when the user interrupts the return.
  const tail = clamp01(h / 0.25)
  const kick = seedless
    ? 0
    : m.kick.value * (1 - clamp01(-m.open.velocity) * (1 - tail * tail * (3 - 2 * tail)))
  const x = bx + dx * (h + travel * (1 - h) + (vertical ? 0 : kick)) - width / 2
  const edge = at.side === 'top' ? 1 : at.side === 'bottom' ? 0 : 0.5
  const anchor = p.y + edge * p.height
  const y = lerp(by + (edge - 0.5) * seed + dy * travel, anchor, h) + dy * kick - edge * height
  const press = at.pressed
  const remaining = Math.max(0, m.trigger.value)
  const scale = remaining * (press && b.width ? press.width / b.width : 1)
  const scaleY = remaining * (press && b.height ? press.height / b.height : 1)
  const bw = b.width * scale
  const bh = b.height * scaleY
  const radius = Math.max(0, Math.min(width, height) / 2)
  let tx = dx * travel + (press ? press.x + (press.width - b.width) / 2 : 0) * remaining
  let ty = dy * travel + (press ? press.y + (press.height - b.height) / 2 : 0) * remaining
  // Keep the retreating button in contact with the rounded end of the drop.
  // Weight by velocity so reversing mid-flight doesn't snap either shape.
  if (!seedless && scale > 0) {
    const cx = x + width / 2
    const cy = y + radius + (height - 2 * radius) * edge
    const vx = cx - bx - tx
    const vy = cy - by - ty
    const reach = 0.86 * (radius + Math.min(bw, bh) / 2)
    const join =
      clamp01(1 - reach / Math.max(1, Math.hypot(vx, vy))) * clamp01(Math.abs(m.open.velocity) / 3)
    tx += vx * join
    ty += vy * join
  }
  // Settle select rows while still blurred. Even a near-identity transform
  // can round text and SVGs to different pixels as the glass rebounds.
  const settle = at.listbox ? clamp01((h - 0.62) / 0.32) : 0
  const follow = 1 - settle * settle * (3 - 2 * settle)
  return {
    panel: { x, y, width, height },
    corner: lerp(Math.min(radius, at.radius), radius, clamp01(m.round.value)),
    button: { x: bx + tx - bw / 2, y: by + ty - bh / 2, width: bw, height: bh },
    buttonScale: scale,
    buttonScaleY: scaleY,
    tx,
    ty,
    merge: seedless ? 0 : Math.min(b.width, b.height) * 0.43 * clamp01(h / 0.125),
    grown: h,
    iconAlpha: seedless ? 1 - clamp01(h) : clamp01(m.trigger.value),
    contentAlpha: clamp01(m.label.value),
    contentScale: lerp(1, m.scale.value, follow),
    blur: 3.4 * (1 - clamp01(m.label.value)),
    shift: {
      x: (x + width / 2 - p.x - p.width / 2) * follow,
      y: (y + edge * height - anchor) * follow,
    },
    anchorRest: `50% ${edge * 100}%`,
  }
}

/**
 * CSS filter for content fading in as a menu or dialog opens. The radius snaps to whole
 * pixels so the blurred layer is rasterized again on a few frames of the fade, not on
 * every frame, where it stalls the compositor and the glass worker sharing the GPU.
 * Content too faint to see skips the filter.
 */
export function contentBlur(radius: number, alpha: number): string {
  if (alpha < 0.01) return ''
  const px = Math.round(radius)
  return px > 0 ? `blur(${px}px)` : ''
}

/** Writes a filter only when it changes, so a held radius never invalidates the layer. */
export function setFilter(element: HTMLElement, filter: string) {
  if (element.style.filter !== filter) element.style.filter = filter
}
