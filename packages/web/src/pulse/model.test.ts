import type {
  AllNeedsMeResult,
  AttentionView,
  NeedsMeItem,
  PulseConcurrency,
  PulseLane,
  PulseMarker,
  PulseSpan,
} from '@ariadne/core'
import { describe, expect, test } from 'vitest'
import {
  buildAxisTicks,
  buildConcurrencyBars,
  buildConcurrencyRailBins,
  buildConcurrencyStepIntervals,
  buildPulseFeed,
  classifyHandoffTone,
  classifyMarkerTone,
  computeAxisHeaderLayout,
  computeFetchBounds,
  computeLiveViewport,
  computePulseTickIntervalMs,
  filterAndPartitionLanes,
  formatClockShort,
  formatClockShortBySpan,
  formatDurationCompact,
  isNeedsLane,
  isPulseRelevantEvent,
  markerToneToDouTone,
  MAX_RETENTION_MS,
  MAX_VIEW_SPAN_MS,
  MIN_VIEW_SPAN_MS,
  needsRefetch,
  panViewport,
  resolveLaneAttentions,
  resolveLaneStage,
  resolveLaneThreadSummary,
  resolveSpanToneGroup,
  resolveSpanVisualKind,
  shouldAdvancePulseDocNow,
  shouldAdvancePulseVisualNow,
  WINDOW_DURATION_MS,
  zoomViewport,
  type PulseClockTickInput,
  type PulseNodeMeta,
} from './model'

const MINUTE = 60_000
const HOUR = 60 * MINUTE
const NOW = 1_795_700_000_000

function lane(partial: Partial<PulseLane> & { conversationId: string }): PulseLane {
  return {
    projectId: 'prj_1',
    projectName: 'Ariadne',
    title: partial.conversationId,
    role: 'worker',
    reviewOf: null,
    stage: 'working',
    completed: false,
    attentionId: null,
    liveCommand: null,
    liveTail: null,
    lastHeadline: null,
    activeAt: NOW - 2 * MINUTE,
    ...partial,
  }
}

function span(partial: Partial<PulseSpan> & { id: number; conversationId: string }): PulseSpan {
  return {
    projectId: 'prj_1',
    stage: 'working',
    occupiesSlot: true,
    startedAt: NOW - 15 * MINUTE,
    endedAt: null,
    seqStart: 1,
    seqEnd: null,
    label: '',
    ...partial,
  }
}

