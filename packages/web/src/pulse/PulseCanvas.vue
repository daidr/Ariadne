<script setup lang="ts">
import '@dou-ui/gantt/style.css'
import type {
  LiveCommand,
  PulseConcurrency,
  PulseHandoff,
  PulseLane,
  PulseMarker,
  PulseSpan,
  ThreadPullRequest,
  ThreadStage,
  ThreadView,
} from '@ariadne/core'
import type {
  GanttDocument,
  GanttMarker,
  GanttMessagesOverride,
  GanttScale,
  GanttTask,
  GanttViewport,
} from '@dou-ui/gantt'
import {
  DouScheduler,
  useScheduler,
  type SchedulerCanvasScope,
  type SchedulerExpose,
  type SchedulerRailScope,
  type SchedulerResource,
  type SchedulerRowInfo,
} from '@dou-ui/gantt/scheduler'
import { CornerDownRightIcon, FolderIcon } from '@dou-ui/icons'
import { DouTooltip, useElementSize, type Tone } from 'dou-ui'
import {
  computed,
  defineComponent,
  onBeforeUnmount,
  onMounted,
  ref,
  useTemplateRef,
  watch,
} from 'vue'
import StageIcon from '../components/StageIcon.vue'
import { locale, t } from '../i18n'
import {
  buildConcurrencyRailBins,
  classifyHandoffTone,
  classifyMarkerTone,
  countLiveSlotOccupancy,
  DEFAULT_LABEL_COL_WIDTH,
  formatClockShort,
  formatDurationCompact,
  isNeedsLane,
  liveCommandLabel,
  markerToneToDouTone,
  resolveLaneStage,
  resolveSpanToneGroup,
  resolveSpanVisualKind,
  type PulseHandoffTone,
  type PulseLaneGroup,
  type PulseLaneRow,
  type PulseMarkerTone,
  type PulsePartitionedLanes,
  type PulseRailBin,
  type PulseScope,
  type PulseSpanToneGroup,
  type PulseSpanVisualKind,
} from './model'

const TIME_HEADER_HEIGHT_PX = 56
const LANE_HEIGHT_PX = 38
const RAIL_HEIGHT_PX = 30
const SCHEDULER_NARROW_WIDTH_PX = 520
const COMPLETED_GROUP_STABLE_KEY = '__completed__'
const HOUR_MS = 60 * 60_000

type PulseResourceData = {
  lane: PulseLane
  nested: boolean
  completed: boolean
  groupKey: string | null
}

interface PulseGroupEntry {
  stableKey: string
  schedulerName: string
  kind: PulseLaneGroup['kind'] | 'completed'
  title: string
  isCurrent: boolean
  rows: PulseLaneRow[]
}

interface PulseTaskMeta {
  span: PulseSpan
  lane: PulseLane
  visualKind: PulseSpanVisualKind
  toneGroup: PulseSpanToneGroup
  running: boolean
  liveCommand: string | null
  endAt: number
}

interface PulseMarkerMeta {
  lane: PulseLane
  marker: PulseMarker
  rawTone: PulseMarkerTone
}

interface RenderedRailBar {
  bin: PulseRailBin
  left: number
  width: number
  heightPx: number
}

interface RenderedHandoffArc {
  key: string
  handoff: PulseHandoff
  tone: PulseHandoffTone
  d: string
  x: number
  y2: number
}

interface HandoffOverlayModel {
  left: number
  width: number
  height: number
  arcs: RenderedHandoffArc[]
}

const props = defineProps<{
  partitioned: PulsePartitionedLanes
  spansByConversation: ReadonlyMap<string, PulseSpan[]>
  markersByConversation: ReadonlyMap<string, PulseMarker[]>
  handoffs: readonly PulseHandoff[]
  concurrency: PulseConcurrency
  allSpans: readonly PulseSpan[]
  lastReturnedAt: number | null
  nowMs: number
  viewStart: number
  viewEnd: number
  windowDurationMs: number
  fitToken: number
  selectedLaneId: string | null
  selectedSpanId: number | null
  scope?: PulseScope
  threads: ReadonlyMap<string, ThreadView>
  liveCommands: Readonly<Record<string, LiveCommand>>
}>()

const showCompleted = defineModel<boolean>('showCompleted', { default: false })
const labelWidth = defineModel<number>('labelWidth', { default: DEFAULT_LABEL_COL_WIDTH })
const following = defineModel<boolean>('following', { default: true })

const emit = defineEmits<{
  select: [laneId: string, spanId: number | null]
  clearSelection: []
  openLane: [lane: PulseLane]
  viewportChange: [viewport: GanttViewport]
  resetWindow: []
  hoveringChange: [hovering: boolean]
}>()

const canvasRef = useTemplateRef<HTMLElement>('canvasRef')
const schedulerRef = useTemplateRef<SchedulerExpose>('schedulerRef')
const { width: canvasWidth } = useElementSize(canvasRef)
const schedulerTotalHeight = ref(0)
const schedulerTableWidth = ref(labelWidth.value)
const emptyLayerTopPx = computed(
  () => TIME_HEADER_HEIGHT_PX + RAIL_HEIGHT_PX + schedulerTotalHeight.value,
)
const emptyLayerLeftPx = computed(() =>
  canvasWidth.value > 0 && canvasWidth.value < SCHEDULER_NARROW_WIDTH_PX
    ? 0
    : schedulerTableWidth.value,
)

function syncDocumentDragLock(active: boolean) {
  if (typeof document === 'undefined') return
  if (active) document.documentElement.setAttribute('data-ariadne-dragging', '')
  else document.documentElement.removeAttribute('data-ariadne-dragging')
}

/**
 * Renderless bridge inside DouScheduler's slot that mirrors native panning and
 * column-resizing state onto `html[data-ariadne-dragging]` (so sweeping over
 * selectable panels never starts text selection) and tracks rendered row height
 * so the inline empty state sits below existing rows.
 */
