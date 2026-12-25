import type {
  BackdropReading,
  BoxShadow,
  PreparedMotion,
  DisplayListPatch,
  FrameMessage,
  FrameUpdate,
  Material,
  Shape,
  SurfaceFrame,
} from '../protocol'
import { Atlas } from './atlas'
import { isSmall } from '../core/adapt'
import { materialReach } from '../core/material'
import { DisplayList, surfaceScale } from './display-list'
import { FrostCache, frostReach, type Frost } from './frost'
import {
  abortProgram,
  completionQuery,
  createTarget,
  deleteTarget,
  type GL,
  linkDone,
  type PendingProgram,
  type Target,
} from './gl'
import {
  arrangeShapes,
  frostGamma,
  GlassPass,
  readBounds,
  variantOf,
  warmOrder,
  type ShapeSet,
} from './glass'
import { BackdropMeter } from './measure'
import { ItemPainter } from './painter'
import {
  contains,
  covers,
  EMPTY,
  expand,
  fromRect,
  intersect,
  intersects,
  isEmpty,
  placeholderDamage,
  toPixels,
  holding,
  union,
  withBox,
  withPainted,
  type Box,
  type Region,
} from './rect'

/**
 * One frame, start to finish:
 *
 * 1. Plan (CPU only). Surfaces are grouped into levels: a surface sits one level above the
 *    highest lower-ranked surface it overlaps. Level 0's backdrop is the page; level L's is
 *    level L-1's plus the glass and items of the level L-1 surfaces. Each level
 *    gets a signature of everything its pixels depend on and the region its surfaces read.
 * 2. Backdrops. The page texture is repainted only in the region glass reads, and only when the
 *    display list or scrolling changed or glass moved beyond what was painted. A higher level
 *    copies the level below and draws the lower surfaces over it, again only when needed; when
 *    no lower surface overlaps what it reads, it simply reuses the level below.
 * 3. Frost for frosted surfaces, cached per backdrop.
 * 4. Glass for every surface whose inputs changed, into a region of the shared GL canvas, then
 *    `drawImage` into its placeholder canvas. A surface's inputs are its own frame and the page
 *    and lower surfaces only where it reads, so an unchanged placeholder is never re-presented.
 */

/** Extra CSS px repainted around what glass reads, so small moves reuse the backdrop. */
const MARGIN = 64
/** The GL canvas's size is a multiple of this. */
const CANVAS_STEP = 32
/** Frames of history the GL canvas is sized for when it shrinks. */
const SHRINK_AFTER_FRAMES = 12
// transferToImageBitmap snapshots the entire buffer. Keep a short hysteresis
// for a collapsing panel, without paying panel-sized copies for the next scroll.
const LARGE_SHRINK_AFTER_FRAMES = 6

export interface Timings {
  redrawn?: number[]
  underlay: number
  frost: number
  glass: number
  copy: number
  surfaces: number
  /** Of `surfaces`, how many were redrawn only in part, and the device px redrawn in all. */
  partial: number
  pixels: number
}

interface Slot {
  readonly canvas: OffscreenCanvas
  readonly context: OffscreenCanvasRenderingContext2D
  /** Hash of the inputs of what the placeholder shows (NaN: nothing); equal inputs skip drawing. */
  signatureLo: number
  signatureHi: number
  labels: Target | null
  labelSignature: string
  /** What the placeholder shows, in parts, so a frame redraws only the part that changed. */
  shown: Shown | null
  /** Last `globalCompositeOperation` written to `context`, reset when the canvas resizes. */
  compositeOp: 'copy' | 'source-over'
}

/**
 * A placeholder's pixels, by what they depend on. `whole`: inputs that change every pixel (size,
 * shadow, labels). `inside`: what shows only inside the shapes (the backdrop where the glass
 * reads, where it is on screen, and the material's frost and tone). `shapes`: one hash per shape
 * (lo, hi, lo, hi, ...), and `boxes` the local CSS px each one's change reaches (its shadow, lens
 * ring and merging).
 */
interface Shown {
  /** Device pixels the shader could have written, including shadow and rings. */
  readonly painted: Box
  readonly wholeLo: number
  readonly wholeHi: number
  readonly insideLo: number
  readonly insideHi: number
  readonly shapes: readonly number[]
  readonly boxes: readonly Box[]
}

/** A region of the GL canvas (x, y, size) to copy into a placeholder at (dx, dy). */
interface Copy {
  readonly slot: Slot
  readonly x: number
  readonly y: number
  readonly width: number
  readonly height: number
  readonly dx: number
  readonly dy: number
  /** The placeholder's size; a copy smaller than it leaves the rest as it was. */
  readonly canvasWidth: number
  readonly canvasHeight: number
}

/** One surface to draw into the GL canvas: where, from which backdrop, with which frost. */
interface Job {
  readonly plan: Plan
  readonly x: number
  readonly y: number
  readonly region: Box
  readonly backdrop: Target
  readonly frost: Frost | null
  readonly labels: { texture: WebGLTexture; map: readonly [number, number, number, number] } | null
  /** Its backdrop's and frost's order of first use this frame (-1: no frost), to sort by. */
  readonly backdropKey: number
  readonly frostKey: number
}

/** What a surface's material implies, kept while the surface keeps the same material object. */
interface MaterialFacts {
  readonly material: Material
  /** Hash of the whole material, and of what shows outside the shapes (kind, appearance, shadow). */
  readonly lo: number
  readonly hi: number
  readonly wholeLo: number
  readonly wholeHi: number
  /** Frost sigma rounded to half px (0: none), its gamma, and how far past a read it reaches. */
  readonly sigma: number
  readonly gamma: number
  readonly frostReach: number
  /** How far the shadow reaches past a body, CSS px (0: no shadow). */
  readonly shadowReach: number
}

/** What a surface's shapes imply, kept while the surface keeps the same shapes array. */
interface ShapeFacts {
  readonly shapes: readonly Shape[]
  readonly set: ShapeSet
  /** Local CSS px: where the glass reads, its bodies, and its shapes with the merge and outline. */
  readonly read: Box
  readonly body: Box
  readonly inside: Box
  /** Hash of every shape, and one per arranged shape with its merge (lo, hi, lo, hi, ...). */
  readonly lo: number
  readonly hi: number
  readonly hashes: readonly number[]
}

interface Facts {
  readonly material: MaterialFacts
  readonly shapes: ShapeFacts
  /** Local CSS px the shader touches, and how far each shape's change reaches (see `Shown`). */
  readonly draw: Box
  readonly boxes: readonly Box[]
}

interface Plan {
  readonly surface: SurfaceFrame
  readonly facts: Facts
  readonly set: ShapeSet
  readonly scale: readonly [number, number]
  /** Screen CSS px the glass reads from its backdrop. */
  readonly read: Box
  /** Screen CSS px the backdrop must be valid over (reads plus the frost's reach). */
  readonly paint: Box
  /** Screen CSS px the surface's canvas covers. */
  readonly footprint: Box
  /** Frost sigma rounded to half px (0: none). */
  readonly sigma: number
  readonly gamma: number
  /** Placeholder size in device px. */
  readonly width: number
  readonly height: number
  readonly dpr: number
  /** Shader scissor in placeholder pixels, shared by damage tracking and drawing. */
  painted: Box
  level: number
  /** This frame's hashes: the surface itself, what its placeholder shows, and its backdrop. */
  selfLo: number
  selfHi: number
  lo: number
  hi: number
  backdropLo: number
  backdropHi: number
}

interface Layer {
  target: Target | null
  signature: string
  /** Where the layer holds what its signature says, CSS px. */
  valid: Region
  usedAt: number
}

/** What a level reads: a texture, the key frost is cached under, its signature and validity. */
interface Level {
  readonly key: string
  readonly signature: string
  /** `signature` as a hash, which the level above chains from. */
  readonly lo: number
  readonly hi: number
  layer: Layer
}

interface Gpu {
  readonly painter: ItemPainter
  readonly frost: FrostCache
  readonly glass: GlassPass
  readonly meter: BackdropMeter
}

/** The programs a renderer starts with, linking (see `Renderer.start`). */
interface Starting {
  readonly item: PendingProgram
  readonly frost: { down: PendingProgram; blur: PendingProgram }
  readonly glass: PendingProgram
  readonly measure: PendingProgram
}

export class Renderer {
  readonly list = new DisplayList()
  readonly atlas: Atlas
  private gpu: Gpu | null = null
  /** Programs still linking before the first frame can be drawn (see `start`). */
  private starting: Starting | null = null
  private readonly slots = new Map<number, Slot>()
  /**
   * Each attached surface's material and shapes as last posted: frames leave them out while they
   * stay the same (see `SurfaceUpdate`). Kept through a lost context.
   */
  private readonly kept = new Map<number, { material: Material; shapes: readonly Shape[] }>()
  /** Each attached surface's `Facts`, made again only for a new material or shapes object. */
  private readonly facts = new Map<number, Facts>()
  private page: Layer = { target: null, signature: '', valid: [], usedAt: 0 }
  private layers: Layer[] = []
  private sceneWidth = 0
  private sceneHeight = 0
  private scrollVersion = 0
  private lastOffsets: Float32Array = new Float32Array(0)
  private frameIndex = 0
  private compactedAt = -Infinity
  /** The GL canvas size each of the last frames needed, a ring of SHRINK_AFTER_FRAMES. */
  private readonly recentWidths = new Float64Array(SHRINK_AFTER_FRAMES)
  private readonly recentHeights = new Float64Array(SHRINK_AFTER_FRAMES)
  private recentCount = 0
  private recentNext = 0
  private readonly maxTexture: number
  private readonly maxCanvas: number
  /** Scratch reused by every frame (one frame renders at a time). */
  private readonly planned = new Set<number>()
  private readonly regions = new Map<Plan, Box>()
  private readonly spots = new Map<Plan, [number, number]>()
  private readonly frostNeed = new Map<string, Box[]>()
  private readonly frosts = new Map<string, Frost>()
  private readonly copies: Copy[] = []
  private readonly jobs: Job[] = []
  private readonly sortedJobs: Job[] = []
  private readonly textureOrder = new Map<WebGLTexture, number>()
  private readonly ownerById = new Map<number, SurfaceFrame>()
  private ownerBuf = new Float32Array(0)

