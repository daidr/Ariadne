import type { MessageKey } from '@ariadne/i18n'
import {
  ActivityIcon,
  AlertTriangleIcon,
  CheckIcon,
  ClockIcon,
  CoinsIcon,
  CpuIcon,
  DatabaseIcon,
  FlameIcon,
  GaugeIcon,
  GitBranchIcon,
  GlobeIcon,
  HashIcon,
  LayersIcon,
  PlugIcon,
  RefreshIcon,
  ShieldIcon,
  SparklesIcon,
  TerminalIcon,
  ZapIcon,
} from '@dou-ui/icons'
import type { Component } from 'vue'
import type {
  StatusBarAlign,
  StatusBarEntryConfig,
  StatusBarItemView,
  StatusBarProviderView,
  StatusBarScope,
  StatusBarTone,
} from '../api'
import { lt, t } from '../i18n'

export const STATUS_BAR_PLUGIN_PREFIX = 'plugin:'

export const STATUS_BAR_ICONS: Readonly<Record<string, Component>> = {
  bolt: ZapIcon,
  gauge: GaugeIcon,
  layers: LayersIcon,
  coins: CoinsIcon,
  'git-branch': GitBranchIcon,
  sparkles: SparklesIcon,
  activity: ActivityIcon,
  clock: ClockIcon,
  plug: PlugIcon,
  alert: AlertTriangleIcon,
  check: CheckIcon,
  globe: GlobeIcon,
  terminal: TerminalIcon,
  flame: FlameIcon,
  shield: ShieldIcon,
  database: DatabaseIcon,
  cpu: CpuIcon,
  hash: HashIcon,
  refresh: RefreshIcon,
}

export interface BuiltinStatusBarMeta {
  id: string
  titleKey: MessageKey
  icon: string
  defaultEnabled: boolean
  defaultScope: StatusBarScope
  defaultAlign: StatusBarAlign
  previewText: string
  previewTone: StatusBarTone
}

export const BUILTIN_STATUS_BAR_LIST: readonly BuiltinStatusBarMeta[] = [
  {
    id: 'builtin.ttft',
    titleKey: 'statusBar.builtin.ttft',
    icon: 'bolt',
    defaultEnabled: true,
    defaultScope: 'all',
    defaultAlign: 'left',
    previewText: 'TTFT 0.8s',
    previewTone: 'neutral',
  },
  {
    id: 'builtin.tps',
    titleKey: 'statusBar.builtin.tps',
    icon: 'gauge',
    defaultEnabled: true,
    defaultScope: 'all',
    defaultAlign: 'left',
    previewText: '64.2 tok/s',
    previewTone: 'primary',
  },
  {
    id: 'builtin.context',
    titleKey: 'statusBar.builtin.context',
    icon: 'layers',
    defaultEnabled: true,
    defaultScope: 'all',
    defaultAlign: 'left',
    previewText: 'Ctx 42%',
    previewTone: 'neutral',
  },
  {
    id: 'builtin.cost',
    titleKey: 'statusBar.builtin.cost',
    icon: 'coins',
    defaultEnabled: true,
    defaultScope: 'all',
    defaultAlign: 'left',
    previewText: '$0.18',
    previewTone: 'neutral',
  },
  {
    id: 'builtin.branch',
    titleKey: 'statusBar.builtin.branch',
    icon: 'git-branch',
    defaultEnabled: true,
    defaultScope: 'thread',
    defaultAlign: 'left',
    previewText: 'feat/status-bar',
    previewTone: 'neutral',
  },
  {
    id: 'builtin.cache_rate',
    titleKey: 'statusBar.builtin.cacheRate',
    icon: 'sparkles',
    defaultEnabled: false,
    defaultScope: 'all',
    defaultAlign: 'left',
    previewText: '78%',
    previewTone: 'success',
  },
  {
    id: 'builtin.tokens',
    titleKey: 'statusBar.builtin.tokens',
    icon: 'hash',
    defaultEnabled: false,
    defaultScope: 'all',
    defaultAlign: 'left',
    previewText: '↑84k ↓12k',
    previewTone: 'neutral',
  },
  {
    id: 'builtin.model',
    titleKey: 'statusBar.builtin.model',
    icon: 'cpu',
    defaultEnabled: false,
    defaultScope: 'all',
    defaultAlign: 'right',
    previewText: 'claude-sonnet',
    previewTone: 'neutral',
  },
  {
    id: 'builtin.active_threads',
    titleKey: 'statusBar.builtin.activeThreads',
    icon: 'activity',
    defaultEnabled: false,
    defaultScope: 'coordinator',
    defaultAlign: 'right',
    previewText: '3 active',
    previewTone: 'primary',
  },
]

const BUILTIN_BY_ID = new Map<string, BuiltinStatusBarMeta>(
  BUILTIN_STATUS_BAR_LIST.map((item) => [item.id, item]),
)

export function builtinStatusBarMeta(id: string): BuiltinStatusBarMeta | undefined {
  return BUILTIN_BY_ID.get(id)
}

export function isBuiltinStatusBarId(id: string): boolean {
  return BUILTIN_BY_ID.has(id)
}

export function pluginKindFromEntryId(id: string): string | null {
  if (!id.startsWith(STATUS_BAR_PLUGIN_PREFIX)) return null
  const kind = id.slice(STATUS_BAR_PLUGIN_PREFIX.length)
  return kind || null
}