const SchedulerBridge = defineComponent({
  name: 'PulseSchedulerBridge',
  setup() {
    const scheduler = useScheduler()
    watch(
      () => scheduler.panning.value || scheduler.resizing.value,
      (active) => syncDocumentDragLock(active),
      { immediate: true },
    )
    watch(
      () => scheduler.totalHeight.value,
      (height) => {
        schedulerTotalHeight.value = height
      },
      { immediate: true },
    )
    watch(
      () => scheduler.tableWidth.value,
      (width) => {
        schedulerTableWidth.value = width
      },
      { immediate: true },
    )
    onBeforeUnmount(() => {
      syncDocumentDragLock(false)
      schedulerTotalHeight.value = 0
    })
    return () => null
  },
})

const scale = ref<GanttScale>(props.windowDurationMs <= 90 * 60_000 ? 'minute' : 'hour')
const userCollapsedGroupKeys = ref<Set<string>>(new Set())

const ganttMessages = computed<GanttMessagesOverride>(() => ({
  resizeTable: t('pulse.axis.resize'),
  scheduler: {
    name: t('pulse.title'),
    resource: t('pulse.axis.lanes'),
  },
}))

const liveSlotActive = computed(() => {
  const fromOpenSpans = countLiveSlotOccupancy(props.allSpans)
  return Math.max(fromOpenSpans, props.concurrency.current)
})

const slotFull = computed(
  () => props.concurrency.slots > 0 && liveSlotActive.value >= props.concurrency.slots,
)

const slotBadgeText = computed(() => {
  const slots = props.concurrency.slots
  if (slots <= 0) return String(liveSlotActive.value)
  return slotFull.value
    ? t('pulse.ribbon.full', { active: liveSlotActive.value, slots })
    : t('pulse.ribbon.usage', { active: liveSlotActive.value, slots })
})

const completedPreviewTitles = computed(() => {
  const titles = props.partitioned.completed
    .slice(0, 3)
    .map((row) => row.lane.title || row.lane.conversationId)
  if (props.partitioned.completed.length > 3) titles.push('…')
  return titles.join('、')
})

function laneTitle(lane: PulseLane): string {
  if (lane.role === 'coordinator') return t('coordinator.title')
  return lane.title || lane.conversationId
}

function laneStage(lane: PulseLane): ThreadStage {
  return resolveLaneStage(lane)
}

function lanePullRequestState(lane: PulseLane): ThreadPullRequest['state'] | undefined {
  if (lane.role === 'coordinator') return undefined
  return props.threads.get(lane.conversationId)?.pullRequest?.state
}

function liveCommandText(lane: PulseLane): string | null {
  return liveCommandLabel(lane, props.liveCommands, 64)
}

function laneAlertBadge(lane: PulseLane): { tone: 'warning' | 'danger'; text: string } | null {
  if (lane.stage === 'answer' || lane.attentionId !== null) {
    const spans = props.spansByConversation.get(lane.conversationId) ?? []
    const openSpan = spans.findLast((span) => span.endedAt === null)
    const since = openSpan?.startedAt ?? lane.activeAt
    return { tone: 'warning', text: formatDurationCompact(Math.max(0, props.nowMs - since)) }
  }
  if (lane.stage === 'blocked' || lane.stage === 'halted' || lane.stage === 'silent') {
    const failures = props.threads.get(lane.conversationId)?.pullRequest?.checks.failed.length ?? 0
    if (failures > 0) return { tone: 'danger', text: `×${failures}` }
  }
  return null
}

function groupHeaderTitle(group: PulseLaneGroup): string {
  if (group.kind === 'needs') return t('pulse.group.needsTitle')
  if (group.kind === 'active') return t('pulse.group.activeTitle')
  if (group.kind === 'project') return group.title ?? group.projectId ?? ''
  if (group.kind === 'node') return t('pulse.group.nodePrefix', { title: group.title ?? '' })
  return t('pulse.group.unlinkedNode')
}

const groupEntries = computed<PulseGroupEntry[]>(() => {
  const entries: PulseGroupEntry[] = []
  const usedNames = new Set<string>()
  const uniqueName = (base: string, disambiguator: string) => {
    let candidate = base || disambiguator
    if (!usedNames.has(candidate)) {
      usedNames.add(candidate)
      return candidate
    }
    candidate = `${candidate} (${disambiguator})`
    let suffix = 2
    while (usedNames.has(candidate)) {
      candidate = `${base || disambiguator} (${suffix++})`
    }
    usedNames.add(candidate)
    return candidate
  }

  for (const group of props.partitioned.groups) {
    const title = groupHeaderTitle(group)
    entries.push({
      stableKey: group.key,
      schedulerName: uniqueName(title, group.projectId ?? group.key),
      kind: group.kind,
      title,
      isCurrent: Boolean(group.isCurrent),
      rows: group.rows,
    })
  }

  if (props.partitioned.completed.length > 0) {
    const title = t('pulse.completed.summary', { count: props.partitioned.completed.length })
    entries.push({
      stableKey: COMPLETED_GROUP_STABLE_KEY,
      schedulerName: uniqueName(title, COMPLETED_GROUP_STABLE_KEY),
      kind: 'completed',
      title,
      isCurrent: false,
      rows: props.partitioned.completed,
    })
  }

  return entries
})

const groupBySchedulerName = computed(() => {
  const map = new Map<string, PulseGroupEntry>()
  for (const entry of groupEntries.value) {
    map.set(entry.schedulerName, entry)
  }
  return map
})

const completedGroupEntry = computed(
  () => groupEntries.value.find((entry) => entry.stableKey === COMPLETED_GROUP_STABLE_KEY) ?? null,
)

const collapsedGroups = computed<string[]>(() => {
  const list: string[] = []
  for (const entry of groupEntries.value) {
    if (entry.stableKey === COMPLETED_GROUP_STABLE_KEY) {
      if (!showCompleted.value) list.push(entry.schedulerName)
    } else if (userCollapsedGroupKeys.value.has(entry.stableKey)) {
      list.push(entry.schedulerName)
    }
  }
  return list
})

