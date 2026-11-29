<script setup lang="ts">
import { CheckIcon, RotateCcwIcon, SendIcon } from '@dou-ui/icons'
import {
  DouButton,
  DouCheckTagGroup,
  DouColorPicker,
  DouInput,
  DouSegmentedControl,
  DouSelect,
  DouSlider,
  DouSwitch,
  DouText,
} from 'dou-ui'
import { computed } from 'vue'
import { t } from '../i18n'
import {
  countModifiedTweaks,
  groupTweaksBySection,
  resolveEnumTweakControl,
  type EnumTweakControl,
  type PrototypeTweakSpec,
  type PrototypeTweakValue,
  type PrototypeTweakValues,
} from './prototype-tweaks'

const props = defineProps<{
  specs: PrototypeTweakSpec[]
  values: PrototypeTweakValues
  readonly?: boolean
  showSend?: boolean
  canSend?: boolean
  sending?: boolean
  sent?: boolean
  layout?: 'popover' | 'panel'
  hideHeader?: boolean
}>()

const emit = defineEmits<{
  change: [values: PrototypeTweakValues]
  reset: []
  send: []
}>()

const groups = computed(() => groupTweaksBySection(props.specs))
const modifiedCount = computed(() => countModifiedTweaks(props.specs, props.values))

function withValue(key: string, value: PrototypeTweakValue): PrototypeTweakValues {
  return { ...props.values, [key]: value }
}

function onSliderChange(spec: PrototypeTweakSpec, raw: number | [number, number] | undefined) {
  const value = Array.isArray(raw) ? raw[0] : raw
  if (typeof value !== 'number' || !Number.isFinite(value)) return
  emit('change', withValue(spec.key, value))
}

function onValueChange(spec: PrototypeTweakSpec, value: PrototypeTweakValue | null | undefined) {
  if (value === null || value === undefined) return
  emit('change', withValue(spec.key, value))
}

function formatRangeValue(spec: PrototypeTweakSpec, val: PrototypeTweakValue | undefined): string {
  const n = typeof val === 'number' ? val : Number(spec.default)
  return `${n}${spec.unit ?? ''}`
}

function enumControl(spec: PrototypeTweakSpec): EnumTweakControl {
  return resolveEnumTweakControl(spec.options)
}

function onRootPointerdown(event: PointerEvent) {
  if (props.layout !== 'panel') event.stopPropagation()
}

function onRootWheel(event: WheelEvent) {
  if (props.layout !== 'panel') event.stopPropagation()
}
</script>

