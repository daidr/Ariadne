/**
 * Small WebGL2 helpers shared by the render passes. Every offscreen texture in the renderer is
 * stored "y down": row 0 is the top of what it holds, so CSS coordinates map to texel rows
 * without flipping. Only the default framebuffer (the canvas the placeholders copy from) is
 * bottom-up, and the glass pass accounts for that in its fragment-to-local mapping.
 */

export type GL = WebGL2RenderingContext

export interface PendingProgram {
  readonly name: string
  readonly program: WebGLProgram
  readonly vs: WebGLShader
  readonly fs: WebGLShader
}

/** Start compiling and linking a program without blocking on LINK_STATUS. */
export function beginProgram(
  gl: GL,
  name: string,
  vertex: string,
  fragment: string,
): PendingProgram {
  const program = gl.createProgram()
  const vs = gl.createShader(gl.VERTEX_SHADER)
  const fs = gl.createShader(gl.FRAGMENT_SHADER)
  if (!vs || !fs) {
    if (vs) gl.deleteShader(vs)
    if (fs) gl.deleteShader(fs)
    gl.deleteProgram(program)
    throw new Error(`Could not create the ${name} shader`)
  }
  gl.shaderSource(vs, vertex)
  gl.compileShader(vs)
  gl.shaderSource(fs, fragment)
  gl.compileShader(fs)
  gl.attachShader(program, vs)
  gl.attachShader(program, fs)
  gl.linkProgram(program)
  return { name, program, vs, fs }
}

/** Validate a program started with `beginProgram` and release its shader objects. */
export function finishProgram(gl: GL, pending: PendingProgram): WebGLProgram {
  const { name, program, vs, fs } = pending
  // Check link status once rather than stalling on each shader's COMPILE_STATUS first.
  if (!gl.getProgramParameter(program, gl.LINK_STATUS) && !gl.isContextLost()) {
    const vsFailed = !gl.getShaderParameter(vs, gl.COMPILE_STATUS)
    const fsFailed = !gl.getShaderParameter(fs, gl.COMPILE_STATUS)
    const vsLog = vsFailed ? (gl.getShaderInfoLog(vs) ?? '') : ''
    const fsLog = fsFailed ? (gl.getShaderInfoLog(fs) ?? '') : ''
    const linkLog = gl.getProgramInfoLog(program) ?? ''
    gl.deleteShader(vs)
    gl.deleteShader(fs)
    gl.deleteProgram(program)
    if (vsFailed) throw new Error(`The ${name} vertex shader did not compile: ${vsLog}`)
    if (fsFailed) throw new Error(`The ${name} fragment shader did not compile: ${fsLog}`)
    throw new Error(`The ${name} shader did not link: ${linkLog}`)
  }
  gl.deleteShader(vs)
  gl.deleteShader(fs)
  return program
}

/** `KHR_parallel_shader_compile`'s query, in case the extension object leaves it out. */
const COMPLETION_STATUS_KHR = 0x91b1

/**
 * The query that tells whether a link has finished without waiting for it, or null where the
 * driver links synchronously (`KHR_parallel_shader_compile` is missing) and a link can't be
 * watched: there, the first status check after `linkProgram` waits for it.
 */
export function completionQuery(gl: GL): number | null {
  const extension = gl.getExtension('KHR_parallel_shader_compile') as {
    COMPLETION_STATUS_KHR?: number
  } | null
  if (!extension) return null
  return extension.COMPLETION_STATUS_KHR ?? COMPLETION_STATUS_KHR
}

/**
 * Whether `finishProgram` would return at once: the link is done (or failed), or can't be watched
 * (`query` null), or the context is gone (and every status reads null).
 */
export function linkDone(gl: GL, pending: PendingProgram, query: number | null): boolean {
  if (query === null) return true
  return gl.getProgramParameter(pending.program, query) !== false
}

/** Release a pending program that will never be finished (disposed before first use). */
export function abortProgram(gl: GL, pending: PendingProgram | null | undefined): void {
  if (!pending) return
  gl.deleteShader(pending.vs)
  gl.deleteShader(pending.fs)
  gl.deleteProgram(pending.program)
}

