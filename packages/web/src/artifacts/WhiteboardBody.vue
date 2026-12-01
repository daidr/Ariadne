<script setup lang="ts">
import type {
  ArtifactCommentAnchor,
  ArtifactCommentThreadView,
  WhiteboardContent,
} from '@ariadne/core'
import {
  DouFlowControls,
  DouFlowEditor,
  renderFlowPNG,
  type FlowDocument,
  type FlowNode,
  type FlowViewport,
} from '@dou-ui/flow'
import { collaboration } from '@dou-ui/flow/collaboration'
import '@dou-ui/flow/style.css'
import { CloseIcon, LocateFixedIcon } from '@dou-ui/icons'
import { DouButton, DouText, useElementSize, type CommentAction, type CommentThread } from 'dou-ui'
import {
  computed,
  inject,
  nextTick,
  onBeforeUnmount,
  provide,
  ref,
  shallowRef,
  useTemplateRef,
  watch,
  watchEffect,
  type Ref,
} from 'vue'
import { api } from '../api'
import { t } from '../i18n'
import { artifactFocusTarget, clearArtifactFocus } from './artifact-focus'
import {
  snapshotBoardNodes,
  touchedOptionDocuments,
  type BoardNodeSnapshot,
} from './board-snapshot'
import { commentAuthor, toCommentThread } from './comment-threads'
import {
  areNodesOutsideViewport,
  collectAutoRecommendedOptionIds,
  summarizeDecisionGroups,
  type DecisionGroupData,
  type DecisionGroupSummary,
} from './decision-groups'
import {
  PROTOTYPE_FULLSCREEN_HOST_KEY,
  PROTOTYPE_TWEAKS_BRIDGE_KEY,
  createPrototypeEventHub,
  inspectPrototypePoint,
  resolvePrototypeViewportPoint,
  selectMountedPrototypeIds,
  type PrototypeFullscreenOpenOptions,
  type PrototypeMountCandidate,
  type PrototypeMountManager,
  type PrototypePreviewStore,
  type PrototypeTweaksPreviewEntry,
} from './prototype-bridge'
import type { PrototypeNodeData, PrototypeTweakValues } from './prototype-tweaks'
import PrototypeFullscreen from './PrototypeFullscreen.vue'
import type { SharedArtifact } from './shared'
import { usePrototypeState } from './use-prototype-state'
import { whiteboardExtensions } from './whiteboard-extensions'

/**
 * A whiteboard: the flow editor with the whiteboard kit. The newest version is edited
 * together through `shared`; an older one is shown read-only from `content`.
 */
const props = defineProps<{
  artifactId?: string
  content: string
  projectId: string
  readonly: boolean
  label?: string
  shared?: SharedArtifact
  /** `undefined` turns comments off, as for an older version. */
  comments?: ArtifactCommentThreadView[]
}>()
const emit = defineEmits<{
  comment: [action: CommentAction, anchor: ArtifactCommentAnchor | null]
  decisionSummary: [summary: DecisionGroupSummary]
}>()
const active = defineModel<string | null>('activeComment', { default: null })

// Pasted and dropped images are uploaded as files; the board keeps their address.
// A failed upload is announced by the editor itself.
const upload = async (file: File) => (await api.uploadFile(props.projectId, file)).file.url
const base = whiteboardExtensions(upload)
const extensions = props.shared
  ? [
      ...base,
      collaboration({
        nodes: props.shared.doc.getMap('nodes'),
        edges: props.shared.doc.getMap('edges'),
        awareness: props.shared.awareness,
        user: { name: commentAuthor('user').name },
      }),
    ]
  : base

const board = shallowRef<FlowDocument>({ version: 1, nodes: [], edges: [] })
const viewport = ref<FlowViewport>({ x: 0, y: 0, zoom: 1 })
const container = useTemplateRef<HTMLElement>('container')
const { width: containerWidth, height: containerHeight } = useElementSize(container)
const editor = useTemplateRef<InstanceType<typeof DouFlowEditor>>('editor')
watch(
  () => props.content,
  (content) => {
    if (!props.shared) board.value = JSON.parse(content) as WhiteboardContent as FlowDocument
  },
  { immediate: true },
)

const me = commentAuthor('user')
const threads = ref<CommentThread[]>([])
watch(
  () => props.comments,
  (comments) => (threads.value = (comments ?? []).map(toCommentThread)),
  { immediate: true },
)