function onCollapsedGroupsUpdate(names: string[]) {
  const collapsedSet = new Set(names)
  const completedEntry = completedGroupEntry.value
  if (completedEntry) {
    const nextShowCompleted = !collapsedSet.has(completedEntry.schedulerName)
    if (nextShowCompleted !== showCompleted.value) {
      showCompleted.value = nextShowCompleted
    }
  }
  const nextKeys = new Set<string>()
  for (const entry of groupEntries.value) {
    if (entry.stableKey === COMPLETED_GROUP_STABLE_KEY) continue
    if (collapsedSet.has(entry.schedulerName)) nextKeys.add(entry.stableKey)
  }
  userCollapsedGroupKeys.value = nextKeys
}

const resources = computed<SchedulerResource<PulseResourceData>[]>(() => {
  const list: SchedulerResource<PulseResourceData>[] = []
  if (props.partitioned.coordinator) {
    const coord = props.partitioned.coordinator
    list.push({
      id: coord.conversationId,
      title: laneTitle(coord),
      capacity: Number.MAX_SAFE_INTEGER,
      data: {
        lane: coord,
        nested: false,
        completed: false,
        groupKey: null,
      },
    })
  }
  for (const entry of groupEntries.value) {
    const isCompleted = entry.kind === 'completed'
    for (const row of entry.rows) {
      list.push({
        id: row.lane.conversationId,
        title: laneTitle(row.lane),
        group: entry.schedulerName,
        capacity: Number.MAX_SAFE_INTEGER,
        data: {
          lane: row.lane,
          nested: row.nested,
          completed: isCompleted,
          groupKey: entry.stableKey,
        },
      })
    }
  }
  return list
})

function resourceMeta(resource: SchedulerResource | null): PulseResourceData | null {
  return (resource?.data as PulseResourceData | undefined) ?? null
}

function spanToneForDou(
  visualKind: PulseSpanVisualKind,
  toneGroup: PulseSpanToneGroup,
): Tone | undefined {
  if (visualKind === 'coord') return undefined
  if (toneGroup === 'active') return 'primary'
  if (toneGroup === 'attention') return 'warning'
  if (toneGroup === 'danger') return 'danger'
  return undefined
}

const collapsedGroupNameSet = computed(() => new Set(collapsedGroups.value))

const taskBundle = computed(() => {
  const tasks: GanttTask[] = []
  const metaById = new Map<string, PulseTaskMeta>()

  for (const res of resources.value) {
    if (res.group && collapsedGroupNameSet.value.has(res.group)) continue
    const meta = res.data
    if (!meta) continue
    const lane = meta.lane
    const spans = props.spansByConversation.get(lane.conversationId) ?? []
    const liveCmd = liveCommandText(lane)

    for (const span of spans) {
      const running = span.endedAt === null
      const endAt = span.endedAt ?? props.nowMs
      const safeEnd = Math.max(span.startedAt + 1, endAt)
      const visualKind = resolveSpanVisualKind(span, lane.role)
      const toneGroup = resolveSpanToneGroup(visualKind)
      const stageText = t(`pulse.stage.${visualKind}`)
      const baseLabel =
        span.label || (running && span.stage === 'working' && liveCmd ? liveCmd : stageText)
      const inlineText =
        running && visualKind === 'waiting_user'
          ? `${baseLabel} ${formatDurationCompact(Math.max(0, endAt - span.startedAt))}`
          : baseLabel
      const taskId = String(span.id)

      metaById.set(taskId, {
        span,
        lane,
        visualKind,
        toneGroup,
        running,
        liveCommand: running && span.stage === 'working' ? liveCmd : null,
        endAt,
      })

      tasks.push({
        id: taskId,
        title: inlineText,
        resource: lane.conversationId,
        start: span.startedAt,
        end: safeEnd,
        tone: spanToneForDou(visualKind, toneGroup),
        class: [
          'pulse-bar',
          `is-${visualKind}`,
          `is-tone-${toneGroup}`,
          running && 'pulse-span-running',
          meta.completed && 'is-completed',
        ],
      })
    }
  }

  return {
    doc: { version: 1, tasks, links: [] } satisfies GanttDocument,
    metaById,
  }
})

const schedulerDoc = computed(() => taskBundle.value.doc)
const taskMetaById = computed(() => taskBundle.value.metaById)

const selectedTaskIds = computed<string[]>(() =>
  props.selectedSpanId !== null ? [String(props.selectedSpanId)] : [],
)

function markerTooltipSub(marker: PulseMarker): string {
  const kindLabel = t(`pulse.marker.${marker.kind}`)
  return marker.label ? `${kindLabel} · ${marker.label}` : kindLabel
}

const markerBundle = computed(() => {
  const list: GanttMarker[] = []
  const metaById = new Map<string, PulseMarkerMeta>()

  if (props.lastReturnedAt !== null) {
    const returnTimeText = formatClockShort(
      props.lastReturnedAt,
      props.viewStart,
      props.viewEnd,
      locale.value,
    )
    const label = t('pulse.axis.returnBadge', { time: returnTimeText })
    if (props.lastReturnedAt < props.nowMs) {
      list.push({
        id: 'pulse:return-band',
        date: props.lastReturnedAt,
        endDate: props.nowMs,
        label,
        tone: 'primary',
        class: 'pulse-return-band',
      })
    } else {
      list.push({
        id: 'pulse:return-band',
        date: props.lastReturnedAt,
        label,
        tone: 'primary',
        class: 'pulse-return-band',
      })
    }
  }

  for (const res of resources.value) {
    if (res.group && collapsedGroupNameSet.value.has(res.group)) continue
    const meta = res.data
    if (!meta) continue
    const lane = meta.lane
    const laneMarkers = props.markersByConversation.get(lane.conversationId) ?? []
    for (const marker of laneMarkers) {
      if (marker.kind === 'user_returned') continue
      const rawTone = classifyMarkerTone(marker)
      const mapped = markerToneToDouTone(rawTone)
      const id = `ev:${lane.conversationId}:${marker.seq}:${marker.kind}`
      metaById.set(id, { lane, marker, rawTone })
      list.push({
        id,
        resource: lane.conversationId,
        date: marker.at,
        label: markerTooltipSub(marker),
        tone: mapped === 'neutral' ? undefined : mapped,
        class: ['pulse-event-marker', `is-${rawTone}`],
      })
    }
  }

  return { list, metaById }
})

