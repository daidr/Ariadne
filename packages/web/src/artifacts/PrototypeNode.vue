<script setup lang="ts">
import type { ArtifactCommentElement } from '@ariadne/core'
import { useFlowEditor, type FlowNode, type NodeViewProps } from '@dou-ui/flow'
import { CloseIcon, MaximizeIcon, MousePointerClickIcon, SlidersIcon } from '@dou-ui/icons'
import { DouButton, DouPopover, DouTag, DouText } from 'dou-ui'
import { computed, inject, onBeforeUnmount, onMounted, ref, useTemplateRef, watch } from 'vue'
import { t } from '../i18n'
import {
  PROTOTYPE_FULLSCREEN_HOST_KEY,
  PROTOTYPE_TWEAKS_BRIDGE_KEY,
  eventOriginTarget,
  registerEmbeddedPrototypeController,
  registerPrototypeInspector,
} from './prototype-bridge'
import {
  PROTOTYPE_HEADER_HEIGHT,
  buildSandboxedPrototypeDoc,
  effectiveTweakValues,
  isValidPrototypeSrc,
  resolvePrototypeHeaderLayout,
  sanitizeCommentElement,
  type PrototypeNodeData,
  type PrototypeTweakValues,
} from './prototype-tweaks'
import PrototypeTweaksPanel from './PrototypeTweaksPanel.vue'
import { usePrototypeState } from './use-prototype-state'

const props = defineProps<NodeViewProps<PrototypeNodeData>>()

function tryUseFlowEditor() {
  try {
    return useFlowEditor()
  } catch {
    return null
  }
}

const flowEditor = tryUseFlowEditor()
const tweaksBridge = inject(PROTOTYPE_TWEAKS_BRIDGE_KEY, null)
const fullscreenHost = inject(PROTOTYPE_FULLSCREEN_HOST_KEY, null)
const eventHub = fullscreenHost?.events ?? null
const mountManager = fullscreenHost?.mountManager ?? null

const rootEl = useTemplateRef<HTMLElement>('rootEl')
const iframeEl = useTemplateRef<HTMLIFrameElement>('iframeEl')

const frameId = `proto-${props.node.id}-${Math.random().toString(36).slice(2, 8)}`
const interacting = ref(false)
const tweaksOpen = ref(false)
const fullscreen = computed(() => fullscreenHost?.activeNodeId.value === props.node.id)
const pinned = computed(() => interacting.value || tweaksOpen.value)

watch(
  () => props.node.id,
  (nodeId, _, onCleanup) => {
    if (!mountManager) return
    const unregister = mountManager.registerNode(nodeId, pinned)
    onCleanup(unregister)
  },
  { immediate: true },
)

watch(tweaksOpen, (open) => {
  if (open) mountManager?.activate(props.node.id)
})

function postTweaks(values: PrototypeTweakValues) {
  const win = iframeEl.value?.contentWindow
  if (!win || !Object.keys(values).length) return
  win.postMessage({ type: 'ariadne:tweaks', frameId, values: { ...values } }, '*')
}

const currentNode = computed<FlowNode<PrototypeNodeData>>(() =>
  props.node.data === props.data ? props.node : { ...props.node, data: props.data },
)
const currentDoc = computed(() => flowEditor?.doc.value ?? null)
const isReadonly = computed(() => props.readonly)

const {
  embeddedLayout,
  loading,
  loadError,
  rawHtml,
  tweakSpecs,
  liveValues,
  modifiedCount,
  sendingTweaks,
  showSend,
  canSendTweaks,
  tweaksSent,
  viewportWidth,
  viewportHeight,
  displayTitle,
  sizeLabel,
  titleTooltip,
  onTweakChange,
  onTweakReset,
  onTweakSend,
} = usePrototypeState({
  node: currentNode,
  doc: currentDoc,
  readonly: isReadonly,
  tweaksBridge,
  fallbackPreview: fullscreenHost?.fallbackPreview ?? null,
  htmlCache: fullscreenHost?.htmlCache,
  onLiveValuesSync: postTweaks,
})

