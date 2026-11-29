import type { ArtifactCommentElement } from '@ariadne/core'
import type { FlowDocument, FlowNode } from '@dou-ui/flow'
import { shallowRef, type InjectionKey, type Ref } from 'vue'
import * as Y from 'yjs'
import {
  PROTOTYPE_DEFAULT_VIEWPORT_HEIGHT,
  PROTOTYPE_DEFAULT_VIEWPORT_WIDTH,
  PROTOTYPE_HEADER_HEIGHT,
  areTweakValuesEqual,
  type PrototypeNodeData,
  type PrototypeTweakSpec,
  type PrototypeTweakValues,
} from './prototype-tweaks'

export interface PrototypeTweaksPreviewEntry {
  specsKey: string
  savedKey: string
  liveValues: PrototypeTweakValues
}

export interface PrototypeTweaksSubmitOptions {
  nodeId: string
  nextDiff: PrototypeTweakValues | undefined
  prevDiff: PrototypeTweakValues | undefined
  nextSavedKey: string
  prevSavedKey: string
}

export interface PrototypePreviewStore {
  /** Bumped whenever a cached preview is written, restored, or cleared for reactive sync. */
  previewRevision: Readonly<Ref<number>>
  /** Reads the local preview cache entry for a prototype node. */
  getPreview: (nodeId: string) => PrototypeTweaksPreviewEntry | undefined
  /** Stores or updates the local preview cache entry for a prototype node. */
  setPreview: (nodeId: string, entry: PrototypeTweaksPreviewEntry) => void
  /** Clears the local preview cache entry for a prototype node. */
  clearPreview: (nodeId: string) => void
}

export interface PrototypeTweaksFeedbackBridge extends PrototypePreviewStore {
  /**
   * Commits final prototype tweak values silently to the whiteboard (through the persistent
   * whiteboard editor transaction rather than a volatile node instance) and sends them as
   * feedback immediately. Returns true if a feedback round was recorded on the server.
   */
  submitTweaks: (options: PrototypeTweaksSubmitOptions) => Promise<boolean>
  /** Reactive flag indicating a feedback send is currently in flight for this artifact. */
  sending: Readonly<Ref<boolean>>
  /** Node ID whose prototype tweaks are currently being submitted, if any. */
  sendingNodeId: Readonly<Ref<string | null>>
}

export interface PrototypeFullscreenOpenOptions {
  initialTweaksOpen?: boolean
}

export interface PrototypeFullscreenHost {
  /** Node ID of the prototype currently shown in fullscreen for this whiteboard, or null. */
  activeNodeId: Readonly<Ref<string | null>>
  open: (nodeId: string, options?: PrototypeFullscreenOpenOptions) => void
  close: () => void
  /** Whiteboard-scoped preview cache used when no ArtifactEditor tweaks bridge is provided. */
  fallbackPreview?: PrototypePreviewStore
  /** Shared fetched HTML cache for `/api/files/...` prototype sources within the whiteboard. */
  htmlCache?: Map<string, string>
}

export type PrototypeTweakDocRead =
  | { exists: false }
  | { exists: true; tweakValues: PrototypeTweakValues | undefined; definitionKey: string }

/**
 * Computes a canonical fingerprint for a prototype node's definition (`html`, `src`, `tweaks`)
 * so delayed rollback recovery never overwrites a prototype updated by AI or another collaborator.
 */
export function prototypeDefinitionKey(data: Record<string, unknown> | undefined): string {
  if (!data || typeof data !== 'object' || Array.isArray(data)) return ''
  return JSON.stringify({
    html: typeof data.html === 'string' ? data.html : null,
    src: typeof data.src === 'string' ? data.src : null,
    tweaks: Array.isArray(data.tweaks) && data.tweaks.length > 0 ? data.tweaks : null,
  })
}