const anchorOf = (id: string) => editor.value?.getCommentAnchors()[id] ?? null

async function onComment(action: CommentAction) {
  if (action.type !== 'create') return emit('comment', action, null)
  const anchor = anchorOf(action.thread.id)
  if (!anchor) return emit('comment', action, null)
  if ('edge' in anchor) return emit('comment', action, { edge: anchor.edge })

  const out: ArtifactCommentAnchor = { node: anchor.node }
  const targetNode = board.value.nodes.find((n) => n.id === anchor.node)
  const pins = targetNode?.commentPins as Record<string, { x: number; y: number }> | undefined
  const pin = anchor.at ?? pins?.[action.thread.id]
  if (pin && typeof pin.x === 'number' && typeof pin.y === 'number') {
    const hit = resolvePrototypeViewportPoint(board.value, anchor.node, pin.x, pin.y)
    if (hit) {
      const element = await inspectPrototypePoint(hit.prototypeNodeId, hit.viewportX, hit.viewportY)
      if (element) out.element = element
    }
  }
  // Where on the item it is pinned stays in the board itself (its commentPins).
  emit('comment', action, out)
}

const ready = computed(() => !props.shared || props.shared.ready.value)

// ---- decision groups & offscreen AI additions ----

const decisionSummary = computed<DecisionGroupSummary>(() => summarizeDecisionGroups(board.value))
watch(decisionSummary, (summary) => emit('decisionSummary', summary), { immediate: true })

interface OffscreenUpdate {
  nodeIds: string[]
  round?: number
}

const offscreenUpdate = ref<OffscreenUpdate | null>(null)
const knownNodeIds = new Set<string>()
let pendingRemoteCheck = false

function onDocUpdate(_update: Uint8Array, origin: unknown) {
  if (ready.value && origin === props.shared?.provider.value) {
    pendingRemoteCheck = true
  }
}

props.shared?.doc.on('update', onDocUpdate)
onBeforeUnmount(() => {
  props.shared?.doc.off('update', onDocUpdate)
})

watch(
  ready,
  (now) => {
    if (!now) return
    knownNodeIds.clear()
    for (const node of board.value.nodes) knownNodeIds.add(node.id)
  },
  { immediate: true },
)

watch(
  () => board.value.nodes,
  (nodes) => {
    if (!ready.value) return
    const added: FlowNode[] = []
    const currentIds = new Set<string>()
    for (const node of nodes) {
      currentIds.add(node.id)
      if (!knownNodeIds.has(node.id)) added.push(node)
    }
    knownNodeIds.clear()
    for (const id of currentIds) knownNodeIds.add(id)

    if (!pendingRemoteCheck) return
    pendingRemoteCheck = false
    if (!added.length || !container.value) return
    const canvasSize = {
      width: container.value.clientWidth,
      height: container.value.clientHeight,
    }
    if (!areNodesOutsideViewport(added, viewport.value, canvasSize)) return

    let round: number | undefined
    for (const node of added) {
      if (node.type !== 'group') continue
      const r = (node.data as DecisionGroupData | undefined)?.round
      if (typeof r === 'number' && r > (round ?? 0)) round = r
    }
    offscreenUpdate.value = { nodeIds: added.map((n) => n.id), round }
  },
)

// Dismiss the offscreen prompt automatically once the user pans those nodes into view.
watch(viewport, (vp) => {
  const pending = offscreenUpdate.value
  if (!pending || !container.value) return
  const byId = new Map(board.value.nodes.map((n) => [n.id, n]))
  const targets = pending.nodeIds
    .map((id) => byId.get(id))
    .filter((n): n is FlowNode => n !== undefined)
  if (!targets.length) {
    offscreenUpdate.value = null
    return
  }
  const outside = areNodesOutsideViewport(targets, vp, {
    width: container.value.clientWidth,
    height: container.value.clientHeight,
  })
  if (!outside) offscreenUpdate.value = null
})

function locateOffscreen() {
  const pending = offscreenUpdate.value
  if (!pending) return
  editor.value?.fit(pending.nodeIds)
  offscreenUpdate.value = null
}

// Focus a specific group or option when opened via a cross-artifact reference card.
watch(
  [artifactFocusTarget, ready, () => board.value.nodes.length],
  ([target, isReady]) => {
    if (!target || !isReady) return
    const currentId = props.artifactId
    if (!currentId || target.artifactId !== currentId) return
    if (!board.value.nodes.some((n) => n.id === target.nodeId)) return
    const seq = target.seq
    const nodeId = target.nodeId
    clearArtifactFocus(seq)
    void nextTick(() => {
      editor.value?.fit([nodeId])
    })
  },
  { immediate: true },
)

