import type { FlowDocument, FlowNode } from '@dou-ui/flow'
import { computed, ref, watch, type Ref } from 'vue'
import { t } from '../i18n'
import {
  resolveEmbeddedPrototypeLayout,
  type PrototypePreviewStore,
  type PrototypeTweaksFeedbackBridge,
} from './prototype-bridge'
import {
  PROTOTYPE_DEFAULT_VIEWPORT_HEIGHT,
  PROTOTYPE_DEFAULT_VIEWPORT_WIDTH,
  areTweakValuesEqual,
  countModifiedTweaks,
  diffTweakValues,
  effectiveTweakValues,
  extractTweaksFromHtml,
  hasTweakValuesDiff,
  isValidPrototypeSrc,
  normalizePrototypeTweaks,
  type PrototypeNodeData,
  type PrototypeTweakSpec,
  type PrototypeTweakValues,
} from './prototype-tweaks'

export interface UsePrototypeStateOptions {
  node: Readonly<Ref<FlowNode<PrototypeNodeData> | null>>
  doc: Readonly<Ref<FlowDocument | null | undefined>>
  readonly: Readonly<Ref<boolean>>
  tweaksBridge?: PrototypeTweaksFeedbackBridge | null
  fallbackPreview?: PrototypePreviewStore | null
  htmlCache?: Map<string, string>
  onLiveValuesSync?: (values: PrototypeTweakValues) => void
}

function serializeTweakValues(
  specs: readonly PrototypeTweakSpec[],
  values: PrototypeTweakValues,
): string {
  return JSON.stringify(specs.map((spec) => [spec.key, values[spec.key] ?? spec.default]))
}

/**
 * Shared reactive state for rendering a whiteboard prototype node either inline inside
 * `PrototypeNode` or hosted persistently inside `WhiteboardBody`'s fullscreen overlay.
 */