describe('pulse viewport math', () => {
  test('computeLiveViewport reserves a 4% right lead buffer', () => {
    const vp = computeLiveViewport(NOW, WINDOW_DURATION_MS['1h'])
    expect(vp.viewEnd - vp.viewStart).toBe(HOUR)
    expect(vp.viewEnd).toBeCloseTo(NOW + HOUR * 0.04, 0)
  })

  test('zoomViewport preserves anchor timestamp and clamps span within 5m..24h', () => {
    const initial = computeLiveViewport(NOW, HOUR)
    const anchorRatio = 0.5
    const anchorBefore = initial.viewStart + anchorRatio * (initial.viewEnd - initial.viewStart)

    const zoomedIn = zoomViewport(initial.viewStart, initial.viewEnd, anchorRatio, 0.5, NOW)
    const anchorAfter = zoomedIn.viewStart + anchorRatio * (zoomedIn.viewEnd - zoomedIn.viewStart)
    expect(zoomedIn.viewEnd - zoomedIn.viewStart).toBeCloseTo(30 * MINUTE, -1)
    expect(anchorAfter).toBeCloseTo(anchorBefore, -1)

    const clampedMin = zoomViewport(initial.viewStart, initial.viewEnd, 0.5, 0.001, NOW)
    expect(clampedMin.viewEnd - clampedMin.viewStart).toBe(MIN_VIEW_SPAN_MS)

    const clampedMax = zoomViewport(initial.viewStart, initial.viewEnd, 0.5, 1000, NOW)
    expect(clampedMax.viewEnd - clampedMax.viewStart).toBe(MAX_VIEW_SPAN_MS)
  })

  test('panViewport clamps to 30-day retention floor and live lead ceiling', () => {
    const initial = computeLiveViewport(NOW, HOUR)
    const tooFarRight = panViewport(initial.viewStart, initial.viewEnd, 10 * HOUR, NOW)
    expect(tooFarRight.viewEnd).toBeCloseTo(NOW + HOUR * 0.04, 0)

    const tooFarLeft = panViewport(initial.viewStart, initial.viewEnd, -40 * 24 * HOUR, NOW)
    expect(tooFarLeft.viewStart).toBe(NOW - MAX_RETENTION_MS)
    expect(tooFarLeft.viewEnd - tooFarLeft.viewStart).toBe(HOUR)
  })

  test('computeFetchBounds caps historical windows and needsRefetch triggers on right-edge pans', () => {
    const vp = computeLiveViewport(NOW, HOUR)
    const bounds = computeFetchBounds(vp.viewStart, vp.viewEnd, NOW)
    expect(bounds.fromMs).toBeLessThan(vp.viewStart)
    expect(bounds.toMs).toBe(NOW)

    expect(needsRefetch(vp.viewStart, vp.viewEnd, bounds.fromMs, bounds.toMs, NOW)).toBe(false)
    expect(needsRefetch(bounds.fromMs - 1, vp.viewEnd, bounds.fromMs, bounds.toMs, NOW)).toBe(true)
    expect(needsRefetch(vp.viewStart, vp.viewEnd, bounds.fromMs, NOW - 10_000, NOW)).toBe(true)

    // Near-live viewport extends toMs to nowMs when right padding reaches nowMs.
    const nearNow = computeFetchBounds(NOW - 70 * MINUTE, NOW - 10 * MINUTE, NOW)
    expect(nearNow.toMs).toBe(NOW)

    // Historical viewport (e.g. 7 days ago) stays bounded around viewEnd + 25% pad.
    const histStart = NOW - 7 * 24 * HOUR
    const histEnd = histStart + HOUR
    const histBounds = computeFetchBounds(histStart, histEnd, NOW)
    expect(histBounds.fromMs).toBe(histStart - 15 * MINUTE)
    expect(histBounds.toMs).toBe(histEnd + 15 * MINUTE)
    expect(histBounds.toMs).toBeLessThan(NOW)

    // Panning right inside fetched historical bounds does not refetch, but crossing fetchedTo does immediately.
    expect(
      needsRefetch(
        histStart + 10 * MINUTE,
        histEnd + 10 * MINUTE,
        histBounds.fromMs,
        histBounds.toMs,
        NOW,
      ),
    ).toBe(false)
    expect(
      needsRefetch(
        histStart + 16 * MINUTE,
        histBounds.toMs + 1_000,
        histBounds.fromMs,
        histBounds.toMs,
        NOW,
      ),
    ).toBe(true)
  })

  test('computeFetchBounds and needsRefetch clamp to 30-day retention and ignore out-of-range viewports', () => {
    const earliest = NOW - MAX_RETENTION_MS
    const DAY = 24 * HOUR

    // Zoomed out past 30d retention: bounds clamp to [earliest, NOW] and do not refetch once fetched.
    const wideBounds = computeFetchBounds(NOW - 60 * DAY, NOW + 2 * DAY, NOW)
    expect(wideBounds).toEqual({ fromMs: earliest, toMs: NOW })
    expect(needsRefetch(NOW - 60 * DAY, NOW + 2 * DAY, earliest, NOW, NOW)).toBe(false)
    expect(needsRefetch(NOW - 60 * DAY, NOW + 2 * DAY, earliest + HOUR, NOW, NOW)).toBe(true)

    // Panned completely before 30d retention: no intersection with fetchable range -> never refetches.
    const ancientBounds = computeFetchBounds(NOW - 45 * DAY, NOW - 44 * DAY, NOW)
    expect(ancientBounds.fromMs).toBe(earliest)
    expect(ancientBounds.toMs).toBe(earliest)
    expect(
      needsRefetch(NOW - 45 * DAY, NOW - 44 * DAY, ancientBounds.fromMs, ancientBounds.toMs, NOW),
    ).toBe(false)

    // Panned completely into the future: fromMs never exceeds nowMs and never triggers refetches.
    const futureBounds = computeFetchBounds(NOW + 5 * DAY, NOW + 6 * DAY, NOW)
    expect(futureBounds).toEqual({ fromMs: NOW, toMs: NOW })
    expect(
      needsRefetch(NOW + 5 * DAY, NOW + 6 * DAY, futureBounds.fromMs, futureBounds.toMs, NOW),
    ).toBe(false)
    expect(needsRefetch(NOW + 5 * DAY, NOW + 6 * DAY, 0, 0, NOW)).toBe(false)
  })

  test('buildConcurrencyRailBins scales bin steps for multi-day and multi-year zooms without blowing up', () => {
    const DAY = 24 * HOUR
    const thirtyDayConcurrency: PulseConcurrency = {
      slots: 3,
      current: 1,
      peak: 3,
      points: [
        { at: NOW - 30 * DAY, active: 1 },
        { at: NOW - 15 * DAY, active: 3 },
        { at: NOW - 2 * DAY, active: 2 },
        { at: NOW - HOUR, active: 1 },
      ],
    }

    // 30-day span uses >= 1d step and produces bounded, non-overlapping bins.
    const monthBins = buildConcurrencyRailBins(
      thirtyDayConcurrency,
      [],
      NOW - 30 * DAY,
      NOW,
      NOW,
      48,
    )
    expect(monthBins.length).toBeGreaterThan(0)
    expect(monthBins.length).toBeLessThanOrEqual(48)
    expect(monthBins[0]!.end - monthBins[0]!.start).toBeGreaterThanOrEqual(DAY)

    // 5000-day span (minimum DouScheduler zoom) with 30-day activity collapses to <= 2 wide bins.
    const multiYearBins = buildConcurrencyRailBins(
      thirtyDayConcurrency,
      [],
      NOW - 5000 * DAY,
      NOW,
      NOW,
      56,
    )
    expect(multiYearBins.length).toBeGreaterThan(0)
    expect(multiYearBins.length).toBeLessThanOrEqual(2)
    expect(multiYearBins.some((b) => b.full)).toBe(true)

    // Even if activity spanned all 5000 days, dynamic week-multiple ceiling caps bin count to ~targetBins.
    const fullRangeConcurrency: PulseConcurrency = {
      slots: 2,
      current: 1,
      peak: 2,
      points: [
        { at: NOW - 5000 * DAY, active: 2 },
        { at: NOW - 2500 * DAY, active: 1 },
      ],
    }
    const cappedBins = buildConcurrencyRailBins(
      fullRangeConcurrency,
      [],
      NOW - 5000 * DAY,
      NOW,
      NOW,
      56,
    )
    expect(cappedBins.length).toBeGreaterThan(0)
    expect(cappedBins.length).toBeLessThanOrEqual(58)

    // Viewport outside all active intervals returns empty without looping.
    const outOfRange = buildConcurrencyRailBins(
      thirtyDayConcurrency,
      [],
      NOW - 400 * DAY,
      NOW - 350 * DAY,
      NOW,
      56,
    )
    expect(outOfRange).toEqual([])
  })
})