const schedulerMarkers = computed(() => markerBundle.value.list)
const markerMetaById = computed(() => markerBundle.value.metaById)

function rowClass(row: SchedulerRowInfo): Record<string, boolean> | undefined {
  if (row.kind === 'group') {
    const entry = groupBySchedulerName.value.get(row.key)
    return {
      'pulse-group-row': true,
      'is-completed-group': entry?.kind === 'completed',
      'is-needs-group': entry?.kind === 'needs',
    }
  }
  const meta = resourceMeta(row.resource)
  if (!meta) return undefined
  const lane = meta.lane
  return {
    'pulse-lane-row': true,
    'is-coordinator': lane.role === 'coordinator',
    'is-nested': meta.nested,
    'is-completed': meta.completed,
    'is-needs-me': lane.stage === 'answer' || lane.stage === 'stopped' || lane.attentionId !== null,
    'is-blocked': lane.stage === 'blocked' || lane.stage === 'halted' || lane.stage === 'silent',
  }
}

function visibleRangeForViewport(vp: GanttViewport): { start: number; end: number } {
  if (vp.width > 0 && vp.end > vp.start) {
    const span = vp.end - vp.start
    const overscan = Math.min(HOUR_MS, Math.round(span * 0.25))
    return { start: vp.start - overscan, end: vp.end + overscan }
  }
  return { start: props.viewStart, end: props.viewEnd }
}

function railBarsForScope(scope: SchedulerRailScope): RenderedRailBar[] {
  const { start, end } = visibleRangeForViewport(scope.viewport)
  const bins = buildConcurrencyRailBins(
    props.concurrency,
    props.allSpans,
    start,
    end,
    props.nowMs,
    56,
  )
  const maxBarHeight = Math.max(8, scope.height - 8)
  const out: RenderedRailBar[] = []
  for (const bin of bins) {
    const left = scope.xOf(bin.start)
    const right = scope.xOf(bin.end)
    if (left === null || right === null) continue
    out.push({
      bin,
      left,
      width: Math.max(2, right - left - 2),
      heightPx: Math.max(4, Math.round(bin.ratio * maxBarHeight)),
    })
  }
  return out
}

function handoffOverlayForScope(scope: SchedulerCanvasScope): HandoffOverlayModel | null {
  if (!props.handoffs.length || scope.totalHeight <= 0) return null
  const { start, end } = visibleRangeForViewport(scope.viewport)
  const arcs: RenderedHandoffArc[] = []
  let minX = Infinity
  let maxX = -Infinity

  for (const handoff of props.handoffs) {
    if (handoff.at < start || handoff.at > end) continue
    const fromBox = scope.rowBox(handoff.fromConversationId)
    const toBox = scope.rowBox(handoff.toConversationId)
    if (!fromBox || !toBox) continue
    const x = scope.xOf(handoff.at)
    if (x === null) continue
    const y1 = fromBox.centerY
    const y2 = toBox.centerY
    const bend = y2 >= y1 ? 16 : -16
    const d = `M ${x} ${y1} C ${x + bend} ${y1}, ${x + bend} ${y2}, ${x} ${y2}`
    minX = Math.min(minX, x, x + bend)
    maxX = Math.max(maxX, x, x + bend)
    arcs.push({
      key: `${handoff.seq}:${handoff.fromConversationId}:${handoff.toConversationId}`,
      handoff,
      tone: classifyHandoffTone(handoff),
      d,
      x,
      y2,
    })
  }

  if (!arcs.length) return null
  const left = Math.max(0, Math.floor(minX - 24))
  const right = Math.ceil(maxX + 24)
  return {
    left,
    width: Math.max(1, right - left),
    height: Math.max(1, scope.totalHeight),
    arcs,
  }
}

function spanTooltipMeta(meta: PulseTaskMeta): string {
  const startText = formatClockShort(
    meta.span.startedAt,
    props.viewStart,
    props.viewEnd,
    locale.value,
  )
  const endText = meta.running
    ? t('pulse.tip.running')
    : formatClockShort(meta.endAt, props.viewStart, props.viewEnd, locale.value)
  const durText = formatDurationCompact(Math.max(0, meta.endAt - meta.span.startedAt))
  return t('pulse.tip.duration', { start: startText, end: endText, duration: durText })
}

function ribbonTooltipSub(bin: PulseRailBin): string {
  const time = formatClockShort(bin.midAt, props.viewStart, props.viewEnd, locale.value)
  return bin.full ? t('pulse.ribbon.tipFull', { time }) : t('pulse.ribbon.tipNormal', { time })
}

function onTaskClick(task: GanttTask) {
  const meta = taskMetaById.value.get(task.id)
  if (!meta) return
  emit('select', meta.lane.conversationId, meta.span.id)
}

function onSelectionUpdate(ids: string[]) {
  const targetId = ids[ids.length - 1]
  if (targetId) {
    const meta = taskMetaById.value.get(targetId)
    if (meta) {
      emit('select', meta.lane.conversationId, meta.span.id)
    }
    return
  }
  if (props.selectedLaneId !== null || props.selectedSpanId !== null) {
    emit('clearSelection')
  }
}

function onResourceClick(resource: SchedulerResource | null) {
  if (!resource) return
  emit('select', resource.id, null)
}

function onMarkerClick(marker: GanttMarker) {
  if (marker.resource) {
    emit('select', marker.resource, null)
  }
}

