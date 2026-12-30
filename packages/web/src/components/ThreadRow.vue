<script setup lang="ts">
import ChangeTotals from './ChangeTotals.vue'
import type { ThreadView } from '@ariadne/core'
import { DouProgress, DouRelativeTime, DouShimmer, DouText, DouTooltip } from 'dou-ui'
import { AlarmClockIcon } from '@dou-ui/icons'
import { computed } from 'vue'
import { dayText, t } from '../i18n'
import { questionOf, statusLine, threadStageLabel } from '../stage'
import { state } from '../store'
import ReviewMark from '../review/ReviewMark.vue'
import { branchChanges } from '../review/merge-offered'
import StageIcon from './StageIcon.vue'
import { unfinishedProgress } from './thread-list'
import { useServerNow } from '../server-clock'

/**
 * One thread in the thread list: its status, title, todos and last word.
 * `nested`: a reviewing thread, under its author's row.
 */
const props = defineProps<{
  thread: ThreadView
  nested?: boolean
  compact?: boolean
  hasReviewer?: boolean
}>()

const line = computed(() =>
  statusLine(props.thread, questionOf(props.thread.id, state.detail?.needsMe)),
)
const title = computed(() => {
  if (!props.nested) return props.thread.title
  return (
    line.value?.text ||
    (props.thread.stage === 'done' ? t('review.ended') : threadStageLabel(props.thread.stage))
  )
})
const changes = computed(() => !props.nested && branchChanges(props.thread))
const now = useServerNow()
const hasActions = computed(() => !!props.thread.pullRequest || props.hasReviewer)
const reminder = computed(() => {
  const aside = props.thread.aside
  return aside && !aside.due ? t('aside.until', { date: dayText(aside.until) }) : ''
})
const unfinished = computed(() => (props.nested ? null : unfinishedProgress(props.thread)))
</script>

<template>
  <span
    class="row"
    :class="{
      'row-nested': nested,
      'row-compact': compact || hasActions || reminder,
      'row-has-actions': hasActions,
    }"
  >
    <span class="row-head">
      <span v-if="!nested" class="row-stage">
        <StageIcon :stage="thread.stage" :pull-request-state="thread.pullRequest?.state" />
      </span>
      <DouText
        truncate
        :title="title"
        class="row-title"
        :size="nested ? 'sm' : undefined"
        :variant="nested ? 'secondary' : undefined"
      >
        {{ title }}
      </DouText>
      <DouText size="sm" variant="tertiary" class="row-time">
        <DouRelativeTime :value="Math.min(thread.activeAt, now)" :now="now" short />
      </DouText>
    </span>
    <span v-if="!nested && (line || unfinished)" class="row-foot">
      <DouText
        v-if="line"
        size="sm"
        :variant="line.live ? 'tertiary' : 'secondary'"
        truncate
        class="row-line"
        :title="line.text"
      >
        <DouShimmer v-if="line.live">{{ line.text }}</DouShimmer>
        <template v-else>{{ line.text }}</template>
      </DouText>
      <DouText v-if="unfinished" size="sm" variant="tertiary" class="row-progress">
        <DouProgress
          type="circle"
          :value="unfinished.done"
          :max="unfinished.total"
          :width="12"
          :stroke-width="2"
          color="var(--dou-color-text-tertiary)"
          :label="t('threads.progress')"
        />
        <span class="row-trim">{{ unfinished.done }}/{{ unfinished.total }}</span>
      </DouText>
    </span>
    <span class="row-meta" :class="{ 'with-reminder': reminder }">
      <DouTooltip v-if="reminder">
        <template #content>
          {{ reminder }}
          <template v-if="thread.aside?.reason"><br />{{ thread.aside.reason }}</template>
        </template>
        <DouText size="sm" variant="tertiary" class="row-mark row-reminder">
          <AlarmClockIcon aria-hidden="true" />
          <DouText truncate variant="tertiary" class="row-trim">{{ reminder }}</DouText>
        </DouText>
      </DouTooltip>
      <span class="row-details">
        <ReviewMark v-if="!hasReviewer" :thread="thread" />
        <ChangeTotals
          v-if="changes"
          :totals="changes"
          :title="`${t('changes.files', { count: changes.files })} +${changes.added} −${changes.removed}`"
          :thread-id="thread.id"
          class="row-mark row-trim"
        />
      </span>
    </span>
  </span>
