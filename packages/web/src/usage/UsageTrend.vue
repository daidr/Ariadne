<script setup lang="ts">
import { computed, ref } from 'vue'
import {
  DouButton,
  DouCard,
  DouDrawer,
  DouDropdown,
  DouDropdownItem,
  DouGrid,
  DouGridItem,
  DouSegmentedControl,
  DouSelect,
  DouSpace,
  DouText,
  DouTooltip,
} from 'dou-ui'
import {
  DouChart,
  DouChartAxis,
  DouChartBar,
  DouChartLine,
  DouChartMarker,
  DouChartTooltip,
} from '@dou-ui/chart'
import '@dou-ui/chart/style.css'
import { ChevronDownIcon, ChevronRightIcon } from '@dou-ui/icons'
import { t, locale } from '../i18n'
import {
  cache,
  cost,
  formatValue,
  metricText,
  incomplete,
  elapsed,
  metricName,
  originals,
  periodLabel,
  priced,
  timeLabel,
  timing,
  valueOf,
  type Display,
} from './format'
import type { Metric, Report, UsageState, TraceTarget } from './report'
import AnalysisBreakdown from './AnalysisBreakdown.vue'
const props = defineProps<{
  data: Report
  view: UsageState
  display: Display
  bounds: number[]
  narrow: boolean
  compact: boolean
}>()
const emit = defineEmits<{
  trace: [target: TraceTarget]
  metric: [metric: Metric]
  date: [index?: number]
  currency: [unit: 'USD' | 'CNY']
}>()
const sheet = ref(false)
const time = computed(() => timing(props.display.metric))
const metrics = computed(() =>
  (['tokens', ...(props.display.fees ? ['cost' as const] : []), 'latency', 'tools'] as const).map(
    (value) => ({ value, label: metricName(value) }),
  ),
)
const rows = computed(() => {
  const labels = new Set<string>()
  return props.data.buckets.map((s, i) => {
    const at = props.bounds[i]!
    let label = periodLabel(at, props.view.days === 1)
    if (labels.has(label))
      label +=
        ' ' +
        new Intl.DateTimeFormat(locale.value, { timeZoneName: 'shortOffset' })
          .formatToParts(at)
          .find((p) => p.type === 'timeZoneName')?.value
    labels.add(label)
    return { label, value: valueOf(s, props.display), text: metricText(s, props.display) }
  })
})
const highlighted = computed(() => {
  if (props.view.selected !== undefined) return props.view.selected
  const max = Math.max(...rows.value.map((row) => row.value ?? 0))
  return rows.value.findIndex((row) => row.value === max)
})
const hasValues = computed(() =>
  rows.value.some((row, i) => props.data.buckets[i]!.count > 0 && row.value !== null),
)
const partial = computed(
  () => props.display.metric === 'tokens' && props.data.buckets.some(incomplete),
)
const chooseUnit = computed(
  () =>
    props.display.metric === 'cost' &&
    !props.display.rate &&
    props.data.buckets.some((s) => s.usdCount) &&
    props.data.buckets.some((s) => s.cnyCount),
)
const selectedLabel = computed(() => timeLabel(props.view, props.bounds))
const format = (v: number | null) => formatValue(v, props.display)
function select(index: number) {
  if (index >= 0) emit('date', props.view.selected === index ? undefined : index)
}
function trace(target: TraceTarget) {
  sheet.value = false
  emit('trace', target)
}
</script>
<template>
  <DouGrid :cols="narrow ? 1 : 3" :gap="16">
    <DouGridItem :span="narrow ? 1 : 2" class="trend">
      <DouCard padding="none" class="fill">
        <div class="trend-body">
          <div class="metrics">
            <div class="period">
              <DouDropdown placement="bottom-start" :aria-label="t('insights.period')">
                <DouButton
                  size="sm"
                  variant="ghost"
                  :tone="view.selected === undefined ? 'neutral' : 'primary'"
                  >{{ selectedLabel }}<template #trailing><ChevronDownIcon /></template
                ></DouButton>
                <template #menu>
                  <DouDropdownItem :checked="view.selected === undefined" @click="emit('date')">{{
                    t('insights.allDates')
                  }}</DouDropdownItem>
                  <DouDropdownItem
                    v-for="(row, i) in rows"
                    :key="row.label"
                    :checked="view.selected === i"
                    @click="select(i)"
                    >{{ row.label }}<template #suffix>{{ row.text }}</template></DouDropdownItem
                  >
                </template>
              </DouDropdown>
              <slot name="actions" />
            </div>
            <DouSelect
              v-if="compact && locale === 'en'"
              size="sm"
              :aria-label="t('insights.metric')"
              :model-value="display.metric"
              :options="metrics"
              class="metric-select"
              @change="emit('metric', $event as Metric)"
            />
            <DouSegmentedControl
              v-else
              :model-value="display.metric"
              :block="narrow && !display.fees"
              :options="metrics"
              size="sm"
              :aria-label="t('insights.metric')"
              @change="emit('metric', $event as Metric)"
            />
          </div>
          <div class="total">
            <span class="amount"
              >{{ metricText(data.summary, display)
              }}<span v-if="display.metric === 'tokens'" class="unit"> Token</span></span
            >
            <DouText v-if="time" variant="secondary" size="sm"
              >{{ t('insights.median') }} · {{ data.summary.samples }} /
              {{ data.summary.count }}</DouText
            >
            <DouTooltip
              v-else-if="display.metric === 'tokens' && display.fees && data.summary.count"
              :content="originals(data.summary)"
            >
              <DouText variant="secondary" size="sm"
                >{{ t('usage.cost') }} {{ cost(data.summary, display)
                }}<template v-if="priced(data.summary) < data.summary.count">
                  · {{ t('insights.priced') }} {{ priced(data.summary) }}/{{
                    data.summary.count
                  }}</template
                ></DouText
              >
            </DouTooltip>
            <DouSegmentedControl
              v-if="chooseUnit"
              :options="['USD', 'CNY']"
              :model-value="display.currency"
              size="sm"
              :aria-label="t('insights.currency')"
              @change="emit('currency', $event as 'USD' | 'CNY')"
            />
          </div>
          <DouChart
            v-if="hasValues"
            :data="rows"
            x="label"
            :height="narrow ? 166 : 210"
            :legend="false"
            :aria-label="metricName(display.metric)"
            @select="select(rows.findIndex((row) => row.label === $event.x))"
          >
            <DouChartAxis for="x" type="category" :ticks="narrow ? 5 : 8" />
            <DouChartAxis for="y" :format="format" :ticks="4" />
            <DouChartLine v-if="time" y="value" :name="t('insights.median')" dots :smooth="false" />
            <DouChartBar
              v-else
              y="value"
              :name="metricName(display.metric)"
              :color="
                (_, index) =>
                  index === highlighted
                    ? 'var(--dou-color-primary)'
                    : 'color-mix(in oklab, var(--dou-color-primary) 54%, var(--dou-color-bg-surface))'
              "
              :labels="!compact && rows.length <= 7 ? ({ index }) => rows[index]?.text : false"
              :radius="5"
            />
            <DouChartMarker
              v-if="time && view.selected !== undefined && rows[view.selected]"
              :x="rows[view.selected]!.label"
              tone="primary"
            />
            <DouChartTooltip v-if="partial" v-slot="{ title, items }">
              {{ title }} · {{ items[0]?.row?.text }} Token
            </DouChartTooltip>
            <DouChartTooltip v-else />
          </DouChart>
          <div v-else class="missing">
            <DouText variant="secondary">{{
              time
                ? t('insights.noTime')
                : display.metric === 'cost'
                  ? t('insights.unpriced')
                  : t('insights.noUsage')
            }}</DouText>
          </div>
          <DouSpace v-if="narrow" align="center" justify="between" block>
            <DouButton
              v-if="time && data.summary.samples && data.summary.trace"
              variant="ghost"
              size="sm"
              @click="trace(data.summary.trace)"
              >{{ t('insights.longest') }} {{ elapsed(data.summary.longestMs) }} ·
              {{ t('trace.open') }}</DouButton
            >
            <DouText v-else size="sm" variant="secondary">{{
              time
                ? t('insights.noTime')
                : `${t('usage.hitRate')} ${cache(data.summary)} · ${t('insights.compactCount', { n: data.summary.compactions })}`
            }}</DouText>
            <DouButton size="sm" variant="ghost" @click="sheet = true"
              >{{ t('insights.breakdown') }}<template #trailing><ChevronRightIcon /></template
            ></DouButton>
          </DouSpace>
        </div>
      </DouCard>
    </DouGridItem>
    <DouCard v-if="!narrow" class="trend"
      ><AnalysisBreakdown :stats="data.summary" :display="display" @trace="trace"
    /></DouCard>
  </DouGrid>
  <DouDrawer
    v-if="narrow"
    v-model:open="sheet"
    placement="bottom"
    swipeable
    :title="selectedLabel"
    size="65%"
    ><AnalysisBreakdown :stats="data.summary" :display="display" @trace="trace"
  /></DouDrawer>
</template>
<style scoped>
.trend {
  min-width: 0;
}
.fill {
  height: 100%;
}
.trend-body {
  padding: 18px 22px 10px;
  display: flex;
  flex-direction: column;
  gap: 8px;
  min-width: 0;
}
.metrics,
.total {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  flex-wrap: wrap;
}
.metric-select {
  max-width: 145px;
}
.total {
  justify-content: flex-start;
  align-items: baseline;
  gap: 6px 16px;
}
.amount {
  color: var(--dou-color-text);
  font-size: 32px;
  line-height: 1.35;
  letter-spacing: -0.02em;
  overflow-wrap: anywhere;
  font-variant-numeric: tabular-nums;
}
.unit {
  font-size: 18px;
  color: var(--dou-color-text-secondary);
}
.missing {
  min-height: 160px;
  display: grid;
  place-items: center;
}
@media (width < 768px) {
  .trend-body {
    padding: 12px;
  }
  .metrics {
    flex-direction: column-reverse;
    align-items: stretch;
  }
  .period {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 4px;
  }
  .amount {
    font-size: 28px;
  }
  .unit {
    font-size: 15px;
  }
  .total {
    justify-content: space-between;
  }
  .metric-select {
    max-width: none;
  }
}
</style>
