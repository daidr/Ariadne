/**
 * Every number the motion machines use, in one place. Springs are (dampingRatio, response seconds).
 */

import type { SpringParams } from '../core/spring'
import { clamped } from '../core/spring'

/** The display rate the per-frame constants were tuned at. */
export const tunedHz = 120

/** A lifted shape: rising, held at its peak, then falling. */
export interface LiftSprings {
  readonly rise: SpringParams
  readonly fall: SpringParams
  /**
   * Release while still rising: fall at once if the lift already peaked (true), or always
   * finish rising first so a quick tap still shows the whole lift (false).
   */
  readonly fallsIfPeakedOnRelease: boolean
}

/** A lift counts as peaked at this value. */
export const peakAt = 0.99

/** The light a press gathers in glass. Stepped in 1/120 s slices so it reads the same at any rate. */
export const pressLight = {
  rise: { dampingRatio: 0.8, response: 0.18 },
  fall: { dampingRatio: 1, response: 0.44 },
  slice: 1 / tunedHz,
  /** Below this the light is gone. */
  gone: 0.001,
  restValue: 5e-4,
  restRate: 0.005,
} as const

/** Pulling glass past its edge with a finger. */
export const stretch = {
  /** Furthest the pull can move an edge, px. */
  limit: 32,
  crossLimit: 12,
  // The floating bar travels as well as lengthening toward the pointer.
  drift: 1.1,
  resistance: 0.12,
  /** How much a pull along one axis squeezes the other. */
  squeeze: 0.38,
  segmentLimit: 6,
} as const

/** Proportional growth on a compact control, capped for a long capsule. */
export const press = {
  lift: {
    rise: { dampingRatio: 0.54, response: 0.18 },
    fall: { dampingRatio: 0.45, response: 0.3 },
    fallsIfPeakedOnRelease: true,
  } satisfies LiftSprings,
  // The gallery's 90 x 70 flex control holds at about 106 x 82.
  scale: 1 + 16 / 90,
  measuredSize: 90,
  pullLimit: 32,
  actionLimit: 4,
  drift: 1.1,
  /** Every button grows by at least this much, px across its width. */
  minimumGrow: 5.5,
  follow: { dampingRatio: 0.82, response: 0.14 },
  settle: { dampingRatio: 0.62, response: 0.33 },
} as const

/** The tab bar: a pill on the selected tab, lifted into a magnifying lens under a finger. */
export const lens = {
  lift: {
    rise: clamped({ dampingRatio: 0.61, response: 0.315 }),
    fall: clamped({ dampingRatio: 0.78, response: 0.37 }),
    fallsIfPeakedOnRelease: true,
  } satisfies LiftSprings,
  // Ease through the last part of the slide as the glass comes down.
  tap: clamped({ dampingRatio: 0.95, response: 0.36 }),
  snap: clamped({ dampingRatio: 0.9, response: 0.32 }),
  follow: { dampingRatio: 0.84, response: 0.235 },
  growRise: { dampingRatio: 0.74, response: 0.235 },
  growFall: { dampingRatio: 0.78, response: 0.265 },
  recoil: { dampingRatio: 0.62, response: 0.33 },
  pressWidth: 1.06,
  pressHeight: 1.06,
  // The held lens clears the grown bar by about four points on both axes.
  outsetAlong: 0.215,
  outsetAcross: 0.2,
  magnify: 1.15,
  followSlopPx: 2,
  minLiftMs: 190,
  // The trailing edge catches up after the lens arrives. A jump of 80 px
  // carries the pill about 4 px past its destination before it relaxes.
  landing: {
    spring: { dampingRatio: 0.58, response: 1.14 },
    lag: 0.023,
    maxOffset: 8,
    compress: 1.5,
  },
} as const

/** A faint pill on the segment under a hovering pointer, sliding between segments. */
export const lensHover = {
  fade: { dampingRatio: 1, response: 0.16 },
  slide: { dampingRatio: 0.9, response: 0.15 },
  /** The hover pill's opacity, as a share of the selected pill's. */
  ink: 0.48,
} as const

export interface DeformParams {
  readonly spring: SpringParams
  readonly fastAt: number
  readonly fastest: number
  readonly jolt: number
  readonly narrowest: number
  readonly widest: number
}