const isEmbedded = computed(() => embeddedLayout.value.embedded)
const isFlush = computed(() => embeddedLayout.value.flush)
const isFlushBottom = computed(() => embeddedLayout.value.flushBottom)
const previewImageUrl = computed(() =>
  isValidPrototypeSrc(props.data.preview) ? props.data.preview : '',
)

const iframeMounted = computed(
  () =>
    Boolean(rawHtml.value) &&
    !fullscreen.value &&
    (mountManager ? mountManager.mountedNodeIds.value.has(props.node.id) : true),
)

const pendingInspects = new Map<string, (element: ArtifactCommentElement | null) => void>()

function cancelPendingInspects() {
  for (const resolve of pendingInspects.values()) resolve(null)
  pendingInspects.clear()
}

// Rebuild srcdoc only when source HTML changes or the iframe activates; live tweaks update via postMessage.
const sandboxedDoc = ref('')
watch(
  [rawHtml, iframeMounted],
  ([html, mounted]) => {
    if (!html || !mounted) {
      sandboxedDoc.value = ''
      if (!mounted) cancelPendingInspects()
      return
    }
    const specs = tweakSpecs.value
    const initial = effectiveTweakValues(specs, liveValues.value)
    sandboxedDoc.value = buildSandboxedPrototypeDoc(html, frameId, specs, initial)
  },
  { immediate: true },
)

function onIframeLoad() {
  postTweaks(liveValues.value)
}

// ---- logical viewport scaling ----

const headerHeight = computed(() => (isEmbedded.value ? 0 : PROTOTYPE_HEADER_HEIGHT))
const borderInsetX = computed(() => (isEmbedded.value && isFlush.value ? 0 : 2))
const borderInsetY = computed(() => {
  if (!isEmbedded.value) return 2
  if (!isFlush.value) return 2
  return isFlushBottom.value ? 1 : 2
})
const stageWidth = computed(() => Math.max((props.node.width ?? 480) - borderInsetX.value, 1))
const stageHeight = computed(() =>
  Math.max((props.node.height ?? 336) - headerHeight.value - borderInsetY.value, 1),
)

const scale = computed(() =>
  Math.min(stageWidth.value / viewportWidth.value, stageHeight.value / viewportHeight.value),
)

const viewportFrameStyle = computed(() => {
  const s = scale.value
  const rw = viewportWidth.value * s
  const rh = viewportHeight.value * s
  return {
    width: `${viewportWidth.value}px`,
    height: `${viewportHeight.value}px`,
    left: `${(stageWidth.value - rw) / 2}px`,
    top: `${(stageHeight.value - rh) / 2}px`,
    transform: `scale(${s})`,
  }
})

// ---- browse / interact mode ----

let pendingFullscreenTweaksOpen = false

function isMyFullscreenTrigger(target: EventTarget | null): boolean {
  const el =
    target instanceof Element ? target : target instanceof Node ? target.parentElement : null
  return (
    el?.closest('[data-proto-fullscreen-for]')?.getAttribute('data-proto-fullscreen-for') ===
    props.node.id
  )
}

function activatePreview() {
  mountManager?.activate(props.node.id)
}

function enterInteract() {
  mountManager?.activate(props.node.id)
  interacting.value = true
}

function exitInteract() {
  interacting.value = false
}

function enterFullscreen() {
  const openTweaks = tweaksOpen.value || pendingFullscreenTweaksOpen
  pendingFullscreenTweaksOpen = false
  tweaksOpen.value = false
  interacting.value = false
  fullscreenHost?.open(props.node.id, { initialTweaksOpen: openTweaks })
}

function exitFullscreen() {
  if (fullscreen.value) fullscreenHost?.close()
}

function onWindowKeydown(event: KeyboardEvent) {
  if (fullscreen.value) return
  if (event.key === 'Escape' && interacting.value) {
    if (tweaksOpen.value) return
    event.preventDefault()
    event.stopPropagation()
    exitInteract()
  }
}

