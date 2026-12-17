<script setup lang="ts">
import { DouButton, DouSpace, DouPopover, DouSegmentedControl, DouInputNumber } from 'dou-ui'
import { RotateCwIcon, SettingsIcon } from '@dou-ui/icons'
import { t } from '../i18n'
import { validRate, type Exchange } from './format'
defineProps<{ busy: boolean; fees: boolean }>()
const exchange = defineModel<Exchange>({ required: true })
const emit = defineEmits<{ refresh: [] }>()
</script>
<template>
  <DouSpace :size="2">
    <DouButton
      size="sm"
      variant="ghost"
      :loading="busy"
      :title="t('insights.refresh')"
      :aria-label="t('insights.refresh')"
      @click="emit('refresh')"
      ><RotateCwIcon
    /></DouButton>
    <DouPopover
      v-if="fees"
      :title="t('insights.settings')"
      trigger="click"
      placement="bottom-end"
      :width="264"
    >
      <DouButton
        size="sm"
        variant="ghost"
        :title="t('insights.settings')"
        :aria-label="t('insights.settings')"
        ><SettingsIcon
      /></DouButton>
      <template #content>
        <DouSpace direction="vertical" block>
          <DouSegmentedControl
            v-model="exchange.unit"
            block
            :aria-label="t('insights.unit')"
            :options="[{ value: 'original', label: t('insights.original') }, 'USD', 'CNY']"
          />
          <DouInputNumber
            v-if="exchange.unit !== 'original'"
            v-model="exchange.rate"
            :aria-label="t('insights.rate')"
            :placeholder="t('insights.rate')"
            :step="0.0001"
            :min="0"
            :controls="false"
            :invalid="!validRate(exchange.rate)"
            ><template #prefix>1 USD =</template><template #suffix>CNY</template></DouInputNumber
          >
        </DouSpace>
      </template>
    </DouPopover>
  </DouSpace>
</template>
