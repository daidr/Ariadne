<script setup lang="ts">
import type { ThreadView } from '@ariadne/core'
import { computed } from 'vue'
import { t } from '../i18n'
import { unfinishedProgress } from './thread-list'
import { DouProgress, DouRelativeTime, DouText } from 'dou-ui'
import { useServerNow } from '../server-clock'

const props = defineProps<{ thread: ThreadView; compact?: boolean; nested?: boolean }>()
const unfinished = computed(() => unfinishedProgress(props.thread))
const now = useServerNow()
</script>

<template>
  <DouText v-if="unfinished && !nested" size="sm" variant="tertiary" class="row-progress">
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

  <DouText size="sm" variant="tertiary" class="row-time" :class="{ 'time-compact': compact }">
    <DouRelativeTime :value="Math.min(thread.activeAt, now)" :now="now" short />
  </DouText>
</template>

<style scoped>
.row-progress {
  display: inline-flex;
  flex: none;
  align-items: center;
  gap: 3px;
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
}
.row-trim {
  text-box: trim-both cap alphabetic;
}
.row-time {
  flex: none;
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
  text-box: trim-both cap alphabetic;
}

.time-compact {
  display: flex;
  align-items: center;
  min-height: 20px;
  line-height: normal;
}
</style>
