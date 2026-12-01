// @vitest-environment happy-dom
import type {
  AllNeedsMeResult,
  AttentionView,
  ConversationView,
  PlanView,
  ProjectView,
  PulseSnapshot,
  ThreadView,
} from '@ariadne/core'
import type { GanttDocument, GanttMarker } from '@dou-ui/gantt'
import { DouScheduler } from '@dou-ui/gantt/scheduler'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { DouConfigProvider, DouTooltip } from 'dou-ui'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { defineComponent, h, nextTick } from 'vue'
import { api } from '../api'
import { douLocale } from '../i18n'
import { synchronizeServerClock } from '../server-clock'
import { openMain, state } from '../store'
import type { WorkspaceLayoutMode } from '../workspace-layout'
import PulseView from './PulseView.vue'

const MINUTE = 60_000
const NOW = 1_795_700_000_000

const wrappers: VueWrapper[] = []
const originalResizeObserver = globalThis.ResizeObserver

function useSyncedFakeTimers(ms = NOW) {
  vi.useFakeTimers()
  vi.setSystemTime(ms)
  synchronizeServerClock(String(ms + 10_000))
  synchronizeServerClock(String(ms))
}

function visibleTipText(): string {
  return Array.from(document.body.querySelectorAll<HTMLElement>('[role="tooltip"]'))
    .filter((el) => el.style.display !== 'none')
    .map((el) => el.textContent ?? '')
    .join(' ')
}

function stubBox(el: HTMLElement, width: number, height: number, left = 0) {
  Object.defineProperty(el, 'clientWidth', { configurable: true, get: () => width })
  Object.defineProperty(el, 'clientHeight', { configurable: true, get: () => height })
  Object.defineProperty(el, 'offsetWidth', { configurable: true, get: () => width })
  Object.defineProperty(el, 'offsetHeight', { configurable: true, get: () => height })
  el.getBoundingClientRect = () =>
    ({
      left,
      top: 0,
      right: left + width,
      bottom: height,
      width,
      height,
      x: left,
      y: 0,
      toJSON: () => ({}),
    }) as DOMRect
}

function installSchedulerResizeObserver() {
  class MockResizeObserver implements ResizeObserver {
    private callback: ResizeObserverCallback

    constructor(callback: ResizeObserverCallback) {
      this.callback = callback
    }

    observe(target: Element) {
      const el = target as HTMLElement
      let width = 0
      let height = 0
      if (el.classList.contains('dou-gantt')) {
        width = 1048
        height = 520
        stubBox(el, width, height, 0)
      } else if (el.classList.contains('dou-gantt__chart')) {
        width = 800
        height = 520
        stubBox(el, width, height, 248)
        Object.defineProperty(el, 'scrollWidth', {
          configurable: true,
          get: () => {
            const canvas = el.querySelector<HTMLElement>('.dou-gantt__canvas')
            return Number.parseFloat(canvas?.style.width ?? '') || width
          },
        })
        Object.defineProperty(el, 'scrollHeight', {
          configurable: true,
          get: () => {
            const body = el.querySelector<HTMLElement>('.dou-gantt__body')
            return (Number.parseFloat(body?.style.height ?? '') || 0) + 86
          },
        })
      }
      if (width > 0 || height > 0) {
        const entry = {
          target: el,
          contentRect: {
            x: 0,
            y: 0,
            top: 0,
            left: 0,
            right: width,
            bottom: height,
            width,
            height,
            toJSON: () => ({}),
          } as DOMRectReadOnly,
          borderBoxSize: [{ inlineSize: width, blockSize: height }],
          contentBoxSize: [{ inlineSize: width, blockSize: height }],
          devicePixelContentBoxSize: [{ inlineSize: width, blockSize: height }],
        } as unknown as ResizeObserverEntry
        this.callback([entry], this)
      }
    }

    unobserve() {}
    disconnect() {}
  }

  globalThis.ResizeObserver = MockResizeObserver as unknown as typeof ResizeObserver
}

function makeSnapshot(overrides: Partial<PulseSnapshot> = {}): PulseSnapshot {
  return {
    lanes: [
      {
        conversationId: 'crd_1',
        projectId: 'prj_1',
        projectName: 'Ariadne',
        title: '协调器',
        role: 'coordinator',
        reviewOf: null,
        stage: 'idle',
        completed: false,
        attentionId: null,
        liveCommand: null,
        liveTail: null,
        lastHeadline: '已分配切片 B 与审阅任务',
        activeAt: NOW - 5 * MINUTE,
      },
      {
        conversationId: 'thr_needs',
        projectId: 'prj_1',
        projectName: 'Ariadne',
        title: '接入推送渠道权限审批',
        role: 'worker',
        reviewOf: null,
        stage: 'answer',
        completed: false,
        attentionId: 'att_1',
        liveCommand: null,
        liveTail: null,
        lastHeadline: '需要确认写入生产配置',
        activeAt: NOW - 4 * MINUTE,
      },
      {
        conversationId: 'thr_author',
        projectId: 'prj_1',
        projectName: 'Ariadne',
        title: 'Pulse 桌面端实时泳道画布',
        role: 'worker',
        reviewOf: null,
        stage: 'review',
        completed: false,
        attentionId: null,
        liveCommand: null,
        liveTail: null,
        lastHeadline: '已提交 PR #270 等待审阅',
        activeAt: NOW - 2 * MINUTE,
      },
      {
        conversationId: 'thr_reviewer',
        projectId: 'prj_1',
        projectName: 'Ariadne',
        title: '审阅 · Pulse 实时泳道画布',
        role: 'reviewer',
        reviewOf: 'thr_author',
        stage: 'working',
        completed: false,
        attentionId: null,
        liveCommand: 'bun run test packages/web/src/pulse',
        liveTail: null,
        lastHeadline: '正在核对 SVG 交接连线与深色变量',
        activeAt: NOW - 30_000,
      },
      {
        conversationId: 'thr_done',
        projectId: 'prj_1',
        projectName: 'Ariadne',
        title: 'Pulse 切片 A 后端投影',
        role: 'worker',
        reviewOf: null,
        stage: 'done',
        completed: true,
        attentionId: null,
        liveCommand: null,
        liveTail: null,
        lastHeadline: '已合并 #268',
        activeAt: NOW - 35 * MINUTE,
      },
    ],
    spans: [
      {
        id: 1,
        projectId: 'prj_1',
        conversationId: 'crd_1',
        stage: 'working',
        occupiesSlot: false,
        startedAt: NOW - 48 * MINUTE,
        endedAt: NOW - 44 * MINUTE,
        seqStart: 10,
        seqEnd: 12,
        label: '拆解任务',
      },
      {
        id: 2,
        projectId: 'prj_1',
        conversationId: 'thr_needs',
        stage: 'working',
        occupiesSlot: true,
        startedAt: NOW - 30 * MINUTE,
        endedAt: NOW - 12 * MINUTE,
        seqStart: 15,
        seqEnd: 18,
        label: '实现渠道校验',
      },
      {
        id: 3,
        projectId: 'prj_1',
        conversationId: 'thr_needs',
        stage: 'answer',
        occupiesSlot: false,
        startedAt: NOW - 12 * MINUTE,
        endedAt: null,
        seqStart: 18,
        seqEnd: null,
        label: '等待确认',
      },
      {
        id: 4,
        projectId: 'prj_1',
        conversationId: 'thr_author',
        stage: 'working',
        occupiesSlot: true,
        startedAt: NOW - 36 * MINUTE,
        endedAt: NOW - 10 * MINUTE,
        seqStart: 20,
        seqEnd: 25,
        label: '绘制时间线画布',
      },
      {
        id: 5,
        projectId: 'prj_1',
        conversationId: 'thr_author',
        stage: 'review',
        occupiesSlot: false,
        startedAt: NOW - 10 * MINUTE,
        endedAt: null,
        seqStart: 25,
        seqEnd: null,
        label: '等待审阅',
      },
      {
        id: 6,
        projectId: 'prj_1',
        conversationId: 'thr_reviewer',
        stage: 'working',
        occupiesSlot: true,
        startedAt: NOW - 10 * MINUTE,
        endedAt: null,
        seqStart: 26,
        seqEnd: null,
        label: '审阅中',
      },
      {
        id: 7,
        projectId: 'prj_1',
        conversationId: 'thr_done',
        stage: 'working',
        occupiesSlot: true,
        startedAt: NOW - 52 * MINUTE,
        endedAt: NOW - 36 * MINUTE,
        seqStart: 5,
        seqEnd: 9,
        label: 'GetPulse 接口',
      },
    ],
    markers: [
      {
        seq: 25,
        projectId: 'prj_1',
        conversationId: 'thr_author',
        relatedThreadId: 'thr_reviewer',
        kind: 'review_handoff',
        at: NOW - 10 * MINUTE,
        label: '提交审阅',
      },
      {
        seq: 9,
        projectId: 'prj_1',
        conversationId: 'thr_done',
        relatedThreadId: null,
        kind: 'pr_merged',
        at: NOW - 35 * MINUTE,
        label: 'PR #268',
      },
    ],
    handoffs: [
      {
        seq: 25,
        projectId: 'prj_1',
        fromConversationId: 'thr_author',
        toConversationId: 'thr_reviewer',
        kind: 'review_handoff',
        at: NOW - 10 * MINUTE,
        label: '请求审阅',
      },
    ],
    concurrency: {
      slots: 3,
      current: 1,
      peak: 2,
      points: [
        { at: NOW - 52 * MINUTE, active: 1 },
        { at: NOW - 36 * MINUTE, active: 2 },
        { at: NOW - 12 * MINUTE, active: 1 },
      ],
    },
    lastReturnedAt: NOW - 24 * MINUTE,
    cursorSeq: 26,
    fromMs: NOW - 75 * MINUTE,
    toMs: NOW + 5 * MINUTE,
    serverNowMs: NOW,
    ...overrides,
  }
}

