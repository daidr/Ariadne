<script setup lang="ts">
import {
  DouAlert,
  DouAutocomplete,
  DouButton,
  DouCard,
  DouCollapse,
  DouCollapseItem,
  DouDivider,
  DouForm,
  DouFormItem,
  DouInput,
  DouInputNumber,
  DouPageHeader,
  DouSelect,
  DouSpace,
  DouStatusDot,
  DouSwitch,
  DouTag,
  DouText,
  DouTextarea,
  toast,
  useClipboard,
  type AutocompleteOption,
  type CollapseValue,
  type SelectOption,
  type Tone,
} from 'dou-ui'
import { ChevronDownIcon, ChevronRightIcon, PlusIcon, RefreshIcon, TrashIcon } from '@dou-ui/icons'
import { computed, nextTick, ref, watch } from 'vue'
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
  showBack?: boolean
  listingKey: string
  problemOf: (model: DraftModel) => ModelProblem['problem'] | null
  listProblem: string | null
  fetching: boolean
  statusTone: Tone
  suggest: (provider: DraftProvider, typed: string) => Promise<AutocompleteOption[]>
  describe: (model: DraftModel, again?: boolean) => Promise<void>
}>()

const emit = defineEmits<{
  back: []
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
const advancedModel = computed<CollapseValue[]>({
  get: () => (props.provider.advanced ? ['advanced'] : []),
  set: (value) => {
    props.provider.advanced = value.includes('advanced')
  },
})

const fetchSuggestions = (typed: string) => props.suggest(props.provider, typed)

const focusedModels = ref<Record<string, boolean>>({})
const frozenListingKeys = ref<Record<string, string>>({})

function autocompleteListingKey(modelId: string): string {
  return focusedModels.value[modelId]
    ? (frozenListingKeys.value[modelId] ?? props.listingKey)
    : props.listingKey
}

function onModelFocus(modelId: string) {
  if (focusedModels.value[modelId]) return
  focusedModels.value[modelId] = true
  frozenListingKeys.value[modelId] = props.listingKey
}

function onModelBlur(modelId: string, event?: Event) {
  const next = event && 'relatedTarget' in event ? (event as FocusEvent).relatedTarget : null
  if (next instanceof Element && next.closest('.dou-autocomplete__menu')) return
  if (!focusedModels.value[modelId]) return
  delete focusedModels.value[modelId]
  delete frozenListingKeys.value[modelId]
}

watch(
  () => props.models.map((model) => model.id),
  (ids) => {
    const alive = new Set(ids)
    for (const id of Object.keys(focusedModels.value)) {
      if (!alive.has(id)) {
        delete focusedModels.value[id]
        delete frozenListingKeys.value[id]
      }
    }
  },
)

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
    <DouPageHeader
      :show-back="!!showBack"
      :back-text="t('settings.tab.models')"
      :subtitle="
        kind && provider.name.trim() && provider.name.trim() !== kindTitle ? kindTitle : undefined
      "
      :level="3"
      class="detail-page-header"
      @back="emit('back')"
    >
      <template #title>
        <DouStatusDot size="sm" :tone="statusTone" class="provider-title">
          {{ displayName }}
        </DouStatusDot>
      </template>
      <template #extra>
        <DouTag v-if="!kind" size="sm" tone="warning">
          {{ t('settings.providerDisabledShort') }}
        </DouTag>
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
          :aria-label="t('settings.remove')"
          :title="t('settings.remove')"
          @click="emit('removeProvider')"
        >
          <TrashIcon />
        </DouButton>
      </template>
    </DouPageHeader>

    <DouAlert v-if="!kind" tone="neutral">{{ t('settings.providerDisabled') }}</DouAlert>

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

      <DouDivider />

      <div class="settings-models-field">
        <DouSpace justify="between" align="center" block>
          <DouSpace :size="6" align="center">
            <DouText size="sm" weight="medium">{{ t('settings.models') }}</DouText>
            <DouTag size="sm" variant="soft" round>{{ models.length }}</DouTag>
          </DouSpace>
          <DouButton size="sm" variant="ghost" @click="emit('addModel')">
            <template #leading><PlusIcon /></template>
            {{ t('settings.addModel') }}
          </DouButton>
        </DouSpace>

        <div class="settings-models">
          <DouCard
            v-for="model in models"
            :key="model.id"
            padding="sm"
            class="settings-model"
            :class="{ 'has-problem': !!problemOf(model) }"
          >
            <div class="settings-model-body">
              <div class="settings-model-row" @focusout="describe(model)">
                <!-- Remount when listing source refreshes (deferred while focused) until daidr/dou-ui#570 adds invalidate/refresh. -->
                <DouAutocomplete
                  :key="`${model.id}:${autocompleteListingKey(model.id)}`"
                  v-model="model.model"
                  class="settings-model-input"
                  :fetch="fetchSuggestions"
                  :highlight="false"
                  :placeholder="t('settings.modelName')"
                  :aria-label="t('settings.modelName')"
                  spellcheck="false"
                  @focus="onModelFocus(model.id)"
                  @focusin="onModelFocus(model.id)"
                  @blur="onModelBlur(model.id, $event)"
                  @focusout="onModelBlur(model.id, $event)"
                  @select="describe(model)"
                >
                  <template v-if="listProblem" #empty>
                    <DouText size="sm" tone="danger">{{ listProblem }}</DouText>
                  </template>
                </DouAutocomplete>
                <DouButton
                  v-if="!model.open && modelBrief(model)"
                  size="xs"
                  variant="soft"
                  class="settings-model-brief"
                  :title="t('settings.modelMore')"
                  @click="model.open = true"
                >
                  {{ modelBrief(model) }}
                </DouButton>
                <DouSpace :size="2" align="center" class="settings-model-actions">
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
                </DouSpace>
              </div>
              <DouText v-if="problemOf(model)" tone="danger" size="sm">
                {{ tm(problemOf(model)!) }}
              </DouText>
              <template v-if="model.open">
                <DouDivider class="settings-model-divider" />
                <div class="settings-model-more">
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
                  <DouSpace justify="between" align="center" block>
                    <DouText size="sm" weight="medium">{{ t('settings.modelImages') }}</DouText>
                    <DouSwitch v-model="model.images" :aria-label="t('settings.modelImages')" />
                  </DouSpace>
                  <DouFormItem v-if="several" :label="t('settings.modelNote')">
                    <DouInput
                      v-model="model.note"
                      :maxlength="200"
                      :placeholder="t('settings.modelNotePlaceholder')"
                    />
                  </DouFormItem>
                  <DouDivider class="settings-model-divider" />
                  <div class="settings-price-section">
                    <DouSpace justify="between" align="center" wrap block>
                      <DouText size="sm" weight="medium" variant="secondary">
                        {{ t('settings.price') }}
                      </DouText>
                      <DouSelect
                        v-model="model.currency"
                        class="settings-currency"
                        :options="currencyOptions"
                        :aria-label="t('settings.currency')"
                      />
                    </DouSpace>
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
                  <DouSpace align="center" wrap>
                    <DouButton
                      size="sm"
                      variant="outline"
                      :disabled="!model.model.trim()"
                      :loading="model.looking"
                      @click="describe(model, true)"
                    >
                      {{ t('settings.priceFill') }}
                    </DouButton>
                  </DouSpace>
                </div>
              </template>
            </div>
          </DouCard>
        </div>
      </div>

      <DouCollapse
        v-if="supportsEnv || isHttp"
        v-model="advancedModel"
        bordered
        class="provider-advanced"
      >
        <DouCollapseItem
          :key="`${provider.kind}:${supportsEnv ? 'env' : 'http'}`"
          value="advanced"
          :title="supportsEnv ? t('settings.env') : t('settings.request')"
        >
          <template v-if="advancedCount" #extra>
            <DouTag size="sm" variant="soft" round>{{ advancedCount }}</DouTag>
          </template>
          <div class="provider-advanced-body">
            <SecretPairs v-if="supportsEnv" v-model="provider.env" />
            <template v-else-if="isHttp">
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
        </DouCollapseItem>
      </DouCollapse>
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

.detail-page-header :deep(.dou-page-header__title) {
  display: flex;
  align-items: center;
  font-size: var(--dou-font-size-lg);
}

.provider-title {
  min-width: 0;
  max-width: 100%;
}

.provider-identity {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
}

.settings-models-field {
  display: flex;
  flex-direction: column;
  gap: 10px;
  min-width: 0;
}

.settings-models {
  display: flex;
  flex-direction: column;
  gap: 8px;
  width: 100%;
}

.settings-model.has-problem {
  --dou-card-border: color-mix(in oklab, var(--dou-color-danger) 42%, var(--dou-color-border));
}

.settings-model-body {
  display: flex;
  flex-direction: column;
  gap: 10px;
  min-width: 0;
}

.settings-model-divider {
  --dou-divider-spacing: 0px;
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
  font-family: var(--dou-font-family-mono);
  font-variant-numeric: tabular-nums;
}

.settings-model-actions {
  flex: none;
}

.settings-model-more {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.settings-model-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px 12px;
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
}

.provider-advanced {
  --dou-collapse-header-padding-y: 10px;
  --dou-collapse-indent: 0px;
}

.provider-advanced-body {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.settings-narrow {
  flex: none;
  width: 140px;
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
    row-gap: 16px;
  }
}
</style>
