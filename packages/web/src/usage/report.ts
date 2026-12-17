import type { UsageStats as ProtoUsageStats, GetUsageResponse } from '@ariadne/proto'
import { currentServerNow } from '../server-clock'

export type Metric = 'tokens' | 'cost' | 'latency' | 'tools'
export type Group = 'conversation' | 'project' | 'model' | 'tool'
export type Unit = 'USD' | 'CNY'
export interface UsageQuery {
  bounds: number[]
  selected?: number
  projectId?: string
  model?: string
  tool?: string
  conversationId?: string
  through?: number
  metric: '' | 'latency' | 'tools'
  group: Group | 'turn'
}
export interface UsageList {
  page: number
  sort?: { key: string; order: 'asc' | 'desc' } | null
  selected?: string
}
export interface UsageState {
  list: UsageList
  turns: UsageList
  scrollTop?: number
  projectId: string
  model?: string
  days: 1 | 7 | 30
  asOf: number
  through?: number
  selected?: number
  metric: Metric
  group: Group
  tool?: string
  currency: Unit
  conversationId?: string
  trace?: TraceTarget
}
export interface TraceTarget {
  title: string
  tool: string
  projectId: string
  conversationId: string
  from: number
  before: number
  key: string
}
export function usageState(projectId = ''): UsageState {
  return {
    projectId,
    list: { page: 1 },
    turns: { page: 1 },
    days: 7,
    asOf: Math.floor(currentServerNow()),
    metric: 'tokens',
    group: 'conversation',
    currency: 'USD',
  }
}

// Construct calendar days locally. Repeated/skipped hours at a DST boundary
// should not shift the start of the next day or count the same instant twice.
export function usageBounds(days: UsageState['days'], asOf: number) {
  const end = asOf + 1
  const today = new Date(asOf)
  // A local midnight may not exist (e.g. Santiago's spring transition).
  // Don't carry that day's normalized 01:00 back to other dates.
  const midnight = (offset: number) =>
    +new Date(today.getFullYear(), today.getMonth(), today.getDate() + offset)
  const starts: number[] = []
  if (days === 1) {
    for (let at = midnight(0); at < end; at += 3600000) starts.push(at)
  } else {
    for (let i = days - 1; i >= 0; i--) {
      const at = midnight(-i)
      if (!starts.length || at > starts.at(-1)!) starts.push(at)
    }
  }
  return [...starts, end]
}

function fromStats(s: ProtoUsageStats) {
  return {
    input: Number(s.input),
    output: Number(s.output),
    cached: Number(s.cached),
    cacheWrite: Number(s.cacheWrite),
    reasoning: Number(s.reasoning),
    usd: s.usd,
    cny: s.cny,
    usdCount: Number(s.usdCount),
    cnyCount: Number(s.cnyCount),
    count: Number(s.count),
    missingUsage: Number(s.missingUsage),
    partialUsage: Number(s.partialUsage),
    missingCache: Number(s.missingCache),
    compactions: Number(s.compactions),
    retries: Number(s.retries),
    errors: Number(s.errors),
    failedAttempts: Number(s.failedAttempts),
    failedTurns: Number(s.failedTurns),
    compactTokens: Number(s.compactTokens),
    compactUsd: s.compactUsd,
    compactCny: s.compactCny,
    compactUnpriced: Number(s.compactUnpriced),
    samples: Number(s.samples),
    longestMs: Number(s.longestMs),
    medianMs: s.medianMs,
    trace: s.trace
      ? {
          projectId: s.trace.projectId,
          conversationId: s.trace.conversationId,
          key: s.trace.key,
          title: s.trace.title,
          tool: s.trace.tool,
          from: Number(s.trace.from),
          before: Number(s.trace.before),
        }
      : undefined,
  }
}
export function usageReport(data: GetUsageResponse) {
  if (!data.summary) throw new Error('Missing usage summary')
  return {
    through: Number(data.through),
    models: data.models,
    summary: fromStats(data.summary),
    buckets: data.buckets.map(fromStats),
    groups: data.groups.map((g) => ({
      key: g.key,
      projectId: g.projectId,
      title: g.title,
      model: g.model,
      multipleModels: g.multipleModels,
      turn: Number(g.turn),
      at: Number(g.at),
      peakCompactions: Number(g.peakCompactions),
      peakRetries: Number(g.peakRetries),
      stats: fromStats(g.stats!),
    })),
  }
}
export type Stats = ReturnType<typeof fromStats>
export type Report = ReturnType<typeof usageReport>
export type UsageRow = Report['groups'][number]