function onWindowPointerDown(event: PointerEvent, resolvedTarget?: Node | null) {
  const target = resolvedTarget === undefined ? eventOriginTarget(event) : resolvedTarget
  // Capture tweaksOpen in window capture phase before DouPopover's document-capture layer
  // listener closes the popover on outside pointerdown.
  if (isMyFullscreenTrigger(target)) {
    pendingFullscreenTweaksOpen = tweaksOpen.value
  } else {
    pendingFullscreenTweaksOpen = false
  }

  if (!interacting.value || fullscreen.value) return
  if (!target || !rootEl.value) return
  if (rootEl.value.contains(target)) return
  if (target instanceof Element) {
    if (target.closest('.tweaks-panel')) return
    const host = target.closest('[data-proto-controls-for]')
    if (host?.getAttribute('data-proto-controls-for') === props.node.id) return
  }
  exitInteract()
}

function onWindowPointerUp(event: PointerEvent, resolvedTarget?: Node | null) {
  if (!pendingFullscreenTweaksOpen) return
  const target = resolvedTarget === undefined ? eventOriginTarget(event) : resolvedTarget
  if (!isMyFullscreenTrigger(target)) {
    pendingFullscreenTweaksOpen = false
  }
}

function onWindowPointerCancel() {
  pendingFullscreenTweaksOpen = false
}

// ---- postMessage bridge (Esc from iframe + semantic comment inspection) ----

let inspectSeq = 0

function onWindowMessage(event: MessageEvent) {
  const win = iframeEl.value?.contentWindow
  if (!win || event.source !== win) return
  const msg = event.data as Record<string, unknown> | null
  if (!msg || typeof msg !== 'object' || msg.frameId !== frameId) return
  if (msg.type === 'ariadne:escape') {
    exitInteract()
  } else if (msg.type === 'ariadne:inspect-result' && typeof msg.requestId === 'string') {
    const resolve = pendingInspects.get(msg.requestId)
    if (resolve) {
      pendingInspects.delete(msg.requestId)
      resolve(sanitizeCommentElement(msg.element))
    }
  }
}

const INSPECT_TIMEOUT_MS = 2000

function inspectPoint(
  viewportX: number,
  viewportY: number,
): Promise<ArtifactCommentElement | null> {
  const win = iframeEl.value?.contentWindow
  if (!win) {
    mountManager?.activate(props.node.id)
    return Promise.resolve(null)
  }
  const requestId = `${frameId}-${++inspectSeq}`
  return new Promise((resolve) => {
    const timer = setTimeout(() => {
      if (!pendingInspects.delete(requestId)) return
      resolve(null)
    }, INSPECT_TIMEOUT_MS)
    pendingInspects.set(requestId, (element) => {
      clearTimeout(timer)
      resolve(element)
    })
    win.postMessage(
      { type: 'ariadne:inspect-point', frameId, requestId, x: viewportX, y: viewportY },
      '*',
    )
  })
}

let unregisterEvents: (() => void) | null = null
let unregisterInspector: (() => void) | null = null
const measuredWidth = ref(0)
const needsMeasuredWidth = computed(
  () => !isEmbedded.value && !(typeof props.node.width === 'number' && props.node.width > 0),
)

watch(
  [rootEl, needsMeasuredWidth],
  ([el, needed], _, onCleanup) => {
    if (!el || !needed || typeof ResizeObserver === 'undefined') return
    const observer = new ResizeObserver((entries) => {
      const width = entries[0]?.contentRect.width
      if (typeof width === 'number' && width > 0) measuredWidth.value = width
    })
    observer.observe(el)
    onCleanup(() => observer.disconnect())
  },
  { immediate: true },
)

onMounted(() => {
  if (eventHub) {
    unregisterEvents = eventHub.register({
      nodeId: props.node.id,
      frameId,
      onMessage: onWindowMessage,
      onKeydown: onWindowKeydown,
      onPointerDown: onWindowPointerDown,
      onPointerUp: onWindowPointerUp,
      onPointerCancel: onWindowPointerCancel,
    })
  } else {
    const handlePointerDown = (event: PointerEvent) => onWindowPointerDown(event)
    const handlePointerUp = (event: PointerEvent) => onWindowPointerUp(event)
    window.addEventListener('message', onWindowMessage)
    window.addEventListener('keydown', onWindowKeydown, true)
    window.addEventListener('pointerdown', handlePointerDown, true)
    window.addEventListener('pointerup', handlePointerUp, true)
    window.addEventListener('pointercancel', onWindowPointerCancel, true)
    unregisterEvents = () => {
      window.removeEventListener('message', onWindowMessage)
      window.removeEventListener('keydown', onWindowKeydown, true)
      window.removeEventListener('pointerdown', handlePointerDown, true)
      window.removeEventListener('pointerup', handlePointerUp, true)
      window.removeEventListener('pointercancel', onWindowPointerCancel, true)
    }
  }
  unregisterInspector = registerPrototypeInspector(props.node.id, inspectPoint)
})

