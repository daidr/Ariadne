<script setup lang="ts">
import {
  toast,
  DouAlert,
  DouButton,
  DouCard,
  DouCollapse,
  DouCollapseItem,
  DouPopconfirm,
  DouSwitch,
  DouTag,
  DouText,
} from 'dou-ui'
import { PlusIcon, TrashIcon } from '@dou-ui/icons'
import { computed, onMounted, ref, shallowRef } from 'vue'
import { defineAsyncView } from './async-view'
import { api, ApiError, type PluginRecord } from '../api'
import { lt, t, tm } from '../i18n'
import { openPluginSettings, pluginsChanged } from '../plugin-config'
import DirectoryInput from './DirectoryInput.vue'
import {
  formatPluginUsage,
  hasPluginUsage,
  pluginCapabilities,
  splitPlugins,
} from './plugin-settings'

const browseLocal = (typed: string) => api.browseLocal(typed).then((result) => result.listing)

// Changes apply at once: a plugin is loaded (or unloaded) as soon as it is added, removed or toggled.
const emit = defineEmits<{ changed: [] }>()

const plugins = ref<PluginRecord[]>([])
const PluginStudio = defineAsyncView(() => import('./PluginStudio.vue'))
const studio = shallowRef<Awaited<ReturnType<typeof api.openPluginDraft>>>()
async function editDraft(id?: string) {
  pending.value++
  try {
    studio.value = await api.openPluginDraft(id)
  } catch (cause) {
    toast.danger(message(cause))
  } finally {
    pending.value--
  }
}
function published() {
  pluginsChanged()
  emit('changed')
}
function closeDraft() {
  studio.value = undefined
  void run(() => api.listPlugins(), false)
}
const path = ref('')
const pending = ref(0)
const busy = computed(() => pending.value > 0)
const toggling = ref(new Set<string>())
const error = ref<string | null>(null)
const builtinOpen = ref<string[]>([])

const message = (cause: unknown) =>
  cause instanceof ApiError ? tm(cause.localized) : String(cause)

// Each response replaces the entire list. Start the next mutation only after applying it.
let tail = Promise.resolve(true)
function run(action: () => Promise<{ plugins: PluginRecord[] }>, changed = true, id?: string) {
  if (id) toggling.value.add(id)
  else pending.value++
  tail = tail.then(async () => {
    error.value = null
    try {
      plugins.value = (await action()).plugins
      if (changed) {
        pluginsChanged()
        emit('changed')
      }
      return true
    } catch (cause) {
      error.value = message(cause)
      return false
    } finally {
      if (id) toggling.value.delete(id)
      else pending.value--
    }
  })
  return tail
}

onMounted(async () => {
  await run(() => api.listPlugins(), false)
})

function removeQuestion(plugin: PluginRecord) {
  const question = t('plugins.removeConfirm', { name: nameOf(plugin) })
  const usage = formatPluginUsage(plugin.usage)
  return usage ? `${question}${t('plugins.removeAffects', { usage })}` : question
}

function needsDisableConfirm(plugin: PluginRecord) {
  return plugin.status === 'loaded' && hasPluginUsage(plugin)
}

function usageLine(plugin: PluginRecord) {
  const usage = formatPluginUsage(plugin.usage)
  if (!usage) return ''
  return plugin.status === 'disabled'
    ? t('plugins.referencedBy', { usage })
    : t('plugins.inUse', { usage })
}

function disableDescription(plugin: PluginRecord) {
  return t('plugins.disableConfirmDescription', {
    usage: formatPluginUsage(plugin.usage),
  })
}

async function add() {
  const submitted = path.value
  if ((await run(() => api.addPlugin(submitted.trim()))) && path.value === submitted) {
    path.value = ''
  }
}

async function toggleBuiltin(plugin: PluginRecord, enabled: boolean) {
  const id = plugin.id
  if (!id || toggling.value.has(id)) return false
  return run(() => api.setPluginEnabled(id, enabled), true, id)
}

function handleBeforeToggle(plugin: PluginRecord, enabled: boolean) {
  if (!enabled && needsDisableConfirm(plugin)) {
    return false
  }
  return toggleBuiltin(plugin, enabled)
}

