<script setup lang="ts">
import type { MessageExcerpt, MessageView } from '@ariadne/core'
import { CloseIcon, MessageTextIcon, QuoteIcon } from '@dou-ui/icons'
import { DouButton, DouChatAttachments, DouText } from 'dou-ui'
import { computed } from 'vue'
import { t } from '../i18n'
import { sourceChanged } from './message-excerpts'

const excerpts = defineModel<MessageExcerpt[]>({ required: true })
const props = defineProps<{ readonly?: boolean; sources?: ReadonlyMap<string, MessageView> }>()
const emit = defineEmits<{ open: [excerpt: MessageExcerpt, button: HTMLElement] }>()
// Keep selections out of the upload queue. Only the presentation is shared with files.
const cards = computed(() =>
  excerpts.value.map((excerpt, index) => ({ uid: String(index), name: excerpt.text })),
)
function item(uid: string) {
  return excerpts.value[Number(uid)]!
}
function open(uid: string, event: MouseEvent) {
  emit('open', item(uid), event.currentTarget as HTMLElement)
}
function subtitle(excerpt: MessageExcerpt) {
  return excerpt.note || excerpt.webUrl || t(`message.quote.${excerpt.author}`)
}
function changed(excerpt: MessageExcerpt) {
  return sourceChanged(excerpt, props.sources?.get(excerpt.messageId))
}
function remove(uid: string) {
  excerpts.value = excerpts.value.filter((_, index) => index !== Number(uid))
}
</script>
<template>
  <DouChatAttachments
    :model-value="cards"
    :removable="!props.readonly"
    class="excerpt-attachments"
    :class="{ 'sent-excerpts': props.readonly }"
  >
    <template #item="{ file }">
      <DouButton
        class="excerpt-card"
        variant="outline"
        :title="file.name"
        :aria-label="`${t(props.readonly ? 'excerpt.view' : 'excerpt.edit')}: ${file.name}`"
        @click="open(file.uid, $event)"
      >
        <template #leading><QuoteIcon /></template>
        <span class="lines">
          <DouText weight="medium" truncate>{{ file.name }}</DouText>
          <span class="sub">
            <DouText v-if="changed(item(file.uid))" variant="tertiary" class="changed">{{
              t('excerpt.changed')
            }}</DouText>
            <MessageTextIcon v-if="item(file.uid).note" />
            <DouText variant="secondary" truncate>
              {{ subtitle(item(file.uid)) }}
            </DouText>
          </span>
        </span>
      </DouButton>
      <DouButton
        v-if="!props.readonly"
        class="remove"
        size="xs"
        variant="ghost"
        :title="t('excerpt.remove')"
        :aria-label="`${t('excerpt.remove')}: ${file.name}`"
        @click="remove(file.uid)"
      >
        <CloseIcon />
      </DouButton>
    </template>
  </DouChatAttachments>
</template>
<style scoped>
.excerpt-attachments {
  flex-wrap: nowrap;
  flex-shrink: 0;
  --quote-width: 204px;
}
.excerpt-attachments.sent-excerpts {
  flex-wrap: wrap;
  max-width: 100%;
}
.changed {
  flex: none;
}
.excerpt-card {
  max-width: 100%;
  height: var(--dou-chat-attachments-size);
  width: var(--quote-width);
  padding: 7px 30px 7px 9px;
  justify-content: flex-start;
  gap: 7px;
  border-radius: var(--dou-radius-container);
  font-size: var(--dou-font-size-sm);
  font-weight: 400;
  text-align: start;
}
.excerpt-card svg {
  color: var(--dou-color-text-secondary);
  font-size: 18px;
}
.lines {
  display: flex;
  flex-direction: column;
  min-width: 0;
  width: calc(var(--quote-width) - 65px);
  font-size: var(--dou-font-size-sm);
  line-height: 20px;
  gap: 1px;
}
.lines > .dou-text {
  display: block;
  min-width: 0;
}
.sub {
  display: flex;
  align-items: center;
  min-width: 0;
  gap: 4px;
  line-height: 17px;
  font-size: 12px;
}
.sub svg {
  font-size: 13px;
  flex: none;
}
.remove {
  position: absolute;
  top: 3px;
  right: 3px;
  color: var(--dou-color-text-tertiary);
  font-size: 14px;
}
@media (max-width: 759px) {
  .excerpt-attachments {
    --quote-width: clamp(151px, calc((100vw - 60px) / 2), 190px);
  }
  .excerpt-card {
    padding-right: 33px;
    padding-left: 7px;
    gap: 5px;
  }
}
@media (pointer: coarse) {
  .remove {
    height: 32px;
    width: 32px;
    top: 2px;
    right: 1px;
  }
}
</style>