/** Reads a prototype node's current `data.tweakValues` and definition fingerprint from a whiteboard Y.Doc. */
export function readDocPrototypeTweakValues(doc: Y.Doc, nodeId: string): PrototypeTweakDocRead {
  const nodes = doc.getMap('nodes')
  const fields = nodes.get(nodeId)
  if (!(fields instanceof Y.Map)) return { exists: false }
  const data = fields.get('data')
  const dataObj =
    data && typeof data === 'object' && !Array.isArray(data)
      ? (data as Record<string, unknown>)
      : undefined
  const raw = dataObj?.tweakValues
  const tweakValues =
    raw && typeof raw === 'object' && !Array.isArray(raw)
      ? (raw as PrototypeTweakValues)
      : undefined
  return { exists: true, tweakValues, definitionKey: prototypeDefinitionKey(dataObj) }
}

/**
 * Rolls back a prototype node's `data.tweakValues` in a whiteboard Y.Doc from `expectedNext`
 * to `prevDiff` only when the node still matches `expectedDefinitionKey` (when provided) and
 * still holds `expectedNext`, so concurrent remote or AI edits are never overwritten.
 */
export function rollbackDocPrototypeTweakValues(
  doc: Y.Doc,
  nodeId: string,
  expectedNext: PrototypeTweakValues | undefined,
  prevDiff: PrototypeTweakValues | undefined,
  expectedDefinitionKey?: string,
): 'rolled-back' | 'already-reverted' | 'diverged' {
  const current = readDocPrototypeTweakValues(doc, nodeId)
  if (!current.exists) return 'diverged'
  if (expectedDefinitionKey !== undefined && current.definitionKey !== expectedDefinitionKey) {
    return 'diverged'
  }
  if (areTweakValuesEqual(current.tweakValues, expectedNext)) {
    const nodes = doc.getMap('nodes')
    const fields = nodes.get(nodeId)
    if (!(fields instanceof Y.Map)) return 'diverged'
    doc.transact(() => {
      const prevData = fields.get('data')
      const nextData: Record<string, unknown> =
        prevData && typeof prevData === 'object' && !Array.isArray(prevData)
          ? { ...(prevData as Record<string, unknown>) }
          : {}
      if (prevDiff && Object.keys(prevDiff).length > 0) {
        nextData.tweakValues = { ...prevDiff }
      } else {
        delete nextData.tweakValues
      }
      fields.set('data', nextData)
    })
    return 'rolled-back'
  }
  if (areTweakValuesEqual(current.tweakValues, prevDiff)) {
    return 'already-reverted'
  }
  return 'diverged'
}

export const PROTOTYPE_TWEAKS_BRIDGE_KEY: InjectionKey<PrototypeTweaksFeedbackBridge> = Symbol(
  'ariadne:prototype-tweaks-bridge',
)

export const PROTOTYPE_FULLSCREEN_HOST_KEY: InjectionKey<PrototypeFullscreenHost> = Symbol(
  'ariadne:prototype-fullscreen-host',
)

export type PrototypeInspector = (
  viewportX: number,
  viewportY: number,
) => Promise<ArtifactCommentElement | null>

const inspectors = new Map<string, PrototypeInspector>()

/** Registers a mounted prototype node so comment pinning can query semantic hit elements. */
export function registerPrototypeInspector(
  nodeId: string,
  inspector: PrototypeInspector,
): () => void {
  inspectors.set(nodeId, inspector)
  return () => {
    if (inspectors.get(nodeId) === inspector) inspectors.delete(nodeId)
  }
}

export async function inspectPrototypePoint(
  nodeId: string,
  viewportX: number,
  viewportY: number,
  timeoutMs = 200,
): Promise<ArtifactCommentElement | null> {
  const inspector = inspectors.get(nodeId)
  if (!inspector) return null
  return await Promise.race([
    inspector(viewportX, viewportY).catch(() => null),
    new Promise<null>((resolve) => setTimeout(() => resolve(null), timeoutMs)),
  ])
}