const partitioned = computed(() => splitPlugins(plugins.value))
const local = computed(() => partitioned.value.thirdParty)
const builtins = computed(() => partitioned.value.builtins)
const enabledBuiltinCount = computed(
  () => builtins.value.filter((plugin) => plugin.status === 'loaded').length,
)

const nameOf = (plugin: PluginRecord) =>
  lt(plugin.name ?? undefined) ?? plugin.id ?? plugin.path ?? ''
</script>

<template>
  <div class="plugins">
    <!-- The warning matters once code from elsewhere is loaded. -->
    <DouText v-if="local.some((p) => p.source === 'path')" size="sm" variant="secondary">
      {{ t('plugins.help') }}
    </DouText>
    <form class="plugins-add" @submit.prevent="add">
      <DirectoryInput
        v-model="path"
        size="sm"
        class="plugins-path"
        :browse="browseLocal"
        :placeholder="t('plugins.placeholder')"
        :aria-label="t('plugins.placeholder')"
      />
      <DouButton size="sm" native-type="submit" :disabled="!path.trim()" :loading="busy">
        {{ t('plugins.add') }}
      </DouButton>
      <DouButton size="sm" variant="outline" :disabled="busy" @click="editDraft()">
        <template #leading><PlusIcon /></template>{{ t('plugins.create') }}
      </DouButton>
    </form>
    <PluginStudio v-if="studio" v-bind="studio" @close="closeDraft" @published="published" />
    <DouAlert v-if="error" tone="danger">{{ error }}</DouAlert>
    <DouCard v-for="plugin in local" :key="plugin.id ?? plugin.path ?? ''" padding="sm">
      <div class="plugins-row">
        <div class="plugins-main">
          <div class="plugins-title">
            <DouText weight="medium">{{ nameOf(plugin) }}</DouText>
            <DouTag v-if="plugin.source === 'web' && plugin.status !== 'loaded'" size="sm">{{
              t('plugins.draft')
            }}</DouTag>
            <DouTag
              v-for="cap in pluginCapabilities(plugin)"
              :key="cap"
              size="sm"
              variant="outline"
            >
              {{ t(`plugins.capability.${cap}`) }}
            </DouTag>
            <DouTag v-if="plugin.status === 'failed'" size="sm" tone="danger">
              {{ t('plugins.failed') }}
            </DouTag>
          </div>
          <DouText v-if="plugin.path" size="sm" variant="tertiary" class="plugins-text">
            {{ plugin.path }}
          </DouText>
          <DouText v-if="plugin.error" size="sm" class="plugins-error plugins-text">
            {{ plugin.error }}
          </DouText>
          <DouText v-else-if="usageLine(plugin)" size="sm" variant="secondary" class="plugins-text">
            {{ usageLine(plugin) }}
          </DouText>
          <DouText
            v-else-if="pluginCapabilities(plugin).length === 0"
            size="sm"
            variant="secondary"
          >
            {{ t('plugins.nothing') }}
          </DouText>
        </div>
        <div class="plugins-actions">
          <template v-if="plugin.source === 'web' && plugin.id && plugin.revision">
            <DouButton size="sm" variant="outline" :disabled="busy" @click="editDraft(plugin.id)">{{
              t('plugins.edit')
            }}</DouButton>
            <DouPopconfirm
              :title="removeQuestion(plugin)"
              tone="danger"
              :confirm-text="t('plugins.remove')"
              @confirm="run(() => api.deletePluginDraft(plugin.id!, plugin.revision!))"
            >
              <DouButton size="sm" variant="ghost" tone="danger" :aria-label="t('plugins.remove')"
                ><TrashIcon
              /></DouButton>
            </DouPopconfirm>
          </template>
          <DouButton
            v-if="plugin.id && plugin.configurable && plugin.status === 'loaded'"
            size="sm"
            variant="outline"
            @click="openPluginSettings(plugin.id)"
          >
            {{ t('plugins.settings') }}
          </DouButton>
          <DouPopconfirm
            v-if="plugin.source === 'path' && plugin.path"
            :title="removeQuestion(plugin)"
            tone="danger"
            :confirm-text="t('plugins.remove')"
            @confirm="run(() => api.removePlugin(plugin.path!))"
          >
            <DouButton size="sm" variant="ghost" tone="danger" :aria-label="t('plugins.remove')">
              <TrashIcon />
            </DouButton>
          </DouPopconfirm>
        </div>
      </div>
    </DouCard>

    <DouCollapse v-if="builtins.length" v-model="builtinOpen" class="plugins-builtin">
      <DouCollapseItem
        value="builtins"
        :title="
          t('plugins.builtinSummary', { enabled: enabledBuiltinCount, total: builtins.length })
        "
      >
        <div class="plugins-builtin-list">
          <div
            v-for="plugin in builtins"
            :key="plugin.id ?? ''"
            class="plugins-builtin-item"
            :class="{ 'plugins-builtin-disabled': plugin.status === 'disabled' }"
          >
            <div class="plugins-main">
              <div class="plugins-title">
                <DouText size="sm" weight="medium">{{ nameOf(plugin) }}</DouText>
                <DouTag
                  v-for="cap in pluginCapabilities(plugin)"
                  :key="cap"
                  size="sm"
                  variant="outline"
                >
                  {{ t(`plugins.capability.${cap}`) }}
                </DouTag>
                <DouTag v-if="plugin.status === 'disabled'" size="sm">
                  {{ t('plugins.disabled') }}
                </DouTag>
              </div>
              <DouText v-if="usageLine(plugin)" size="sm" variant="secondary" class="plugins-text">
                {{ usageLine(plugin) }}
              </DouText>
            </div>
            <div class="plugins-actions">
              <DouButton
                v-if="plugin.id && plugin.configurable && plugin.status === 'loaded'"
                size="sm"
                variant="outline"
                @click="openPluginSettings(plugin.id)"
              >
                {{ t('plugins.settings') }}
              </DouButton>
              <DouPopconfirm
                :disabled="!needsDisableConfirm(plugin) || busy || toggling.has(plugin.id ?? '')"
                :title="t('plugins.disableConfirmTitle', { name: nameOf(plugin) })"
                :description="disableDescription(plugin)"
                tone="warning"
                :confirm-text="t('plugins.disableConfirmAction')"
                :width="320"
                placement="top-end"
                :on-confirm="() => toggleBuiltin(plugin, false)"
              >
                <DouSwitch
                  :model-value="plugin.status === 'loaded'"
                  size="sm"
                  :disabled="busy || toggling.has(plugin.id ?? '')"
                  :loading="toggling.has(plugin.id ?? '')"
                  :before-change="(enabled) => handleBeforeToggle(plugin, enabled)"
                  :aria-label="t('plugins.toggle', { name: nameOf(plugin) })"
                />
              </DouPopconfirm>
            </div>
          </div>
        </div>
      </DouCollapseItem>
    </DouCollapse>
  </div>
</template>

<style scoped>
.plugins {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.plugins-add {
  display: flex;
  gap: 8px;
}

.plugins-path {
  flex: 1;
  min-width: 0;
}

.plugins-row {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 8px;
}

.plugins-main {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}

.plugins-actions {
  display: flex;
  align-items: center;
  flex: none;
  gap: 8px;
}

.plugins-title {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.plugins-text {
  overflow-wrap: anywhere;
}

.plugins-error {
  color: var(--dou-color-danger-text);
  white-space: pre-wrap;
}

.plugins-builtin-list {
  display: flex;
  flex-direction: column;
  margin-top: 4px;
  border: 1px solid var(--dou-color-border-subtle);
  border-radius: var(--dou-radius-container);
  overflow: hidden;
}

.plugins-builtin-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 12px;
  background: var(--dou-color-bg-surface);
}

.plugins-builtin-item + .plugins-builtin-item {
  border-top: 1px solid var(--dou-color-border-subtle);
}

.plugins-builtin-disabled .plugins-main {
  opacity: 0.72;
}
</style>
