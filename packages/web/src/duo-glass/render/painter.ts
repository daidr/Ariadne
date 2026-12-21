import type { Atlas } from './atlas'
import { INSTANCE_FLOATS, type DisplayList, type Group } from './display-list'
import {
  beginProgram,
  DataTexture,
  finishProgram,
  type GL,
  type PendingProgram,
  uniforms,
} from './gl'
import type { Box } from './rect'
import itemsFragment from './shaders/items.frag.glsl?raw'
import itemsVertex from './shaders/items.vert.glsl?raw'

const UNIFORMS = [
  'uScroll',
  'uOwners',
  'uClips',
  'uPage',
  'uSpace',
  'uLocalOrigin',
  'uScale',
  'uTarget',
  'uCull',
  'uOnly',
] as const

/** Texture units the painter binds; other passes use their own. */
const UNIT_SCROLL = 4
const UNIT_OWNERS = 5
const UNIT_CLIPS = 6
const UNIT_PAGE = 7

export interface PaintTarget {
  readonly framebuffer: WebGLFramebuffer
  readonly width: number
  readonly height: number
}

export interface PaintOptions {
  /** 0: viewport (screen CSS px); 1: one surface's canvas space, for labels drawn in glass. */
  readonly space: 0 | 1
  /** In surface space: where the surface's local (0, 0) lands, CSS px (the bleed). */
  readonly localOrigin: readonly [number, number]
  /** Target device px per CSS px. */
  readonly scale: number
  /** Device-px region to paint; everything else is left alone. */
  readonly region: Box
  /**
   * Paint only the page's items in the scrollers this table marks (see `DisplayList.within`),
   * none of any surface's.
   */
  readonly only?: Float32Array
}

/**
 * Draws display list items (boxes, shadows, bitmaps) with instanced quads. It holds the GPU
 * copies of the instance data and of the per-frame tables the vertex shader reads: scroll
 * offsets and the current transform of every surface that owns items.
 */
export class ItemPainter {
  private readonly program: WebGLProgram
  private readonly u: Record<(typeof UNIFORMS)[number], WebGLUniformLocation | null>
  private readonly vaos = new Map<number, WebGLVertexArrayObject>()
  private readonly buffer: WebGLBuffer
  private readonly scroll: DataTexture
  private readonly scrollOnly: DataTexture
  private readonly owners: DataTexture
  private readonly clips: DataTexture
  private readonly empty: WebGLTexture
  private groups: ReadonlyMap<number, Group> = new Map()
  private clipVersion = -1
  /**
   * This frame's tables, uploaded only once a paint reads them: the scroll offsets when their
   * version moved, the owner table (built on demand) when items of a surface are painted.
   */
  private frameScroll: Float32Array = new Float32Array(4)
  private frameScrollVersion = Number.NaN
  private uploadedScrollVersion = Number.NaN
  private frameOwners: (() => Float32Array) | null = null
  private ownersStale = false

  static begin(gl: GL): PendingProgram {
    return beginProgram(gl, 'item', itemsVertex, itemsFragment)
  }

