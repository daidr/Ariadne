<script setup lang="ts">
import { CheckIcon, PlugIcon, RotateCcwIcon, SlidersIcon, TrashIcon } from '@dou-ui/icons'
import {
  DouAlert,
  DouButton,
  DouCard,
  DouForm,
  DouSegmentedControl,
  DouSelect,
  DouSortable,
  DouSortableHandle,
  DouSwitch,
  DouTag,
  DouText,
  toast,
} from 'dou-ui'
import {
  computed,
  nextTick,
  onBeforeUnmount,
  onMounted,
  ref,
  shallowRef,
  useTemplateRef,
  watch,
} from 'vue'
import {
  api,
  ApiError,
  type StatusBarAlign,
  type StatusBarEntryConfig,
  type StatusBarItemView,
  type StatusBarProviderInput,
  type StatusBarProviderView,
  type StatusBarScope,
  type StatusBarSettings,
  type StatusBarSettingsInput,
} from '../api'
import { lt, t, tm } from '../i18n'
import { pluginRevision } from '../plugin-config'
import { applyStatusBarSettings, report } from '../store'
import SettingsFields from './SettingsFields.vue'
import {
  builtinStatusBarMeta,
  computeVisibleStatusBarItems,
  defaultBuiltinEntries,
  isBuiltinStatusBarId,
  pluginKindFromEntryId,
  statusBarEntryIcon,
  statusBarEntryTitle,
  statusBarIconComponent,
} from './status-bar-meta'

const emit = defineEmits<{ openPlugins: [] }>()

const loaded = ref<StatusBarSettings | null>(null)
const enabled = ref(true)
const entries = ref<StatusBarEntryConfig[]>([])
const providers = ref<StatusBarProviderView[]>([])
const providerDrafts = ref<Record<string, Record<string, unknown>>>({})
const testingKind = ref<string | null>(null)
const loadError = ref<string | null>(null)

const scopeOptions = computed(() => [
  { value: 'all' as StatusBarScope, label: t('statusBar.scope.all') },
  { value: 'thread' as StatusBarScope, label: t('statusBar.scope.thread') },
  { value: 'coordinator' as StatusBarScope, label: t('statusBar.scope.coordinator') },
])

const alignOptions = computed(() => [
  { value: 'left' as StatusBarAlign, label: t('statusBar.align.left') },
  { value: 'right' as StatusBarAlign, label: t('statusBar.align.right') },
])

const providerByKind = computed(() => {
  const map = new Map<string, StatusBarProviderView>()
  for (const item of providers.value) map.set(item.kind, item)
  return map
})

function draftForProvider(provider: StatusBarProviderView): Record<string, unknown> {
  const values: Record<string, unknown> = {}
  for (const [key, field] of Object.entries(provider.settings.properties ?? {})) {
    if (field.type === 'string' && field.secret) {
      values[key] = ''
      continue
    }
    if (key in provider.values) {
      values[key] = provider.values[key]
    }
  }
  return values
}

function payloadForProvider(provider: StatusBarProviderView): StatusBarProviderInput {
  const draft = providerDrafts.value[provider.kind] ?? {}
  const values: Record<string, unknown> = {}
  for (const [key, field] of Object.entries(provider.settings.properties ?? {})) {
    const value = draft[key]
    if (field.type === 'string' && field.secret) {
      if (value === null) {
        values[key] = null
      } else if (typeof value === 'string' && value.trim() !== '') {
        values[key] = value.trim()
      }
      continue
    }
    if (value !== undefined) {
      values[key] = value
    }
  }
  return { values }
}

function applyLoaded(data: StatusBarSettings, preserveDrafts: boolean) {
  const prevLoaded = loaded.value
  const wasDirty = dirty.value
  loaded.value = data
  providers.value = data.providers
  if (!preserveDrafts || !wasDirty) {
    enabled.value = data.enabled
    entries.value = data.entries.map((item) => ({ ...item }))
    const drafts: Record<string, Record<string, unknown>> = {}
    for (const provider of data.providers) {
      drafts[provider.kind] = draftForProvider(provider)
    }
    providerDrafts.value = drafts
    return
  }
  const nextIds = new Set(data.entries.map((item) => item.id))
  entries.value = entries.value.filter((item) => nextIds.has(item.id))
  const existingIds = new Set(entries.value.map((item) => item.id))
  const prevLoadedIds = new Set(prevLoaded?.entries.map((item) => item.id) ?? [])
  for (const entry of data.entries) {
    if (!existingIds.has(entry.id) && !prevLoadedIds.has(entry.id)) {
      entries.value.push({ ...entry })
      existingIds.add(entry.id)
    }
  }
  const nextDrafts: Record<string, Record<string, unknown>> = {}
  for (const provider of data.providers) {
    nextDrafts[provider.kind] = providerDrafts.value[provider.kind] ?? draftForProvider(provider)
  }
  providerDrafts.value = nextDrafts
}

