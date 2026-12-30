<script setup lang="ts">
import {
  CopyIcon,
  ExternalLinkIcon,
  FileDiffIcon,
  RefreshIcon,
  SettingsIcon,
  SlidersIcon,
} from '@dou-ui/icons'
import {
  DouButton,
  DouDropdown,
  DouDropdownGroup,
  DouDropdownItem,
  DouPopover,
  DouStatusDot,
  DouText,
  toast,
  useClipboard,
} from 'dou-ui'
import {
  computed,
  inject,
  onBeforeUnmount,
  shallowRef,
  useTemplateRef,
  watch,
  type Component,
} from 'vue'
import {
  api,
  type StatusBarAction,
  type StatusBarEntryConfig,
  type StatusBarItemView,
} from '../api'
import { t } from '../i18n'
import { openSettingsKey } from '../open-settings'
import { useOpenView } from '../opened-from'
import {
  applyStatusBarSettings,
  refreshConversationStatusBar,
  refreshStatusBarSettings,
  report,
  state,
} from '../store'
import {
  computeVisibleStatusBarItems,
  isBuiltinStatusBarId,
  pluginKindFromEntryId,
  scopeMatchesRole,
  statusBarEntryIcon,
  statusBarEntryTitle,
  statusBarIconComponent,
} from './status-bar-meta'

const props = defineProps<{
  conversationId: string
  threadId?: string | null
  previewItems?: StatusBarItemView[]
}>()

const openSettings = inject(openSettingsKey, () => {})
const openView = useOpenView()
const clipboard = useClipboard()

const barRef = useTemplateRef<HTMLElement>('bar')
const measureRef = useTemplateRef<HTMLElement>('measure')

const containerWidth = shallowRef(0)
const measuredWidths = shallowRef<ReadonlyMap<string, number>>(new Map())
const openDetailId = shallowRef<string | null>(null)
const overflowOpen = shallowRef(false)
const quickConfigOpen = shallowRef(false)
const savingQuick = shallowRef(false)
const refreshing = shallowRef(false)

const role = computed<'thread' | 'coordinator'>(() => (props.threadId ? 'thread' : 'coordinator'))
const settingsEnabled = computed(
  () => props.previewItems !== undefined || (state.statusBarSettings?.enabled ?? true),
)
const items = computed<StatusBarItemView[]>(
  () => props.previewItems ?? state.statusBar[props.conversationId]?.items ?? [],
)
const visible = computed(() => settingsEnabled.value && items.value.length > 0)

const layout = computed(() =>
  computeVisibleStatusBarItems(items.value, measuredWidths.value, containerWidth.value),
)

const quickEntries = computed<StatusBarEntryConfig[]>(() => {
  const settings = state.statusBarSettings
  if (!settings) return []
  const loadedKinds = new Set(settings.providers.map((provider) => provider.kind))
  return settings.entries.filter((entry) => {
    if (!scopeMatchesRole(entry.scope, role.value)) return false
    if (isBuiltinStatusBarId(entry.id)) return true
    const kind = pluginKindFromEntryId(entry.id)
    return kind !== null && loadedKinds.has(kind)
  })
})

function horizontalPadding(element: HTMLElement): number {
  if (typeof window === 'undefined' || typeof window.getComputedStyle !== 'function') return 0
  const style = window.getComputedStyle(element)
  const left = Number.parseFloat(style.paddingLeft)
  const right = Number.parseFloat(style.paddingRight)
  return (Number.isFinite(left) ? left : 0) + (Number.isFinite(right) ? right : 0)
}

function sameWidths(a: ReadonlyMap<string, number>, b: ReadonlyMap<string, number>): boolean {
  if (a.size !== b.size) return false
  for (const [id, width] of a) {
    if (b.get(id) !== width) return false
  }
  return true
}

function readContainerWidth(bar: HTMLElement): number {
  const clientWidth = bar.clientWidth
  if (clientWidth <= 0) return 0
  return Math.max(0, clientWidth - horizontalPadding(bar))
}