export interface EmbeddedPrototypeController {
  nodeId: string
  viewportWidth: Readonly<Ref<number>>
  viewportHeight: Readonly<Ref<number>>
  sizeLabel: Readonly<Ref<string>>
  tweakSpecs: Readonly<Ref<PrototypeTweakSpec[]>>
  liveValues: Readonly<Ref<PrototypeTweakValues>>
  modifiedCount: Readonly<Ref<number>>
  interacting: Readonly<Ref<boolean>>
  fullscreen: Readonly<Ref<boolean>>
  tweaksOpen: Ref<boolean>
  showSend: Readonly<Ref<boolean>>
  canSend: Readonly<Ref<boolean>>
  sending: Readonly<Ref<boolean>>
  sent: Readonly<Ref<boolean>>
  enterInteract: () => void
  exitInteract: () => void
  enterFullscreen: () => void
  exitFullscreen: () => void
  onTweakChange: (next: PrototypeTweakValues) => void
  onTweakReset: () => void
  onTweakSend: () => Promise<void>
}

interface EmbeddedControllerBucket {
  map: Map<string, EmbeddedPrototypeController>
  revision: Ref<number>
}

const embeddedBuckets = new WeakMap<object, EmbeddedControllerBucket>()
const fallbackBucket: EmbeddedControllerBucket = {
  map: new Map(),
  revision: shallowRef(0),
}

function controllerBucket(scope: object | null | undefined): EmbeddedControllerBucket {
  if (!scope) return fallbackBucket
  let bucket = embeddedBuckets.get(scope)
  if (!bucket) {
    bucket = { map: new Map(), revision: shallowRef(0) }
    embeddedBuckets.set(scope, bucket)
  }
  return bucket
}

/**
 * Registers a mounted prototype node's interactive controls (tweaks & interact mode) under its
 * editor document scope so a hosting OptionNode can surface them in a single fused header bar.
 */
export function registerEmbeddedPrototypeController(
  scope: object | null | undefined,
  nodeId: string,
  controller: EmbeddedPrototypeController,
): () => void {
  const bucket = controllerBucket(scope)
  bucket.map.set(nodeId, controller)
  bucket.revision.value++
  return () => {
    if (bucket.map.get(nodeId) === controller) {
      bucket.map.delete(nodeId)
      bucket.revision.value++
    }
  }
}

export function getEmbeddedPrototypeController(
  scope: object | null | undefined,
  nodeId: string | undefined,
): EmbeddedPrototypeController | null {
  const bucket = controllerBucket(scope)
  // Subscribe reactive callers to mount/unmount updates for sibling prototype nodes.
  void bucket.revision.value
  return nodeId ? (bucket.map.get(nodeId) ?? null) : null
}

/**
 * Returns the unique embedded prototype child hosted by `optionId`, or `null` when the option
 * has no prototype child (or multiple prototype children that remain independent).
 */
export function embeddedPrototypeForOption(
  doc: FlowDocument | null | undefined,
  optionId: string,
): FlowNode<PrototypeNodeData> | null {
  if (!doc) return null
  let found: FlowNode<PrototypeNodeData> | null = null
  for (const node of doc.nodes) {
    if (node.type !== 'prototype' || node.parent !== optionId) continue
    if (found) return null
    found = node as FlowNode<PrototypeNodeData>
  }
  return found
}

/** Returns true when `node` is the single embedded prototype fused into its parent option card. */
export function isEmbeddedPrototypeNode(
  node: FlowNode,
  doc: FlowDocument | null | undefined,
): boolean {
  if (node.type !== 'prototype' || !node.parent || !doc) return false
  const parent = doc.nodes.find((n) => n.id === node.parent)
  if (!parent || parent.type !== 'option') return false
  return embeddedPrototypeForOption(doc, parent.id)?.id === node.id
}

export interface EmbeddedPrototypeLayout {
  embedded: boolean
  parent: FlowNode | null
  flush: boolean
  flushBottom: boolean
}

