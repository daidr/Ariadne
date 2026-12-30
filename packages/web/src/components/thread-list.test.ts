// @vitest-environment happy-dom
import type { ProjectView, ThreadView } from '@ariadne/core'
import { mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { nextTick } from 'vue'
import { dayText, locale, t } from '../i18n'
import * as store from '../store'
import { state } from '../store'
import RecapNotice from './RecapNotice.vue'
import ThreadList from './ThreadList.vue'
import { openGroups } from './thread-list'

const wrappers: VueWrapper[] = []

function makeThread(over: Partial<ThreadView> & { id: string; title: string }): ThreadView {
  return {
    projectId: 'prj_1',
    nodeId: null,
    stage: 'working',
    lastReport: null,
    lastSummary: null,
    lastHeadline: null,
    lastArtifacts: [],
    workspace: null,
    merged: null,
    archived: false,
    changes: null,
    pullRequest: null,
    aside: null,
    stopped: null,
    references: [],
    endedReferences: [],
    model: null,
    effort: null,
    branchSlug: null,
    usage: {
      input: 0,
      output: 0,
      cached: 0,
      cacheWrite: 0,
      reasoning: 0,
      cost: { USD: 0, CNY: 0 },
    },
    progress: null,
    doing: null,
    createdAt: 1000,
    updatedAt: 1000,
    activeAt: 1000,
    reviewOf: null,
    review: null,
    auto: false,
    autopilotHeld: null,
    ...over,
  }
}

function setThreads(threads: ThreadView[]) {
  state.detail = {
    project: { id: 'prj_1', name: 'Demo', coordinatorId: 'crd_1' } as ProjectView,
    threads,
    needsMe: [],
    hasTracker: false,
  }
}

beforeEach(() => {
  locale.value = 'zh-CN'
  openGroups.value = ['review', 'waiting', 'working', 'paused', 'idle']
})

afterEach(() => {
  wrappers.splice(0).forEach((wrapper) => wrapper.unmount())
  vi.restoreAllMocks()
  state.detail = null
})

test.each([false, true])('shows the exact count above 99, archived: %s', async (archived) => {
  setThreads(
    Array.from({ length: 127 }, (_, i) =>
      makeThread({
        id: `thr_${i}`,
        title: `任务 ${i}`,
        stage: 'done',
        archived,
      }),
    ),
  )
  const wrapper = mount(ThreadList)
  wrappers.push(wrapper)
  const button = wrapper.get('.group-toggle')
  expect(button.attributes('aria-expanded')).toBe('false')
  const label = `${t(archived ? 'threads.group.archived' : 'threads.group.done')} 127`
  expect(button.text()).toBe(label)
  expect(button.find('.dou-badge, .dou-tag').exists()).toBe(false)
  await button.trigger('click')
  expect(button.attributes('aria-expanded')).toBe('true')
  expect(button.text()).toBe(label)
})

test('compact rows keep title, time, activity, progress and review details with a separate PR link', async () => {
  const title = '研读 Persona，设计自动整理的全局知识库与知识导图'
  const url = 'https://github.com/daidr/Ariadne/pull/353'
  setThreads([
    makeThread({
      id: 'author',
      title,
      stage: 'review',
      lastHeadline: '修复文档提交时误收录旧答案的问题',
      changes: { files: 26, added: 3509, removed: 2450 },
      progress: { done: 11, total: 12 },
      review: { reviewerId: 'reviewer', rounds: 2, reviewing: false },
      pullRequest: {
        number: 353,
        url,
        title,
        state: 'open',
        headSha: 'abc123',
        checks: { state: 'success', failed: [] },
      },
    }),
    makeThread({
      id: 'reviewer',
      title: '审阅',
      stage: 'done',
      reviewOf: 'author',
      lastHeadline: '复审通过',
    }),
  ])
  const wrapper = mount(ThreadList, { props: { compact: true } })
  wrappers.push(wrapper)
  expect(wrapper.get('.thread-menu').classes()).toContain('dou-menu--actions-line')
  const row = wrapper.get('.row-compact')
  expect(row.get('.row-title').text()).toBe(title)
  expect(row.get('.row-title').classes()).toContain('is-truncate')
  expect(row.get('.row-head .row-time').text()).not.toBe('')
  expect(row.get('.row-foot .row-line').text()).toBe('修复文档提交时误收录旧答案的问题')
  expect(row.get('.row-foot .row-progress').text()).toContain('11/12')
  expect(row.get('.row-stage').find('[role="img"]').exists()).toBe(true)
  expect(wrapper.get('.review-toggle').text()).toBe('2')
  expect(row.get('.change-totals').attributes('title')).toContain('+3509 −2450')
  expect(row.get('.row-details .totals-added').text()).toBe('+3509')
  expect(row.get('.row-details .totals-removed').text()).toBe('−2450')
  expect(wrapper.get(`a[href="${url}"]`).element.closest('button')).toBeNull()
  const open = vi.spyOn(store, 'openThread').mockResolvedValue(undefined)
  expect(wrapper.find('.row-nested').exists()).toBe(false)
  await wrapper.get('.review-toggle').trigger('click')
  expect(wrapper.get('.review-toggle').attributes('aria-expanded')).toBe('true')
  expect(wrapper.get('.row-nested .row-title').text()).toBe('复审通过')
  expect(wrapper.find('.row-nested .row-foot').exists()).toBe(false)
  expect(wrapper.get('.row-nested .row-title').classes()).toContain('is-truncate')
  expect(wrapper.find('.row-nested svg').exists()).toBe(false)
  expect(wrapper.get('.row-nested .row-title').attributes('title')).toBe('复审通过')
  expect(open).not.toHaveBeenCalled()
  await wrapper.get('.row-nested .row-title').trigger('click')
  expect(open).toHaveBeenCalledWith('reviewer', {})
  await row.get('.row-head .row-time').trigger('click')
  expect(open).toHaveBeenLastCalledWith('author', {})
  await wrapper.setProps({ compact: false })
  expect(wrapper.get('.row-title').classes()).toContain('is-truncate')
  expect(wrapper.get('.row-title').text()).toBe(title)
  expect(row.get('.row-head .row-time').text()).not.toBe('')
  expect(row.get('.row-foot .row-progress').text()).toContain('11/12')
  expect(wrapper.find('.thread-actions .row-time, .thread-actions .row-progress').exists()).toBe(
    false,
  )
  await wrapper.get('.review-toggle').trigger('click')
  expect(wrapper.find('.row-nested').exists()).toBe(false)
  expect(open).toHaveBeenCalledTimes(2)
})

test('a reminder keeps totals and progress out of the title and can wrap above PR actions', async () => {
  const aside = {
    until: new Date(2030, 10, 14).getTime(),
    reason: '等待发布',
    by: 'user',
    due: false,
  }
  const thread = makeThread({
    id: 'author',
    title: '检查布局',
    stage: 'idle',
    aside,
    progress: { done: 11, total: 12 },
    changes: { added: 1234, removed: 1234, files: 12 },
  })
  openGroups.value = ['aside', 'idle']
  setThreads([thread])
  const wrapper = mount(ThreadList)
  wrappers.push(wrapper)
  expect(wrapper.get('.row-compact .row-head .row-title').text()).toBe(thread.title)
  expect(wrapper.get('.row-foot .row-progress').text()).toContain('11/12')
  expect(wrapper.get('.row-meta .row-reminder').text()).toBe(
    t('aside.until', { date: dayText(aside.until) }),
  )
  expect(wrapper.get('.row-details .totals-added').text()).toBe('+1234')
  setThreads([
    {
      ...thread,
      review: { reviewerId: 'reviewer', rounds: 2, reviewing: false },
      pullRequest: {
        number: 1355,
        url: 'https://github.com/daidr/Ariadne/pull/1355',
        title: thread.title,
        state: 'open',
        headSha: 'abc123',
        checks: { state: 'success', failed: [] },
      },
    },
    makeThread({ id: 'reviewer', title: '审阅', stage: 'done', reviewOf: 'author' }),
  ])
  await nextTick()
  expect(wrapper.get('.row-reminder + .row-details .totals-removed').text()).toBe('−1234')
  expect(wrapper.get('.thread-actions a').text()).toContain('#1355')
  await wrapper.get('.review-toggle').trigger('click')
  expect(wrapper.find('.row-nested').exists()).toBe(true)
  setThreads([{ ...thread, aside: { ...aside, due: true } }])
  await nextTick()
  expect(wrapper.find('.row-reminder').exists()).toBe(false)
  expect(wrapper.get('.row-title').text()).toBe(thread.title)
})

test('a PR without change totals reserves its line only while the link is present', async () => {
  const thread = makeThread({ id: 'pr', title: '任务', stage: 'idle', lastHeadline: '进度更新' })
  setThreads([thread])
  const wrapper = mount(ThreadList)
  wrappers.push(wrapper)
  expect(wrapper.find('.row-has-actions, .thread-actions').exists()).toBe(false)
  setThreads([
    {
      ...thread,
      pullRequest: {
        number: 355,
        url: 'https://github.com/daidr/Ariadne/pull/355',
        title: thread.title,
        state: 'open',
        headSha: 'abc123',
        checks: { state: 'success', failed: [] },
      },
    },
  ])
  await nextTick()
  expect(wrapper.get('.row-has-actions .row-details').text()).toBe('')
  expect(wrapper.get('.thread-actions a').text()).toContain('#355')
  expect(wrapper.get('.row-foot .row-line').text()).toBe('进度更新')
  setThreads([thread])
  await nextTick()
  expect(wrapper.find('.row-has-actions, .thread-actions').exists()).toBe(false)
  expect(wrapper.get('.row-foot .row-line').text()).toBe('进度更新')
})

test.each([false, true])(
  'review toggles work independently without a PR, compact: %s',
  async (compact) => {
    setThreads(
      ['1', '2'].flatMap((id) => [
        makeThread({
          id,
          title: `任务 ${id}`,
          review: { reviewerId: `r${id}`, reviewing: true, rounds: 1 },
        }),
        makeThread({ id: `r${id}`, title: `审阅 ${id}`, reviewOf: id, doing: `检查 ${id}` }),
      ]),
    )
    const wrapper = mount(ThreadList, { props: { compact } })
    wrappers.push(wrapper)
    const toggles = () => wrapper.findAll('.review-toggle')
    expect(toggles()).toHaveLength(2)
    expect(wrapper.find('.row-nested').exists()).toBe(false)
    await toggles()[0]!.trigger('click')
    expect(wrapper.findAll('.row-nested')).toHaveLength(1)
    await toggles()[1]!.trigger('click')
    expect(wrapper.findAll('.row-nested')).toHaveLength(2)
    await toggles()[0]!.trigger('click')
    expect(wrapper.findAll('.row-nested')).toHaveLength(1)
    expect(toggles()[0]!.attributes('aria-expanded')).toBe('false')
    expect(toggles()[1]!.attributes('aria-expanded')).toBe('true')
  },
)

test('recap keeps merged reviews folded and opens the reviewer separately from the author', async () => {
  const url = 'https://github.com/daidr/Ariadne/pull/355'
  setThreads([
    makeThread({
      id: 'author',
      title: '修订讨论串列表',
      stage: 'done',
      review: { reviewerId: 'reviewer', rounds: 2, reviewing: false },
      pullRequest: {
        number: 355,
        url,
        title: '列表修改',
        state: 'merged',
        headSha: 'abc123',
        checks: { state: 'success', failed: [] },
      },
    }),
    makeThread({
      id: 'reviewer',
      reviewOf: 'author',
      title: 'AI 审阅',
      stage: 'done',
      lastHeadline: '复审通过',
    }),
    makeThread({ id: 'other', title: '另一个讨论串', stage: 'done' }),
  ])
  const open = vi.spyOn(store, 'openThread').mockResolvedValue(undefined)
  const wrapper = mount(RecapNotice, {
    props: {
      notice: {
        id: 'notice',
        kind: 'recap',
        conversationId: 'crd_1',
        since: 0,
        createdAt: 7200000,
        done: ['other'],
        merged: ['author'],
        waiting: [],
        asks: [],
      },
    },
  })
  wrappers.push(wrapper)
  const recap = wrapper.get('.recap-toggle')
  const counts = recap.text()
  await recap.trigger('click')
  const toggle = wrapper.get('.review-toggle')
  expect(toggle.attributes('aria-expanded')).toBe('false')
  expect(wrapper.find('.row-nested, .review-mark').exists()).toBe(false)
  expect(wrapper.get(`a[href="${url}"]`).element.closest('button')).toBeNull()
  await toggle.trigger('click')
  expect(open).not.toHaveBeenCalled()
  expect(toggle.attributes('aria-expanded')).toBe('true')
  expect(recap.text()).toBe(counts)
  expect(wrapper.findAll('.row-title').map((node) => node.text())).toEqual([
    '修订讨论串列表',
    '复审通过',
    '另一个讨论串',
  ])
  await wrapper.get('.row-nested .row-title').trigger('click')
  expect(open).toHaveBeenCalledWith('reviewer')
  await toggle.trigger('click')
  expect(wrapper.find('.row-nested').exists()).toBe(false)
  expect(open).toHaveBeenCalledTimes(1)
  await wrapper.get('.row-title').trigger('click')
  expect(open).toHaveBeenLastCalledWith('author')
})

test('no empty activity or completed progress in compact rows', () => {
  setThreads([
    makeThread({
      id: 'empty',
      title: '空闲讨论串',
      stage: 'idle',
      progress: { done: 4, total: 4 },
    }),
  ])
  const wrapper = mount(ThreadList, { props: { compact: true } })
  wrappers.push(wrapper)
  expect(wrapper.find('.row-foot, .row-progress').exists()).toBe(false)
  expect(wrapper.get('.row-stage').find('[role="img"]').exists()).toBe(true)
})

describe('ThreadList stability under concurrent updates', () => {
  test('keeps row order and status-line structure stable while concurrent working threads update', async () => {
    setThreads([
      makeThread({ id: 'thr_1', title: '任务一', stage: 'working', createdAt: 100, activeAt: 100 }),
      makeThread({ id: 'thr_2', title: '任务二', stage: 'queued', createdAt: 200, activeAt: 120 }),
      makeThread({
        id: 'thr_3',
        title: '任务三',
        stage: 'working',
        createdAt: 300,
        activeAt: 110,
        doing: '分析日志',
      }),
    ])

    const wrapper = mount(ThreadList)
    wrappers.push(wrapper)

    const titles = () => wrapper.findAll('.row-title').map((node) => node.text().trim())
    const feet = () => wrapper.findAll('.row-foot').map((node) => node.text().trim())

    expect(wrapper.get('.row-title').classes()).toContain('is-truncate')
    expect(titles()).toEqual(['任务三', '任务二', '任务一'])
    expect(feet()).toEqual(['分析日志', '排队中', '工作中'])

    // Simulate concurrent tool steps, todo changes, and queued -> working transitions
    // bumping activeAt in reverse order.
    setThreads([
      makeThread({
        id: 'thr_1',
        title: '任务一',
        stage: 'working',
        createdAt: 100,
        activeAt: 900,
        doing: '修改组件',
      }),
      makeThread({
        id: 'thr_2',
        title: '任务二',
        stage: 'working',
        createdAt: 200,
        activeAt: 800,
        doing: null,
      }),
      makeThread({
        id: 'thr_3',
        title: '任务三',
        stage: 'working',
        createdAt: 300,
        activeAt: 400,
        doing: null,
      }),
    ])
    await nextTick()

    expect(titles()).toEqual(['任务三', '任务二', '任务一'])
    expect(feet()).toEqual(['工作中', '工作中', '修改组件'])
  })

  test('moves a thread needing attention to waiting without shuffling remaining working threads', async () => {
    setThreads([
      makeThread({ id: 'thr_1', title: '任务一', stage: 'working', createdAt: 100, activeAt: 500 }),
      makeThread({ id: 'thr_2', title: '任务二', stage: 'working', createdAt: 200, activeAt: 300 }),
      makeThread({ id: 'thr_3', title: '任务三', stage: 'working', createdAt: 300, activeAt: 200 }),
    ])

    const wrapper = mount(ThreadList)
    wrappers.push(wrapper)

    setThreads([
      makeThread({ id: 'thr_1', title: '任务一', stage: 'working', createdAt: 100, activeAt: 900 }),
      makeThread({ id: 'thr_2', title: '任务二', stage: 'answer', createdAt: 200, activeAt: 850 }),
      makeThread({ id: 'thr_3', title: '任务三', stage: 'working', createdAt: 300, activeAt: 400 }),
    ])
    await nextTick()

    const waitingTitles = wrapper
      .findAll('#thread-group-waiting .row-title')
      .map((node) => node.text().trim())
    const workingTitles = wrapper
      .findAll('#thread-group-working .row-title')
      .map((node) => node.text().trim())

    expect(waitingTitles).toEqual(['任务二'])
    expect(workingTitles).toEqual(['任务三', '任务一'])
  })
})
