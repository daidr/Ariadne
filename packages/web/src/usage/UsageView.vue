<script setup lang="ts">
import { computed, nextTick, useTemplateRef, ref, shallowRef, watch } from 'vue'
import { defineAsyncView } from '../components/async-view'
import { useRouter } from 'vue-router'
import {
  DouButton,
  DouCard,
  DouDrawer,
  DouGrid,
  DouEmpty,
  DouSegmentedControl,
  DouSelect,
  DouSpace,
  DouSpinner,
  DouTag,
  DouText,
  useBreakpoints,
} from 'dou-ui'
import { ChevronLeftIcon, FolderIcon, LayersIcon } from '@dou-ui/icons'
import { reuse } from '../reuse'
import { api } from '../api'
import { t } from '../i18n'
import { backMain, report, state } from '../store'
import { threadKey } from '../side/layout'
import { currentServerNow } from '../server-clock'
import {
  compactText,
  elapsed,
  valueOf,
  cache,
  cost,
  originals,
  priced,
  display,
  exchangeKey,
  groupName,
  metricName,
  rangeOptions,
  readExchange,
  timeLabel,
  timing,
  turnWarning,
  tokenText,
  incomplete,
} from './format'
import {
  usageBounds,
  usageState,
  type Group,
  type Metric,
  type Report,
  type TraceTarget,
  type UsageQuery,
  type UsageRow,
  type UsageState,
} from './report'
import UsageActions from './UsageActions.vue'
import UsageTrend from './UsageTrend.vue'
import UsageTable from './UsageTable.vue'
const TraceView = defineAsyncView(() => import('../trace/TraceView.vue'))
const props = defineProps<{ view: UsageState; narrow: boolean }>()
const router = useRouter()
const points = useBreakpoints()
const compact = computed(() => !points.lg)
const exchange = ref(readExchange())
watch(
  exchange,
  (value) => {
    try {
      localStorage.setItem(exchangeKey, JSON.stringify(value))
    } catch {
      /* The rate still applies to this page. */
    }
  },
  { deep: true },
)
const scroll = useTemplateRef<HTMLElement>('scroll')
const data = shallowRef<Report>()
const detail = shallowRef<Report>()
const busy = ref(false),
  failed = ref(false),
  detailFailed = ref(false)
