<script setup lang="ts">
import {
  ArrowDownIcon,
  ArrowUpIcon,
  CheckIcon,
  PlugIcon,
  RotateCcwIcon,
  SlidersIcon,
  TrashIcon,
} from '@dou-ui/icons'
import { DouAlert, DouButton, DouCard, DouSelect, DouSwitch, DouTag, DouText, toast } from 'dou-ui'
import { computed, onMounted, ref, watch } from 'vue'
import {
  api,
  ApiError,
  type StatusBarAlign,
  type StatusBarEntryConfig,
  type StatusBarProviderInput,
  type StatusBarProviderView,
  type StatusBarScope,
  type StatusBarSettings,
  type StatusBarSettingsInput,
  type StatusBarTone,
} from '../api'
import { lt, t, tm } from '../i18n'
import { pluginRevision } from '../plugin-config'
import { applyStatusBarSettings, report } from '../store'
import SettingsFields from './SettingsFields.vue'
import {
  builtinStatusBarMeta,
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
const error = ref<string | null>(null)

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
  loaded.value = data
  providers.value = data.providers
  if (!preserveDrafts) {
    enabled.value = data.enabled
    entries.value = data.entries.map((item) => ({ ...item }))
    const drafts: Record<string, Record<string, unknown>> = {}
    for (const provider of data.providers) {
      drafts[provider.kind] = draftForProvider(provider)
    }
    providerDrafts.value = drafts
    return
  }
  const existingIds = new Set(entries.value.map((item) => item.id))
  for (const entry of data.entries) {
    if (!existingIds.has(entry.id)) {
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
  const loadedKinds = new Set(providers.value.map((provider) => provider.kind))
  const validEntries: StatusBarEntryConfig[] = []
  for (const entry of entries.value) {
    if (isBuiltinStatusBarId(entry.id)) {
      validEntries.push({ ...entry })
      continue
    }
    const kind = pluginKindFromEntryId(entry.id)
    if (kind && loadedKinds.has(kind)) {
      validEntries.push({ ...entry })
    }
  }
  const providerInputs: Record<string, StatusBarProviderInput> = {}
  for (const provider of providers.value) {
    providerInputs[provider.kind] = payloadForProvider(provider)
  }
  return {
    enabled: enabled.value,
    entries: validEntries,
    providers: providerInputs,
  }
}

function snapshotOf(data: StatusBarSettings): string {
  const loadedKinds = new Set(data.providers.map((provider) => provider.kind))
  const validEntries = data.entries.filter((entry) => {
    if (isBuiltinStatusBarId(entry.id)) return true
    const kind = pluginKindFromEntryId(entry.id)
    return kind !== null && loadedKinds.has(kind)
  })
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
    entries: validEntries,
    providers: providerInputs,
  })
}

const dirty = computed(() => {
  if (!loaded.value) return false
  return JSON.stringify(buildInput()) !== snapshotOf(loaded.value)
})

async function reload(preserveDrafts = false) {
  error.value = null
  try {
    const data = await api.getStatusBarSettings()
    applyLoaded(data, preserveDrafts)
    applyStatusBarSettings(data)
  } catch (cause) {
    error.value = cause instanceof ApiError ? tm(cause.localized) : String(cause)
  }
}

onMounted(() => void reload(false))
watch(pluginRevision, () => {
  if (loaded.value) void reload(true)
})

function moveEntry(index: number, delta: -1 | 1) {
  const target = index + delta
  if (target < 0 || target >= entries.value.length) return
  const next = [...entries.value]
  const [item] = next.splice(index, 1)
  next.splice(target, 0, item!)
  entries.value = next
}