function buildInput(): StatusBarSettingsInput {
  const providerInputs: Record<string, StatusBarProviderInput> = {}
  for (const provider of providers.value) {
    providerInputs[provider.kind] = payloadForProvider(provider)
  }
  return {
    enabled: enabled.value,
    entries: entries.value.map((entry) => ({ ...entry })),
    providers: providerInputs,
  }
}

function snapshotOf(data: StatusBarSettings): string {
  const providerInputs: Record<string, StatusBarProviderInput> = {}
  for (const provider of data.providers) {
    const values: Record<string, unknown> = {}
    for (const [key, field] of Object.entries(provider.settings.properties ?? {})) {
      if (field.type === 'string' && field.secret) continue
      if (key in provider.values) values[key] = provider.values[key]
    }
    providerInputs[provider.kind] = { values }
  }
  return JSON.stringify({
    enabled: data.enabled,
    entries: data.entries.map((entry) => ({ ...entry })),
    providers: providerInputs,
  })
}

const dirty = computed(() => {
  if (!loaded.value) return false
  return JSON.stringify(buildInput()) !== snapshotOf(loaded.value)
})

let loadVersion = 0
async function reload(preserveDrafts = false) {
  const request = ++loadVersion
  loadError.value = null
  try {
    const data = await api.getStatusBarSettings()
    if (request !== loadVersion) return
    applyLoaded(data, preserveDrafts)
    applyStatusBarSettings(data)
  } catch (cause) {
    if (request !== loadVersion) return
    loadError.value = cause instanceof ApiError ? tm(cause.localized) : String(cause)
  }
}

onMounted(() => void reload(false))
watch(pluginRevision, () => {
  if (loaded.value) void reload(true)
})

function removeEntry(index: number) {
  entries.value.splice(index, 1)
}

function setEntryAlign(entry: StatusBarEntryConfig, value: string | number | boolean | undefined) {
  if (value === 'left' || value === 'right') {
    entry.align = value
  }
}

function resetDefaults() {
  enabled.value = true
  const defaults = defaultBuiltinEntries()
  const pluginEntries: StatusBarEntryConfig[] = []
  for (const provider of providers.value) {
    const id = `plugin:${provider.kind}`
    const existing = entries.value.find((entry) => entry.id === id)
    pluginEntries.push({
      id,
      enabled: existing?.enabled ?? true,
      scope: provider.scope,
      align: 'right',
    })
  }
  entries.value = [...defaults, ...pluginEntries]
}

function isMissingPluginEntry(entry: StatusBarEntryConfig): boolean {
  const kind = pluginKindFromEntryId(entry.id)
  if (!kind) return false
  return !providerByKind.value.has(kind)
}

function providerOfEntry(entry: StatusBarEntryConfig): StatusBarProviderView | undefined {
  const kind = pluginKindFromEntryId(entry.id)
  if (!kind) return undefined
  return providerByKind.value.get(kind)
}

function clearProviderSecret(kind: string, key: string) {
  const draft = (providerDrafts.value[kind] ??= {})
  draft[key] = null
}

function secretsSetForProvider(provider: StatusBarProviderView): string[] {
  const draft = providerDrafts.value[provider.kind] ?? {}
  return provider.secretsSet.filter((key) => draft[key] !== null)
}

function hasSettingsFields(provider: StatusBarProviderView): boolean {
  return Object.keys(provider.settings.properties ?? {}).length > 0
}