  constructor(
    private readonly canvas: OffscreenCanvas,
    private gl: GL,
    private readonly desynchronized: boolean,
  ) {
    this.atlas = new Atlas(gl)
    this.maxTexture = gl.getParameter(gl.MAX_TEXTURE_SIZE) as number
    const dims = gl.getParameter(gl.MAX_VIEWPORT_DIMS) as Int32Array
    this.maxCanvas = Math.min(this.maxTexture, dims[0] ?? 4096, dims[1] ?? 4096, 8192)
    // Every program starts linking now, so drivers that can link them side by side do. Where a
    // link can't be watched, the first status check waits for it anyway: finish them here.
    this.starting = beginGpu(gl)
    if (completionQuery(gl) === null) this.start()
  }

  /**
   * Whether the renderer can draw, taking in its startup programs once they have linked. Where
   * links can be watched (`KHR_parallel_shader_compile`) this never waits: the worker asks again
   * later and meanwhile handles what the page sends (canvases, display lists, bitmap uploads).
   * The backdrop meter isn't waited for: the first frames' readings are taken once it links.
   * Throws if a program failed to compile.
   */
  start(): boolean {
    if (this.gpu) return true
    const starting = this.starting
    if (!starting || this.gl.isContextLost()) return false
    const query = completionQuery(this.gl)
    // In the order they were started, which is the order a serial driver links them in.
    for (const pending of [starting.item, starting.frost.down, starting.frost.blur, starting.glass])
      if (!linkDone(this.gl, pending, query)) return false
    this.starting = null
    this.gpu = finishGpu(this.gl, starting)
    return true
  }

  /**
   * Link the next glass variant this scene may draw (see `warmOrder`) ahead of its first use, and
   * take in those that finished. Returns whether there is more to do: call again later. Where links
   * can't be watched each call links one variant, holding the worker until it is done.
   */
  warm(motion: Iterable<PreparedMotion>): boolean {
    const glass = this.gpu?.glass
    if (!glass || this.gl.isContextLost()) return false
    if (glass.settle()) return true
    if (!glass.warmNext(warmOrder(motion))) return false
    return true
  }

  /** Whether `start` has yet to take in its programs (false once started, or lost meanwhile). */
  get startPending(): boolean {
    return this.starting !== null && !this.gl.isContextLost()
  }

  /** Whether background links can be watched (see `warm`), so warming never holds the worker. */
  get linksInBackground(): boolean {
    return this.gpu?.glass.parallel ?? false
  }

  attach(id: number, canvas: OffscreenCanvas): void {
    this.detach(id)
    // Every surface is drawn into one GL canvas and copied out by region. Alternatives measured
    // earlier: bitmaprenderer placeholders fed by a GL canvas resized to each
    // surface cost about 1 ms per resize in Chromium and a readback per surface in Gecko; cropping
    // one snapshot with createImageBitmap is slower everywhere; drawing the GL canvas itself into
    // each placeholder resolves it once per surface. WebKit copies every placeholder on commit
    // whatever its context, so there the number of placeholders updated per frame is what counts.
    const context = canvas.getContext('2d', { alpha: true, desynchronized: this.desynchronized })
    if (!context) throw new Error('Cannot present glass without a worker 2D canvas')
    this.slots.set(id, {
      canvas,
      context,
      signatureLo: NaN,
      signatureHi: NaN,
      labels: null,
      labelSignature: '',
      shown: null,
      compositeOp: 'source-over',
    })
  }

  detach(id: number): void {
    this.kept.delete(id)
    this.facts.delete(id)
    const slot = this.slots.get(id)
    if (!slot) return
    deleteTarget(this.gl, slot.labels)
    this.slots.delete(id)
  }

  /**
   * The frame `update` describes, with every surface's material and shapes filled in from the
   * last ones posted for it. Fills `update` in place: it is the caller's own copy.
   */
  complete(update: FrameUpdate): FrameMessage {
    const surfaces = update.surfaces as readonly {
      readonly id: number
      material?: Material
      shapes?: readonly Shape[]
    }[]
    let missing = 0
    for (const surface of surfaces) {
      const last = this.kept.get(surface.id)
      const material = surface.material ?? last?.material
      const shapes = surface.shapes ?? last?.shapes
      if (!material || !shapes) {
        missing += 1
        continue
      }
      if (last) {
        last.material = material
        last.shapes = shapes
      } else this.kept.set(surface.id, { material, shapes })
      surface.material = material
      surface.shapes = shapes
    }
    // A surface never posted whole has nothing to draw with.
    const whole = missing
      ? update.surfaces.filter((surface) => surface.material && surface.shapes)
      : update.surfaces
    return { ...update, surfaces: whole as readonly SurfaceFrame[] }
  }

  display(patch: DisplayListPatch): void {
    this.list.apply(patch, this.atlas)
    // Packing the atlas again uploads every bitmap, so it's done at most once a second.
    const now = performance.now()
    if (now - this.compactedAt > 1000 && this.atlas.compact()) this.compactedAt = now
    for (const id of this.atlas.dropped) {
      console.warn(`liquid-glass: bitmap ${id} does not fit the texture atlas and is not drawn`)
    }
    this.atlas.dropped.clear()
  }

  /** The context is gone: forget every GPU object (they are invalid) until it is restored. */
  lose(): void {
    // Every GL object of the lost context is gone with it, pending programs too.
    this.starting = null
    this.gpu = null
  }

  /** Recreate GPU state and upload everything again from what the worker kept. */
  restore(gl: GL): void {
    this.gl = gl
    this.atlas.restore(gl)
    this.list.invalidate()
    this.page = { target: null, signature: '', valid: [], usedAt: 0 }
    this.layers = []
    this.sceneWidth = 0
    this.sceneHeight = 0
    for (const slot of this.slots.values()) {
      forget(slot)
      slot.labels = null
      slot.labelSignature = ''
    }
    this.starting = beginGpu(gl)
    // Recovery is rare: finish at once rather than keep a restored context waiting for frames.
    const starting = this.starting
    this.starting = null
    this.gpu = finishGpu(gl, starting)
  }

  /** Whether backdrop readings are on their way back from the GPU (see `readings`). */
  get measuring(): boolean {
    return this.gpu?.meter.busy ?? false
  }

  /** Milliseconds until the worker should next poll `readings()`, or -1 when idle. */
  nextReadingPollMs(pollMs: number): number {
    return this.gpu?.meter.nextPollMs(pollMs) ?? -1
  }

  /** Backdrop readings whose readback has completed since the last call. Never waits. */
  readings(): BackdropReading[] {
    const gpu = this.gpu
    if (!gpu || this.gl.isContextLost()) return []
    return gpu.meter.collect()
  }

  get lost(): boolean {
    return this.gpu === null || this.gl.isContextLost()
  }