function applyRecommendedPicks(): number {
  const ids = collectAutoRecommendedOptionIds(board.value)
  if (!ids.length) return 0
  editor.value?.transact((tr) => {
    for (const id of ids) tr.updateData(id, { chosen: true })
  })
  return ids.length
}

function setPrototypeTweakValues(
  nodeId: string,
  tweakValues: PrototypeTweakValues | undefined,
): boolean {
  if (!editor.value || !board.value.nodes.some((n) => n.id === nodeId)) return false
  editor.value.transact(
    (tr) => {
      tr.updateData(nodeId, { tweakValues })
    },
    { history: false },
  )
  return true
}

// ---- persistent prototype fullscreen host (survives @dou-ui/flow viewport culling) ----

const tweaksBridge = inject(PROTOTYPE_TWEAKS_BRIDGE_KEY, null)
const localPreviewMap = new Map<string, PrototypeTweaksPreviewEntry>()
const localPreviewRevision = ref(0)
const fallbackPreview: PrototypePreviewStore = {
  previewRevision: localPreviewRevision,
  getPreview: (nodeId) => localPreviewMap.get(nodeId),
  setPreview: (nodeId, entry) => {
    localPreviewMap.set(nodeId, {
      specsKey: entry.specsKey,
      savedKey: entry.savedKey,
      liveValues: { ...entry.liveValues },
    })
    localPreviewRevision.value++
  },
  clearPreview: (nodeId) => {
    if (localPreviewMap.delete(nodeId)) localPreviewRevision.value++
  },
}
const prototypeHtmlCache = new Map<string, string>()

const fullscreenNodeId = ref<string | null>(null)
const fullscreenInitialTweaksOpen = ref(false)

const fullscreenNode = computed<FlowNode<PrototypeNodeData> | null>(() => {
  if (!ready.value || !fullscreenNodeId.value) return null
  const node = board.value.nodes.find((candidate) => candidate.id === fullscreenNodeId.value)
  if (!node || node.type !== 'prototype') return null
  return node as FlowNode<PrototypeNodeData>
})

const fullscreenOpen = computed(() => fullscreenNode.value !== null)

function openPrototypeFullscreen(nodeId: string, options?: PrototypeFullscreenOpenOptions) {
  const exists = board.value.nodes.some(
    (candidate) => candidate.id === nodeId && candidate.type === 'prototype',
  )
  if (!exists) return
  fullscreenInitialTweaksOpen.value = Boolean(options?.initialTweaksOpen)
  fullscreenNodeId.value = nodeId
}

function closePrototypeFullscreen() {
  const prevId = fullscreenNodeId.value
  fullscreenNodeId.value = null
  fullscreenInitialTweaksOpen.value = false
  if (prevId && registeredPrototypes.has(prevId)) {
    prototypeMountManager.activate(prevId)
  }
}

// Only close fullscreen when the backing node is removed from the board, never when
// @dou-ui/flow unmounts a culled PrototypeNode view during resize or rotation.
watch(fullscreenNode, (node) => {
  if (!node && fullscreenNodeId.value !== null) {
    closePrototypeFullscreen()
  }
})

// ---- whiteboard-scoped prototype event hub & on-demand iframe mount manager ----

const prototypeEventHub = createPrototypeEventHub()

interface RegisteredPrototype {
  pinned: Readonly<Ref<boolean>>
  order: number
}

const registeredPrototypes = new Map<string, RegisteredPrototype>()
const prototypeLastActivated = new Map<string, number>()
let prototypeOrderSeq = 0
let prototypeActivateSeq = 0
const prototypeRegistryRev = ref(0)
let currentMountedPrototypeIds = new Set<string>()
const mountedPrototypeIds = shallowRef<ReadonlySet<string>>(currentMountedPrototypeIds)

function setsEqual(a: ReadonlySet<string>, b: ReadonlySet<string>): boolean {
  if (a.size !== b.size) return false
  for (const id of a) {
    if (!b.has(id)) return false
  }
  return true
}

