<script setup lang="ts">
import { MinimizeIcon, RotateCcwIcon, SlidersIcon } from '@dou-ui/icons'
import { DouButton, DouDialog, DouDrawer, DouText, DouTooltip, useBreakpoints } from 'dou-ui'
import { computed, ref, useTemplateRef, watch } from 'vue'
import { t } from '../i18n'
import {
  buildSandboxedPrototypeDoc,
  effectiveTweakValues,
  resolvePrototypeFullscreenLayout,
  type PrototypeTweakSpec,
  type PrototypeTweakValues,
} from './prototype-tweaks'
import PrototypeTweaksPanel from './PrototypeTweaksPanel.vue'

const props = defineProps<{
  open: boolean
  nodeId: string
  title: string
  rawHtml: string
  loading: boolean
  loadError: boolean
  viewportWidth: number
  viewportHeight: number
  tweakSpecs: PrototypeTweakSpec[]
  liveValues: PrototypeTweakValues
  modifiedCount: number
  readonly: boolean
  showSend: boolean
  canSend: boolean
  sending: boolean
  sent: boolean
  initialTweaksOpen?: boolean
}>()

const emit = defineEmits<{
  'update:open': [open: boolean]
  tweakChange: [values: PrototypeTweakValues]
  tweakReset: []
  tweakSend: []
}>()

const breakpoints = useBreakpoints()
const isNarrow = computed(() => !breakpoints.md)
const isCompactHeader = computed(() => !breakpoints.sm)

const stageEl = useTemplateRef<HTMLElement>('stageEl')
const iframeEl = useTemplateRef<HTMLIFrameElement>('iframeEl')

let frameSeq = 0
const activeFrameId = ref('')
const tweaksOpen = ref(false)
const pendingInitialTweaks = ref(false)
const hasTweaks = computed(() => props.tweakSpecs.length > 0)

function nextFrameId(nodeId: string): string {
  frameSeq += 1
  return `proto-fs-${nodeId || 'node'}-${frameSeq}-${Math.random().toString(36).slice(2, 8)}`
}

watch(
  [() => props.open, () => props.nodeId],
  ([isOpen]) => {
    if (isOpen) {
      if (props.initialTweaksOpen && !isNarrow.value) {
        if (hasTweaks.value) {
          tweaksOpen.value = true
          pendingInitialTweaks.value = false
        } else {
          tweaksOpen.value = false
          pendingInitialTweaks.value = props.loading
        }
      } else {
        tweaksOpen.value = false
        pendingInitialTweaks.value = false
      }
    } else {
      tweaksOpen.value = false
      pendingInitialTweaks.value = false
    }
  },
  { immediate: true },
)

watch([hasTweaks, () => props.loading], ([available, isLoading]) => {
  if (!available) {
    tweaksOpen.value = false
    if (!isLoading) pendingInitialTweaks.value = false
    return
  }
  if (pendingInitialTweaks.value && props.open && !isNarrow.value) {
    tweaksOpen.value = true
    pendingInitialTweaks.value = false
  }
})

// ---- sandboxed document & live tweaks sync ----

const sandboxedDoc = ref('')
let lastDocKey = ''

function postTweaks(values: PrototypeTweakValues) {
  const win = iframeEl.value?.contentWindow
  if (!win || !activeFrameId.value || !Object.keys(values).length) return
  win.postMessage(
    { type: 'ariadne:tweaks', frameId: activeFrameId.value, values: { ...values } },
    '*',
  )
}

const specsKey = computed(() => JSON.stringify(props.tweakSpecs))

function syncSandboxedDoc(forceRebuild = false) {
  if (!props.open) return
  if (!props.rawHtml) {
    sandboxedDoc.value = ''
    lastDocKey = ''
    activeFrameId.value = ''
    return
  }
  const nextKey = `${props.nodeId}\0${props.rawHtml}\0${specsKey.value}`
  if (!forceRebuild && nextKey === lastDocKey && sandboxedDoc.value) {
    postTweaks(props.liveValues)
    return
  }
  lastDocKey = nextKey
  const nextId = nextFrameId(props.nodeId)
  activeFrameId.value = nextId
  const initial = effectiveTweakValues(props.tweakSpecs, props.liveValues)
  sandboxedDoc.value = buildSandboxedPrototypeDoc(props.rawHtml, nextId, props.tweakSpecs, initial)
}

