<script setup lang="ts">
import {
  DouButton,
  DouCascader,
  DouDivider,
  DouEmpty,
  DouForm,
  DouFormItem,
  DouInputNumber,
  DouPageHeader,
  DouSpace,
  DouStatusDot,
  DouSwitch,
  DouTag,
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
  showBack?: boolean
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
  back: []
  selectProvider: [providerId: string]
  addProvider: []
}>()
</script>

<template>
  <div class="roles-panel">
    <DouPageHeader
      :title="t('settings.rolesEntry')"
      :show-back="!!showBack"
      :back-text="t('settings.tab.models')"
      :level="3"
      class="detail-page-header"
      @back="emit('back')"
    />

    <DouEmpty
      v-if="!hasProviders && !threadOptions.length"
      size="sm"
      :description="t('settings.noProviders')"
    >
      <DouButton v-if="canAddProvider" size="sm" tone="primary" @click="emit('addProvider')">
        <template #leading><PlusIcon /></template>
        {{ t('settings.add') }}
      </DouButton>
    </DouEmpty>

    <DouForm v-if="threadOptions.length || concurrency || priced" layout="vertical" size="sm">
      <div v-if="threadOptions.length" class="roles-grid">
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

      <DouSpace v-if="priced" justify="between" align="center" block>
        <DouText size="sm" weight="medium">{{ t('settings.showCost') }}</DouText>
        <DouSwitch v-model="showCost" :aria-label="t('settings.showCost')" />
      </DouSpace>
    </DouForm>

    <template v-if="overviewModels.length">
      <DouDivider class="roles-divider" />
      <section class="roles-overview">
        <DouSpace :size="6" align="center">
          <DouText size="sm" weight="medium">{{ t('settings.configuredModels') }}</DouText>
          <DouTag size="sm" variant="soft" round>{{ overviewModels.length }}</DouTag>
        </DouSpace>
        <DouSpace wrap :size="6" block>
          <DouButton
            v-for="item in overviewModels"
            :key="item.id"
            size="sm"
            variant="outline"
            :tone="item.hasProblem ? 'danger' : 'neutral'"
            class="roles-model-btn"
            data-testid="roles-model-shortcut"
            @click="emit('selectProvider', item.providerId)"
          >
            <template #leading>
              <DouStatusDot size="sm" :tone="item.hasProblem ? 'danger' : 'success'" />
            </template>
            <span class="roles-model-name">{{ item.model }}</span>
            <span class="roles-model-provider">{{ item.providerName }}</span>
          </DouButton>
        </DouSpace>
      </section>
    </template>
  </div>
</template>

<style scoped>
.roles-panel {
  display: flex;
  flex-direction: column;
  gap: 16px;
  min-width: 0;
  container-type: inline-size;
}

.detail-page-header :deep(.dou-page-header__title) {
  font-size: var(--dou-font-size-lg);
}

.roles-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
}

.roles-slots {
  max-width: 160px;
}

.roles-divider {
  --dou-divider-spacing: 0px;
}

.roles-overview {
  display: flex;
  flex-direction: column;
  gap: 10px;
  min-width: 0;
}

.roles-model-btn {
  max-width: 100%;
}

.roles-model-name {
  font-family: var(--dou-font-family-mono);
  font-variant-numeric: tabular-nums;
}

.roles-model-provider {
  margin-inline-start: 6px;
  color: var(--dou-color-text-tertiary);
  font-weight: var(--dou-font-weight-regular);
}

@container (max-width: 460px) {
  .roles-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
