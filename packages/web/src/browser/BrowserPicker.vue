<script setup lang="ts">
import { computed, shallowRef } from 'vue'
import { DouButton, DouCalendar, DouColorPanel, DouDialog } from 'dou-ui'
import { t } from '../i18n'
import type { Picker } from './live'
import PickerTime from './PickerTime.vue'

const props = defineProps<{ picker: Picker; origin: string }>()
const emit = defineEmits<{ answer: [accept: boolean, text: string] }>()
const { kind, value, min, max, step, base, required } = props.picker
const titles = {
  date: 'browser.date',
  time: 'browser.time',
  'datetime-local': 'browser.dateTime',
  month: 'browser.month',
  week: 'browser.week',
  color: 'browser.color',
} as const
const calendar =
  kind === 'datetime-local' ? 'date' : kind === 'time' || kind === 'color' ? null : kind
const initial = value || min
const day = shallowRef(initial.split('T')[0] || '')
const time = shallowRef((kind === 'time' ? initial : initial.split('T')[1]) || '00:00')
const color = shallowRef(value)
const chosen = computed(() => {
  if (kind === 'color') return color.value
  if (kind === 'time') return time.value
  if (kind === 'datetime-local') return day.value ? day.value + 'T' + time.value : ''
  return day.value
})

// Use the same HTML input semantics as the source, including step's base
// (the value attribute, not necessarily the current edited value).
const check = document.createElement('input')
Object.assign(check, { type: kind, min, max, step, defaultValue: base, required })
function valid(candidate: string) {
  check.value = candidate
  return !!check.value && check.validity.valid
}
const canApply = computed(() => valid(chosen.value))
const disabledDate = (date: string) => kind === 'date' && !valid(date)
const bound = (limit: string) => limit.split('T')[0] || undefined
function close() {
  emit('answer', false, '')
}
</script>
<template>
  <DouDialog
    :open="true"
    :title="t(titles[kind])"
    :width="358"
    centered
    @update:open="(open) => !open && close()"
  >
    <div class="browser-picker" :data-kind="kind">
      <bdi class="origin">{{ origin }}</bdi>
      <DouCalendar
        v-if="calendar"
        :type="calendar"
        :model-value="day || null"
        :min="bound(min)"
        :max="bound(max)"
        :disabled-date="disabledDate"
        @update:model-value="
          (v) => {
            if (typeof v === 'string') day = v
          }
        "
      />
      <PickerTime
        v-if="kind === 'time' || kind === 'datetime-local'"
        v-model="time"
        :step="step"
        :minimum="min || base"
        :compact="kind === 'datetime-local'"
      />
      <DouColorPanel
        v-if="kind === 'color'"
        :model-value="color"
        :bordered="false"
        format="hex"
        @update:model-value="
          (v) => {
            if (v) color = v
          }
        "
      />
      <span v-if="chosen && !canApply" class="invalid" role="alert">{{
        t('browser.invalidPicker')
      }}</span>
    </div>
    <template #footer>
      <DouButton
        v-if="kind !== 'color' && !required"
        class="clear"
        variant="ghost"
        @click="emit('answer', true, '')"
        >{{ t('browser.clear') }}</DouButton
      >
      <DouButton variant="outline" @click="close">{{ t('settings.cancel') }}</DouButton>
      <DouButton :disabled="!canApply" @click="emit('answer', true, chosen)">{{
        t('browser.ok')
      }}</DouButton>
    </template>
  </DouDialog>
</template>
<style scoped>
.browser-picker {
  display: flex;
  flex-direction: column;
  gap: 12px;
  align-items: center;
  min-width: 0;
}
.origin {
  align-self: stretch;
  overflow-wrap: anywhere;
  font-size: 13px;
  color: var(--dou-color-text-secondary);
}
.clear {
  margin-right: auto;
}
.invalid {
  color: var(--dou-color-danger);
  font-size: 13px;
}
.browser-picker :deep(.dou-calendar) {
  --dou-calendar-cell: clamp(30px, (100vw - 96px) / 7, 40px);
}
.browser-picker :deep(.dou-color-panel) {
  width: 100%;
  max-width: 100%;
  box-sizing: border-box;
}
</style>
