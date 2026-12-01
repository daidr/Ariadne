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
  shallowRef,
  useTemplateRef,
  watch,
  type Directive,
} from 'vue'
import StageIcon from '../components/StageIcon.vue'
import { locale, t } from '../i18n'
import {
  buildConcurrencyRailBins,
  buildConcurrencyStepIntervals,
  classifyHandoffTone,
  classifyMarkerTone,
  countLiveSlotOccupancy,
  DEFAULT_LABEL_COL_WIDTH,
  formatClockShortBySpan,
  formatDurationCompact,
  isNeedsLane,
  liveCommandLabel,
  markerToneToDouTone,
  resolveLaneStage,
  resolveSpanToneGroup,
  resolveSpanVisualKind,
  shouldAdvancePulseDocNow,
  shouldAdvancePulseVisualNow,
  spansMultipleDays,
  type PulseConcurrencyStepInterval,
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

interface RunningSpanEntry {
  index: number
  taskId: string
  span: PulseSpan
  lane: PulseLane
  visualKind: PulseSpanVisualKind
  toneGroup: PulseSpanToneGroup
  baseLabel: string
  liveCommand: string | null
  tone: Tone | undefined
  barClass: (string | false)[]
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
const schedulerPpm = ref(0)
const schedulerPanning = ref(false)
const schedulerViewportKey = ref('')
const emptyLayerTopPx = computed(
  () => TIME_HEADER_HEIGHT_PX + RAIL_HEIGHT_PX + schedulerTotalHeight.value,
)
const emptyLayerLeftPx = computed(() =>
  canvasWidth.value > 0 && canvasWidth.value < SCHEDULER_NARROW_WIDTH_PX
    ? 0
    : schedulerTableWidth.value,
)

function currentPpm(): number {
  if (schedulerPpm.value > 0) return schedulerPpm.value
  const spanMin = Math.max(1, props.windowDurationMs / 60_000)
  const widthPx = Math.max(
    360,
    canvasWidth.value > 0 ? canvasWidth.value - schedulerTableWidth.value : 800,
  )
  return widthPx / spanMin
}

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
      () => scheduler.panning.value,
      (panning) => {
        schedulerPanning.value = panning
      },
      { immediate: true },
    )
    watch(
      () => scheduler.ppm.value,
      (ppm) => {
        schedulerPpm.value = ppm
      },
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
    watch(
      () => {
        const vp = scheduler.viewport.value
        return `${vp.start}:${vp.end}:${vp.dayWidth}:${Math.round(vp.width)}`
      },
      (key) => {
        schedulerViewportKey.value = key
      },
      { immediate: true },
    )
    onBeforeUnmount(() => {
      syncDocumentDragLock(false)
      schedulerTotalHeight.value = 0
      schedulerPpm.value = 0
      schedulerPanning.value = false
      schedulerViewportKey.value = ''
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
const viewportSpansMultipleDays = computed(() => spansMultipleDays(props.viewStart, props.viewEnd))

const staticTaskLayout = computed(() => {
  const tasks: GanttTask[] = []
  const metaById = new Map<string, PulseTaskMeta>()
  const runningEntries: RunningSpanEntry[] = []
  const waitingUserStarts: number[] = []

  for (const res of resources.value) {
    if (res.group && collapsedGroupNameSet.value.has(res.group)) continue
    const meta = res.data
    if (!meta) continue
    const lane = meta.lane
    const spans = props.spansByConversation.get(lane.conversationId) ?? []
    const liveCmd = liveCommandText(lane)

    for (const span of spans) {
      const running = span.endedAt === null
      const visualKind = resolveSpanVisualKind(span, lane.role)
      const toneGroup = resolveSpanToneGroup(visualKind)
      const stageText = t(`pulse.stage.${visualKind}`)
      const baseLabel =
        span.label || (running && span.stage === 'working' && liveCmd ? liveCmd : stageText)
      const taskId = String(span.id)
      const tone = spanToneForDou(visualKind, toneGroup)
      const barClass: (string | false)[] = [
        'pulse-bar',
        `is-${visualKind}`,
        `is-tone-${toneGroup}`,
        running && 'pulse-span-running',
        meta.completed && 'is-completed',
      ]

      if (span.endedAt !== null) {
        const endAt = span.endedAt
        const safeEnd = Math.max(span.startedAt + 1, endAt)
        metaById.set(taskId, {
          span,
          lane,
          visualKind,
          toneGroup,
          running: false,
          liveCommand: null,
          endAt,
        })
        tasks.push({
          id: taskId,
          title: baseLabel,
          resource: lane.conversationId,
          start: span.startedAt,
          end: safeEnd,
          tone,
          class: barClass,
        })
      } else {
        const index = tasks.length
        const liveCommand = span.stage === 'working' ? liveCmd : null
        runningEntries.push({
          index,
          taskId,
          span,
          lane,
          visualKind,
          toneGroup,
          baseLabel,
          liveCommand,
          tone,
          barClass,
        })
        if (visualKind === 'waiting_user') {
          waitingUserStarts.push(span.startedAt)
        }
        metaById.set(taskId, {
          span,
          lane,
          visualKind,
          toneGroup,
          running: true,
          liveCommand,
          endAt: span.startedAt + 1,
        })
        tasks.push({
          id: taskId,
          title: baseLabel,
          resource: lane.conversationId,
          start: span.startedAt,
          end: span.startedAt + 1,
          tone,
          class: barClass,
        })
      }
    }
  }

  return {
    tasks,
    metaById,
    runningEntries,
    waitingUserStarts,
    staticDoc: { version: 1, tasks, links: [] } satisfies GanttDocument,
  }
})

const committedTaskNowMs = ref(props.nowMs)

watch([staticTaskLayout, () => props.nowMs, schedulerPpm], ([layout, nextNow], [prevLayout]) => {
  if (layout.runningEntries.length === 0) return
  if (layout !== prevLayout) {
    committedTaskNowMs.value = nextNow
    return
  }
  if (
    shouldAdvancePulseDocNow(
      committedTaskNowMs.value,
      nextNow,
      currentPpm(),
      layout.waitingUserStarts,
    )
  ) {
    committedTaskNowMs.value = nextNow
  }
})

const schedulerDoc = computed<GanttDocument>(() => {
  const base = staticTaskLayout.value
  if (base.runningEntries.length === 0) return base.staticDoc
  const nowAt = committedTaskNowMs.value
  const tasks = base.tasks.slice()
  for (const entry of base.runningEntries) {
    const safeEnd = Math.max(entry.span.startedAt + 1, nowAt)
    const inlineText =
      entry.visualKind === 'waiting_user'
        ? `${entry.baseLabel} ${formatDurationCompact(Math.max(0, nowAt - entry.span.startedAt))}`
        : entry.baseLabel
    tasks[entry.index] = {
      id: entry.taskId,
      title: inlineText,
      resource: entry.lane.conversationId,
      start: entry.span.startedAt,
      end: safeEnd,
      tone: entry.tone,
      class: entry.barClass,
    }
  }
  return { version: 1, tasks, links: [] } satisfies GanttDocument
})

const taskMetaById = computed(() => staticTaskLayout.value.metaById)

const selectedTaskIds = computed<string[]>(() =>
  props.selectedSpanId !== null ? [String(props.selectedSpanId)] : [],
)

function markerTooltipSub(marker: PulseMarker): string {
  const kindLabel = t(`pulse.marker.${marker.kind}`)
  return marker.label ? `${kindLabel} · ${marker.label}` : kindLabel
}

const eventMarkerBundle = computed(() => {
  const list: GanttMarker[] = []
  const metaById = new Map<string, PulseMarkerMeta>()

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

const committedReturnNowMs = ref(props.nowMs)

watch(
  [() => props.lastReturnedAt, () => props.nowMs, schedulerPpm],
  ([lastReturnedAt, nextNow], [prevLastReturnedAt]) => {
    if (lastReturnedAt === null) return
    if (lastReturnedAt !== prevLastReturnedAt) {
      committedReturnNowMs.value = nextNow
      return
    }
    const hadBand = lastReturnedAt < committedReturnNowMs.value
    const hasBand = lastReturnedAt < nextNow
    if (hadBand !== hasBand) {
      committedReturnNowMs.value = nextNow
      return
    }
    if (hasBand && shouldAdvancePulseVisualNow(committedReturnNowMs.value, nextNow, currentPpm())) {
      committedReturnNowMs.value = nextNow
    }
  },
)

const returnBandMarker = computed<GanttMarker | null>(() => {
  if (props.lastReturnedAt === null) return null
  const returnTimeText = formatClockShortBySpan(
    props.lastReturnedAt,
    viewportSpansMultipleDays.value,
    locale.value,
  )
  const label = t('pulse.axis.returnBadge', { time: returnTimeText })
  if (props.lastReturnedAt < committedReturnNowMs.value) {
    return {
      id: 'pulse:return-band',
      date: props.lastReturnedAt,
      endDate: committedReturnNowMs.value,
      label,
      tone: 'primary',
      class: 'pulse-return-band',
    }
  }
  return {
    id: 'pulse:return-band',
    date: props.lastReturnedAt,
    label,
    tone: 'primary',
    class: 'pulse-return-band',
  }
})

const schedulerMarkers = computed<GanttMarker[]>(() => {
  const ret = returnBandMarker.value
  const events = eventMarkerBundle.value.list
  return ret ? [ret, ...events] : events
})
const markerMetaById = computed(() => eventMarkerBundle.value.metaById)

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

const hasLiveConcurrency = computed(() => {
  const pts = props.concurrency.points
  if (pts.length > 0) return pts[pts.length - 1]!.active > 0
  return props.allSpans.some((span) => span.occupiesSlot && span.endedAt === null)
})

const latestActiveConcurrencyEnd = computed(() => {
  const pts = props.concurrency.points
  if (pts.length > 0) {
    let latest = -Infinity
    for (let i = 0; i < pts.length; i++) {
      const curr = pts[i]!
      if (curr.active <= 0) continue
      const next = pts[i + 1]
      if (next && next.at > curr.at && next.at > latest) {
        latest = next.at
      }
    }
    return latest
  }
  let latest = -Infinity
  for (const span of props.allSpans) {
    if (!span.occupiesSlot || span.endedAt === null || span.endedAt <= span.startedAt) continue
    if (span.endedAt > latest) latest = span.endedAt
  }
  return latest
})

const committedRailNowMs = ref(props.nowMs)

watch(
  [() => props.concurrency, () => props.allSpans, () => props.nowMs, schedulerPpm],
  ([concurrency, allSpans, nextNow], [prevConcurrency, prevAllSpans]) => {
    if (concurrency !== prevConcurrency || allSpans !== prevAllSpans) {
      committedRailNowMs.value = nextNow
      return
    }
    if (!hasLiveConcurrency.value) {
      const activeEnd = latestActiveConcurrencyEnd.value
      if (committedRailNowMs.value >= activeEnd) return
      if (
        nextNow >= activeEnd ||
        shouldAdvancePulseVisualNow(committedRailNowMs.value, nextNow, currentPpm())
      ) {
        committedRailNowMs.value = nextNow
      }
      return
    }
    if (shouldAdvancePulseVisualNow(committedRailNowMs.value, nextNow, currentPpm())) {
      committedRailNowMs.value = nextNow
    }
  },
)

const railStepIntervals = computed(() =>
  buildConcurrencyStepIntervals(props.concurrency, props.allSpans, committedRailNowMs.value),
)

interface RailBarsCache {
  start: number
  end: number
  nowMs: number
  height: number
  totalWidth: number
  xStart: number | null
  xEnd: number | null
  concurrency: PulseConcurrency
  intervals: readonly PulseConcurrencyStepInterval[]
  bars: RenderedRailBar[]
}

let lastRailBarsCache: RailBarsCache | null = null
let currentRailBinsByStart = new Map<number, PulseRailBin>()

function railBarsForScope(scope: SchedulerRailScope): RenderedRailBar[] {
  const { start, end } = visibleRangeForViewport(scope.viewport)
  const nowMs = committedRailNowMs.value
  const intervals = railStepIntervals.value
  const xStart = scope.xOf(start)
  const xEnd = scope.xOf(end)

  if (
    lastRailBarsCache &&
    lastRailBarsCache.start === start &&
    lastRailBarsCache.end === end &&
    lastRailBarsCache.nowMs === nowMs &&
    lastRailBarsCache.height === scope.height &&
    lastRailBarsCache.totalWidth === scope.totalWidth &&
    lastRailBarsCache.xStart === xStart &&
    lastRailBarsCache.xEnd === xEnd &&
    lastRailBarsCache.concurrency === props.concurrency &&
    lastRailBarsCache.intervals === intervals
  ) {
    return lastRailBarsCache.bars
  }

  const bins = buildConcurrencyRailBins(
    props.concurrency,
    props.allSpans,
    start,
    end,
    nowMs,
    56,
    intervals,
  )
  const maxBarHeight = Math.max(8, scope.height - 8)
  const out: RenderedRailBar[] = []
  const byStart = new Map<number, PulseRailBin>()
  for (const bin of bins) {
    const left = scope.xOf(bin.start)
    const right = scope.xOf(bin.end)
    if (left === null || right === null) continue
    byStart.set(bin.start, bin)
    out.push({
      bin,
      left,
      width: Math.max(2, right - left - 2),
      heightPx: Math.max(4, Math.round(bin.ratio * maxBarHeight)),
    })
  }
  currentRailBinsByStart = byStart
  lastRailBarsCache = {
    start,
    end,
    nowMs,
    height: scope.height,
    totalWidth: scope.totalWidth,
    xStart,
    xEnd,
    concurrency: props.concurrency,
    intervals,
    bars: out,
  }
  return out
}

let currentHandoffArcsByKey = new Map<string, RenderedHandoffArc>()

function isHoverPointer(event: PointerEvent): boolean {
  return event.pointerType !== 'touch' && event.pointerType !== 'pen'
}

function createDelegatedTooltip<T>(resolveTarget: (target: EventTarget | null) => T | null) {
  const hovered = shallowRef<T | null>(null)
  const rendered = shallowRef<T | null>(null)
  const open = ref(false)
  let showTimer: ReturnType<typeof setTimeout> | undefined
  let hideTimer: ReturnType<typeof setTimeout> | undefined

  function clearTimers() {
    if (showTimer !== undefined) {
      clearTimeout(showTimer)
      showTimer = undefined
    }
    if (hideTimer !== undefined) {
      clearTimeout(hideTimer)
      hideTimer = undefined
    }
  }

  function hideImmediately(clearRendered = false) {
    clearTimers()
    open.value = false
    hovered.value = null
    if (clearRendered) rendered.value = null
  }

  function scheduleHide() {
    if (showTimer !== undefined) {
      clearTimeout(showTimer)
      showTimer = undefined
    }
    if (!open.value) {
      hovered.value = null
      return
    }
    if (hideTimer === undefined) {
      hideTimer = setTimeout(() => {
        hideTimer = undefined
        open.value = false
        hovered.value = null
      }, 40)
    }
  }

  function onPointerOver(event: PointerEvent) {
    if (!isHoverPointer(event) || schedulerPanning.value) return
    const item = resolveTarget(event.target)
    if (!item) {
      scheduleHide()
      return
    }
    if (hideTimer !== undefined) {
      clearTimeout(hideTimer)
      hideTimer = undefined
    }
    hovered.value = item
    rendered.value = item
    if (open.value) return
    if (showTimer === undefined) {
      showTimer = setTimeout(() => {
        showTimer = undefined
        if (hovered.value && !schedulerPanning.value) {
          open.value = true
        }
      }, 80)
    }
  }

  function onPointerOut(event: PointerEvent) {
    if (!isHoverPointer(event)) return
    if (resolveTarget(event.relatedTarget)) return
    scheduleHide()
  }

  function onPointerLeave(event: PointerEvent) {
    if (!isHoverPointer(event)) return
    scheduleHide()
  }

  watch(open, (isOpen) => {
    if (!isOpen) {
      clearTimers()
      hovered.value = null
    }
  })

  return {
    hovered,
    rendered,
    open,
    clearTimers,
    hideImmediately,
    onPointerOver,
    onPointerOut,
    onPointerLeave,
  }
}

const railTip = createDelegatedTooltip<PulseRailBin>((target) => {
  if (!(target instanceof Element)) return null
  const raw = target.closest('[data-rail-bin-start]')?.getAttribute('data-rail-bin-start')
  if (!raw) return null
  const start = Number(raw)
  return Number.isFinite(start) ? (currentRailBinsByStart.get(start) ?? null) : null
})

const handoffTip = createDelegatedTooltip<RenderedHandoffArc>((target) => {
  if (!(target instanceof Element)) return null
  const key = target.closest('[data-handoff-key]')?.getAttribute('data-handoff-key')
  return key ? (currentHandoffArcsByKey.get(key) ?? null) : null
})

const vResetHandoffTip: Directive = {
  beforeUnmount() {
    handoffTip.hideImmediately(true)
  },
}

function hideDelegatedTips() {
  railTip.hideImmediately()
  handoffTip.hideImmediately()
}

watch(schedulerPanning, (panning) => {
  if (panning) hideDelegatedTips()
})

watch(schedulerViewportKey, () => {
  hideDelegatedTips()
})

watch([() => props.viewStart, () => props.viewEnd], () => {
  hideDelegatedTips()
})

watch(
  () => resources.value.map((res) => `${res.id}:${res.group ?? ''}`).join('|'),
  () => {
    handoffTip.hideImmediately()
  },
)

watch(railStepIntervals, (intervals) => {
  if (intervals.length === 0) railTip.hideImmediately(true)
})

watch(
  () => props.handoffs,
  (list) => {
    if (list.length === 0) {
      handoffTip.hideImmediately(true)
      return
    }
    const current = handoffTip.hovered.value
    if (
      current &&
      !list.some(
        (handoff) =>
          `${handoff.seq}:${handoff.fromConversationId}:${handoff.toConversationId}` ===
          current.key,
      )
    ) {
      handoffTip.hideImmediately()
    }
  },
)

watch(collapsedGroups, () => {
  handoffTip.hideImmediately()
})

function handoffOverlayForScope(scope: SchedulerCanvasScope): HandoffOverlayModel | null {
  if (!props.handoffs.length || scope.totalHeight <= 0) {
    currentHandoffArcsByKey = new Map()
    return null
  }
  const { start, end } = visibleRangeForViewport(scope.viewport)
  const arcs: RenderedHandoffArc[] = []
  const byKey = new Map<string, RenderedHandoffArc>()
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
    const arc: RenderedHandoffArc = {
      key: `${handoff.seq}:${handoff.fromConversationId}:${handoff.toConversationId}`,
      handoff,
      tone: classifyHandoffTone(handoff),
      d,
      x,
      y2,
    }
    arcs.push(arc)
    byKey.set(arc.key, arc)
  }

  currentHandoffArcsByKey = byKey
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
  const endAt = meta.running ? props.nowMs : meta.endAt
  const startText = formatClockShortBySpan(
    meta.span.startedAt,
    viewportSpansMultipleDays.value,
    locale.value,
  )
  const endText = meta.running
    ? t('pulse.tip.running')
    : formatClockShortBySpan(endAt, viewportSpansMultipleDays.value, locale.value)
  const durText = formatDurationCompact(Math.max(0, endAt - meta.span.startedAt))
  return t('pulse.tip.duration', { start: startText, end: endText, duration: durText })
}

function ribbonTooltipSub(bin: PulseRailBin): string {
  const time = formatClockShortBySpan(bin.midAt, viewportSpansMultipleDays.value, locale.value)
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
  hideDelegatedTips()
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
  railTip.clearTimers()
  handoffTip.clearTimers()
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
    @wheel.passive="hideDelegatedTips"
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
        <DouTooltip
          v-model:open="railTip.open.value"
          follow-cursor
          :disabled="!railTip.hovered.value || schedulerPanning"
          :show-delay="80"
          :hide-delay="40"
        >
          <div
            class="pulse-rail-track"
            :style="{ height: `${railScope.height}px` }"
            @pointerover="railTip.onPointerOver"
            @pointerout="railTip.onPointerOut"
            @pointerleave="railTip.onPointerLeave"
          >
            <div
              v-for="item in railBarsForScope(railScope)"
              :key="item.bin.start"
              class="pulse-ribbon-bar"
              :class="item.bin.full ? 'is-full' : 'is-normal'"
              :data-rail-bin-start="item.bin.start"
              :style="{
                left: `${item.left}px`,
                width: `${item.width}px`,
                height: `${item.heightPx}px`,
              }"
            />
          </div>
          <template #content>
            <div v-if="railTip.rendered.value" class="pulse-tip-content">
              <div class="pulse-tip-head">
                {{
                  t('pulse.ribbon.tipTitle', {
                    active: railTip.rendered.value.active,
                    slots: railTip.rendered.value.slots,
                  })
                }}
              </div>
              <div class="pulse-tip-sub">{{ ribbonTooltipSub(railTip.rendered.value) }}</div>
            </div>
          </template>
        </DouTooltip>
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
                time: formatClockShortBySpan(
                  markerMetaById.get(marker.id ?? '')!.marker.at,
                  viewportSpansMultipleDays,
                  locale,
                ),
              })
            }}
          </div>
        </div>
      </template>

      <template #overlay="canvasScope">
        <template v-for="overlay in [handoffOverlayForScope(canvasScope)]" :key="overlay ? 1 : 0">
          <DouTooltip
            v-if="overlay"
            v-model:open="handoffTip.open.value"
            follow-cursor
            :disabled="!handoffTip.hovered.value || schedulerPanning"
            :show-delay="80"
            :hide-delay="40"
          >
            <svg
              v-reset-handoff-tip
              class="pulse-handoff-svg"
              data-pulse-handoff-svg
              :style="{
                left: `${overlay.left}px`,
                width: `${overlay.width}px`,
                height: `${overlay.height}px`,
              }"
              :viewBox="`${overlay.left} 0 ${overlay.width} ${overlay.height}`"
              @pointerover="handoffTip.onPointerOver"
              @pointerout="handoffTip.onPointerOut"
              @pointerleave="handoffTip.onPointerLeave"
            >
              <g v-for="arc in overlay.arcs" :key="arc.key" data-pulse-handoff-arc>
                <path class="pulse-handoff-hit" :data-handoff-key="arc.key" :d="arc.d" />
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
            <template #content>
              <div v-if="handoffTip.rendered.value" class="pulse-tip-content">
                <div class="pulse-tip-head">
                  {{ t(`pulse.handoff.${handoffTip.rendered.value.tone}`) }}
                </div>
                <div v-if="handoffTip.rendered.value.handoff.label" class="pulse-tip-sub">
                  {{ handoffTip.rendered.value.handoff.label }}
                </div>
                <div class="pulse-tip-meta pulse-mono">
                  {{
                    t('pulse.tip.at', {
                      time: formatClockShortBySpan(
                        handoffTip.rendered.value.handoff.at,
                        viewportSpansMultipleDays,
                        locale,
                      ),
                    })
                  }}
                </div>
              </div>
            </template>
          </DouTooltip>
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
