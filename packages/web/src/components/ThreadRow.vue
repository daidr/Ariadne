<script setup lang="ts">
import ChangeTotals from './ChangeTotals.vue'
import type { ThreadView } from '@ariadne/core'
import { DouShimmer, DouText, DouTooltip } from 'dou-ui'
import { AlarmClockIcon, CornerDownRightIcon } from '@dou-ui/icons'
import { computed } from 'vue'
import { dayText, t } from '../i18n'
import { questionOf, statusLine, threadStageLabel } from '../stage'
import { state } from '../store'
import ReviewMark from '../review/ReviewMark.vue'
import { branchChanges } from '../review/merge-offered'
import StageIcon from './StageIcon.vue'
import { unfinishedProgress } from './thread-list'
import ThreadIndicators from './ThreadIndicators.vue'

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
const endColumn = computed(() => !!props.thread.pullRequest || props.hasReviewer)
// The action slot reserves space across the full row, including beside the title.
const titleLines = computed(() => {
  if (props.nested) return 2
  if (props.compact) return 3
  return endColumn.value ? 2 : true
})
const unfinished = computed(() => !props.nested && unfinishedProgress(props.thread))
</script>

<template>
  <span
    class="row"
    :class="{
      'row-nested': nested,
      'row-compact': compact || endColumn,
      'row-pair': !compact && hasReviewer && thread.pullRequest,
    }"
  >
    <span class="row-head">
      <span class="row-stage">
        <DouText v-if="nested" variant="tertiary" class="row-reviewed" aria-hidden="true">
          <CornerDownRightIcon />
        </DouText>
        <StageIcon v-else :stage="thread.stage" :pull-request-state="thread.pullRequest?.state" />
      </span>
      <DouText
        :truncate="titleLines"
        :title="title"
        class="row-title"
        :class="{ 'row-trim': titleLines === true }"
        :size="nested ? 'sm' : undefined"
        :variant="nested ? 'secondary' : undefined"
      >
        {{ title }}
      </DouText>
      <span class="row-meta">
        <span class="row-details" :class="{ 'row-has-actions': endColumn }">
          <ReviewMark v-if="!hasReviewer" :thread="thread" />
          <ChangeTotals
            v-if="branchChanges(thread) && !nested"
            :totals="branchChanges(thread)!"
            :thread-id="thread.id"
            class="row-mark row-trim"
          />
          <DouTooltip
            v-if="thread.aside && !thread.aside.due"
            :content="thread.aside.reason || undefined"
          >
            <DouText size="sm" variant="tertiary" class="row-mark">
              <AlarmClockIcon aria-hidden="true" />
              <span class="row-trim">{{
                t('aside.until', { date: dayText(thread.aside.until) })
              }}</span>
            </DouText>
          </DouTooltip>
        </span>
        <ThreadIndicators v-if="!endColumn" :thread="thread" :nested="nested" :compact="compact" />
      </span>
    </span>
    <span v-if="!nested && (line || (endColumn && unfinished))" class="row-foot">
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
    </span>
  </span>
</template>

<style scoped>
.row {
  container-type: inline-size;
  display: flex;
  flex: 1;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
  padding: 7px 0;
  line-height: normal;
  white-space: normal;
}

/* Trimmed text is 2px shorter; the padding makes it up, so rows stay the same height. */
@supports (text-box: trim-both cap alphabetic) {
  .row {
    padding-block: 8px;
  }
}

/* A reviewing thread sits under its author, past the author's status icon. */
.row-nested {
  padding-block: 4px;
  padding-inline-start: 24px;
}

@supports (text-box: trim-both cap alphabetic) {
  .row-nested {
    padding-block: 5px;
  }
}

.row-head {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  min-height: 18px;
}

/*
 * The status icon centres on the text's box, and CJK and system fonts sit their glyphs
 * low in it, so the icon looked high. Trimmed to cap height and baseline, the box is
 * the letters themselves, as dou-ui does for its own icon and label pairs.
 */
.row-trim {
  text-box: trim-both cap alphabetic;
}

.row-reviewed {
  display: inline-flex;
  flex: none;
  align-items: center;
  justify-content: center;
  width: 16px;
  height: 16px;
  font-size: 16px;
}

.row-title {
  flex: 1;
  min-width: 0;
}

.row-nested .row-title {
  line-height: 20px;
}
.row-nested:not(.row-compact) .row-head {
  align-items: flex-start;
}
.row-nested:not(.row-compact) .row-meta {
  min-height: 20px;
}
.row-nested:not(.row-compact) .row-reviewed {
  margin-top: 2px;
}

.row-meta {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px 8px;
  min-width: 0;
  max-width: 62%;
  justify-content: flex-end;
}

.row-stage,
.row-details {
  display: contents;
}

/* A dock split can leave less than 180px for a row, even on desktop. */
@container (max-width: 300px) {
  .row:not(.row-nested, .row-compact) .row-head {
    display: grid;
    grid-template-columns: 16px minmax(0, 1fr);
    row-gap: 4px;
  }

  .row:not(.row-nested, .row-compact) .row-meta {
    grid-column: 2;
    max-width: none;
    min-height: 18px;
    justify-content: flex-start;
  }

  .row-meta :deep(.row-time) {
    margin-inline-start: auto;
  }
}

.row-mark {
  display: inline-flex;
  flex: none;
  align-items: center;
  gap: 3px;
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
}

/* The activity line starts under the title, past the status icon. */
.row-foot {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  min-height: 18px;
  padding-inline-start: 24px;
  line-height: 18px;
}

.row-line {
  flex: 1;
  min-width: 0;
}

/* The action slot shares the last line with review and change totals. */
.row-compact {
  display: grid;
  grid-template-columns: 16px minmax(0, 1fr) auto;
  grid-template-areas:
    'stage title time'
    '. activity progress'
    '. details details';
  align-items: center;
  gap: 0 8px;
  padding-block: var(--thread-row-padding);
}

.row-compact.row-nested:not(:has(.row-has-actions)) {
  padding-block: 5px;
}

.row-compact .row-head,
.row-compact .row-meta {
  display: contents;
}

.row-compact .row-title {
  grid-area: title;
  line-height: 20px;
  text-wrap: pretty;
}

.row-compact:not(:has(.row-time)) .row-title {
  grid-column-end: -1;
}

.row-compact :deep(.row-time) {
  grid-area: time;
  justify-self: end;
  align-self: start;
}

.row-compact .row-foot {
  grid-area: activity;
  grid-column-end: -1;
  padding-inline-start: 0;
  margin-top: 3px;
}

.row-compact:has(.row-progress) .row-foot {
  grid-column-end: 3;
}

.row-compact :deep(.row-progress) {
  grid-area: progress;
  justify-self: end;
  min-height: 18px;
  margin-top: 3px;
}

.row-compact .row-stage {
  grid-area: stage;
  align-self: start;
  display: flex;
  margin-top: 2px;
}

.row-compact .row-details {
  grid-area: details;
  display: flex;
  flex-wrap: wrap;
  gap: 4px 8px;
  align-items: center;
  min-height: var(--thread-status-height);
  margin-top: 3px;
}

.row-compact .row-details:empty:not(.row-has-actions) {
  display: none;
}

@container thread-menu (max-width: 300px) {
  .row-pair .row-details {
    min-height: calc(2 * var(--thread-status-height));
  }
  .row-details .row-mark {
    flex-wrap: wrap;
    max-width: 100%;
  }
  .row-details .change-totals {
    column-gap: 7px;
  }
  .row-details :deep(.totals-removed) {
    margin-inline-start: 0;
  }
}
</style>
