<script setup lang="ts">
import {
  DouAlert,
  DouAutocomplete,
  DouButton,
  DouForm,
  DouFormItem,
  DouInput,
  DouInputNumber,
  DouSelect,
  DouStatusDot,
  DouSwitch,
  DouTag,
  DouText,
  DouTextarea,
  toast,
  useClipboard,
  type AutocompleteOption,
  type SelectOption,
  type Tone,
} from 'dou-ui'
import { ChevronDownIcon, ChevronRightIcon, PlusIcon, RefreshIcon, TrashIcon } from '@dou-ui/icons'
import { computed, nextTick, ref } from 'vue'
import type { ModelKind, ModelProblem } from '../api'
import { t, tm } from '../i18n'
import ProviderHeaders from './ProviderHeaders.vue'
import RequestVarPicker from './RequestVarPicker.vue'
import SecretPairs from './SecretPairs.vue'
import SettingsFields from './SettingsFields.vue'
import {
  advancedSettingCount,
  formatModelBrief,
  type DraftModel,
  type DraftProvider,
} from './model-settings-draft'

const props = defineProps<{
  provider: DraftProvider
  models: DraftModel[]
  kind: ModelKind | undefined
  kindTitle: string
  kindOptions: SelectOption[]
  several: boolean
  problemOf: (model: DraftModel) => ModelProblem['problem'] | null
  listProblem: string | null
  fetching: boolean
  statusTone: Tone
  suggest: (typed: string) => Promise<AutocompleteOption[]>
  describe: (model: DraftModel, again?: boolean) => Promise<void>
}>()

const emit = defineEmits<{
  changeKind: [kind: string]
  clearSecret: [key: string]
  fetchModels: []
  removeProvider: []
  addModel: []
  removeModel: [modelId: string]
}>()

const currencyOptions = [
  { value: 'USD', label: 'USD $' },
  { value: 'CNY', label: 'CNY ¥' },
]

const displayName = computed(() => props.provider.name.trim() || props.kindTitle)
const supportsEnv = computed(() => !!props.kind?.supportsEnv)
const isHttp = computed(() => !!props.kind && !props.kind.program)
const advancedCount = computed(() => advancedSettingCount(props.provider, props.kind))

const clipboard = useClipboard()
const headerRef = ref<InstanceType<typeof ProviderHeaders> | null>(null)
const extraBodyRef = ref<InstanceType<typeof DouTextarea> | null>(null)
const extraBodySelection = ref<{ start: number; end: number } | null>(null)

function rememberExtraBodySelection(event: Event) {
  const target = event.target
  if (!(target instanceof HTMLTextAreaElement)) return
  const start = target.selectionStart ?? target.value.length
  const end = target.selectionEnd ?? start
  extraBodySelection.value = { start, end }
}

async function copyVariable(token: string) {
  try {
    await clipboard.copy(token)
    toast.success(t('settings.variableCopied', { name: token }))
  } catch {
    toast.danger(t('thread.copyFailed'))
  }
}

async function onPickHeaderVar(token: string) {
  const inserted = (await headerRef.value?.insertVariable(token)) ?? false
  if (!inserted) await copyVariable(token)
}

async function onPickExtraBodyVar(token: string) {
  const textarea = extraBodyRef.value?.textarea ?? null
  const tracked = extraBodySelection.value
  const isFocused = !!textarea && document.activeElement === textarea
  if (!isFocused && !tracked) {
    await copyVariable(token)
    return
  }
  const current = props.provider.extraBody
  const rawStart = isFocused ? (textarea.selectionStart ?? current.length) : tracked!.start
  const rawEnd = isFocused ? (textarea.selectionEnd ?? rawStart) : tracked!.end
  const start = Math.max(0, Math.min(rawStart, current.length))
  const end = Math.max(start, Math.min(rawEnd, current.length))
  props.provider.extraBody = current.slice(0, start) + token + current.slice(end)
  const nextPos = start + token.length
  extraBodySelection.value = { start: nextPos, end: nextPos }
  await nextTick()
  const el = extraBodyRef.value?.textarea
  if (el) {
    el.focus()
    try {
      el.setSelectionRange(nextPos, nextPos)
    } catch {
      // ignore on elements that do not allow setting selection
    }
  }
}

function modelBrief(model: DraftModel) {
  return formatModelBrief(model, {
    images: t('settings.modelImagesShort'),
    textOnly: t('settings.modelTextOnly'),
  })
}
</script>