  render(frame: FrameMessage): Timings {
    const timings: Timings = {
      underlay: 0,
      frost: 0,
      glass: 0,
      copy: 0,
      surfaces: 0,
      partial: 0,
      pixels: 0,
    }
    const gpu = this.gpu
    if (!gpu || this.gl.isContextLost()) return timings
    const gl = this.gl
    this.frameIndex += 1
    gpu.frost.beginFrame()

    const { width: vw, height: vh, dpr } = frame.viewport
    if (vw <= 0 || vh <= 0) return timings
    // The backdrop is at device resolution unless the viewport is larger than a texture can be.
    const scale = Math.min(dpr, this.maxTexture / vw, this.maxTexture / vh)
    const pw = Math.max(1, Math.round(vw * scale))
    const ph = Math.max(1, Math.round(vh * scale))
    if (pw !== this.sceneWidth || ph !== this.sceneHeight) this.resizeScene(pw, ph)
    const view: Box = [0, 0, vw, vh]
    let started = performance.now()

    const viewport = { width: vw, height: vh }

    // Display list and per-frame tables. The display list rewrites its offsets every frame, so
    // they are kept in `lastOffsets`, which only changes when they do.
    const scrolled = this.list.scrollOffsets(frame.scroll)
    const scrolling = !sameFloats(scrolled, this.lastOffsets)
    if (scrolling) {
      this.scrollVersion += 1
      if (this.lastOffsets.length !== scrolled.length)
        this.lastOffsets = new Float32Array(scrolled.length)
      this.lastOffsets.set(scrolled)
    }
    const offsets = this.lastOffsets
    this.list.assignAnchors(frame.surfaces, offsets)
    this.list.assignAnchors(frame.offscreen, offsets)

    // 1. Plan. A surface that neither shows nor reads anything on screen is left out: it changes
    // nothing anyone sees, and nothing else depends on it. Its placeholder (and any the page
    // didn't send) forgets what it shows, so it is drawn whole once it is back on screen.
    const plans: Plan[] = []
    const planned = this.planned
    planned.clear()
    for (const surface of frame.surfaces) {
      const slot = this.slots.get(surface.id)
      if (!slot) continue
      const plan = planSurface(surface, this.factsFor(surface), view, dpr)
      if (isEmpty(plan.footprint) && isEmpty(plan.paint)) continue
      plans.push(plan)
      planned.add(surface.id)
    }
    for (const [id, slot] of this.slots) if (!planned.has(id)) forget(slot)
    plans.sort((a, b) => a.surface.rank - b.surface.rank || a.surface.id - b.surface.id)
    for (const plan of plans) {
      const { material, shapes } = plan.facts
      hash.begin()
      hashSurfaceWith(hash, plan.surface, shapes.lo, shapes.hi, material.lo, material.hi)
      const owned = this.list.ownerVersion(plan.surface.id)
      hash.exact(owned)
      if (plan.surface.labelsInGlass || owned) hash.exact(this.scrollVersion)
      hash.finish()
      plan.selfLo = hash.lo
      plan.selfHi = hash.hi
    }
    // A surface only needs to sit a level above the lower-ranked surfaces it overlaps (it reads
    // where they are, or they read where it is). Surfaces that don't overlap share a level, so
    // the number of backdrop layers is how deep glass is stacked, not how many surfaces there
    // are: 32 cards gliding over a page are two or three levels, not 32.
    const groups: Plan[][] = []
    plans.forEach((plan, index) => {
      let level = 0
      for (let other = 0; other < index; other += 1) {
        const below = plans[other]
        if (!below || below.surface.rank >= plan.surface.rank || below.level < level) continue
        if (intersects(below.footprint, plan.paint) || intersects(plan.footprint, below.paint))
          level = below.level + 1
      }
      plan.level = level
      ;(groups[level] ??= []).push(plan)
    })
    // What each level's backdrop must hold: where its surfaces read, and what the levels above
    // need of it. Kept as separate boxes, so far apart glass repaints only what is behind it.
    const need: Region[] = groups.map(() => [])
    for (let level = groups.length - 1; level >= 0; level -= 1) {
      let region: Region = need[level + 1] ?? []
      for (const plan of groups[level] ?? []) region = withBox(region, intersect(plan.paint, view))
      need[level] = region
    }
    const levels: Level[] = []
    for (let level = 0; level < groups.length; level += 1) {
      const below = levels[level - 1]
      if (!below) {
        hash.begin()
        hash.exact(this.list.pageVersion)
        hash.exact(this.scrollVersion)
        hash.exact(pw)
        hash.exact(ph)
        hash.finish()
        levels.push({
          key: 'page',
          signature: `${this.list.pageVersion}:${this.scrollVersion}:${pw}x${ph}`,
          lo: hash.lo,
          hi: hash.hi,
          layer: this.page,
        })
        continue
      }
      const lower = groups[level - 1] ?? []
      const mine = need[level] ?? []
      if (!lower.some((plan) => mine.some((box) => intersects(plan.footprint, box)))) {
        levels.push(below)
        continue
      }
      const layer = (this.layers[level] ??= {
        target: null,
        signature: '',
        valid: [],
        usedAt: 0,
      })
      // The layer depends on the lower surfaces that can draw where it holds pixels or is about
      // to (`need` and the margin composed around it), so glass moving elsewhere keeps it.
      hash.begin()
      hash.pair(below.lo, below.hi)
      for (const plan of lower)
        if (reaches(plan.footprint, layer.valid, mine)) hash.pair(plan.selfLo, plan.selfHi)
      hash.finish()
      levels.push({
        key: `layer${level}`,
        signature: `${hash.lo}:${hash.hi}`,
        lo: hash.lo,
        hi: hash.hi,
        layer,
      })
    }
    // Frost is shared by surfaces that read the same backdrop at the same sigma close to one
    // another; surfaces far apart each get their own, so nothing between them is frosted.
    const frostNeed = this.frostNeed
    frostNeed.clear()
    for (const plan of plans) {
      const level = levels[plan.level]
      if (!level || plan.sigma <= 0) continue
      const id = frostId(level, plan.sigma, plan.gamma)
      const boxes = frostNeed.get(id)
      if (boxes) boxes.push(plan.read)
      else frostNeed.set(id, [plan.read])
    }
    // What each placeholder shows depends only on the page where it reads and on the lower
    // surfaces that overlap that region (with everything they depend on in turn): a lens gliding
    // at one end of the page must not redraw, and re-present, glass at the other end.
    // A lower surface enters as its own final hash, so this is one step per surface however deep
    // the glass is stacked.
    for (const plan of plans) {
      hash.begin()
      hash.exact(this.list.pageStamp(plan.paint, this.lastOffsets, scale))
      // At sub-CSS-pixel resolution the antialias footprint can exceed
      // the padding on a clip. Conservatively track all scrolls there.
      if (scale < 1) hash.exact(this.scrollVersion)
      else this.list.hashScroll(hash, plan.paint, offsets)
      for (const lower of plans) {
        if (lower === plan) break
        if (lower.surface.rank < plan.surface.rank && intersects(lower.footprint, plan.paint))
          hash.pair(lower.lo, lower.hi)
      }
      hash.finish()
      const readLo = hash.lo
      const readHi = hash.hi
      const screen = plan.surface.screen
      hash.begin()
      hash.pair(readLo, readHi)
      hash.exact(screen.x)
      hash.exact(screen.y)
      hash.exact(screen.width)
      hash.exact(screen.height)
      hash.exact(this.sceneWidth)
      hash.exact(this.sceneHeight)
      hash.finish()
      plan.backdropLo = hash.lo
      plan.backdropHi = hash.hi
      hash.begin()
      hash.pair(readLo, readHi)
      hash.pair(plan.selfLo, plan.selfHi)
      hash.exact(plan.dpr)
      hash.exact(this.sceneWidth)
      hash.exact(this.sceneHeight)
      hash.finish()
      plan.lo = hash.lo
      plan.hi = hash.hi
    }
    const dirty = plans.filter((plan) => {
      const slot = this.slots.get(plan.surface.id)
      if (!slot) return false
      // Off screen but reading what is on it: it still shapes the plan, but has nothing to show.
      if (isEmpty(plan.footprint)) {
        forget(slot)
        return false
      }
      return slot.signatureLo !== plan.lo || slot.signatureHi !== plan.hi
    })
    // The device px of each dirty placeholder that differ from what it shows: often much less
    // than all of it (a lens moving in a still bar; glass moving with its shadow unchanged), and
    // sometimes nothing (only its opacity changed, which CSS applies). Only that is drawn, sent
    // through the GL canvas and copied, which is what presenting costs in Gecko and WebKit.
    const regions = this.regions
    regions.clear()
    const drawn: Plan[] = []
    for (const plan of dirty) {
      const slot = this.slots.get(plan.surface.id)
      if (!slot) continue
      const region = this.changedRegion(plan, slot)
      if (isEmpty(region)) {
        slot.signatureLo = plan.lo
        slot.signatureHi = plan.hi
        continue
      }
      regions.set(plan, region)
      drawn.push(plan)
    }
    timings.surfaces = drawn.length
    if (frame.trace) timings.redrawn = drawn.map((plan) => plan.surface.id)
    // Nothing on screen changed: no GL work, no snapshot of the GL canvas, no placeholder commits.
    if (!drawn.length) {
      this.sweep(gpu)
      return timings
    }
    // Let drivers compile the visible variants together, overlapping backdrop preparation.
    for (const plan of drawn) if (plan.set.shapes.length) gpu.glass.prepare(plan.set)
    gpu.painter.sync(this.list, this.atlas, this.list.clipVersion)
    gpu.painter.setFrame(offsets, this.scrollVersion, () =>
      this.ownerTable(frame.surfaces, offsets),
    )
    const spots = this.place(drawn, regions)
    // Used only when the dirty surfaces don't all fit the GL canvas at once (then spots is empty).
    const overflow = new Packer(this.canvas.width, this.canvas.height)

    // 2-4, level by level.
    const frosts = this.frosts
    frosts.clear()
    const frostFor = (plan: Plan, level: Level): Frost | null => {
      if (plan.sigma <= 0) return null
      // One frost per backdrop, sigma and gamma, made at once for every surface reading it.
      const id = frostId(level, plan.sigma, plan.gamma)
      let frost = frosts.get(id)
      if (!frost) {
        const at = performance.now()
        const target = level.layer.target
        if (!target) return null
        frost = gpu.frost.ensure(
          level.key,
          { target, signature: level.signature, valid: level.layer.valid },
          plan.sigma,
          plan.gamma,
          frostNeed.get(id) ?? [plan.read],
          viewport,
        )
        frosts.set(id, frost)
        timings.frost += performance.now() - at
      }
      return frost
    }
    const copies = this.copies
    copies.length = 0
    // Every backdrop and frost is made first, then every surface is drawn into the GL canvas in
    // one go, then what is behind them is measured. Each switch between render targets ends a
    // pass on the GPU, and a pass on a target costs loading and storing it, so drawing surface
    // by surface (frost, canvas, measure, frost, canvas, measure) paid for the canvas each time.
    const jobs = this.jobs
    jobs.length = 0
    this.textureOrder.clear()

    // Levels above the highest dirty surface are not needed this frame.
    const top = drawn.reduce((most, plan) => Math.max(most, plan.level), -1)
    // A changed scroll signature invalidates the cache on the next step.
    // plan.paint already includes the full refraction and Gaussian kernel.
    const margin = scrolling ? 0 : MARGIN
    for (let index = 0; index <= top; index += 1) {
      const level = levels[index]
      const group = groups[index]
      if (!level || !group) continue
      started = performance.now()
      if (index === 0) this.ensurePage(gpu, level, need[0] ?? [], scale, view, margin)
      else if (level.key !== levels[index - 1]?.key) {
        this.ensureLayer(
          gpu,
          level,
          levels[index - 1],
          groups[index - 1] ?? [],
          need[index] ?? [],
          scale,
          view,
          viewport,
          frostFor,
          margin,
        )
      }
      level.layer.usedAt = this.frameIndex
      timings.underlay += performance.now() - started

      for (const plan of group) {
        const region = regions.get(plan)
        const slot = this.slots.get(plan.surface.id)
        if (!region || !slot) continue
        const target = level.layer.target
        if (!target) continue
        const width = region[2] - region[0]
        const height = region[3] - region[1]
        if (width !== plan.width || height !== plan.height) timings.partial += 1
        timings.pixels += width * height
        const frost = frostFor(plan, level)
        started = performance.now()
        let spot = spots.get(plan) ?? overflow.place(width, height)
        if (!spot) {
          // More than the GL canvas holds: present what is drawn so far and start over at its top.
          this.drawJobs(gpu, jobs, viewport)
          jobs.length = 0
          timings.copy += this.copy(copies)
          copies.length = 0
          overflow.reset()
          spot = overflow.place(width, height)
        }
        if (!spot) continue
        const labels = this.labelsFor(gpu, plan, slot, scale)
        // The placeholder's origin in the GL canvas, so that `region` lands on `spot`.
        const origin = [spot[0] - region[0], spot[1] - region[1]] as const
        jobs.push({
          plan,
          x: origin[0],
          y: origin[1],
          region,
          backdrop: target,
          frost,
          labels,
          backdropKey: this.textureKey(target.texture),
          frostKey: frost ? this.textureKey(frost.texture) : -1,
        })
        slot.signatureLo = plan.lo
        slot.signatureHi = plan.hi
        copies.push({
          slot,
          x: spot[0],
          y: spot[1],
          width,
          height,
          dx: region[0],
          dy: region[1],
          canvasWidth: plan.width,
          canvasHeight: plan.height,
        })
        timings.glass += performance.now() - started
      }
    }
    this.drawJobs(gpu, jobs, viewport)
    gl.disable(gl.SCISSOR_TEST)
    timings.copy += this.copy(copies)
    gpu.meter.flush()
    gl.disable(gl.SCISSOR_TEST)
    this.sweep(gpu)
    return timings
  }