  constructor(
    private readonly gl: GL,
    pending?: PendingProgram,
  ) {
    this.program = finishProgram(gl, pending ?? ItemPainter.begin(gl))
    this.u = uniforms(gl, this.program, UNIFORMS)
    this.buffer = gl.createBuffer()
    this.scroll = new DataTexture(gl, 1024)
    this.scrollOnly = new DataTexture(gl, 1024)
    this.owners = new DataTexture(gl, 2)
    this.clips = new DataTexture(gl, 768)
    this.empty = gl.createTexture()
    gl.bindTexture(gl.TEXTURE_2D, this.empty)
    gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, 1, 1, 0, gl.RGBA, gl.UNSIGNED_BYTE, new Uint8Array(4))
    // The samplers' units never change.
    gl.useProgram(this.program)
    gl.uniform1i(this.u.uScroll, UNIT_SCROLL)
    gl.uniform1i(this.u.uOwners, UNIT_OWNERS)
    gl.uniform1i(this.u.uClips, UNIT_CLIPS)
    gl.uniform1i(this.u.uPage, UNIT_PAGE)
    // Empty tables still need storage so texelFetch has something to read.
    this.scroll.upload(new Float32Array(4), 1)
    this.scrollOnly.upload(new Float32Array(4), 1)
    this.owners.upload(new Float32Array(8), 2)
    this.clips.upload(new Float32Array(12), 3)
  }

  private clearVaos(): void {
    const gl = this.gl
    for (const vao of this.vaos.values()) gl.deleteVertexArray(vao)
    this.vaos.clear()
  }

  private vaoFor(start: number): WebGLVertexArrayObject {
    const existing = this.vaos.get(start)
    if (existing) return existing
    const gl = this.gl
    const vao = gl.createVertexArray()
    const stride = INSTANCE_FLOATS * 4
    gl.bindVertexArray(vao)
    gl.bindBuffer(gl.ARRAY_BUFFER, this.buffer)
    for (let attribute = 0; attribute < 8; attribute += 1) {
      gl.enableVertexAttribArray(attribute)
      gl.vertexAttribDivisor(attribute, 1)
      gl.vertexAttribPointer(attribute, 4, gl.FLOAT, false, stride, start * stride + attribute * 16)
    }
    this.vaos.set(start, vao)
    return vao
  }

  /** Bring instance data and the clip table up to date with the display list. */
  sync(list: DisplayList, atlas: Atlas, clipVersion: number): void {
    const gl = this.gl
    const { data, groups, rebuilt, dirtyStart, dirtyEnd } = list.instances(atlas)
    if (rebuilt) {
      gl.bindBuffer(gl.ARRAY_BUFFER, this.buffer)
      gl.bufferData(
        gl.ARRAY_BUFFER,
        data.byteLength ? data : new Float32Array(INSTANCE_FLOATS),
        gl.DYNAMIC_DRAW,
      )
      this.clearVaos()
      this.groups = groups
    } else if (dirtyEnd > dirtyStart) {
      gl.bindBuffer(gl.ARRAY_BUFFER, this.buffer)
      gl.bufferSubData(
        gl.ARRAY_BUFFER,
        dirtyStart * INSTANCE_FLOATS * 4,
        data.subarray(dirtyStart * INSTANCE_FLOATS, dirtyEnd * INSTANCE_FLOATS),
      )
    }
    if (clipVersion !== this.clipVersion) {
      const clips = list.clipData()
      this.clips.upload(clips.data, Math.max(1, clips.count) * 3)
      this.clipVersion = clipVersion
    }
  }

  /**
   * Per-frame tables: scroll offsets per scroller (equal versions hold equal offsets), and the
   * transform and base offset per owner slot, built by `owners` if a surface's items are painted.
   */
  setFrame(scrollOffsets: Float32Array, scrollVersion: number, owners: () => Float32Array): void {
    this.frameScroll = scrollOffsets
    this.frameScrollVersion = scrollVersion
    this.frameOwners = owners
    this.ownersStale = true
  }

  hasItems(owner: number): boolean {
    return (this.groups.get(owner)?.count ?? 0) > 0
  }

  /** Paint one owner's items into `target`, blended over what is there. */
  paint(owner: number, target: PaintTarget, options: PaintOptions, atlas: Atlas): void {
    const group = this.groups.get(owner)
    if (!group || group.count === 0) return
    if (!this.beginPaint(owner !== 0, target, options)) return
    const gl = this.gl
    let boundPage: WebGLTexture | null = null
    for (const run of group.runs) {
      const page = (run.page >= 0 ? atlas.texture(run.page) : null) ?? this.empty
      if (page !== boundPage) {
        this.bind(UNIT_PAGE, page)
        boundPage = page
      }
      gl.bindVertexArray(this.vaoFor(run.start))
      gl.drawArraysInstanced(gl.TRIANGLE_STRIP, 0, 4, run.count)
    }
    gl.bindVertexArray(null)
    gl.disable(gl.BLEND)
  }

  /** Paint several surface owners' items into `target` in one GL state setup. */
  paintMany(
    owners: readonly number[],
    target: PaintTarget,
    options: PaintOptions,
    atlas: Atlas,
  ): void {
    if (!owners.length) return
    if (!this.beginPaint(true, target, options)) return
    const gl = this.gl
    let boundPage: WebGLTexture | null = null
    for (let index = 0; index < owners.length; index += 1) {
      const group = this.groups.get(owners[index]!)
      if (!group || group.count === 0) continue
      for (const run of group.runs) {
        const page = (run.page >= 0 ? atlas.texture(run.page) : null) ?? this.empty
        if (page !== boundPage) {
          this.bind(UNIT_PAGE, page)
          boundPage = page
        }
        gl.bindVertexArray(this.vaoFor(run.start))
        gl.drawArraysInstanced(gl.TRIANGLE_STRIP, 0, 4, run.count)
      }
    }
    gl.bindVertexArray(null)
    gl.disable(gl.BLEND)
  }

  /** Drop scene VAOs and versions while keeping the compiled shader and GL buffers for pooling. */
  reset(): void {
    this.clearVaos()
    this.groups = new Map()
    this.clipVersion = -1
    this.frameScrollVersion = Number.NaN
    this.uploadedScrollVersion = Number.NaN
    this.frameOwners = null
    this.ownersStale = false
  }

  dispose(): void {
    const gl = this.gl
    this.clearVaos()
    gl.deleteBuffer(this.buffer)
    gl.deleteTexture(this.empty)
    this.scroll.dispose()
    this.scrollOnly.dispose()
    this.owners.dispose()
    this.clips.dispose()
    gl.deleteProgram(this.program)
  }

  private beginPaint(needsOwners: boolean, target: PaintTarget, options: PaintOptions): boolean {
    const gl = this.gl
    const [x0, y0, x1, y1] = options.region
    if (x1 <= x0 || y1 <= y0) return false
    if (!options.only && this.uploadedScrollVersion !== this.frameScrollVersion) {
      const scroll = this.frameScroll
      this.scroll.upload(scroll, Math.max(1, scroll.length / 4))
      this.uploadedScrollVersion = this.frameScrollVersion
    }
    // Only items of a surface read the owner table (slot 0, the page's, is never read).
    if (needsOwners && this.ownersStale && this.frameOwners) {
      const table = this.frameOwners()
      this.owners.upload(table, Math.max(2, table.length / 4))
      this.ownersStale = false
    }
    gl.bindFramebuffer(gl.FRAMEBUFFER, target.framebuffer)
    gl.viewport(0, 0, target.width, target.height)
    gl.enable(gl.SCISSOR_TEST)
    gl.scissor(x0, y0, x1 - x0, y1 - y0)
    gl.enable(gl.BLEND)
    gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA)
    gl.useProgram(this.program)
    const u = this.u
    gl.uniform1i(u.uSpace, options.space)
    gl.uniform2f(u.uLocalOrigin, options.localOrigin[0], options.localOrigin[1])
    gl.uniform1f(u.uScale, options.scale)
    gl.uniform2f(u.uTarget, target.width, target.height)
    gl.uniform4f(u.uCull, x0, y0, x1, y1)
    gl.uniform1i(u.uOnly, options.only ? 1 : 0)
    if (options.only) {
      this.scrollOnly.upload(options.only, Math.max(1, options.only.length / 4))
      this.bind(UNIT_SCROLL, this.scrollOnly.texture)
    } else this.bind(UNIT_SCROLL, this.scroll.texture)
    this.bind(UNIT_OWNERS, this.owners.texture)
    this.bind(UNIT_CLIPS, this.clips.texture)
    return true
  }

  private bind(unit: number, texture: WebGLTexture): void {
    const gl = this.gl
    gl.activeTexture(gl.TEXTURE0 + unit)
    gl.bindTexture(gl.TEXTURE_2D, texture)
  }
}
