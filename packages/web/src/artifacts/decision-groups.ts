import type { FlowDocument, FlowNode } from '@dou-ui/flow'
import type { OptionNodeData } from './option-node'
import type { PrototypeNodeData } from './prototype-tweaks'

export interface DecisionGroupData {
  [key: string]: unknown
  label?: string
  collapsed?: boolean
  note?: string
  pick?: 'one' | 'many'
  round?: number
  confirmed?: boolean
}

export interface DecisionGroupSummary {
  /** Number of active (unconfirmed) decision groups on the board. */
  totalGroups: number
  /** Active groups where the user manually picked at least one option. */
  pickedGroups: number
  /** Used to guard sends against out-of-order collaboration updates. */
  selectedOptionIds: string[]
  choicesChanged: boolean
  editsChanged: boolean
  /** True when the board has at least one active decision group. */
  hasActiveDecisionGroups: boolean
}

export function optionGroupId(node: FlowNode, byId: ReadonlyMap<string, FlowNode>): string {
  const data = node.data as OptionNodeData | undefined
  if (typeof data?.group === 'string' && data.group) return data.group
  if (node.parent && byId.get(node.parent)?.type === 'group') return node.parent
  return ''
}

export function optionPickMode(
  node: FlowNode,
  byId: ReadonlyMap<string, FlowNode>,
): 'one' | 'many' {
  const data = node.data as OptionNodeData | undefined
  if (data?.pick === 'many' || data?.pick === 'one') return data.pick
  const groupId = optionGroupId(node, byId)
  if (groupId) {
    const groupData = byId.get(groupId)?.data as DecisionGroupData | undefined
    if (groupData?.pick === 'many' || groupData?.pick === 'one') return groupData.pick
  }
  return 'one'
}

export function isDecisionGroupNode(
  node: FlowNode,
  optionsByGroup?: ReadonlyMap<string, FlowNode[]>,
): boolean {
  if (node.type !== 'group') return false
  const data = node.data as DecisionGroupData | undefined
  if (
    (typeof data?.round === 'number' && data.round > 0) ||
    data?.pick === 'one' ||
    data?.pick === 'many' ||
    data?.confirmed === true
  ) {
    return true
  }
  return (optionsByGroup?.get(node.id)?.length ?? 0) > 0
}

export function groupOptionsMap(doc: FlowDocument): {
  byId: Map<string, FlowNode>
  optionsByGroup: Map<string, FlowNode[]>
} {
  const byId = new Map(doc.nodes.map((node) => [node.id, node]))
  const optionsByGroup = new Map<string, FlowNode[]>()
  for (const node of doc.nodes) {
    if (node.type !== 'option') continue
    const gid = optionGroupId(node, byId)
    if (!gid) continue
    const list = optionsByGroup.get(gid)
    if (list) list.push(node)
    else optionsByGroup.set(gid, [node])
  }
  return { byId, optionsByGroup }
}

function tweakScalar(value: unknown): string | undefined {
  return typeof value === 'string' || typeof value === 'number' || typeof value === 'boolean'
    ? String(value)
    : undefined
}

// Match describePrototypeTweaks, not the local preview. The current definitions
// supply defaults on both sides; old keys with no remaining definition count too.
function savedTweaksChanged(data?: PrototypeNodeData, before?: PrototypeNodeData): boolean {
  const current = data?.tweakValues
  const previous = before?.tweakValues
  if (!current && !previous) return false
  const specs = Array.isArray(data?.tweaks) ? data.tweaks : []
  const defaults = new Map(specs.map((spec) => [spec.key, spec.default]))
  const keys = new Set([...Object.keys(current ?? {}), ...Object.keys(previous ?? {})])
  for (const key of keys) {
    const fallback = tweakScalar(defaults.get(key)) ?? ''
    if ((tweakScalar(current?.[key]) ?? fallback) !== (tweakScalar(previous?.[key]) ?? fallback))
      return true
  }
  return false
}