  /**
   * Drop every scene-specific surface, backdrop, display list and bitmap while keeping the WebGL2
   * context, compiled shaders and straight-alpha probe warm so the next scene starts instantly.
   */
  reset(): void {
    const gl = this.gl
    for (const slot of this.slots.values()) deleteTarget(gl, slot.labels)
    this.slots.clear()
    this.kept.clear()
    this.facts.clear()
    deleteTarget(gl, this.page.target)
    for (const layer of this.layers) deleteTarget(gl, layer?.target)
    this.page = { target: null, signature: '', valid: [], usedAt: 0 }
    this.layers = []
    this.sceneWidth = 0
    this.sceneHeight = 0
    this.scrollVersion = 0
    this.lastOffsets = new Float32Array(0)
    this.frameIndex = 0
    this.compactedAt = -Infinity
    this.recentCount = 0
    this.recentNext = 0
    this.list.reset()
    this.atlas.reset()
    if (this.gpu) {
      this.gpu.painter.reset()
      this.gpu.frost.reset()
      this.gpu.meter.reset()
    }
  }

  dispose(): void {
    const gl = this.gl
    if (this.gpu) {
      this.gpu.painter.dispose()
      this.gpu.frost.dispose()
      this.gpu.glass.dispose()
      this.gpu.meter.dispose()
    }
    if (this.starting) {
      const { item, frost, glass, measure } = this.starting
      for (const pending of [item, frost.down, frost.blur, glass, measure])
        abortProgram(gl, pending)
      this.starting = null
    }
    deleteTarget(gl, this.page.target)
    for (const layer of this.layers) deleteTarget(gl, layer?.target)
    for (const slot of this.slots.values()) deleteTarget(gl, slot.labels)
    this.atlas.dispose()
    this.slots.clear()
    gl.getExtension('WEBGL_lose_context')?.loseContext()
  }

  private resizeScene(width: number, height: number): void {
    this.gpu?.meter.forget()
    deleteTarget(this.gl, this.page.target)
    for (const layer of this.layers) deleteTarget(this.gl, layer?.target)
    this.page = { target: null, signature: '', valid: [], usedAt: 0 }
    this.layers = []
    this.sceneWidth = width
    this.sceneHeight = height
  }

  /** `surface`'s facts, made again for what is a new object since its last frame. */
  private factsFor(surface: SurfaceFrame): Facts {
    const known = this.facts.get(surface.id)
    if (
      known &&
      known.material.material === surface.material &&
      known.shapes.shapes === surface.shapes
    )
      return known
    const material =
      known && known.material.material === surface.material
        ? known.material
        : materialFacts(surface.material)
    const shapes =
      known && known.shapes.shapes === surface.shapes ? known.shapes : shapeFacts(surface)
    const reachKept =
      known !== undefined &&
      known.shapes === shapes &&
      known.material.shadowReach === material.shadowReach
    const facts: Facts = {
      material,
      shapes,
      draw: reachKept ? known.draw : localDrawBounds(shapes.set, material.shadowReach),
      boxes: reachKept ? known.boxes : changeBoxes(shapes.set, material.shadowReach),
    }
    this.facts.set(surface.id, facts)
    return facts
  }

  /** The order `texture` was first drawn from this frame. */
  private textureKey(texture: WebGLTexture): number {
    let key = this.textureOrder.get(texture)
    if (key === undefined) {
      key = this.textureOrder.size
      this.textureOrder.set(texture, key)
    }
    return key
  }

  /** Per owner slot: where its surface is now and how far its base scroller has moved. */
  private ownerTable(surfaces: readonly SurfaceFrame[], offsets: Float32Array): Float32Array {
    const slots = this.list.ownerSlots()
    const needed = Math.max(1, slots.size) * 8
    if (this.ownerBuf.length !== needed) this.ownerBuf = new Float32Array(needed)
    else this.ownerBuf.fill(0)
    const table = this.ownerBuf
    const byId = this.ownerById
    byId.clear()
    for (const surface of surfaces) byId.set(surface.id, surface)
    for (const [owner, slot] of slots) {
      if (owner === 0) continue
      const surface = byId.get(owner)
      const base = this.list.ownerBaseScroller(owner)
      const o = slot * 8
      if (surface) {
        const [sx, sy] = surfaceScale(surface)
        table[o] = surface.screen.x
        table[o + 1] = surface.screen.y
        table[o + 2] = sx
        table[o + 3] = sy
      } else {
        table[o + 2] = 1
        table[o + 3] = 1
      }
      table[o + 4] = offsets[base * 4] ?? 0
      table[o + 5] = offsets[base * 4 + 1] ?? 0
    }
    byId.clear()
    return table
  }

  /**
   * The device px of a dirty placeholder whose pixels differ from what it shows (see `Shown`),
   * and remember what it will show. All painted pixels when size, shadow or labels changed. Else:
   * the shapes, if the backdrop or the material's tone changed (inside the shapes; outside them,
   * shadows, rings and outlines depend only on the shapes and the shadow), and around each shape
   * that changed, before and after, as far as its change reaches.
   */
  private changedRegion(plan: Plan, slot: Slot): Box {
    const surface = plan.surface
    const set = plan.set
    const { material, boxes } = plan.facts
    const shapes = plan.facts.shapes.hashes
    const full: Box = [0, 0, plan.width, plan.height]
    const count = set.shapes.length
    hash.begin()
    hash.exact(plan.width)
    hash.exact(plan.height)
    hash.exact(plan.dpr)
    hash.exact(surface.bleed.length)
    for (const side of surface.bleed) hash.exact(side)
    hash.exact(surface.size.width)
    hash.exact(surface.size.height)
    // Outside the shapes only the shadow, the outline and lens rings show, and of the material
    // they use only its kind, appearance and shadow; the rest (frost, tone, dim, which adapting
    // changes) shows inside the shapes, like the backdrop.
    hash.pair(material.wholeLo, material.wholeHi)
    hash.flag(surface.labelsInGlass)
    if (surface.labelsInGlass) {
      hash.exact(this.list.ownerVersion(surface.id))
      hash.exact(this.scrollVersion)
    }
    // A morph adds/removes whole bodies, but the pixels outside the old and
    // new silhouettes stay clear. Lens and label topology still needs a full copy.
    const bodiesOnly = !surface.labelsInGlass && set.bodyEnd === count
    hash.flag(bodiesOnly)
    if (!bodiesOnly) {
      hash.exact(set.bodyEnd)
      hash.exact(set.lensEnd)
      hash.exact(count)
    }
    hash.finish()
    const wholeLo = hash.lo
    const wholeHi = hash.hi
    hash.begin()
    hash.pair(plan.backdropLo, plan.backdropHi)
    hash.pair(material.lo, material.hi)
    hash.finish()
    const insideLo = hash.lo
    const insideHi = hash.hi
    const before = slot.shown
    const painted = placeholderPixels(plan)
    plan.painted = painted
    slot.shown = { wholeLo, wholeHi, insideLo, insideHi, shapes, boxes, painted }
    if (!before || before.wholeLo !== wholeLo || before.wholeHi !== wholeHi) {
      const resized = slot.canvas.width !== plan.width || slot.canvas.height !== plan.height
      return placeholderDamage(full, painted, before?.painted, resized)
    }
    // Refraction, frost, tone and the one-pixel outline: inside the shapes, a few px past them.
    let local: Box =
      before.insideLo !== insideLo || before.insideHi !== insideHi
        ? plan.facts.shapes.inside
        : EMPTY
    // Unchanged arrays hold unchanged shapes: there is nothing to compare.
    if (before.shapes !== shapes || before.boxes !== boxes) {
      const topologyChanged = before.boxes.length !== count
      for (let index = 0; index < Math.max(count, before.boxes.length); index += 1) {
        if (
          !topologyChanged &&
          shapes[index * 2] === before.shapes[index * 2] &&
          shapes[index * 2 + 1] === before.shapes[index * 2 + 1]
        )
          continue
        local = union(local, union(boxes[index] ?? EMPTY, before.boxes[index] ?? EMPTY))
      }
    }
    if (isEmpty(local)) return EMPTY
    // A lens shows what is under it magnified and shifted: a change anywhere under it changes
    // all of it (and a lens it grows into, in turn).
    for (let grown = true; grown;) {
      grown = false
      for (let index = set.bodyEnd; index < set.lensEnd; index += 1) {
        const lens = boxes[index]
        if (!lens || contains(local, lens) || !intersects(local, lens)) continue
        local = union(local, lens)
        grown = true
      }
    }
    const [top, , , left] = surface.bleed
    const region = toPixels(
      expand([local[0] + left, local[1] + top, local[2] + left, local[3] + top], 1 / plan.dpr),
      plan.dpr,
      plan.width,
      plan.height,
    )
    return placeholderDamage(region, painted, before.painted)
  }