<template>
  <div class="provider-editor">
    <div class="provider-header">
      <div class="provider-title-group">
        <DouStatusDot size="sm" :tone="statusTone" />
        <DouText weight="bold" size="md" class="provider-title">{{ displayName }}</DouText>
        <DouTag
          v-if="!kind || (provider.name.trim() && provider.name.trim() !== kindTitle)"
          size="sm"
          :tone="kind ? 'neutral' : 'warning'"
        >
          {{ kind ? kindTitle : t('settings.providerDisabledShort') }}
        </DouTag>
      </div>
      <div class="provider-actions">
        <DouButton
          v-if="kind"
          size="sm"
          variant="outline"
          :loading="fetching"
          data-testid="fetch-models-button"
          @click="emit('fetchModels')"
        >
          <template #leading><RefreshIcon /></template>
          {{ t('settings.fetchModels') }}
        </DouButton>
        <DouButton
          size="sm"
          variant="ghost"
          tone="danger"
          class="settings-remove"
          :aria-label="t('settings.remove')"
          :title="t('settings.remove')"
          @click="emit('removeProvider')"
        >
          <TrashIcon />
        </DouButton>
      </div>
    </div>

    <DouAlert v-if="!kind" tone="neutral">{{ t('settings.providerDisabled') }}</DouAlert>
    <DouAlert v-if="listProblem" tone="danger">{{ listProblem }}</DouAlert>

    <DouForm layout="vertical" size="sm">
      <div class="provider-identity">
        <DouFormItem :label="t('settings.kind')">
          <DouSelect
            :model-value="provider.kind"
            :options="kindOptions"
            @update:model-value="(value) => emit('changeKind', String(value))"
          />
        </DouFormItem>
        <DouFormItem :label="t('settings.name')">
          <DouInput v-model="provider.name" :placeholder="kindTitle" />
        </DouFormItem>
      </div>

      <SettingsFields
        v-if="kind"
        :schema="kind.settings"
        :values="provider.settings"
        :secrets-set="provider.secretsSet"
        @clear-secret="(key) => emit('clearSecret', key)"
      />

      <div class="settings-models-field">
        <div class="settings-models-head">
          <div class="settings-models-title">
            <span class="settings-field-label">{{ t('settings.models') }}</span>
            <span class="settings-count-pill">{{ models.length }}</span>
          </div>
          <DouButton size="sm" variant="ghost" @click="emit('addModel')">
            <template #leading><PlusIcon /></template>
            {{ t('settings.addModel') }}
          </DouButton>
        </div>

        <div class="settings-models">
          <div
            v-for="model in models"
            :key="model.id"
            class="settings-model"
            :class="{ 'has-problem': !!problemOf(model) }"
          >
            <div class="settings-model-row" @focusout="describe(model)">
              <DouAutocomplete
                v-model="model.model"
                class="settings-model-input"
                :fetch="suggest"
                :highlight="false"
                :placeholder="t('settings.modelName')"
                :aria-label="t('settings.modelName')"
                spellcheck="false"
                @select="describe(model)"
              >
                <template v-if="listProblem" #empty>
                  <DouText size="sm" tone="danger">{{ listProblem }}</DouText>
                </template>
              </DouAutocomplete>
              <button
                v-if="!model.open && modelBrief(model)"
                type="button"
                class="settings-model-brief"
                :title="t('settings.modelMore')"
                @click="model.open = true"
              >
                {{ modelBrief(model) }}
              </button>
              <div class="settings-model-actions">
                <DouButton
                  size="sm"
                  variant="ghost"
                  :aria-expanded="model.open"
                  :aria-label="t('settings.modelMore')"
                  :title="t('settings.modelMore')"
                  @click="model.open = !model.open"
                >
                  <ChevronDownIcon v-if="model.open" />
                  <ChevronRightIcon v-else />
                </DouButton>
                <DouButton
                  size="sm"
                  variant="ghost"
                  tone="danger"
                  :aria-label="t('settings.remove')"
                  :title="t('settings.remove')"
                  @click="emit('removeModel', model.id)"
                >
                  <TrashIcon />
                </DouButton>
              </div>
            </div>
            <DouText v-if="problemOf(model)" tone="danger" size="sm" class="settings-model-error">
              {{ tm(problemOf(model)!) }}
            </DouText>
            <div v-if="model.open" class="settings-model-more">
              <div class="settings-model-grid">
                <DouFormItem :label="t('settings.contextTokens')">
                  <DouInputNumber
                    v-model="model.contextK"
                    class="settings-number"
                    :min="8"
                    :max="10000"
                    :step="8"
                    placeholder="128"
                  />
                </DouFormItem>
                <DouFormItem :label="t('settings.maxTokens')">
                  <DouInputNumber
                    v-model="model.maxTokens"
                    class="settings-number"
                    :min="256"
                    :max="1000000"
                    :step="1024"
                    :placeholder="t('settings.maxTokensDefault')"
                  />
                </DouFormItem>
              </div>
              <div class="settings-model-toggle">
                <span class="settings-field-label">
                  {{ t('settings.modelImages') }}
                </span>
                <DouSwitch v-model="model.images" :aria-label="t('settings.modelImages')" />
              </div>
              <DouFormItem v-if="several" :label="t('settings.modelNote')">
                <DouInput
                  v-model="model.note"
                  :maxlength="200"
                  :placeholder="t('settings.modelNotePlaceholder')"
                />
              </DouFormItem>
              <div class="settings-price-section">
                <div class="settings-price-head">
                  <DouText size="sm" weight="medium" variant="secondary">
                    {{ t('settings.price') }}
                  </DouText>
                  <DouSelect
                    v-model="model.currency"
                    class="settings-currency"
                    :options="currencyOptions"
                    :aria-label="t('settings.currency')"
                  />
                </div>
                <div class="settings-model-grid">
                  <DouFormItem :label="t('usage.input')">
                    <DouInputNumber
                      v-model="model.priceInput"
                      class="settings-number"
                      :min="0"
                      :step="0.1"
                    />
                  </DouFormItem>
                  <DouFormItem :label="t('usage.output')">
                    <DouInputNumber
                      v-model="model.priceOutput"
                      class="settings-number"
                      :min="0"
                      :step="0.1"
                    />
                  </DouFormItem>
                  <DouFormItem :label="t('usage.cacheRead')">
                    <DouInputNumber
                      v-model="model.priceCacheRead"
                      class="settings-number"
                      :min="0"
                      :step="0.01"
                      :placeholder="t('settings.sameAsInput')"
                    />
                  </DouFormItem>
                  <DouFormItem :label="t('usage.cacheWrite')">
                    <DouInputNumber
                      v-model="model.priceCacheWrite"
                      class="settings-number"
                      :min="0"
                      :step="0.1"
                      :placeholder="t('settings.sameAsInput')"
                    />
                  </DouFormItem>
                </div>
              </div>
              <div class="settings-price-actions">
                <DouButton
                  size="sm"
                  variant="outline"
                  :disabled="!model.model.trim()"
                  :loading="model.looking"
                  @click="describe(model, true)"
                >
                  {{ t('settings.priceFill') }}
                </DouButton>
                <DouText v-if="model.lookError" tone="danger" size="sm">
                  {{ model.lookError }}
                </DouText>
              </div>
            </div>
          </div>
        </div>
      </div>

      <div v-if="supportsEnv || isHttp" class="provider-advanced">
        <DouButton
          v-if="supportsEnv"
          size="sm"
          variant="ghost"
          class="settings-more"
          :aria-expanded="provider.advanced"
          @click="provider.advanced = !provider.advanced"
        >
          <template #leading>
            <ChevronDownIcon v-if="provider.advanced" />
            <ChevronRightIcon v-else />
          </template>
          <span>{{ t('settings.env') }}</span>
          <span v-if="advancedCount" class="settings-count-pill">{{ advancedCount }}</span>
        </DouButton>
        <SecretPairs v-if="provider.advanced && supportsEnv" v-model="provider.env" />

        <DouButton
          v-if="isHttp"
          size="sm"
          variant="ghost"
          class="settings-more"
          :aria-expanded="provider.advanced"
          @click="provider.advanced = !provider.advanced"
        >
          <template #leading>
            <ChevronDownIcon v-if="provider.advanced" />
            <ChevronRightIcon v-else />
          </template>
          <span>{{ t('settings.request') }}</span>
          <span v-if="advancedCount" class="settings-count-pill">{{ advancedCount }}</span>
        </DouButton>
        <template v-if="provider.advanced && isHttp">
          <DouFormItem class="settings-field-vars">
            <template #label>
              <span class="settings-var-label">
                <span>{{ t('settings.headers') }}</span>
                <RequestVarPicker @select="onPickHeaderVar" />
              </span>
            </template>
            <ProviderHeaders ref="headerRef" v-model="provider.headers" />
          </DouFormItem>
          <DouFormItem class="settings-field-vars">
            <template #label>
              <span class="settings-var-label">
                <span>{{ t('settings.extraBody') }}</span>
                <RequestVarPicker @select="onPickExtraBodyVar" />
              </span>
            </template>
            <DouTextarea
              ref="extraBodyRef"
              v-model="provider.extraBody"
              :autosize="{ minRows: 2, maxRows: 10 }"
              placeholder='{ "temperature": 0.2 }'
              class="settings-code"
              @focus="rememberExtraBodySelection"
              @blur="rememberExtraBodySelection"
              @click="rememberExtraBodySelection"
              @keyup="rememberExtraBodySelection"
              @select="rememberExtraBodySelection"
              @input="rememberExtraBodySelection"
            />
          </DouFormItem>
          <DouFormItem :label="t('settings.timeoutSeconds')" class="settings-narrow">
            <DouInputNumber
              v-model="provider.timeoutSeconds"
              :min="10"
              :max="3600"
              :step="10"
              :placeholder="t('settings.timeoutNone')"
            />
          </DouFormItem>
        </template>
      </div>
    </DouForm>
  </div>