async function checkProvider(provider: StatusBarProviderView) {
  testingKind.value = provider.kind
  try {
    const result = await api.checkStatusBarProvider(provider.kind, payloadForProvider(provider))
    const detail = result.message ? lt(result.message) : undefined
    if (result.ok) {
      toast.success(detail || t('statusBar.checkOk'))
    } else {
      toast.danger(detail || t('statusBar.checkFailed'))
    }
  } catch (cause) {
    report(cause)
  } finally {
    testingKind.value = null
  }
}

const previewBarRef = useTemplateRef<HTMLElement>('previewBar')
const previewMeasureRef = useTemplateRef<HTMLElement>('previewMeasure')
const previewContainerWidth = shallowRef(0)
const previewWidths = ref<Map<string, number>>(new Map())
let previewResizeObserver: ResizeObserver | undefined

const previewItems = computed<StatusBarItemView[]>(() => {
  const list: StatusBarItemView[] = []
  for (const entry of entries.value) {
    if (!entry.enabled || isMissingPluginEntry(entry)) continue
    const builtin = builtinStatusBarMeta(entry.id)
    if (builtin) {
      list.push({
        id: entry.id,
        providerId: entry.id,
        icon: builtin.icon,
        text: builtin.previewText,
        tone: builtin.previewTone,
        dot: false,
        align: entry.align,
        streaming: false,
      })
      continue
    }
    const provider = providerOfEntry(entry)
    if (provider) {
      list.push({
        id: entry.id,
        providerId: entry.id,
        icon: 'plug',
        text: lt(provider.title) ?? provider.kind,
        tone: provider.lastError ? 'danger' : provider.ready ? 'primary' : 'neutral',
        dot: false,
        align: entry.align,
        streaming: false,
      })
    }
  }
  return list
})

const previewLayout = computed(() =>
  computeVisibleStatusBarItems(
    previewItems.value,
    previewWidths.value,
    previewContainerWidth.value,
  ),
)

function measurePreviewLayout() {
  const bar = previewBarRef.value
  if (bar) {
    previewContainerWidth.value = bar.clientWidth
  }
  const measure = previewMeasureRef.value
  if (!measure) return
  const next = new Map<string, number>()
  for (const node of measure.querySelectorAll<HTMLElement>('[data-sb-preview-measure-id]')) {
    const id = node.dataset.sbPreviewMeasureId
    if (!id) continue
    const width = Math.ceil(node.getBoundingClientRect().width)
    if (width > 0) next.set(id, width)
  }
  previewWidths.value = next
}

function attachPreviewObserver() {
  previewResizeObserver?.disconnect()
  previewResizeObserver = undefined
  const bar = previewBarRef.value
  if (!bar) return
  measurePreviewLayout()
  if (typeof ResizeObserver !== 'undefined') {
    previewResizeObserver = new ResizeObserver(() => measurePreviewLayout())
    previewResizeObserver.observe(bar)
  }
}

watch(
  () => [
    previewBarRef.value,
    enabled.value,
    previewItems.value.map((item) => `${item.id}:${item.text}:${item.align}`).join('|'),
  ],
  () => {
    void nextTick(attachPreviewObserver)
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  previewResizeObserver?.disconnect()
})

async function save(): Promise<boolean> {
  if (!loaded.value) return true
  if (!dirty.value) return true
  try {
    const submitted = buildInput()
    const saved = await api.saveStatusBarSettings(submitted)
    loadVersion++
    applyStatusBarSettings(saved)
    // The user can revert to the original value during the request, making dirty false.
    // Compare with the submitted values before replacing the saved baseline.
    const latest = buildInput()
    if (JSON.stringify(latest) === JSON.stringify(submitted)) {
      applyLoaded(saved, false)
      return true
    }
    const drafts = providerDrafts.value
    applyLoaded(saved, false)
    if (latest.enabled !== submitted.enabled) enabled.value = latest.enabled
    if (JSON.stringify(latest.entries) !== JSON.stringify(submitted.entries))
      entries.value = latest.entries
    for (const [kind, draft] of Object.entries(drafts)) {
      const target = providerDrafts.value[kind]
      if (!target) continue
      for (const [key, value] of Object.entries(draft)) {
        if (latest.providers[kind]?.values[key] !== submitted.providers[kind]?.values[key])
          target[key] = value
      }
    }
    return !dirty.value
  } catch (cause) {
    toast.danger(cause instanceof ApiError ? tm(cause.localized) : String(cause))
    return false
  }
}

