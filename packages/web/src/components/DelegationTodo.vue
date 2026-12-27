<script setup lang="ts">
import type { DelegationPlan } from '@ariadne/core'
import { AlertCircleIcon, ClockPauseIcon } from '@dou-ui/icons'
import {
  DouCollapse,
  DouCollapseItem,
  DouChatPlan,
  DouText,
  DouLink,
  DouStatusDot,
  type ChatPlanItem,
} from 'dou-ui'
import { computed } from 'vue'
import { t } from '../i18n'

const props = defineProps<{ groups: DelegationPlan[]; todo: ChatPlanItem[]; live: boolean }>()
const plans = computed(() =>
  props.groups.map((group) => ({
    title: group.title,
    items: group.items.map((step, index): ChatPlanItem => ({
      key: index,
      label: step.title,
      status:
        step.status === 'failed' ? 'error' : step.status === 'current' ? 'running' : step.status,
      description: step.description ?? undefined,
    })),
  })),
)
const current = computed(() =>
  plans.value[0]?.items.find(
    (item) => item.status === 'waiting' || item.status === 'error' || item.status === 'running',
  ),
)
function prNumber(text?: string) {
  return text?.match(/^https:\/\/[^\s]+\/(?:pull|merge_requests)\/(\d+)\/?$/)?.[1]
}
</script>

<template>
  <DouCollapse class="delegation-todo" bordered>
    <DouCollapseItem value="todo">
      <template #title="{ open }">
        <span class="heading">
          <DouText size="sm" weight="medium" truncate
            >{{ plans[0]?.title
            }}<template v-if="plans.length > 1"> +{{ plans.length - 1 }}</template></DouText
          >
          <span class="summary" :aria-hidden="open">
            <span class="current-step">
              <span class="mark" aria-hidden="true">
                <AlertCircleIcon v-if="current?.status === 'error'" class="blocked" />
                <ClockPauseIcon v-else-if="current?.status === 'waiting'" class="waiting" />
                <DouStatusDot v-else />
              </span>
              <DouText size="sm" variant="secondary" truncate>{{ current?.label }}</DouText>
            </span>
          </span>
        </span>
      </template>
      <div class="plans">
        <template v-for="(plan, index) in plans" :key="index">
          <DouText v-if="index" size="sm" weight="medium">{{ plan.title }}</DouText>
          <DouChatPlan :items="plan.items" :live="false" :show-header="false">
            <template #item="{ item }">
              <DouText size="sm" :variant="item.status === 'pending' ? 'tertiary' : 'secondary'">
                {{ item.label }}
                <DouLink v-if="prNumber(item.description)" external :href="item.description"
                  >#{{ prNumber(item.description) }}</DouLink
                >
                <template v-else-if="item.description"> · {{ item.description }}</template>
              </DouText>
            </template>
          </DouChatPlan>
        </template>
        <DouChatPlan v-if="todo.length" :items="todo" :title="t('todo.title')" :live="live" />
      </div>
    </DouCollapseItem>
  </DouCollapse>
</template>

<style scoped>
.delegation-todo {
  pointer-events: auto;
  background: var(--dou-color-bg-surface);
  min-width: 0;
}
.delegation-todo :deep(.dou-collapse__arrow) {
  align-self: flex-start;
  margin-block-start: calc(
    (var(--dou-font-size-sm) * var(--dou-font-line-height) - var(--dou-collapse-arrow-size)) / 2
  );
}
.heading {
  display: grid;
  min-width: 0;
  flex: 1;
}
.summary {
  display: grid;
  grid-template-rows: 1fr;
  transition:
    grid-template-rows 180ms ease,
    opacity 120ms ease;
}
.current-step {
  display: flex;
  align-items: center;
  gap: var(--dou-collapse-gap);
  margin-inline-start: calc(-1 * var(--dou-collapse-indent));
  min-height: 0;
  overflow: hidden;
}
.mark {
  display: inline-flex;
  justify-content: center;
  width: var(--dou-collapse-arrow-size);
  font-size: 14px;
}
.waiting {
  color: var(--dou-color-warning-text);
}
.blocked {
  color: var(--dou-color-danger-text);
}
.summary[aria-hidden='true'] {
  grid-template-rows: 0fr;
  opacity: 0;
}
.plans {
  display: grid;
  gap: 8px;
  max-height: min(38dvh, 340px);
  overflow: auto;
  overscroll-behavior: contain;
  overflow-wrap: anywhere;
}
@media (prefers-reduced-motion: reduce) {
  .summary {
    transition: none;
  }
}
</style>
