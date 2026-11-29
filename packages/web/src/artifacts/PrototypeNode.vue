<script setup lang="ts">
import type { ArtifactCommentElement } from '@ariadne/core'
import { useFlowEditor, type NodeViewProps } from '@dou-ui/flow'
import { CloseIcon, MaximizeIcon, MousePointerClickIcon, SlidersIcon } from '@dou-ui/icons'
import { DouButton, DouPopover, DouTag, DouText } from 'dou-ui'
import { computed, inject, onBeforeUnmount, onMounted, ref, useTemplateRef, watch } from 'vue'
import { t } from '../i18n'
import {
  PROTOTYPE_TWEAKS_BRIDGE_KEY,
  registerEmbeddedPrototypeController,
  registerPrototypeInspector,
  resolveEmbeddedPrototypeLayout,
} from './prototype-bridge'
import {
  PROTOTYPE_DEFAULT_VIEWPORT_HEIGHT,
  PROTOTYPE_DEFAULT_VIEWPORT_WIDTH,
  PROTOTYPE_HEADER_HEIGHT,
  buildSandboxedPrototypeDoc,
  countModifiedTweaks,
  diffTweakValues,
  effectiveTweakValues,
  extractTweaksFromHtml,
  hasTweakValuesDiff,
  isValidPrototypeSrc,
  normalizePrototypeTweaks,
  resolvePrototypeHeaderLayout,
  sanitizeCommentElement,
  type PrototypeNodeData,
  type PrototypeTweakSpec,
  type PrototypeTweakValues,
} from './prototype-tweaks'
import PrototypeFullscreen from './PrototypeFullscreen.vue'
import PrototypeTweaksPanel from './PrototypeTweaksPanel.vue'

const props = defineProps<NodeViewProps<PrototypeNodeData>>()

function tryUseFlowEditor() {
  try {
    return useFlowEditor()
  } catch {
    return null
  }
}

const flowEditor = tryUseFlowEditor()
const embeddedLayout = computed(() =>
  resolveEmbeddedPrototypeLayout(props.node, flowEditor?.doc.value),
)
const isEmbedded = computed(() => embeddedLayout.value.embedded)
const isFlush = computed(() => embeddedLayout.value.flush)
const isFlushBottom = computed(() => embeddedLayout.value.flushBottom)

const rootEl = useTemplateRef<HTMLElement>('rootEl')
const iframeEl = useTemplateRef<HTMLIFrameElement>('iframeEl')

const frameId = `proto-${props.node.id}-${Math.random().toString(36).slice(2, 8)}`
const interacting = ref(false)
const fullscreen = ref(false)
const fullscreenInitialTweaksOpen = ref(false)
const tweaksOpen = ref(false)

// ---- load raw HTML from inline data.html or project file data.src ----

const fetchedHtml = ref<string | null>(null)
const loading = ref(false)
const loadError = ref(false)

watch(
  () => [props.data.html, props.data.src] as const,
  async ([inlineHtml, src], _, onCleanup) => {
    if (inlineHtml) {
      fetchedHtml.value = null
      loading.value = false
      loadError.value = false
      return
    }
    if (!isValidPrototypeSrc(src)) {
      fetchedHtml.value = null
      loading.value = false
      loadError.value = true
      return
    }
    const controller = new AbortController()
    onCleanup(() => controller.abort())
    loading.value = true
    loadError.value = false
    try {
      const response = await fetch(src, { credentials: 'same-origin', signal: controller.signal })
      if (!response.ok) throw new Error(`HTTP ${response.status}`)
      fetchedHtml.value = await response.text()
    } catch {
      if (!controller.signal.aborted) {
        fetchedHtml.value = null
        loadError.value = true
      }
    } finally {
      if (!controller.signal.aborted) loading.value = false
    }
  },
  { immediate: true },
)

const rawHtml = computed(() => props.data.html ?? fetchedHtml.value ?? '')

// ---- declarative tweaks ----

const tweakSpecs = computed<PrototypeTweakSpec[]>(() => {
  if (Array.isArray(props.data.tweaks) && props.data.tweaks.length > 0) {
    return normalizePrototypeTweaks(props.data.tweaks)
  }
  return extractTweaksFromHtml(rawHtml.value)
})

const tweaksBridge = inject(PROTOTYPE_TWEAKS_BRIDGE_KEY, null)
const sendingTweaks = computed(() => tweaksBridge?.sendingNodeId.value === props.node.id)
const liveValues = ref<PrototypeTweakValues>({})
const savedValues = computed<PrototypeTweakValues>(() =>
  effectiveTweakValues(tweakSpecs.value, props.data.tweakValues),
)