export function summarizeDecisionGroups(
  doc: FlowDocument,
  baseline?: ReadonlyMap<string, FlowNode>,
): DecisionGroupSummary {
  const { byId, optionsByGroup } = groupOptionsMap(doc)
  let totalGroups = 0
  let pickedGroups = 0
  const selectedOptionIds: string[] = []
  for (const node of doc.nodes) {
    if (node.type === 'option' && node.data?.chosen === true) selectedOptionIds.push(node.id)
    if (!isDecisionGroupNode(node, optionsByGroup)) continue
    if ((node.data as DecisionGroupData | undefined)?.confirmed) continue
    totalGroups++
    if (optionsByGroup.get(node.id)?.some((opt) => opt.data?.chosen === true)) pickedGroups++
  }

  // Match describeBoardChanges: compare actual choices and marks, not the number of
  // Yjs writes. Undo, layout changes and comment pins alone do not submit answers.
  let choicesChanged = false
  let editsChanged = false
  if (totalGroups && baseline) {
    editsChanged = baseline.size !== byId.size
    for (const node of doc.nodes) {
      const prev = baseline.get(node.id)
      if (!prev) editsChanged = true
      if (node.type === 'option') {
        if (
          (node.data?.chosen === true) !== (prev?.data?.chosen === true) ||
          (node.data?.chosen === true &&
            prev &&
            optionGroupId(node, byId) !== optionGroupId(prev, baseline))
        ) {
          choicesChanged = true
        }
        if (node.data?.title !== prev?.data?.title) editsChanged = true
      } else if (
        (node.data?.text ?? '') !== (prev?.data?.text ?? '') ||
        (node.type === 'prototype' && savedTweaksChanged(node.data, prev?.data))
      ) {
        editsChanged = true
      }
    }
    if (editsChanged && !choicesChanged) {
      for (const prev of baseline.values()) {
        if (prev.type === 'option' && prev.data?.chosen === true && !byId.has(prev.id)) {
          choicesChanged = true
          break
        }
      }
    }
  }
  return {
    totalGroups,
    pickedGroups,
    selectedOptionIds,
    choicesChanged,
    editsChanged,
    hasActiveDecisionGroups: totalGroups > 0,
  }
}

export interface ViewportRect {
  x: number
  y: number
  zoom: number
}

/**
 * Checks whether the bounding box of `nodes` lies outside the currently visible canvas
 * rectangle (or has less than 25% area visible), so we can offer a non-intrusive locate pill.
 */
export function areNodesOutsideViewport(
  nodes: readonly FlowNode[],
  viewport: ViewportRect,
  canvasSize: { width: number; height: number },
): boolean {
  if (!nodes.length || canvasSize.width <= 0 || canvasSize.height <= 0 || viewport.zoom <= 0) {
    return false
  }
  let minX = Number.POSITIVE_INFINITY
  let minY = Number.POSITIVE_INFINITY
  let maxX = Number.NEGATIVE_INFINITY
  let maxY = Number.NEGATIVE_INFINITY
  for (const node of nodes) {
    const w = node.width ?? 160
    const h = node.height ?? 90
    minX = Math.min(minX, node.x)
    minY = Math.min(minY, node.y)
    maxX = Math.max(maxX, node.x + w)
    maxY = Math.max(maxY, node.y + h)
  }
  const viewLeft = -viewport.x / viewport.zoom
  const viewTop = -viewport.y / viewport.zoom
  const viewRight = viewLeft + canvasSize.width / viewport.zoom
  const viewBottom = viewTop + canvasSize.height / viewport.zoom

  const overlapW = Math.max(0, Math.min(maxX, viewRight) - Math.max(minX, viewLeft))
  const overlapH = Math.max(0, Math.min(maxY, viewBottom) - Math.max(minY, viewTop))
  const totalArea = Math.max(1, (maxX - minX) * (maxY - minY))
  return (overlapW * overlapH) / totalArea < 0.25
}