let measureRafId: number | null = null
let containerMeasured = false
const measuredSignatures = new Map<string, string>()

function cancelScheduledMeasure() {
  if (measureRafId !== null && typeof cancelAnimationFrame === 'function') {
    cancelAnimationFrame(measureRafId)
  }
  measureRafId = null
}

function updateContainerWidth(width: number) {
  const next = Math.max(0, Math.floor(width))
  containerMeasured = true
  if (containerWidth.value !== next) {
    containerWidth.value = next
  }
}

function measureItemWidths(forceAll = false) {
  const bar = barRef.value
  if (!bar) return
  if (!containerMeasured) {
    updateContainerWidth(readContainerWidth(bar))
  }
  const measure = measureRef.value
  if (!measure) return

  const currentItems = items.value
  if (currentItems.length === 0) {
    measuredSignatures.clear()
    if (measuredWidths.value.size > 0) {
      measuredWidths.value = new Map()
    }
    return
  }

  const prev = measuredWidths.value
  const nextSigs = new Map<string, string>()
  const dirtyIds = new Set<string>()
  for (const item of currentItems) {
    const sig = `${item.text}\0${item.icon ?? ''}\0${item.dot ? 1 : 0}`
    nextSigs.set(item.id, sig)
    if (forceAll || measuredSignatures.get(item.id) !== sig || !prev.has(item.id)) {
      dirtyIds.add(item.id)
    }
  }

  let membershipChanged = prev.size !== nextSigs.size
  if (!membershipChanged) {
    for (const id of nextSigs.keys()) {
      if (!prev.has(id)) {
        membershipChanged = true
        break
      }
    }
  }
  if (!membershipChanged && dirtyIds.size === 0) {
    return
  }

  const next = new Map<string, number>()
  if (dirtyIds.size > 0) {
    for (const child of measure.children) {
      if (!(child instanceof HTMLElement)) continue
      const id = child.dataset.sbMeasureId
      if (!id || !nextSigs.has(id)) continue
      if (dirtyIds.has(id)) {
        const width = Math.ceil(child.getBoundingClientRect().width)
        if (width > 0) next.set(id, width)
      } else {
        const cached = prev.get(id)
        if (cached !== undefined) next.set(id, cached)
      }
    }
  } else {
    for (const id of nextSigs.keys()) {
      const cached = prev.get(id)
      if (cached !== undefined) next.set(id, cached)
    }
  }

  measuredSignatures.clear()
  for (const [id, sig] of nextSigs) {
    if (next.has(id)) measuredSignatures.set(id, sig)
  }

  if (!sameWidths(prev, next)) {
    measuredWidths.value = next
  }
}

function scheduleMeasure(forceAll = false) {
  if (!barRef.value) return
  if (typeof requestAnimationFrame !== 'function') {
    measureItemWidths(forceAll)
    return
  }
  if (measureRafId !== null) {
    if (!forceAll) return
    cancelScheduledMeasure()
  }
  measureRafId = requestAnimationFrame(() => {
    measureRafId = null
    measureItemWidths(forceAll)
  })
}

watch(
  barRef,
  (bar, _, cleanup) => {
    cancelScheduledMeasure()
    containerMeasured = false
    measuredSignatures.clear()
    if (!bar) {
      containerWidth.value = 0
      if (measuredWidths.value.size > 0) {
        measuredWidths.value = new Map()
      }
      return
    }
    if (typeof ResizeObserver !== 'undefined') {
      const observer = new ResizeObserver((entries) => {
        const entry = entries[entries.length - 1]
        if (entry) {
          const boxInline = entry.contentBoxSize?.[0]?.inlineSize
          const rectWidth = entry.contentRect?.width
          const width =
            typeof boxInline === 'number' && boxInline > 0
              ? boxInline
              : typeof rectWidth === 'number' && rectWidth > 0
                ? rectWidth
                : readContainerWidth(bar)
          updateContainerWidth(width)
        } else {
          updateContainerWidth(readContainerWidth(bar))
        }
        if (
          containerWidth.value > 0 &&
          measuredWidths.value.size < items.value.length &&
          measureRafId === null
        ) {
          measureItemWidths(false)
        }
      })
      observer.observe(bar)
      cleanup(() => observer.disconnect())
    }
    scheduleMeasure(true)
  },
  { flush: 'post' },
)

