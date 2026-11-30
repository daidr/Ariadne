<script setup lang="ts">
import {
  DouButton,
  DouCascader,
  DouEmpty,
  DouForm,
  DouFormItem,
  DouInputNumber,
  DouStatusDot,
  DouSwitch,
  DouText,
  type CascaderOption,
  type CascaderValue,
} from 'dou-ui'
import { PlusIcon } from '@dou-ui/icons'
import type { Concurrency } from '../api'
import { t } from '../i18n'
import SettingsLabelHelp from './SettingsLabelHelp.vue'
import type { ModelOverviewItem } from './model-settings-draft'

defineProps<{
  hasProviders: boolean
  canAddProvider: boolean
  threadOptions: CascaderOption[]
  coordinatorOptions: CascaderOption[]
  researchOptions: CascaderOption[]
  concurrency: Concurrency | null
  priced: boolean
  overviewModels: ModelOverviewItem[]
}>()

const threadPath = defineModel<CascaderValue[] | CascaderValue[][] | null>('threadPath', {
  required: true,
})
const coordinatorPath = defineModel<CascaderValue[] | CascaderValue[][] | null>('coordinatorPath', {
  required: true,
})
const researchPath = defineModel<CascaderValue[] | CascaderValue[][] | null>('researchPath', {
  required: true,
})
const showCost = defineModel<boolean>('showCost', { required: true })

const emit = defineEmits<{
  selectProvider: [providerId: string]
  addProvider: []
}>()
</script>

<template>
  <div class="roles-panel">
    <div class="roles-header">
      <DouText weight="bold" size="md">{{ t('settings.rolesEntry') }}</DouText>
    </div>

    <div v-if="!hasProviders && !overviewModels.length" class="roles-empty">
      <DouEmpty size="sm" :description="t('settings.noProviders')">
        <DouButton v-if="canAddProvider" size="sm" tone="primary" @click="emit('addProvider')">
          <template #leading><PlusIcon /></template>
          {{ t('settings.add') }}
        </DouButton>
      </DouEmpty>
    </div>

    <DouForm v-if="overviewModels.length || concurrency" layout="vertical" size="sm">
      <div v-if="overviewModels.length" class="roles-grid">
        <DouFormItem :label="t('settings.threadModel')">
          <DouCascader v-model="threadPath" :options="threadOptions" separator=" · " />
        </DouFormItem>
        <DouFormItem :label="t('settings.coordinatorModel')">
          <DouCascader v-model="coordinatorPath" :options="coordinatorOptions" separator=" · " />
        </DouFormItem>
        <DouFormItem>
          <template #label>
            <SettingsLabelHelp
              :label="t('settings.researchModel')"
              :content="t('settings.researchModelHelp')"
            />
          </template>
          <DouCascader v-model="researchPath" :options="researchOptions" separator=" · " />
        </DouFormItem>
        <DouFormItem v-if="concurrency" :label="t('settings.slots')" class="roles-slots">
          <DouInputNumber v-model="concurrency.slots" :min="1" :max="16" :step="1" />
        </DouFormItem>
      </div>
      <DouFormItem v-else-if="concurrency" :label="t('settings.slots')" class="roles-slots">
        <DouInputNumber v-model="concurrency.slots" :min="1" :max="16" :step="1" />
      </DouFormItem>

      <div v-if="priced" class="roles-switch">
        <span class="roles-switch-label">{{ t('settings.showCost') }}</span>
        <DouSwitch v-model="showCost" :aria-label="t('settings.showCost')" />
      </div>
    </DouForm>

    <section v-if="overviewModels.length" class="roles-overview">
      <div class="roles-overview-head">
        <DouText size="sm" weight="medium">{{ t('settings.configuredModels') }}</DouText>
        <span class="roles-overview-count">{{ overviewModels.length }}</span>
      </div>
      <div class="roles-overview-list">
        <button
          v-for="item in overviewModels"
          :key="item.id"
          type="button"
          class="roles-model-chip"
          :class="{ 'has-problem': item.hasProblem }"
          @click="emit('selectProvider', item.providerId)"
        >
          <DouStatusDot size="sm" :tone="item.hasProblem ? 'danger' : 'success'" />
          <code class="roles-model-code">{{ item.model }}</code>
          <span class="roles-model-provider">{{ item.providerName }}</span>
        </button>
      </div>
    </section>
  </div>
</template>

<style scoped>
.roles-panel {
  display: flex;
  flex-direction: column;
  gap: 18px;
  min-width: 0;
  container-type: inline-size;
}

.roles-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.roles-empty {
  padding: 12px 0;
}

.roles-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
}

.roles-slots {
  max-width: 160px;
}

.roles-switch {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding-top: 4px;
}

.roles-switch-label {
  color: var(--dou-color-text);
  font-size: var(--dou-font-size-sm);
  font-weight: var(--dou-font-weight-medium);
}

.roles-overview {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding-top: 16px;
  border-top: 1px solid var(--dou-color-border-subtle);
}

.roles-overview-head {
  display: flex;
  align-items: center;
  gap: 6px;
}

.roles-overview-count {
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

.roles-overview-list {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.roles-model-chip {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  max-width: 100%;
  padding: 4px 10px;
  border: 1px solid var(--dou-color-border);
  border-radius: var(--dou-radius-control);
  background: var(--dou-color-bg-surface);
  color: var(--dou-color-text);
  font: inherit;
  font-size: 12px;
  cursor: pointer;
  transition:
    background-color var(--dou-motion-duration-fast) var(--dou-motion-easing),
    border-color var(--dou-motion-duration-fast) var(--dou-motion-easing);
}

.roles-model-chip:hover {
  border-color: var(--dou-color-border-strong);
  background: var(--dou-color-bg-muted);
}

.roles-model-chip:focus-visible {
  outline: 2px solid var(--dou-color-focus);
  outline-offset: 1px;
}

.roles-model-chip.has-problem {
  border-color: color-mix(in oklab, var(--dou-color-danger) 40%, var(--dou-color-border));
}

.roles-model-code {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-family: var(--dou-font-family-mono);
  font-size: 12px;
}

.roles-model-provider {
  flex: none;
  color: var(--dou-color-text-tertiary);
  font-size: 11.5px;
}

@container (max-width: 460px) {
  .roles-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
