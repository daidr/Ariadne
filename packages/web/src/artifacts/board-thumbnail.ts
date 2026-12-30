import { ExpiringCache } from '@ariadne/core/cache'
import type { FlowNode, Rect } from '@dou-ui/flow'
import { api } from '../api'
import { isValidPrototypeSrc } from './prototype-tweaks'

export const THUMBNAIL_LIMIT = 128
export const THUMBNAIL_TTL_MS = 10 * 60_000
export const THUMBNAIL_CONCURRENCY = 3
export const MAX_THUMBNAIL_CHARS = 256_000
export const THUMBNAIL_ROOT_MARGIN = '160px 0px'

const visibilityListeners = new Map<Element, () => void>()
let visibilityObserver: IntersectionObserver | null = null

function ensureVisibilityObserver(): IntersectionObserver | null {
  if (typeof IntersectionObserver === 'undefined') return null
  if (!visibilityObserver) {
    visibilityObserver = new IntersectionObserver(
      (entries) => {
        for (const entry of entries) {
          if (!entry.isIntersecting) continue
          const listener = visibilityListeners.get(entry.target)
          if (!listener) continue
          visibilityListeners.delete(entry.target)
          visibilityObserver?.unobserve(entry.target)
          listener()
        }
        if (visibilityListeners.size === 0 && visibilityObserver) {
          visibilityObserver.disconnect()
          visibilityObserver = null
        }
      },
      { rootMargin: THUMBNAIL_ROOT_MARGIN },
    )
  }
  return visibilityObserver
}

/**
 * Notify once when `element` enters or approaches the viewport. Shares a single
 * IntersectionObserver across all whiteboard cards; falls back immediately when unavailable.
 */
export function observeThumbnailVisibility(element: Element, onVisible: () => void): () => void {
  const observer = ensureVisibilityObserver()
  if (!observer) {
    onVisible()
    return () => {}
  }
  visibilityListeners.set(element, onVisible)
  observer.observe(element)
  return () => {
    visibilityListeners.delete(element)
    visibilityObserver?.unobserve(element)
    if (visibilityListeners.size === 0 && visibilityObserver) {
      visibilityObserver.disconnect()
      visibilityObserver = null
    }
  }
}

export interface BoardPicture {
  url: string | null
  frame: (Rect & { centeredWidth: number; centeredHeight: number }) | null
  imagesOnly: boolean
  images: string[]
  titles: string[]
}

interface Thumbnail {
  key: string
  colorMode: 'light' | 'dark'
  picture: Promise<BoardPicture | null>
  resolve(value: BoardPicture | null): void
  controller: AbortController
}

const waiting = new Map<string, Thumbnail>()
const drawn = new ExpiringCache<string, Thumbnail>(
  THUMBNAIL_LIMIT,
  THUMBNAIL_TTL_MS,
  (id, entry) => {
    waiting.delete(id)
    entry.controller.abort()
    entry.resolve(null)
  },
)
let activeWorkers = 0
let rampScheduled = false

/** A bounded queue as well as a bounded cache: evicted jobs never start rendering. */
export function boardThumbnail(
  id: string,
  updatedAt: number,
  colorMode: 'light' | 'dark',
): Promise<BoardPicture | null> {
  const key = `${updatedAt}:${colorMode}`
  const kept = drawn.get(id)
  if (kept?.key === key) return kept.picture
  let resolve!: Thumbnail['resolve']
  const picture = new Promise<BoardPicture | null>((done) => {
    resolve = done
  })
  const entry = { key, colorMode, picture, resolve, controller: new AbortController() }
  drawn.set(id, entry)
  waiting.set(id, entry)
  scheduleWorkers()
  return picture
}

export function clearBoardThumbnails(): void {
  drawn.clear()
}

function scheduleWorkers() {
  // Start the first worker synchronously so callers observe immediate dispatch and
  // abort semantics, then ramp additional concurrent workers in a microtask so a
  // synchronous burst evicts stale items before filling extra slots.
  if (activeWorkers === 0 && waiting.size > 0) {
    void runWorker()
  }
  if (!rampScheduled && activeWorkers < THUMBNAIL_CONCURRENCY && waiting.size > 0) {
    rampScheduled = true
    queueMicrotask(() => {
      rampScheduled = false
      while (activeWorkers < THUMBNAIL_CONCURRENCY && waiting.size > 0) {
        void runWorker()
      }
    })
  }
}