function serializeTweakValues(
  specs: readonly PrototypeTweakSpec[],
  values: PrototypeTweakValues,
): string {
  return JSON.stringify(specs.map((spec) => [spec.key, values[spec.key] ?? spec.default]))
}

function persistPreview(values: PrototypeTweakValues) {
  if (props.readonly || !tweaksBridge) return
  const specs = tweakSpecs.value
  tweaksBridge.setPreview(props.node.id, {
    specsKey: JSON.stringify(specs),
    savedKey: serializeTweakValues(specs, savedValues.value),
    liveValues: { ...values },
  })
}

let lastNodeId: string | null = null
let lastSpecsKey: string | null = null
let lastSavedKey: string | null = null
let lastPreviewRevision = -1

watch(
  [() => props.node.id, tweakSpecs, savedValues, () => tweaksBridge?.previewRevision.value ?? 0],
  ([nodeId, specs, saved, previewRev]) => {
    const nextSpecsKey = JSON.stringify(specs)
    const nextSavedKey = serializeTweakValues(specs, saved)
    if (
      nodeId === lastNodeId &&
      nextSpecsKey === lastSpecsKey &&
      nextSavedKey === lastSavedKey &&
      previewRev === lastPreviewRevision
    ) {
      return
    }
    lastNodeId = nodeId
    lastSpecsKey = nextSpecsKey
    lastSavedKey = nextSavedKey
    lastPreviewRevision = previewRev

    if (!props.readonly && tweaksBridge) {
      const cached = tweaksBridge.getPreview(nodeId)
      if (cached && cached.specsKey === nextSpecsKey && cached.savedKey === nextSavedKey) {
        const restored = effectiveTweakValues(specs, cached.liveValues)
        liveValues.value = restored
        postTweaks(restored)
        return
      }
      if (cached && (specs.length > 0 || !loading.value)) {
        tweaksBridge.clearPreview(nodeId)
      }
    }

    liveValues.value = saved
    postTweaks(saved)
  },
  { immediate: true },
)

const modifiedCount = computed(() => countModifiedTweaks(tweakSpecs.value, liveValues.value))
const hasUnsentChanges = computed(() =>
  hasTweakValuesDiff(tweakSpecs.value, liveValues.value, savedValues.value),
)
const canSendTweaks = computed(
  () =>
    !props.readonly &&
    !!tweaksBridge &&
    hasUnsentChanges.value &&
    !sendingTweaks.value &&
    !tweaksBridge.sending.value,
)
const tweaksSent = computed(() => modifiedCount.value > 0 && !hasUnsentChanges.value)

// Rebuild srcdoc only when the source HTML changes; live tweaks update via postMessage without reload.
const sandboxedDoc = ref('')
watch(
  rawHtml,
  (html) => {
    if (!html) {
      sandboxedDoc.value = ''
      return
    }
    const specs = tweakSpecs.value
    const initial = effectiveTweakValues(specs, liveValues.value)
    sandboxedDoc.value = buildSandboxedPrototypeDoc(html, frameId, specs, initial)
  },
  { immediate: true },
)

function postTweaks(values: PrototypeTweakValues) {
  const win = iframeEl.value?.contentWindow
  if (!win || !Object.keys(values).length) return
  win.postMessage({ type: 'ariadne:tweaks', frameId, values: { ...values } }, '*')
}

function onIframeLoad() {
  postTweaks(liveValues.value)
}

function onTweakChange(next: PrototypeTweakValues) {
  liveValues.value = next
  persistPreview(next)
  postTweaks(next)
}

function onTweakReset() {
  const defaults = effectiveTweakValues(tweakSpecs.value)
  liveValues.value = defaults
  persistPreview(defaults)
  postTweaks(defaults)
}

async function onTweakSend() {
  if (
    !tweaksBridge ||
    props.readonly ||
    !hasUnsentChanges.value ||
    sendingTweaks.value ||
    tweaksBridge.sending.value
  ) {
    return
  }
  const specs = tweakSpecs.value
  const nextDiff = diffTweakValues(specs, liveValues.value)
  const prevDiff = props.data.tweakValues ? { ...props.data.tweakValues } : undefined
  const nextSavedKey = serializeTweakValues(specs, effectiveTweakValues(specs, nextDiff))
  const prevSavedKey = serializeTweakValues(specs, effectiveTweakValues(specs, prevDiff))

  // Keep the local preview cached at room level so rollback or node remount restores it cleanly.
  persistPreview(liveValues.value)

  await tweaksBridge.submitTweaks({
    nodeId: props.node.id,
    nextDiff,
    prevDiff,
    nextSavedKey,
    prevSavedKey,
  })
}