function onViewportChange(vp: GanttViewport) {
  emit('viewportChange', vp)
}

function onCanvasDblClick(event: MouseEvent) {
  const target = event.target as HTMLElement | null
  if (!target) return
  if (target.closest('.dou-gantt__divider')) {
    labelWidth.value = DEFAULT_LABEL_COL_WIDTH
    return
  }
  if (!target.closest('.dou-gantt__chart')) return
  if (target.closest('button, a, input, textarea, select, .dou-gantt__event')) return
  emit('resetWindow')
}

function fitLiveWindow() {
  const end = props.nowMs
  const start = end - props.windowDurationMs
  schedulerRef.value?.fit([start, end])
}

watch(
  () => props.fitToken,
  () => {
    fitLiveWindow()
  },
  { flush: 'post' },
)

onMounted(() => {
  fitLiveWindow()
})

onBeforeUnmount(() => {
  emit('hoveringChange', false)
})
</script>

<template>
  <div
    ref="canvasRef"
    class="pulse-canvas"
    data-pulse-canvas
    @dragstart.prevent
    @pointerenter="emit('hoveringChange', true)"
    @pointerleave="emit('hoveringChange', false)"
    @dblclick="onCanvasDblClick"
  >
    <DouScheduler
      ref="schedulerRef"
      v-model:scale="scale"
      v-model:follow="following"
      v-model:table-width="labelWidth"
      :model-value="schedulerDoc"
      :resources="resources"
      :calendar="false"
      :today="true"
      :now="nowMs"
      :markers="schedulerMarkers"
      :row-height="LANE_HEIGHT_PX"
      :rail-height="RAIL_HEIGHT_PX"
      bar-label="inside"
      :native-title="false"
      :selected-resource="selectedLaneId"
      :selection="selectedTaskIds"
      :collapsed-groups="collapsedGroups"
      :row-class="rowClass"
      :load="false"
      :menu="false"
      :bordered="false"
      :messages="ganttMessages"
      readonly
      class="pulse-scheduler"
      @update:collapsed-groups="onCollapsedGroupsUpdate"
      @update:selection="onSelectionUpdate"
      @viewport-change="onViewportChange"
      @task-click="onTaskClick"
      @resource-click="onResourceClick"
      @marker-click="onMarkerClick"
    >
      <SchedulerBridge />

      <template #rail-header>
        <div class="pulse-rail-header" data-pulse-ribbon>
          <span class="pulse-rail-title">{{ t('pulse.ribbon.label') }}</span>
          <span
            class="pulse-slot-value pulse-mono"
            :class="{ 'is-full': slotFull }"
            data-pulse-slot-badge
          >
            {{ slotBadgeText }}
          </span>
        </div>
      </template>

      <template #rail="railScope">
        <div class="pulse-rail-track" :style="{ height: `${railScope.height}px` }">
          <DouTooltip
            v-for="item in railBarsForScope(railScope)"
            :key="item.bin.start"
            follow-cursor
            :show-delay="80"
            :hide-delay="40"
          >
            <div
              class="pulse-ribbon-bar"
              :class="item.bin.full ? 'is-full' : 'is-normal'"
              :style="{
                left: `${item.left}px`,
                width: `${item.width}px`,
                height: `${item.heightPx}px`,
              }"
            />
            <template #content>
              <div class="pulse-tip-content">
                <div class="pulse-tip-head">
                  {{
                    t('pulse.ribbon.tipTitle', {
                      active: item.bin.active,
                      slots: item.bin.slots,
                    })
                  }}
                </div>
                <div class="pulse-tip-sub">{{ ribbonTooltipSub(item.bin) }}</div>
              </div>
            </template>
          </DouTooltip>
        </div>
      </template>

      <template #group="{ group, count, collapsed, toggle }">
        <button
          v-if="groupBySchedulerName.get(group)?.kind === 'completed'"
          type="button"
          class="pulse-group-btn is-completed"
          data-pulse-completed-toggle
          :aria-expanded="!collapsed"
          @click.stop="toggle()"
        >
          <span class="pulse-group-title">{{ t('pulse.completed.summary', { count }) }}</span>
          <span v-if="collapsed && completedPreviewTitles" class="pulse-completed-names">
            {{ completedPreviewTitles }}
          </span>
        </button>
        <button
          v-else
          type="button"
          class="pulse-group-btn"
          :data-pulse-group="groupBySchedulerName.get(group)?.stableKey"
          :aria-expanded="!collapsed"
          @click.stop="toggle()"
        >
          <FolderIcon
            v-if="groupBySchedulerName.get(group)?.kind === 'project'"
            class="pulse-group-icon"
            aria-hidden="true"
          />
          <span
            class="pulse-group-title"
            :class="groupBySchedulerName.get(group)?.kind === 'needs' ? 'is-needs' : undefined"
          >
            {{ groupBySchedulerName.get(group)?.title ?? group }}
          </span>
          <span
            v-if="
              groupBySchedulerName.get(group)?.kind === 'project' &&
              groupBySchedulerName.get(group)?.isCurrent
            "
            class="pulse-group-current"
          >
            {{ t('pulse.group.projectCurrent') }}
          </span>
          <span class="pulse-group-count pulse-mono">{{ count }}</span>
        </button>
      </template>

      <template #resource="{ resource }">
        <div
          v-if="resourceMeta(resource)"
          class="pulse-lane-head"
          :class="{
            'is-nested': resourceMeta(resource)!.nested,
            'is-completed': resourceMeta(resource)!.completed,
          }"
          :data-lane-id="resourceMeta(resource)!.lane.conversationId"
          :data-lane-needs="isNeedsLane(resourceMeta(resource)!.lane) ? 'true' : undefined"
          :data-lane-completed="resourceMeta(resource)!.completed ? 'true' : undefined"
        >
          <CornerDownRightIcon
            v-if="resourceMeta(resource)!.nested"
            :size="13"
            class="pulse-nested-prefix"
            aria-hidden="true"
          />
          <StageIcon
            :stage="laneStage(resourceMeta(resource)!.lane)"
            :pull-request-state="lanePullRequestState(resourceMeta(resource)!.lane)"
          />
          <button
            type="button"
            class="pulse-lane-title"
            :title="
              resourceMeta(resource)!.lane.role === 'coordinator'
                ? t('pulse.openCoordinator')
                : t('pulse.openThread', { title: laneTitle(resourceMeta(resource)!.lane) })
            "
            @click.stop="emit('openLane', resourceMeta(resource)!.lane)"
          >
            {{ laneTitle(resourceMeta(resource)!.lane) }}
          </button>
          <span
            v-if="laneAlertBadge(resourceMeta(resource)!.lane)"
            class="pulse-lane-alert pulse-mono"
            :class="`is-${laneAlertBadge(resourceMeta(resource)!.lane)!.tone}`"
          >
            {{ laneAlertBadge(resourceMeta(resource)!.lane)!.text }}
          </span>
          <span
            v-if="
              scope === 'all' &&
              resourceMeta(resource)!.completed &&
              resourceMeta(resource)!.lane.projectName
            "
            class="pulse-lane-project"
          >
            {{ resourceMeta(resource)!.lane.projectName }}
          </span>
        </div>
      </template>

      <template #bar="{ task, width }">
        <span v-if="width >= 42" class="pulse-span-text">{{ task.title }}</span>
      </template>

      <template #bar-tooltip="{ task }">
        <div v-if="taskMetaById.get(task.id)" class="pulse-tip-content">
          <div class="pulse-tip-head">
            {{ laneTitle(taskMetaById.get(task.id)!.lane) }} ·
            {{ t(`pulse.stage.${taskMetaById.get(task.id)!.visualKind}`) }}
          </div>
          <div v-if="taskMetaById.get(task.id)!.span.label" class="pulse-tip-sub">
            {{ taskMetaById.get(task.id)!.span.label }}
          </div>
          <div v-if="taskMetaById.get(task.id)!.liveCommand" class="pulse-tip-detail pulse-mono">
            {{ t('pulse.tip.liveCommand', { command: taskMetaById.get(task.id)!.liveCommand! }) }}
          </div>
          <div class="pulse-tip-meta pulse-mono">
            {{ spanTooltipMeta(taskMetaById.get(task.id)!) }}
          </div>
        </div>
      </template>

      <template #marker="{ marker }">
        <span
          class="pulse-marker-diamond"
          :class="`is-${markerMetaById.get(marker.id ?? '')?.rawTone ?? 'primary'}`"
          :data-marker-kind="markerMetaById.get(marker.id ?? '')?.marker.kind"
          aria-hidden="true"
        />
      </template>

      <template #marker-tooltip="{ marker }">
        <div v-if="markerMetaById.get(marker.id ?? '')" class="pulse-tip-content">
          <div class="pulse-tip-head">
            {{ laneTitle(markerMetaById.get(marker.id ?? '')!.lane) }}
          </div>
          <div class="pulse-tip-sub">
            {{ markerTooltipSub(markerMetaById.get(marker.id ?? '')!.marker) }}
          </div>
          <div class="pulse-tip-meta pulse-mono">
            {{
              t('pulse.tip.at', {
                time: formatClockShort(
                  markerMetaById.get(marker.id ?? '')!.marker.at,
                  viewStart,
                  viewEnd,
                  locale,
                ),
              })
            }}
          </div>
        </div>
      </template>

      <template #overlay="canvasScope">
        <template v-for="overlay in [handoffOverlayForScope(canvasScope)]" :key="overlay ? 1 : 0">
          <svg
            v-if="overlay"
            class="pulse-handoff-svg"
            data-pulse-handoff-svg
            :style="{
              left: `${overlay.left}px`,
              width: `${overlay.width}px`,
              height: `${overlay.height}px`,
            }"
            :viewBox="`${overlay.left} 0 ${overlay.width} ${overlay.height}`"
          >
            <g v-for="arc in overlay.arcs" :key="arc.key" data-pulse-handoff-arc>
              <DouTooltip follow-cursor :show-delay="80" :hide-delay="40">
                <path class="pulse-handoff-hit" :d="arc.d" />
                <template #content>
                  <div class="pulse-tip-content">
                    <div class="pulse-tip-head">{{ t(`pulse.handoff.${arc.tone}`) }}</div>
                    <div v-if="arc.handoff.label" class="pulse-tip-sub">
                      {{ arc.handoff.label }}
                    </div>
                    <div class="pulse-tip-meta pulse-mono">
                      {{
                        t('pulse.tip.at', {
                          time: formatClockShort(arc.handoff.at, viewStart, viewEnd, locale),
                        })
                      }}
                    </div>
                  </div>
                </template>
              </DouTooltip>
              <path class="pulse-handoff-path" :class="`is-${arc.tone}`" :d="arc.d" />
              <circle
                class="pulse-handoff-dot"
                :class="`is-${arc.tone}`"
                :cx="arc.x"
                :cy="arc.y2"
                r="3.5"
              />
            </g>
          </svg>
        </template>
      </template>
    </DouScheduler>

    <div
      v-if="$slots.empty"
      class="pulse-empty-layer"
      :style="{ top: `${emptyLayerTopPx}px`, left: `${emptyLayerLeftPx}px` }"
    >
      <slot name="empty" />
    </div>
  </div>