async function runWorker() {
  activeWorkers++
  try {
    while (waiting.size > 0) {
      const next = waiting.entries().next()
      if (next.done) break
      const [id, entry] = next.value
      waiting.delete(id)
      const timer = setTimeout(() => entry.controller.abort(), 30_000)
      try {
        const picture = await draw(id, entry.colorMode, entry.controller.signal)
        entry.resolve(drawn.peek(id) === entry ? picture : null)
      } catch {
        entry.resolve(null)
      } finally {
        clearTimeout(timer)
      }
    }
  } finally {
    activeWorkers--
  }
}

// The top-left corner of a branching diagram can be empty. Anchor the crop at
// the first visible item in reading order, relative to the exported SVG bounds.
function galleryFrame(svg: string, nodes: FlowNode[]): BoardPicture['frame'] {
  const box = svg
    .match(/<svg\b[^>]*\bviewBox="([^"]+)"/)?.[1]
    ?.split(/\s+/)
    .map(Number)
  if (!box || box.length !== 4 || !box.every(Number.isFinite)) return null
  const [left, top, width, height] = box as [number, number, number, number]
  let first: FlowNode | undefined
  for (const node of nodes) {
    // If linked screenshots fail, focus on content the SVG can actually paint.
    if (node.type === 'group' || node.type === 'image') continue
    if (!Number.isFinite(node.x) || !Number.isFinite(node.y)) continue
    if (!first || node.y < first.y || (node.y === first.y && node.x < first.x)) first = node
  }
  const centered = first?.type === 'shape' || first?.type === 'sticky'
  return {
    x: (first?.x ?? left) - left,
    y: (first?.y ?? top) - top,
    width,
    height,
    centeredWidth: centered ? (first?.width ?? 0) : 0,
    centeredHeight: centered ? (first?.height ?? 0) : 0,
  }
}

// SVGs displayed via <img> cannot load linked screenshots. Keep a bounded
// selection alongside the shared SVG, never the board or its prototype HTML.
function galleryMedia(nodes: FlowNode[]) {
  const images: string[] = []
  const titles: string[] = []
  let optionTitles: Map<string, unknown> | undefined
  for (const { type, data, parent } of nodes) {
    if (
      type === 'image' &&
      images.length < 2 &&
      isValidPrototypeSrc(data?.src) &&
      data.src.length <= 256 &&
      !images.includes(data.src)
    ) {
      images.push(data.src)
    }
    if (type === 'prototype' && titles.length < 2) {
      let title = typeof data?.title === 'string' ? data.title.trim() : ''
      if (!title && parent) {
        optionTitles ??= new Map(
          nodes.filter((n) => n.type === 'option').map((n) => [n.id, n.data?.title]),
        )
        const option = optionTitles.get(parent)
        if (typeof option === 'string') title = option.trim()
      }
      title = title.slice(0, 160)
      if (title && !titles.includes(title)) titles.push(title)
    }
    if (images.length === 2 && titles.length === 2) break
  }
  return { images, titles, imagesOnly: nodes.every((node) => node.type === 'image') }
}

async function draw(
  id: string,
  colorMode: 'light' | 'dark',
  signal: AbortSignal,
): Promise<BoardPicture | null> {
  const [{ artifact }, { renderFlowSVG }, { whiteboardExtensions }] = await Promise.all([
    api.getArtifact(id, { signal, versions: false, lightweight: true }),
    import('@dou-ui/flow'),
    import('./whiteboard-extensions'),
    import('@dou-ui/flow/style.css'),
  ])
  if (signal.aborted) return null
  const board = JSON.parse(artifact.content) as Parameters<typeof renderFlowSVG>[0]
  if (!board.nodes.length) return null
  const media = galleryMedia(board.nodes)
  const svg = await renderFlowSVG(board, {
    extensions: whiteboardExtensions(),
    colorMode,
    padding: 0,
    background: false,
  }).catch(() => null)
  if (signal.aborted) return null
  if (svg && svg.length <= MAX_THUMBNAIL_CHARS) {
    const url = `data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`
    if (url.length <= MAX_THUMBNAIL_CHARS)
      return { url, frame: galleryFrame(svg, board.nodes), ...media }
  }
  return media.images.length || media.titles.length ? { url: null, frame: null, ...media } : null
}
