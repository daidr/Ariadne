<script setup lang="ts">
import { computed, nextTick, onMounted, useTemplateRef } from 'vue'
import { t } from '../i18n'

const props = defineProps<{ step: string; minimum: string; compact: boolean }>()
const value = defineModel<string>({ required: true })
const root = useTemplateRef<HTMLElement>('root')
const step = Number(props.step)
const base = props.minimum.split('T').at(-1) || ''
const seconds =
  props.step === 'any' || (step > 0 && step % 60 !== 0) || value.value.length > 5 || base.length > 5
const millis =
  (step > 0 && !Number.isInteger(step)) || value.value.includes('.') || base.includes('.')
const parts = computed(() => value.value.split('.')[0]!.split(':').map(Number))
const labels = ['browser.hour', 'browser.minute', 'browser.second'] as const
const pad = (n: number) => String(n).padStart(2, '0')
function options(unit: number) {
  const size = unit === 0 ? 24 : 60
  const interval = unit === 1 ? step / 60 : unit === 2 ? step : 0
  const gap =
    interval >= 1 && size % interval === 0 && Number.isInteger(interval) && unit !== 0
      ? interval
      : 1
  const offset = Number(base.split(':')[unit]?.split('.')[0] || 0) % gap
  return Array.from({ length: size }, (_, n) => n).filter(
    (n) => n % gap === offset || n === parts.value[unit],
  )
}
function reveal() {
  for (const item of root.value?.querySelectorAll<HTMLElement>('[aria-selected=true]') ?? []) {
    const list = item.parentElement!
    list.scrollTop = item.offsetTop - (list.clientHeight - item.offsetHeight) / 2
  }
}
onMounted(reveal)
function pick(unit: number, n: number, focus = false) {
  const fields = [...parts.value]
  fields[unit] = n
  if (seconds) fields[2] ??= 0
  value.value = fields.map(pad).join(':')
  void nextTick(() => {
    if (focus) {
      const items = root.value?.querySelectorAll<HTMLElement>('[aria-selected=true]')
      items?.[unit]?.focus({ preventScroll: true })
    }
    reveal()
  })
}
function move(e: KeyboardEvent, unit: number, n: number) {
  const delta = e.key === 'ArrowUp' ? -1 : e.key === 'ArrowDown' ? 1 : 0
  if (!delta) return
  e.preventDefault()
  const list = options(unit)
  const next = list[list.indexOf(n) + delta]
  if (next !== undefined) pick(unit, next, true)
}
</script>
<template>
  <input
    v-if="millis"
    v-model="value"
    class="exact"
    type="time"
    :step="step"
    :aria-label="t('browser.time')"
  />
  <div v-else ref="root" class="clock" :class="{ compact }">
    <div v-for="(label, i) in labels.slice(0, seconds ? 3 : 2)" :key="label" class="column">
      <div class="unit">{{ t(label) }}</div>
      <div role="listbox" :aria-label="t(label)">
        <button
          v-for="n in options(i)"
          :key="n"
          type="button"
          role="option"
          :aria-selected="n === (parts[i] ?? 0)"
          :tabindex="n === (parts[i] ?? 0) ? 0 : -1"
          @click="pick(i, n)"
          @keydown="move($event, i, n)"
        >
          {{ pad(n) }}
        </button>
      </div>
    </div>
  </div>
</template>
<style scoped>
.clock {
  display: flex;
  gap: 10px;
  width: min(100%, 280px);
  font-variant-numeric: tabular-nums;
}
.column {
  flex: 1;
  text-align: center;
}
.unit {
  font-size: 13px;
  color: var(--dou-color-text-secondary);
  margin-bottom: 6px;
}
[role='listbox'] {
  position: relative;
  overflow-y: auto;
  height: 170px;
  scrollbar-width: thin;
  overscroll-behavior: contain;
}
[role='listbox']::before,
[role='listbox']::after {
  content: '';
  display: block;
  height: 68px;
}
.compact [role='listbox']::before,
.compact [role='listbox']::after {
  height: 34px;
}
.compact [role='listbox'] {
  height: 102px;
}
button {
  width: 100%;
  border-radius: 7px;
  background: transparent;
  display: block;
  cursor: pointer;
  border: 0;
  height: 34px;
  color: inherit;
  font: inherit;
  outline-offset: -2px;
}
button:hover {
  background: var(--dou-color-bg-muted);
}
button[aria-selected='true'] {
  background: var(--dou-color-neutral);
  color: var(--dou-color-neutral-on);
  font-weight: var(--dou-font-weight-medium);
}
.exact {
  font: inherit;
  color: inherit;
  background: var(--dou-color-bg-muted);
  border: 1px solid var(--dou-color-border);
  border-radius: 7px;
  padding: 8px;
}
</style>
