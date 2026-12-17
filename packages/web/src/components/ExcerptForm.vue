<script setup lang="ts">
import type { MessageExcerpt } from '@ariadne/core'
import { ArrowUpRightIcon, QuoteIcon } from '@dou-ui/icons'
import { DouButton, DouLink, DouText, DouTextarea } from 'dou-ui'
import { nextTick, onMounted, ref, useTemplateRef } from 'vue'
import { t } from '../i18n'

const props = defineProps<{
  excerpt: MessageExcerpt
  note: string
  changed: boolean
  editing: boolean
  compact: boolean
}>()
const emit = defineEmits<{ save: [note: string]; cancel: []; jump: [note: string] }>()
const annotation = ref(props.note)
const field = useTemplateRef<{ focus: () => void }>('field')
onMounted(() => {
  if (!props.compact) void nextTick(() => field.value?.focus())
})
function key(event: KeyboardEvent) {
  if (!event.isComposing && event.key === 'Enter' && (event.ctrlKey || event.metaKey)) {
    event.preventDefault()
    event.stopPropagation()
    emit('save', annotation.value)
  }
}
</script>
<template>
  <div class="excerpt-form" @keydown="key">
    <div class="meta">
      <QuoteIcon /><DouText size="sm" weight="medium">{{
        t(`message.quote.${excerpt.author}`)
      }}</DouText>
      <DouText v-if="changed" size="sm" variant="tertiary">{{ t('excerpt.changed') }}</DouText>
      <DouLink v-if="editing" class="jump" underline="hover" @click="emit('jump', annotation)"
        >{{ changed ? t('excerpt.latest') : t('excerpt.source')
        }}<template #trailing><ArrowUpRightIcon /></template
      ></DouLink>
    </div>
    <div class="excerpt ariadne-selectable">{{ excerpt.text }}</div>
    <DouTextarea
      ref="field"
      v-model="annotation"
      :aria-label="t('excerpt.note')"
      :maxlength="4000"
      :autosize="{ minRows: 2, maxRows: 4 }"
      :placeholder="t('excerpt.optional')"
    />
    <div class="actions" :class="{ compact }">
      <DouButton :size="compact ? 'md' : 'sm'" variant="ghost" @click="emit('cancel')">{{
        t('settings.cancel')
      }}</DouButton>
      <DouButton :size="compact ? 'md' : 'sm'" @click="emit('save', annotation)">{{
        editing ? t('settings.save') : t('excerpt.add')
      }}</DouButton>
    </div>
  </div>
</template>
<style scoped>
.excerpt-form {
  display: flex;
  flex-direction: column;
  gap: 12px;
  min-width: 0;
  color: var(--dou-color-text);
  font-size: var(--dou-font-size-md);
}
.meta,
.actions {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}
.meta {
  gap: 6px;
  color: var(--dou-color-text-secondary);
}
.meta svg {
  font-size: 17px;
}
.jump {
  margin-left: auto;
  font-size: var(--dou-font-size-sm);
}
.excerpt {
  max-height: min(17vh, 116px);
  overflow-y: auto;
  overflow-wrap: anywhere;
  white-space: pre-wrap;
  line-height: 1.55;
  margin-top: -5px;
}
.actions {
  justify-content: flex-end;
}
.compact {
  padding-bottom: var(--ariadne-safe-bottom, 0px);
}
.compact .dou-button {
  min-height: 40px;
}
</style>
