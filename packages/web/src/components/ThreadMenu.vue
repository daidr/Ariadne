<script setup lang="ts">
import type { ThreadView } from '@ariadne/core'
import { DouButton, DouMenu } from 'dou-ui'
import { ScanSearchIcon } from '@dou-ui/icons'
import { computed } from 'vue'
import { t } from '../i18n'
import { threadsById } from '../store'
import PullRequestTag from './PullRequestTag.vue'
import ThreadRow from './ThreadRow.vue'

const props = defineProps<{
  items: { key: string; label: string }[]
  compact?: boolean
  drag?: (event: PointerEvent, id: string) => void
}>()
const emit = defineEmits<{ select: [key: string | number] }>()
const expanded = defineModel<Set<string>>('expanded', { default: () => new Set<string>() })

const threadFor = (key: string | number) => threadsById.value.get(String(key))
const nested = (thread: ThreadView) => !!thread.reviewOf && threadsById.value.has(thread.reviewOf)
function reviewFor(key: string | number) {
  const review = threadFor(key)?.review
  return review && threadsById.value.has(review.reviewerId) ? review : null
}

// Only insert reviewers after the parent has counted and paged the top-level items.
const rows = computed(() =>
  props.items.flatMap((item) => {
    const id = reviewFor(item.key)?.reviewerId
    const reviewer = id && expanded.value.has(id) ? threadFor(id) : null
    return reviewer ? [item, { key: reviewer.id, label: reviewer.title }] : [item]
  }),
)

function toggleReview(key: string | number) {
  const id = reviewFor(key)?.reviewerId
  if (!id) return
  const next = new Set(expanded.value)
  if (next.has(id)) next.delete(id)
  else next.add(id)
  expanded.value = next
}
function reviewLabel(key: string | number) {
  const review = reviewFor(key)
  if (!review) return ''
  return review.reviewing
    ? t('review.underway', { round: review.rounds })
    : t('review.rounds', { count: review.rounds })
}
</script>

<template>
  <DouMenu
    class="thread-menu"
    :items="rows"
    actions-visible="always"
    actions-reserve="line"
    @select="(key) => emit('select', key)"
  >
    <template #label="{ item }">
      <ThreadRow
        v-if="threadFor(item.key)"
        :thread="threadFor(item.key)!"
        :has-reviewer="!!reviewFor(item.key)"
        :compact="compact"
        :nested="nested(threadFor(item.key)!)"
        :class="{ 'thread-drag': drag }"
        @pointerdown="(event: PointerEvent) => drag?.(event, String(item.key))"
      />
      <slot v-else name="other" :item="item" />
    </template>
    <template #actions="{ item }">
      <span v-if="threadFor(item.key)?.pullRequest || reviewFor(item.key)" class="thread-actions">
        <DouButton
          v-if="reviewFor(item.key)"
          size="xs"
          variant="ghost"
          class="review-toggle"
          :aria-expanded="expanded.has(reviewFor(item.key)!.reviewerId)"
          :aria-label="`${t('review.row')} ${item.label}`"
          :title="reviewLabel(item.key)"
          @click="toggleReview(item.key)"
        >
          <template #leading><ScanSearchIcon /></template>
          {{ reviewFor(item.key)!.rounds }}
        </DouButton>
        <PullRequestTag v-if="threadFor(item.key)?.pullRequest" :thread="threadFor(item.key)" />
      </span>
    </template>
  </DouMenu>
</template>

<style scoped>
/* DouMenu anchors the controls to the last line. */
.thread-menu {
  align-self: stretch;
  container: thread-menu / inline-size;
  --dou-menu-item-height: auto;
  --dou-menu-padding-y: 8px;
  --thread-status-height: 24px;
  --dou-menu-actions-height: var(--thread-status-height);
}

.thread-actions {
  display: flex;
  gap: 6px;
  align-items: center;
}
.review-toggle {
  --dou-button-fg: var(--dou-color-text-tertiary);
}
.review-toggle[aria-expanded='true'] {
  --dou-button-fg: var(--dou-color-primary-text);
}
/* Indent the entire review, preserving DouMenu's hover and selection. */
.thread-menu :deep(.dou-menu__item:has(.row-nested)) {
  --dou-menu-padding-y: 5px;
  margin-inline-start: 24px;
  width: calc(100% - 24px);
}
.thread-menu :deep(.dou-menu__item:has(.row-nested):not(:hover, .is-selected)) {
  background-color: var(--dou-color-bg-muted);
}

@container thread-menu (max-width: 300px) {
  .thread-actions {
    font-size: var(--dou-font-size-sm);
  }
  .review-toggle {
    padding-inline: 2px;
    gap: 3px;
  }
}
/* A row can be dragged onto the side; a swipe still scrolls the list. */
.thread-drag {
  touch-action: pan-y;
}
</style>