onBeforeUnmount(() => {
  interacting.value = false
  pendingFullscreenTweaksOpen = false
  unregisterEvents?.()
  unregisterEvents = null
  unregisterInspector?.()
  unregisterInspector = null
  cancelPendingInspects()
})

watch(
  () => props.node.id,
  (nodeId, _, onCleanup) => {
    if (!flowEditor?.doc) return
    const unregister = registerEmbeddedPrototypeController(flowEditor.doc, nodeId, {
      nodeId,
      viewportWidth,
      viewportHeight,
      sizeLabel,
      tweakSpecs,
      liveValues,
      modifiedCount,
      interacting,
      fullscreen,
      tweaksOpen,
      showSend,
      canSend: canSendTweaks,
      sending: sendingTweaks,
      sent: tweaksSent,
      enterInteract,
      exitInteract,
      enterFullscreen,
      exitFullscreen,
      onTweakChange,
      onTweakReset,
      onTweakSend,
    })
    onCleanup(unregister)
  },
  { immediate: true },
)

const cardWidth = computed(() =>
  typeof props.node.width === 'number' && props.node.width > 0
    ? props.node.width
    : measuredWidth.value || 480,
)
const headerLayout = computed(() =>
  resolvePrototypeHeaderLayout(cardWidth.value, {
    hasTweaks: tweakSpecs.value.length > 0,
    interacting: interacting.value,
  }),
)
</script>