const current = computed(() => props.view)
const bounds = computed(() => usageBounds(current.value.days, current.value.asOf))
const metric = computed(() =>
  !state.showCost && current.value.metric === 'cost' ? 'tokens' : current.value.metric,
)
const format = computed(() =>
  display(current.value, exchange.value, state.showCost, data.value?.buckets ?? []),
)
const projectOptions = computed(() => [
  { label: t('insights.allProjects'), value: '' },
  ...state.projects.map((p) => ({ label: p.name, value: p.id })),
])
const modelOptions = computed(() => {
  const names = new Set(data.value?.models)
  if (current.value.model !== undefined) names.add(current.value.model)
  return [
    { label: t('insights.allModels'), value: '*' },
    ...[...names].map((name) => ({ label: name || t('insights.unknown'), value: '=' + name })),
  ]
})
const groups = computed(() => {
  const available: Group[] = ['conversation']
  if (!current.value.projectId) available.push('project')
  if (current.value.model === undefined) available.push('model')
  if (metric.value === 'tools' && !current.value.tool) available.unshift('tool')
  return available.map((value) => ({ value, label: groupName(value) }))
})
function adjust(patch: Partial<UsageState>) {
  if (
    ['metric', 'days', 'selected', 'model', 'projectId', 'group', 'tool', 'asOf'].some(
      (k) => k in patch,
    )
  ) {
    patch.list = { page: 1 }
    patch.turns = { page: 1 }
    patch.scrollTop = 0
  }
  Object.assign(current.value, patch)
}
function refresh() {
  const asOf = Math.max(current.value.asOf + 1, Math.floor(currentServerNow()))
  if (new Date(asOf).toDateString() !== new Date(current.value.asOf).toDateString())
    current.value.selected = undefined
  adjust({
    asOf,
    through: undefined,
  })
}
function changeDays(days: UsageState['days']) {
  adjust({ days, selected: undefined })
  refresh()
}
function changeMetric(next: Metric) {
  adjust({
    metric: next,
    tool: undefined,
    group:
      next === 'tools'
        ? 'tool'
        : current.value.group === 'tool'
          ? 'conversation'
          : current.value.group,
  })
}
function clear() {
  adjust({
    ...usageState(),
    model: undefined,
    selected: undefined,
    through: undefined,
    tool: undefined,
    conversationId: undefined,
  })
}
const hasRecords = computed(() =>
  data.value?.buckets.some((b) => b.count || b.retries || b.failedAttempts || b.failedTurns),
)
const query = computed<UsageQuery>((last) =>
  reuse(last, {
    bounds: bounds.value,
    selected: current.value.selected,
    projectId: current.value.projectId,
    model: current.value.model,
    tool: current.value.tool,
    metric: metric.value === 'tools' ? 'tools' : metric.value === 'latency' ? 'latency' : '',
    group: current.value.group,
  }),
)
// A single watermark pins the trend, the selected bucket and its eventual turn
// drawer to the same snapshot. Editing a filter cancels the previous flight.
const summaryRetry = ref(0)
watch(
  [query, summaryRetry],
  async ([params], _, cleanup) => {
    const controller = new AbortController()
    cleanup(() => controller.abort())
    busy.value = true
    data.value = undefined
    failed.value = false
    try {
      const result = await api.getUsage(
        { ...params, through: current.value.through },
        controller.signal,
      )
      if (controller.signal.aborted) return
      data.value = result
      current.value.through = result.through
      await nextTick()
      if (!controller.signal.aborted && scroll.value)
        scroll.value.scrollTop = current.value.scrollTop ?? 0
    } catch (error) {
      if (!controller.signal.aborted) {
        failed.value = true
        report(error)
      }
    } finally {
      if (!controller.signal.aborted) busy.value = false
    }
  },
  { immediate: true },
)
const detailRetry = ref(0)
// A direct link has no snapshot yet. Retry the summary first; the new
// watermark then triggers the turn request for the original conversation.
const needsSummary = computed(() => failed.value && current.value.through === undefined)
watch(
  [query, () => current.value.conversationId, () => current.value.through, detailRetry],
  async ([params, id, through], _, cleanup) => {
    detail.value = undefined
    detailFailed.value = false
    if (!id || through === undefined) return
    const controller = new AbortController()
    cleanup(() => controller.abort())
    try {
      const result = await api.getUsage(
        { ...params, through, group: 'turn', conversationId: id },
        controller.signal,
      )
      if (!controller.signal.aborted) detail.value = result
    } catch (error) {
      if (!controller.signal.aborted) {
        detailFailed.value = true
        report(error)
      }
    }
  },
  { immediate: true },
)
const conversation = computed(() =>
  data.value?.groups.find((row) => row.key === current.value.conversationId),
)
const conversationProject = computed(
  () => state.projects.find((p) => p.id === conversation.value?.projectId)?.name,
)
const flagged = computed(() => {
  if (timing(metric.value)) return undefined
  return detail.value?.groups
    .filter(turnWarning)
    .toSorted(
      (a, b) => (valueOf(b.stats, format.value) ?? 0) - (valueOf(a.stats, format.value) ?? 0),
    )[0]
})
function trace(target: TraceTarget) {
  adjust({ trace: { ...target } })
}
function openRow(row: UsageRow) {
  switch (current.value.group) {
    case 'conversation':
      adjust({ conversationId: row.key, turns: { page: 1 }, scrollTop: scroll.value?.scrollTop })
      break
    case 'project':
      adjust({ projectId: row.key, group: 'conversation' })
      break
    case 'model':
      adjust({ model: row.key, group: 'conversation' })
      break
    case 'tool':
      adjust({ tool: row.key, group: 'conversation' })
      break
  }
}
const coordinator = (project: string, conversationId: string) =>
  state.projects.find((p) => p.id === project)?.coordinatorId === conversationId