</template>

<style scoped>
.row {
  display: flex;
  flex: 1;
  flex-direction: column;
  gap: 3px;
  min-width: 0;
  line-height: normal;
}

.row-head,
.row-foot,
.row-meta.with-reminder,
.row-details {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.row-head {
  line-height: 20px;
}

.row-title,
.row-line {
  flex: 1;
  min-width: 0;
}

.row-time,
.row-mark,
.row-progress {
  flex: none;
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
}

.row-mark,
.row-progress {
  display: inline-flex;
  align-items: center;
  gap: 3px;
}

.row-trim {
  text-box: trim-both cap alphabetic;
}

.row-stage {
  display: flex;
  flex: none;
}

.row-foot,
.row-meta.with-reminder,
.row-details {
  padding-inline-start: 24px;
}

.row-foot {
  justify-content: flex-end;
  min-height: 18px;
  line-height: 18px;
}

/* Let the date take its own line when it cannot fit beside the totals and actions. */
.row-meta:not(.with-reminder) {
  display: contents;
}
.row-meta.with-reminder {
  flex-wrap: wrap;
  row-gap: 3px;
}
.row-reminder {
  min-height: 18px;
  max-width: 100%;
}
.with-reminder .row-details {
  max-width: 100%;
  padding-inline-start: 0;
}

/* Only this line shares its space with the review toggle and PR link. */
.row-details {
  padding-inline-end: var(--dou-menu-actions-space);
  min-height: var(--thread-status-height);
  flex-wrap: wrap;
  row-gap: 4px;
}

.row:not(.row-has-actions) .row-details:empty {
  display: none;
}

/* Keep the desktop list dense when there are no independent actions. */
@container thread-menu (min-width: 321px) {
  .row:not(.row-compact) {
    display: grid;
    grid-template-columns: 16px minmax(0, 1fr) auto auto auto;
    align-items: center;
    gap: 0;
  }
  .row:not(.row-compact) .row-head,
  .row:not(.row-compact) .row-foot {
    display: contents;
  }
  .row:not(.row-compact) .row-title {
    grid-area: 1 / 2;
    margin-inline-start: 8px;
  }
  .row-nested:not(.row-compact) .row-title {
    grid-column: 1 / 3;
    margin-inline-start: 0;
  }
  .row:not(.row-compact) .row-details {
    grid-area: 1 / 3;
    padding-inline-start: 8px;
    min-height: 20px;
  }
  .row:not(.row-compact) .row-progress {
    grid-area: 1 / 4;
    margin-inline-start: 8px;
  }
  .row:not(.row-compact) .row-time {
    grid-area: 1 / 5;
    margin-inline-start: 8px;
  }
  .row:not(.row-compact) .row-line {
    grid-area: 2 / 2 / 3 / -1;
    margin: 3px 0 0 8px;
    line-height: 18px;
  }
}

@container thread-menu (max-width: 240px) {
  .row-meta.with-reminder,
  .row-details {
    padding-inline-start: 0;
  }
  .row-details .change-totals {
    gap: 0;
    font-size: 12px;
  }
}

/* Never clip a long count to a different number. The title retains both totals. */
.row-details .change-totals {
  max-width: 100%;
}
.row-details :deep(.totals-added),
.row-details :deep(.totals-removed) {
  min-width: 0;
  overflow-x: clip;
  text-overflow: ellipsis;
}
</style>
