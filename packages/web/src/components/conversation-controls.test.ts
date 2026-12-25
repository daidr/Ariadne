// @vitest-environment happy-dom
import type { ArtifactSummary, BackgroundView } from '@ariadne/core'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { nextTick } from 'vue'
import { api, type UpdateStatus } from '../api'
import { locale } from '../i18n'
import { openThread, state, stopBackground } from '../store'
import ArtifactFeedbackNotice from './ArtifactFeedbackNotice.vue'
import feedbackSource from './ArtifactFeedbackNotice.vue?raw'
import BackgroundCommand from './BackgroundCommand.vue'
import BackgroundTasks from './BackgroundTasks.vue'
import ConversationActivity from './ConversationActivity.vue'
import ConversationBar from './ConversationBar.vue'

const mocks = vi.hoisted(() => ({ openView: vi.fn() }))
vi.mock('../api', () => ({ api: { streamCommandOutput: vi.fn() } }))
vi.mock('../store', async () => {
  const { computed, reactive } = await import('vue')
  const mockState = reactive({
    stream: 'open',
    detail: null as { threads: { id: string }[] } | null,
    updateStatus: null as UpdateStatus | null,
  })
  return {
    state: mockState,
    threadsById: computed(
      () => new Map((mockState.detail?.threads ?? []).map((item) => [item.id, item])),
    ),
    stopBackground: vi.fn(),
    report: vi.fn(),
    endWait: vi.fn(),
    openThread: vi.fn(),
  }
})
vi.mock('../opened-from', () => ({ useOpenView: () => mocks.openView }))

const commands: BackgroundView[] = [
  {
    id: 'cmd-1',
    command: 'bun run dev',
    startedAt: Date.now(),
    url: 'http://localhost:5173/',
    result: null,
  },
  { id: 'cmd-2', command: 'bun run test --watch', startedAt: Date.now(), url: null, result: null },
]
const wrappers: VueWrapper[] = []
async function* outputStream(
  command: BackgroundView,
  tail: string,
  signal?: AbortSignal,
): AsyncGenerator<{ command: BackgroundView; tail: string }> {
  yield { command, tail }
  await new Promise<void>((resolve) => {
    if (signal?.aborted) {
      resolve()
      return
    }
    signal?.addEventListener('abort', () => resolve(), { once: true })
  })
}

beforeEach(() => {
  locale.value = 'zh-CN'
  vi.mocked(api.streamCommandOutput).mockImplementation((_threadId, commandId, signal) => {
    const command = commands.find((item) => item.id === commandId) ?? commands[0]!
    return outputStream(command, 'Ready', signal)
  })
})
afterEach(() => {
  wrappers.splice(0).forEach((wrapper) => wrapper.unmount())
  state.detail = null
  document.body.innerHTML = ''
  vi.useRealTimers()
  vi.clearAllMocks()
})
const global = { stubs: { DouCodeBlock: { props: ['code'], template: '<pre>{{ code }}</pre>' } } }

test('one task capsule opens details, switches output, and stops the selected task', async () => {
  const wrapper = mount(BackgroundTasks, {
    props: { conversationId: 'thr-1', commands },
    attachTo: document.body,
    global,
  })
  wrappers.push(wrapper)
  expect(wrapper.text()).toBe('2 个任务运行中')
  expect(api.streamCommandOutput).not.toHaveBeenCalled()
  await wrapper.get('button').trigger('click')
  await flushPromises()
  expect(api.streamCommandOutput).toHaveBeenCalledWith('thr-1', 'cmd-1', expect.any(AbortSignal))
  const firstSignal = vi.mocked(api.streamCommandOutput).mock.calls[0]![2]!
  const choice = [...document.querySelectorAll<HTMLButtonElement>('button')].find(
    (button) => button.textContent?.trim() === 'bun run test --watch',
  )!
  choice.click()
  await flushPromises()
  expect(firstSignal.aborted).toBe(true)
  expect(api.streamCommandOutput).toHaveBeenLastCalledWith(
    'thr-1',
    'cmd-2',
    expect.any(AbortSignal),
  )
  const stop = [...document.querySelectorAll<HTMLButtonElement>('button')].find(
    (button) => button.getAttribute('aria-label') === '停止',
  )!
  stop.click()
  await flushPromises()
  expect(stopBackground).toHaveBeenCalledWith('thr-1', 'cmd-2')
  await wrapper.get('button').trigger('click')
  await flushPromises()
  expect(vi.mocked(api.streamCommandOutput).mock.calls.at(-1)![2]!.aborted).toBe(true)
})

