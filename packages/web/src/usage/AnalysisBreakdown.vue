<script setup lang="ts">
import { computed } from 'vue'
import {
  DouButton,
  DouDescriptions,
  DouDescriptionsItem,
  DouDivider,
  DouProgressGroup,
  DouSpace,
  DouText,
} from 'dou-ui'
import { ArrowRightIcon } from '@dou-ui/icons'
import { money } from '../cost'
import { count, t } from '../i18n'
import UsageBreakdown from '../components/UsageBreakdown.vue'
import {
  cache,
  cost,
  metricName,
  elapsed,
  priced,
  timing,
  incomplete,
  type Display,
} from './format'
import type { Stats, TraceTarget } from './report'
const props = defineProps<{ stats: Stats; display: Display }>()
const emit = defineEmits<{ trace: [target: TraceTarget] }>()
const title = computed(() =>
  props.display.metric === 'tokens'
    ? t('insights.tokenBreakdown')
    : props.display.metric === 'cost'
      ? t('insights.costBreakdown')
      : metricName(props.display.metric),
)
</script>
<template>
  <section class="breakdown">
    <DouText weight="bold">{{ title }}</DouText>
    <template v-if="timing(display.metric)">
      <DouDescriptions :columns="1">
        <DouDescriptionsItem :label="t('insights.calls')">{{ stats.count }}</DouDescriptionsItem>
        <DouDescriptionsItem :label="t('insights.samples')"
          >{{ stats.samples }} / {{ stats.count }}</DouDescriptionsItem
        >
        <DouDescriptionsItem v-if="display.metric === 'tools'" :label="t('insights.errors')">{{
          stats.errors
        }}</DouDescriptionsItem>
        <DouDescriptionsItem :label="t('insights.median')">{{
          stats.samples ? elapsed(stats.medianMs) : '—'
        }}</DouDescriptionsItem>
        <DouDescriptionsItem :label="t('insights.longest')">{{
          stats.samples ? elapsed(stats.longestMs) : '—'
        }}</DouDescriptionsItem>
      </DouDescriptions>
      <DouButton
        v-if="stats.samples && stats.trace"
        size="sm"
        variant="outline"
        @click="emit('trace', stats.trace)"
        >{{ stats.trace.tool || t('insights.longest') }} {{ elapsed(stats.longestMs) }} ·
        {{ t('trace.open') }}<template #trailing><ArrowRightIcon /></template
      ></DouButton>
    </template>
    <template v-else>
      <template v-if="display.metric === 'cost'">
        <DouDescriptions :columns="1">
          <DouDescriptionsItem v-if="stats.usdCount" label="USD">{{
            money(stats.usd, 'USD')
          }}</DouDescriptionsItem>
          <DouDescriptionsItem v-if="stats.cnyCount" label="CNY">{{
            money(stats.cny, 'CNY')
          }}</DouDescriptionsItem>
          <DouDescriptionsItem v-if="display.rate" :label="t('insights.rate')">{{
            t('insights.rateValue', { rate: display.rate })
          }}</DouDescriptionsItem>
          <DouDescriptionsItem v-if="display.rate" :label="t('insights.cost')">{{
            cost(stats, display)
          }}</DouDescriptionsItem>
          <DouDescriptionsItem :label="t('insights.priced')"
            >{{ priced(stats) }} / {{ stats.count }}</DouDescriptionsItem
          >
        </DouDescriptions>
      </template>
      <UsageBreakdown
        v-else-if="!stats.missingCache"
        :input-label="t('insights.fresh')"
        :usage="{ ...stats, cost: { USD: stats.usd, CNY: stats.cny } }"
      />
      <DouProgressGroup
        v-else
        :items="[
          { label: t('usage.input'), value: stats.input, tone: 'primary' },
          { label: t('usage.output'), value: stats.output, tone: 'danger' },
        ]"
        :label="title"
        :format="count"
        legend
        legend-direction="vertical"
      />
      <DouDivider class="divider" />
      <DouSpace
        v-for="entry in [
          ...(incomplete(stats)
            ? [
                {
                  label: t('insights.reported'),
                  value: `${stats.count - incomplete(stats)} / ${stats.count}`,
                },
              ]
            : []),
          { label: t('usage.hitRate'), value: cache(stats) },
          {
            label: t('insights.compactions'),
            value: t('insights.times', { n: stats.compactions }),
          },
          ...(stats.failedAttempts
            ? [
                {
                  label: t('insights.failedAttempts'),
                  value: t('insights.times', { n: stats.failedAttempts }),
                },
              ]
            : []),
          ...(stats.failedTurns
            ? [
                {
                  label: t('insights.failedTurns'),
                  value: t('insights.times', { n: stats.failedTurns }),
                },
              ]
            : []),
          ...(stats.retries
            ? [{ label: t('insights.retries'), value: t('insights.times', { n: stats.retries }) }]
            : []),
        ]"
        :key="entry.label"
        align="center"
        justify="between"
        block
      >
        <DouText variant="secondary" size="sm">{{ entry.label }}</DouText
        ><DouText weight="medium">{{ entry.value }}</DouText>
      </DouSpace>
    </template>
  </section>
</template>
<style scoped>
.divider {
  margin-block: 4px;
}
.breakdown {
  display: flex;
  flex-direction: column;
  gap: 14px;
  min-width: 0;
  font-variant-numeric: tabular-nums;
}
</style>