describe('pulse stage, marker and handoff classification', () => {
  test('resolveSpanVisualKind distinguishes coordinator, reviewer and worker working spans', () => {
    expect(resolveSpanVisualKind({ stage: 'working' }, 'coordinator')).toBe('coord')
    expect(resolveSpanVisualKind({ stage: 'working' }, 'reviewer')).toBe('reviewing')
    expect(resolveSpanVisualKind({ stage: 'working' }, 'worker')).toBe('working')
    expect(resolveSpanVisualKind({ stage: 'review' }, 'worker')).toBe('waiting_review')
    expect(resolveSpanVisualKind({ stage: 'answer' }, 'worker')).toBe('waiting_user')
    expect(resolveSpanVisualKind({ stage: 'ci' }, 'worker')).toBe('waiting_ci')
    expect(resolveSpanVisualKind({ stage: 'halted' }, 'worker')).toBe('blocked')
    expect(resolveSpanVisualKind({ stage: 'queued' }, 'worker')).toBe('queued')
    expect(resolveSpanVisualKind({ stage: 'waiting' }, 'worker')).toBe('waiting')
    expect(resolveSpanVisualKind({ stage: 'aside' }, 'worker')).toBe('aside')
  })

  test('classifyHandoffTone and classifyMarkerTone map outcomes consistently', () => {
    expect(classifyHandoffTone({ kind: 'review_handoff', label: '' })).toBe('request')
    expect(classifyHandoffTone({ kind: 'review_submitted', label: 'pass · LGTM' })).toBe('pass')
    expect(classifyHandoffTone({ kind: 'review_submitted', label: 'changes · fix race' })).toBe(
      'changes',
    )

    expect(classifyMarkerTone({ kind: 'pr_merged', label: '' })).toBe('success')
    expect(classifyMarkerTone({ kind: 'ci_failed', label: '' })).toBe('danger')
    expect(classifyMarkerTone({ kind: 'attention_opened', label: '' })).toBe('warning')
    expect(classifyMarkerTone({ kind: 'review_handoff', label: '' })).toBe('review')
    expect(classifyMarkerTone({ kind: 'review_submitted', label: 'pass' })).toBe('success')
    expect(classifyMarkerTone({ kind: 'review_submitted', label: 'changes' })).toBe('warning')
    expect(classifyMarkerTone({ kind: 'pr_opened', label: '' })).toBe('primary')
    expect(classifyMarkerTone({ kind: 'artifact_updated', label: '' })).toBe('ci')
  })
})