function removeEntry(index: number) {
  entries.value.splice(index, 1)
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

function hasSettingsFields(provider: StatusBarProviderView): boolean {
  return Object.keys(provider.settings.properties ?? {}).length > 0
}

function cacheScopeLabel(scope: StatusBarProviderView['cacheScope']): string {
  switch (scope) {
    case 'global':
      return t('statusBar.cacheScope.global')
    case 'project':
      return t('statusBar.cacheScope.project')
    default:
      return t('statusBar.cacheScope.conversation')
  }
}

async function checkProvider(provider: StatusBarProviderView) {
  testingKind.value = provider.kind
  error.value = null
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

interface PreviewChip {
  id: string
  icon?: string
  text: string
  tone: StatusBarTone
  align: StatusBarAlign
}

const previewChips = computed<PreviewChip[]>(() => {
  const list: PreviewChip[] = []
  for (const entry of entries.value) {
    if (!entry.enabled || isMissingPluginEntry(entry)) continue
    const builtin = builtinStatusBarMeta(entry.id)
    if (builtin) {
      list.push({
        id: entry.id,
        icon: builtin.icon,
        text: builtin.previewText,
        tone: builtin.previewTone,
        align: entry.align,
      })
      continue
    }
    const provider = providerOfEntry(entry)
    if (provider) {
      list.push({
        id: entry.id,
        icon: 'plug',
        text: lt(provider.title) ?? provider.kind,
        tone: provider.lastError ? 'danger' : provider.ready ? 'primary' : 'neutral',
        align: entry.align,
      })
    }
  }
  return list
})

const previewLeft = computed(() => previewChips.value.filter((item) => item.align !== 'right'))
const previewRight = computed(() => previewChips.value.filter((item) => item.align === 'right'))

async function save(): Promise<boolean> {
  if (!loaded.value) return true
  if (!dirty.value) return true
  error.value = null
  try {
    const saved = await api.saveStatusBarSettings(buildInput())
    applyLoaded(saved, false)
    applyStatusBarSettings(saved)
    return true
  } catch (cause) {
    error.value = cause instanceof ApiError ? tm(cause.localized) : String(cause)
    return false
  }
}

defineExpose({ save, dirty, reload })
</script>

<template>
  <div class="sb-settings">
    <DouAlert v-if="error" tone="danger">{{ error }}</DouAlert>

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

      <section v-if="enabled && previewChips.length" class="sb-section">
        <DouText size="sm" variant="secondary">{{ t('statusBar.preview') }}</DouText>
        <div class="sb-preview-shell" aria-hidden="true">
          <div class="sb-preview-bar">
            <div class="sb-preview-group">
              <span
                v-for="chip in previewLeft"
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
            <div v-if="previewRight.length" class="sb-preview-group">
              <span
                v-for="chip in previewRight"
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
            <SlidersIcon class="sb-preview-icon sb-preview-tail" />
          </div>
        </div>
      </section>

      <section class="sb-section">
        <div class="sb-section-head">
          <DouText size="sm" weight="medium">{{ t('statusBar.items') }}</DouText>
        </div>
        <div class="sb-entry-list" :class="{ 'is-dimmed': !enabled }">
          <div
            v-for="(entry, index) in entries"
            :key="entry.id"
            class="sb-entry-row"
            :data-status-bar-entry="entry.id"
          >
            <div class="sb-entry-lead">
              <div class="sb-entry-order">
                <DouButton
                  size="sm"
                  variant="ghost"
                  :disabled="!enabled || index === 0"
                  :aria-label="t('statusBar.moveUp')"
                  :title="t('statusBar.moveUp')"
                  @click="moveEntry(index, -1)"
                >
                  <ArrowUpIcon />
                </DouButton>
                <DouButton
                  size="sm"
                  variant="ghost"
                  :disabled="!enabled || index === entries.length - 1"
                  :aria-label="t('statusBar.moveDown')"
                  :title="t('statusBar.moveDown')"
                  @click="moveEntry(index, 1)"
                >
                  <ArrowDownIcon />
                </DouButton>
              </div>
              <DouSwitch
                v-model="entry.enabled"
                size="sm"
                :disabled="!enabled || isMissingPluginEntry(entry)"
                :aria-label="statusBarEntryTitle(entry.id, providers)"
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
              <DouTag v-if="providerOfEntry(entry)?.usesNetwork" size="sm" variant="outline">
                {{ t('statusBar.tag.network') }}
              </DouTag>
              <DouTag v-if="isMissingPluginEntry(entry)" size="sm" tone="warning">
                {{ t('statusBar.tag.missing') }}
              </DouTag>
            </div>

            <div class="sb-entry-controls">
              <DouSelect
                v-model="entry.scope"
                size="sm"
                class="sb-select-scope"
                :options="scopeOptions"
                :disabled="!enabled || isMissingPluginEntry(entry)"
              />
              <DouSelect
                v-model="entry.align"
                size="sm"
                class="sb-select-align"
                :options="alignOptions"
                :disabled="!enabled || isMissingPluginEntry(entry)"
              />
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
            </div>
          </div>
        </div>
      </section>

      <section v-if="providers.length" class="sb-section">
        <div class="sb-section-head">
          <DouText size="sm" weight="medium">{{ t('statusBar.providers') }}</DouText>
          <DouButton size="sm" variant="ghost" @click="emit('openPlugins')">
            <template #leading><PlugIcon /></template>
            {{ t('statusBar.openPlugins') }}
          </DouButton>
        </div>

        <DouCard
          v-for="provider in providers"
          :key="provider.kind"
          padding="sm"
          class="sb-provider-card"
        >
          <div class="sb-provider-head">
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
            <div class="sb-provider-tags">
              <DouTag size="sm" variant="outline">
                {{ cacheScopeLabel(provider.cacheScope) }}
              </DouTag>
              <DouTag v-if="provider.usesNetwork" size="sm" variant="outline">
                {{ t('statusBar.tag.network') }}
              </DouTag>
              <DouTag v-if="provider.minIntervalSec > 0" size="sm" variant="outline">
                {{ t('statusBar.tag.interval', { seconds: provider.minIntervalSec }) }}
              </DouTag>
            </div>
          </div>

          <DouAlert v-if="provider.lastError" tone="danger">{{ provider.lastError }}</DouAlert>

          <SettingsFields
            v-if="hasSettingsFields(provider) && providerDrafts[provider.kind]"
            :schema="provider.settings"
            :values="providerDrafts[provider.kind]!"
            :secrets-set="provider.secretsSet"
            @clear-secret="(key) => clearProviderSecret(provider.kind, key)"
          />

          <div v-if="provider.supportsCheck" class="sb-provider-footer">
            <DouButton
              size="sm"
              variant="outline"
              :loading="testingKind === provider.kind"
              @click="checkProvider(provider)"
            >
              <template #leading><CheckIcon /></template>
              {{ t('statusBar.check') }}
            </DouButton>
          </div>
        </DouCard>
      </section>

      <div v-else class="sb-plugins-link">
        <DouButton size="sm" variant="ghost" @click="emit('openPlugins')">
          <template #leading><PlugIcon /></template>
          {{ t('statusBar.openPlugins') }}
        </DouButton>
      </div>
    </template>
  </div>
</template>

<style scoped>
.sb-settings {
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
  gap: 8px;
}

.sb-section-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.sb-preview-shell {
  padding: 8px 10px;
  border: 1px solid var(--dou-color-border-subtle);
  border-radius: var(--dou-radius-container);
  background-color: var(--dou-color-bg-surface);
}

.sb-preview-bar {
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

.sb-preview-group {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
  overflow: hidden;
}

.sb-preview-spacer {
  flex: 1 1 4px;
}

.sb-preview-chip {
  display: inline-flex;
  align-items: center;
  gap: 3px;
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
  display: flex;
  flex-direction: column;
  border: 1px solid var(--dou-color-border-subtle);
  border-radius: var(--dou-radius-container);
  background-color: var(--dou-color-bg-surface);
  overflow: hidden;
}

.sb-entry-list.is-dimmed {
  opacity: 0.6;
}

.sb-entry-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px 12px;
  padding: 6px 10px;
}

.sb-entry-row + .sb-entry-row {
  border-top: 1px solid var(--dou-color-border-subtle);
}

.sb-entry-lead {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  flex: 1 1 200px;
}

.sb-entry-order {
  display: inline-flex;
  align-items: center;
  gap: 2px;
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

.sb-entry-controls {
  display: flex;
  align-items: center;
  gap: 6px;
  flex: 0 0 auto;
}

.sb-select-scope {
  width: 108px;
}

.sb-select-align {
  width: 84px;
}

.sb-provider-card {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.sb-provider-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
}

.sb-provider-title {
  display: flex;
  align-items: center;
  gap: 8px;
}

.sb-provider-tags {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}

.sb-provider-footer {
  display: flex;
  justify-content: flex-end;
}

.sb-plugins-link {
  display: flex;
  justify-content: flex-start;
}
</style>
