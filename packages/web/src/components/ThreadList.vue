<script setup lang="ts">
import type { ThreadView } from '@ariadne/core'
import { DouButton, DouEmpty, DouMenu, DouSpinner, DouText, type MenuOption } from 'dou-ui'
import { ChevronDownIcon, ChevronRightIcon, ScanSearchIcon } from '@dou-ui/icons'
import { computed, ref } from 'vue'
import { t } from '../i18n'
import {
  groupOfThread,
  sortThreads,
  threadActionIds,
  threadGroups,
  type ThreadGroup,
} from '../stage'
import { activeThreadId, openThread, state, threadsById } from '../store'
import { dragThread } from '../side/dock'
import PullRequestTag from './PullRequestTag.vue'
import ThreadRow from './ThreadRow.vue'
import ThreadIndicators from './ThreadIndicators.vue'
import { openGroups } from './thread-list'

defineProps<{ compact?: boolean }>()

/** How many threads a group shows before "show more". */
const LIMIT = 6

const threads = computed(() => state.detail?.threads ?? [])
const byId = threadsById
const actions = computed(() => threadActionIds(state.detail?.needsMe))
const showingAll = ref(new Set<ThreadGroup>())

// A reviewing thread is listed under its author, wherever the author is.
const nested = (thread: ThreadView) => !!thread.reviewOf && byId.value.has(thread.reviewOf)
const reviewerOf = (thread: ThreadView) => {
  const id = thread.review?.reviewerId
  return id ? (byId.value.get(id) ?? null) : null
}

const expandedReviews = ref(new Set<string>())
function toggleReview(key: string | number) {
  const id = reviewFor(key)?.reviewerId
  if (!id) return
  const expanded = expandedReviews.value
  if (expanded.has(id)) expanded.delete(id)
  else expanded.add(id)
}
const threadFor = (key: string | number) => byId.value.get(String(key))
function reviewFor(key: string | number) {
  const thread = threadFor(key)
  return thread && reviewerOf(thread) ? thread.review : null
}
function reviewLabel(key: string | number) {
  const review = reviewFor(key)
  if (!review) return ''
  return review.reviewing
    ? t('review.underway', { round: review.rounds })
    : t('review.rounds', { count: review.rounds })
}

const groups = computed(() =>
  threadGroups
    .map((group) => {
      const list = sortThreads(
        threads.value.filter(
          (thread) => groupOfThread(thread, actions.value) === group && !nested(thread),
        ),
        group,
      )
      return { group, threads: list, items: itemsOf(group, list) }
    })
    .filter((entry) => entry.threads.length),
)

const MORE = 'more:'
/** One menu per group: its threads, and "show more" while some are left out. */
function itemsOf(group: ThreadGroup, list: ThreadView[]): MenuOption[] {
  const shown = showingAll.value.has(group) ? list : list.slice(0, LIMIT)
  return [
    ...shown.flatMap((thread) => {
      const reviewer = reviewerOf(thread)
      return [
        { key: thread.id, label: thread.title },
        ...(reviewer && expandedReviews.value.has(reviewer.id)
          ? [{ key: reviewer.id, label: reviewer.title }]
          : []),
      ]
    }),
    ...(shown.length < list.length ? [{ key: `${MORE}${group}`, label: t('threads.more') }] : []),
  ]
}

const isOpen = (group: ThreadGroup) => openGroups.value.includes(group)
function toggle(group: ThreadGroup) {
  openGroups.value = isOpen(group)
    ? openGroups.value.filter((item) => item !== group)
    : [...openGroups.value, group]
}

function select(key: string | number) {
  const id = String(key)
  if (id.startsWith(MORE)) {
    showingAll.value = new Set([...showingAll.value, id.slice(MORE.length) as ThreadGroup])
    return
  }
  openThread(id, beside ? { beside: 'horizontal' } : {})
}

// Alt held while picking a thread opens it in a group of its own beside the one last used.
let beside = false
const noteBeside = (event: MouseEvent | KeyboardEvent) => (beside = event.altKey)
</script>

