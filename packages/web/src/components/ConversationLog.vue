<script setup lang="ts" generic="T extends { id: string }">
import { DouChatList, DouSpinner, type ChatListExpose } from 'dou-ui'
import { ref, useTemplateRef } from 'vue'

withDefaults(
  defineProps<{
    items: T[]
    itemKey?: string | ((item: T, index: number) => string | number)
    estimateSize?: number | ((item: T, index: number) => number)
    topThreshold?: number
    loadingEarlier: boolean
    bottomInset?: number | string
    bottomFade?: boolean
  }>(),
  { itemKey: 'id' },
)
const emit = defineEmits<{
  bottomChange: [atBottom: boolean]
  earlier: []
}>()
defineSlots<{ default: (props: { item: T }) => unknown }>()

const list = useTemplateRef<ChatListExpose>('list')
// Expanding a long row is a reading action, not incoming activity. Keep its header in
// place until the reader returns to the bottom. A short expansion may still fit entirely.
const autoScroll = ref(true)
function bottomChanged(atBottom: boolean) {
  if (atBottom) autoScroll.value = true
  emit('bottomChange', atBottom)
}
let lastToggle = 0
const nextFrame = () => new Promise<void>((resolve) => requestAnimationFrame(() => resolve()))
async function holdPosition() {
  autoScroll.value = false
  const toggle = ++lastToggle
  // Let the disclosure start, then wait for its height transition and the list's
  // resize observer. Short rows never emit a bottom change, even as a draft streams.
  await nextFrame()
  const animations = list.value?.viewport?.getAnimations?.({ subtree: true }) ?? []
  const heights = animations.filter(
    (a) => 'transitionProperty' in a && a.transitionProperty === 'height',
  )
  await Promise.allSettled(heights.map((a) => a.finished))
  await nextFrame()
  if (toggle === lastToggle && list.value?.atBottom) autoScroll.value = true
}
defineExpose({
  get viewport() {
    return list.value?.viewport ?? null
  },
  scrollToBottom(behavior?: ScrollBehavior) {
    autoScroll.value = true
    list.value?.scrollToBottom(behavior)
  },
  holdPosition,
  scrollToMessage(id: string) {
    list.value?.scrollToMessage(id)
  },
})
</script>

<template>
  <div class="conversation-log">
    <div v-if="loadingEarlier" class="earlier" role="status">
      <DouSpinner size="sm" />
    </div>
    <DouChatList
      ref="list"
      class="messages"
      :items="items"
      :auto-scroll="autoScroll"
      :item-key="itemKey"
      :estimate-size="estimateSize"
      :top-threshold="topThreshold"
      :bottom-inset="bottomInset"
      :bottom-fade="bottomFade"
      @at-bottom-change="bottomChanged"
      @top-reached="emit('earlier')"
    >
      <template #item="{ item }"><slot :item="item" /></template>
    </DouChatList>
  </div>
</template>

<style scoped>
.conversation-log {
  position: relative;
  display: flex;
  flex: 1;
  min-height: 0;
}

.messages {
  flex: 1;
  min-width: 0;
}

.earlier {
  position: absolute;
  inset-block-start: 4px;
  inset-inline: 0;
  z-index: 1;
  display: flex;
  justify-content: center;
  pointer-events: none;
}
</style>