function mountPulse(layoutMode: WorkspaceLayoutMode = 'wide') {
  const Host = defineComponent({
    setup() {
      return () =>
        h(DouConfigProvider, { locale: douLocale.value }, () => h(PulseView, { layoutMode }))
    },
  })
  const wrapper = mount(Host, { attachTo: document.body })
  wrappers.push(wrapper)
  return wrapper
}

async function selectFilter(wrapper: VueWrapper, value: 'all' | 'needs' | 'active') {
  const radio = wrapper.get(`[data-pulse-filters] input[type="radio"][value="${value}"]`)
  await radio.setValue(true)
  await nextTick()
}

describe('PulseView', () => {
  beforeEach(() => {
    installSchedulerResizeObserver()
    localStorage.clear()
    const project = {
      id: 'prj_1',
      name: 'Ariadne',
      coordinatorId: 'crd_1',
      needsMe: 1,
      runningTurns: 1,
      slots: 3,
    } as ProjectView

    state.projects = [project]
    state.currentId = 'prj_1'
    state.starting = false
    state.stream = 'open'
    state.live = {}
    state.allNeedsMe = null
    state.detail = {
      project,
      threads: [
        { id: 'thr_needs', title: '接入推送渠道权限审批', stage: 'answer' } as ThreadView,
        { id: 'thr_author', title: 'Pulse 桌面端实时泳道画布', stage: 'review' } as ThreadView,
        { id: 'thr_reviewer', title: '审阅 · Pulse 实时泳道画布', stage: 'working' } as ThreadView,
        { id: 'thr_done', title: 'Pulse 切片 A 后端投影', stage: 'done' } as ThreadView,
      ],
      needsMe: [],
      hasTracker: false,
    }
    state.plan = {
      projectId: 'prj_1',
      nodes: [
        {
          id: 'node_b',
          kind: 'work',
          title: 'Pulse 切片 B',
          description: '',
          acceptance: '',
          dependsOn: [],
          status: 'running',
          threads: [
            {
              id: 'thr_author',
              title: 'Pulse 桌面端实时泳道画布',
              stage: 'review',
              stoppedBy: null,
              lastHeadline: null,
              pullRequest: null,
            },
          ],
          changedIn: null,
          issues: [],
          gate: null,
        },
      ],
    } as unknown as PlanView
    openMain({ kind: 'pulse' })

    vi.spyOn(api, 'listAllNeedsMe').mockResolvedValue({ items: [], threads: {} })
    vi.spyOn(api, 'getConversation').mockImplementation(async (id) => ({
      conversation: { id } as ConversationView,
      messages: [],
      notices: [],
      todo: { conversationId: id, items: [], updatedAt: 0 },
      model: null,
      more: false,
      lastSeq: 1,
    }))
  })

  afterEach(() => {
    while (wrappers.length) wrappers.pop()?.unmount()
    document.body.innerHTML = ''
    localStorage.clear()
    globalThis.ResizeObserver = originalResizeObserver
    vi.restoreAllMocks()
    vi.useRealTimers()
  })

  test('renders concurrency ribbon by default without view options or pill clutter, and expands completed section', async () => {
    const getPulse = vi.spyOn(api, 'getPulse').mockResolvedValue(makeSnapshot())
    const wrapper = mountPulse()
    await flushPromises()
    await nextTick()

    expect(getPulse).toHaveBeenCalledTimes(1)
    // Concurrency watermark ribbon, handoff arcs and return marker render directly; no view menu or legend.
    expect(wrapper.find('[data-pulse-ribbon]').exists()).toBe(true)
    expect(wrapper.findAll('.pulse-ribbon-bar').length).toBeGreaterThan(0)
    expect(wrapper.find('[data-pulse-view-menu]').exists()).toBe(false)
    expect(wrapper.find('[data-pulse-legend]').exists()).toBe(false)
    expect(wrapper.findAll('[data-pulse-handoff-arc]')).toHaveLength(1)
    expect(wrapper.get('[data-pulse-slot-badge]').text().trim()).toBe('1 / 3')
    expect(wrapper.find('.dou-gantt__marker-label.pulse-return-band').exists()).toBe(true)
    expect(wrapper.find('.dou-gantt__band.pulse-return-band').exists()).toBe(true)
    expect(wrapper.find('.dou-gantt__today').exists()).toBe(true)

    // No capsule pill tags or stray status dots outside actively working StageIcon rows.
    expect(wrapper.find('.dou-tag.is-round, .dou-check-tag.is-round').exists()).toBe(false)
    expect(wrapper.find('[data-lane-id="thr_reviewer"] .dou-status-dot').exists()).toBe(true)
    expect(wrapper.find('[data-lane-id="thr_needs"] .dou-status-dot').exists()).toBe(false)
    expect(wrapper.find('[data-lane-id="thr_author"] .dou-status-dot').exists()).toBe(false)

    // Active lanes visible, reviewer nested under author, completed folded by default.
    expect(wrapper.find('[data-lane-id="crd_1"]').exists()).toBe(true)
    expect(wrapper.find('[data-lane-id="thr_needs"]').exists()).toBe(true)
    expect(wrapper.find('[data-lane-id="thr_author"]').exists()).toBe(true)
    expect(wrapper.find('[data-lane-id="thr_reviewer"]').classes()).toContain('is-nested')
    expect(wrapper.find('[data-lane-id="thr_reviewer"] svg.pulse-nested-prefix').exists()).toBe(
      true,
    )
    expect(wrapper.find('[data-lane-id="thr_reviewer"]').text()).not.toContain('↳')
    expect(wrapper.find('[data-lane-completed="true"]').exists()).toBe(false)

    // Expand completed section -> completed lane renders.
    await wrapper.get('[data-pulse-completed-toggle]').trigger('click')
    await nextTick()
    expect(wrapper.find('[data-lane-id="thr_done"]').exists()).toBe(true)
  })

  test('supports status filtering via segmented control, column resize and pan/snap-to-now follow state', async () => {
    vi.spyOn(api, 'getPulse').mockResolvedValue(makeSnapshot())
    const wrapper = mountPulse()
    await flushPromises()
    await nextTick()

    // Filter to needs-only.
    await selectFilter(wrapper, 'needs')
    expect(wrapper.find('[data-lane-id="thr_needs"]').exists()).toBe(true)
    expect(wrapper.find('[data-lane-id="thr_author"]').exists()).toBe(false)

    // Filter to active-only.
    await selectFilter(wrapper, 'active')
    expect(wrapper.find('[data-lane-id="thr_needs"]').exists()).toBe(false)
    expect(wrapper.find('[data-lane-id="thr_author"]').exists()).toBe(true)

    // Filter back to all.
    await selectFilter(wrapper, 'all')
    expect(wrapper.find('[data-lane-id="thr_needs"]').exists()).toBe(true)
    expect(wrapper.find('[data-lane-id="thr_author"]').exists()).toBe(true)

    // Fixed comfortable single-line lane height and resizable left column width.
    expect(wrapper.get('.dou-gantt').attributes('style')).toContain('--dou-gantt-row-height: 38px')

    // Keyboard resize on left-column divider updates table pane width, and double-click resets it.
    await wrapper.get('.dou-gantt__divider').trigger('keydown', { key: 'ArrowRight' })
    await nextTick()
    expect(wrapper.get('.dou-gantt__table-pane').attributes('style')).toContain('width: 258px')

    await wrapper.get('.dou-gantt__divider').trigger('dblclick')
    await nextTick()
    expect(wrapper.get('.dou-gantt__table-pane').attributes('style')).toContain('width: 248px')

    // Sideways wheel pans the timeline and switches follow button from live to back-to-now.
    const followBtn = wrapper.get('[data-pulse-follow]')
    expect(followBtn.text()).toContain('实时跟随')
    const chartEl = wrapper.get('.dou-gantt__chart')
    chartEl.element.dispatchEvent(
      new WheelEvent('wheel', { deltaX: -120, deltaY: 0, cancelable: true }),
    )
    await nextTick()
    expect(followBtn.text()).toContain('回到此刻')

    // Clicking follow snaps back to live following.
    await followBtn.trigger('click')
    await nextTick()
    expect(followBtn.text()).toContain('实时跟随')
  })

  test('opens a worker thread and exits pulse when clicking the lane title', async () => {
    vi.spyOn(api, 'getPulse').mockResolvedValue(makeSnapshot())
    const wrapper = mountPulse()
    await flushPromises()
    await nextTick()

    const authorTitle = wrapper.get('[data-lane-id="thr_author"] .pulse-lane-title')
    await authorTitle.trigger('click')
    await flushPromises()

    expect(state.main.kind).toBe('conversation')
    expect(state.workspaceLevel).toBe('side')
  })

  test('shows filtered empty state with reset action when no lanes match', async () => {
    const snap = makeSnapshot({
      lanes: [
        {
          conversationId: 'crd_1',
          projectId: 'prj_1',
          projectName: 'Ariadne',
          title: '协调器',
          role: 'coordinator',
          reviewOf: null,
          stage: 'idle',
          completed: false,
          attentionId: null,
          liveCommand: null,
          liveTail: null,
          lastHeadline: null,
          activeAt: NOW - MINUTE,
        },
        {
          conversationId: 'thr_author',
          projectId: 'prj_1',
          projectName: 'Ariadne',
          title: '正常执行中',
          role: 'worker',
          reviewOf: null,
          stage: 'working',
          completed: false,
          attentionId: null,
          liveCommand: null,
          liveTail: null,
          lastHeadline: null,
          activeAt: NOW - MINUTE,
        },
      ],
      handoffs: [],
    })
    vi.spyOn(api, 'getPulse').mockResolvedValue(snap)
    const wrapper = mountPulse()
    await flushPromises()
    await nextTick()

    await selectFilter(wrapper, 'needs')
    expect(wrapper.find('[data-pulse-inline-empty]').exists()).toBe(true)

    await wrapper.get('[data-pulse-inline-empty] button').trigger('click')
    await nextTick()
    expect(wrapper.find('[data-pulse-inline-empty]').exists()).toBe(false)
    expect(wrapper.find('[data-lane-id="thr_author"]').exists()).toBe(true)
  })

  test('updates handoff SVG height from scheduler totalHeight when toggling completed group', async () => {
    vi.spyOn(api, 'getPulse').mockResolvedValue(makeSnapshot())
    const wrapper = mountPulse()
    await flushPromises()
    await nextTick()

    const readSvgHeight = () => {
      const style = wrapper.get('[data-pulse-handoff-svg]').attributes('style') ?? ''
      return Number.parseFloat(style.match(/height:\s*([\d.]+)px/)?.[1] ?? '0')
    }
    const collapsedHeight = readSvgHeight()
    expect(collapsedHeight).toBeGreaterThan(0)

    // Expand completed section -> adds 1 completed row (38px) to scheduler totalHeight.
    await wrapper.get('[data-pulse-completed-toggle]').trigger('click')
    await flushPromises()
    await nextTick()
    const expandedHeight = readSvgHeight()
    expect(expandedHeight).toBe(collapsedHeight + 38)

    // Collapse completed section -> shrinks back to exact collapsed height.
    await wrapper.get('[data-pulse-completed-toggle]').trigger('click')
    await flushPromises()
    await nextTick()
    expect(readSvgHeight()).toBe(collapsedHeight)
  })

  test('opens right inspector on span click and supports in-place approval, retry, trace and title jump', async () => {
    const confirmAttention = {
      id: 'att_1',
      conversationId: 'thr_needs',
      block: {
        type: 'confirm',
        title: '允许推送到远端分支',
        detail: 'git push origin feature/pulse-c',
        approveText: '允许推送',
        denyText: '拒绝',
      },
    } as unknown as AttentionView

    state.detail!.needsMe = [
      {
        kind: 'attention',
        attention: confirmAttention,
        threadId: 'thr_needs',
        joinedIds: [],
      },
    ]
    state.detail!.threads.push({
      id: 'thr_blocked',
      title: '修复 Windows 打包脚本',
      stage: 'halted',
      pullRequest: {
        number: 274,
        title: 'fix: windows build',
        url: 'https://github.com/daidr/Ariadne/pull/274',
        state: 'open',
        merged: false,
        draft: false,
        checks: { state: 'failing', passed: 2, failed: ['native-windows'], pending: 0 },
      },
    } as unknown as ThreadView)

    const base = makeSnapshot()
    const snap = makeSnapshot({
      lanes: [
        ...base.lanes,
        {
          conversationId: 'thr_blocked',
          projectId: 'prj_1',
          projectName: 'Ariadne',
          title: '修复 Windows 打包脚本',
          role: 'worker',
          reviewOf: null,
          stage: 'halted',
          completed: false,
          attentionId: null,
          liveCommand: null,
          liveTail: null,
          lastHeadline: 'native-windows 检查失败',
          activeAt: NOW - 90_000,
        },
      ],
      spans: [
        ...base.spans,
        {
          id: 99,
          conversationId: 'thr_blocked',
          projectId: 'prj_1',
          stage: 'halted',
          occupiesSlot: false,
          startedAt: NOW - 4 * MINUTE,
          endedAt: null,
          label: 'CI 失败',
          seqStart: 90,
          seqEnd: null,
        },
      ],
    })

    const getPulseSpy = vi.spyOn(api, 'getPulse').mockResolvedValue(snap)
    const answerSpy = vi.spyOn(api, 'answerAttention').mockResolvedValue({} as never)
    const retrySpy = vi.spyOn(api, 'retryTurn').mockResolvedValue({} as never)

    const wrapper = mountPulse('wide')
    await flushPromises()
    await nextTick()

    // Click attention span -> opens docked right inspector with inline AskBlock.
    await wrapper.get('.dou-gantt__bar[data-task="3"]').trigger('click')
    await nextTick()
    const inspector = wrapper.get('[data-pulse-inspector]')
    expect(inspector.text()).toContain('接入推送渠道权限审批')
    expect(inspector.find('[data-pulse-inline-ask]').exists()).toBe(true)

    const approveBtn = inspector.findAll('button').find((btn) => btn.text().includes('允许推送'))
    expect(approveBtn).toBeDefined()
    await approveBtn!.trigger('click')
    await flushPromises()
    expect(answerSpy).toHaveBeenCalledWith('att_1', { type: 'confirm', approved: true })
    expect(getPulseSpy.mock.calls.length).toBeGreaterThanOrEqual(2)

    // Click blocked lane span -> shows failed check & triggers retryTurn.
    await wrapper.get('.dou-gantt__bar[data-task="99"]').trigger('click')
    await nextTick()
    expect(wrapper.get('[data-pulse-retry-card]').text()).toContain('native-windows')
    await wrapper.get('[data-pulse-retry]').trigger('click')
    await flushPromises()
    expect(retrySpy).toHaveBeenCalledWith('thr_blocked')

    // Click Trace button -> navigates to trace view for that conversation.
    await wrapper.get('[data-pulse-open-trace]').trigger('click')
    await nextTick()
    expect(state.main).toEqual({ kind: 'trace', conversationId: 'thr_blocked' })

    // Reopen pulse, click inspector header title -> exits pulse to thread.
    openMain({ kind: 'pulse' })
    await wrapper.get('.dou-gantt__bar[data-task="4"]').trigger('click')
    await nextTick()
    await wrapper.get('[data-pulse-inspector-title]').trigger('click')
    await flushPromises()
    expect(state.main.kind).toBe('conversation')
    expect(state.workspaceLevel).toBe('side')
  })

  test('switches to all active projects scope and supports cross-project inline approval', async () => {
    const project2 = {
      id: 'prj_2',
      name: 'DouUI',
      coordinatorId: 'crd_2',
      needsMe: 1,
      runningTurns: 1,
      slots: 2,
    } as ProjectView
    state.projects = [...state.projects, project2]

    const crossAttention = {
      id: 'att_cross',
      conversationId: 'thr_cross',
      block: {
        type: 'confirm',
        title: '发布 DouUI 0.9.1',
        detail: 'npm publish --tag latest',
        approveText: '确认发布',
        denyText: '暂不',
      },
    } as unknown as AttentionView

    const allNeedsResult: AllNeedsMeResult = {
      items: [
        {
          projectId: 'prj_2',
          projectName: 'DouUI',
          at: NOW - MINUTE,
          item: {
            kind: 'attention',
            attention: crossAttention,
            threadId: 'thr_cross',
            joinedIds: [],
          },
        },
      ],
      threads: {
        thr_cross: {
          id: 'thr_cross',
          projectId: 'prj_2',
          title: '发布 DouUI 0.9.1',
          stage: 'answer',
          lastHeadline: '等待确认发布 npm 包',
          lastArtifacts: [],
          aside: null,
          review: null,
          stopped: null,
          autopilotHeld: null,
        },
      },
    }

    const base = makeSnapshot()
    const allSnap = makeSnapshot({
      lanes: [
        ...base.lanes,
        {
          conversationId: 'crd_2',
          projectId: 'prj_2',
          projectName: 'DouUI',
          title: '协调器',
          role: 'coordinator',
          reviewOf: null,
          stage: 'idle',
          completed: false,
          attentionId: null,
          liveCommand: null,
          liveTail: null,
          lastHeadline: null,
          activeAt: NOW - 4 * MINUTE,
        },
        {
          conversationId: 'thr_cross',
          projectId: 'prj_2',
          projectName: 'DouUI',
          title: '发布 DouUI 0.9.1',
          role: 'worker',
          reviewOf: null,
          stage: 'answer',
          completed: false,
          attentionId: 'att_cross',
          liveCommand: null,
          liveTail: null,
          lastHeadline: '等待确认发布 npm 包',
          activeAt: NOW - MINUTE,
        },
      ],
      spans: [
        ...base.spans,
        {
          id: 201,
          conversationId: 'thr_cross',
          projectId: 'prj_2',
          stage: 'answer',
          occupiesSlot: false,
          startedAt: NOW - 8 * MINUTE,
          endedAt: null,
          label: '等待确认发布',
          seqStart: 100,
          seqEnd: null,
        },
      ],
    })

    const getPulseSpy = vi.spyOn(api, 'getPulse').mockImplementation(async (params) => {
      return params?.projectId === '' ? allSnap : base
    })
    const listAllNeedsSpy = vi.spyOn(api, 'listAllNeedsMe').mockResolvedValue(allNeedsResult)
    const answerSpy = vi.spyOn(api, 'answerAttention').mockResolvedValue({} as never)

    const wrapper = mountPulse('wide')
    await flushPromises()
    await nextTick()

    const allOption = wrapper
      .findAll('[data-pulse-scope] label, [data-pulse-scope] button')
      .find((el) => el.text().includes('全部活跃项目'))
    expect(allOption).toBeDefined()
    const radio = allOption!.find('input[type="radio"]')
    if (radio.exists()) await radio.setValue(true)
    else await allOption!.trigger('click')
    await flushPromises()
    await nextTick()

    expect(getPulseSpy).toHaveBeenLastCalledWith(expect.objectContaining({ projectId: '' }))
    expect(listAllNeedsSpy).toHaveBeenCalled()
    expect(wrapper.find('[data-pulse-group="project:prj_1"]').exists()).toBe(true)
    expect(wrapper.find('[data-pulse-group="project:prj_2"]').exists()).toBe(true)

    // Open cross-project lane inspector and approve in place.
    await wrapper.get('.dou-gantt__bar[data-task="201"]').trigger('click')
    await nextTick()
    const inspector = wrapper.get('[data-pulse-inspector]')
    expect(inspector.text()).toContain('DouUI')
    const confirmBtn = inspector.findAll('button').find((btn) => btn.text().includes('确认发布'))
    expect(confirmBtn).toBeDefined()
    await confirmBtn!.trigger('click')
    await flushPromises()
    expect(answerSpy).toHaveBeenCalledWith('att_cross', { type: 'confirm', approved: true })
  })

  test('renders narrow pulse cards and key event feed with inline actions on narrow viewports', async () => {
    const confirmAttention = {
      id: 'att_1',
      conversationId: 'thr_needs',
      block: {
        type: 'confirm',
        title: '允许推送到远端分支',
        detail: 'git push origin feature/pulse-c',
        approveText: '允许',
        denyText: '拒绝',
      },
    } as unknown as AttentionView

    state.detail!.needsMe = [
      {
        kind: 'attention',
        attention: confirmAttention,
        threadId: 'thr_needs',
        joinedIds: [],
      },
    ]

    vi.spyOn(api, 'getPulse').mockResolvedValue(
      makeSnapshot({
        concurrency: {
          slots: 3,
          current: 2,
          peak: 2,
          points: [],
        },
      }),
    )
    const answerSpy = vi.spyOn(api, 'answerAttention').mockResolvedValue({} as never)

    const wrapper = mountPulse('narrow')
    await flushPromises()
    await nextTick()

    expect(wrapper.find('[data-pulse-narrow]').exists()).toBe(true)
    expect(wrapper.find('[data-pulse-canvas]').exists()).toBe(false)
    expect(wrapper.find('[data-pulse-narrow-cards]').exists()).toBe(true)
    expect(wrapper.get('[data-pulse-narrow-slots]').text()).toContain('2 / 3')
    expect(wrapper.find('[data-lane-id="thr_needs"] [data-pulse-inline-ask]').exists()).toBe(true)

    const allowBtn = wrapper
      .get('[data-lane-id="thr_needs"]')
      .findAll('button')
      .find((btn) => btn.text().includes('允许'))
    expect(allowBtn).toBeDefined()
    await allowBtn!.trigger('click')
    await flushPromises()
    expect(answerSpy).toHaveBeenCalledWith('att_1', { type: 'confirm', approved: true })

    // Switch to key events feed tab.
    const feedOption = wrapper
      .findAll('[data-pulse-narrow-tabs] label, [data-pulse-narrow-tabs] button')
      .find((el) => el.text().includes('关键事件'))
    expect(feedOption).toBeDefined()
    const radio = feedOption!.find('input[type="radio"]')
    if (radio.exists()) await radio.setValue(true)
    else await feedOption!.trigger('click')
    await nextTick()

    expect(wrapper.find('[data-pulse-narrow-feed]').exists()).toBe(true)
    expect(wrapper.find('[data-pulse-feed-return]').exists()).toBe(true)
    expect(wrapper.findAll('.pulse-feed-row').length).toBeGreaterThan(0)

    // Clicking a feed item opens the bottom sheet drawer, whose title jumps into the discussion thread.
    await wrapper.get('[data-feed-lane-id="thr_author"]').trigger('click')
    await nextTick()
    const titleBtn = document.body.querySelector<HTMLButtonElement>('[data-pulse-inspector-title]')
    expect(titleBtn).not.toBeNull()
    expect(titleBtn!.textContent).toContain('Pulse 桌面端实时泳道画布')
    titleBtn!.click()
    await flushPromises()
    expect(state.main.kind).toBe('conversation')
    expect(state.workspaceLevel).toBe('side')
  })

  test('supports inspector actions for worker timed wait, set-aside before due, cross-project stopped and single failed CI check', async () => {
    state.detail!.threads.push({
      id: 'thr_ci_one',
      title: '单条 CI 失败待重试',
      stage: 'review',
      pullRequest: {
        number: 276,
        title: 'fix: pulse',
        url: 'https://github.com/daidr/Ariadne/pull/276',
        state: 'open',
        merged: false,
        draft: false,
        checks: { state: 'failing', passed: 4, failed: ['proto'], pending: 0 },
      },
    } as unknown as ThreadView)

    const snap = makeSnapshot({
      lanes: [
        {
          conversationId: 'thr_wait',
          projectId: 'prj_1',
          projectName: 'Ariadne',
          title: '等待远端发布',
          role: 'worker',
          reviewOf: null,
          stage: 'idle',
          completed: false,
          attentionId: null,
          liveCommand: null,
          liveTail: null,
          lastHeadline: null,
          activeAt: NOW - MINUTE,
        },
        {
          conversationId: 'thr_aside',
          projectId: 'prj_1',
          projectName: 'Ariadne',
          title: '暂搁需求',
          role: 'worker',
          reviewOf: null,
          stage: 'idle',
          completed: false,
          attentionId: null,
          liveCommand: null,
          liveTail: null,
          lastHeadline: null,
          activeAt: NOW - 2 * MINUTE,
        },
        {
          conversationId: 'thr_stopped_cross',
          projectId: 'prj_2',
          projectName: 'DouUI',
          title: '已暂停的跨项目任务',
          role: 'worker',
          reviewOf: null,
          stage: 'stopped',
          completed: false,
          attentionId: null,
          liveCommand: null,
          liveTail: null,
          lastHeadline: null,
          activeAt: NOW - 3 * MINUTE,
        },
        {
          conversationId: 'thr_ci_one',
          projectId: 'prj_1',
          projectName: 'Ariadne',
          title: '单条 CI 失败待重试',
          role: 'worker',
          reviewOf: null,
          stage: 'review',
          completed: false,
          attentionId: null,
          liveCommand: null,
          liveTail: null,
          lastHeadline: null,
          activeAt: NOW - 4 * MINUTE,
        },
      ],
      spans: [
        {
          id: 301,
          conversationId: 'thr_wait',
          projectId: 'prj_1',
          stage: 'waiting',
          occupiesSlot: false,
          startedAt: NOW - 10 * MINUTE,
          endedAt: null,
          label: '等待构建镜像完成',
          seqStart: 1,
          seqEnd: null,
        },
        {
          id: 302,
          conversationId: 'thr_aside',
          projectId: 'prj_1',
          stage: 'aside',
          occupiesSlot: false,
          startedAt: NOW - 20 * MINUTE,
          endedAt: null,
          label: '等设计评审',
          seqStart: 2,
          seqEnd: null,
        },
        {
          id: 303,
          conversationId: 'thr_stopped_cross',
          projectId: 'prj_2',
          stage: 'halted',
          occupiesSlot: false,
          startedAt: NOW - 15 * MINUTE,
          endedAt: null,
          label: '手动暂停',
          seqStart: 3,
          seqEnd: null,
        },
        {
          id: 304,
          conversationId: 'thr_ci_one',
          projectId: 'prj_1',
          stage: 'halted',
          occupiesSlot: false,
          startedAt: NOW - 5 * MINUTE,
          endedAt: null,
          label: 'PR #276: proto',
          seqStart: 4,
          seqEnd: null,
        },
      ],
      markers: [],
      handoffs: [],
    })

    vi.spyOn(api, 'getPulse').mockResolvedValue(snap)
    const wakeSpy = vi.spyOn(api, 'wakeNow').mockResolvedValue({} as never)
    const asideSpy = vi.spyOn(api, 'endAside').mockResolvedValue({} as never)
    const resumeSpy = vi.spyOn(api, 'resumeThread').mockResolvedValue({} as never)
    const retrySpy = vi.spyOn(api, 'retryTurn').mockResolvedValue({} as never)

    const wrapper = mountPulse('wide')
    await flushPromises()
    await nextTick()

    // Worker timed wait detected from open waiting span with note.
    await wrapper.get('.dou-gantt__bar[data-task="301"]').trigger('click')
    await nextTick()
    expect(wrapper.get('[data-pulse-wait-card]').text()).toContain('等待构建镜像完成')
    await wrapper.get('[data-pulse-wake]').trigger('click')
    await flushPromises()
    expect(wakeSpy).toHaveBeenCalledWith('thr_wait')

    // Worker set-aside detected before due from open aside span.
    await wrapper.get('.dou-gantt__bar[data-task="302"]').trigger('click')
    await nextTick()
    expect(wrapper.get('[data-pulse-aside-card]').text()).toContain('等设计评审')
    await wrapper.get('[data-pulse-end-aside]').trigger('click')
    await flushPromises()
    expect(asideSpy).toHaveBeenCalledWith('thr_aside')

    // Cross-project stopped lane shows resume card even without local ThreadView/allNeedsMe entry.
    await wrapper.get('.dou-gantt__bar[data-task="303"]').trigger('click')
    await nextTick()
    expect(wrapper.get('[data-pulse-stopped-card]').text()).toContain('手动暂停')
    await wrapper.get('[data-pulse-resume]').trigger('click')
    await flushPromises()
    expect(resumeSpy).toHaveBeenCalledWith('thr_stopped_cross')

    // Single failed CI check on a PR thread in review stage shows CI retry card.
    await wrapper.get('.dou-gantt__bar[data-task="304"]').trigger('click')
    await nextTick()
    expect(wrapper.get('[data-pulse-retry-card]').text()).toContain('proto')
    await wrapper.get('[data-pulse-retry]').trigger('click')
    await flushPromises()
    expect(retrySpy).toHaveBeenCalledWith('thr_ci_one')
  })

  test('narrow view shows active coordinator under active filter without rendering duplicate empty state', async () => {
    const snap = makeSnapshot({
      lanes: [
        {
          conversationId: 'crd_1',
          projectId: 'prj_1',
          projectName: 'Ariadne',
          title: '协调器',
          role: 'coordinator',
          reviewOf: null,
          stage: 'working',
          completed: false,
          attentionId: null,
          liveCommand: null,
          liveTail: null,
          lastHeadline: '正在拆分计划节点',
          activeAt: NOW - MINUTE,
        },
      ],
      spans: [
        {
          id: 401,
          conversationId: 'crd_1',
          projectId: 'prj_1',
          stage: 'working',
          occupiesSlot: false,
          startedAt: NOW - 5 * MINUTE,
          endedAt: null,
          label: '正在规划',
          seqStart: 1,
          seqEnd: null,
        },
      ],
      markers: [],
      handoffs: [],
    })
    vi.spyOn(api, 'getPulse').mockResolvedValue(snap)

    const wrapper = mountPulse('narrow')
    await flushPromises()
    await nextTick()

    expect(wrapper.find('.dou-tag.is-round, .dou-check-tag.is-round').exists()).toBe(false)

    await selectFilter(wrapper, 'active')
    expect(wrapper.find('[data-lane-id="crd_1"]').exists()).toBe(true)
    expect(wrapper.find('[data-pulse-inline-empty]').exists()).toBe(false)

    await selectFilter(wrapper, 'needs')
    expect(wrapper.find('[data-lane-id="crd_1"]').exists()).toBe(false)
    expect(wrapper.find('[data-pulse-inline-empty]').exists()).toBe(true)
  })

  test('restores clamped labelWidth from persisted prefs and ignores obsolete view fields', async () => {
    localStorage.setItem(
      'ariadne.pulse.prefs.v2',
      JSON.stringify({ density: 'compact', laneLines: 'double', labelWidth: 312 }),
    )
    vi.spyOn(api, 'getPulse').mockResolvedValue(makeSnapshot())

    const wrapper = mountPulse('wide')
    await flushPromises()
    await nextTick()

    expect(wrapper.get('.dou-gantt').attributes('style')).toContain('--dou-gantt-row-height: 38px')
    expect(wrapper.get('.dou-gantt__table-pane').attributes('style')).toContain('width: 312px')
    expect(wrapper.find('[data-pulse-ribbon]').exists()).toBe(true)
  })

  test('supports consecutive pointer drag pans without triggering text selection or native drag', async () => {
    vi.spyOn(api, 'getPulse').mockResolvedValue(makeSnapshot())
    const wrapper = mountPulse('wide')
    await flushPromises()
    await nextTick()

    const chart = wrapper.get('.dou-gantt__chart').element as HTMLElement
    const body = wrapper.get('.dou-gantt__body').element as HTMLElement
    const readSpanScreenX = () => {
      const style = wrapper.get('.dou-gantt__bar[data-task="2"]').attributes('style') ?? ''
      const barX = Number.parseFloat(style.match(/left:\s*([\d.-]+)px/)?.[1] ?? 'NaN')
      return barX - chart.scrollLeft
    }
    const initialSpanX = readSpanScreenX()

    // Simulate an active text selection existing elsewhere on the page before dragging.
    const removeAllRanges = vi.fn()
    vi.spyOn(window, 'getSelection').mockReturnValue({
      isCollapsed: false,
      removeAllRanges,
    } as unknown as Selection)

    const firstDown = new PointerEvent('pointerdown', {
      pointerId: 1,
      pointerType: 'mouse',
      button: 0,
      buttons: 1,
      clientX: 500,
      bubbles: true,
      cancelable: true,
    })
    body.dispatchEvent(firstDown)
    await nextTick()

    // Native dragstart and selectstart must be blocked immediately on pointerdown.
    const dragStart = new Event('dragstart', { bubbles: true, cancelable: true })
    body.dispatchEvent(dragStart)
    expect(dragStart.defaultPrevented).toBe(true)

    const selectStart = new Event('selectstart', { bubbles: true, cancelable: true })
    body.dispatchEvent(selectStart)
    expect(selectStart.defaultPrevented).toBe(true)

    // Moving >= 3px activates panning, locks selection globally, and pans scrollLeft.
    window.dispatchEvent(
      new PointerEvent('pointermove', {
        pointerId: 1,
        pointerType: 'mouse',
        buttons: 1,
        clientX: 620,
      }),
    )
    await nextTick()
    expect(removeAllRanges).toHaveBeenCalledTimes(1)
    expect(wrapper.get('.dou-gantt').classes()).toContain('is-panning')
    expect(document.documentElement.hasAttribute('data-ariadne-dragging')).toBe(true)
    const afterFirstSpanX = readSpanScreenX()
    expect(afterFirstSpanX).toBeGreaterThan(initialSpanX)

    window.dispatchEvent(
      new PointerEvent('pointerup', {
        pointerId: 1,
        pointerType: 'mouse',
        button: 0,
        buttons: 0,
        clientX: 620,
      }),
    )
    await nextTick()
    expect(wrapper.get('.dou-gantt').classes()).not.toContain('is-panning')
    expect(document.documentElement.hasAttribute('data-ariadne-dragging')).toBe(false)

    // Second consecutive drag immediately afterward continues panning smoothly.
    body.dispatchEvent(
      new PointerEvent('pointerdown', {
        pointerId: 1,
        pointerType: 'mouse',
        button: 0,
        buttons: 1,
        clientX: 620,
        bubbles: true,
        cancelable: true,
      }),
    )
    window.dispatchEvent(
      new PointerEvent('pointermove', {
        pointerId: 1,
        pointerType: 'mouse',
        buttons: 1,
        clientX: 740,
      }),
    )
    await nextTick()
    const afterSecondSpanX = readSpanScreenX()
    expect(afterSecondSpanX).toBeGreaterThan(afterFirstSpanX)

    // Pointer cancel cleanly terminates the drag so a third drag still works.
    window.dispatchEvent(new PointerEvent('pointercancel', { pointerId: 1, pointerType: 'mouse' }))
    await nextTick()
    expect(wrapper.get('.dou-gantt').classes()).not.toContain('is-panning')
    expect(document.documentElement.hasAttribute('data-ariadne-dragging')).toBe(false)

    body.dispatchEvent(
      new PointerEvent('pointerdown', {
        pointerId: 1,
        pointerType: 'mouse',
        button: 0,
        buttons: 1,
        clientX: 740,
        bubbles: true,
        cancelable: true,
      }),
    )
    window.dispatchEvent(
      new PointerEvent('pointermove', {
        pointerId: 1,
        pointerType: 'mouse',
        buttons: 1,
        clientX: 660,
      }),
    )
    await nextTick()
    expect(readSpanScreenX()).toBeLessThan(afterSecondSpanX)
    window.dispatchEvent(
      new PointerEvent('pointerup', { pointerId: 1, pointerType: 'mouse', clientX: 660 }),
    )
    await nextTick()

    // Dragging on the left resource table pane does not pan the timeline.
    const tablePane = wrapper.get('.dou-gantt__table-pane').element as HTMLElement
    tablePane.dispatchEvent(
      new PointerEvent('pointerdown', {
        pointerId: 4,
        pointerType: 'mouse',
        button: 0,
        buttons: 1,
        clientX: 120,
        bubbles: true,
        cancelable: true,
      }),
    )
    window.dispatchEvent(
      new PointerEvent('pointermove', {
        pointerId: 4,
        pointerType: 'mouse',
        buttons: 1,
        clientX: 200,
      }),
    )
    await nextTick()
    expect(wrapper.get('.dou-gantt').classes()).not.toContain('is-panning')
  })

  test('pans when dragging from a span bar without opening inspector, while short clicks still select the span', async () => {
    vi.spyOn(api, 'getPulse').mockResolvedValue(makeSnapshot())
    const wrapper = mountPulse('wide')
    await flushPromises()
    await nextTick()

    const chart = wrapper.get('.dou-gantt__chart').element as HTMLElement
    const spanWrapper = wrapper.get('.dou-gantt__bar[data-task="2"]')
    const spanEl = spanWrapper.element as HTMLElement
    const readSpanScreenX = () => {
      const style = spanWrapper.attributes('style') ?? ''
      const barX = Number.parseFloat(style.match(/left:\s*([\d.-]+)px/)?.[1] ?? 'NaN')
      return barX - chart.scrollLeft
    }
    const initialSpanX = readSpanScreenX()

    // Drag starting directly on a span bar (>= 3px) pans the timeline and suppresses click.
    spanEl.dispatchEvent(
      new PointerEvent('pointerdown', {
        pointerId: 2,
        pointerType: 'mouse',
        button: 0,
        buttons: 1,
        clientX: 400,
        bubbles: true,
        cancelable: true,
      }),
    )
    window.dispatchEvent(
      new PointerEvent('pointermove', {
        pointerId: 2,
        pointerType: 'mouse',
        buttons: 1,
        clientX: 520,
      }),
    )
    await nextTick()
    expect(wrapper.get('.dou-gantt').classes()).toContain('is-panning')
    expect(readSpanScreenX()).toBeGreaterThan(initialSpanX)

    window.dispatchEvent(
      new PointerEvent('pointerup', {
        pointerId: 2,
        pointerType: 'mouse',
        button: 0,
        buttons: 0,
        clientX: 520,
      }),
    )
    await spanWrapper.trigger('click')
    await nextTick()
    expect(wrapper.find('[data-pulse-inspector]').exists()).toBe(false)

    // After the post-pan click suppression clears, clicking a span selects it normally.
    await new Promise((resolve) => setTimeout(resolve, 10))
    await spanWrapper.trigger('click')
    await nextTick()
    expect(wrapper.find('[data-pulse-inspector]').exists()).toBe(true)
  })

  test('column divider pointer drag resizes label width and cleans up global dragging attribute', async () => {
    vi.spyOn(api, 'getPulse').mockResolvedValue(makeSnapshot())
    const wrapper = mountPulse('wide')
    await flushPromises()
    await nextTick()

    const divider = wrapper.get('.dou-gantt__divider').element as HTMLElement
    const down = new PointerEvent('pointerdown', {
      pointerId: 3,
      pointerType: 'mouse',
      button: 0,
      buttons: 1,
      clientX: 248,
      bubbles: true,
      cancelable: true,
    })
    divider.dispatchEvent(down)
    await nextTick()
    expect(down.defaultPrevented).toBe(true)
    expect(document.documentElement.hasAttribute('data-ariadne-dragging')).toBe(true)

    window.dispatchEvent(
      new PointerEvent('pointermove', {
        pointerId: 3,
        pointerType: 'mouse',
        buttons: 1,
        clientX: 300,
      }),
    )
    await nextTick()
    expect(wrapper.get('.dou-gantt__table-pane').attributes('style')).toContain('width: 300px')

    window.dispatchEvent(
      new PointerEvent('pointerup', {
        pointerId: 3,
        pointerType: 'mouse',
        button: 0,
        buttons: 0,
        clientX: 300,
      }),
    )
    await nextTick()
    expect(document.documentElement.hasAttribute('data-ariadne-dragging')).toBe(false)
    expect(JSON.parse(localStorage.getItem('ariadne.pulse.prefs.v2') ?? '{}')).toEqual({
      labelWidth: 300,
    })
  })

  test('pauses live now progression while hovering the canvas without disabling follow mode', async () => {
    useSyncedFakeTimers()
    vi.spyOn(api, 'getPulse').mockResolvedValue(makeSnapshot())
    const wrapper = mountPulse('wide')
    await flushPromises()
    await nextTick()

    const readTodayLeft = () => {
      const style = wrapper.get('.dou-gantt__body .dou-gantt__today').attributes('style') ?? ''
      return Number.parseFloat(style.match(/left:\s*([\d.]+)px/)?.[1] ?? '0')
    }
    const beforeHover = readTodayLeft()

    // Hovering freezes canvasNowMs so the today line stays stationary while follow stays active.
    await wrapper.get('[data-pulse-canvas]').trigger('pointerenter')
    vi.advanceTimersByTime(5_000)
    await nextTick()
    expect(readTodayLeft()).toBeCloseTo(beforeHover, 2)
    expect(wrapper.get('[data-pulse-follow]').text()).toContain('实时跟随')

    // Leaving resumes live now progression cleanly.
    await wrapper.get('[data-pulse-canvas]').trigger('pointerleave')
    await nextTick()
    expect(readTodayLeft()).toBeGreaterThan(beforeHover)
  })

  test('supports keyboard span selection via Enter/Space and closes docked inspector on a single Escape', async () => {
    vi.spyOn(api, 'getPulse').mockResolvedValue(makeSnapshot())
    const wrapper = mountPulse('wide')
    await flushPromises()
    await nextTick()

    const schedulerEl = wrapper.get('.dou-gantt')

    // Arrow key focuses first bar; Enter selects it and opens the docked inspector.
    await schedulerEl.trigger('keydown', { key: 'ArrowRight' })
    await schedulerEl.trigger('keydown', { key: 'Enter' })
    await nextTick()
    expect(wrapper.find('[data-pulse-inspector]').exists()).toBe(true)

    // A single Escape closes the docked inspector even when DouScheduler handles Escape first.
    await schedulerEl.trigger('keydown', { key: 'Escape' })
    await nextTick()
    expect(wrapper.find('[data-pulse-inspector]').exists()).toBe(false)

    // Space also selects the focused bar and opens the docked inspector; single Escape closes it.
    await schedulerEl.trigger('keydown', { key: ' ' })
    await nextTick()
    expect(wrapper.find('[data-pulse-inspector]').exists()).toBe(true)
    await schedulerEl.trigger('keydown', { key: 'Escape' })
    await nextTick()
    expect(wrapper.find('[data-pulse-inspector]').exists()).toBe(false)

    // Clicking a span bar and pressing Escape once also closes the docked inspector.
    await wrapper.get('.dou-gantt__bar[data-task="2"]').trigger('click')
    await nextTick()
    expect(wrapper.find('[data-pulse-inspector]').exists()).toBe(true)
    await schedulerEl.trigger('keydown', { key: 'Escape' })
    await nextTick()
    expect(wrapper.find('[data-pulse-inspector]').exists()).toBe(false)
  })

  test('positions filtered empty state below existing coordinator and completed rows without overlap', async () => {
    const base = makeSnapshot()
    const snap = makeSnapshot({
      lanes: base.lanes.filter((l) => l.role === 'coordinator' || l.completed),
      spans: base.spans.filter(
        (s) => s.conversationId === 'crd_1' || s.conversationId === 'thr_done',
      ),
      markers: [],
      handoffs: [],
    })
    vi.spyOn(api, 'getPulse').mockResolvedValue(snap)

    const wrapper = mountPulse('wide')
    await flushPromises()
    await nextTick()

    await selectFilter(wrapper, 'needs')
    await nextTick()

    expect(wrapper.find('[data-pulse-inline-empty]').exists()).toBe(true)
    const readEmptyBox = () => {
      const style = wrapper.get('.pulse-empty-layer').attributes('style') ?? ''
      return {
        top: Number.parseFloat(style.match(/top:\s*([\d.]+)px/)?.[1] ?? '0'),
        left: Number.parseFloat(style.match(/left:\s*([\d.]+)px/)?.[1] ?? '0'),
      }
    }
    // Header (56) + rail (30) + coordinator (38) + completed header (38) = 162px.
    const collapsed = readEmptyBox()
    expect(collapsed.top).toBeGreaterThanOrEqual(162)
    expect(collapsed.left).toBe(248)

    // Expanding the completed group shifts the empty layer down below the expanded completed lane.
    await wrapper.get('[data-pulse-completed-toggle]').trigger('click')
    await nextTick()
    expect(readEmptyBox().top).toBeGreaterThan(collapsed.top)
  })

  test('does not loop getPulse when zoomed past 30-day retention in follow mode or panned out of range', async () => {
    useSyncedFakeTimers()
    const DAY = 24 * 60 * 60_000

    const getPulse = vi.spyOn(api, 'getPulse').mockImplementation(async (req) => {
      const base = makeSnapshot()
      return {
        ...base,
        fromMs: req?.fromMs ?? base.fromMs,
        toMs: req?.toMs ?? base.toMs,
        serverNowMs: Date.now(),
      }
    })

    const wrapper = mountPulse('wide')
    await flushPromises()
    await nextTick()
    expect(getPulse).toHaveBeenCalledTimes(1)

    // Simulate zooming out past 30d retention while still in follow mode.
    const canvas = wrapper.findComponent({ name: 'PulseCanvas' })
    canvas.vm.$emit('viewportChange', {
      start: NOW - 60 * DAY,
      end: NOW + 2 * DAY,
      width: 1000,
    })
    vi.advanceTimersByTime(300)
    await flushPromises()
    expect(getPulse).toHaveBeenCalledTimes(2)
    expect(getPulse.mock.calls[1]?.[0]?.fromMs).toBe(Date.now() - 30 * DAY)

    // Subsequent live ticks while zoomed out past 30d must NOT refetch repeatedly.
    for (let i = 1; i <= 5; i++) {
      vi.advanceTimersByTime(1_000)
      canvas.vm.$emit('viewportChange', {
        start: NOW + i * 1_000 - 60 * DAY,
        end: NOW + i * 1_000 + 2 * DAY,
        width: 1000,
      })
      vi.advanceTimersByTime(300)
      await flushPromises()
    }
    expect(getPulse).toHaveBeenCalledTimes(2)

    // Panning completely into the future or before 30d retention does not refetch either.
    canvas.vm.$emit('update:following', false)
    canvas.vm.$emit('viewportChange', {
      start: NOW + 10 * DAY,
      end: NOW + 11 * DAY,
      width: 1000,
    })
    vi.advanceTimersByTime(300)
    await flushPromises()
    canvas.vm.$emit('viewportChange', {
      start: NOW - 50 * DAY,
      end: NOW - 49 * DAY,
      width: 1000,
    })
    vi.advanceTimersByTime(300)
    await flushPromises()
    expect(getPulse).toHaveBeenCalledTimes(2)
  })

  test('pauses clock ticks while document is hidden or viewing static history, and resyncs when visible again', async () => {
    useSyncedFakeTimers()
    let hidden = false
    const hiddenDesc = Object.getOwnPropertyDescriptor(document, 'hidden')
    Object.defineProperty(document, 'hidden', { configurable: true, get: () => hidden })
    try {
      vi.spyOn(api, 'getPulse').mockResolvedValue(makeSnapshot())
      const wrapper = mountPulse('wide')
      await flushPromises()
      await nextTick()

      const readTodayLeft = () => {
        const style = wrapper.get('.dou-gantt__body .dou-gantt__today').attributes('style') ?? ''
        return Number.parseFloat(style.match(/left:\s*([\d.]+)px/)?.[1] ?? '0')
      }
      const initialLeft = readTodayLeft()

      // Default 1h window uses a 5s tick cadence so a 1s elapsed check does not churn canvasNowMs.
      vi.advanceTimersByTime(1_000)
      await nextTick()
      expect(readTodayLeft()).toBeCloseTo(initialLeft, 2)

      // Switching the tab to background pauses clock progression completely.
      hidden = true
      document.dispatchEvent(new Event('visibilitychange'))
      await nextTick()
      vi.advanceTimersByTime(30_000)
      await nextTick()
      expect(readTodayLeft()).toBeCloseTo(initialLeft, 2)

      // Returning to foreground immediately catches up to current server time.
      hidden = false
      document.dispatchEvent(new Event('visibilitychange'))
      await nextTick()
      const afterVisibleLeft = readTodayLeft()
      expect(afterVisibleLeft).toBeGreaterThan(initialLeft)

      // Viewing static history (not following, no waiting badge, no running span, no return band) stops ticking.
      const staticSnap = makeSnapshot({
        lanes: makeSnapshot().lanes.map((l) => ({
          ...l,
          stage: l.role === 'coordinator' ? 'idle' : 'done',
          attentionId: null,
          completed: l.role !== 'coordinator',
        })),
        spans: makeSnapshot().spans.map((s) => ({
          ...s,
          endedAt: s.endedAt ?? NOW - 5 * MINUTE,
        })),
        lastReturnedAt: null,
      })
      vi.spyOn(api, 'getPulse').mockResolvedValue(staticSnap)
      const canvas = wrapper.findComponent({ name: 'PulseCanvas' })
      canvas.vm.$emit('update:following', false)
      canvas.vm.$emit('viewportChange', {
        start: NOW - 4 * 60 * MINUTE,
        end: NOW - 3 * 60 * MINUTE,
        width: 1000,
      })
      vi.advanceTimersByTime(300)
      await flushPromises()
      await nextTick()

      const beforeIdleHistoryNow = canvas.props('nowMs') as number
      vi.advanceTimersByTime(60_000)
      await nextTick()
      expect(canvas.props('nowMs')).toBe(beforeIdleHistoryNow)
    } finally {
      if (hiddenDesc) Object.defineProperty(document, 'hidden', hiddenDesc)
      else Reflect.deleteProperty(document, 'hidden')
    }
  })

  test('keeps GanttDocument stable without running spans or on sub-pixel ticks, and reuses finished tasks on incremental updates', async () => {
    useSyncedFakeTimers()

    // Case 1: With no running spans, advancing nowMs never rebuilds GanttDocument.
    const finishedSnap = makeSnapshot({
      spans: makeSnapshot().spans.map((s) => ({
        ...s,
        endedAt: s.endedAt ?? NOW - MINUTE,
      })),
    })
    vi.spyOn(api, 'getPulse').mockResolvedValue(finishedSnap)
    const finishedWrapper = mountPulse('wide')
    await flushPromises()
    await nextTick()

    const finishedScheduler = finishedWrapper.findComponent(DouScheduler)
    const initialFinishedDoc = finishedScheduler.props('modelValue') as GanttDocument
    vi.advanceTimersByTime(30_000)
    await nextTick()
    expect(finishedScheduler.props('modelValue')).toBe(initialFinishedDoc)

    // Case 2: With running spans (all > 1m old), sub-2px ticks keep GanttDocument intact;
    // crossing the visual threshold updates running tasks while reusing finished task references.
    vi.spyOn(api, 'getPulse').mockResolvedValue(makeSnapshot())
    const liveWrapper = mountPulse('wide')
    await flushPromises()
    await nextTick()

    const liveScheduler = liveWrapper.findComponent(DouScheduler)
    const doc0 = liveScheduler.props('modelValue') as GanttDocument
    const finishedTask1Before = doc0.tasks.find((task) => task.id === '1')
    const finishedTask2Before = doc0.tasks.find((task) => task.id === '2')
    const runningTaskBefore = doc0.tasks.find((task) => task.id === '6')
    expect(finishedTask1Before).toBeDefined()
    expect(finishedTask2Before).toBeDefined()
    expect(runningTaskBefore).toBeDefined()

    // 5s advances nowMs by 1 tick (< 2px at 1h scale over ~752px chart width) -> doc stays identical.
    vi.advanceTimersByTime(5_000)
    await nextTick()
    expect(liveScheduler.props('modelValue')).toBe(doc0)

    // 15s total crosses >= 2px -> running task advances while finished tasks keep exact object identity.
    vi.advanceTimersByTime(10_000)
    await nextTick()
    const doc1 = liveScheduler.props('modelValue') as GanttDocument
    expect(doc1).not.toBe(doc0)
    expect(doc1.tasks.find((task) => task.id === '1')).toBe(finishedTask1Before)
    expect(doc1.tasks.find((task) => task.id === '2')).toBe(finishedTask2Before)
    const runningTaskAfter = doc1.tasks.find((task) => task.id === '6')
    expect(runningTaskAfter).not.toBe(runningTaskBefore)
    expect(Number(runningTaskAfter?.end)).toBeGreaterThan(Number(runningTaskBefore?.end))
  })

  test('keeps scheduler markers stable across same-day pan and zoom viewport updates and reuses static event markers across day spans', async () => {
    vi.spyOn(api, 'getPulse').mockResolvedValue(makeSnapshot())
    const wrapper = mountPulse('wide')
    await flushPromises()
    await nextTick()

    const canvas = wrapper.findComponent({ name: 'PulseCanvas' })
    const scheduler = wrapper.findComponent(DouScheduler)
    const initialMarkers = scheduler.props('markers') as GanttMarker[]
    const initialEventMarker = initialMarkers.find((m) => m.id?.startsWith('ev:'))
    expect(initialEventMarker).toBeDefined()

    // Same-day pans and zooms must not rebuild schedulerMarkers at all.
    canvas.vm.$emit('viewportChange', {
      start: NOW - 50 * MINUTE,
      end: NOW + 10 * MINUTE,
      width: 1000,
    })
    await nextTick()
    expect(scheduler.props('markers')).toBe(initialMarkers)

    canvas.vm.$emit('viewportChange', {
      start: NOW - 30 * MINUTE,
      end: NOW,
      width: 1000,
    })
    await nextTick()
    expect(scheduler.props('markers')).toBe(initialMarkers)

    // Crossing into a multi-day span only updates the return band label and reuses every event marker object.
    const DAY = 24 * 60 * MINUTE
    canvas.vm.$emit('viewportChange', {
      start: NOW - 2 * DAY,
      end: NOW,
      width: 1000,
    })
    await nextTick()
    const multiDayMarkers = scheduler.props('markers') as GanttMarker[]
    expect(multiDayMarkers).not.toBe(initialMarkers)
    expect(multiDayMarkers.find((m) => m.id === initialEventMarker!.id)).toBe(initialEventMarker)
  })

  test('mounts a single shared tooltip for concurrency rail bars and handoff arcs while updating hover content dynamically', async () => {
    useSyncedFakeTimers()

    const points = Array.from({ length: 40 }, (_, index) => ({
      at: NOW - (45 - index) * MINUTE,
      active: index % 2 === 0 ? 3 : 1,
    }))
    const base = makeSnapshot()
    const richSnap = makeSnapshot({
      concurrency: { slots: 3, current: 2, peak: 3, points },
      handoffs: [
        ...base.handoffs,
        {
          seq: 20,
          projectId: 'prj_1',
          at: NOW - 5 * MINUTE,
          fromConversationId: 'thr_reviewer',
          toConversationId: 'thr_author',
          kind: 'review_submitted',
          label: 'changes_requested',
        },
      ],
    })
    vi.spyOn(api, 'getPulse').mockResolvedValue(richSnap)

    const wrapper = mountPulse('wide')
    await flushPromises()
    await nextTick()

    const bars = wrapper.findAll('.pulse-ribbon-bar')
    expect(bars.length).toBeGreaterThanOrEqual(20)
    expect(wrapper.findAll('[data-pulse-handoff-arc]')).toHaveLength(2)

    // Rail bars and handoff arcs share one DouTooltip each instead of mounting per-bar/per-arc popups.
    const railTrack = wrapper.get('.pulse-rail-track')
    const allTooltips = wrapper.findAllComponents(DouTooltip)
    const railAndHandoffTooltips = allTooltips.filter((tip) => Boolean(tip.props('followCursor')))
    expect(railAndHandoffTooltips).toHaveLength(2)

    // Hovering two different bars updates the single shared tooltip without mounting extra instances.
    const fullBar = bars.find((bar) => bar.classes().includes('is-full'))
    const normalBar = bars.find((bar) => bar.classes().includes('is-normal'))
    expect(fullBar).toBeDefined()
    expect(normalBar).toBeDefined()

    fullBar!.element.dispatchEvent(
      new PointerEvent('pointerover', { pointerType: 'mouse', bubbles: true }),
    )
    vi.advanceTimersByTime(100)
    await nextTick()
    expect(visibleTipText()).toContain('3 / 3')

    // Moving directly to a normal bar updates the shared tooltip content immediately.
    normalBar!.element.dispatchEvent(
      new PointerEvent('pointerover', { pointerType: 'mouse', bubbles: true }),
    )
    await nextTick()
    expect(visibleTipText()).toContain('1 / 3')

    // Leaving the rail track hides the tooltip after the hide delay.
    railTrack.element.dispatchEvent(
      new PointerEvent('pointerleave', { pointerType: 'mouse', bubbles: false }),
    )
    vi.advanceTimersByTime(60)
    await nextTick()
    expect(visibleTipText().trim()).toBe('')

    // Hovering handoff arcs reuses the single shared SVG tooltip and switches content per arc.
    const handoffHits = wrapper.findAll('.pulse-handoff-hit')
    expect(handoffHits).toHaveLength(2)
    handoffHits[0]!.element.dispatchEvent(
      new PointerEvent('pointerover', { pointerType: 'mouse', bubbles: true }),
    )
    vi.advanceTimersByTime(100)
    await nextTick()
    expect(visibleTipText()).toContain('请求审阅')

    handoffHits[1]!.element.dispatchEvent(
      new PointerEvent('pointerover', { pointerType: 'mouse', bubbles: true }),
    )
    await nextTick()
    expect(visibleTipText()).toContain('changes_requested')

    wrapper
      .get('[data-pulse-handoff-svg]')
      .element.dispatchEvent(
        new PointerEvent('pointerleave', { pointerType: 'mouse', bubbles: false }),
      )
    vi.advanceTimersByTime(60)
    await nextTick()
    expect(visibleTipText().trim()).toBe('')
  })

  test('keeps tick progression aligned with server time instead of pushing nowMs into the future after mid-interval sync', async () => {
    useSyncedFakeTimers()
    vi.spyOn(api, 'getPulse').mockImplementation(async () =>
      makeSnapshot({ serverNowMs: Date.now() }),
    )

    const wrapper = mountPulse('wide')
    await flushPromises()
    await nextTick()

    // Switch to 24h window so tick interval relaxes to 30s.
    const dayOption = wrapper.findAll('label, button').find((el) => el.text().trim() === '24h')
    expect(dayOption).toBeDefined()
    const radio = dayOption!.find('input[type="radio"]')
    if (radio.exists()) await radio.setValue(true)
    else await dayOption!.trigger('click')
    await flushPromises()
    await nextTick()

    const canvas = wrapper.findComponent({ name: 'PulseCanvas' })

    // Mid-interval (20s into the 30s timer), snapToNow syncs nowMs to NOW + 20s.
    vi.advanceTimersByTime(20_000)
    await wrapper.get('[data-pulse-follow]').trigger('click')
    await nextTick()
    expect(canvas.props('nowMs')).toBe(NOW + 20_000)

    // When the 30s interval fires 10s later, nowMs must match server time (NOW + 30s), never NOW + 50s.
    vi.advanceTimersByTime(10_000)
    await nextTick()
    expect(canvas.props('nowMs')).toBe(NOW + 30_000)

    // Another full interval stays aligned with server time without cumulative forward drift.
    vi.advanceTimersByTime(30_000)
    await nextTick()
    expect(canvas.props('nowMs')).toBe(NOW + 60_000)
  })

  test('commits running task and finished concurrency rail bounds against the new snapshot timestamp rather than a stale nowMs prop', async () => {
    useSyncedFakeTimers()
    const initialSnap = makeSnapshot({
      serverNowMs: NOW,
      concurrency: {
        slots: 3,
        current: 0,
        peak: 1,
        points: [
          { at: NOW - 20 * MINUTE, active: 1 },
          { at: NOW - 10 * MINUTE, active: 0 },
        ],
      },
      spans: makeSnapshot().spans.map((span) => ({
        ...span,
        endedAt: span.endedAt ?? NOW - 10 * MINUTE,
      })),
    })

    // Second snapshot arrives 3s later (< 2px at 1h scale) with a new running span and a newly completed burst.
    const T1 = NOW + 3_000
    const nextSnap = makeSnapshot({
      serverNowMs: T1,
      concurrency: {
        slots: 3,
        current: 0,
        peak: 3,
        points: [
          { at: NOW - 20 * MINUTE, active: 1 },
          { at: NOW - 10 * MINUTE, active: 0 },
          { at: NOW + 1_000, active: 3 },
          { at: T1, active: 0 },
        ],
      },
      spans: [
        ...initialSnap.spans,
        {
          id: 901,
          conversationId: 'thr_author',
          projectId: 'prj_1',
          stage: 'working',
          occupiesSlot: false,
          startedAt: NOW - 2 * MINUTE,
          endedAt: null,
          label: '新启动的任务',
          seqStart: 90,
          seqEnd: null,
        },
      ],
    })

    let currentSnap = initialSnap
    vi.spyOn(api, 'getPulse').mockImplementation(async () => currentSnap)

    const wrapper = mountPulse('wide')
    await flushPromises()
    await nextTick()

    expect(wrapper.findAll('.pulse-ribbon-bar.is-full')).toHaveLength(0)

    // Advance 3s (< 2px) and trigger a fresh snapshot load via stream reconnect.
    vi.advanceTimersByTime(3_000)
    currentSnap = nextSnap
    state.stream = 'connecting'
    await nextTick()
    state.stream = 'open'
    await flushPromises()
    await nextTick()

    const scheduler = wrapper.findComponent(DouScheduler)
    const doc = scheduler.props('modelValue') as GanttDocument
    const newRunningTask = doc.tasks.find((task) => task.id === '901')
    expect(newRunningTask).toBeDefined()
    expect(newRunningTask?.end).toBe(T1)

    // The newly completed full-concurrency burst [NOW + 1s, T1] must not be clipped at stale NOW.
    expect(wrapper.findAll('.pulse-ribbon-bar.is-full').length).toBeGreaterThan(0)
  })

  test('catches up finished concurrency rail bars after unhovering when a snapshot arrived while hovered', async () => {
    useSyncedFakeTimers()
    const initialSnap = makeSnapshot({
      serverNowMs: NOW,
      concurrency: {
        slots: 3,
        current: 0,
        peak: 1,
        points: [
          { at: NOW - 20 * MINUTE, active: 1 },
          { at: NOW - 15 * MINUTE, active: 0 },
        ],
      },
      spans: makeSnapshot().spans.map((span) => ({
        ...span,
        endedAt: span.endedAt ?? NOW - 15 * MINUTE,
      })),
    })

    const T1 = NOW + 20_000
    const burstSnap = makeSnapshot({
      serverNowMs: T1,
      concurrency: {
        slots: 3,
        current: 0,
        peak: 3,
        points: [
          { at: NOW - 20 * MINUTE, active: 1 },
          { at: NOW - 15 * MINUTE, active: 0 },
          { at: NOW + 5_000, active: 3 },
          { at: NOW + 15_000, active: 0 },
        ],
      },
      spans: initialSnap.spans,
    })

    let currentSnap = initialSnap
    vi.spyOn(api, 'getPulse').mockImplementation(async () => currentSnap)

    const wrapper = mountPulse('wide')
    await flushPromises()
    await nextTick()

    // Hover canvas so canvasNowMs stays frozen at NOW.
    await wrapper.get('[data-pulse-canvas]').trigger('pointerenter')
    await nextTick()

    // While hovered, a new snapshot arrives whose burst happened and finished after NOW.
    vi.advanceTimersByTime(20_000)
    currentSnap = burstSnap
    state.stream = 'connecting'
    await nextTick()
    state.stream = 'open'
    await flushPromises()
    await nextTick()

    // Still clipped at frozen NOW while hovered.
    expect(wrapper.findAll('.pulse-ribbon-bar.is-full')).toHaveLength(0)

    // Unhovering catches canvasNowMs up to T1 without changing concurrency/allSpans refs;
    // the completed burst bar must now render immediately.
    await wrapper.get('[data-pulse-canvas]').trigger('pointerleave')
    await nextTick()
    expect(wrapper.findAll('.pulse-ribbon-bar.is-full').length).toBeGreaterThan(0)
  })

  test('resets shared handoff and rail tooltips on wheel scroll/zoom and when handoff overlay unmounts and remounts', async () => {
    useSyncedFakeTimers()
    const base = makeSnapshot()
    const points = Array.from({ length: 24 }, (_, index) => ({
      at: NOW - (30 - index) * MINUTE,
      active: index % 2 === 0 ? 3 : 1,
    }))
    vi.spyOn(api, 'getPulse').mockResolvedValue(
      makeSnapshot({
        concurrency: { slots: 3, current: 2, peak: 3, points },
        handoffs: base.handoffs,
      }),
    )

    const wrapper = mountPulse('wide')
    await flushPromises()
    await nextTick()

    const scheduler = wrapper.findComponent(DouScheduler)
    const schedulerVm = scheduler.vm as unknown as {
      fit: (range?: [number, number]) => void
    }

    // 1. Open the handoff tooltip by hovering a handoff arc.
    const hitBefore = wrapper.get('.pulse-handoff-hit')
    hitBefore.element.dispatchEvent(
      new PointerEvent('pointerover', { pointerType: 'mouse', bubbles: true }),
    )
    vi.advanceTimersByTime(100)
    await nextTick()
    expect(visibleTipText()).toContain('请求审阅')

    // Pan/fit the scheduler far into the past so all handoff arcs leave the viewport and overlay unmounts.
    schedulerVm.fit([NOW - 6 * 60 * MINUTE, NOW - 5 * 60 * MINUTE])
    await nextTick()
    expect(wrapper.find('[data-pulse-handoff-svg]').exists()).toBe(false)
    expect(visibleTipText().trim()).toBe('')

    // Fit back to the live window so overlay remounts: no stale tooltip may pop up automatically.
    schedulerVm.fit([NOW - 60 * MINUTE, NOW])
    await nextTick()
    expect(wrapper.find('[data-pulse-handoff-svg]').exists()).toBe(true)
    expect(visibleTipText().trim()).toBe('')

    // 2. Hover a handoff arc during the 80ms show delay, then unmount overlay via viewport change before delay elapses.
    const hitMidDelay = wrapper.get('.pulse-handoff-hit')
    hitMidDelay.element.dispatchEvent(
      new PointerEvent('pointerover', { pointerType: 'mouse', bubbles: true }),
    )
    vi.advanceTimersByTime(30)
    schedulerVm.fit([NOW - 6 * 60 * MINUTE, NOW - 5 * 60 * MINUTE])
    await nextTick()
    vi.advanceTimersByTime(100)
    await nextTick()
    schedulerVm.fit([NOW - 60 * MINUTE, NOW])
    await nextTick()
    expect(wrapper.find('[data-pulse-handoff-svg]').exists()).toBe(true)
    expect(visibleTipText().trim()).toBe('')

    // 3. Wheel scrolling/zooming on the canvas closes an open concurrency rail tooltip immediately.
    const fullBar = wrapper.find('.pulse-ribbon-bar.is-full')
    expect(fullBar.exists()).toBe(true)
    fullBar.element.dispatchEvent(
      new PointerEvent('pointerover', { pointerType: 'mouse', bubbles: true }),
    )
    vi.advanceTimersByTime(100)
    await nextTick()
    expect(visibleTipText()).toContain('3 / 3')

    wrapper
      .get('[data-pulse-canvas]')
      .element.dispatchEvent(new WheelEvent('wheel', { deltaX: 120, bubbles: true }))
    await nextTick()
    expect(visibleTipText().trim()).toBe('')
  })
})
