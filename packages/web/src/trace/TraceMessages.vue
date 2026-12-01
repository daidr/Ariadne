<script setup lang="ts">
import type { TraceMessage, TraceRequestDetail } from '@ariadne/core'
import {
  DouChatAttachments,
  DouCollapse,
  DouCollapseItem,
  DouText,
  type ChatAttachment,
} from 'dou-ui'
import { computed, ref, watch } from 'vue'
import { shownAttachments } from '../components/attachments'
import { locale, t } from '../i18n'

/** The messages of one request, those new since the step before marked and open. */
const props = defineProps<{ detail: TraceRequestDetail }>()

const input = computed(() => props.detail)
function defaultOpen(detail: TraceRequestDetail): string[] {
  return detail.messages
    .map((_, index) => `m${index}`)
    .filter((_, index) => index >= Math.max(detail.newFrom, 1))
}

const open = ref<string[]>(defaultOpen(props.detail))
watch(
  () => props.detail,
  (next) => {
    open.value = defaultOpen(next)
  },
)
const openSet = computed(() => new Set(open.value))

type Message = TraceMessage

const bodyCache = computed(() => {
  void locale.value
  return new WeakMap<Message, string>()
})

function titleOf(message: Message, index: number) {
  const role = t(`trace.role.${message.role}`)
  const isNew = index === 0 ? input.value.systemChanged : index >= Math.max(input.value.newFrom, 1)
  const calls =
    message.role === 'assistant' && message.toolCalls?.length
      ? ` · ${message.toolCalls.map((call) => call.name).join('、')}`
      : ''
  const error = message.role === 'tool' && message.isError ? ` · ${t('trace.toolError')}` : ''
  const mark = isNew ? ` · ${t(index === 0 ? 'trace.changed' : 'trace.new')}` : ''
  return `${index + 1}. ${role}${calls}${error}${mark}`
}

function bodyOf(message: Message) {
  const cache = bodyCache.value
  const cached = cache.get(message)
  if (cached !== undefined) return cached
  let text: string
  if (message.role !== 'assistant') {
    text = message.content
  } else {
    const thought = (message.reasoning ?? [])
      .map((block) => (block.redacted ? t('trace.redacted') : block.text))
      .join('\n\n')
    const calls = (message.toolCalls ?? [])
      .map((call) => `${call.name}(${call.arguments})`)
      .join('\n')
    text = [thought, message.content, calls].filter(Boolean).join('\n\n')
  }
  cache.set(message, text)
  return text
}

/** The images that went with it, by their files. */
const imagesOf = (message: Message) =>
  message.role === 'user' || message.role === 'tool' ? (message.images ?? []) : []

function openFile(file: ChatAttachment) {
  const url = file.url || (file.uid ? `/api/files/${file.uid}` : '')
  if (url) window.open(url, '_blank', 'noopener')
}

let cachedToolsSource: TraceRequestDetail['tools'] | null = null
let cachedToolsText = ''
const tools = computed(() => {
  if (!openSet.value.has('tools')) return ''
  if (cachedToolsSource !== input.value.tools) {
    cachedToolsSource = input.value.tools
    cachedToolsText = JSON.stringify(input.value.tools, null, 2)
  }
  return cachedToolsText
})
</script>

<template>
  <div class="trace-input">
    <template v-if="input">
      <DouText variant="tertiary" size="sm">
        {{
          t('trace.inputSummary', {
            count: input.messages.length,
            fresh: Math.max(0, input.messages.length - Math.max(input.newFrom, 1)),
            tools: input.tools.length,
          })
        }}
      </DouText>
      <DouCollapse v-model="open">
        <DouCollapseItem
          v-for="(message, index) in input.messages"
          :key="index"
          :value="`m${index}`"
          :title="titleOf(message, index)"
        >
          <template v-if="openSet.has(`m${index}`)">
            <pre class="trace-input-text">{{ bodyOf(message) }}</pre>
            <DouChatAttachments
              v-if="imagesOf(message).length"
              :model-value="shownAttachments(imagesOf(message))"
              :removable="false"
              @open="openFile"
            />
          </template>
        </DouCollapseItem>
        <DouCollapseItem
          v-if="input.tools.length"
          value="tools"
          :title="t('trace.tools', { count: input.tools.length })"
        >
          <pre v-if="openSet.has('tools')" class="trace-input-text">{{ tools }}</pre>
        </DouCollapseItem>
      </DouCollapse>
    </template>
  </div>
</template>

<style scoped>
.trace-input {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.trace-input-text {
  margin: 0;
  max-height: 480px;
  overflow: auto;
  font-family: var(--dou-font-family-mono);
  font-size: var(--dou-font-size-sm);
  line-height: 1.5;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
</style>