<template>
  <div v-if="state.currentId && !state.detail" class="thread-loading" role="status">
    <DouSpinner size="sm" />
  </div>
  <div
    v-else-if="groups.length"
    class="thread-list"
    @click.capture="noteBeside"
    @keydown.capture="noteBeside"
  >
    <section v-for="{ group, threads: list, items } in groups" :key="group" class="thread-group">
      <DouButton
        size="sm"
        variant="ghost"
        class="group-toggle"
        :aria-expanded="isOpen(group)"
        :aria-controls="`thread-group-${group}`"
        @click="toggle(group)"
      >
        {{ t(`threads.group.${group}`) }} {{ list.length }}
        <template #trailing>
          <ChevronDownIcon v-if="isOpen(group)" />
          <ChevronRightIcon v-else />
        </template>
      </DouButton>
      <DouMenu
        v-if="isOpen(group)"
        :id="`thread-group-${group}`"
        class="thread-menu"
        :class="{ 'thread-menu-compact': compact }"
        :aria-label="t(`threads.group.${group}`)"
        :model-value="activeThreadId ?? undefined"
        :items="items"
        actions-visible="always"
        @select="select"
      >
        <template #label="{ item }">
          <DouText
            v-if="String(item.key).startsWith(MORE)"
            size="sm"
            variant="tertiary"
            class="more"
          >
            {{ item.label }}
          </DouText>
          <ThreadRow
            v-else-if="threadFor(item.key)"
            :thread="threadFor(item.key)!"
            :has-reviewer="!!reviewFor(item.key)"
            :compact="compact"
            :nested="nested(threadFor(item.key)!)"
            class="thread-drag"
            @pointerdown="(event: PointerEvent) => dragThread(event, String(item.key))"
          />
        </template>
        <template #actions="{ item }">
          <span v-if="threadFor(item.key)?.pullRequest || reviewFor(item.key)" class="thread-end">
            <span
              v-if="compact"
              class="thread-end-info thread-drag"
              @click="select(item.key)"
              @pointerdown="(event: PointerEvent) => dragThread(event, String(item.key))"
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
                :aria-expanded="expandedReviews.has(reviewFor(item.key)!.reviewerId)"
                :aria-label="`${t('review.row')} ${item.label}`"
                :title="reviewLabel(item.key)"
                @click="toggleReview(item.key)"
              >
                <template #leading><ScanSearchIcon /></template>
                {{ reviewFor(item.key)!.rounds }}
              </DouButton>
              <PullRequestTag
                v-if="threadFor(item.key)?.pullRequest"
                :thread="threadFor(item.key)"
              />
            </span>
          </span>
        </template>
      </DouMenu>
    </section>
  </div>
  <DouEmpty v-else size="sm" :description="t('threads.empty')" />
</template>

<style scoped>
.thread-loading {
  display: grid;
  place-items: center;
  padding: 24px 0;
}

.thread-list {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.thread-group {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 2px;
}

/* The group's name is a small button the size of its text, quieter than the threads. */
.group-toggle {
  --dou-button-fg: var(--dou-color-text-tertiary);
}

/* Rows grow for the activity line. */
.thread-menu {
  align-self: stretch;
  --dou-menu-item-height: auto;
  --dou-menu-actions-top: 5px;
}

.thread-menu:not(.thread-menu-compact) :deep(.dou-menu__entry:has(> .dou-menu__item .row-nested)) {
  --dou-menu-actions-top: 2px;
}

/* Use the action column for the time and the independently focusable PR link. */
.thread-menu-compact {
  --thread-row-padding: 8px;
  --thread-status-height: 24px;
  --dou-menu-actions-height: calc(100% - 2 * var(--thread-row-padding));
  --dou-menu-actions-top: var(--thread-row-padding);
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
/* Stack two controls to keep the label column wide enough in a split. */
.thread-menu:not(.thread-menu-compact) .thread-actions:has(.review-toggle):has(a) {
  flex-direction: column-reverse;
  gap: 0;
  align-items: flex-end;
}
.thread-menu-compact .thread-end {
  display: grid;
  grid-template-rows: 1fr var(--thread-status-height);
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

.more {
  padding: 6px 0 6px 24px;
}
</style>