export function usePrototypeState(options: UsePrototypeStateOptions) {
  const nodeId = computed(() => options.node.value?.id ?? '')
  const data = computed<PrototypeNodeData>(() => options.node.value?.data ?? {})

  const embeddedLayout = computed(() => {
    const current = options.node.value
    if (!current) {
      return { embedded: false, parent: null, flush: false, flushBottom: false }
    }
    return resolveEmbeddedPrototypeLayout(current, options.doc.value)
  })

  // ---- load raw HTML from inline data.html or project file data.src ----

  const fetchedHtml = ref<string | null>(null)
  const loading = ref(false)
  const loadError = ref(false)

  watch(
    () => [options.node.value !== null, data.value.html, data.value.src] as const,
    async ([hasNode, inlineHtml, src], _, onCleanup) => {
      if (!hasNode) {
        fetchedHtml.value = null
        loading.value = false
        loadError.value = false
        return
      }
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
      const cached = options.htmlCache?.get(src)
      if (cached !== undefined) {
        fetchedHtml.value = cached
        loading.value = false
        loadError.value = false
        return
      }
      const controller = new AbortController()
      onCleanup(() => controller.abort())
      loading.value = true
      loadError.value = false
      try {
        const response = await fetch(src, { credentials: 'same-origin', signal: controller.signal })
        if (!response.ok) throw new Error(`HTTP ${response.status}`)
        const text = await response.text()
        if (!controller.signal.aborted) {
          options.htmlCache?.set(src, text)
          fetchedHtml.value = text
        }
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

  const rawHtml = computed(() => data.value.html ?? fetchedHtml.value ?? '')

  // ---- declarative tweaks ----

  const tweakSpecs = computed<PrototypeTweakSpec[]>(() => {
    if (Array.isArray(data.value.tweaks) && data.value.tweaks.length > 0) {
      return normalizePrototypeTweaks(data.value.tweaks)
    }
    return extractTweaksFromHtml(rawHtml.value)
  })

  const previewStore = options.tweaksBridge ?? options.fallbackPreview ?? null
  const sendingTweaks = computed(
    () => Boolean(nodeId.value) && options.tweaksBridge?.sendingNodeId.value === nodeId.value,
  )
  const liveValues = ref<PrototypeTweakValues>({})
  const savedValues = computed<PrototypeTweakValues>(() =>
    effectiveTweakValues(tweakSpecs.value, data.value.tweakValues),
  )

  function persistPreview(values: PrototypeTweakValues) {
    const id = nodeId.value
    if (!id || options.readonly.value || !previewStore) return
    const specs = tweakSpecs.value
    previewStore.setPreview(id, {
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
    [nodeId, tweakSpecs, savedValues, () => previewStore?.previewRevision.value ?? 0],
    ([id, specs, saved, previewRev]) => {
      const nextSpecsKey = JSON.stringify(specs)
      const nextSavedKey = serializeTweakValues(specs, saved)
      if (
        id === lastNodeId &&
        nextSpecsKey === lastSpecsKey &&
        nextSavedKey === lastSavedKey &&
        previewRev === lastPreviewRevision
      ) {
        return
      }
      const nodeChanged = id !== lastNodeId
      lastNodeId = id
      lastSpecsKey = nextSpecsKey
      lastSavedKey = nextSavedKey
      lastPreviewRevision = previewRev

      if (!id) {
        liveValues.value = {}
        return
      }

      if (!options.readonly.value && previewStore) {
        const cached = previewStore.getPreview(id)
        if (cached && cached.specsKey === nextSpecsKey && cached.savedKey === nextSavedKey) {
          const restored = effectiveTweakValues(specs, cached.liveValues)
          if (nodeChanged || !areTweakValuesEqual(liveValues.value, restored)) {
            liveValues.value = restored
            options.onLiveValuesSync?.(restored)
          }
          return
        }
        if (cached && (specs.length > 0 || !loading.value)) {
          previewStore.clearPreview(id)
        }
      }

      if (nodeChanged || !areTweakValuesEqual(liveValues.value, saved)) {
        liveValues.value = saved
        options.onLiveValuesSync?.(saved)
      }
    },
    { immediate: true },
  )

  const modifiedCount = computed(() => countModifiedTweaks(tweakSpecs.value, liveValues.value))
  const hasUnsentChanges = computed(() =>
    hasTweakValuesDiff(tweakSpecs.value, liveValues.value, savedValues.value),
  )
  const showSend = computed(() => Boolean(options.tweaksBridge))
  const canSendTweaks = computed(
    () =>
      !options.readonly.value &&
      Boolean(options.tweaksBridge) &&
      hasUnsentChanges.value &&
      !sendingTweaks.value &&
      !options.tweaksBridge?.sending.value,
  )
  const tweaksSent = computed(() => modifiedCount.value > 0 && !hasUnsentChanges.value)

  function onTweakChange(next: PrototypeTweakValues) {
    if (options.readonly.value) return
    liveValues.value = next
    persistPreview(next)
    options.onLiveValuesSync?.(next)
  }

  function onTweakReset() {
    if (options.readonly.value) return
    const defaults = effectiveTweakValues(tweakSpecs.value)
    liveValues.value = defaults
    persistPreview(defaults)
    options.onLiveValuesSync?.(defaults)
  }

  async function onTweakSend() {
    const id = nodeId.value
    if (
      !id ||
      !options.tweaksBridge ||
      options.readonly.value ||
      !hasUnsentChanges.value ||
      sendingTweaks.value ||
      options.tweaksBridge.sending.value
    ) {
      return
    }
    const specs = tweakSpecs.value
    const nextDiff = diffTweakValues(specs, liveValues.value)
    const prevDiff = data.value.tweakValues ? { ...data.value.tweakValues } : undefined
    const nextSavedKey = serializeTweakValues(specs, effectiveTweakValues(specs, nextDiff))
    const prevSavedKey = serializeTweakValues(specs, effectiveTweakValues(specs, prevDiff))

    // Keep the local preview cached at room level so rollback or node remount restores it cleanly.
    persistPreview(liveValues.value)

    await options.tweaksBridge.submitTweaks({
      nodeId: id,
      nextDiff,
      prevDiff,
      nextSavedKey,
      prevSavedKey,
    })
  }

  // ---- logical viewport & display metadata ----

  const viewportWidth = computed(() =>
    typeof data.value.viewportWidth === 'number' && data.value.viewportWidth > 0
      ? data.value.viewportWidth
      : PROTOTYPE_DEFAULT_VIEWPORT_WIDTH,
  )

  const viewportHeight = computed(() =>
    typeof data.value.viewportHeight === 'number' && data.value.viewportHeight > 0
      ? data.value.viewportHeight
      : PROTOTYPE_DEFAULT_VIEWPORT_HEIGHT,
  )

  const displayTitle = computed(() => data.value.title || t('artifact.prototype.defaultTitle'))
  const fullscreenTitle = computed(() => {
    if (embeddedLayout.value.embedded) {
      const parentTitle = (embeddedLayout.value.parent?.data as { title?: unknown } | undefined)
        ?.title
      if (typeof parentTitle === 'string' && parentTitle.trim()) return parentTitle.trim()
    }
    return displayTitle.value
  })
  const sizeLabel = computed(() => `${viewportWidth.value}×${viewportHeight.value}`)
  const titleTooltip = computed(() => `${displayTitle.value} (${sizeLabel.value})`)

  return {
    nodeId,
    data,
    embeddedLayout,
    loading,
    loadError,
    rawHtml,
    tweakSpecs,
    savedValues,
    liveValues,
    modifiedCount,
    hasUnsentChanges,
    sendingTweaks,
    showSend,
    canSendTweaks,
    tweaksSent,
    viewportWidth,
    viewportHeight,
    displayTitle,
    fullscreenTitle,
    sizeLabel,
    titleTooltip,
    onTweakChange,
    onTweakReset,
    onTweakSend,
  }
}