  /** Paint the page into `level`'s layer where `need` asks. */
  private ensurePage(
    gpu: Gpu,
    level: Level,
    need: Region,
    scale: number,
    view: Box,
    margin: number,
  ): void {
    const layer = level.layer
    const current = layer.signature === level.signature && layer.target !== null
    const missing = current ? need.filter((box) => !covers(layer.valid, box)) : need
    if (!missing.length) return
    const gl = this.gl
    layer.target ??= createTarget(gl, this.sceneWidth, this.sceneHeight)
    const painted: Box[] = []
    const [r, g, b, a] = this.list.backdrop
    for (const box of missing) {
      const pixels = toPixels(
        intersect(expand(box, margin), view),
        scale,
        this.sceneWidth,
        this.sceneHeight,
      )
      if (isEmpty(pixels)) continue
      gl.bindFramebuffer(gl.FRAMEBUFFER, layer.target.framebuffer)
      gl.viewport(0, 0, this.sceneWidth, this.sceneHeight)
      gl.enable(gl.SCISSOR_TEST)
      gl.scissor(pixels[0], pixels[1], pixels[2] - pixels[0], pixels[3] - pixels[1])
      gl.clearColor(r * a, g * a, b * a, a)
      gl.clear(gl.COLOR_BUFFER_BIT)
      gpu.painter.paint(
        0,
        layer.target,
        { space: 0, localOrigin: [0, 0], scale, region: pixels },
        this.atlas,
      )
      painted.push(pixelsToCss(pixels, scale))
    }
    // Only what was painted: frost and the levels above read no pixel outside it.
    layer.valid = withPainted(current ? layer.valid : [], painted)
    layer.signature = level.signature
  }

  private ensureLayer(
    gpu: Gpu,
    level: Level,
    below: Level | undefined,
    lower: readonly Plan[],
    need: Region,
    scale: number,
    view: Box,
    viewport: { readonly width: number; readonly height: number },
    frostFor: (plan: Plan, level: Level) => Frost | null,
    margin: number,
  ): void {
    const layer = level.layer
    const source = below?.layer.target
    if (!below || !source) return
    const current = layer.signature === level.signature && layer.target !== null
    const missing = current ? need.filter((box) => !covers(layer.valid, box)) : need
    if (!missing.length) return
    const gl = this.gl
    const target = (layer.target ??= createTarget(gl, this.sceneWidth, this.sceneHeight))
    const composed: Box[] = []
    const regions: { region: Box; pixels: Box }[] = []
    for (const box of missing) {
      const region = intersect(
        intersect(expand(box, margin), holding(below.layer.valid, box)),
        view,
      )
      const pixels = toPixels(region, scale, this.sceneWidth, this.sceneHeight)
      if (!isEmpty(pixels)) regions.push({ region, pixels })
    }
    // Frost and labels are made before the layer is touched, so drawing into it is one pass, and
    // only for the surfaces drawn into it.
    const prepared: { plan: Plan; labels: Job['labels']; frost: Frost | null }[] = []
    for (const plan of lower) {
      if (!regions.some(({ region }) => intersects(plan.footprint, region))) continue
      const slot = this.slots.get(plan.surface.id)
      prepared.push({
        plan,
        labels: slot ? this.labelsFor(gpu, plan, slot, scale) : null,
        frost: frostFor(plan, below),
      })
    }
    for (const { region, pixels } of regions) {
      gl.disable(gl.SCISSOR_TEST)
      gl.bindFramebuffer(gl.READ_FRAMEBUFFER, source.framebuffer)
      gl.bindFramebuffer(gl.DRAW_FRAMEBUFFER, target.framebuffer)
      gl.blitFramebuffer(
        pixels[0],
        pixels[1],
        pixels[2],
        pixels[3],
        pixels[0],
        pixels[1],
        pixels[2],
        pixels[3],
        gl.COLOR_BUFFER_BIT,
        gl.NEAREST,
      )
      gl.bindFramebuffer(gl.READ_FRAMEBUFFER, null)
      gl.bindFramebuffer(gl.DRAW_FRAMEBUFFER, null)
      // When surfaces on this level do not overlap each other (the normal case for distinct
      // ranks), draw all glass in one batch, then paint all their items in one batch: no GL
      // program/framebuffer ping-pong between surfaces.
      let disjoint = true
      for (let a = 0; a < prepared.length && disjoint; a += 1) {
        const fa = prepared[a]!.plan.footprint
        if (!intersects(fa, region)) continue
        for (let b = a + 1; b < prepared.length; b += 1) {
          const fb = prepared[b]!.plan.footprint
          if (intersects(fb, region) && intersects(fa, fb)) {
            disjoint = false
            break
          }
        }
      }
      gpu.glass.beginBatch()
      if (disjoint) {
        const owners: number[] = []
        for (const { plan, labels, frost } of prepared) {
          if (!intersects(plan.footprint, region)) continue
          const surface = plan.surface
          const [kx, ky] = plan.scale
          gpu.glass.draw({
            surface,
            set: plan.set,
            framebuffer: target.framebuffer,
            targetWidth: this.sceneWidth,
            targetHeight: this.sceneHeight,
            scissor: toPixels(
              intersect(plan.footprint, region),
              scale,
              this.sceneWidth,
              this.sceneHeight,
            ),
            fragToLocal: [
              1 / (scale * kx),
              1 / (scale * ky),
              -surface.screen.x / kx,
              -surface.screen.y / ky,
            ],
            pixel: 1 / (scale * Math.min(kx, ky)),
            backdrop: source.texture,
            viewport,
            frost,
            labels,
            blend: true,
            opacity: surface.opacity,
            materialLo: plan.facts.material.lo,
            materialHi: plan.facts.material.hi,
          })
          if (!(surface.labelsInGlass && labels) && gpu.painter.hasItems(surface.id))
            owners.push(surface.id)
        }
        gpu.glass.endBatch()
        if (owners.length) {
          gpu.painter.paintMany(
            owners,
            target,
            { space: 0, localOrigin: [0, 0], scale, region: pixels },
            this.atlas,
          )
        }
      } else {
        for (const { plan, labels, frost } of prepared) {
          if (!intersects(plan.footprint, region)) continue
          const surface = plan.surface
          const [kx, ky] = plan.scale
          gpu.glass.draw({
            surface,
            set: plan.set,
            framebuffer: target.framebuffer,
            targetWidth: this.sceneWidth,
            targetHeight: this.sceneHeight,
            scissor: toPixels(
              intersect(plan.footprint, region),
              scale,
              this.sceneWidth,
              this.sceneHeight,
            ),
            fragToLocal: [
              1 / (scale * kx),
              1 / (scale * ky),
              -surface.screen.x / kx,
              -surface.screen.y / ky,
            ],
            pixel: 1 / (scale * Math.min(kx, ky)),
            backdrop: source.texture,
            viewport,
            frost,
            labels,
            blend: true,
            opacity: surface.opacity,
            materialLo: plan.facts.material.lo,
            materialHi: plan.facts.material.hi,
          })
          // Items on the surface (its DOM content) sit over its glass, unless the glass drew them.
          if (!(surface.labelsInGlass && labels) && gpu.painter.hasItems(surface.id)) {
            gpu.glass.endBatch()
            gpu.painter.paint(
              surface.id,
              target,
              { space: 0, localOrigin: [0, 0], scale, region: pixels },
              this.atlas,
            )
            gpu.glass.beginBatch()
          }
        }
        gpu.glass.endBatch()
      }
      composed.push(pixelsToCss(pixels, scale))
    }
    layer.valid = withPainted(current ? layer.valid : [], composed)
    layer.signature = level.signature
  }