export function defaultBuiltinEntries(): StatusBarEntryConfig[] {
  return BUILTIN_STATUS_BAR_LIST.map((item) => ({
    id: item.id,
    enabled: item.defaultEnabled,
    scope: item.defaultScope,
    align: item.defaultAlign,
  }))
}

export function statusBarIconComponent(name?: string): Component | null {
  if (!name) return null
  return STATUS_BAR_ICONS[name] ?? null
}

export function statusBarEntryTitle(
  id: string,
  providers: readonly StatusBarProviderView[],
): string {
  const builtin = BUILTIN_BY_ID.get(id)
  if (builtin) return t(builtin.titleKey)
  const kind = pluginKindFromEntryId(id)
  if (kind) {
    const provider = providers.find((item) => item.kind === kind)
    if (provider) return lt(provider.title) ?? provider.kind
    return kind
  }
  return id
}

export function statusBarEntryIcon(id: string): Component {
  const builtin = BUILTIN_BY_ID.get(id)
  if (builtin) return STATUS_BAR_ICONS[builtin.icon] ?? PlugIcon
  return PlugIcon
}

export function scopeMatchesRole(scope: StatusBarScope, role: 'thread' | 'coordinator'): boolean {
  return scope === 'all' || scope === role
}

export interface StatusBarLayoutOptions {
  gap?: number
  sideGap?: number
  overflowTriggerWidth?: number
  controlsWidth?: number
  minFirstItemWidth?: number
}

export interface StatusBarLayoutResult {
  left: StatusBarItemView[]
  right: StatusBarItemView[]
  overflow: StatusBarItemView[]
}

/**
 * Splits priority-ordered status bar items into visible left/right groups and an
 * overflow list so the bar stays strictly single-line at any container width.
 */
export function computeVisibleStatusBarItems(
  items: readonly StatusBarItemView[],
  widths: ReadonlyMap<string, number>,
  containerWidth: number,
  options: StatusBarLayoutOptions = {},
): StatusBarLayoutResult {
  if (items.length === 0) {
    return { left: [], right: [], overflow: [] }
  }
  const gap = options.gap ?? 10
  const sideGap = options.sideGap ?? 14
  const overflowTriggerWidth = options.overflowTriggerWidth ?? 34
  const controlsWidth = options.controlsWidth ?? 22
  const minFirstItemWidth = options.minFirstItemWidth ?? 48

  if (containerWidth <= 0) {
    return partitionByAlign(items, [])
  }

  // Ensure every item has a sensible measured width; if measurements are not ready yet, keep all visible.
  let allMeasured = true
  const itemWidths: number[] = []
  for (const item of items) {
    const measured = widths.get(item.id)
    if (measured === undefined || measured <= 0) {
      allMeasured = false
      break
    }
    itemWidths.push(measured)
  }
  if (!allMeasured) {
    return partitionByAlign(items, [])
  }

  const budget = Math.max(0, containerWidth - controlsWidth)
  const fullLeftCount = items.filter((item) => item.align !== 'right').length
  const fullRightCount = items.length - fullLeftCount
  const fullWidth = computeGroupWidth(itemWidths, fullLeftCount, fullRightCount, gap, sideGap)
  if (fullWidth <= budget) {
    return partitionByAlign(items, [])
  }

  const effectiveBudget = Math.max(0, budget - overflowTriggerWidth - gap)
  const visible: StatusBarItemView[] = []
  const overflow: StatusBarItemView[] = []
  let usedWidths = 0
  let leftCount = 0
  let rightCount = 0
  let overflowing = false

  for (let i = 0; i < items.length; i++) {
    const item = items[i]!
    const width = itemWidths[i]!
    if (overflowing) {
      overflow.push(item)
      continue
    }
    const nextLeft = item.align === 'right' ? leftCount : leftCount + 1
    const nextRight = item.align === 'right' ? rightCount + 1 : rightCount
    const nextTotal = totalSpan(usedWidths + width, nextLeft, nextRight, gap, sideGap)
    if (nextTotal <= effectiveBudget) {
      visible.push(item)
      usedWidths += width
      leftCount = nextLeft
      rightCount = nextRight
    } else if (visible.length === 0 && effectiveBudget >= minFirstItemWidth) {
      // Keep the highest-priority item with CSS ellipsis rather than collapsing everything.
      visible.push(item)
      overflowing = true
    } else {
      overflowing = true
      overflow.push(item)
    }
  }

  return partitionByAlign(visible, overflow)
}

function computeGroupWidth(
  widths: readonly number[],
  leftCount: number,
  rightCount: number,
  gap: number,
  sideGap: number,
): number {
  let sum = 0
  for (const w of widths) sum += w
  return totalSpan(sum, leftCount, rightCount, gap, sideGap)
}

function totalSpan(
  sumWidths: number,
  leftCount: number,
  rightCount: number,
  gap: number,
  sideGap: number,
): number {
  const count = leftCount + rightCount
  if (count === 0) return 0
  const innerGaps = Math.max(0, leftCount - 1) * gap + Math.max(0, rightCount - 1) * gap
  const betweenSides = leftCount > 0 && rightCount > 0 ? sideGap : 0
  return sumWidths + innerGaps + betweenSides
}

function partitionByAlign(
  visible: readonly StatusBarItemView[],
  overflow: StatusBarItemView[],
): StatusBarLayoutResult {
  const left: StatusBarItemView[] = []
  const right: StatusBarItemView[] = []
  for (const item of visible) {
    if (item.align === 'right') right.push(item)
    else left.push(item)
  }
  return { left, right, overflow }
}
