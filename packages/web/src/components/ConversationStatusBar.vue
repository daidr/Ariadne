<script setup lang="ts">
import {
  CopyIcon,
  ExternalLinkIcon,
  FileDiffIcon,
  RefreshIcon,
  SettingsIcon,
  SlidersIcon,
} from '@dou-ui/icons'
import { DouButton, DouPopover, DouSwitch, DouText, toast, useClipboard } from 'dou-ui'
import {
  computed,
  inject,
  nextTick,
  onBeforeUnmount,
  onMounted,
  ref,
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
  statusBarEntryTitle,
  statusBarIconComponent,
} from './status-bar-meta'

const props = defineProps<{
  conversationId: string
  threadId?: string | null
}>()

const openSettings = inject(openSettingsKey, () => {})
const openView = useOpenView()
const clipboard = useClipboard()

const barRef = useTemplateRef<HTMLElement>('bar')
const measureRef = useTemplateRef<HTMLElement>('measure')

const containerWidth = shallowRef(0)
const measuredWidths = ref<Map<string, number>>(new Map())
const openDetailId = shallowRef<string | null>(null)
const overflowOpen = shallowRef(false)
const quickConfigOpen = shallowRef(false)
const savingQuick = shallowRef(false)
const refreshing = shallowRef(false)