<template>
  <div
    ref="rootEl"
    class="proto-node"
    :class="{
      'is-interacting': interacting,
      'is-embedded': isEmbedded,
      'is-flush': isFlush,
      'is-flush-bottom': isFlushBottom,
    }"
  >
    <div v-if="!isEmbedded" class="proto-head">
      <div class="proto-title">
        <DouText weight="medium" size="sm" truncate class="proto-title-text" :title="titleTooltip">
          {{ displayTitle }}
        </DouText>
        <DouText
          v-if="headerLayout.showSize"
          variant="tertiary"
          size="sm"
          class="proto-size"
          :title="sizeLabel"
        >
          {{ sizeLabel }}
        </DouText>
      </div>

      <div class="proto-actions" data-dou-nodrag @pointerdown.stop>
        <DouPopover
          v-if="tweakSpecs.length > 0"
          v-model:open="tweaksOpen"
          placement="right-start"
          width="auto"
          :aria-label="t('artifact.prototype.tweaksTitle')"
        >
          <DouButton
            size="xs"
            class="proto-action-btn"
            :variant="tweaksOpen || modifiedCount > 0 ? 'soft' : 'ghost'"
            :tone="modifiedCount > 0 ? 'primary' : 'neutral'"
            :aria-label="t('artifact.prototype.tweaksTitle')"
            :title="t('artifact.prototype.tweaksTitle')"
            @click.stop
          >
            <template #leading><SlidersIcon /></template>
            <template v-if="!headerLayout.compactTweaks">
              {{ t('artifact.prototype.tweaks') }}
            </template>
            <span
              v-if="modifiedCount > 0"
              class="proto-tweak-count"
              :class="{ 'is-compact': headerLayout.compactTweaks }"
            >
              {{ modifiedCount }}
            </span>
          </DouButton>
          <template #content>
            <PrototypeTweaksPanel
              :specs="tweakSpecs"
              :values="liveValues"
              :readonly="readonly"
              :show-send="!!tweaksBridge"
              :can-send="canSendTweaks"
              :sending="sendingTweaks"
              :sent="tweaksSent"
              @change="onTweakChange"
              @reset="onTweakReset"
              @send="onTweakSend"
            />
          </template>
        </DouPopover>

        <template v-if="interacting">
          <DouTag
            size="sm"
            tone="primary"
            class="proto-mode-tag"
            :title="t('artifact.prototype.interacting')"
          >
            {{
              headerLayout.compactModeTag
                ? t('artifact.prototype.interactingShort')
                : t('artifact.prototype.interacting')
            }}
          </DouTag>
          <DouButton
            size="xs"
            variant="ghost"
            class="proto-action-btn proto-fullscreen-btn"
            :data-proto-fullscreen-for="node.id"
            :aria-label="t('artifact.prototype.fullscreen')"
            :title="t('artifact.prototype.fullscreen')"
            @click.stop="enterFullscreen"
          >
            <MaximizeIcon />
          </DouButton>
          <DouButton
            size="xs"
            variant="ghost"
            class="proto-action-btn"
            :aria-label="t('artifact.prototype.exitInteract')"
            :title="t('artifact.prototype.exitInteract')"
            @click.stop="exitInteract"
          >
            <CloseIcon />
          </DouButton>
        </template>
        <template v-else>
          <DouButton
            size="xs"
            variant="ghost"
            class="proto-action-btn"
            :aria-label="t('artifact.prototype.interact')"
            :title="t('artifact.prototype.doubleClickHint')"
            @click.stop="enterInteract"
          >
            <template #leading><MousePointerClickIcon /></template>
            <template v-if="!headerLayout.compactInteract">
              {{ t('artifact.prototype.interact') }}
            </template>
          </DouButton>
          <DouButton
            size="xs"
            variant="ghost"
            class="proto-action-btn proto-fullscreen-btn"
            :data-proto-fullscreen-for="node.id"
            :aria-label="t('artifact.prototype.fullscreen')"
            :title="t('artifact.prototype.fullscreen')"
            @click.stop="enterFullscreen"
          >
            <MaximizeIcon />
          </DouButton>
        </template>
      </div>
    </div>

    <div
      class="proto-stage"
      :data-dou-nodrag="interacting ? '' : undefined"
      @pointerdown="interacting ? $event.stopPropagation() : undefined"
      @wheel="interacting ? $event.stopPropagation() : undefined"
      @dblclick.stop="!interacting && enterInteract()"
    >
      <div v-if="loading" class="proto-state">
        <DouText variant="tertiary" size="sm">{{ t('artifact.prototype.loading') }}</DouText>
      </div>
      <div v-else-if="loadError || !rawHtml" class="proto-state">
        <DouText variant="tertiary" size="sm">{{ t('artifact.prototype.loadError') }}</DouText>
      </div>
      <div v-else-if="fullscreen" class="proto-standby is-fullscreen" />
      <div v-else-if="!iframeMounted" class="proto-standby" @click="activatePreview">
        <img
          v-if="previewImageUrl"
          class="proto-standby-img"
          :src="previewImageUrl"
          :alt="displayTitle"
          draggable="false"
        />
        <div class="proto-standby-overlay" :class="{ 'has-image': Boolean(previewImageUrl) }">
          <DouText v-if="!previewImageUrl" variant="tertiary" size="sm" class="proto-size">
            {{ sizeLabel }}
          </DouText>
          <DouButton
            size="sm"
            variant="soft"
            class="proto-standby-btn"
            data-dou-nodrag
            @pointerdown.stop
            @click.stop="enterInteract"
          >
            <template #leading><MousePointerClickIcon /></template>
            {{ t('artifact.prototype.interact') }}
          </DouButton>
        </div>
      </div>
      <template v-else>
        <iframe
          ref="iframeEl"
          class="proto-iframe"
          :class="{ 'is-interactive': interacting }"
          :style="viewportFrameStyle"
          :srcdoc="sandboxedDoc"
          :title="displayTitle"
          sandbox="allow-scripts"
          referrerpolicy="no-referrer"
          @load="onIframeLoad"
        />
        <div
          v-if="!interacting"
          class="proto-browse-shield"
          :title="t('artifact.prototype.doubleClickHint')"
        />
      </template>
    </div>
  </div>
</template>