describe('filterAndPartitionLanes', () => {
  const lanes: PulseLane[] = [
    lane({ conversationId: 'crd_1', role: 'coordinator', stage: 'idle', title: '协调器' }),
    lane({
      conversationId: 'thr_author',
      title: '作者任务',
      stage: 'review',
    }),
    lane({
      conversationId: 'thr_reviewer',
      title: '审阅任务',
      role: 'reviewer',
      reviewOf: 'thr_author',
      stage: 'working',
    }),
    lane({
      conversationId: 'thr_needs',
      title: '等待审批',
      stage: 'answer',
      attentionId: 'att_1',
    }),
    lane({
      conversationId: 'thr_done',
      title: '已合并',
      stage: 'done',
      completed: true,
    }),
  ]

  test('pins coordinator, nests reviewer under author, separates needs/active and folds completed', () => {
    const res = filterAndPartitionLanes(lanes, 'all', 'stage')
    expect(res.coordinator?.conversationId).toBe('crd_1')
    expect(res.counts).toEqual({ all: 3, needs: 1, active: 2, completed: 1 })
    expect(res.groups.map((g) => g.kind)).toEqual(['needs', 'active'])
    expect(res.groups[0]!.rows.map((r) => r.lane.conversationId)).toEqual(['thr_needs'])
    expect(res.groups[1]!.rows.map((r) => [r.lane.conversationId, r.nested])).toEqual([
      ['thr_author', false],
      ['thr_reviewer', true],
    ])
    expect(res.completed.map((r) => r.lane.conversationId)).toEqual(['thr_done'])
  })

  test('filters by needs and active', () => {
    const needsOnly = filterAndPartitionLanes(lanes, 'needs', 'stage')
    expect(needsOnly.visibleCount).toBe(1)
    expect(needsOnly.groups.flatMap((g) => g.rows.map((r) => r.lane.conversationId))).toEqual([
      'thr_needs',
    ])

    const activeOnly = filterAndPartitionLanes(lanes, 'active', 'stage')
    expect(activeOnly.visibleCount).toBe(2)
    expect(activeOnly.groups.flatMap((g) => g.rows.map((r) => r.lane.conversationId))).toEqual([
      'thr_author',
      'thr_reviewer',
    ])
  })

  test('groups lanes by plan node order and collects unlinked lanes last', () => {
    const nodes = new Map<string, PulseNodeMeta>([
      ['thr_author', { nodeId: 'node_b', nodeTitle: '切片 B', order: 1 }],
      ['thr_needs', { nodeId: 'node_a', nodeTitle: '切片 A', order: 0 }],
    ])
    const withUnlinked = [...lanes, lane({ conversationId: 'thr_free', title: '临时调研' })]
    const grouped = filterAndPartitionLanes(withUnlinked, 'all', 'node', nodes)

    expect(grouped.groups.map((g) => [g.kind, g.title ?? null])).toEqual([
      ['node', '切片 A'],
      ['node', '切片 B'],
      ['unlinked', null],
    ])
    expect(grouped.groups[1]!.rows.map((r) => [r.lane.conversationId, r.nested])).toEqual([
      ['thr_author', false],
      ['thr_reviewer', true],
    ])
  })
})