export function compileProgram(
  gl: GL,
  name: string,
  vertex: string,
  fragment: string,
): WebGLProgram {
  return finishProgram(gl, beginProgram(gl, name, vertex, fragment))
}

/** Uniform locations by name, looked up once per program. */
export function uniforms<const Names extends readonly string[]>(
  gl: GL,
  program: WebGLProgram,
  names: Names,
): Record<Names[number], WebGLUniformLocation | null> {
  const out = {} as Record<Names[number], WebGLUniformLocation | null>
  for (const name of names) out[name as Names[number]] = gl.getUniformLocation(program, name)
  return out
}

export interface Target {
  readonly texture: WebGLTexture
  readonly framebuffer: WebGLFramebuffer
  readonly width: number
  readonly height: number
}

/** An RGBA8 texture with a framebuffer, linear filtering and clamped edges. */
export function createTarget(gl: GL, width: number, height: number): Target {
  const texture = gl.createTexture()
  gl.bindTexture(gl.TEXTURE_2D, texture)
  gl.texStorage2D(gl.TEXTURE_2D, 1, gl.RGBA8, width, height)
  setSampling(gl, gl.LINEAR)
  const framebuffer = gl.createFramebuffer()
  gl.bindFramebuffer(gl.FRAMEBUFFER, framebuffer)
  gl.framebufferTexture2D(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.TEXTURE_2D, texture, 0)
  gl.bindFramebuffer(gl.FRAMEBUFFER, null)
  return { texture, framebuffer, width, height }
}

export function deleteTarget(gl: GL, target: Target | null | undefined): void {
  if (!target) return
  gl.deleteTexture(target.texture)
  gl.deleteFramebuffer(target.framebuffer)
}

export function setSampling(gl: GL, filter: number): void {
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, filter)
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, filter)
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE)
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE)
}

/**
 * A float texture used as a table the shaders read with texelFetch: scroll offsets, clips and
 * surface transforms. Grown by reallocation, so callers re-upload after `ensure` reports growth.
 */
export class DataTexture {
  texture: WebGLTexture
  width: number
  height = 0

  constructor(
    private readonly gl: GL,
    width: number,
  ) {
    this.width = width
    this.texture = gl.createTexture()
  }

  /** Upload `data` (RGBA float texels, row-major at `width` texels per row). */
  upload(data: Float32Array, texels: number): void {
    const gl = this.gl
    const rows = Math.max(1, Math.ceil(texels / this.width))
    gl.bindTexture(gl.TEXTURE_2D, this.texture)
    if (rows > this.height) {
      // Grow in powers of two so a list that keeps growing reallocates rarely.
      let height = Math.max(1, this.height)
      while (height < rows) height *= 2
      this.height = height
      gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA32F, this.width, height, 0, gl.RGBA, gl.FLOAT, null)
      setSampling(gl, gl.NEAREST)
    }
    // These flags would otherwise rescale the table by its fourth component.
    gl.pixelStorei(gl.UNPACK_PREMULTIPLY_ALPHA_WEBGL, false)
    gl.pixelStorei(gl.UNPACK_FLIP_Y_WEBGL, false)
    if (rows === 1) {
      // Single-row tables (scroll offsets, small clip/owner tables) upload only their live texels.
      const width = Math.min(this.width, Math.max(1, texels))
      const needed = width * 4
      const upload = data.length >= needed ? data : pad(data, needed)
      gl.texSubImage2D(gl.TEXTURE_2D, 0, 0, 0, width, 1, gl.RGBA, gl.FLOAT, upload, 0)
    } else {
      const needed = rows * this.width * 4
      const padded = data.length >= needed ? data : pad(data, needed)
      gl.texSubImage2D(gl.TEXTURE_2D, 0, 0, 0, this.width, rows, gl.RGBA, gl.FLOAT, padded, 0)
    }
  }

  dispose(): void {
    this.gl.deleteTexture(this.texture)
  }
}

/** Uploads are synchronous, so one zero-padded copy serves every table. */
let padding = new Float32Array(0)

function pad(data: Float32Array, length: number): Float32Array {
  if (padding.length < length) padding = new Float32Array(length)
  padding.set(data)
  padding.fill(0, data.length, length)
  return padding
}