const itemsMeasureKey = computed(() =>
  visible.value
    ? items.value
        .map((item) => `${item.id}:${item.text}:${item.icon ?? ''}:${item.dot ? 1 : 0}`)
        .join('|')
    : '',
)

watch(
  itemsMeasureKey,
  (next, prev) => {
    if (!next || next === prev || !barRef.value) return
    scheduleMeasure(false)
  },
  { flush: 'post' },
)

watch(quickConfigOpen, (open) => {
  if (open) {
    void refreshStatusBarSettings()
  }
})

onBeforeUnmount(() => {
  cancelScheduledMeasure()
})

function actionLabel(action: StatusBarAction): string {
  if (action.label) return action.label
  switch (action.kind) {
    case 'copy':
      return t('statusBar.action.copy')
    case 'refresh':
      return t('statusBar.action.refresh')
    case 'open_changes':
      return t('statusBar.action.openChanges')
    case 'open_pr':
      return t('statusBar.action.openPr')
    case 'open_settings':
      return t('statusBar.action.openSettings')
  }
}

function actionIcon(action: StatusBarAction): Component {
  switch (action.kind) {
    case 'copy':
      return CopyIcon
    case 'refresh':
      return RefreshIcon
    case 'open_changes':
      return FileDiffIcon
    case 'open_pr':
      return ExternalLinkIcon
    case 'open_settings':
      return SettingsIcon
  }
}