<style scoped>
.proto-node {
  position: relative;
  display: flex;
  flex-direction: column;
  width: 100%;
  height: 100%;
  overflow: hidden;
  border-radius: calc(var(--dou-flow-editor-node-radius, var(--dou-radius-container)) - 1px);
  background: var(--dou-color-bg-surface);
}

.proto-node.is-embedded {
  box-sizing: border-box;
  border-radius: 0;
  background: var(--dou-color-bg-canvas);
}

.proto-node.is-embedded.is-flush {
  border-top: 1px solid var(--dou-color-border-subtle);
}

.proto-node.is-embedded.is-flush:not(.is-flush-bottom) {
  border-bottom: 1px solid var(--dou-color-border-subtle);
}

.proto-node.is-embedded.is-flush-bottom {
  border-radius: 0 0 calc(var(--dou-flow-editor-node-radius, var(--dou-radius-container)) - 1px)
    calc(var(--dou-flow-editor-node-radius, var(--dou-radius-container)) - 1px);
}

.proto-node.is-embedded:not(.is-flush) {
  border: 1px solid var(--dou-color-border-subtle);
  border-radius: calc(var(--dou-flow-editor-node-radius, var(--dou-radius-container)) - 2px);
}

.proto-node.is-interacting::after {
  content: '';
  position: absolute;
  inset: 0;
  z-index: 4;
  border-radius: inherit;
  box-shadow: inset 0 0 0 2px var(--dou-color-primary);
  pointer-events: none;
}

.proto-head {
  display: flex;
  flex: none;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  box-sizing: border-box;
  height: 36px;
  min-width: 0;
  padding: 0 6px 0 10px;
  overflow: hidden;
  border-bottom: 1px solid var(--dou-color-border);
  background: var(--dou-color-bg-muted);
}

.proto-title {
  display: flex;
  flex: 1 1 0;
  align-items: center;
  gap: 6px;
  min-width: 0;
  overflow: hidden;
}

.proto-title-text {
  flex: 0 1 auto;
  min-width: 0;
}

.proto-size {
  flex: none;
  white-space: nowrap;
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}

.proto-actions {
  display: flex;
  flex: none;
  flex-shrink: 0;
  align-items: center;
  gap: 2px;
}

.proto-action-btn {
  flex: none;
}

.proto-tweak-count {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 16px;
  height: 16px;
  margin-left: 4px;
  padding: 0 4px;
  border-radius: 999px;
  background: var(--dou-color-primary);
  color: var(--dou-color-primary-on);
  font-size: 11px;
  line-height: 1;
}

.proto-tweak-count.is-compact {
  margin-left: 0;
}

.proto-mode-tag {
  flex: none;
}

.proto-stage {
  position: relative;
  flex: 1;
  min-height: 0;
  overflow: hidden;
  background: var(--dou-color-bg-canvas);
}

.proto-iframe {
  position: absolute;
  border: 0;
  background: #fff;
  transform-origin: top left;
  pointer-events: none;
}

.proto-iframe.is-interactive {
  pointer-events: auto;
}

.proto-browse-shield {
  position: absolute;
  inset: 0;
  z-index: 2;
  background: transparent;
}

.proto-state {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 100%;
  height: 100%;
  padding: 16px;
  box-sizing: border-box;
}

.proto-standby {
  position: relative;
  display: flex;
  align-items: center;
  justify-content: center;
  width: 100%;
  height: 100%;
  background: var(--dou-color-bg-muted);
  cursor: pointer;
}

.proto-standby.is-fullscreen {
  cursor: default;
}

.proto-standby-img {
  width: 100%;
  height: 100%;
  object-fit: contain;
  display: block;
  user-select: none;
}

.proto-standby-overlay {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 8px;
}

.proto-standby-overlay.has-image {
  position: absolute;
  inset: 0;
  justify-content: center;
  background: color-mix(in srgb, var(--dou-color-bg-surface) 28%, transparent);
  opacity: 0;
  transition: opacity 0.15s ease;
}

.proto-standby:hover .proto-standby-overlay.has-image,
.proto-standby:focus-within .proto-standby-overlay.has-image {
  opacity: 1;
}
</style>