test('task output streams without polling and closing aborts the active stream', async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] })
  let push!: (value: { command: BackgroundView; tail: string }) => void
  vi.mocked(api.streamCommandOutput).mockImplementation((_threadId, _commandId, signal) =>
    (async function* () {
      const next = await new Promise<{ command: BackgroundView; tail: string }>((resolve) => {
        push = resolve
      })
      if (!signal?.aborted) yield next
    })(),
  )
  const wrapper = mount(BackgroundCommand, {
    props: { threadId: 'thr-1', command: commands[0]! },
    global,
  })
  wrappers.push(wrapper)
  await vi.advanceTimersByTimeAsync(5000)
  expect(api.streamCommandOutput).toHaveBeenCalledTimes(1)
  const signal = vi.mocked(api.streamCommandOutput).mock.calls[0]![2]!
  wrapper.unmount()
  expect(signal.aborted).toBe(true)
  push({ command: commands[0]!, tail: 'late output' })
  await flushPromises()
  await vi.advanceTimersByTimeAsync(5000)
  expect(api.streamCommandOutput).toHaveBeenCalledTimes(1)
})

test.each([false, true])(
  'long feedback wraps and keeps both links usable (done: %s)',
  async (done) => {
    // Vitest skips SFC styles. Check the shared wrapping rule here, not pixel widths in happy-dom.
    const sheet = document.createElement('style')
    sheet.textContent = feedbackSource.match(/<style[^>]*>([\s\S]*?)<\/style>/)?.[1] ?? ''
    document.body.append(sheet)
    const title = 'WorkspaceConfiguration'.repeat(5)
    const path = `src/${title}/settings.json`
    const wrapper = mount(ArtifactFeedbackNotice, {
      attachTo: document.body,
      props: {
        notice: {
          kind: 'artifact-feedback',
          id: 'notice-1',
          conversationId: 'thr-1',
          artifactId: 'art-1',
          title,
          round: 1,
          createdAt: 1,
          done,
          summary: done ? path : null,
          items: [{ kind: 'comment', action: 'create', threadId: 'c1', body: path, where: '' }],
        },
      },
    })
    wrappers.push(wrapper)
    expect(getComputedStyle(wrapper.element).overflowWrap).toBe('anywhere')
    const link = wrapper.get('.feedback-text .dou-link')
    expect(link.text()).toBe(title)
    await link.trigger('click')
    expect(mocks.openView).toHaveBeenCalledWith({ kind: 'artifact', id: 'art-1' })
    const toggle = wrapper.get('.feedback-toggle')
    expect(wrapper.find('.feedback-items').exists()).toBe(false)
    await toggle.trigger('click')
    expect(wrapper.get('.feedback-items').text()).toContain(path)
    await toggle.trigger('click')
    expect(wrapper.find('.feedback-items').exists()).toBe(false)
  },
)

test('changes and artifact capsules open their corresponding views', async () => {
  const artifact = { id: 'art-1', kind: 'document', title: '验收记录' } as ArtifactSummary
  const wrapper = mount(ConversationBar, {
    props: {
      conversationId: 'thr-1',
      changes: { threadId: 'thr-1', totals: { added: 3, removed: 1, files: 1 } },
      artifacts: [artifact],
      background: [],
    },
    attachTo: document.body,
    global,
  })
  wrappers.push(wrapper)
  await wrapper.findAll('button')[0]!.trigger('click')
  expect(mocks.openView).toHaveBeenCalledWith({ kind: 'changes', threadId: 'thr-1' })
  await wrapper.findAll('button')[1]!.trigger('click')
  await flushPromises()
  const item = [...document.querySelectorAll<HTMLButtonElement>('button')].find(
    (button) => button.textContent?.trim() === artifact.title,
  )!
  item.click()
  await flushPromises()
  expect(mocks.openView).toHaveBeenCalledWith({ kind: 'artifact', id: 'art-1' })
})

test('changes capsule hides zero-file diffs and falls back to label alongside a pull request', async () => {
  const pullRequest = {
    number: 42,
    url: 'https://github.com/example/repo/pull/42',
    title: 'Fix diff entry',
    state: 'open' as const,
    headSha: 'abc1234',
    checks: { state: 'success' as const, failed: [] },
  }
  const wrapper = mount(ConversationBar, {
    props: {
      conversationId: 'thr-1',
      changes: { threadId: 'thr-1', totals: { added: 0, removed: 0, files: 0 } },
      artifacts: [],
      background: [],
      thread: { id: 'thr-1', pullRequest },
    },
    attachTo: document.body,
    global,
  })
  wrappers.push(wrapper)
  expect(wrapper.find('button[aria-label="改动"]').exists()).toBe(false)
  expect(wrapper.text()).toContain('#42')

  await wrapper.setProps({ changes: { threadId: 'thr-1', totals: null } })
  const diffButton = wrapper.get('button[aria-label="改动"]')
  expect(diffButton.text()).toContain('改动')
  await diffButton.trigger('click')
  expect(mocks.openView).toHaveBeenCalledWith({ kind: 'changes', threadId: 'thr-1' })
})