defineExpose({ save, dirty, reload })
</script>

<template>
  <div class="sb-settings">
    <template v-if="loaded">
      <div class="sb-master">
        <DouText weight="medium">{{ t('statusBar.enabled') }}</DouText>
        <div class="sb-master-actions">
          <DouButton size="sm" variant="ghost" @click="resetDefaults">
            <template #leading><RotateCcwIcon /></template>
            {{ t('statusBar.resetDefault') }}
          </DouButton>
          <DouSwitch v-model="enabled" :aria-label="t('statusBar.enabled')" />
        </div>
      </div>

      <div v-if="enabled && previewItems.length" class="sb-preview-shell" aria-hidden="true">
        <div ref="previewBar" class="sb-preview-bar">
          <div ref="previewMeasure" class="sb-preview-measure">
            <span
              v-for="chip in previewItems"
              :key="`pm:${chip.id}`"
              class="sb-preview-chip"
              :data-sb-preview-measure-id="chip.id"
            >
              <component
                :is="statusBarIconComponent(chip.icon)"
                v-if="statusBarIconComponent(chip.icon)"
                class="sb-preview-icon"
              />
              <span>{{ chip.text }}</span>
            </span>
          </div>
          <div class="sb-preview-group">
            <span
              v-for="chip in previewLayout.left"
              :key="chip.id"
              class="sb-preview-chip"
              :class="`is-${chip.tone}`"
            >
              <component
                :is="statusBarIconComponent(chip.icon)"
                v-if="statusBarIconComponent(chip.icon)"
                class="sb-preview-icon"
              />
              <span>{{ chip.text }}</span>
            </span>
          </div>
          <div class="sb-preview-spacer" />
          <div v-if="previewLayout.right.length" class="sb-preview-group">
            <span
              v-for="chip in previewLayout.right"
              :key="chip.id"
              class="sb-preview-chip"
              :class="`is-${chip.tone}`"
            >
              <component
                :is="statusBarIconComponent(chip.icon)"
                v-if="statusBarIconComponent(chip.icon)"
                class="sb-preview-icon"
              />
              <span>{{ chip.text }}</span>
            </span>
          </div>
          <div class="sb-preview-controls">
            <span v-if="previewLayout.overflow.length" class="sb-preview-overflow">
              +{{ previewLayout.overflow.length }}
            </span>
            <SlidersIcon class="sb-preview-icon sb-preview-tail" />
          </div>
        </div>
      </div>

      <section class="sb-section">
        <div class="sb-section-head">
          <DouText weight="medium">{{ t('statusBar.items') }}</DouText>
        </div>

        <DouSortable
          v-model="entries"
          item-key="id"
          handle
          :disabled="!enabled"
          :item-label="(item) => statusBarEntryTitle(item.id, providers)"
          class="sb-entry-list"
          :class="{ 'is-dimmed': !enabled }"
        >
          <template #default="{ item: entry, index }">
            <div
              class="sb-entry-row"
              :class="{ 'is-off': !entry.enabled || isMissingPluginEntry(entry) }"
              :data-status-bar-entry="entry.id"
            >
              <div class="sb-entry-lead">
                <DouSortableHandle
                  :label="statusBarEntryTitle(entry.id, providers)"
                  class="sb-entry-handle"
                  :class="{ 'is-disabled': !enabled }"
                />
                <component
                  :is="statusBarEntryIcon(entry.id)"
                  class="sb-entry-icon"
                  aria-hidden="true"
                />
                <DouText size="sm" class="sb-entry-name">
                  {{ statusBarEntryTitle(entry.id, providers) }}
                </DouText>
                <DouTag
                  v-if="!isBuiltinStatusBarId(entry.id) && !isMissingPluginEntry(entry)"
                  size="sm"
                  variant="outline"
                >
                  {{ t('statusBar.tag.plugin') }}
                </DouTag>
                <DouTag v-if="isMissingPluginEntry(entry)" size="sm" tone="warning">
                  {{ t('statusBar.tag.missing') }}
                </DouTag>
              </div>

              <div v-if="entry.enabled && !isMissingPluginEntry(entry)" class="sb-entry-options">
                <DouSelect
                  v-model="entry.scope"
                  size="sm"
                  class="sb-select-scope"
                  :options="scopeOptions"
                  :disabled="!enabled"
                />
                <DouSegmentedControl
                  :model-value="entry.align"
                  size="sm"
                  class="sb-align-control"
                  :options="alignOptions"
                  :disabled="!enabled"
                  @update:model-value="(value) => setEntryAlign(entry, value)"
                />
              </div>

              <div class="sb-entry-toggle">
                <DouButton
                  v-if="isMissingPluginEntry(entry)"
                  size="sm"
                  variant="ghost"
                  tone="danger"
                  :aria-label="t('statusBar.removeMissing')"
                  :title="t('statusBar.removeMissing')"
                  @click="removeEntry(index)"
                >
                  <TrashIcon />
                </DouButton>
                <DouSwitch
                  v-else
                  v-model="entry.enabled"
                  size="sm"
                  :disabled="!enabled"
                  :aria-label="statusBarEntryTitle(entry.id, providers)"
                />
              </div>
            </div>
          </template>
        </DouSortable>
      </section>

      <section v-if="providers.length" class="sb-section">
        <div class="sb-section-head">
          <DouText weight="medium">{{ t('statusBar.providers') }}</DouText>
          <DouButton size="sm" variant="ghost" @click="emit('openPlugins')">
            <template #leading><PlugIcon /></template>
            {{ t('statusBar.openPlugins') }}
          </DouButton>
        </div>

        <DouCard v-for="provider in providers" :key="provider.kind" padding="sm">
          <div class="sb-provider-head">
            <div class="sb-provider-heading">
              <div class="sb-provider-title">
                <PlugIcon class="sb-entry-icon" aria-hidden="true" />
                <DouText weight="medium">{{ lt(provider.title) ?? provider.kind }}</DouText>
                <DouTag
                  size="sm"
                  :tone="provider.lastError ? 'danger' : provider.ready ? 'success' : 'warning'"
                >
                  {{
                    provider.lastError
                      ? t('statusBar.tag.error')
                      : provider.ready
                        ? t('statusBar.tag.ready')
                        : t('statusBar.tag.needsSetup')
                  }}
                </DouTag>
              </div>
              <DouText
                v-if="provider.description && lt(provider.description)"
                size="sm"
                variant="secondary"
              >
                {{ lt(provider.description) }}
              </DouText>
            </div>

            <div v-if="provider.supportsCheck" class="sb-provider-actions">
              <DouButton
                size="sm"
                variant="ghost"
                :loading="testingKind === provider.kind"
                :disabled="testingKind !== null"
                @click="checkProvider(provider)"
              >
                <template #leading><CheckIcon /></template>
                {{ t('statusBar.check') }}
              </DouButton>
            </div>
          </div>

          <DouAlert v-if="provider.lastError" tone="danger" class="sb-provider-alert">
            {{ provider.lastError }}
          </DouAlert>

          <DouForm
            v-if="hasSettingsFields(provider) && providerDrafts[provider.kind]"
            layout="vertical"
            size="sm"
            class="sb-provider-form"
          >
            <SettingsFields
              :schema="provider.settings"
              :values="providerDrafts[provider.kind]!"
              :secrets-set="secretsSetForProvider(provider)"
              @clear-secret="(key) => clearProviderSecret(provider.kind, key)"
            />
          </DouForm>
        </DouCard>
      </section>

      <div v-else class="sb-plugins-link">
        <DouButton size="sm" variant="ghost" @click="emit('openPlugins')">
          <template #leading><PlugIcon /></template>
          {{ t('statusBar.openPlugins') }}
        </DouButton>
      </div>
    </template>

    <DouAlert v-if="loadError" tone="danger">{{ loadError }}</DouAlert>
    <div v-if="!loaded && loadError" class="sb-plugins-link">
      <DouButton size="sm" @click="reload(false)">
        {{ t('view.retry') }}
      </DouButton>
    </div>
  </div>