</template>

<style scoped>
.provider-editor {
  display: flex;
  flex-direction: column;
  gap: 16px;
  min-width: 0;
  container-type: inline-size;
}

.provider-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  min-width: 0;
}

.provider-title-group {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.provider-title {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.provider-actions {
  display: flex;
  align-items: center;
  gap: 6px;
  flex: none;
}

.provider-identity {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
}

.settings-models-field {
  display: flex;
  flex-direction: column;
  gap: 8px;
  min-width: 0;
  padding-top: 14px;
  border-top: 1px solid var(--dou-color-border-subtle);
}

.settings-models-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.settings-models-title {
  display: flex;
  align-items: center;
  gap: 6px;
}

.settings-count-pill {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 18px;
  height: 18px;
  padding: 0 5px;
  border-radius: var(--dou-radius-full);
  background: var(--dou-color-bg-muted);
  color: var(--dou-color-text-secondary);
  font-size: 11px;
  font-variant-numeric: tabular-nums;
}

.settings-field-label {
  color: var(--dou-color-text);
  font-size: var(--dou-font-size-sm);
  font-weight: var(--dou-font-weight-medium);
  line-height: 1.4;
}

.settings-models {
  display: flex;
  flex-direction: column;
  gap: 8px;
  width: 100%;
}

.settings-model {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 6px 8px;
  border: 1px solid var(--dou-color-border);
  border-radius: var(--dou-radius-control);
  background: var(--dou-color-bg-surface);
}

.settings-model.has-problem {
  border-color: color-mix(in oklab, var(--dou-color-danger) 42%, var(--dou-color-border));
}

.settings-model-row {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}

.settings-model-input {
  flex: 1;
  min-width: 0;
}

.settings-model-brief {
  flex: none;
  padding: 2px 7px;
  border: 0;
  border-radius: var(--dou-radius-control);
  background: var(--dou-color-bg-muted);
  color: var(--dou-color-text-tertiary);
  font-family: var(--dou-font-family-mono);
  font-size: 11px;
  line-height: 1.4;
  white-space: nowrap;
  cursor: pointer;
  transition:
    background-color var(--dou-motion-duration-fast) var(--dou-motion-easing),
    color var(--dou-motion-duration-fast) var(--dou-motion-easing);
}

.settings-model-brief:hover {
  color: var(--dou-color-text);
}

.settings-model-brief:focus-visible {
  outline: 2px solid var(--dou-color-focus);
  outline-offset: 1px;
}

.settings-model-actions {
  display: flex;
  flex: none;
  align-items: center;
  gap: 2px;
}

.settings-model-error {
  padding: 0 2px;
}

.settings-model-more {
  display: flex;
  flex-direction: column;
  gap: 12px;
  padding: 12px;
  border: 1px solid var(--dou-color-border-subtle);
  border-radius: var(--dou-radius-control);
  background: color-mix(in oklab, var(--dou-color-text) 2%, var(--dou-color-bg-surface));
}

.settings-model-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px 12px;
}

.settings-model-toggle {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.settings-number {
  width: 100%;
}

.settings-currency {
  flex: none;
  width: 100px;
}

.settings-price-section {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding-top: 12px;
  border-top: 1px solid var(--dou-color-border-subtle);
}

.settings-price-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px 12px;
}

.settings-price-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 12px;
}

.provider-advanced {
  display: flex;
  flex-direction: column;
  gap: 12px;
  padding-top: 14px;
  border-top: 1px solid var(--dou-color-border-subtle);
}

.settings-narrow {
  flex: none;
  width: 140px;
}

.settings-more {
  align-self: flex-start;
}

.settings-field-vars :deep(.dou-form-item__label) {
  align-items: center;
}

.settings-field-vars :deep(.dou-form-item__label-text) {
  flex: 1;
  display: flex;
  width: 100%;
}

.settings-var-label {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  width: 100%;
}

.settings-code :deep(textarea),
.settings-code :deep(input) {
  font-family: var(--dou-font-family-mono);
}

.settings-remove {
  flex: none;
}

@container (max-width: 440px) {
  .provider-identity {
    grid-template-columns: minmax(0, 1fr);
  }

  .settings-model-brief {
    display: none;
  }
}

@container (max-width: 340px) {
  .settings-model-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