function recomputeMountedPrototypes() {
  if (registeredPrototypes.size === 0) {
    if (currentMountedPrototypeIds.size > 0) {
      currentMountedPrototypeIds = new Set()
      mountedPrototypeIds.value = currentMountedPrototypeIds
    }
    return
  }

  const vp = viewport.value
  const cw = containerWidth.value || container.value?.clientWidth || 0
  const ch = containerHeight.value || container.value?.clientHeight || 0
  const hasViewportBox = cw > 0 && ch > 0 && vp.zoom > 0
  const margin = hasViewportBox ? 48 / vp.zoom : 0
  const viewLeft = hasViewportBox ? -vp.x / vp.zoom - margin : 0
  const viewTop = hasViewportBox ? -vp.y / vp.zoom - margin : 0
  const viewRight = hasViewportBox ? (cw - vp.x) / vp.zoom + margin : 0
  const viewBottom = hasViewportBox ? (ch - vp.y) / vp.zoom + margin : 0
  const centerX = (viewLeft + viewRight) / 2
  const centerY = (viewTop + viewBottom) / 2

  const protoNodesById = new Map<string, FlowNode>()
  for (const node of board.value.nodes) {
    if (node.type === 'prototype') protoNodesById.set(node.id, node)
  }

  const candidates: PrototypeMountCandidate[] = []
  for (const [id, entry] of registeredPrototypes) {
    const pinned = entry.pinned.value
    const node = protoNodesById.get(id)
    let inViewport = true
    let distanceSq = 0
    if (hasViewportBox && node) {
      const nw = typeof node.width === 'number' && node.width > 0 ? node.width : 480
      const nh = typeof node.height === 'number' && node.height > 0 ? node.height : 336
      inViewport =
        node.x + nw >= viewLeft &&
        node.x <= viewRight &&
        node.y + nh >= viewTop &&
        node.y <= viewBottom
      const dx = node.x + nw / 2 - centerX
      const dy = node.y + nh / 2 - centerY
      distanceSq = dx * dx + dy * dy
    }
    candidates.push({
      id,
      pinned,
      inViewport,
      distanceSq,
      activatedAt: prototypeLastActivated.get(id) ?? 0,
      order: entry.order,
    })
  }

  const next = selectMountedPrototypeIds(candidates, currentMountedPrototypeIds, {
    fullscreenNodeId: fullscreenNodeId.value,
  })
  if (!setsEqual(currentMountedPrototypeIds, next)) {
    currentMountedPrototypeIds = next
    mountedPrototypeIds.value = next
  }
}

watchEffect(() => {
  void prototypeRegistryRev.value
  void fullscreenNodeId.value
  void viewport.value.x
  void viewport.value.y
  void viewport.value.zoom
  void containerWidth.value
  void containerHeight.value
  void board.value.nodes
  recomputeMountedPrototypes()
})

const prototypeMountManager: PrototypeMountManager = {
  mountedNodeIds: mountedPrototypeIds,
  registerNode(nodeId, pinned) {
    const entry: RegisteredPrototype = { pinned, order: ++prototypeOrderSeq }
    registeredPrototypes.set(nodeId, entry)
    prototypeRegistryRev.value++
    recomputeMountedPrototypes()
    return () => {
      if (registeredPrototypes.get(nodeId) === entry) {
        registeredPrototypes.delete(nodeId)
        prototypeRegistryRev.value++
        recomputeMountedPrototypes()
      }
    }
  },
  activate(nodeId) {
    prototypeLastActivated.set(nodeId, ++prototypeActivateSeq)
    prototypeRegistryRev.value++
    recomputeMountedPrototypes()
  },
}

onBeforeUnmount(() => {
  prototypeEventHub.dispose()
  registeredPrototypes.clear()
  prototypeLastActivated.clear()
})

provide(PROTOTYPE_FULLSCREEN_HOST_KEY, {
  activeNodeId: fullscreenNodeId,
  open: openPrototypeFullscreen,
  close: closePrototypeFullscreen,
  fallbackPreview,
  htmlCache: prototypeHtmlCache,
  events: prototypeEventHub,
  mountManager: prototypeMountManager,
})

const fullscreenState = usePrototypeState({
  node: fullscreenNode,
  doc: board,
  readonly: computed(() => props.readonly),
  tweaksBridge,
  fallbackPreview,
  htmlCache: prototypeHtmlCache,
})

// ---- pictures of what the user marked, for the agent ----

/** The board as the agent last heard about it. */
let heard: BoardNodeSnapshot | null = null

/** Start counting the user's marks from the board as it is now. */
function markHeard() {
  heard = snapshotBoardNodes(board.value)
}