const role = computed<'thread' | 'coordinator'>(() => (props.threadId ? 'thread' : 'coordinator'))
const settingsEnabled = computed(() => state.statusBarSettings?.enabled ?? true)
const items = computed<StatusBarItemView[]>(
  () => state.statusBar[props.conversationId]?.items ?? [],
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

function measureLayout() {
  const bar = barRef.value
  if (bar) {
    containerWidth.value = bar.clientWidth
  }
  const measure = measureRef.value
  if (!measure) return
  const next = new Map<string, number>()
  const nodes = measure.querySelectorAll<HTMLElement>('[data-sb-measure-id]')
  for (const node of nodes) {
    const id = node.dataset.sbMeasureId
    if (!id) continue
    const width = Math.ceil(node.getBoundingClientRect().width)
    if (width > 0) next.set(id, width)
  }
  measuredWidths.value = next
}

let resizeObserver: ResizeObserver | undefined

function attachObserver() {
  resizeObserver?.disconnect()
  resizeObserver = undefined
  const bar = barRef.value
  if (!bar) return
  measureLayout()
  if (typeof ResizeObserver !== 'undefined') {
    resizeObserver = new ResizeObserver(() => measureLayout())
    resizeObserver.observe(bar)
  }
}

onMounted(() => {
  void nextTick(attachObserver)
})

watch(
  () => [
    visible.value,
    items.value
      .map((item) => `${item.id}:${item.text}:${item.icon ?? ''}:${item.dot ? 1 : 0}`)
      .join('|'),
  ],
  () => {
    void nextTick(attachObserver)
  },
)

watch(quickConfigOpen, (open) => {
  if (open) {
    void refreshStatusBarSettings()
  }
})

onBeforeUnmount(() => {
  resizeObserver?.disconnect()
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
  const loadedKinds = new Set(current.providers.map((provider) => provider.kind))
  const nextEntries = current.entries
    .filter((entry) => {
      if (isBuiltinStatusBarId(entry.id)) return true
      const kind = pluginKindFromEntryId(entry.id)
      return kind !== null && loadedKinds.has(kind)
    })
    .map((entry) => (entry.id === entryId ? { ...entry, enabled } : { ...entry }))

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
        <span v-if="item.dot" class="status-bar-dot" />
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
            :class="[`is-${item.tone}`, { 'is-streaming': item.streaming }]"
            :title="item.tooltip"
            :data-status-bar-item="item.id"
          >
            <span
              v-if="item.dot"
              class="status-bar-dot"
              :class="[`is-${item.tone}`, { 'is-streaming': item.streaming }]"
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
              <div v-if="item.detail.title" class="status-bar-detail-title">
                {{ item.detail.title }}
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
              <div v-if="canRunAction(item.action)" class="status-bar-detail-footer">
                <DouButton
                  size="sm"
                  variant="outline"
                  :loading="item.action!.kind === 'refresh' && refreshing"
                  @click="runAction(item, item.action)"
                >
                  <template #leading>
                    <component :is="actionIcon(item.action!)" />
                  </template>
                  {{ actionLabel(item.action!) }}
                </DouButton>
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
          <span
            v-if="item.dot"
            class="status-bar-dot"
            :class="[`is-${item.tone}`, { 'is-streaming': item.streaming }]"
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
          <span
            v-if="item.dot"
            class="status-bar-dot"
            :class="[`is-${item.tone}`, { 'is-streaming': item.streaming }]"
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

    <div class="status-bar-spacer" />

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
            :class="[`is-${item.tone}`, { 'is-streaming': item.streaming }]"
            :title="item.tooltip"
            :data-status-bar-item="item.id"
          >
            <span
              v-if="item.dot"
              class="status-bar-dot"
              :class="[`is-${item.tone}`, { 'is-streaming': item.streaming }]"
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
              <div v-if="item.detail.title" class="status-bar-detail-title">
                {{ item.detail.title }}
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
              <div v-if="canRunAction(item.action)" class="status-bar-detail-footer">
                <DouButton
                  size="sm"
                  variant="outline"
                  :loading="item.action!.kind === 'refresh' && refreshing"
                  @click="runAction(item, item.action)"
                >
                  <template #leading>
                    <component :is="actionIcon(item.action!)" />
                  </template>
                  {{ actionLabel(item.action!) }}
                </DouButton>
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
          <span
            v-if="item.dot"
            class="status-bar-dot"
            :class="[`is-${item.tone}`, { 'is-streaming': item.streaming }]"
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
          <span
            v-if="item.dot"
            class="status-bar-dot"
            :class="[`is-${item.tone}`, { 'is-streaming': item.streaming }]"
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
                <span class="status-bar-item" :class="`is-${item.tone}`">
                  <span
                    v-if="item.dot"
                    class="status-bar-dot"
                    :class="[`is-${item.tone}`, { 'is-streaming': item.streaming }]"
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
                  size="sm"
                  variant="ghost"
                  @click="runAction(item, item.action)"
                >
                  {{ actionLabel(item.action!) }}
                </DouButton>
              </div>
              <div v-if="item.detail?.rows.length" class="status-bar-detail-rows is-nested">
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

      <DouPopover v-model:open="quickConfigOpen" trigger="click" placement="top-end" :width="248">
        <button
          type="button"
          class="status-bar-config-trigger"
          :aria-label="t('statusBar.quickConfig')"
          :title="t('statusBar.quickConfig')"
          data-status-bar-config
        >
          <SlidersIcon class="status-bar-icon" aria-hidden="true" />
        </button>
        <template #content>
          <div class="status-bar-quick">
            <div class="status-bar-quick-head">
              <DouText size="sm" weight="medium">{{ t('settings.tab.statusBar') }}</DouText>
              <DouButton
                size="sm"
                variant="ghost"
                :loading="refreshing"
                :aria-label="t('statusBar.refresh')"
                :title="t('statusBar.refresh')"
                @click="refreshAllNow"
              >
                <RefreshIcon />
              </DouButton>
            </div>
            <div class="status-bar-quick-list">
              <label v-for="entry in quickEntries" :key="entry.id" class="status-bar-quick-row">
                <span class="status-bar-quick-label">{{ itemLabel(entry.id) }}</span>
                <DouSwitch
                  :model-value="entry.enabled"
                  size="sm"
                  :disabled="savingQuick"
                  :aria-label="itemLabel(entry.id)"
                  @update:model-value="(value) => toggleQuickEntry(entry.id, Boolean(value))"
                />
              </label>
            </div>
            <div class="status-bar-quick-footer">
              <DouButton size="sm" variant="ghost" @click="openFullSettings">
                <template #leading><SettingsIcon /></template>
                {{ t('statusBar.openFullSettings') }}
              </DouButton>
            </div>
          </div>
        </template>
      </DouPopover>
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
  padding: 0 6px;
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
  max-width: 100%;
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

.status-bar-item.is-interactive:hover {
  background-color: var(--dou-color-bg-muted);
}

.status-bar-item.is-neutral.is-interactive:hover {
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
  flex: none;
  width: 5px;
  height: 5px;
  border-radius: var(--dou-radius-full);
  background-color: var(--dou-color-text-tertiary);
}

.status-bar-dot.is-primary {
  background-color: var(--dou-color-primary);
}

.status-bar-dot.is-success {
  background-color: var(--dou-color-success);
}

.status-bar-dot.is-warning {
  background-color: var(--dou-color-warning);
}

.status-bar-dot.is-danger {
  background-color: var(--dou-color-danger);
}

.status-bar-dot.is-streaming {
  animation: status-bar-pulse 1.5s ease-in-out infinite;
}

@keyframes status-bar-pulse {
  0%,
  100% {
    opacity: 1;
  }
  50% {
    opacity: 0.35;
  }
}

@media (prefers-reduced-motion: reduce) {
  .status-bar-dot.is-streaming {
    animation: none;
  }
}

.status-bar-overflow-trigger {
  position: relative;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  height: 16px;
  padding: 0 5px;
  border: none;
  border-radius: var(--dou-radius-control);
  background-color: var(--dou-color-bg-muted);
  color: var(--dou-color-text-secondary);
  font: inherit;
  cursor: pointer;
  transition:
    background-color 120ms ease,
    color 120ms ease;
}

.status-bar-overflow-trigger:hover {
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
  opacity: 0.65;
  cursor: pointer;
  transition:
    opacity 120ms ease,
    background-color 120ms ease,
    color 120ms ease;
}

.status-bar-config-trigger:hover,
.status-bar-config-trigger:focus-visible {
  opacity: 1;
  background-color: var(--dou-color-bg-muted);
  color: var(--dou-color-text-secondary);
}

.status-bar-detail {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.status-bar-detail-title {
  font-size: var(--dou-font-size-sm);
  font-weight: 600;
  color: var(--dou-color-text);
}

.status-bar-detail-rows {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.status-bar-detail-rows.is-nested {
  padding-inline-start: 8px;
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

.status-bar-detail-footer {
  display: flex;
  justify-content: flex-end;
  padding-top: 6px;
  border-top: 1px solid var(--dou-color-border-subtle);
}

.status-bar-overflow-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.status-bar-overflow-entry {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.status-bar-overflow-entry + .status-bar-overflow-entry {
  padding-top: 8px;
  border-top: 1px solid var(--dou-color-border-subtle);
}

.status-bar-overflow-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.status-bar-overflow-text {
  font-size: var(--dou-font-size-sm);
  font-weight: 500;
}

.status-bar-quick {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.status-bar-quick-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.status-bar-quick-list {
  display: flex;
  flex-direction: column;
  gap: 6px;
  max-height: 260px;
  overflow-y: auto;
}

.status-bar-quick-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  font-size: var(--dou-font-size-sm);
  color: var(--dou-color-text);
  cursor: pointer;
}

.status-bar-quick-label {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.status-bar-quick-footer {
  display: flex;
  justify-content: flex-end;
  padding-top: 6px;
  border-top: 1px solid var(--dou-color-border-subtle);
}
</style>