const traceTitle = computed(() => {
  const target = current.value.trace
  if (!target || coordinator(target.projectId, target.conversationId)) return ''
  return target.title || t('insights.conversation')
})
const details = computed(() => {
  const s = detail.value?.summary,
    d = format.value
  if (!s) return []
  if (timing(d.metric))
    return [
      { name: t('insights.median'), value: s.samples ? elapsed(s.medianMs) : '—' },
      { name: t('insights.longest'), value: s.samples ? elapsed(s.longestMs) : '—' },
      { name: t('insights.samples'), value: s.samples + ' / ' + s.count },
      ...(d.metric === 'tools' ? [{ name: t('insights.errors'), value: s.errors }] : []),
    ]
  return [
    {
      name: 'Token',
      value: tokenText(s, true),
    },
    ...(incomplete(s)
      ? [{ name: t('insights.reported'), value: s.count - incomplete(s) + ' / ' + s.count }]
      : []),
    ...(d.fees ? [{ name: t('usage.cost'), value: cost(s, d), hint: originals(s) }] : []),
    { name: t('usage.hitRate'), value: cache(s) },
    { name: t('insights.compactions'), value: t('insights.times', { n: s.compactions }) },
    ...(s.retries ? [{ name: t('insights.retries'), value: s.retries }] : []),
    ...(s.failedAttempts ? [{ name: t('insights.failedAttempts'), value: s.failedAttempts }] : []),
    ...(s.failedTurns ? [{ name: t('insights.failedTurns'), value: s.failedTurns }] : []),
    ...(d.fees && s.count > priced(s)
      ? [{ name: t('insights.priced'), value: priced(s) + ' / ' + s.count }]
      : []),
  ]
})
function openConversation() {
  const project = current.value.trace?.projectId ?? conversation.value?.projectId
  const id = current.value.trace?.conversationId ?? current.value.conversationId
  if (!id || !project) return
  const destination = coordinator(project, id) ? {} : { tab: threadKey(id), pane: 'side' }
  void router
    .push({ name: 'workspace', params: { projectId: project }, query: destination })
    .catch(report)
}
</script>
<template>
  <div class="analysis">
    <TraceView
      v-if="view.trace"
      :conversation-id="view.trace.conversationId"
      :conversation-title="traceTitle"
      :focus="view.trace"
      @back="adjust({ trace: undefined })"
      @focus-row="view.trace.key = $event"
      @conversation="openConversation"
    />
    <div
      v-show="!view.trace"
      ref="scroll"
      class="analysis-scroll"
      @scrollend="scroll && adjust({ scrollTop: scroll.scrollTop })"
    >
      <main class="analysis-body">
        <div class="toolbar">
          <DouSpace v-if="!narrow" :size="4"
            ><DouButton size="sm" variant="ghost" :aria-label="t('view.back')" @click="backMain"
              ><ChevronLeftIcon
            /></DouButton>
            <h1>{{ t('insights.title') }}</h1></DouSpace
          >
          <div class="filters">
            <DouSelect
              class="filter"
              :size="narrow ? 'sm' : 'md'"
              :model-value="view.projectId"
              :aria-label="t('insights.project')"
              :options="projectOptions"
              :filterable="projectOptions.length > 9"
              @change="adjust({ projectId: String($event), group: 'conversation' })"
              ><template v-if="!narrow" #prefix><FolderIcon /></template
            ></DouSelect>
            <DouSelect
              class="filter"
              :size="narrow ? 'sm' : 'md'"
              :model-value="view.model === undefined ? '*' : '=' + view.model"
              :aria-label="t('insights.model')"
              :options="modelOptions"
              :filterable="modelOptions.length > 9"
              @change="
                adjust({
                  model: $event === '*' ? undefined : String($event).slice(1),
                  group: 'conversation',
                })
              "
              ><template v-if="!narrow" #prefix><LayersIcon /></template
            ></DouSelect>
            <DouSelect
              v-if="compact"
              class="filter"
              :size="narrow ? 'sm' : 'md'"
              :options="rangeOptions()"
              :model-value="view.days"
              :aria-label="t('insights.range')"
              @change="changeDays($event as 1 | 7 | 30)"
            />
            <DouSegmentedControl
              v-else
              :model-value="view.days"
              :options="rangeOptions()"
              :aria-label="t('insights.range')"
              @change="changeDays($event as 1 | 7 | 30)"
            />
          </div>
          <UsageActions
            v-if="!narrow || !data || !hasRecords"
            v-model="exchange"
            :fees="state.showCost"
            :busy="busy"
            @refresh="refresh"
          />
        </div>
        <DouSpace v-if="view.tool"
          ><DouTag
            closable
            :aria-label="t('insights.clearTool')"
            @close="adjust({ tool: undefined, group: 'tool' })"
            >{{ view.tool }}</DouTag
          ></DouSpace
        >
        <DouEmpty v-if="failed" :title="t('insights.failed')"
          ><DouButton variant="outline" @click="refresh">{{
            t('conversation.retry')
          }}</DouButton></DouEmpty
        >
        <div v-else-if="!data" class="loading"><DouSpinner /></div>
        <template v-else-if="hasRecords">
          <UsageTrend
            :data="data"
            :display="format"
            :view="view"
            :bounds="bounds"
            :narrow="narrow"
            :compact="compact"
            @date="adjust({ selected: $event })"
            @currency="adjust({ currency: $event })"
            @metric="changeMetric"
            @trace="trace"
          >
            <template v-if="narrow" #actions
              ><UsageActions
                v-model="exchange"
                :fees="state.showCost"
                :busy="busy"
                @refresh="refresh" /></template
          ></UsageTrend>
          <DouCard padding="none">
            <div class="table-heading">
              <DouText weight="bold">{{ t('insights.details') }}</DouText>
              <DouSegmentedControl
                v-if="groups.length > 1"
                :aria-label="t('insights.group')"
                size="sm"
                :model-value="view.group"
                :options="groups"
                @change="adjust({ group: $event as Group })"
              />
            </div>
            <UsageTable
              :data="data.groups"
              :display="format"
              :group="view.group"
              :compact="compact"
              :scope="view.projectId"
              :list="view.list"
              @list="adjust({ list: $event })"
              @open="openRow"
            />
          </DouCard>
        </template>
        <DouEmpty v-else :description="t('insights.noData')">
          <DouSpace direction="vertical" align="center">
            <DouSegmentedControl
              size="sm"
              :model-value="metric"
              :options="
                (
                  ['tokens', ...(state.showCost ? ['cost'] : []), 'latency', 'tools'] as Metric[]
                ).map((value) => ({ value, label: metricName(value) }))
              "
              @change="changeMetric($event as Metric)"
            />
            <DouButton variant="outline" @click="clear">{{ t('insights.reset') }}</DouButton>
          </DouSpace>
        </DouEmpty>
      </main>
    </div>
    <DouDrawer
      :open="!!view.conversationId && !view.trace"
      :size="narrow ? '100%' : 496"
      :title="
        conversation ? conversation.title || t('coordinator.title') : t('insights.conversation')
      "
      class="analysis-drawer"
      @update:open="!$event && adjust({ conversationId: undefined })"
    >
      <DouSpace direction="vertical" :size="16" block>
        <DouText variant="secondary" size="sm">
          <template v-if="conversationProject">{{ conversationProject }} · </template>
          {{ timeLabel(view, bounds) }}
        </DouText>
        <DouEmpty v-if="needsSummary || detailFailed" :title="t('insights.failed')">
          <DouButton variant="outline" @click="needsSummary ? summaryRetry++ : detailRetry++">{{
            t('conversation.retry')
          }}</DouButton>
        </DouEmpty>
        <DouSpinner v-else-if="!detail" />
        <template v-else>
          <DouGrid :cols="2" :gap="12">
            <DouSpace direction="vertical" :size="3" v-for="entry in details" :key="entry.name">
              <DouText size="sm" variant="secondary">{{ entry.name }}</DouText>
              <DouText weight="medium" :title="'hint' in entry ? entry.hint : undefined">{{
                entry.value
              }}</DouText>
            </DouSpace></DouGrid
          >
          <DouCard v-if="flagged" padding="sm">
            <DouSpace direction="vertical" block>
              <DouSpace justify="between" block wrap>
                <DouSpace
                  ><DouText weight="bold">{{ t('insights.turn', { n: flagged.turn }) }}</DouText
                  ><DouTag tone="warning" variant="soft" size="sm">{{
                    turnWarning(flagged)
                  }}</DouTag></DouSpace
                >
                <DouButton
                  v-if="flagged.stats.trace"
                  variant="ghost"
                  tone="primary"
                  size="sm"
                  @click="trace(flagged.stats.trace)"
                  >{{ t('insights.viewTrace') }}</DouButton
                >
              </DouSpace>
              <DouText v-if="flagged.stats.compactions >= 3" size="sm" variant="secondary">{{
                compactText(flagged.stats, format)
              }}</DouText>
            </DouSpace>
          </DouCard>
          <DouSpace justify="between" block
            ><DouText weight="bold">{{ t('insights.turns') }}</DouText
            ><DouText variant="secondary" size="sm">{{
              t('insights.turnCount', { n: detail.groups.length })
            }}</DouText></DouSpace
          >
          <UsageTable
            :data="detail.groups"
            :display="format"
            group="turn"
            :list="view.turns"
            @list="adjust({ turns: $event })"
            compact
            :scope="view.projectId"
            @open="$event.stats.trace && trace($event.stats.trace)"
          />
        </template>
      </DouSpace>
      <template #footer
        ><DouButton v-if="conversation" block @click="openConversation">{{
          conversation.title ? t('insights.openConversation') : t('coordinator.title')
        }}</DouButton></template
      >
    </DouDrawer>
  </div>
