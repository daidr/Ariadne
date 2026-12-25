/* oxlint-disable unicorn/no-array-sort -- Keep upstream helper scopes and in-place sorts in this port. */
/**
 * Moves DOM content at the display's rate on iOS.
 *
 * The worker can present between page paints. A style written on a tick reaches the
 * screen with the next rendering update. WebKit can interpolate accelerated properties
 * between those updates. Clips and filters may still require a page paint.
 *
 * So every value written here is also kept as a sample, stamped with its tick. At each rendering
 * update (rAF) the samples of an element become one short keyframe animation, placed on the
 * document timeline so that the sample of time t shows at t + `latencyMs`: the compositor plays
 * the motion back between the page's frames, late by a constant. An animation runs on through
 * the newest sample, so a late rendering update finds the element still moving, and the next
 * animation is cut from the same timeline, so it takes over wherever the last one had got to.
 *
 * The inline style is always the newest value and the animation only lies over it for a few
 * frames: once it has ended or been cancelled, the element shows what was last written.
 *
 * Where the page itself is painted at the display's rate (rAF less than 11 ms apart), nothing is
 * played back: the inline style gets there as fast, and sooner.
 */

export const glide = {
  /**
   * How long after its tick a sample shows, ms: three frames at 120 Hz. The rendering update
   * after a tick takes one or two display frames to reach the screen, and the animation it
   * carries must still have a display frame of samples ahead of it then.
   */
  latencyMs: 25,
  /** How long after its tick a frame of glass shows, ms: about a frame and a half at 120 Hz. */
  glassMs: 12.5,
  /** Samples further apart than this had a rest between them, not a slow move, ms. */
  restMs: 12.5,
  tickMs: 1000 / 120,
  /** Rendering updates this close together already paint every display frame, ms. */
  fastFrameMs: 11,
} as const

/** `Animation.id` of the playback animations, for whoever lists the page's animations. */
export const glideAnimationId = 'lg-glide'

export interface GlideStyle {
  readonly transform?: string
  readonly opacity?: string
  readonly translate?: string
  readonly scale?: string
  readonly clipPath?: string
}

const properties = ['transform', 'opacity', 'translate', 'scale', 'clipPath'] as const

export interface Glide {
  /**
   * How far behind the glass played-back content shows, ms: 0 while styles are only written
   * inline. Motion that can be computed ahead writes the value this far ahead of its frame, and
   * lands with the glass.
   */
  readonly lead: number
  /**
   * Write motion styles as of `at` (the tick's time, ms). Null ends
   * its playback at once and leaves its inline styles alone.
   */
  set(element: HTMLElement | SVGElement, style: GlideStyle | null, at: number): void
  destroy(): void
}

interface Sample {
  at: number
  style: GlideStyle
}

interface Track {
  /** Oldest first, from the newest sample that has shown. */
  readonly samples: Sample[]
  animation: Animation | null
  /** Whether the samples have changed since `animation` was made from them. */
  stale: boolean
}

export const writeInline = (element: HTMLElement | SVGElement, style: GlideStyle) => {
  if (style.transform !== undefined) element.style.transform = style.transform
  if (style.opacity !== undefined) element.style.opacity = style.opacity
  if (style.translate !== undefined) element.style.translate = style.translate
  if (style.scale !== undefined) element.style.scale = style.scale
  if (style.clipPath !== undefined) element.style.clipPath = style.clipPath
}

/** Styles written inline and nothing more: everywhere the page paints every display frame. */
export const inlineGlide: Glide = {
  lead: 0,
  set(element, style) {
    if (style) writeInline(element, style)
  },
  destroy() {},
}

/** How many rendering updates back the page's rate is judged from. */
const timedFrames = 5

const median = (values: readonly number[]): number =>
  [...values].sort((a, b) => a - b)[values.length >> 1] ?? Infinity

/** The keyframes that play `samples` back, or null when they hold one value throughout. */
export function glideKeyframes(samples: readonly Sample[]): Keyframe[] | null {
  const first = samples[0]
  const last = samples.at(-1)
  if (!first || !last || !(last.at > first.at)) return null
  const varying = properties.filter(
    (key) =>
      first.style[key] !== undefined && samples.some((s) => s.style[key] !== first.style[key]),
  )
  if (!varying.length) return null
  const span = last.at - first.at
  return samples.map((s) => {
    const frame: Keyframe = { offset: (s.at - first.at) / span }
    for (const key of varying) frame[key] = s.style[key] || (key === 'opacity' ? '1' : 'none')
    return frame
  })
}

