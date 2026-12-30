<script setup lang="ts">
import type { ThreadView } from '@ariadne/core'
import { DouButton, DouEmpty, DouSpinner, DouText } from 'dou-ui'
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
import ThreadMenu from './ThreadMenu.vue'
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
const expandedReviews = ref(new Set<string>())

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
function itemsOf(group: ThreadGroup, list: ThreadView[]) {
  const shown = showingAll.value.has(group) ? list : list.slice(0, LIMIT)
  return [
    ...shown.map((thread) => ({ key: thread.id, label: thread.title })),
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
      <ThreadMenu
        v-if="isOpen(group)"
        :id="`thread-group-${group}`"
        v-model:expanded="expandedReviews"
        :compact="compact"
        :aria-label="t(`threads.group.${group}`)"
        :model-value="activeThreadId ?? undefined"
        :items="items"
        :drag="dragThread"
        @select="select"
      >
        <template #other="{ item }">
          <DouText size="sm" variant="tertiary" class="more">{{ item.label }}</DouText>
        </template>
      </ThreadMenu>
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

.more {
  padding-inline-start: 24px;
}
</style>