</template>

<style scoped>
.pulse-canvas {
  position: relative;
  display: flex;
  flex: 1;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  overflow: hidden;
  background: var(--dou-color-bg-surface);
  user-select: none;
  -webkit-user-select: none;
}

.pulse-scheduler {
  flex: 1;
  height: 100%;
  min-width: 0;
  min-height: 0;
}

.pulse-mono {
  font-family: var(--dou-font-family-mono);
  font-variant-numeric: tabular-nums;
}

/* Top concurrency watermark rail */
.pulse-rail-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  box-sizing: border-box;
  width: 100%;
  padding: 0 12px;
  font-size: 11.5px;
  color: var(--dou-color-text-secondary);
  white-space: nowrap;
  overflow: hidden;
}

.pulse-rail-title {
  font-weight: 500;
  overflow: hidden;
  text-overflow: ellipsis;
}

.pulse-slot-value {
  flex: none;
  font-size: 11.5px;
  font-weight: 500;
  color: var(--dou-color-text-secondary);
}

.pulse-slot-value.is-full {
  color: var(--dou-color-warning-text);
}

.pulse-rail-track {
  position: relative;
  width: 100%;
}

.pulse-ribbon-bar {
  position: absolute;
  bottom: 3px;
  border-radius: 2px 2px 0 0;
  transition:
    height 0.16s ease,
    background-color 0.12s ease;
}