/**
 * The lens squashes along its path with speed and wobbles back when it stops: a spring whose
 * target is the speed, kicked the other way when the finger slows down.
 */
export const tabDrag: DeformParams = {
  spring: { dampingRatio: 0.52, response: 0.235 },
  fastAt: 850,
  fastest: 0.108,
  jolt: 6,
  narrowest: -0.115,
  widest: 0.14,
}

// A tap stretches more slowly than a direct manipulation. Peak width trails
// peak speed by about 130 ms, just as the lens starts to descend.
export const tabTap: DeformParams = {
  spring: { dampingRatio: 0.29, response: 0.77 },
  fastAt: 940,
  fastest: 0.186,
  jolt: 0,
  narrowest: tabDrag.narrowest,
  widest: tabDrag.widest,
}

/** A segmented control keeps its bar still and tracks the pointer more closely. */
export const segmentedLens = {
  lift: {
    rise: { dampingRatio: 0.82, response: 0.18 },
    fall: clamped({ dampingRatio: 0.9, response: 0.245 }),
    fallsIfPeakedOnRelease: true,
  } satisfies LiftSprings,
  tap: { dampingRatio: 0.84, response: 0.34 },
  snap: { dampingRatio: 0.86, response: 0.32 },
  follow: { dampingRatio: 0.82, response: 0.14 },
  outsetAlong: 0.4,
  outsetAcross: 0.34,
  followSlopPx: 3,
  magnify: 1.19,
  minLiftMs: 180,
} as const

export const segmentedDeform: DeformParams = {
  spring: { dampingRatio: 0.48, response: 0.26 },
  fastAt: 520,
  fastest: 0.09,
  jolt: 5.5,
  narrowest: -0.06,
  widest: 0.11,
}
export const segmentedSquashAcross = 2.4
export const tabSquashAcross = 2

/** A pill that follows the row under a pointer in lists and menus. */
export const highlight = {
  fade: { dampingRatio: 1, response: 0.28 },
  slide: { dampingRatio: 0.9, response: 0.15 },
  leadSeconds: 0.012,
  maxLead: 0.18,
} as const

/** A 37 × 24 slider thumb rises into a 58 × 38 lens. */
export const slider = {
  growX: 10.5 / 37,
  growY: 7 / 24,
  lift: {
    rise: { dampingRatio: 0.8, response: 0.18 },
    fall: { dampingRatio: 1, response: 0.39 },
    fallsIfPeakedOnRelease: true,
  } satisfies LiftSprings,
  // Keep the fill critically damped. Only the glass rebounds past it.
  follow: { dampingRatio: 1, response: 0.315 },
  edge: { dampingRatio: 0.78, response: 0.24 },
  pullLimit: 12,
  pullStretch: 0.2,
  trackSqueeze: 0.4,
  deform: {
    spring: { dampingRatio: 0.5, response: 0.415 },
    fastAt: 520,
    fastest: 0.1,
    jolt: 7.4,
    /** Seconds of velocity difference, bounded in CSS px. */
    lag: 0.011,
    maxOffset: 4.5,
    narrowest: -0.135,
    widest: 0.13,
  },
} as const

/** Switch thumb. A 32 × 20 face becomes a 50 × 33 lens. */
export const thumb = {
  travel: { dampingRatio: 0.84, response: 0.31 },
  follow: { dampingRatio: 0.82, response: 0.23 },
  /** Maximum pull as a fraction of the thumb's travel. */
  pullLimit: 0.4,
  lift: {
    rise: clamped({ dampingRatio: 0.78, response: 0.16 }),
    fall: clamped({ dampingRatio: 0.87, response: 0.28 }),
    fallsIfPeakedOnRelease: true,
  } satisfies LiftSprings,
  /** A tap stays glass until the thumb has crossed the track. */
  minLiftMs: 200,
  growX: 0.45,
  growY: 0.325,
  stretchMax: 0.075,
  stretchPerSpeed: 0.00055,
  stretchSpring: { dampingRatio: 0.48, response: 0.2 },
  /** Dragging from the opposite half commits after this share of the width. */
  dragCommit: 0.4,
  dragSlop: 3,
} as const