<template>
  <div
    class="tweaks-panel"
    :class="{ 'is-panel': layout === 'panel' }"
    :data-dou-nodrag="layout === 'panel' ? undefined : ''"
    @pointerdown="onRootPointerdown"
    @wheel="onRootWheel"
  >
    <div v-if="!hideHeader" class="tweaks-header">
      <DouText weight="medium" size="sm" truncate class="tweaks-title">
        {{ t('artifact.prototype.tweaksTitle') }}
      </DouText>
      <DouButton
        v-if="modifiedCount > 0 && !readonly"
        size="sm"
        variant="ghost"
        class="tweaks-reset"
        @click="emit('reset')"
      >
        <template #leading><RotateCcwIcon /></template>
        {{ t('artifact.prototype.tweaksReset') }}
      </DouButton>
    </div>

    <div class="tweaks-body">
      <section v-for="(group, idx) in groups" :key="group.section ?? idx" class="tweaks-section">
        <DouText
          v-if="group.section || groups.length > 1"
          variant="tertiary"
          size="sm"
          weight="medium"
          class="tweaks-section-title"
        >
          {{ group.section ?? t('artifact.prototype.tweaksGeneral') }}
        </DouText>

        <div v-for="spec in group.items" :key="spec.key" class="tweak-row">
          <template v-if="spec.kind === 'boolean'">
            <div class="tweak-inline">
              <DouText size="sm" class="tweak-label">{{ spec.label }}</DouText>
              <DouSwitch
                size="sm"
                :model-value="Boolean(values[spec.key])"
                :disabled="readonly"
                @update:model-value="(val) => onValueChange(spec, Boolean(val))"
              />
            </div>
          </template>

          <template v-else-if="spec.kind === 'color'">
            <div class="tweak-inline">
              <DouText size="sm" class="tweak-label">{{ spec.label }}</DouText>
              <DouColorPicker
                size="sm"
                :model-value="String(values[spec.key] ?? spec.default)"
                :presets="spec.swatches ?? []"
                :disabled="readonly"
                show-text
                @update:model-value="
                  (val) => {
                    if (val) onValueChange(spec, val)
                  }
                "
                @change="
                  (val) => {
                    if (val) onValueChange(spec, val)
                  }
                "
              />
            </div>
          </template>

          <template v-else-if="spec.kind === 'range'">
            <div class="tweak-stack">
              <div class="tweak-inline">
                <DouText size="sm" class="tweak-label">{{ spec.label }}</DouText>
                <DouText variant="tertiary" size="sm" class="tweak-value">
                  {{ formatRangeValue(spec, values[spec.key]) }}
                </DouText>
              </div>
              <DouSlider
                size="sm"
                data-dou-no-swipe
                :model-value="Number(values[spec.key] ?? spec.default)"
                :min="spec.min ?? 0"
                :max="spec.max ?? 100"
                :step="spec.step ?? 1"
                :disabled="readonly"
                @update:model-value="(val) => onSliderChange(spec, val)"
              />
            </div>
          </template>

          <template v-else-if="spec.kind === 'enum'">
            <div class="tweak-stack">
              <DouText size="sm" class="tweak-label">{{ spec.label }}</DouText>
              <DouSegmentedControl
                v-if="enumControl(spec) === 'segmented'"
                size="sm"
                block
                :model-value="String(values[spec.key] ?? spec.default)"
                :options="spec.options ?? []"
                :disabled="readonly"
                @update:model-value="(val) => onValueChange(spec, String(val))"
              />
              <DouCheckTagGroup
                v-else-if="enumControl(spec) === 'tags'"
                size="sm"
                :model-value="String(values[spec.key] ?? spec.default)"
                :options="spec.options ?? []"
                :disabled="readonly"
                @update:model-value="
                  (val) => {
                    if (typeof val === 'string') onValueChange(spec, val)
                  }
                "
              />
              <DouSelect
                v-else
                size="sm"
                :model-value="String(values[spec.key] ?? spec.default)"
                :options="spec.options ?? []"
                :disabled="readonly"
                @update:model-value="
                  (val) => {
                    if (typeof val === 'string') onValueChange(spec, val)
                  }
                "
              />
            </div>
          </template>

          <template v-else-if="spec.kind === 'text'">
            <div class="tweak-stack">
              <DouText size="sm" class="tweak-label">{{ spec.label }}</DouText>
              <DouInput
                size="sm"
                :model-value="String(values[spec.key] ?? spec.default)"
                :disabled="readonly"
                @update:model-value="(val) => onValueChange(spec, String(val))"
              />
            </div>
          </template>
        </div>
      </section>
    </div>

    <div v-if="!readonly && showSend" class="tweaks-footer">
      <DouButton
        block
        size="sm"
        variant="soft"
        :tone="canSend ? 'primary' : 'neutral'"
        :disabled="!canSend"
        :loading="sending"
        @click="emit('send')"
      >
        <template #leading>
          <CheckIcon v-if="sent && !canSend && !sending" />
          <SendIcon v-else />
        </template>
        {{
          sent && !canSend && !sending
            ? t('artifact.prototype.tweaksSent')
            : t('artifact.prototype.tweaksSend')
        }}
      </DouButton>
    </div>
  </div>
</template>

<style scoped>
.tweaks-panel {
  display: flex;
  flex-direction: column;
  gap: 10px;
  width: min(288px, calc(100vw - 32px));
  min-width: 0;
  max-width: 100%;
}

.tweaks-panel.is-panel {
  width: 100%;
  height: 100%;
  min-height: 0;
}

.tweaks-header {
  display: flex;
  flex-shrink: 0;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  min-height: var(--dou-control-height-sm, 28px);
}

.tweaks-title {
  min-width: 0;
}

.tweaks-reset {
  flex-shrink: 0;
}

.tweaks-body {
  display: flex;
  flex-direction: column;
  gap: 12px;
  max-height: 360px;
  overflow-y: auto;
  padding-right: 2px;
}

.tweaks-panel.is-panel .tweaks-body {
  flex: 1;
  min-height: 0;
  max-height: none;
}

.tweaks-section {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.tweaks-section + .tweaks-section {
  padding-top: 10px;
  border-top: 1px solid var(--dou-color-border-subtle, var(--dou-color-border));
}

.tweaks-section-title {
  letter-spacing: 0.02em;
}

.tweak-row {
  display: flex;
  flex-direction: column;
}

.tweak-inline {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.tweak-stack {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.tweak-label {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.tweak-value {
  font-variant-numeric: tabular-nums;
}

.tweaks-footer {
  padding-top: 10px;
  border-top: 1px solid var(--dou-color-border-subtle, var(--dou-color-border));
}
</style>