test('conversation bar converts vertical wheel to horizontal scroll and toggles edge fades', async () => {
  const observerState: { callback: ResizeObserverCallback | null } = { callback: null }
  const OriginalResizeObserver = globalThis.ResizeObserver
  globalThis.ResizeObserver = class MockResizeObserver {
    constructor(cb: ResizeObserverCallback) {
      observerState.callback = cb
    }
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver

  try {
    const artifact = { id: 'art-1', kind: 'document', title: '验收记录' } as ArtifactSummary
    const wrapper = mount(ConversationBar, {
      props: {
        conversationId: 'thr-1',
        changes: { threadId: 'thr-1', totals: { added: 12, removed: 4, files: 2 } },
        artifacts: [artifact],
        background: commands,
      },
      attachTo: document.body,
      global,
    })
    wrappers.push(wrapper)

    const bar = wrapper.get<HTMLElement>('[data-conversation-bar]').element
    let scrollWidth = 200
    let clientWidth = 200
    let scrollLeft = 0
    Object.defineProperties(bar, {
      scrollWidth: { configurable: true, get: () => scrollWidth },
      clientWidth: { configurable: true, get: () => clientWidth },
      scrollLeft: {
        configurable: true,
        get: () => scrollLeft,
        set: (value: number) => {
          scrollLeft = value
        },
      },
    })

    // Non-overflowing bar has no fades and does not hijack vertical wheel scrolling.
    observerState.callback?.([], {} as ResizeObserver)
    await flushPromises()
    expect(bar.classList.contains('is-scrollable')).toBe(false)
    expect(bar.classList.contains('is-fade-left')).toBe(false)
    expect(bar.classList.contains('is-fade-right')).toBe(false)
    const nonOverflowWheel = new WheelEvent('wheel', { deltaY: 60, cancelable: true })
    bar.dispatchEvent(nonOverflowWheel)
    expect(nonOverflowWheel.defaultPrevented).toBe(false)
    expect(scrollLeft).toBe(0)

    // Overflowing bar at start shows only right edge fade.
    scrollWidth = 420
    clientWidth = 200
    observerState.callback?.([], {} as ResizeObserver)
    await flushPromises()
    expect(bar.classList.contains('is-scrollable')).toBe(true)
    expect(bar.classList.contains('is-fade-left')).toBe(false)
    expect(bar.classList.contains('is-fade-right')).toBe(true)

    // Vertical mouse wheel scrolls horizontally and reveals both edge fades in the middle.
    const wheelRight = new WheelEvent('wheel', { deltaY: 100, cancelable: true })
    bar.dispatchEvent(wheelRight)
    await flushPromises()
    expect(wheelRight.defaultPrevented).toBe(true)
    expect(scrollLeft).toBe(100)
    expect(bar.classList.contains('is-fade-left')).toBe(true)
    expect(bar.classList.contains('is-fade-right')).toBe(true)

    // Trackpad horizontal scroll (deltaX !== 0) and pinch-zoom (ctrlKey) are left to native handling.
    const trackpadWheel = new WheelEvent('wheel', { deltaX: 24, deltaY: 4, cancelable: true })
    bar.dispatchEvent(trackpadWheel)
    expect(trackpadWheel.defaultPrevented).toBe(false)
    expect(scrollLeft).toBe(100)

    const zoomWheel = new WheelEvent('wheel', { deltaY: 40, cancelable: true })
    Object.defineProperty(zoomWheel, 'ctrlKey', { value: true })
    bar.dispatchEvent(zoomWheel)
    expect(zoomWheel.defaultPrevented).toBe(false)
    expect(scrollLeft).toBe(100)

    // Line-mode wheel scrolls to the end and clears the right edge fade.
    const wheelEnd = new WheelEvent('wheel', {
      deltaY: 10,
      deltaMode: WheelEvent.DOM_DELTA_LINE,
      cancelable: true,
    })
    bar.dispatchEvent(wheelEnd)
    await flushPromises()
    expect(wheelEnd.defaultPrevented).toBe(true)
    expect(scrollLeft).toBe(220)
    expect(bar.classList.contains('is-fade-left')).toBe(true)
    expect(bar.classList.contains('is-fade-right')).toBe(false)

    // Native scroll back to start clears the left edge fade.
    scrollLeft = 0
    bar.dispatchEvent(new Event('scroll'))
    await flushPromises()
    expect(bar.classList.contains('is-fade-left')).toBe(false)
    expect(bar.classList.contains('is-fade-right')).toBe(true)
  } finally {
    globalThis.ResizeObserver = OriginalResizeObserver
  }
})

test('the status slot survives working, queued, and idle states', async () => {
  const wrapper = mount(ConversationActivity, {
    props: {
      conversationId: 'thr-1',
      working: true,
      queued: false,
      live: null,
      activity: '正在检查',
      elapsed: '0:02',
      escArmed: false,
      wait: null,
    },
    global,
  })
  wrappers.push(wrapper)
  const slot = wrapper.element
  expect(wrapper.text()).toContain('正在检查')
  await wrapper.setProps({ working: false, queued: true })
  expect(wrapper.text()).toContain('排队中')
  await wrapper.setProps({ queued: false })
  expect(wrapper.text()).toBe('')
  expect(wrapper.element).toBe(slot)
})

test('shows reviewing status in the activity slot with reviewer shortcut and lower priority than active states', async () => {
  state.detail = { threads: [{ id: 'thr-rev' }] } as never
  const reviewing = { reviewerId: 'thr-rev', rounds: 2, reviewing: true }
  const wrapper = mount(ConversationActivity, {
    props: {
      conversationId: 'thr-1',
      working: false,
      queued: false,
      live: null,
      activity: '正在检查',
      elapsed: '0:02',
      escArmed: false,
      wait: null,
      reviewing,
    },
    global,
  })
  wrappers.push(wrapper)

  expect(wrapper.text()).toContain('AI 审阅中 · 第 2 轮')
  const openBtn = wrapper.get('button')
  expect(openBtn.text()).toBe('看审阅')
  await openBtn.trigger('click')
  expect(openThread).toHaveBeenCalledWith('thr-rev')

  // Active turn takes priority over reviewing indicator.
  await wrapper.setProps({ working: true })
  expect(wrapper.text()).toContain('正在检查')
  expect(wrapper.text()).not.toContain('AI 审阅中')

  // Queued state also takes priority over reviewing indicator.
  await wrapper.setProps({ working: false, queued: true })
  expect(wrapper.text()).toContain('排队中')
  expect(wrapper.text()).not.toContain('AI 审阅中')

  // Hides shortcut button when the reviewer thread is not listed.
  state.detail = { threads: [] } as never
  await wrapper.setProps({ queued: false })
  expect(wrapper.text()).toContain('AI 审阅中 · 第 2 轮')
  expect(wrapper.find('button').exists()).toBe(false)
})

test('distinguishes draining and restarting queue reasons from concurrency slot queuing', async () => {
  state.updateStatus = null
  const wrapper = mount(ConversationActivity, {
    props: {
      conversationId: 'thr-1',
      working: false,
      queued: true,
      live: null,
      activity: '',
      elapsed: '',
      escArmed: false,
      wait: null,
    },
    global,
  })
  wrappers.push(wrapper)

  expect(wrapper.text()).toContain('排队中，有空位就开始')

  state.updateStatus = {
    version: '0.1.0',
    preferences: { channel: 'stable', automatic: true },
    canInstall: true,
    canRestart: true,
    restarting: true,
    restartPhase: 'waiting_idle',
    activeTurns: 1,
    activeBackground: 0,
    state: 'ready',
    downloadPercent: 0,
    release: null,
  }
  await nextTick()
  expect(wrapper.text()).toContain('排队中，有空位就开始')

  state.updateStatus = { ...state.updateStatus, restartPhase: 'draining' }
  await nextTick()
  expect(wrapper.text()).toContain('服务正在排空等待重启')

  state.updateStatus = { ...state.updateStatus, restartPhase: 'restarting' }
  await nextTick()
  expect(wrapper.text()).toContain('服务正在重启')

  state.updateStatus = null
})

test.each(['before', 'after'])(
  'resumes command output when the old stream fails %s reconnect',
  async (order) => {
    const old = Promise.withResolvers<{ command: BackgroundView; tail: string }>()
    vi.mocked(api.streamCommandOutput).mockImplementationOnce(async function* () {
      yield await old.promise
    })
    const wrapper = mount(BackgroundCommand, {
      props: { threadId: 'thr-1', command: commands[0]! },
      global,
    })
    wrappers.push(wrapper)
    state.stream = 'lost'
    await nextTick()
    if (order === 'before') {
      old.reject(new Error('disconnect'))
      await flushPromises()
    }
    state.stream = 'open'
    await nextTick()
    if (order === 'after') old.reject(new Error('late disconnect'))
    await flushPromises()
    expect(api.streamCommandOutput).toHaveBeenCalledTimes(2)
    expect(wrapper.get('pre').text()).toBe('Ready')
    wrapper.unmount()
    expect(vi.mocked(api.streamCommandOutput).mock.calls[1]![2]!.aborted).toBe(true)
  },
)
