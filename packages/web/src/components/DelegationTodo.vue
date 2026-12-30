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

const props = defineProps<{ group: DelegationPlan }>()
const expanded = defineModel<string[]>()
const items = computed(() =>
  props.group.items.map((step, index): ChatPlanItem => ({
    key: index,
    label: step.title,
    status:
      step.status === 'failed' ? 'error' : step.status === 'current' ? 'running' : step.status,
    description: step.description ?? undefined,
  })),
)
const current = computed(() =>
  items.value.find(
    (item) => item.status === 'waiting' || item.status === 'error' || item.status === 'running',
  ),
)
function prNumber(text?: string) {
  return text?.match(/^https:\/\/[^\s]+\/(?:pull|merge_requests)\/(\d+)\/?$/)?.[1]
}
</script>

<template>
  <DouCollapse v-model="expanded" class="delegation-todo">
    <DouCollapseItem :value="group.id">
      <template #title="{ open }">
        <span class="heading">
          <DouText size="sm" weight="medium" :truncate="!open">{{ group.title }}</DouText>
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
      <DouChatPlan
        class="steps"
        :items="items"
        :title="group.title ?? undefined"
        :live="false"
        :show-header="false"
      >
        <template #item="{ item }">
          <DouText size="sm" :variant="item.status === 'pending' ? 'tertiary' : 'secondary'">
            {{ item.label }}
            <DouLink v-if="prNumber(item.description)" external :href="item.description"
              >#{{ prNumber(item.description) }}</DouLink
            >
            <span v-else-if="item.description" class="step-description">{{
              item.description
            }}</span>
          </DouText>
        </template>
      </DouChatPlan>
    </DouCollapseItem>
  </DouCollapse>
</template>

<style scoped>
.delegation-todo {
  --dou-collapse-header-padding-y: 0px;
  --dou-collapse-border: transparent;
}
.delegation-todo :deep(.dou-collapse__content) {
  padding-bottom: 0;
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
.step-description {
  margin-inline-start: 6px;
}
.steps {
  margin: 4px 0 0 calc(-1 * var(--dou-collapse-gap));
  border: none;
  background: var(--dou-color-bg-muted);
}
.steps :deep(.dou-chat-plan__list) {
  padding: 6px var(--dou-collapse-gap);
}
.steps :deep(.dou-chat-plan__item) {
  padding-block: 0;
}
@media (prefers-reduced-motion: reduce) {
  .summary {
    transition: none;
  }
}
</style>