function getHeard(): BoardNodeSnapshot | null {
  return heard
}

function setHeard(snapshot: BoardNodeSnapshot | null) {
  heard = snapshot
}

function currentSnapshot(): BoardNodeSnapshot {
  return snapshotBoardNodes(board.value)
}
watch(ready, (now) => now && markHeard(), { immediate: true })

/**
 * Pictures of each option the user changed something on since the agent last heard, the
 * marks over it included. Taken once the user stops; nothing for a board without options.
 */
async function markedPictures(): Promise<Blob[]> {
  const parts = touchedOptionDocuments(board.value, heard)
  const pictures: Blob[] = []
  for (const part of parts) {
    pictures.push(
      await renderFlowPNG(part, {
        extensions: whiteboardExtensions(),
        padding: 16,
        pixelRatio: 1,
      }),
    )
  }
  return pictures
}

defineExpose({
  markedPictures,
  markHeard,
  getHeard,
  setHeard,
  currentSnapshot,
  applyRecommendedPicks,
  setPrototypeTweakValues,
})
</script>

<template>
  <div ref="container" class="whiteboard">
    <DouFlowEditor
      v-if="ready"
      ref="editor"
      v-model="board"
      v-model:viewport="viewport"
      v-model:active-comment="active"
      :extensions="extensions"
      :readonly="readonly"
      :aria-label="label"
      :comments="comments ? threads : undefined"
      :author="comments ? me : undefined"
      fit-view
      :bordered="false"
      class="whiteboard-editor"
      @update:comments="(next: CommentThread[]) => (threads = next)"
      @comment-action="onComment"
    >
      <DouFlowControls :tidy="false" placement="bottom-left" />
    </DouFlowEditor>
    <div v-if="offscreenUpdate" class="whiteboard-offscreen" role="status" aria-live="polite">
      <DouText size="sm">
        {{
          offscreenUpdate.round
            ? t('artifact.board.newRoundAdded', { round: offscreenUpdate.round })
            : t('artifact.board.newContentAdded')
        }}
      </DouText>
      <DouButton size="sm" variant="soft" tone="primary" @click="locateOffscreen">
        <template #leading><LocateFixedIcon /></template>
        {{ t('artifact.board.locate') }}
      </DouButton>
      <DouButton
        size="sm"
        variant="ghost"
        :aria-label="t('view.close')"
        @click="offscreenUpdate = null"
      >
        <CloseIcon />
      </DouButton>
    </div>
    <PrototypeFullscreen
      :open="fullscreenOpen"
      :node-id="fullscreenNode?.id ?? ''"
      :title="fullscreenState.fullscreenTitle.value"
      :raw-html="fullscreenState.rawHtml.value"
      :loading="fullscreenState.loading.value"
      :load-error="fullscreenState.loadError.value"
      :viewport-width="fullscreenState.viewportWidth.value"
      :viewport-height="fullscreenState.viewportHeight.value"
      :tweak-specs="fullscreenState.tweakSpecs.value"
      :live-values="fullscreenState.liveValues.value"
      :modified-count="fullscreenState.modifiedCount.value"
      :readonly="readonly"
      :show-send="fullscreenState.showSend.value"
      :can-send="fullscreenState.canSendTweaks.value"
      :sending="fullscreenState.sendingTweaks.value"
      :sent="fullscreenState.tweaksSent.value"
      :initial-tweaks-open="fullscreenInitialTweaksOpen"
      @update:open="(val) => !val && closePrototypeFullscreen()"
      @tweak-change="fullscreenState.onTweakChange"
      @tweak-reset="fullscreenState.onTweakReset"
      @tweak-send="fullscreenState.onTweakSend"
    />
  </div>
</template>

<style scoped>
.whiteboard {
  position: relative;
  height: 100%;
  min-height: 0;
}

.whiteboard-editor {
  width: 100%;
  height: 100%;
}

.whiteboard-offscreen {
  position: absolute;
  right: 16px;
  bottom: max(16px, var(--ariadne-safe-bottom));
  z-index: 10;
  display: inline-flex;
  align-items: center;
  gap: 8px;
  max-width: calc(100% - 32px);
  padding: 6px 8px 6px 12px;
  border: 1px solid var(--dou-color-border);
  border-radius: var(--dou-radius-container);
  background: var(--dou-color-bg-surface);
  box-shadow: var(--dou-shadow-md, 0 4px 12px rgb(0 0 0 / 0.08));
}
</style>