export interface OptionNoteLayout {
  /** 'none' when empty; 'block' for wrapped row below the header; 'compact' for tight legacy 40px insets. */
  mode: 'none' | 'block' | 'compact'
  /** Maximum lines to show for the note so it never collides with child nodes below. */
  maxLines: number
}

export const OPTION_NOTE_LINE_HEIGHT = 19

/**
 * Computes how an option card renders its optional `note` relative to child nodes inside the card.
 * New boards reserve dedicated header inset height for wrapped multi-line notes; legacy boards with
 * children starting at `y + 40` fall back to a compact two-line header stack so nothing overlaps.
 */
export function resolveOptionNoteLayout(
  note: string | undefined,
  cardHeight: number,
  minChildOffset: number | null,
): OptionNoteLayout {
  if (!note?.trim()) return { mode: 'none', maxLines: 0 }
  if (minChildOffset !== null && minChildOffset < 56) {
    return { mode: 'compact', maxLines: 1 }
  }
  const available =
    minChildOffset !== null
      ? Math.max(OPTION_NOTE_LINE_HEIGHT, minChildOffset - 46)
      : Math.max(OPTION_NOTE_LINE_HEIGHT, cardHeight - 48)
  return {
    mode: 'block',
    maxLines: Math.max(1, Math.floor(available / OPTION_NOTE_LINE_HEIGHT)),
  }
}

export interface OptionEmbeddedHeaderLayout {
  /** Whether viewport dimensions (e.g. `1280×800`) fit inline beside the option title. */
  showSize: boolean
  /** Whether the embedded Tweaks button collapses its text label to icon-only (+ modified count). */
  compactTweaks: boolean
  /** Whether the embedded Interact button collapses its text label to icon-only. */
  compactInteract: boolean
  /** Whether the interacting status tag uses compact wording. */
  compactModeTag: boolean
}

/**
 * Resolves header chrome density when an option card hosts a fused embedded prototype,
 * keeping the option title, pick button, and prototype controls aligned without crowding.
 */
export function resolveOptionEmbeddedHeaderLayout(
  cardWidth: number,
  options: { hasTweaks: boolean; interacting: boolean; hasRecommended: boolean },
): OptionEmbeddedHeaderLayout {
  const width = Number.isFinite(cardWidth) && cardWidth > 0 ? cardWidth : 512
  const { hasTweaks, interacting, hasRecommended } = options
  const recPenalty = hasRecommended ? 44 : 0
  const showSize = !interacting && width >= (hasTweaks ? 576 : 500) + recPenalty
  const compactModeTag = interacting && width < 580 + recPenalty
  const compactTweaks = hasTweaks && (width < 454 + recPenalty || interacting)
  const compactInteract = !interacting && width < (hasTweaks ? 454 : 394) + recPenalty
  return { showSize, compactTweaks, compactInteract, compactModeTag }
}

/**
 * Returns the option's inline body text when it should be rendered directly inside the option
 * card. Deduplicates only against an explicit `<option.id>-text` child (or a child text node with
 * identical text) so dragging sticky notes, shapes, or images into a pure-text option keeps the
 * option's body visible.
 */
export function resolveOptionInlineText(
  option: FlowNode<OptionNodeData>,
  doc: FlowDocument | null | undefined,
): string {
  const raw = option.data?.text
  if (typeof raw !== 'string') return ''
  const trimmed = raw.trim()
  if (!trimmed) return ''
  if (doc) {
    const generatedTextId = `${option.id}-text`
    for (const child of doc.nodes) {
      if (child.parent !== option.id) continue
      if (child.id === generatedTextId) return ''
      if (
        child.type === 'text' &&
        typeof (child.data as { text?: unknown } | undefined)?.text === 'string' &&
        (child.data as { text: string }).text.trim() === trimmed
      ) {
        return ''
      }
    }
  }
  return raw
}