  /** A surface's own items in its canvas space, for glass that draws its labels. */
  private labelsFor(
    gpu: Gpu,
    plan: Plan,
    slot: Slot,
    scale: number,
  ): { texture: WebGLTexture; map: readonly [number, number, number, number] } | null {
    const surface = plan.surface
    if (!surface.labelsInGlass || !gpu.painter.hasItems(surface.id)) return null
    const gl = this.gl
    // Retain the higher-resolution glyphs through magnification. This texture
    // stays cached while the lens moves, and needs no room for glass shadows.
    const magnified =
      plan.set.shapes[0]?.selectionColor &&
      plan.dpr < 2 &&
      Math.max(plan.width, plan.height) * 2 <= this.maxTexture
    const dpr = plan.dpr * (magnified ? 2 : 1)
    const top = magnified ? 1 : surface.bleed[0]
    const left = magnified ? 1 : surface.bleed[3]
    const width = magnified ? Math.ceil((surface.size.width + 2) * dpr) : plan.width
    const height = magnified ? Math.ceil((surface.size.height + 2) * dpr) : plan.height
    if (!slot.labels || slot.labels.width !== width || slot.labels.height !== height) {
      deleteTarget(gl, slot.labels)
      slot.labels = createTarget(gl, width, height)
      slot.labelSignature = ''
    }
    const signature = `${this.list.ownerVersion(surface.id)}:${this.scrollVersion}:${surface.bleed.join(',')}:${dpr}:${scale}`
    if (slot.labelSignature !== signature) {
      gl.bindFramebuffer(gl.FRAMEBUFFER, slot.labels.framebuffer)
      gl.disable(gl.SCISSOR_TEST)
      gl.clearColor(0, 0, 0, 0)
      gl.clear(gl.COLOR_BUFFER_BIT)
      gpu.painter.paint(
        surface.id,
        slot.labels,
        { space: 1, localOrigin: [left, top], scale: dpr, region: [0, 0, width, height] },
        this.atlas,
      )
      slot.labelSignature = signature
    }
    return {
      texture: slot.labels.texture,
      map: [dpr / width, dpr / height, (left * dpr) / width, (top * dpr) / height],
    }
  }

  /**
   * Draw the collected surfaces into the GL canvas, then measure what is behind them. The canvas
   * is cleared whole and once: it holds nothing worth keeping (its last frame was handed over),
   * and a whole clear starts the pass without loading the canvas first.
   */
  private drawJobs(
    gpu: Gpu,
    jobs: readonly Job[],
    viewport: { readonly width: number; readonly height: number },
  ): void {
    if (!jobs.length) return
    const gl = this.gl
    gl.bindFramebuffer(gl.FRAMEBUFFER, null)
    gl.viewport(0, 0, this.canvas.width, this.canvas.height)
    gl.disable(gl.SCISSOR_TEST)
    gl.clearColor(0, 0, 0, 0)
    gl.clear(gl.COLOR_BUFFER_BIT)
    // Each job replaces its own rectangle of the canvas, so the order they are drawn in doesn't
    // show: drawn by program, backdrop, frost and material, one draw leaves most of the state
    // the next needs. They are measured in the order they came, which decides who waits when
    // more surfaces than the meter holds are measured in one frame.
    const sorted = this.sortedJobs
    sorted.length = 0
    for (const job of jobs) sorted.push(job)
    sorted.sort(byDrawState)
    // Nothing but glass draws between here and the end of the batch.
    gpu.glass.beginBatch()
    for (const job of sorted) this.drawPlaceholder(gpu, job, viewport)
    gpu.glass.endBatch()
    sorted.length = 0
    for (const { plan, backdrop } of jobs) {
      const body = bodyScreenBox(plan)
      if (!isEmpty(body)) gpu.meter.measure(plan.surface.id, backdrop.texture, body, viewport)
    }
  }

  /**
   * Draw the job's `region` (device px of the placeholder) of a surface's glass into the GL
   * canvas, with the placeholder's origin at the job's (x, y) there (outside the canvas when
   * only a part is drawn).
   */
  private drawPlaceholder(
    gpu: Gpu,
    { plan, x, y, region, backdrop, frost, labels }: Job,
    viewport: { readonly width: number; readonly height: number },
  ): void {
    const surface = plan.surface
    const { dpr } = plan
    const [top, , , left] = surface.bleed
    const canvasHeight = this.canvas.height
    // The canvas's framebuffer is bottom-up: canvas row y is GL row (height - 1 - y).
    // The DOM already applies opacity. A first frame in a fade-in can have opacity
    // zero and still needs real pixels before the page hands off its labels.
    if (plan.set.shapes.length === 0) return
    const local = intersect(plan.painted, region)
    if (isEmpty(local)) return
    gpu.glass.draw({
      surface,
      set: plan.set,
      framebuffer: null,
      targetWidth: this.canvas.width,
      targetHeight: canvasHeight,
      scissor: [
        x + local[0],
        canvasHeight - y - local[3],
        x + local[2],
        canvasHeight - y - local[1],
      ],
      fragToLocal: [1 / dpr, -1 / dpr, -x / dpr - left, (canvasHeight - y) / dpr - top],
      pixel: 1 / dpr,
      backdrop: backdrop.texture,
      viewport,
      frost,
      labels,
      blend: false,
      opacity: 1,
      materialLo: plan.facts.material.lo,
      materialHi: plan.facts.material.hi,
    })
  }

  /** Copy drawn regions of the GL canvas into their placeholders. Returns ms spent. */
  private copy(copies: readonly Copy[]): number {
    if (!copies.length) return 0
    const started = performance.now()
    // One snapshot of the GL canvas for every placeholder: drawing the canvas itself into each
    // would make the browser resolve its whole drawing buffer once per surface.
    const frame = this.canvas.transferToImageBitmap()
    for (const { slot, x, y, width, height, dx, dy, canvasWidth, canvasHeight } of copies) {
      const context = slot.context
      if (slot.canvas.width !== canvasWidth || slot.canvas.height !== canvasHeight) {
        slot.canvas.width = canvasWidth
        slot.canvas.height = canvasHeight
        // Resizing resets the 2D context state back to "source-over".
        slot.compositeOp = 'source-over'
      }
      if (width === canvasWidth && height === canvasHeight) {
        if (slot.compositeOp !== 'copy') {
          context.globalCompositeOperation = 'copy'
          slot.compositeOp = 'copy'
        }
      } else {
        // "copy" would clear the rest of the placeholder: replace only this region.
        if (slot.compositeOp !== 'source-over') {
          context.globalCompositeOperation = 'source-over'
          slot.compositeOp = 'source-over'
        }
        context.clearRect(dx, dy, width, height)
      }
      context.drawImage(frame, x, y, width, height, dx, dy, width, height)
    }
    frame.close()
    return performance.now() - started
  }

  /**
   * Where each dirty surface is drawn in the GL canvas, sized for this frame. The whole canvas is
   * snapshot every frame (transferToImageBitmap), which costs in proportion to its area in some
   * engines (Gecko reads it back), so it is kept close to what the dirty surfaces need: it grows
   * at once, and shrinks after a run of smaller frames. Resizing
   * reallocates the drawing buffer, so it is not done every frame. Empty when they don't fit
   * even the largest canvas: the caller then packs as it goes and copies when full.
   */
  private place(plans: readonly Plan[], regions: Map<Plan, Box>): Map<Plan, [number, number]> {
    const spots = this.spots
    spots.clear()
    if (!plans.length) return spots
    let area = 0
    let widest = 0
    let panelWidth = 0
    let panelHeight = 0
    const sorted = plans.map((plan) => {
      const r = regions.get(plan) ?? [0, 0, plan.width, plan.height]
      let w = r[2] - r[0]
      let h = r[3] - r[1]
      const { size, material } = plan.surface
      if (plan.set.shapes.some((shape) => shape.taperMerge)) {
        // Reserve the spring's path and shadow, not the whole finger-pull
        // allowance. A real stretch still fits via the dirty bounds above.
        const margin = 2 * materialReach(material)
        w = Math.max(w, Math.min(plan.width, Math.ceil((size.width + margin) * plan.dpr)))
        h = Math.max(h, Math.min(plan.height, Math.ceil((size.height + margin) * plan.dpr)))
      } else if (
        material.shadow &&
        plan.set.bodyEnd > 1 &&
        !isSmall(size.width, size.height, false)
      ) {
        // The popup and trigger share a surface until they merge. Reserve the
        // panel's final scissor once, with a step for the spring overshoot.
        // The rail can use the spare space while the panel is still growing.
        const margin = 2 * plan.facts.material.shadowReach
        panelWidth = Math.max(
          panelWidth,
          Math.min(plan.width, (size.width + margin) * plan.dpr + CANVAS_STEP),
        )
        panelHeight = Math.max(
          panelHeight,
          Math.min(plan.height, (size.height + margin) * plan.dpr + CANVAS_STEP),
        )
      }
      area += w * h
      widest = Math.max(widest, w)
      return { plan, w, h }
    })
    // Tallest first, then widest; ties keep their order (sort is stable).
    sorted.sort((a, b) => b.h - a.h || b.w - a.w)
    const pack = (width: number, height: number): boolean => {
      spots.clear()
      const packer = new Packer(width, height)
      for (const { plan, w, h } of sorted) {
        const spot = packer.place(w, h)
        if (!spot) return false
        spots.set(plan, spot)
      }
      return true
    }
    // A tall menu usually animates alone. The square packing heuristic leaves
    // a wide unused strip that WebKit still snapshots on every frame. Try a
    // narrow packing as well when a button changes alongside the menu.
    const narrow = Math.min(this.maxCanvas, roundUp(Math.max(widest, CANVAS_STEP), CANVAS_STEP))
    const heightAt = (width: number) => {
      const dry = new Packer(width, this.maxCanvas)
      for (const { w, h } of sorted) if (!dry.place(w, h)) return Infinity
      return roundUp(Math.max(dry.used, CANVAS_STEP), CANVAS_STEP)
    }
    let width =
      sorted.length === 1
        ? narrow
        : Math.min(this.maxCanvas, Math.max(narrow, roundUp(Math.sqrt(area) * 1.25, CANVAS_STEP)))
    let height = heightAt(width)
    if (narrow < width) {
      const compact = heightAt(narrow)
      if (compact * narrow < height * width) {
        width = narrow
        height = compact
      }
    }
    width = Math.min(this.maxCanvas, Math.max(width, roundUp(panelWidth, CANVAS_STEP)))
    height = Math.min(this.maxCanvas, Math.max(height, roundUp(panelHeight, CANVAS_STEP)))
    // The size the last frames needed: shrinking to less would only grow again.
    this.recentWidths[this.recentNext] = width
    this.recentHeights[this.recentNext] = height
    this.recentNext = (this.recentNext + 1) % SHRINK_AFTER_FRAMES
    this.recentCount = Math.min(this.recentCount + 1, SHRINK_AFTER_FRAMES)
    let keepWidth = 0
    let keepHeight = 0
    const areaNow = this.canvas.width * this.canvas.height
    // A growing popup can use its whole placeholder again. On dismissal its
    // shadow drops. Wait for the small tail before reallocating the drawing
    // buffer, so resizing doesn't block behind the expensive opening frames.
    // A narrow control with generous press bleed can fill the initial buffer
    // even though subsequent frames only change a small part of it.
    const controlsOnly = plans.every(({ surface: { size } }) =>
      isSmall(size.width, size.height, false),
    )
    const large = !controlsOnly && plans.find((plan) => plan.width * plan.height > areaNow / 2)
    const closing = large && !large.surface.material.shadow
    let oversized = false
    for (let age = 1; age <= this.recentCount; age += 1) {
      const index = (this.recentNext + SHRINK_AFTER_FRAMES - age) % SHRINK_AFTER_FRAMES
      keepWidth = Math.max(keepWidth, this.recentWidths[index] ?? 0)
      keepHeight = Math.max(keepHeight, this.recentHeights[index] ?? 0)
      if (!large && age === LARGE_SHRINK_AFTER_FRAMES && areaNow > 4 * keepWidth * keepHeight) {
        this.recentCount = age
        oversized = true
        break
      }
    }
    if (this.recentCount >= SHRINK_AFTER_FRAMES) {
      oversized = areaNow > (closing ? 9 : 2) * keepWidth * keepHeight
    }
    if (!oversized && pack(this.canvas.width, this.canvas.height)) return spots
    if (this.canvas.width !== keepWidth) this.canvas.width = keepWidth
    if (this.canvas.height !== keepHeight) this.canvas.height = keepHeight
    if (!pack(this.canvas.width, this.canvas.height)) spots.clear()
    return spots
  }