describe('buildConcurrencyBars and axis ticks', () => {
  test('renders bars from backend points, marks full bins and omits future bins after nowMs', () => {
    const vp = computeLiveViewport(NOW, HOUR)
    const concurrency: PulseConcurrency = {
      slots: 3,
      current: 3,
      peak: 3,
      points: [
        { at: NOW - 40 * MINUTE, active: 1 },
        { at: NOW - 20 * MINUTE, active: 3 },
      ],
    }
    const bars = buildConcurrencyBars(concurrency, [], vp.viewStart, vp.viewEnd, NOW, 40)
    expect(bars.length).toBeGreaterThan(0)
    expect(bars.every((bar) => bar.midAt <= NOW)).toBe(true)
    expect(bars.some((bar) => bar.full && bar.active === 3)).toBe(true)
    expect(bars.some((bar) => !bar.full && bar.active === 1)).toBe(true)
  })

  test('falls back to span sweep when concurrency points are empty', () => {
    const vp = computeLiveViewport(NOW, HOUR)
    const spans = [
      span({ id: 1, conversationId: 'thr_1', startedAt: NOW - 30 * MINUTE, endedAt: null }),
      span({ id: 2, conversationId: 'thr_2', startedAt: NOW - 15 * MINUTE, endedAt: null }),
    ]
    const bars = buildConcurrencyBars(
      { slots: 2, current: 2, peak: 2, points: [] },
      spans,
      vp.viewStart,
      vp.viewEnd,
      NOW,
      20,
    )
    expect(bars.some((bar) => bar.full && bar.active === 2)).toBe(true)
  })

  test('buildAxisTicks returns clean monotonic ticks inside 0..97%', () => {
    const vp = computeLiveViewport(NOW, HOUR)
    const ticks = buildAxisTicks(vp.viewStart, vp.viewEnd)
    expect(ticks.length).toBeGreaterThanOrEqual(4)
    expect(ticks.every((tick) => tick.pct >= 0 && tick.pct <= 97)).toBe(true)
    for (let i = 1; i < ticks.length; i++) {
      expect(ticks[i]!.at).toBeGreaterThan(ticks[i - 1]!.at)
    }
  })

  test('formatDurationCompact and isPulseRelevantEvent handle common inputs', () => {
    expect(formatDurationCompact(18_000)).toBe('18s')
    expect(formatDurationCompact(5 * MINUTE)).toBe('5m')
    expect(formatDurationCompact(2 * HOUR + 15 * MINUTE)).toBe('2h 15m')
    expect(isPulseRelevantEvent('turn.started')).toBe(true)
    expect(isPulseRelevantEvent('conversation.wait_set')).toBe(true)
    expect(isPulseRelevantEvent('conversation.wait_ended')).toBe(true)
    expect(isPulseRelevantEvent('branch.merged')).toBe(true)
    expect(isPulseRelevantEvent('branch.conflicted')).toBe(true)
    expect(isPulseRelevantEvent('branch.merge_undone')).toBe(true)
    expect(isPulseRelevantEvent('todo.updated')).toBe(true)
    expect(isPulseRelevantEvent('message.posted')).toBe(true)
    expect(isPulseRelevantEvent('routine.ran')).toBe(true)
    expect(isPulseRelevantEvent('branch.changes_synced')).toBe(false)
    expect(isPulseRelevantEvent('turn.step')).toBe(false)
    expect(isPulseRelevantEvent('message.read')).toBe(false)
    expect(isPulseRelevantEvent('message.reacted')).toBe(false)
    expect(isPulseRelevantEvent('message.edited')).toBe(false)
  })

  test('filterAndPartitionLanes groups by project in cross-project scope with current project first', () => {
    const lanes = [
      lane({
        conversationId: 'crd_other',
        projectId: 'prj_other',
        projectName: 'Docs',
        role: 'coordinator',
        stage: 'idle',
        activeAt: NOW - MINUTE,
      }),
      lane({
        conversationId: 'thr_other_needs',
        projectId: 'prj_other',
        projectName: 'Docs',
        stage: 'answer',
        attentionId: 'att_other',
        activeAt: NOW - 2 * MINUTE,
      }),
      lane({
        conversationId: 'crd_cur',
        projectId: 'prj_cur',
        projectName: 'Ariadne',
        role: 'coordinator',
        stage: 'idle',
        activeAt: NOW - 10 * MINUTE,
      }),
      lane({
        conversationId: 'thr_cur_author',
        projectId: 'prj_cur',
        projectName: 'Ariadne',
        stage: 'review',
        activeAt: NOW - 5 * MINUTE,
      }),
      lane({
        conversationId: 'thr_cur_rev',
        projectId: 'prj_cur',
        projectName: 'Ariadne',
        role: 'reviewer',
        reviewOf: 'thr_cur_author',
        stage: 'working',
        activeAt: NOW - 4 * MINUTE,
      }),
      lane({
        conversationId: 'thr_idle_proj',
        projectId: 'prj_quiet',
        projectName: 'Tools',
        stage: 'working',
        activeAt: NOW - 3 * MINUTE,
      }),
    ]

    const all = filterAndPartitionLanes(lanes, 'all', 'stage', new Map(), 'all', 'prj_cur')
    expect(all.coordinator).toBeNull()
    expect(all.groups.map((g) => g.key)).toEqual([
      'project:prj_cur',
      'project:prj_other',
      'project:prj_quiet',
    ])
    expect(all.groups[0]!.isCurrent).toBe(true)
    expect(all.groups[0]!.rows.map((r) => [r.lane.conversationId, r.nested])).toEqual([
      ['crd_cur', false],
      ['thr_cur_author', false],
      ['thr_cur_rev', true],
    ])
    // In cross-project scope, counts include coordinators rendered inside project groups.
    expect(all.counts).toEqual({ all: 6, needs: 1, active: 3, completed: 0 })

    const needsOnly = filterAndPartitionLanes(lanes, 'needs', 'stage', new Map(), 'all', 'prj_cur')
    expect(needsOnly.groups.map((g) => g.key)).toEqual(['project:prj_other'])
    expect(needsOnly.groups[0]!.rows.map((r) => r.lane.conversationId)).toEqual(['thr_other_needs'])
  })

  test('classifies silent, stopped and coordinator lanes into canonical ThreadStage values', () => {
    const silent = lane({ conversationId: 'thr_silent', stage: 'silent' })
    const stopped = lane({ conversationId: 'thr_stopped', stage: 'stopped' })
    const haltedCoord = lane({
      conversationId: 'crd_err',
      role: 'coordinator',
      stage: 'halted',
    })
    const waitingCoord = lane({
      conversationId: 'crd_wait',
      role: 'coordinator',
      stage: 'waiting',
    })

    expect(isNeedsLane(silent)).toBe(true)
    expect(isNeedsLane(stopped)).toBe(true)
    expect(isNeedsLane(haltedCoord)).toBe(true)

    expect(resolveLaneStage(silent)).toBe('silent')
    expect(resolveLaneStage(stopped)).toBe('stopped')
    expect(resolveLaneStage(haltedCoord)).toBe('halted')
    expect(resolveLaneStage(waitingCoord)).toBe('queued')
    expect(resolveLaneStage(lane({ conversationId: 'thr_work', stage: 'working' }))).toBe('working')
    expect(
      resolveLaneStage(lane({ conversationId: 'thr_att', stage: 'idle', attentionId: 'att_1' })),
    ).toBe('answer')
    expect(
      resolveLaneStage(lane({ conversationId: 'thr_done', stage: 'idle', completed: true })),
    ).toBe('done')
  })

  test('maps span visual kinds to 4 soft tone groups and marker tones to DouUI tones', () => {
    expect(resolveSpanToneGroup('working')).toBe('active')
    expect(resolveSpanToneGroup('reviewing')).toBe('active')
    expect(resolveSpanToneGroup('waiting_user')).toBe('attention')
    expect(resolveSpanToneGroup('blocked')).toBe('danger')
    expect(resolveSpanToneGroup('waiting_ci')).toBe('passive')
    expect(resolveSpanToneGroup('waiting')).toBe('passive')
    expect(resolveSpanToneGroup('waiting_review')).toBe('passive')
    expect(resolveSpanToneGroup('queued')).toBe('passive')
    expect(resolveSpanToneGroup('coord')).toBe('passive')
    expect(resolveSpanToneGroup('aside')).toBe('passive')

    expect(markerToneToDouTone('primary')).toBe('primary')
    expect(markerToneToDouTone('review')).toBe('primary')
    expect(markerToneToDouTone('ci')).toBe('neutral')
    expect(markerToneToDouTone('success')).toBe('success')
    expect(markerToneToDouTone('warning')).toBe('warning')
    expect(markerToneToDouTone('danger')).toBe('danger')
  })

  test('computeAxisHeaderLayout hides ticks colliding with now/return badges and keeps badges separated', () => {
    const ticks = [
      { at: 1, pct: 10 },
      { at: 2, pct: 30 },
      { at: 3, pct: 55 },
      { at: 4, pct: 75 },
      { at: 5, pct: 95 },
    ]
    const layout = computeAxisHeaderLayout({
      ticks,
      trackWidthPx: 800,
      nowPct: 96,
      returnPct: 56,
      spansDays: false,
    })
    expect(layout.nowAlign).toBe('right')
    expect(layout.showReturnBadge).toBe(true)
    expect(layout.returnAlign).toBe('left')
    expect(layout.visibleLabelTicks.map((item) => item.at)).not.toContain(3)
    expect(layout.visibleLabelTicks.map((item) => item.at)).not.toContain(5)
    expect(layout.visibleLabelTicks.map((item) => item.at)).toContain(1)

    // When return line is close to the now badge, away badge flips to the left of its line.
    const flipped = computeAxisHeaderLayout({
      ticks,
      trackWidthPx: 800,
      nowPct: 96,
      returnPct: 80,
      spansDays: false,
    })
    expect(flipped.nowAlign).toBe('right')
    expect(flipped.showReturnBadge).toBe(true)
    expect(flipped.returnAlign).toBe('right')

    // When return line sits inside the now badge footprint, away badge is suppressed cleanly.
    const crowded = computeAxisHeaderLayout({
      ticks,
      trackWidthPx: 800,
      nowPct: 96,
      returnPct: 93,
      spansDays: false,
    })
    expect(crowded.showReturnBadge).toBe(false)
  })

  test('resolveLaneAttentions and resolveLaneThreadSummary ignore stale allNeedsMe for current project', () => {
    const staleAtt = {
      id: 'att_answered',
      conversationId: 'thr_1',
      block: { type: 'confirm', title: '已回答的问题', prompt: '' },
    } as unknown as AttentionView

    const allNeedsMe: AllNeedsMeResult = {
      items: [
        {
          projectId: 'prj_1',
          projectName: 'Ariadne',
          at: NOW,
          item: {
            kind: 'attention',
            attention: staleAtt,
            threadId: 'thr_1',
            joinedIds: [],
          },
        },
      ],
      threads: {
        thr_1: {
          id: 'thr_1',
          projectId: 'prj_1',
          title: '旧线程',
          stage: 'stopped',
          lastHeadline: null,
          lastArtifacts: [],
          aside: null,
          review: null,
          stopped: { reason: 'stale', by: 'user', at: NOW },
          autopilotHeld: null,
        },
      },
    }

    // Current project has an authoritative empty needsMe list: must not resurrect stale allNeedsMe.
    expect(
      resolveLaneAttentions(
        { conversationId: 'thr_1', projectId: 'prj_1', role: 'worker', attentionId: null },
        'prj_1',
        [],
        allNeedsMe,
      ),
    ).toEqual([])

    expect(
      resolveLaneThreadSummary(
        { conversationId: 'thr_1', projectId: 'prj_1', role: 'worker' },
        'prj_1',
        new Map(),
        allNeedsMe,
      ),
    ).toBeNull()

    // Cross-project lanes still resolve from allNeedsMe.
    expect(
      resolveLaneThreadSummary(
        { conversationId: 'thr_1', projectId: 'prj_1', role: 'worker' },
        'prj_other',
        new Map(),
        allNeedsMe,
      )?.stopped?.reason,
    ).toBe('stale')
  })

  test('resolveLaneAttentions matches current and cross-project attentions without duplicates', () => {
    const attCurrent = {
      id: 'att_cur',
      conversationId: 'thr_1',
      block: { type: 'confirm', title: '确认推送', prompt: '' },
    } as unknown as AttentionView
    const attOther = {
      id: 'att_other',
      conversationId: 'thr_2',
      block: { type: 'confirm', title: '确认发布', prompt: '' },
    } as unknown as AttentionView

    const currentNeedsMe: NeedsMeItem[] = [
      { kind: 'attention', attention: attCurrent, threadId: 'thr_1', joinedIds: ['thr_joined'] },
    ]
    const allNeedsMe: AllNeedsMeResult = {
      items: [
        {
          projectId: 'prj_1',
          projectName: 'Ariadne',
          at: NOW,
          item: {
            kind: 'attention',
            attention: attCurrent,
            threadId: 'thr_1',
            joinedIds: ['thr_joined'],
          },
        },
        {
          projectId: 'prj_2',
          projectName: 'Docs',
          at: NOW,
          item: {
            kind: 'attention',
            attention: attOther,
            threadId: 'thr_2',
            joinedIds: [],
          },
        },
      ],
      threads: {},
    }

    expect(
      resolveLaneAttentions(
        { conversationId: 'thr_1', projectId: 'prj_1', role: 'worker', attentionId: 'att_cur' },
        'prj_1',
        currentNeedsMe,
        allNeedsMe,
      ).map((item) => item.id),
    ).toEqual(['att_cur'])

    expect(
      resolveLaneAttentions(
        { conversationId: 'thr_joined', projectId: 'prj_1', role: 'worker', attentionId: null },
        'prj_1',
        currentNeedsMe,
        allNeedsMe,
      ).map((item) => item.id),
    ).toEqual(['att_cur'])

    expect(
      resolveLaneAttentions(
        { conversationId: 'thr_2', projectId: 'prj_2', role: 'worker', attentionId: 'att_other' },
        'prj_1',
        currentNeedsMe,
        allNeedsMe,
      ).map((item) => item.id),
    ).toEqual(['att_other'])
  })

  test('buildPulseFeed filters window/return markers and sorts newest-first', () => {
    const lanes = [
      lane({
        conversationId: 'thr_1',
        projectId: 'prj_1',
        projectName: 'Ariadne',
        title: '切片 C',
      }),
      lane({ conversationId: 'thr_2', projectId: 'prj_2', projectName: 'Docs', title: '文档构建' }),
    ]
    const markers: PulseMarker[] = [
      {
        conversationId: 'thr_1',
        projectId: 'prj_1',
        at: NOW - 50 * MINUTE,
        kind: 'user_returned',
        label: '',
        relatedThreadId: null,
        seq: 1,
      },
      {
        conversationId: 'thr_1',
        projectId: 'prj_1',
        at: NOW - 20 * MINUTE,
        kind: 'pr_opened',
        label: '#275',
        relatedThreadId: null,
        seq: 2,
      },
      {
        conversationId: 'thr_2',
        projectId: 'prj_2',
        at: NOW - 5 * MINUTE,
        kind: 'ci_failed',
        label: 'unit',
        relatedThreadId: null,
        seq: 3,
      },
      {
        conversationId: 'thr_2',
        projectId: 'prj_2',
        at: NOW - 90 * MINUTE,
        kind: 'pr_merged',
        label: '#10',
        relatedThreadId: null,
        seq: 4,
      },
    ]

    const feed = buildPulseFeed(lanes, markers, NOW - 60 * MINUTE, NOW)
    expect(feed.map((item) => [item.conversationId, item.kind, item.projectName])).toEqual([
      ['thr_2', 'ci_failed', 'Docs'],
      ['thr_1', 'pr_opened', 'Ariadne'],
    ])
  })

  test('computePulseTickIntervalMs pauses when hidden, idle in history or hovering without live inspector, and scales by window', () => {
    const base: PulseClockTickInput = {
      hidden: false,
      hasSnapshot: true,
      isEmptyCanvas: false,
      isNarrow: false,
      hovering: false,
      following: true,
      nowMs: NOW,
      viewStart: NOW - HOUR,
      viewEnd: NOW + 2 * MINUTE,
      hasRunningSpan: true,
      hasWaitingBadge: false,
      hasReturnBand: false,
      hasSubMinuteLiveTimer: false,
      selectedHasRunningSpan: false,
    }

    expect(computePulseTickIntervalMs({ ...base, hidden: true })).toBeNull()
    expect(computePulseTickIntervalMs({ ...base, hasSnapshot: false })).toBeNull()
    expect(computePulseTickIntervalMs({ ...base, isEmptyCanvas: true })).toBeNull()
    expect(computePulseTickIntervalMs({ ...base, hovering: true })).toBeNull()
    expect(
      computePulseTickIntervalMs({ ...base, hovering: true, selectedHasRunningSpan: true }),
    ).toBe(15_000)
    expect(
      computePulseTickIntervalMs({
        ...base,
        hovering: true,
        selectedHasRunningSpan: true,
        hasSubMinuteLiveTimer: true,
      }),
    ).toBe(1_000)

    // Viewing past history without follow, waiting badge or selected running span requires no ticks.
    expect(
      computePulseTickIntervalMs({
        ...base,
        following: false,
        viewStart: NOW - 4 * HOUR,
        viewEnd: NOW - 3 * HOUR,
      }),
    ).toBeNull()
    // Waiting badge stays visible in the lane list even when viewing history.
    expect(
      computePulseTickIntervalMs({
        ...base,
        following: false,
        viewStart: NOW - 4 * HOUR,
        viewEnd: NOW - 3 * HOUR,
        hasWaitingBadge: true,
      }),
    ).toBe(15_000)

    // Window-scaled intervals when following without sub-minute text.
    expect(
      computePulseTickIntervalMs({ ...base, viewStart: NOW - 15 * MINUTE, viewEnd: NOW }),
    ).toBe(1_000)
    expect(
      computePulseTickIntervalMs({
        ...base,
        viewStart: NOW - 15 * MINUTE,
        viewEnd: NOW,
        hasRunningSpan: false,
      }),
    ).toBe(5_000)
    expect(computePulseTickIntervalMs(base)).toBe(5_000)
    expect(computePulseTickIntervalMs({ ...base, viewStart: NOW - 6 * HOUR, viewEnd: NOW })).toBe(
      10_000,
    )
    expect(computePulseTickIntervalMs({ ...base, viewStart: NOW - 24 * HOUR, viewEnd: NOW })).toBe(
      15_000,
    )
    expect(
      computePulseTickIntervalMs({
        ...base,
        viewStart: NOW - 24 * HOUR,
        viewEnd: NOW,
        hasRunningSpan: false,
      }),
    ).toBe(30_000)
    expect(computePulseTickIntervalMs({ ...base, hasSubMinuteLiveTimer: true })).toBe(1_000)

    // Narrow mode pauses when completely static and not following.
    expect(
      computePulseTickIntervalMs({
        ...base,
        isNarrow: true,
        following: false,
        hasRunningSpan: false,
      }),
    ).toBeNull()
    expect(computePulseTickIntervalMs({ ...base, isNarrow: true, following: false })).toBe(15_000)
  })

  test('shouldAdvancePulseVisualNow and shouldAdvancePulseDocNow throttle sub-pixel updates while tracking waiting_user labels', () => {
    // At 16 px/min (~1h window over 960px), 1s is 0.27px (< 2px) and 8s is 2.13px (>= 2px).
    expect(shouldAdvancePulseVisualNow(NOW, NOW + 1_000, 16)).toBe(false)
    expect(shouldAdvancePulseVisualNow(NOW, NOW + 7_000, 16)).toBe(false)
    expect(shouldAdvancePulseVisualNow(NOW, NOW + 8_000, 16)).toBe(true)
    expect(shouldAdvancePulseVisualNow(NOW, NOW - 1_000, 16)).toBe(true)

    // A sub-minute waiting_user span changes its compact duration label every second.
    expect(shouldAdvancePulseDocNow(NOW, NOW + 1_000, 16, [NOW - 12_000])).toBe(true)
    // A multi-minute waiting_user span keeps the same minute label within the same minute.
    expect(shouldAdvancePulseDocNow(NOW, NOW + 1_000, 16, [NOW - 3 * MINUTE])).toBe(false)
    expect(shouldAdvancePulseDocNow(NOW, NOW + 60_000, 0.5, [NOW - 3 * MINUTE])).toBe(true)
  })

  test('buildConcurrencyRailBins produces identical results with precomputed step intervals', () => {
    const concurrency: PulseConcurrency = {
      slots: 3,
      current: 2,
      peak: 3,
      points: [
        { at: NOW - 40 * MINUTE, active: 1 },
        { at: NOW - 20 * MINUTE, active: 3 },
        { at: NOW - 10 * MINUTE, active: 2 },
      ],
    }
    const intervals = buildConcurrencyStepIntervals(concurrency, [], NOW)
    const direct = buildConcurrencyRailBins(concurrency, [], NOW - HOUR, NOW, NOW, 56)
    const reused = buildConcurrencyRailBins(concurrency, [], NOW - HOUR, NOW, NOW, 56, intervals)
    expect(reused).toEqual(direct)
    expect(reused.length).toBeGreaterThan(0)
  })

  test('formatClockShortBySpan matches formatClockShort for single-day and multi-day spans', () => {
    const sample = NOW - 15 * MINUTE
    expect(formatClockShortBySpan(sample, false, 'zh-CN')).toBe(
      formatClockShort(sample, NOW - HOUR, NOW, 'zh-CN'),
    )
    expect(formatClockShortBySpan(sample, true, 'zh-CN')).toBe(
      formatClockShort(sample, NOW - 36 * HOUR, NOW, 'zh-CN'),
    )
  })
})