watch(
  [() => props.open, () => props.nodeId, () => props.rawHtml, specsKey],
  ([isOpen, nodeId], prev) => {
    const wasOpen = prev?.[0] ?? false
    const prevNodeId = prev?.[1] ?? ''
    if (isOpen) syncSandboxedDoc(!wasOpen || nodeId !== prevNodeId)
  },
  { immediate: true },
)

watch(
  () => props.liveValues,
  (values) => {
    if (!props.open) return
    postTweaks(values)
  },
  { deep: true },
)

function onIframeLoad() {
  postTweaks(props.liveValues)
}

function toggleTweaks() {
  pendingInitialTweaks.value = false
  tweaksOpen.value = !tweaksOpen.value
}

function close() {
  emit('update:open', false)
}

function onDialogOpenChange(next: boolean) {
  if (!next) close()
}

function onDialogClosed() {
  if (props.open) return
  sandboxedDoc.value = ''
  lastDocKey = ''
  activeFrameId.value = ''
}

// ---- Esc key forwarded from inside the sandboxed iframe ----

function onWindowMessage(event: MessageEvent) {
  if (!props.open || !activeFrameId.value) return
  const win = iframeEl.value?.contentWindow
  if (!win || event.source !== win) return
  const msg = event.data as Record<string, unknown> | null
  if (!msg || typeof msg !== 'object' || msg.frameId !== activeFrameId.value) return
  if (msg.type === 'ariadne:escape') {
    if (isNarrow.value && tweaksOpen.value) {
      tweaksOpen.value = false
    } else {
      close()
    }
  }
}

watch(
  () => props.open,
  (isOpen, _, onCleanup) => {
    if (!isOpen || typeof window === 'undefined') return
    window.addEventListener('message', onWindowMessage)
    onCleanup(() => {
      window.removeEventListener('message', onWindowMessage)
    })
  },
  { immediate: true },
)

// ---- responsive stage sizing ----

const measuredStageWidth = ref(0)
const measuredStageHeight = ref(0)

function updateStageSize(width: number, height: number) {
  if (width > 0) measuredStageWidth.value = width
  if (height > 0) measuredStageHeight.value = height
}

watch(
  stageEl,
  (el, _, onCleanup) => {
    if (!el) return
    const rect = el.getBoundingClientRect()
    updateStageSize(rect.width, rect.height)
    if (typeof ResizeObserver === 'undefined') return
    const observer = new ResizeObserver((entries) => {
      const box = entries[0]?.contentRect
      if (box) updateStageSize(box.width, box.height)
    })
    observer.observe(el)
    onCleanup(() => observer.disconnect())
  },
  { flush: 'post' },
)

const stageWidth = computed(() => {
  if (measuredStageWidth.value > 0) return measuredStageWidth.value
  return typeof window !== 'undefined' && window.innerWidth > 0 ? window.innerWidth : 1280
})

const stageHeight = computed(() => {
  if (measuredStageHeight.value > 0) return measuredStageHeight.value
  return typeof window !== 'undefined' && window.innerHeight > 44 ? window.innerHeight - 44 : 800
})

const stageLayout = computed(() =>
  resolvePrototypeFullscreenLayout(
    stageWidth.value,
    stageHeight.value,
    props.viewportWidth,
    props.viewportHeight,
  ),
)

const frameStyle = computed(() =>
  stageLayout.value.mode === 'framed'
    ? {
        width: `${stageLayout.value.renderedWidth}px`,
        height: `${stageLayout.value.renderedHeight}px`,
      }
    : undefined,
)

const iframeStyle = computed(() => {
  if (stageLayout.value.mode !== 'framed') return undefined
  const s = stageLayout.value.scale
  return {
    width: `${props.viewportWidth}px`,
    height: `${props.viewportHeight}px`,
    transform: s < 1 ? `scale(${s})` : undefined,
  }
})

const sizeLabel = computed(() => `${props.viewportWidth}×${props.viewportHeight}`)
const titleTooltip = computed(() => `${props.title} (${sizeLabel.value})`)
</script>