</template>
<style scoped>
.analysis {
  min-width: 0;
  min-height: 0;
  overflow: hidden;
  font-variant-numeric: tabular-nums;
}
.analysis-scroll {
  height: 100%;
  overflow: auto;
  overscroll-behavior: contain;
}
.analysis-body {
  box-sizing: border-box;
  max-width: 1152px;
  margin: 0 auto;
  padding: 22px 24px max(24px, var(--ariadne-safe-bottom));
  display: flex;
  flex-direction: column;
  gap: 16px;
}
.toolbar,
.filters,
.table-heading {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
}
.toolbar h1 {
  font-size: 21px;
  margin: 0;
  white-space: nowrap;
}
.filters {
  margin-inline-start: auto;
  justify-content: flex-end;
  flex: 1;
}
.filter {
  width: clamp(124px, 14vw, 176px);
  min-width: 0;
}
.table-heading {
  padding: 16px 20px;
  justify-content: space-between;
  flex-wrap: wrap;
}
.loading {
  display: grid;
  place-items: center;
  min-height: 250px;
}
.analysis-drawer {
  padding-top: var(--ariadne-safe-top);
  padding-bottom: var(--ariadne-safe-bottom);
}
@media (width < 768px) {
  .analysis-body {
    padding: 12px 12px max(16px, var(--ariadne-safe-bottom));
    gap: 12px;
  }
  .toolbar {
    gap: 4px;
  }
  .filters {
    gap: 5px;
  }
  .filter {
    width: 0;
    flex: 1;
  }
  .table-heading {
    padding: 12px;
  }
}
</style>
