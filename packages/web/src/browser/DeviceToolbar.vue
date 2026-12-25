<script setup lang="ts">
import { computed, shallowRef, watch } from 'vue'
import { DouButton } from 'dou-ui'
import {
  CheckIcon,
  HandIcon,
  MonitorIcon,
  RotateCwIcon,
  SmartphoneIcon,
  TabletIcon,
} from '@dou-ui/icons'
import { t } from '../i18n'
import type { BrowserTab } from './live'

const props = defineProps<{ tab: BrowserTab; busy: boolean }>()
const emit = defineEmits<{
  resize: [options: { width: number; height: number; mobile: boolean; touch: boolean }]
}>()
const presets = [
  { key: 'phone', icon: SmartphoneIcon, width: 390, height: 844, mobile: true },
  { key: 'tablet', icon: TabletIcon, width: 768, height: 1024, mobile: true },
  { key: 'desktop', icon: MonitorIcon, width: 1280, height: 800, mobile: false },
] as const
const width = shallowRef(props.tab.width)
const height = shallowRef(props.tab.height)
watch([() => props.tab.width, () => props.tab.height, () => props.tab.id], () => {
  width.value = props.tab.width
  height.value = props.tab.height
})
const dirty = computed(() => width.value !== props.tab.width || height.value !== props.tab.height)
function resize(w: number, h: number, mobile = props.tab.mobile, touch = props.tab.touch) {
  if (props.busy) return
  width.value = w
  height.value = h
  emit('resize', { width: w, height: h, mobile, touch })
}
function matches(p: (typeof presets)[number]) {
  return (
    p.mobile === props.tab.mobile &&
    ((p.width === props.tab.width && p.height === props.tab.height) ||
      (p.height === props.tab.width && p.width === props.tab.height))
  )
}
</script>
<template>
  <form class="device" :aria-label="t('browser.devices')" @submit.prevent="resize(width, height)">
    <div class="presets">
      <DouButton
        v-for="p in presets"
        :key="p.key"
        size="sm"
        variant="ghost"
        :disabled="busy"
        :aria-pressed="matches(p)"
        :aria-label="t(`browser.${p.key}`)"
        :title="t(`browser.${p.key}`) + ' · ' + p.width + ' × ' + p.height"
        @click="resize(p.width, p.height, p.mobile, p.mobile)"
      >
        <template #leading><component :is="p.icon" /></template
        ><span>{{ t(`browser.${p.key}`) }}</span>
      </DouButton>
    </div>
    <div class="dimensions">
      <input
        v-model.number="width"
        type="number"
        inputmode="numeric"
        required
        min="320"
        max="3840"
        :aria-label="t('browser.width')"
      />
      <span>×</span>
      <input
        v-model.number="height"
        type="number"
        inputmode="numeric"
        required
        min="240"
        max="2160"
        :aria-label="t('browser.height')"
      />
      <DouButton
        v-if="dirty"
        native-type="submit"
        size="sm"
        variant="ghost"
        :disabled="busy"
        :aria-label="t('browser.apply')"
        :title="t('browser.apply')"
        ><CheckIcon
      /></DouButton>
      <DouButton
        v-else
        size="sm"
        variant="ghost"
        :disabled="busy || height < 320 || width > 2160"
        :aria-label="t('browser.rotate')"
        :title="t('browser.rotate')"
        @click="resize(height, width)"
        ><RotateCwIcon
      /></DouButton>
    </div>
    <DouButton
      variant="ghost"
      size="sm"
      :disabled="busy"
      :aria-pressed="tab.touch"
      :aria-label="t('browser.touch')"
      :title="t('browser.touch')"
      @click="resize(tab.width, tab.height, tab.mobile, !tab.touch)"
    >
      <template #leading><HandIcon /></template><span>{{ t('browser.touch') }}</span>
    </DouButton>
  </form>
</template>
<style scoped>
.device,
.dimensions,
.presets {
  display: flex;
  align-items: center;
  gap: 4px;
}
.device {
  justify-content: center;
  gap: 16px;
  flex-wrap: wrap;
  padding: 6px 8px;
  font-size: 13px;
  background: var(--dou-color-bg-muted);
  border-bottom: 1px solid var(--dou-color-border);
}
.dimensions {
  gap: 7px;
  color: var(--dou-color-text-secondary);
}
button[aria-pressed='true'] {
  background: var(--dou-color-bg-surface);
  box-shadow: 0 0 0 1px var(--dou-color-border);
  color: var(--dou-color-primary);
}
input {
  appearance: textfield;
  color: var(--dou-color-text);
  font: inherit;
  font-variant-numeric: tabular-nums;
  width: 55px;
  height: 28px;
  box-sizing: border-box;
  text-align: center;
  background: var(--dou-color-bg-surface);
  border: 1px solid var(--dou-color-border);
  border-radius: 7px;
  user-select: text;
}
input::-webkit-inner-spin-button {
  appearance: none;
}
@container (max-width:650px) {
  .device {
    gap: 6px;
  }
  .device button span {
    display: none;
  }
  .presets,
  .dimensions {
    gap: 2px;
  }
}
</style>