<template>
  <DouDialog
    :open="open"
    fullscreen
    :closable="false"
    :close-on-mask="false"
    destroy-on-close
    class="proto-fs-dialog"
    :aria-label="title"
    @update:open="onDialogOpenChange"
    @closed="onDialogClosed"
  >
    <div class="proto-fs" data-proto-fullscreen>
      <header class="proto-fs-head">
        <div class="proto-fs-title">
          <DouText weight="medium" truncate class="proto-fs-title-text" :title="titleTooltip">
            {{ title }}
          </DouText>
          <DouText
            v-if="!isCompactHeader"
            variant="tertiary"
            size="sm"
            class="proto-fs-size"
            :title="sizeLabel"
          >
            {{ sizeLabel }}
          </DouText>
        </div>

        <div class="proto-fs-actions">
          <DouButton
            v-if="hasTweaks"
            size="sm"
            class="proto-fs-tweaks-btn"
            :variant="tweaksOpen || modifiedCount > 0 ? 'soft' : 'ghost'"
            :tone="tweaksOpen || modifiedCount > 0 ? 'primary' : 'neutral'"
            :aria-pressed="tweaksOpen"
            :aria-label="t('artifact.prototype.tweaksTitle')"
            :title="t('artifact.prototype.tweaksTitle')"
            @click="toggleTweaks"
          >
            <template #leading><SlidersIcon /></template>
            {{ t('artifact.prototype.tweaks') }}
            <span v-if="modifiedCount > 0" class="proto-fs-tweak-count">
              {{ modifiedCount }}
            </span>
          </DouButton>

          <DouTooltip
            v-if="isCompactHeader"
            :content="t('artifact.prototype.exitFullscreen')"
            placement="bottom"
          >
            <DouButton
              size="sm"
              variant="ghost"
              class="proto-fs-exit-btn duo-dialog-close"
              :aria-label="t('artifact.prototype.exitFullscreen')"
              @click="close"
            >
              <MinimizeIcon />
            </DouButton>
          </DouTooltip>
          <DouButton
            v-else
            size="sm"
            variant="ghost"
            class="proto-fs-exit-btn duo-dialog-close"
            :aria-label="t('artifact.prototype.exitFullscreen')"
            @click="close"
          >
            <template #leading><MinimizeIcon /></template>
            {{ t('artifact.prototype.exitFullscreen') }}
          </DouButton>
        </div>
      </header>

      <div class="proto-fs-body">
        <div
          ref="stageEl"
          class="proto-fs-stage"
          :class="{ 'is-framed': stageLayout.mode === 'framed' }"
        >
          <div v-if="loading" class="proto-fs-state">
            <DouText variant="tertiary" size="sm">{{ t('artifact.prototype.loading') }}</DouText>
          </div>
          <div v-else-if="loadError || !sandboxedDoc" class="proto-fs-state">
            <DouText variant="tertiary" size="sm">{{ t('artifact.prototype.loadError') }}</DouText>
          </div>
          <div
            v-else
            class="proto-fs-frame"
            :class="stageLayout.mode === 'framed' ? 'is-framed' : 'is-fill'"
            :style="frameStyle"
          >
            <iframe
              ref="iframeEl"
              class="proto-fs-iframe"
              :class="stageLayout.mode === 'framed' ? 'is-framed' : 'is-fill'"
              :style="iframeStyle"
              :srcdoc="sandboxedDoc"
              :title="title"
              sandbox="allow-scripts"
              referrerpolicy="no-referrer"
              @load="onIframeLoad"
            />
          </div>
        </div>

        <aside
          v-if="hasTweaks && tweaksOpen && !isNarrow"
          class="proto-fs-tweaks-aside"
          :aria-label="t('artifact.prototype.tweaksTitle')"
        >
          <PrototypeTweaksPanel
            layout="panel"
            :specs="tweakSpecs"
            :values="liveValues"
            :readonly="readonly"
            :show-send="showSend"
            :can-send="canSend"
            :sending="sending"
            :sent="sent"
            @change="emit('tweakChange', $event)"
            @reset="emit('tweakReset')"
            @send="emit('tweakSend')"
          />
        </aside>
      </div>

      <DouDrawer
        v-if="hasTweaks && isNarrow"
        :open="tweaksOpen"
        placement="bottom"
        swipeable
        :snap-points="['68%', '92%']"
        destroy-on-close
        class="proto-fs-tweaks-drawer"
        :aria-label="t('artifact.prototype.tweaksTitle')"
        @update:open="(val) => (tweaksOpen = val)"
      >
        <template #title>
          <div class="proto-fs-drawer-title">
            <DouText weight="medium" truncate>
              {{ t('artifact.prototype.tweaksTitle') }}
            </DouText>
            <DouButton
              v-if="modifiedCount > 0 && !readonly"
              size="sm"
              variant="ghost"
              class="proto-fs-drawer-reset"
              @click="emit('tweakReset')"
            >
              <template #leading><RotateCcwIcon /></template>
              {{ t('artifact.prototype.tweaksReset') }}
            </DouButton>
          </div>
        </template>
        <div class="proto-fs-tweaks-sheet">
          <PrototypeTweaksPanel
            layout="panel"
            hide-header
            :specs="tweakSpecs"
            :values="liveValues"
            :readonly="readonly"
            :show-send="showSend"
            :can-send="canSend"
            :sending="sending"
            :sent="sent"
            @change="emit('tweakChange', $event)"
            @reset="emit('tweakReset')"
            @send="emit('tweakSend')"
          />
        </div>
      </DouDrawer>
    </div>
  </DouDialog>