function canRunAction(action?: StatusBarAction): boolean {
  if (!action) return false
  if (action.kind === 'open_changes') return Boolean(props.threadId)
  if (action.kind === 'open_pr') return Boolean(action.value && /^https?:\/\//i.test(action.value))
  if (action.kind === 'copy') return Boolean(action.value)
  return true
}

async function runAction(item: StatusBarItemView, action?: StatusBarAction) {
  if (!action || !canRunAction(action)) return
  openDetailId.value = null
  overflowOpen.value = false
  switch (action.kind) {
    case 'copy':
      if (action.value) {
        await clipboard.copy(action.value)
        toast.success(t('statusBar.copied'))
      }
      return
    case 'refresh': {
      const providerKind = pluginKindFromEntryId(item.providerId) ?? undefined
      refreshing.value = true
      try {
        await refreshConversationStatusBar(props.conversationId, { providerKind, force: true })
      } finally {
        refreshing.value = false
      }
      return
    }
    case 'open_changes':
      if (props.threadId) {
        openView({ kind: 'changes', threadId: props.threadId })
      }
      return
    case 'open_pr':
      if (action.value && /^https?:\/\//i.test(action.value)) {
        window.open(action.value, '_blank', 'noopener,noreferrer')
      }
      return
    case 'open_settings':
      openSettings('statusBar')
      return
  }
}

async function toggleQuickEntry(entryId: string, enabled: boolean) {
  const current = state.statusBarSettings
  if (!current || savingQuick.value) return
  const nextEntries = current.entries.map((entry) =>
    entry.id === entryId ? { ...entry, enabled } : { ...entry },
  )

  savingQuick.value = true
  try {
    const saved = await api.saveStatusBarSettings({
      enabled: current.enabled,
      entries: nextEntries,
      providers: {},
    })
    applyStatusBarSettings(saved)
  } catch (error) {
    report(error)
  } finally {
    savingQuick.value = false
  }
}

async function refreshAllNow() {
  quickConfigOpen.value = false
  if (refreshing.value) return
  refreshing.value = true
  try {
    await refreshConversationStatusBar(props.conversationId, { force: true })
  } finally {
    refreshing.value = false
  }
}

function openFullSettings() {
  quickConfigOpen.value = false
  openSettings('statusBar')
}

function itemLabel(id: string): string {
  return statusBarEntryTitle(id, state.statusBarSettings?.providers ?? [])
}
</script>

<template>
  <div
    v-if="visible"
    ref="bar"
    class="conversation-status-bar"
    role="region"
    :aria-label="t('statusBar.region')"
    data-conversation-status-bar
  >
    <!-- Off-screen width probe so overflowing items keep accurate widths when space widens. -->
    <div ref="measure" class="status-bar-measure" aria-hidden="true">
      <span
        v-for="item in items"
        :key="`m:${item.id}`"
        class="status-bar-item"
        :data-sb-measure-id="item.id"
      >
        <DouStatusDot v-if="item.dot" size="sm" :tone="item.tone" class="status-bar-dot" />
        <component
          :is="statusBarIconComponent(item.icon)"
          v-if="statusBarIconComponent(item.icon)"
          class="status-bar-icon"
        />
        <span class="status-bar-text">{{ item.text }}</span>
      </span>
    </div>

    <div class="status-bar-group is-left">
      <template v-for="item in layout.left" :key="item.id">
        <DouPopover
          v-if="item.detail"
          :open="openDetailId === item.id"
          trigger="click"
          placement="top-start"
          :width="260"
          @update:open="
            (val) => (openDetailId = val ? item.id : openDetailId === item.id ? null : openDetailId)
          "
        >
          <button
            type="button"
            class="status-bar-item is-interactive"
            :class="[
              `is-${item.tone}`,
              { 'is-streaming': item.streaming, 'is-open': openDetailId === item.id },
            ]"
            :title="item.tooltip"
            :data-status-bar-item="item.id"
          >
            <DouStatusDot
              v-if="item.dot"
              size="sm"
              :tone="item.tone"
              :ripple="item.streaming"
              class="status-bar-dot"
              aria-hidden="true"
            />
            <component
              :is="statusBarIconComponent(item.icon)"
              v-if="statusBarIconComponent(item.icon)"
              class="status-bar-icon"
              aria-hidden="true"
            />
            <span class="status-bar-text">{{ item.text }}</span>
          </button>
          <template #content>
            <div class="status-bar-detail">
              <div
                v-if="item.detail.title || canRunAction(item.action)"
                class="status-bar-detail-head"
                :class="{ 'has-rows': item.detail.rows.length > 0 }"
              >
                <DouText
                  v-if="item.detail.title"
                  size="sm"
                  weight="medium"
                  class="status-bar-detail-title"
                >
                  {{ item.detail.title }}
                </DouText>
                <DouButton
                  v-if="canRunAction(item.action)"
                  size="xs"
                  variant="ghost"
                  class="status-bar-detail-action"
                  :loading="item.action!.kind === 'refresh' && refreshing"
                  @click="runAction(item, item.action)"
                >
                  <template #leading>
                    <component :is="actionIcon(item.action!)" />
                  </template>
                  {{ actionLabel(item.action!) }}
                </DouButton>
              </div>
              <div v-if="item.detail.rows.length" class="status-bar-detail-rows">
                <div
                  v-for="(row, index) in item.detail.rows"
                  :key="index"
                  class="status-bar-detail-row"
                >
                  <span class="status-bar-detail-label">{{ row.label }}</span>
                  <span
                    class="status-bar-detail-value"
                    :class="row.tone ? `is-${row.tone}` : undefined"
                  >
                    {{ row.value }}
                  </span>
                </div>
              </div>
            </div>
          </template>
        </DouPopover>

        <button
          v-else-if="canRunAction(item.action)"
          type="button"
          class="status-bar-item is-interactive"
          :class="[`is-${item.tone}`, { 'is-streaming': item.streaming }]"
          :title="item.tooltip"
          :data-status-bar-item="item.id"
          @click="runAction(item, item.action)"
        >
          <DouStatusDot
            v-if="item.dot"
            size="sm"
            :tone="item.tone"
            :ripple="item.streaming"
            class="status-bar-dot"
            aria-hidden="true"
          />
          <component
            :is="statusBarIconComponent(item.icon)"
            v-if="statusBarIconComponent(item.icon)"
            class="status-bar-icon"
            aria-hidden="true"
          />
          <span class="status-bar-text">{{ item.text }}</span>
        </button>

        <span
          v-else
          class="status-bar-item"
          :class="[`is-${item.tone}`, { 'is-streaming': item.streaming }]"
          :title="item.tooltip"
          :data-status-bar-item="item.id"
        >
          <DouStatusDot
            v-if="item.dot"
            size="sm"
            :tone="item.tone"
            :ripple="item.streaming"
            class="status-bar-dot"
            aria-hidden="true"
          />
          <component
            :is="statusBarIconComponent(item.icon)"
            v-if="statusBarIconComponent(item.icon)"
            class="status-bar-icon"
            aria-hidden="true"
          />
          <span class="status-bar-text">{{ item.text }}</span>
        </span>
      </template>
    </div>

    <div class="status-bar-spacer" aria-hidden="true" />

    <div v-if="layout.right.length" class="status-bar-group is-right">
      <template v-for="item in layout.right" :key="item.id">
        <DouPopover
          v-if="item.detail"
          :open="openDetailId === item.id"
          trigger="click"
          placement="top-end"
          :width="260"
          @update:open="
            (val) => (openDetailId = val ? item.id : openDetailId === item.id ? null : openDetailId)
          "
        >
          <button
            type="button"
            class="status-bar-item is-interactive"
            :class="[
              `is-${item.tone}`,
              { 'is-streaming': item.streaming, 'is-open': openDetailId === item.id },
            ]"
            :title="item.tooltip"
            :data-status-bar-item="item.id"
          >
            <DouStatusDot
              v-if="item.dot"
              size="sm"
              :tone="item.tone"
              :ripple="item.streaming"
              class="status-bar-dot"
              aria-hidden="true"
            />
            <component
              :is="statusBarIconComponent(item.icon)"
              v-if="statusBarIconComponent(item.icon)"
              class="status-bar-icon"
              aria-hidden="true"
            />
            <span class="status-bar-text">{{ item.text }}</span>
          </button>
          <template #content>
            <div class="status-bar-detail">
              <div
                v-if="item.detail.title || canRunAction(item.action)"
                class="status-bar-detail-head"
                :class="{ 'has-rows': item.detail.rows.length > 0 }"
              >
                <DouText
                  v-if="item.detail.title"
                  size="sm"
                  weight="medium"
                  class="status-bar-detail-title"
                >
                  {{ item.detail.title }}
                </DouText>
                <DouButton
                  v-if="canRunAction(item.action)"
                  size="xs"
                  variant="ghost"
                  class="status-bar-detail-action"
                  :loading="item.action!.kind === 'refresh' && refreshing"
                  @click="runAction(item, item.action)"
                >
                  <template #leading>
                    <component :is="actionIcon(item.action!)" />
                  </template>
                  {{ actionLabel(item.action!) }}
                </DouButton>
              </div>
              <div v-if="item.detail.rows.length" class="status-bar-detail-rows">
                <div
                  v-for="(row, index) in item.detail.rows"
                  :key="index"
                  class="status-bar-detail-row"
                >
                  <span class="status-bar-detail-label">{{ row.label }}</span>
                  <span
                    class="status-bar-detail-value"
                    :class="row.tone ? `is-${row.tone}` : undefined"
                  >
                    {{ row.value }}
                  </span>
                </div>
              </div>
            </div>
          </template>
        </DouPopover>

        <button
          v-else-if="canRunAction(item.action)"
          type="button"
          class="status-bar-item is-interactive"
          :class="[`is-${item.tone}`, { 'is-streaming': item.streaming }]"
          :title="item.tooltip"
          :data-status-bar-item="item.id"
          @click="runAction(item, item.action)"
        >
          <DouStatusDot
            v-if="item.dot"
            size="sm"
            :tone="item.tone"
            :ripple="item.streaming"
            class="status-bar-dot"
            aria-hidden="true"
          />
          <component
            :is="statusBarIconComponent(item.icon)"
            v-if="statusBarIconComponent(item.icon)"
            class="status-bar-icon"
            aria-hidden="true"
          />
          <span class="status-bar-text">{{ item.text }}</span>
        </button>

        <span
          v-else
          class="status-bar-item"
          :class="[`is-${item.tone}`, { 'is-streaming': item.streaming }]"
          :title="item.tooltip"
          :data-status-bar-item="item.id"
        >
          <DouStatusDot
            v-if="item.dot"
            size="sm"
            :tone="item.tone"
            :ripple="item.streaming"
            class="status-bar-dot"
            aria-hidden="true"
          />
          <component
            :is="statusBarIconComponent(item.icon)"
            v-if="statusBarIconComponent(item.icon)"
            class="status-bar-icon"
            aria-hidden="true"
          />
          <span class="status-bar-text">{{ item.text }}</span>
        </span>
      </template>
    </div>

    <div class="status-bar-controls">
      <DouPopover
        v-if="layout.overflow.length"
        v-model:open="overflowOpen"
        trigger="click"
        placement="top-end"
        :width="280"
      >
        <button
          type="button"
          class="status-bar-overflow-trigger"
          :class="{ 'is-open': overflowOpen }"
          :aria-label="t('statusBar.moreItems', { count: layout.overflow.length })"
          :title="t('statusBar.moreItems', { count: layout.overflow.length })"
          data-status-bar-overflow
        >
          +{{ layout.overflow.length }}
        </button>
        <template #content>
          <div class="status-bar-overflow-list">
            <div v-for="item in layout.overflow" :key="item.id" class="status-bar-overflow-entry">
              <div class="status-bar-overflow-head">
                <span
                  class="status-bar-overflow-item"
                  :class="`is-${item.tone}`"
                  :title="item.text"
                >
                  <DouStatusDot
                    v-if="item.dot"
                    size="sm"
                    :tone="item.tone"
                    :ripple="item.streaming"
                    class="status-bar-dot"
                    aria-hidden="true"
                  />
                  <component
                    :is="statusBarIconComponent(item.icon)"
                    v-if="statusBarIconComponent(item.icon)"
                    class="status-bar-icon"
                    aria-hidden="true"
                  />
                  <span class="status-bar-overflow-text">{{ item.text }}</span>
                </span>
                <DouButton
                  v-if="canRunAction(item.action)"
                  size="xs"
                  variant="ghost"
                  class="status-bar-detail-action"
                  @click="runAction(item, item.action)"
                >
                  <template #leading>
                    <component :is="actionIcon(item.action!)" />
                  </template>
                  {{ actionLabel(item.action!) }}
                </DouButton>
              </div>
              <div v-if="item.detail?.rows.length" class="status-bar-detail-rows">
                <div
                  v-for="(row, index) in item.detail.rows"
                  :key="index"
                  class="status-bar-detail-row"
                >
                  <span class="status-bar-detail-label">{{ row.label }}</span>
                  <span
                    class="status-bar-detail-value"
                    :class="row.tone ? `is-${row.tone}` : undefined"
                  >
                    {{ row.value }}
                  </span>
                </div>
              </div>
            </div>
          </div>
        </template>
      </DouPopover>

      <DouDropdown v-model:open="quickConfigOpen" placement="top-end" :hide-on-select="false">
        <button
          type="button"
          class="status-bar-config-trigger"
          :class="{ 'is-open': quickConfigOpen }"
          :aria-label="t('statusBar.quickConfig')"
          :title="t('statusBar.quickConfig')"
          data-status-bar-config
        >
          <SlidersIcon class="status-bar-icon" aria-hidden="true" />
        </button>
        <template #menu>
          <DouDropdownGroup :label="t('settings.tab.statusBar')">
            <DouDropdownItem
              v-for="entry in quickEntries"
              :key="entry.id"
              :checked="entry.enabled"
              :disabled="savingQuick"
              :data-status-bar-quick-entry="entry.id"
              @update:checked="(value) => toggleQuickEntry(entry.id, value)"
            >
              <template #prefix>
                <component :is="statusBarEntryIcon(entry.id)" />
              </template>
              {{ itemLabel(entry.id) }}
            </DouDropdownItem>
          </DouDropdownGroup>
          <DouDropdownItem divided :disabled="refreshing" @click="refreshAllNow">
            <template #prefix><RefreshIcon /></template>
            {{ t('statusBar.refresh') }}
          </DouDropdownItem>
          <DouDropdownItem @click="openFullSettings">
            <template #prefix><SettingsIcon /></template>
            {{ t('statusBar.openFullSettings') }}
          </DouDropdownItem>
        </template>
      </DouDropdown>
    </div>
  </div>