/**
 * Resolves whether a prototype node is fused into a parent option card, and whether its
 * geometry sits flush against the option card's side and bottom borders.
 */
export function resolveEmbeddedPrototypeLayout(
  node: FlowNode,
  doc: FlowDocument | null | undefined,
): EmbeddedPrototypeLayout {
  if (!doc || !isEmbeddedPrototypeNode(node, doc)) {
    return { embedded: false, parent: null, flush: false, flushBottom: false }
  }
  const parent = doc.nodes.find((n) => n.id === node.parent) ?? null
  if (!parent) {
    return { embedded: false, parent: null, flush: false, flushBottom: false }
  }
  const flush =
    typeof parent.width === 'number' &&
    typeof node.width === 'number' &&
    Math.abs(node.x - parent.x) <= 2 &&
    Math.abs(node.x + node.width - (parent.x + parent.width)) <= 2
  const flushBottom =
    flush &&
    typeof parent.height === 'number' &&
    typeof node.height === 'number' &&
    Math.abs(node.y + node.height - (parent.y + parent.height)) <= 2
  return { embedded: true, parent, flush, flushBottom }
}

export interface PrototypeHitTarget {
  prototypeNodeId: string
  viewportX: number
  viewportY: number
}

/**
 * Resolves a comment pin (normalized 0..1 on `anchorNode`) to logical viewport coordinates inside
 * either `anchorNode` itself (when it is a prototype) or an embedded prototype child inside an option.
 */
export function resolvePrototypeViewportPoint(
  doc: FlowDocument,
  anchorNodeId: string,
  pinX: number,
  pinY: number,
): PrototypeHitTarget | null {
  const anchor = doc.nodes.find((n) => n.id === anchorNodeId)
  if (!anchor) return null

  const aw = anchor.width ?? 0
  const ah = anchor.height ?? 0
  if (aw <= 0 || ah <= 0) return null

  const canvasX = anchor.x + pinX * aw
  const canvasY = anchor.y + pinY * ah

  let proto: FlowNode | undefined
  if (anchor.type === 'prototype') {
    proto = anchor
  } else {
    proto = doc.nodes.find((n) => {
      if (n.type !== 'prototype') return false
      const w = n.width ?? 0
      const h = n.height ?? 0
      return canvasX >= n.x && canvasX <= n.x + w && canvasY >= n.y && canvasY <= n.y + h
    })
  }
  if (!proto) return null

  const headerHeight = isEmbeddedPrototypeNode(proto, doc) ? 0 : PROTOTYPE_HEADER_HEIGHT
  const pw = proto.width ?? 0
  const ph = proto.height ?? 0
  const stageW = Math.max(pw, 1)
  const stageH = Math.max(ph - headerHeight, 1)
  const localX = canvasX - proto.x
  const localY = canvasY - proto.y - headerHeight
  if (localX < 0 || localX > stageW || localY < 0 || localY > stageH) return null

  const data = (proto.data ?? {}) as PrototypeNodeData
  const vw =
    typeof data.viewportWidth === 'number' && data.viewportWidth > 0
      ? data.viewportWidth
      : PROTOTYPE_DEFAULT_VIEWPORT_WIDTH
  const vh =
    typeof data.viewportHeight === 'number' && data.viewportHeight > 0
      ? data.viewportHeight
      : PROTOTYPE_DEFAULT_VIEWPORT_HEIGHT

  const scale = Math.min(stageW / vw, stageH / vh)
  if (scale <= 0) return null
  const renderedW = vw * scale
  const renderedH = vh * scale
  const offsetX = (stageW - renderedW) / 2
  const offsetY = (stageH - renderedH) / 2

  const vx = (localX - offsetX) / scale
  const vy = (localY - offsetY) / scale
  if (vx < 0 || vx > vw || vy < 0 || vy > vh) return null

  return {
    prototypeNodeId: proto.id,
    viewportX: Math.round(vx * 100) / 100,
    viewportY: Math.round(vy * 100) / 100,
  }
}