</template>

<style scoped>
.proto-fs-dialog {
  --dou-dialog-padding: 0;
}

.proto-fs {
  box-sizing: border-box;
  display: flex;
  flex-direction: column;
  height: 100%;
  min-height: 0;
  overflow: hidden;
  padding-top: var(--ariadne-safe-top);
  padding-right: var(--ariadne-safe-right);
  padding-bottom: var(--ariadne-safe-bottom);
  padding-left: var(--ariadne-safe-left);
  background: var(--dou-color-bg-surface);
}

.proto-fs-head {
  display: flex;
  flex: none;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  box-sizing: border-box;
  height: 44px;
  min-width: 0;
  padding: 0 8px 0 16px;
  border-bottom: 1px solid var(--dou-color-border);
  background: var(--dou-color-bg-surface);
}

.proto-fs-title {
  display: flex;
  flex: 1 1 0;
  align-items: center;
  gap: 8px;
  min-width: 0;
  overflow: hidden;
}

.proto-fs-title-text {
  flex: 0 1 auto;
  min-width: 0;
}

.proto-fs-size {
  flex: none;
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
}

.proto-fs-actions {
  display: flex;
  flex: none;
  align-items: center;
  gap: 4px;
}

.proto-fs-tweaks-btn,
.proto-fs-exit-btn {
  flex: none;
}

.proto-fs-tweak-count {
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

.proto-fs-body {
  display: flex;
  flex: 1;
  min-width: 0;
  min-height: 0;
  overflow: hidden;
}

.proto-fs-stage {
  position: relative;
  flex: 1;
  min-width: 0;
  min-height: 0;
  overflow: hidden;
  background: var(--dou-color-bg-canvas);
}

.proto-fs-stage.is-framed {
  display: flex;
  align-items: center;
  justify-content: center;
}

.proto-fs-frame {
  flex: none;
  overflow: hidden;
  background: #fff;
}

.proto-fs-frame.is-fill {
  box-sizing: border-box;
  width: 100%;
  height: 100%;
}

.proto-fs-frame.is-framed {
  box-sizing: content-box;
  border: 1px solid var(--dou-color-border);
  border-radius: var(--dou-radius-container);
  box-shadow: var(--dou-shadow-md);
}

.proto-fs-iframe {
  display: block;
  border: 0;
  background: #fff;
}

.proto-fs-iframe.is-fill {
  width: 100%;
  height: 100%;
}

.proto-fs-iframe.is-framed {
  transform-origin: top left;
}

.proto-fs-state {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 100%;
  height: 100%;
  padding: 24px;
  box-sizing: border-box;
}

.proto-fs-tweaks-aside {
  display: flex;
  flex: none;
  flex-direction: column;
  box-sizing: border-box;
  width: 312px;
  min-height: 0;
  padding: 14px 16px;
  border-left: 1px solid var(--dou-color-border);
  background: var(--dou-color-bg-surface);
}

.proto-fs-drawer-title {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  width: 100%;
  min-width: 0;
}

.proto-fs-drawer-reset {
  flex-shrink: 0;
}

.proto-fs-tweaks-sheet {
  box-sizing: border-box;
  display: flex;
  flex-direction: column;
  height: 100%;
  min-height: 0;
  padding-bottom: var(--ariadne-safe-bottom);
}
</style>