</template>

<style scoped>
.conversation-status-bar {
  position: relative;
  display: flex;
  align-items: center;
  gap: 8px;
  height: 16px;
  min-height: 16px;
  line-height: 16px;
  padding: 0 10px;
  font-size: 11px;
  font-variant-numeric: tabular-nums;
  color: var(--dou-color-text-tertiary);
  user-select: none;
  pointer-events: auto;
  min-width: 0;
}

.status-bar-measure {
  position: absolute;
  inset-block-start: 0;
  inset-inline-start: 0;
  display: flex;
  align-items: center;
  gap: 10px;
  height: 0;
  overflow: hidden;
  visibility: hidden;
  pointer-events: none;
  white-space: nowrap;
}

.status-bar-group {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
  height: 16px;
}

.status-bar-group.is-left {
  flex: 0 1 auto;
}

.status-bar-group.is-right {
  flex: 0 0 auto;
}

.status-bar-spacer {
  flex: 1 1 4px;
  min-width: 4px;
}

.status-bar-controls {
  display: flex;
  align-items: center;
  gap: 4px;
  flex: 0 0 auto;
  height: 16px;
}

.status-bar-item {
  position: relative;
  display: inline-flex;
  align-items: center;
  gap: 3px;
  height: 16px;
  line-height: 16px;
  padding: 0 3px;
  margin: 0;
  border: none;
  border-radius: var(--dou-radius-control);
  background: transparent;
  color: var(--dou-color-text-tertiary);
  font: inherit;
  white-space: nowrap;
  min-width: 0;
  max-width: 180px;
  transition:
    background-color 120ms ease,
    color 120ms ease;
}