.pulse-ribbon-bar.is-normal {
  background: color-mix(in srgb, var(--dou-color-primary) 38%, transparent);
}

.pulse-ribbon-bar.is-normal:hover {
  background: color-mix(in srgb, var(--dou-color-primary) 58%, transparent);
}

.pulse-ribbon-bar.is-full {
  background: color-mix(in srgb, var(--dou-color-warning) 52%, transparent);
}

.pulse-ribbon-bar.is-full:hover {
  background: color-mix(in srgb, var(--dou-color-warning) 70%, transparent);
}

/* Group headers */
.pulse-group-btn {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  width: 100%;
  min-width: 0;
  padding: 0;
  border: 0;
  background: transparent;
  color: var(--dou-color-text-secondary);
  font: inherit;
  font-size: 11.5px;
  font-weight: 600;
  text-align: left;
  cursor: pointer;
}

.pulse-group-btn.is-completed {
  font-weight: 400;
}

.pulse-group-btn.is-completed .pulse-group-title {
  flex-shrink: 0;
}

.pulse-group-btn:focus-visible {
  outline: 2px solid var(--dou-color-focus);
  outline-offset: 1px;
  border-radius: 3px;
}

.pulse-group-icon {
  flex: none;
  width: 13px;
  height: 13px;
  color: var(--dou-color-text-tertiary);
}