  private sweep(gpu: Gpu): void {
    gpu.frost.sweep()
    for (let index = 0; index < this.layers.length; index += 1) {
      const layer = this.layers[index]
      if (layer?.target && this.frameIndex - layer.usedAt > 120) {
        gpu.meter.forget()
        deleteTarget(this.gl, layer.target)
        layer.target = null
        layer.signature = ''
        layer.valid = []
      }
    }
  }
}

/**
 * Start compiling and linking every startup shader at once so ANGLE can compile them in parallel
 * across worker threads before any status query stalls the thread.
 */
function beginGpu(gl: GL): Starting {
  return {
    item: ItemPainter.begin(gl),
    frost: FrostCache.begin(gl),
    glass: GlassPass.begin(gl),
    measure: BackdropMeter.begin(gl),
  }
}

/** The passes, from programs `beginGpu` started; the meter's may still be linking. */
function finishGpu(gl: GL, starting: Starting): Gpu {
  const { item, frost, glass, measure } = starting
  let painter: ItemPainter | null = null
  let frostCache: FrostCache | null = null
  let glassPass: GlassPass | null = null
  try {
    painter = new ItemPainter(gl, item)
    frostCache = new FrostCache(gl, frost)
    glassPass = new GlassPass(gl, glass)
    const meter = new BackdropMeter(gl, measure)
    return { painter, frost: frostCache, glass: glassPass, meter }
  } catch (error) {
    if (painter) painter.dispose()
    else abortProgram(gl, item)
    if (frostCache) frostCache.dispose()
    else {
      abortProgram(gl, frost.down)
      abortProgram(gl, frost.blur)
    }
    if (glassPass) glassPass.dispose()
    else abortProgram(gl, glass)
    abortProgram(gl, measure)
    throw error
  }
}

function planSurface(surface: SurfaceFrame, facts: Facts, view: Box, dpr: number): Plan {
  const scale = surfaceScale(surface)
  const read = intersect(toScreen(surface, scale, facts.shapes.read), view)
  const { sigma, gamma, frostReach: reach } = facts.material
  // Frost reaches 2.5 sigma and a cell past what glass reads (see frost.ts).
  const paint = sigma > 0 ? intersect(expand(read, reach), view) : read
  const [top, right, bottom, left] = surface.bleed
  const footprint = intersect(
    toScreen(surface, scale, [
      -left,
      -top,
      surface.size.width + right,
      surface.size.height + bottom,
    ]),
    view,
  )
  const limit = 8192
  return {
    surface,
    facts,
    set: facts.shapes.set,
    scale,
    read,
    paint,
    footprint,
    sigma,
    gamma,
    width: Math.min(limit, Math.max(1, Math.ceil((surface.size.width + left + right) * dpr))),
    height: Math.min(limit, Math.max(1, Math.ceil((surface.size.height + top + bottom) * dpr))),
    painted: EMPTY,
    dpr,
    level: 0,
    selfLo: 0,
    selfHi: 0,
    lo: 0,
    hi: 0,
    backdropLo: 0,
    backdropHi: 0,
  }
}

function placeholderPixels(plan: Plan): Box {
  const { surface, facts, width, height, dpr } = plan
  const [top, right, bottom, left] = surface.bleed
  const drawn = intersect(facts.draw, [
    -left,
    -top,
    surface.size.width + right,
    surface.size.height + bottom,
  ])
  return toPixels(
    [drawn[0] + left, drawn[1] + top, drawn[2] + left, drawn[3] + top],
    dpr,
    width,
    height,
  )
}

/** A box in the surface's local CSS px on screen. */
function toScreen(surface: SurfaceFrame, scale: readonly [number, number], box: Box): Box {
  if (isEmpty(box)) return EMPTY
  return [
    surface.screen.x + box[0] * scale[0],
    surface.screen.y + box[1] * scale[1],
    surface.screen.x + box[2] * scale[0],
    surface.screen.y + box[3] * scale[1],
  ]
}

function materialFacts(material: Material): MaterialFacts {
  part.begin()
  hashMaterial(part, material)
  part.finish()
  const lo = part.lo
  const hi = part.hi
  part.begin()
  part.text(material.kind)
  part.text(material.appearance)
  hashShadow(part, material.shadow)
  part.finish()
  const sigma = material.frost >= 0.5 ? Math.round(material.frost * 2) / 2 : 0
  const shadow = material.shadow
  return {
    material,
    lo,
    hi,
    wholeLo: part.lo,
    wholeHi: part.hi,
    sigma,
    gamma: frostGamma(material),
    frostReach: frostReach(sigma),
    shadowReach:
      shadow && shadow.color[3] > 0
        ? 1.5 * shadow.blur +
          Math.max(Math.abs(shadow.x), Math.abs(shadow.y)) +
          Math.max(0, shadow.spread)
        : 0,
  }
}

function shapeFacts(surface: SurfaceFrame): ShapeFacts {
  const set = arrangeShapes(surface)
  const merge = set.merge.reduce((most, radius) => Math.max(most, radius), 0)
  let body: Box = EMPTY
  let inside: Box = EMPTY
  const hashes: number[] = []
  set.shapes.forEach((shape, index) => {
    const box = rectBox(shape.rect)
    if (index < set.bodyEnd) body = union(body, box)
    inside = union(inside, expand(box, merge + 3))
    part.begin()
    hashShape(part, shape)
    part.exact(set.merge[index] ?? NaN)
    part.finish()
    hashes.push(part.lo, part.hi)
  })
  part.begin()
  hashShapes(part, surface.shapes)
  part.finish()
  return {
    shapes: surface.shapes,
    set,
    read: readBounds(set),
    body,
    inside,
    lo: part.lo,
    hi: part.hi,
    hashes,
  }
}

/** The placeholder shows nothing known: its next draw is whole. */
function forget(slot: Slot): void {
  slot.signatureLo = NaN
  slot.signatureHi = NaN
  slot.shown = null
}

function rectBox(rect: { x: number; y: number; width: number; height: number }): Box {
  return fromRect(rect.x, rect.y, rect.width, rect.height)
}

/** Three sigma plus the vertical drop in lensAt, scaled to the lens height. */
function lensReach(shape: Shape): number {
  const fit = Math.min(1.5, Math.max(0.25, Math.min(shape.rect.width, shape.rect.height) / 84))
  return (shape.role === 'slider' || shape.role === 'thumb' ? 46 : 33) * fit
}

/**
 * How far past its rect a change of each shape can change pixels: a body moves its shadow and
 * outline, a lens or thumb its ring of shadow (see glass.frag), a pill only itself. Plus 3 px for
 * antialiasing and rounding, and the largest merge radius.
 */
function changeBoxes(set: ShapeSet, shadowReach: number): Box[] {
  const merge = set.merge.reduce((most, radius) => Math.max(most, radius), 0)
  return set.shapes.map((shape, index) => {
    const reach =
      index < set.bodyEnd ? shadowReach + 3 : index < set.lensEnd ? lensReach(shape) + 3 : 3
    return expand(rectBox(shape.rect), reach + merge)
  })
}

/** Local CSS px a surface's shader touches: shapes plus shadow, hairline and lens ring. */
function localDrawBounds(set: ShapeSet, shadowReach: number): Box {
  const reach = Math.max(3, shadowReach)
  let box: Box = EMPTY
  set.shapes.forEach((shape, index) => {
    let extra = reach
    if (index >= set.bodyEnd && index < set.lensEnd) {
      extra = Math.max(extra, lensReach(shape))
    }
    box = union(
      box,
      expand(fromRect(shape.rect.x, shape.rect.y, shape.rect.width, shape.rect.height), extra),
    )
  })
  return box
}