// ---- logical viewport scaling ----

const viewportWidth = computed(() =>
  typeof props.data.viewportWidth === 'number' && props.data.viewportWidth > 0
    ? props.data.viewportWidth
    : PROTOTYPE_DEFAULT_VIEWPORT_WIDTH,
)

const viewportHeight = computed(() =>
  typeof props.data.viewportHeight === 'number' && props.data.viewportHeight > 0
    ? props.data.viewportHeight
    : PROTOTYPE_DEFAULT_VIEWPORT_HEIGHT,
)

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

function enterInteract() {
  interacting.value = true
}

function exitInteract() {
  interacting.value = false
}

function enterFullscreen() {
  const openTweaks = tweaksOpen.value
  tweaksOpen.value = false
  interacting.value = false
  fullscreenInitialTweaksOpen.value = openTweaks
  fullscreen.value = true
}

function exitFullscreen() {
  fullscreen.value = false
  fullscreenInitialTweaksOpen.value = false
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

function onWindowPointerDown(event: PointerEvent) {
  if (!interacting.value || fullscreen.value) return
  const target = event.target as Node | null
  if (!target || !rootEl.value) return
  if (rootEl.value.contains(target)) return
  if (target instanceof Element) {
    if (target.closest('.tweaks-panel')) return
    const host = target.closest('[data-proto-controls-for]')
    if (host?.getAttribute('data-proto-controls-for') === props.node.id) return
  }
  exitInteract()
}

// ---- postMessage bridge (Esc from iframe + semantic comment inspection) ----

const pendingInspects = new Map<string, (element: ArtifactCommentElement | null) => void>()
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
  if (!win) return Promise.resolve(null)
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

let unregisterInspector: (() => void) | null = null
let resizeObserver: ResizeObserver | null = null
const measuredWidth = ref(0)

onMounted(() => {
  window.addEventListener('message', onWindowMessage)
  window.addEventListener('keydown', onWindowKeydown, true)
  window.addEventListener('pointerdown', onWindowPointerDown, true)
  unregisterInspector = registerPrototypeInspector(props.node.id, inspectPoint)
  if (rootEl.value && typeof ResizeObserver !== 'undefined') {
    resizeObserver = new ResizeObserver((entries) => {
      const width = entries[0]?.contentRect.width
      if (typeof width === 'number' && width > 0) measuredWidth.value = width
    })
    resizeObserver.observe(rootEl.value)
  }
})

onBeforeUnmount(() => {
  fullscreen.value = false
  interacting.value = false
  window.removeEventListener('message', onWindowMessage)
  window.removeEventListener('keydown', onWindowKeydown, true)
  window.removeEventListener('pointerdown', onWindowPointerDown, true)
  unregisterInspector?.()
  resizeObserver?.disconnect()
  resizeObserver = null
  for (const resolve of pendingInspects.values()) resolve(null)
  pendingInspects.clear()
})

const displayTitle = computed(() => props.data.title || t('artifact.prototype.defaultTitle'))
const fullscreenTitle = computed(() => {
  if (isEmbedded.value) {
    const parentTitle = (embeddedLayout.value.parent?.data as { title?: unknown } | undefined)
      ?.title
    if (typeof parentTitle === 'string' && parentTitle.trim()) return parentTitle.trim()
  }
  return displayTitle.value
})
const sizeLabel = computed(() => `${viewportWidth.value}×${viewportHeight.value}`)
const titleTooltip = computed(() => `${displayTitle.value} (${sizeLabel.value})`)
const showSend = computed(() => !!tweaksBridge)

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
      <div v-else-if="loadError || !sandboxedDoc" class="proto-state">
        <DouText variant="tertiary" size="sm">{{ t('artifact.prototype.loadError') }}</DouText>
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

    <PrototypeFullscreen
      :open="fullscreen"
      :node-id="node.id"
      :title="fullscreenTitle"
      :raw-html="rawHtml"
      :loading="loading"
      :load-error="loadError"
      :viewport-width="viewportWidth"
      :viewport-height="viewportHeight"
      :tweak-specs="tweakSpecs"
      :live-values="liveValues"
      :modified-count="modifiedCount"
      :readonly="readonly"
      :show-send="showSend"
      :can-send="canSendTweaks"
      :sending="sendingTweaks"
      :sent="tweaksSent"
      :initial-tweaks-open="fullscreenInitialTweaksOpen"
      @update:open="(val) => (val ? enterFullscreen() : exitFullscreen())"
      @tweak-change="onTweakChange"
      @tweak-reset="onTweakReset"
      @tweak-send="onTweakSend"
    />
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
</style>