</template>

<style scoped>
.sb-settings {
  container-type: inline-size;
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.sb-master {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.sb-master-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

.sb-section {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.sb-section-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.sb-preview-shell {
  padding: 8px 12px;
  border: 1px solid var(--dou-color-border-subtle);
  border-radius: var(--dou-radius-container);
  background-color: var(--dou-color-bg-canvas);
}

.sb-preview-bar {
  position: relative;
  display: flex;
  align-items: center;
  gap: 8px;
  height: 16px;
  line-height: 16px;
  font-size: 11px;
  font-variant-numeric: tabular-nums;
  color: var(--dou-color-text-tertiary);
  overflow: hidden;
}

.sb-preview-measure {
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

.sb-preview-group {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
  overflow: hidden;
}

.sb-preview-spacer {
  flex: 1 1 4px;
  min-width: 4px;
}

.sb-preview-controls {
  display: flex;
  align-items: center;
  gap: 4px;
  flex: 0 0 auto;
  height: 16px;
}

.sb-preview-overflow {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  height: 16px;
  padding: 0 5px;
  border: 1px solid var(--dou-color-border-subtle);
  border-radius: var(--dou-radius-control);
  background-color: var(--dou-color-bg-muted);
  color: var(--dou-color-text-secondary);
  white-space: nowrap;
}

.sb-preview-chip {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  flex: none;
  white-space: nowrap;
}

.sb-preview-chip.is-primary {
  color: var(--dou-color-primary-text);
}

.sb-preview-chip.is-success {
  color: var(--dou-color-success-text);
}

.sb-preview-chip.is-warning {
  color: var(--dou-color-warning-text);
}

.sb-preview-chip.is-danger {
  color: var(--dou-color-danger-text);
}

.sb-preview-icon {
  flex: none;
  width: 11px;
  height: 11px;
  font-size: 11px;
}

.sb-preview-tail {
  opacity: 0.6;
}

.sb-entry-list {
  gap: 0;
  border: 1px solid var(--dou-color-border-subtle);
  border-radius: var(--dou-radius-container);
  background-color: var(--dou-color-bg-surface);
  overflow: hidden;
}

.sb-entry-list.is-dimmed {
  opacity: 0.6;
}

.sb-entry-list :deep(.dou-sortable__item) {
  border-radius: 0;
}

.sb-entry-list :deep(.dou-sortable__item + .dou-sortable__item) {
  border-top: 1px solid var(--dou-color-border-subtle);
}

.sb-entry-row {
  display: flex;
  align-items: center;
  gap: 8px 10px;
  min-height: 40px;
  padding: 6px 12px 6px 8px;
  background-color: var(--dou-color-bg-surface);
}

.sb-entry-row.is-off .sb-entry-icon,
.sb-entry-row.is-off .sb-entry-name {
  color: var(--dou-color-text-tertiary);
}

.sb-entry-lead {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  flex: 1 1 auto;
}

.sb-entry-handle.is-disabled {
  opacity: 0.4;
  pointer-events: none;
}

.sb-entry-icon {
  flex: none;
  width: 14px;
  height: 14px;
  font-size: 14px;
  color: var(--dou-color-text-secondary);
}

.sb-entry-name {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.sb-entry-options {
  display: flex;
  align-items: center;
  gap: 8px;
  flex: 0 0 auto;
}

.sb-entry-toggle {
  display: flex;
  align-items: center;
  flex: 0 0 auto;
}

.sb-select-scope {
  width: 102px;
}

.sb-align-control {
  flex: none;
}

@container (max-width: 480px) {
  .sb-entry-row {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto;
    align-items: center;
    gap: 8px 10px;
    padding: 8px 12px 8px 8px;
  }

  .sb-entry-lead {
    grid-column: 1;
    grid-row: 1;
  }

  .sb-entry-toggle {
    grid-column: 2;
    grid-row: 1;
    justify-self: end;
  }

  .sb-entry-options {
    grid-column: 1 / -1;
    grid-row: 2;
    flex-wrap: wrap;
    padding-inline-start: 28px;
  }
}

.sb-provider-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px 12px;
}

.sb-provider-heading {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.sb-provider-title {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}

.sb-provider-actions {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  flex: none;
}

.sb-provider-alert {
  margin-top: 10px;
}

.sb-provider-form {
  --dou-form-gap: 12px;
  margin-top: 12px;
  padding-top: 12px;
  border-top: 1px solid var(--dou-color-border-subtle);
}

.sb-plugins-link {
  display: flex;
  justify-content: flex-start;
}
</style>
