<script setup lang="ts">
import type { ThreadView } from '@ariadne/core'
import { DouButton, DouMenu } from 'dou-ui'
import { ScanSearchIcon } from '@dou-ui/icons'
import { computed } from 'vue'
import { t } from '../i18n'
import { threadsById } from '../store'
import PullRequestTag from './PullRequestTag.vue'
import ThreadRow from './ThreadRow.vue'
import ThreadIndicators from './ThreadIndicators.vue'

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
      <span v-if="threadFor(item.key)?.pullRequest || reviewFor(item.key)" class="thread-end">
        <span
          class="thread-end-info"
          :class="{ 'thread-drag': drag }"
          @click="emit('select', item.key)"
          @pointerdown="(event: PointerEvent) => drag?.(event, String(item.key))"
        >
          <ThreadIndicators
            :thread="threadFor(item.key)!"
            :nested="nested(threadFor(item.key)!)"
            compact
          />
        </span>
        <span class="thread-actions">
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
      </span>
    </template>
  </DouMenu>
</template>

<style scoped>
/* Actions share a right edge with the time on rows without actions. */
.thread-menu {
  align-self: stretch;
  container: thread-menu / inline-size;
  --dou-menu-item-height: auto;
  --thread-row-padding: 8px;
  --thread-status-height: 24px;
  --dou-menu-actions-height: calc(100% - 2 * var(--thread-row-padding));
  --dou-menu-actions-top: var(--thread-row-padding);
}

.thread-actions {
  min-height: var(--thread-status-height);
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
.thread-end {
  display: grid;
  grid-template-rows: 1fr auto;
  align-items: center;
  justify-items: end;
  height: 100%;
  padding-inline-end: 4px;
}

.thread-end-info {
  place-self: stretch;
  display: flex;
  flex-direction: column-reverse;
  align-items: flex-end;
  justify-content: flex-end;
  cursor: pointer;
}

.thread-end-info :deep(.row-progress) {
  margin-top: auto;
  min-height: 18px;
  margin-bottom: 3px;
}

/* A row can be dragged onto the side; a swipe still scrolls the list. */
.thread-drag {
  touch-action: pan-y;
}
</style>
