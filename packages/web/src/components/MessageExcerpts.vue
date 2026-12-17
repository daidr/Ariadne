<script setup lang="ts">
import type { MessageExcerpt, MessageView } from '@ariadne/core'
import { ArrowUpRightIcon, MessageTextIcon, QuoteIcon } from '@dou-ui/icons'
import { DouLink, DouText } from 'dou-ui'
import { t } from '../i18n'
import { openMessage } from '../store'
import { sourceChanged } from './message-excerpts'

const props = defineProps<{
  excerpts: MessageExcerpt[]
  sources: ReadonlyMap<string, MessageView>
}>()
function changed(excerpt: MessageExcerpt) {
  return sourceChanged(excerpt, props.sources.get(excerpt.messageId))
}
</script>
<template>
  <div class="sent-excerpts">
    <div v-for="(excerpt, index) in excerpts" :key="index" class="passage">
      <DouLink
        tone="neutral"
        wrap
        underline="hover"
        class="source"
        :title="changed(excerpt) ? t('excerpt.latest') : t('excerpt.source')"
        @click="openMessage(excerpt.conversationId, excerpt.messageId, excerpt)"
      >
        <QuoteIcon /><span class="who">{{ t(`message.quote.${excerpt.author}`) }}</span
        ><span class="literal">{{ excerpt.text }}</span
        ><ArrowUpRightIcon class="out" />
      </DouLink>
      <DouText v-if="changed(excerpt)" variant="tertiary" size="sm" class="changed">{{
        t('excerpt.changed')
      }}</DouText>
      <div v-if="excerpt.note" class="comment">
        <MessageTextIcon /><span>{{ excerpt.note }}</span>
      </div>
    </div>
  </div>
</template>
<style scoped>
.sent-excerpts {
  display: flex;
  flex-direction: column;
  gap: 9px;
  min-width: 0;
  margin-block: 3px;
  font-size: var(--dou-font-size-sm);
}
.passage {
  min-width: 0;
  line-height: 1.55;
}
.source {
  --dou-link-tone: var(--dou-color-text-secondary);
  max-width: 100%;
  overflow-wrap: anywhere;
  white-space: normal;
  text-align: start;
}
.source svg,
.comment svg {
  margin-right: 5px;
  vertical-align: -3px;
  font-size: 16px;
  color: var(--dou-color-text-secondary);
}
.source .out {
  margin: 0 0 0 3px;
  color: var(--dou-color-text-tertiary);
  font-size: 13px;
  vertical-align: -2px;
}
.who {
  font-weight: 500;
  margin-right: 8px;
}
.literal,
.comment {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.comment {
  color: var(--dou-color-text);
  font-size: var(--dou-font-size-md);
  margin-top: 3px;
  display: flex;
  align-items: baseline;
}
.comment svg {
  align-self: flex-start;
  margin-top: 3px;
  flex: none;
  color: var(--dou-color-text-tertiary);
}
.changed {
  margin-left: 7px;
}
</style>