.pulse-group-title {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.pulse-group-title.is-needs {
  color: var(--dou-color-warning-text);
}

.pulse-group-current {
  flex: none;
  font-size: 11px;
  font-weight: 500;
  color: var(--dou-color-primary-text);
}

.pulse-group-count {
  flex: none;
  font-size: 11px;
  font-weight: 500;
  color: var(--dou-color-text-tertiary);
}

.pulse-completed-names {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 11px;
  color: var(--dou-color-text-tertiary);
}

/* Lane labels */
.pulse-scheduler :deep(.dou-gantt__tr:not(.is-group) .dou-gantt__toggle-space) {
  display: none;
}

.pulse-scheduler :deep(.dou-gantt__tr.is-coordinator .dou-gantt__td.is-title) {
  padding-left: 12px;
}

.pulse-lane-head {
  display: flex;
  align-items: center;
  gap: 7px;
  box-sizing: border-box;
  width: 100%;
  min-width: 0;
}

.pulse-lane-head.is-nested {
  padding-left: 12px;
}

.pulse-lane-title {
  flex: 1;
  min-width: 0;
  padding: 0;
  border: 0;
  background: transparent;
  color: var(--dou-color-text);
  font: inherit;
  font-size: 12.5px;
  font-weight: 500;
  text-align: left;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  cursor: pointer;
}

.pulse-lane-title:hover {
  color: var(--dou-color-primary-text);
  text-decoration: underline;
  text-underline-offset: 2px;
}

.pulse-lane-title:focus-visible {
  outline: 2px solid var(--dou-color-focus);
  outline-offset: 1px;
  border-radius: 3px;
}

.pulse-lane-head.is-nested .pulse-lane-title {
  font-size: 12px;
  font-weight: 400;
  color: var(--dou-color-text-secondary);
}

.pulse-nested-prefix {
  flex: none;
  color: var(--dou-color-text-tertiary);
}

.pulse-lane-alert {
  flex: none;
  font-size: 11px;
  font-weight: 500;
  white-space: nowrap;
}

.pulse-lane-alert.is-warning {
  color: var(--dou-color-warning-text);
}

.pulse-lane-alert.is-danger {
  color: var(--dou-color-danger-text);
}

.pulse-lane-project {
  flex: none;
  max-width: 88px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 11px;
  color: var(--dou-color-text-tertiary);
}

/* Row semantic tints */
.pulse-scheduler :deep(.dou-gantt__tr.is-coordinator) {
  background-color: color-mix(in srgb, var(--dou-color-bg-muted) 40%, var(--dou-color-bg-surface));
}

.pulse-scheduler :deep(.dou-gantt__tr.is-needs-me) {
  background-color: color-mix(in oklab, var(--dou-color-warning) 4%, var(--dou-color-bg-surface));
}

.pulse-scheduler :deep(.dou-gantt__lane-row.is-needs-me) {
  background-color: color-mix(in oklab, var(--dou-color-warning) 3%, transparent);
}

.pulse-scheduler :deep(.dou-gantt__tr.is-blocked) {
  background-color: color-mix(in oklab, var(--dou-color-danger) 4%, var(--dou-color-bg-surface));
}

.pulse-scheduler :deep(.dou-gantt__lane-row.is-blocked) {
  background-color: color-mix(in oklab, var(--dou-color-danger) 3%, transparent);
}

.pulse-scheduler :deep(.dou-gantt__tr.is-completed),
.pulse-scheduler :deep(.dou-gantt__lane-row.is-completed) {
  opacity: 0.76;
}

.pulse-scheduler :deep(.dou-gantt__tr.is-selected),
.pulse-scheduler :deep(.dou-gantt__lane-row.is-selected) {
  background-color: var(--dou-color-primary-soft);
}

/* 4-group quiet semantic span palette */
.pulse-scheduler :deep(.dou-gantt__bar.pulse-bar) {
  border-radius: 5px;
  box-shadow: none;
  font-size: 11px;
  font-weight: 500;
  cursor: pointer;
}

.pulse-scheduler.is-panning :deep(.dou-gantt__bar.pulse-bar) {
  cursor: grabbing;
}

.pulse-scheduler :deep(.dou-gantt__bar.pulse-bar.is-completed) {
  opacity: 0.76;
}

.pulse-scheduler :deep(.dou-gantt__bar.pulse-bar.is-tone-active) {
  background-color: var(--dou-color-primary-soft);
  border-color: color-mix(in oklab, var(--dou-color-primary) 42%, transparent);
  color: var(--dou-color-primary-text);
}

.pulse-scheduler :deep(.dou-gantt__bar.pulse-bar.is-tone-attention) {
  background-color: var(--dou-color-warning-soft);
  border-color: color-mix(in oklab, var(--dou-color-warning) 48%, transparent);
  color: var(--dou-color-warning-text);
}

.pulse-scheduler :deep(.dou-gantt__bar.pulse-bar.is-tone-danger) {
  background-color: var(--dou-color-danger-soft);
  border-color: color-mix(in oklab, var(--dou-color-danger) 48%, transparent);
  color: var(--dou-color-danger-text);
}

.pulse-scheduler :deep(.dou-gantt__bar.pulse-bar.is-tone-passive) {
  background-color: var(--dou-color-bg-muted);
  border: 1px dashed var(--dou-color-border-strong);
  color: var(--dou-color-text-secondary);
}

.pulse-scheduler :deep(.dou-gantt__bar.pulse-bar.is-coord) {
  background-color: color-mix(in oklab, var(--dou-color-neutral) 7%, var(--dou-color-bg-surface));
  border: 1px solid var(--dou-color-border-strong);
  color: var(--dou-color-text-secondary);
}

.pulse-scheduler :deep(.dou-gantt__bar.pulse-bar:hover) {
  border-color: var(--dou-color-primary);
}

.pulse-scheduler :deep(.dou-gantt__bar.pulse-bar.is-selected) {
  border-color: var(--dou-color-primary);
  box-shadow: 0 0 0 2px color-mix(in oklab, var(--dou-color-focus) 32%, transparent);
}

.pulse-scheduler :deep(.dou-gantt__bar.pulse-span-running) {
  animation: pulse-span-breathe 2.2s ease-in-out infinite;
}

@keyframes pulse-span-breathe {
  0%,
  100% {
    opacity: 0.86;
  }
  50% {
    opacity: 1;
  }
}

.pulse-span-text {
  overflow: hidden;
  text-overflow: ellipsis;
  font-size: 11px;
  font-weight: 500;
}

/* Discrete swimlane event markers */
.pulse-marker-diamond {
  display: block;
  width: 9px;
  height: 9px;
  border-radius: 2px;
  border: 1.5px solid var(--dou-color-bg-surface);
  transform: rotate(45deg);
  transition: transform 0.12s ease;
}

.pulse-scheduler :deep(.dou-gantt__event:hover) .pulse-marker-diamond {
  transform: rotate(45deg) scale(1.3);
}

.pulse-marker-diamond.is-success {
  background: var(--dou-color-success);
}

.pulse-marker-diamond.is-danger {
  background: var(--dou-color-danger);
}

.pulse-marker-diamond.is-warning {
  background: var(--dou-color-warning);
}

.pulse-marker-diamond.is-primary,
.pulse-marker-diamond.is-ci,
.pulse-marker-diamond.is-review {
  background: var(--dou-color-primary);
}

/* Author <-> reviewer handoff Bezier arcs */
.pulse-handoff-svg {
  position: absolute;
  top: 0;
  pointer-events: none;
  overflow: visible;
}

.pulse-handoff-hit {
  fill: none;
  stroke: transparent;
  stroke-width: 10;
  pointer-events: stroke;
  cursor: pointer;
}

.pulse-handoff-path {
  fill: none;
  stroke-width: 1.5;
  stroke-dasharray: 3 2.5;
  opacity: 0.85;
  pointer-events: none;
}

.pulse-handoff-path.is-request {
  stroke: var(--dou-color-primary);
}

.pulse-handoff-path.is-changes {
  stroke: var(--dou-color-warning);
}

.pulse-handoff-path.is-pass {
  stroke: var(--dou-color-success);
}

.pulse-handoff-dot {
  pointer-events: none;
}

.pulse-handoff-dot.is-request {
  fill: var(--dou-color-primary);
}

.pulse-handoff-dot.is-changes {
  fill: var(--dou-color-warning);
}

.pulse-handoff-dot.is-pass {
  fill: var(--dou-color-success);
}

/* Inline empty overlay inside body region */
.pulse-empty-layer {
  position: absolute;
  right: 0;
  bottom: 0;
  z-index: 6;
  display: flex;
  align-items: flex-start;
  justify-content: center;
  padding-top: 16px;
  pointer-events: none;
}

.pulse-empty-layer > :deep(*) {
  pointer-events: auto;
}

/* Tooltip inner structure */
.pulse-tip-content {
  display: flex;
  flex-direction: column;
  gap: 2px;
  max-width: 260px;
}

.pulse-tip-head {
  font-size: 12px;
  font-weight: 600;
}

.pulse-tip-sub {
  font-size: 11.5px;
  opacity: 0.84;
  word-break: break-word;
}

.pulse-tip-detail {
  margin-top: 2px;
  font-size: 11px;
  opacity: 0.92;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.pulse-tip-meta {
  margin-top: 2px;
  font-size: 11px;
  opacity: 0.72;
}

@media (prefers-reduced-motion: reduce) {
  .pulse-scheduler :deep(.dou-gantt__bar.pulse-span-running) {
    animation: none;
  }
}
</style>