/** `view` is the window of an iOS page (where `GestureEvent` exists). */
export function createGlide(
  view: Window,
  settled?: (element: HTMLElement | SVGElement) => void,
): Glide {
  const doc = view.document
  if (typeof view.requestAnimationFrame !== 'function' || !doc.timeline) return inlineGlide
  const tracks = new Map<HTMLElement | SVGElement, Track>()
  let frame = 0
  let destroyed = false
  /** The page paints every display frame: playback would only delay it. */
  let fast = false
  let lastFrameAt = -Infinity
  const gaps: number[] = []
  let probes = 0

  const drop = (element: HTMLElement | SVGElement, track: Track) => {
    track.animation?.cancel()
    tracks.delete(element)
  }

  const play = (element: HTMLElement | SVGElement, track: Track) => {
    track.stale = false
    track.animation?.cancel()
    track.animation = null
    const samples = track.samples
    const keyframes = glideKeyframes(samples)
    if (!keyframes || typeof element.animate !== 'function') return
    const first = samples[0]!
    try {
      const animation = element.animate(keyframes, {
        duration: samples.at(-1)!.at - first.at,
        // Until it starts (motion that began less than `latencyMs` ago), the first sample.
        fill: 'backwards',
        id: glideAnimationId,
      })
      // Set rather than left to the next rendering update, which would cancel it for its
      // successor before it had begun. In the past for all but the first samples of a motion.
      track.animation = animation
      animation.startTime = first.at + glide.latencyMs
    } catch {
      // Some engines accept the effect but reject setting the start time.
      track.animation?.cancel()
      track.animation = null
    }
  }

  const schedule = () => {
    if (!frame && !destroyed) frame = view.requestAnimationFrame(flush)
  }

  const flush = (frameAt: number) => {
    frame = 0
    const gap = frameAt - lastFrameAt
    lastFrameAt = frameAt
    // A longer gap is the time between two motions.
    if (gap > 0 && gap < 50) {
      gaps.push(gap)
      if (gaps.length > timedFrames) gaps.shift()
      if (gaps.length >= 3) fast = median(gaps) < glide.fastFrameMs
    }
    // The first frames are only timed, so the first motion knows how the page is painted.
    if (++probes < 4) schedule()
    if (fast) {
      for (const [element, track] of tracks) drop(element, track)
      return
    }
    const now = doc.timeline.currentTime
    // What the compositor is showing now, in sample time.
    const shown = (typeof now === 'number' ? now : frameAt) - glide.latencyMs
    for (const [element, track] of tracks) {
      const samples = track.samples
      let played = 0
      while (played + 1 < samples.length && samples[played + 1]!.at <= shown) played += 1
      if (played > 0) samples.splice(0, played)
      // Everything written has shown: its animation has ended on the value that is inline.
      if (!element.isConnected) drop(element, track)
      else if (samples.at(-1)!.at <= shown) {
        tracks.delete(element)
        // The last inline mutation could have been captured under the previous
        // effect. There is no style mutation when playback exposes the final value.
        if (track.animation) settled?.(element)
      } else if (track.stale) play(element, track)
    }
    if (tracks.size > 0) schedule()
  }
  schedule()

  return {
    get lead() {
      return fast ? 0 : glide.latencyMs - glide.glassMs
    },
    set(element, style, at) {
      if (style === null) {
        const track = tracks.get(element)
        if (track) drop(element, track)
        return
      }
      writeInline(element, style)
      if (destroyed) return
      // Keeps the rendering updates timed while fast, so playback returns if they slow down.
      schedule()
      if (fast) return
      let track = tracks.get(element)
      if (!track) {
        track = { samples: [], animation: null, stale: false }
        tracks.set(element, track)
      }
      const last = track.samples.at(-1)
      const next = last ? { ...last.style, ...style } : { ...style }
      if (last) {
        if (properties.every((key) => last.style[key] === next[key])) return
        if (at <= last.at) {
          track.stale = true
          // Written twice in one tick: the later value is the tick's.
          last.style = next
          return
        }
        // It held its last value until a tick ago rather than drifting here since.
        if (at - last.at > glide.restMs) track.samples.push({ ...last, at: at - glide.tickMs })
      }
      track.samples.push({ at, style: next })
      track.stale = true
    },
    destroy() {
      destroyed = true
      if (frame) view.cancelAnimationFrame(frame)
      frame = 0
      for (const [element, track] of tracks) drop(element, track)
    },
  }
}
