<script setup lang="ts">
import { computed, nextTick, onMounted, useTemplateRef, watch } from 'vue'
import {
  DouButton,
  DouLink,
  DouPagination,
  DouProgress,
  DouSpace,
  DouTable,
  DouTag,
  DouText,
  type TableColumn,
  type TableSort,
} from 'dou-ui'
import { ChevronRightIcon } from '@dou-ui/icons'
import { clockText, t } from '../i18n'
import { state } from '../store'
import {
  cache,
  cost,
  metricText,
  elapsed,
  tokenText,
  groupName,
  originals,
  timing,
  tokens,
  turnWarning,
  valueOf,
  type Display,
} from './format'
import type { Group, UsageRow, UsageList } from './report'
const props = defineProps<{
  data: UsageRow[]
  group: Group | 'turn'
  display: Display
  compact: boolean
  scope: string
  list: UsageList
}>()
const emit = defineEmits<{ open: [row: UsageRow]; list: [value: UsageList] }>()
const time = computed(() => timing(props.display.metric))
const turns = computed(() => props.group === 'turn')
const projects = computed(() => new Map(state.projects.map((p) => [p.id, p.name])))
const table = useTemplateRef<{ scrollToRow: (key: string) => void }>('table')
const sort = computed<TableSort | null>({
  get: (): TableSort | null =>
    props.list.sort === undefined ? { key: 'primary', order: 'desc' } : props.list.sort,
  set: (value) => emit('list', { sort: value, page: 1 }),
})
const page = computed({
  get: () => props.list.page,
  set: (value) => emit('list', { ...props.list, page: value, selected: undefined }),
})
const total = computed(() =>
  time.value
    ? 0
    : props.data.reduce((sum, row) => sum + (valueOf(row.stats, props.display) ?? 0), 0),
)
// The trend currency covers all dates. This secondary column instead
// shows each row in its original currency unless a conversion was requested.
const costCurrency = computed(() => {
  if (props.display.rate) return props.display.currency
  const usd = props.data.some((g) => g.stats.usdCount)
  const cny = props.data.some((g) => g.stats.cnyCount)
  if (usd === cny) return null
  return usd ? 'USD' : 'CNY'
})
const size = 20
const columns = computed<TableColumn<UsageRow>[]>(() => {
  const cols: TableColumn<UsageRow>[] = [
    {
      key: 'name',
      title: props.group === 'turn' ? t('insights.turnLabel') : groupName(props.group),
    },
  ]
  const add = (key: string, title: string, width: number, sortable = true) =>
    cols.push({ key, title, width, sortable, align: 'end' })
  if (!props.compact && time.value) add('count', t('insights.calls'), 118)
  if (!props.compact && props.display.metric === 'tools') add('errors', t('insights.errors'), 96)
  if (!props.compact && time.value) add('longest', t('insights.longest'), 118)
  if (!props.compact && !time.value && props.display.metric === 'cost') add('tokens', 'Token', 110)
  add(
    'primary',
    time.value ? t('insights.median') : props.display.metric === 'cost' ? t('usage.cost') : 'Token',
    props.compact ? 110 : time.value ? 142 : 178,
  )
  if (!props.compact && !time.value) {
    if (props.display.metric === 'tokens' && props.display.fees)
      add('cost', t('usage.cost'), 160, costCurrency.value !== null)
    add('cache', t('usage.hitRate'), 128)
    add('compactions', t('insights.compression'), 98)
  }
  add('action', '', turns.value ? 66 : 34, false)
  return cols
})
function rowTitle(row: UsageRow) {
  switch (props.group) {
    case 'project':
      return projects.value.get(row.key) ?? row.key
    case 'model':
      return row.key || t('insights.unknown')
    case 'tool':
      return row.key || '—'
    case 'turn':
      return row.turn ? t('insights.turn', { n: row.turn }) : t('insights.noTurn')
    default:
      return row.title || t('coordinator.title')
  }
}
function subtitle(row: UsageRow) {
  if (turns.value) return clockText(row.at)
  if (props.group !== 'conversation') return ''
  const model = row.model || t('insights.unknown')
  return [
    props.scope ? '' : projects.value.get(row.projectId),
    row.multipleModels ? t('insights.moreModels', { name: model }) : model,
  ]
    .filter(Boolean)
    .join(' · ')
}
function badge(row: UsageRow) {
  if (time.value) return ''
  if (turns.value) {
    const warning = turnWarning(row)
    if (warning) return warning
    if (row.stats.compactions) return t('insights.compactCount', { n: row.stats.compactions })
  }
  if (row.peakCompactions >= 3) return t('insights.peak', { n: row.peakCompactions })
  if (row.peakRetries >= 3) return t('insights.peakRetry', { n: row.peakRetries })
  return ''
}
function sortValue(row: UsageRow, key: string) {
  const v = row.stats
  switch (key) {
    case 'cache':
      return v.input && !v.missingCache ? v.cached / v.input : null
    case 'cost':
      return costCurrency.value
        ? valueOf(v, { ...props.display, metric: 'cost', currency: costCurrency.value })
        : null
    case 'tokens':
      return tokens(v)
    case 'compactions':
      return v.compactions
    case 'count':
      return v.count
    case 'errors':
      return v.errors
    case 'longest':
      return v.samples ? v.longestMs : null
    default:
      return valueOf(v, props.display)
  }
}
const rows = computed(() => {
  const { key, order } =
    columns.value.some((c) => c.key === sort.value?.key && c.sortable) && sort.value
      ? sort.value
      : { key: 'primary', order: 'desc' }
  return props.data
    .toSorted((a, b) => {
      const x = sortValue(a, key),
        y = sortValue(b, key)
      if (x === y) return b.at - a.at
      if (x === null) return 1
      if (y === null) return -1
      return order === 'asc' ? x - y : y - x
    })
    .slice((page.value - 1) * size, page.value * size)
})
function showSelection() {
  if (turns.value && props.list.selected)
    requestAnimationFrame(() => {
      if (props.list.selected) table.value?.scrollToRow(props.list.selected)
    })
}
onMounted(showSelection)
watch(
  () => props.data,
  () => {
    if (page.value > 1 && (page.value - 1) * size >= props.data.length) page.value = 1
    showSelection()
  },
)
async function open(row: UsageRow) {
  if (turns.value && !row.stats.trace) return
  emit('list', { ...props.list, selected: row.key })
  // Save the current row on the source history entry before the next layer opens.
  await nextTick()
  emit('open', row)
}
</script>
<template>
  <DouTable
    ref="table"
    :bordered="turns"
    :data="rows"
    :columns="columns"
    v-model:sort="sort"
    manual-sort
    row-key="key"
    :current="list.selected"
    highlight-current
    hoverable
    size="sm"
    :empty-text="t('insights.noData')"
    @row-click="open"
  >
    <template #cell-name="{ row }">
      <div class="name-cell">
        <DouSpace align="center" :size="6" wrap>
          <DouLink
            v-if="!turns || row.stats.trace"
            tone="neutral"
            underline="hover"
            class="name"
            :title="rowTitle(row)"
            @click.stop="open(row)"
            >{{ rowTitle(row) }}</DouLink
          >
          <DouText v-else>{{ rowTitle(row) }}</DouText>
          <DouTag
            v-if="badge(row)"
            size="sm"
            :tone="turns && !turnWarning(row) ? 'neutral' : 'warning'"
            variant="soft"
            >{{ badge(row) }}</DouTag
          >
        </DouSpace>
        <DouText
          v-if="subtitle(row) && (turns || !(compact && badge(row)))"
          variant="tertiary"
          size="sm"
          truncate
          >{{ subtitle(row) }}</DouText
        >
      </div>
    </template>
    <template #cell-primary="{ row }">
      <div class="value-cell">
        <DouProgress
          v-if="!compact && total > 0 && valueOf(row.stats, display) !== null"
          class="portion"
          tone="primary"
          size="sm"
          :max="total"
          :show-value="false"
          :label="rowTitle(row)"
          :value="valueOf(row.stats, display) ?? 0"
        />
        <DouText
          weight="bold"
          :title="display.metric === 'cost' ? originals(row.stats) : undefined"
          >{{ metricText(row.stats, display) }}</DouText
        >
        <DouText v-if="compact && !turns" size="sm" variant="secondary">{{
          time
            ? row.stats.samples
              ? `${t('insights.longest')} ${elapsed(row.stats.longestMs)}`
              : `0/${row.stats.count}`
            : t('insights.hit', { rate: cache(row.stats) })
        }}</DouText>
      </div>
    </template>
    <template #cell-tokens="{ row }">{{ tokenText(row.stats) }}</template>
    <template #cell-cost="{ row }"
      ><span :title="originals(row.stats)">{{ cost(row.stats, display) }}</span></template
    >
    <template #cell-cache="{ row }">{{ cache(row.stats) }}</template>
    <template #cell-compactions="{ row }">{{ row.stats.compactions }}</template>
    <template #cell-longest="{ row }">{{
      row.stats.samples ? elapsed(row.stats.longestMs) : '—'
    }}</template>
    <template #cell-count="{ row }">{{ row.stats.count }}</template>
    <template #cell-errors="{ row }">{{ row.stats.errors }}</template>
    <template #cell-action="{ row }">
      <DouButton
        v-if="turns && row.stats.trace"
        size="sm"
        variant="ghost"
        @click.stop="open(row)"
        >{{ t('trace.open') }}</DouButton
      >
      <ChevronRightIcon v-else-if="!turns" aria-hidden="true" />
    </template>
  </DouTable>
  <div v-if="data.length > size" class="pages">
    <DouPagination
      v-model:page="page"
      :total="data.length"
      :page-size="size"
      size="sm"
      :simple="compact"
    />
  </div>
</template>
<style scoped>
.name-cell,
.value-cell {
  display: flex;
  flex-direction: column;
  gap: 3px;
  min-width: 0;
  padding-block: 4px;
}
.portion {
  width: 65px;
  flex-shrink: 1;
  min-width: 16px;
  margin-inline-end: auto;
}
.value-cell:has(.portion) {
  flex-direction: row;
  align-items: center;
  gap: 8px;
}
.value-cell {
  align-items: flex-end;
}
.name {
  display: block;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  min-width: 0;
  text-align: start;
}
.pages {
  display: flex;
  justify-content: center;
  padding: 12px;
}
</style>
