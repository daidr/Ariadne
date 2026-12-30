<script setup lang="ts">
import type { ThreadView } from '@ariadne/core'
import {
  DouBadge,
  DouButton,
  DouEmpty,
  DouMenu,
  DouSpinner,
  DouText,
  type MenuOption,
} from 'dou-ui'
import { ChevronDownIcon, ChevronRightIcon } from '@dou-ui/icons'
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
import { openGroups } from './thread-list'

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
        ...(reviewer ? [{ key: reviewer.id, label: reviewer.title }] : []),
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
        {{ t(`threads.group.${group}`) }} <DouBadge :value="String(list.length)" tone="neutral" />
        <template #trailing>
          <ChevronDownIcon v-if="isOpen(group)" />
          <ChevronRightIcon v-else />
        </template>
      </DouButton>
      <DouMenu
        v-if="isOpen(group)"
        :id="`thread-group-${group}`"
        class="thread-menu"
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
            v-else-if="byId.get(String(item.key))"
            :thread="byId.get(String(item.key))!"
            :nested="nested(byId.get(String(item.key))!)"
            class="thread-drag"
            @pointerdown="(event: PointerEvent) => dragThread(event, String(item.key))"
          />
        </template>
        <template #actions="{ item }">
          <PullRequestTag
            v-if="byId.get(String(item.key))?.pullRequest"
            :thread="byId.get(String(item.key))"
          />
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

.thread-menu :deep(.dou-menu__entry:has(> .dou-menu__item .row-nested)) {
  --dou-menu-actions-top: 2px;
}

/* A row can be dragged onto the side; a swipe still scrolls the list. */
.thread-drag {
  touch-action: pan-y;
}

.more {
  padding: 6px 0 6px 24px;
}
</style>