.status-bar-item.is-interactive {
  cursor: pointer;
}

/* Expand touch/pointer hit target without changing the compact 16px visual height. */
.status-bar-item.is-interactive::after,
.status-bar-overflow-trigger::after,
.status-bar-config-trigger::after {
  content: '';
  position: absolute;
  inset: -6px -2px;
}

.status-bar-item.is-interactive:hover,
.status-bar-item.is-open {
  background-color: var(--dou-color-bg-muted);
}

.status-bar-item.is-neutral.is-interactive:hover,
.status-bar-item.is-neutral.is-open {
  color: var(--dou-color-text-secondary);
}

.status-bar-item.is-primary {
  color: var(--dou-color-primary-text);
}

.status-bar-item.is-success {
  color: var(--dou-color-success-text);
}

.status-bar-item.is-warning {
  color: var(--dou-color-warning-text);
}

.status-bar-item.is-danger {
  color: var(--dou-color-danger-text);
}

.status-bar-item:focus-visible,
.status-bar-overflow-trigger:focus-visible,
.status-bar-config-trigger:focus-visible {
  outline: 2px solid var(--dou-color-focus);
  outline-offset: 1px;
}

.status-bar-text {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.status-bar-icon {
  flex: none;
  width: 11px;
  height: 11px;
  font-size: 11px;
}

.status-bar-dot {
  --dou-status-dot-size: 5px;
  flex: none;
}

.status-bar-overflow-trigger {
  position: relative;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  height: 16px;
  padding: 0 5px;
  border: 1px solid var(--dou-color-border-subtle);
  border-radius: var(--dou-radius-control);
  background-color: var(--dou-color-bg-muted);
  color: var(--dou-color-text-secondary);
  font: inherit;
  cursor: pointer;
  transition:
    background-color 120ms ease,
    border-color 120ms ease,
    color 120ms ease;
}

.status-bar-overflow-trigger:hover,
.status-bar-overflow-trigger.is-open {
  border-color: var(--dou-color-border);
  color: var(--dou-color-text);
}

.status-bar-config-trigger {
  position: relative;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 16px;
  height: 16px;
  padding: 0;
  border: none;
  border-radius: var(--dou-radius-control);
  background: transparent;
  color: var(--dou-color-text-tertiary);
  opacity: 0.7;
  cursor: pointer;
  transition:
    opacity 120ms ease,
    background-color 120ms ease,
    color 120ms ease;
}

.status-bar-config-trigger:hover,
.status-bar-config-trigger:focus-visible,
.status-bar-config-trigger.is-open {
  opacity: 1;
  background-color: var(--dou-color-bg-muted);
  color: var(--dou-color-text-secondary);
}

.status-bar-detail {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.status-bar-detail-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  min-height: 24px;
}

.status-bar-detail-head.has-rows {
  padding-bottom: 8px;
  border-bottom: 1px solid var(--dou-color-border-subtle);
}

.status-bar-detail-title {
  min-width: 0;
  color: var(--dou-color-text);
}

.status-bar-detail-action {
  flex: none;
  margin-inline-end: -6px;
}

.status-bar-detail-rows {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.status-bar-detail-row {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 12px;
  font-size: var(--dou-font-size-sm);
}

.status-bar-detail-label {
  color: var(--dou-color-text-secondary);
  flex: 0 1 auto;
}

.status-bar-detail-value {
  color: var(--dou-color-text);
  font-variant-numeric: tabular-nums;
  text-align: end;
  word-break: break-word;
}

.status-bar-detail-value.is-primary {
  color: var(--dou-color-primary-text);
}

.status-bar-detail-value.is-success {
  color: var(--dou-color-success-text);
}

.status-bar-detail-value.is-warning {
  color: var(--dou-color-warning-text);
}

.status-bar-detail-value.is-danger {
  color: var(--dou-color-danger-text);
}

.status-bar-overflow-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.status-bar-overflow-entry {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.status-bar-overflow-entry + .status-bar-overflow-entry {
  padding-top: 10px;
  border-top: 1px solid var(--dou-color-border-subtle);
}

.status-bar-overflow-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  min-height: 22px;
}

.status-bar-overflow-item {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  min-width: 0;
  flex: 1 1 auto;
  color: var(--dou-color-text);
}

.status-bar-overflow-item.is-primary {
  color: var(--dou-color-primary-text);
}

.status-bar-overflow-item.is-success {
  color: var(--dou-color-success-text);
}

.status-bar-overflow-item.is-warning {
  color: var(--dou-color-warning-text);
}

.status-bar-overflow-item.is-danger {
  color: var(--dou-color-danger-text);
}

.status-bar-overflow-text {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--dou-font-size-sm);
  font-weight: 500;
}
</style>