/** The screen CSS px box of a surface's body shapes, where its backdrop is measured. */
function bodyScreenBox(plan: Plan): Box {
  const box = plan.facts.shapes.body
  if (isEmpty(box)) return EMPTY
  const { screen } = plan.surface
  const [kx, ky] = plan.scale
  return intersect(plan.read, [
    screen.x + box[0] * kx,
    screen.y + box[1] * ky,
    screen.x + box[2] * kx,
    screen.y + box[3] * ky,
  ])
}

/** Jobs in an order that changes the least GL state from one draw to the next. */
function byDrawState(a: Job, b: Job): number {
  const am = a.plan.facts.material
  const bm = b.plan.facts.material
  return (
    variantOf(a.plan.set) - variantOf(b.plan.set) ||
    a.backdropKey - b.backdropKey ||
    a.frostKey - b.frostKey ||
    am.lo - bm.lo ||
    am.hi - bm.hi
  )
}

/**
 * Whether a lower surface's `footprint` can draw where a layer holds pixels (`valid`) or will
 * compose this frame (each box of `need` and the MARGIN around it, see `ensureLayer`).
 */
function reaches(footprint: Box, valid: Region, need: Region): boolean {
  if (isEmpty(footprint)) return false
  for (const box of valid) if (intersects(footprint, box)) return true
  for (const box of need) {
    if (isEmpty(box)) continue
    if (
      footprint[0] < box[2] + MARGIN &&
      box[0] - MARGIN < footprint[2] &&
      footprint[1] < box[3] + MARGIN &&
      box[1] - MARGIN < footprint[3]
    )
      return true
  }
  return false
}

const scalar = new Float64Array(1)
const scalarWords = new Uint32Array(scalar.buffer)
// Exponent all ones and a mantissa: no finite number has these words.
const NULL = 0x7ff00001
const UNDEFINED = 0x7ff00002
const TRUE = 0x7ff00003
const FALSE = 0x7ff00004
const PRESENT = 0x7ff00005
const NAN = 0x7ff00006

/**
 * A 64-bit hash in two 32-bit lanes (`lo`, `hi`), fed value by value without allocating. Every
 * value is two words, and null, undefined and non-finite numbers are words no finite number has,
 * so different inputs feed different words. `json` treats numbers as JSON.stringify does (-0 is
 * 0, non-finite is null), `exact` as String does (-0 is 0, NaN, Infinity and -Infinity apart).
 */
export class Hash {
  lo = 0
  hi = 0

  begin(): void {
    this.lo = 0x2545f491
    this.hi = 0x9e3779b9
  }

  finish(): void {
    this.lo = mix32(this.lo)
    this.hi = mix32(this.hi ^ 0x5bd1e995)
  }

  json(value: number): void {
    if (Number.isFinite(value)) this.number(value)
    else this.token(NULL)
  }

  exact(value: number): void {
    if (value !== value) this.token(NAN)
    else this.number(value)
  }

  /** A JSON value that may be missing: undefined, null, or a number. */
  optional(value: number | null | undefined): void {
    if (value === undefined) this.token(UNDEFINED)
    else if (value === null) this.token(NULL)
    else this.json(value)
  }

  flag(value: boolean | undefined): void {
    this.token(value === undefined ? UNDEFINED : value ? TRUE : FALSE)
  }

  text(value: string): void {
    this.exact(value.length)
    for (let index = 0; index < value.length; index += 1) this.word(value.charCodeAt(index))
  }

  /** A JSON array of numbers (null or missing elements are null, as in JSON). */
  numbers(values: readonly number[] | null | undefined): void {
    if (values === undefined) return this.token(UNDEFINED)
    if (values === null) return this.token(NULL)
    this.exact(values.length)
    for (const value of values) {
      if (typeof value === 'number') this.json(value)
      else this.token(NULL)
    }
  }

  /** Another hash, as one value. */
  pair(lo: number, hi: number): void {
    this.word(lo)
    this.word(hi)
  }

  present(): void {
    this.token(PRESENT)
  }

  private number(value: number): void {
    scalar[0] = value + 0
    this.word(scalarWords[0] ?? 0)
    this.word(scalarWords[1] ?? 0)
  }

  private token(token: number): void {
    this.word(token)
    this.word(token)
  }

  private word(value: number): void {
    // lo: a Murmur3 round. hi: xor, xorshift and odd multiplies, each reversible.
    let k = Math.imul(value, 0xcc9e2d51)
    k = (k << 15) | (k >>> 17)
    let lo = this.lo ^ Math.imul(k, 0x1b873593)
    lo = (lo << 13) | (lo >>> 19)
    this.lo = (Math.imul(lo, 5) + 0xe6546b64) | 0
    let hi = this.hi ^ Math.imul(value ^ (value >>> 15), 0x85ebca6b)
    hi = Math.imul(hi ^ (hi >>> 13), 0xc2b2ae35)
    this.hi = hi ^ (hi >>> 16)
  }
}

function mix32(value: number): number {
  let h = value ^ (value >>> 16)
  h = Math.imul(h, 0x85ebca6b)
  h ^= h >>> 13
  h = Math.imul(h, 0xc2b2ae35)
  return (h ^ (h >>> 16)) >>> 0
}

/** The worker renders one frame at a time, so one hash serves every signature. */
const hash = new Hash()
/** For the hashes `hash` takes in as one value (a material, shapes). */
const part = new Hash()

/** Every field of a surface, equal where JSON.stringify of it is equal. */
export function hashSurface(h: Hash, surface: SurfaceFrame): void {
  part.begin()
  hashShapes(part, surface.shapes)
  part.finish()
  const shapesLo = part.lo
  const shapesHi = part.hi
  part.begin()
  hashMaterial(part, surface.material)
  part.finish()
  hashSurfaceWith(h, surface, shapesLo, shapesHi, part.lo, part.hi)
}

/** `hashSurface`, given the hashes of the surface's shapes and material. */
function hashSurfaceWith(
  h: Hash,
  surface: SurfaceFrame,
  shapesLo: number,
  shapesHi: number,
  materialLo: number,
  materialHi: number,
): void {
  h.json(surface.id)
  h.json(surface.rank)
  h.json(surface.screen.x)
  h.json(surface.screen.y)
  h.json(surface.screen.width)
  h.json(surface.screen.height)
  h.json(surface.size.width)
  h.json(surface.size.height)
  h.pair(shapesLo, shapesHi)
  h.pair(materialLo, materialHi)
  h.json(surface.opacity)
  h.numbers(surface.bleed)
  h.flag(surface.labelsInGlass)
}

function hashShapes(h: Hash, shapes: readonly Shape[]): void {
  h.exact(shapes.length)
  for (const shape of shapes) hashShape(h, shape)
}

function hashShape(h: Hash, shape: Shape): void {
  h.text(shape.role)
  h.json(shape.rect.x)
  h.json(shape.rect.y)
  h.json(shape.rect.width)
  h.json(shape.rect.height)
  h.numbers(shape.radii)
  h.optional(shape.smoothing)
  h.json(shape.lift)
  h.json(shape.magnify)
  h.json(shape.alpha)
  h.json(shape.merge)
  h.flag(!!shape.taperMerge)
  h.numbers(shape.tint)
  if (shape.selectionColor) h.numbers(shape.selectionColor)
  h.text(shape.selectionLens ?? '')
  h.flag(!!shape.stretchLabels)
  h.json(shape.light)
}

function hashMaterial(h: Hash, material: Material): void {
  h.text(material.kind)
  h.text(material.appearance)
  h.json(material.frost)
  h.json(material.bezel)
  h.json(material.pull)
  h.json(material.falloff)
  h.json(material.dispersion)
  h.json(material.sharp)
  h.json(material.rimSharp)
  h.json(material.lift)
  h.json(material.gain)
  h.json(material.curve)
  h.json(material.saturation)
  h.json(material.shine)
  h.json(material.sheen)
  h.json(material.hairline)
  h.json(material.hairlineCap)
  h.numbers(material.tint)
  h.json(material.dim)
  hashShadow(h, material.shadow)
}

function hashShadow(h: Hash, shadow: BoxShadow | null | undefined): void {
  if (shadow === undefined) return h.optional(undefined)
  if (shadow === null) return h.optional(null)
  h.present()
  h.json(shadow.x)
  h.json(shadow.y)
  h.json(shadow.blur)
  h.json(shadow.spread)
  h.numbers(shadow.color)
}

function frostId(level: Level, sigma: number, gamma: number): string {
  return `${level.key}|${sigma}|${gamma}`
}

function pixelsToCss(pixels: Box, scale: number): Box {
  return [pixels[0] / scale, pixels[1] / scale, pixels[2] / scale, pixels[3] / scale]
}

function sameFloats(a: Float32Array, b: Float32Array): boolean {
  if (a.length !== b.length) return false
  for (let index = 0; index < a.length; index += 1) if (a[index] !== b[index]) return false
  return true
}

function roundUp(value: number, step: number): number {
  return Math.ceil(value / step) * step
}

/** Shelf packing of placeholder regions into the GL canvas, top row first. */
class Packer {
  private x = 0
  private y = 0
  private row = 0
  used = 0

  constructor(
    private readonly width: number,
    private readonly height: number,
  ) {}

  place(width: number, height: number): [number, number] | null {
    if (width > this.width || height > this.height) return null
    if (this.x + width > this.width) {
      this.y += this.row
      this.x = 0
      this.row = 0
    }
    if (this.y + height > this.height) return null
    const spot: [number, number] = [this.x, this.y]
    this.x += width
    this.row = Math.max(this.row, height)
    this.used = Math.max(this.used, this.y + this.row)
    return spot
  }

  reset(): void {
    this.x = 0
    this.y = 0
    this.row = 0
  }
}
