// @vitest-environment happy-dom
import { mount } from '@vue/test-utils'
import type { FormBlock, MessageView } from '@ariadne/core'
import { expect, onTestFinished, test } from 'vitest'
import { h, nextTick } from 'vue'
import AskBlock from '../blocks/AskBlock.vue'
import { askDraftsKey, type AskDraft } from '../blocks/ask-drafts'
import {
  createConversationSizeEstimator,
  estimateConversationEntrySize,
  type ConversationEntryLike,
} from './conversation-estimate'
import ConversationLog from './ConversationLog.vue'

test('mounts only nearby messages, jumps to a hidden message, and anchors history prepends', async () => {
  const items = Array.from({ length: 500 }, (_, index) => ({ id: `message-${index}` }))
  const wrapper = mount(ConversationLog, {
    props: { items, loadingEarlier: false },
    attachTo: document.body,
    slots: {
      default: ({ item }: { item: { id: string } }) => h('span', { 'data-id': item.id }, item.id),
    },
  })
  try {
    const viewport = wrapper.get<HTMLElement>('[role="log"]')
    Object.defineProperty(viewport.element, 'scrollHeight', { value: 100_000 })
    expect(wrapper.findAll('[data-id]').length).toBeLessThan(20)
    expect(wrapper.find('[data-id="message-250"]').exists()).toBe(false)

    wrapper.vm.scrollToMessage('message-250')
    await nextTick()
    await viewport.trigger('scroll')
    expect(wrapper.find('[data-id="message-250"]').exists()).toBe(true)
    expect(wrapper.find('[data-id="message-0"]').exists()).toBe(false)
    const top = viewport.element.scrollTop

    await wrapper.setProps({
      items: [{ id: 'older-message' }, ...items],
      loadingEarlier: true,
    })
    expect(wrapper.find('[data-id="message-250"]').exists()).toBe(true)
    expect(viewport.element.scrollTop).toBeGreaterThan(top)
    expect(wrapper.find('[role="status"]').exists()).toBe(true)
  } finally {
    wrapper.unmount()
  }
})

test('keeps an unfinished answer when its question scrolls out of the list', async () => {
  const block: FormBlock = {
    type: 'form',
    title: 'A question',
    description: null,
    submitText: null,
    fields: [
      {
        key: 'response',
        label: 'Response',
        kind: 'text',
        required: true,
        placeholder: null,
        options: [],
        default: '',
        min: null,
        max: null,
      },
    ],
  }
  const items = Array.from({ length: 500 }, (_, index) => ({ id: `message-${index}` }))
  const wrapper = mount(ConversationLog, {
    props: { items, loadingEarlier: false },
    attachTo: document.body,
    global: { provide: { [askDraftsKey as symbol]: new Map<string, AskDraft>() } },
    slots: {
      default: ({ item }: { item: { id: string } }) =>
        item.id === 'message-0'
          ? h(AskBlock, { attentionId: 'question', block, answer: null })
          : h('span', item.id),
    },
  })
  try {
    await wrapper.get('input').setValue('unfinished answer')
    wrapper.vm.scrollToMessage('message-250')
    await nextTick()
    expect(wrapper.find('input').exists()).toBe(false)
    wrapper.vm.scrollToMessage('message-0')
    await nextTick()
    expect(wrapper.get('input').element.value).toBe('unfinished answer')
  } finally {
    wrapper.unmount()
  }
})

const estimateTall = (item: { id: string }) => (item.id.includes('tall') ? 300 : 60)

test('forwards topThreshold and function estimateSize to DouChatList for early upward preloading', async () => {
  const items = Array.from({ length: 40 }, (_, index) => ({
    id: index % 2 === 0 ? `tall-${index}` : `short-${index}`,
  }))
  const wrapper = mount(ConversationLog, {
    props: {
      items,
      loadingEarlier: false,
      topThreshold: 600,
      estimateSize: estimateTall,
    },
    attachTo: document.body,
    slots: {
      default: ({ item }: { item: { id: string } }) => h('span', { 'data-id': item.id }, item.id),
    },
  })
  try {
    const viewport = wrapper.get<HTMLElement>('[role="log"]')
    Object.defineProperty(viewport.element, 'clientHeight', { value: 600, configurable: true })
    Object.defineProperty(viewport.element, 'scrollHeight', { value: 7200, configurable: true })

    // Start well below the top threshold, then scroll upward into the 600px preload window.
    viewport.element.scrollTop = 1000
    await viewport.trigger('scroll')
    expect(wrapper.emitted('earlier')).toBeUndefined()

    viewport.element.scrollTop = 450
    await viewport.trigger('scroll')
    expect(wrapper.emitted('earlier')).toHaveLength(1)

    // Prepending an item with a 300px estimate shifts scrollTop by ~300px, not the 120px default.
    const beforePrepend = viewport.element.scrollTop
    await wrapper.setProps({
      items: [{ id: 'older-tall' }, ...items],
    })
    await nextTick()
    expect(viewport.element.scrollTop - beforePrepend).toBeGreaterThanOrEqual(250)
  } finally {
    wrapper.unmount()
  }
})

const emptyLookup = new Set<string>()
const longBody =
  '这是一段在窄屏与宽屏下折行高度差异明显的长回复内容，用于验证列宽变化不会导致上方未测量消息触发未补偿的滚动跳变。'.repeat(
    8,
  )
const makeLongEntry = (id: string): ConversationEntryLike => ({
  id,
  at: 1_000,
  message: {
    id,
    conversationId: 'crd_resize',
    author: 'coordinator',
    kind: 'chat',
    content: longBody,
    blocks: [],
    ask: null,
    attachments: [],
    mentions: [],
    comments: [],
    cites: [],
    relayedTo: [],
    replyTo: null,
    reactions: [],
    createdAt: 1_000,
    editedAt: null,
    editReason: null,
    originalContent: null,
    editedSinceRead: false,
  } satisfies MessageView,
  notice: null,
  pending: false,
})

function mockResizeObservers() {
  const observers: { cb: ResizeObserverCallback; targets: Set<Element> }[] = []
  const OriginalResizeObserver = globalThis.ResizeObserver
  class MockResizeObserver implements ResizeObserver {
    #entry: { cb: ResizeObserverCallback; targets: Set<Element> }
    constructor(cb: ResizeObserverCallback) {
      this.#entry = { cb, targets: new Set() }
      observers.push(this.#entry)
    }
    observe(target: Element) {
      this.#entry.targets.add(target)
    }
    unobserve(target: Element) {
      this.#entry.targets.delete(target)
    }
    disconnect() {
      this.#entry.targets.clear()
    }
  }
  globalThis.ResizeObserver = MockResizeObserver
  onTestFinished(() => {
    globalThis.ResizeObserver = OriginalResizeObserver
  })
  return observers
}

test('keeps a partially visible todo row still as a lower delegation expands and collapses', async () => {
  const observers = mockResizeObservers()
  const items = [{ id: 'todo' }, ...Array.from({ length: 12 }, (_, i) => ({ id: `later-${i}` }))]
  const wrapper = mount(ConversationLog, {
    props: { items, loadingEarlier: false, estimateSize: 200 },
    attachTo: document.body,
    slots: { default: ({ item }: { item: { id: string } }) => h('span', item.id) },
  })
  try {
    const viewport = wrapper.get<HTMLElement>('[role="log"]')
    Object.defineProperty(viewport.element, 'clientHeight', { value: 600 })
    Object.defineProperty(viewport.element, 'scrollHeight', { value: 2600 })
    const target = wrapper.get('[data-index="0"]').element
    const observer = observers.find((obs) => obs.targets.has(target))!
    async function resizeTodo(blockSize: number) {
      observer.cb(
        [{ target, borderBoxSize: [{ blockSize }] } as unknown as ResizeObserverEntry],
        {} as ResizeObserver,
      )
      await nextTick()
    }
    await resizeTodo(215)
    viewport.element.scrollTop = 128
    await viewport.trigger('scroll')
    void wrapper.vm.holdPosition()
    await resizeTodo(275)
    expect(viewport.element.scrollTop).toBe(128)
    await resizeTodo(215)
    expect(viewport.element.scrollTop).toBe(128)

    // Once the entire row is above the viewport, growth must shift the following messages.
    viewport.element.scrollTop = 300
    await viewport.trigger('scroll')
    await resizeTodo(275)
    expect(viewport.element.scrollTop).toBe(360)
  } finally {
    wrapper.unmount()
  }
})

test('keeps unmeasured top offsets stable when column width changes and ResizeObserver reflows visible items', async () => {
  const observers = mockResizeObservers()
  const items = Array.from({ length: 80 }, (_, index) => makeLongEntry(`message-${index}`))
  let width = 760
  const estimateSize = createConversationSizeEstimator<ConversationEntryLike>({
    conversationId: () => 'crd_resize',
    keyOf: (item) => item.id,
    context: () => ({
      viewportWidth: width,
      todoCount: 0,
      markedIds: emptyLookup,
      changeMessageIds: emptyLookup,
      openCollapseIds: emptyLookup,
    }),
  })
  const wrapper = mount(ConversationLog, {
    props: {
      items,
      loadingEarlier: false,
      estimateSize: (item: { id: string }) => estimateSize(item as ConversationEntryLike),
    },
    attachTo: document.body,
    slots: {
      default: ({ item }: { item: { id: string } }) => h('span', { 'data-id': item.id }, item.id),
    },
  })
  try {
    const viewport = wrapper.get<HTMLElement>('[role="log"]')
    Object.defineProperty(viewport.element, 'clientHeight', { value: 600, configurable: true })
    Object.defineProperty(viewport.element, 'clientWidth', {
      get: () => width,
      configurable: true,
    })
    Object.defineProperty(viewport.element, 'scrollHeight', { value: 40_000, configurable: true })
    const viewportObserver = observers.find((obs) => obs.targets.has(viewport.element))
    viewportObserver?.cb([], {} as ResizeObserver)
    await nextTick()

    // Scroll into history so items 0..45 remain unmeasured above the viewport.
    wrapper.vm.scrollToMessage('message-50')
    await nextTick()
    await viewport.trigger('scroll')
    expect(wrapper.find('[data-id="message-50"]').exists()).toBe(true)
    expect(wrapper.find('[data-id="message-0"]').exists()).toBe(false)

    const topPadBefore = Number.parseFloat(
      wrapper.get<HTMLElement>('.dou-virtual-list__pad').element.style.height,
    )
    const scrollTopBefore = viewport.element.scrollTop
    const centeredItem = wrapper.get<HTMLElement>('[data-index="50"]').element
    const aboveViewportItem = wrapper.get<HTMLElement>('[data-index="48"]').element
    const cachedEstimate760 = estimateConversationEntrySize(items[48]!, {
      viewportWidth: 760,
      todoCount: 0,
      markedIds: emptyLookup,
      changeMessageIds: emptyLookup,
      openCollapseIds: emptyLookup,
    })
    const expectedEstimate360 = estimateConversationEntrySize(items[0]!, {
      viewportWidth: 360,
      todoCount: 0,
      markedIds: emptyLookup,
      changeMessageIds: emptyLookup,
      openCollapseIds: emptyLookup,
    })
    expect(expectedEstimate360).toBeGreaterThan(cachedEstimate760 + 120)

    // Narrow the column and fire ResizeObserver on the centered visible item, forcing offsets
    // to recompute. Unmeasured items above the viewport must keep their cached 760px estimates.
    width = 360
    const itemObserver = observers.find((obs) => obs.targets.has(centeredItem))
    expect(itemObserver).toBeDefined()
    itemObserver!.cb(
      [
        {
          target: centeredItem,
          borderBoxSize: [{ blockSize: 420, inlineSize: 360 }],
        } as unknown as ResizeObserverEntry,
      ],
      {} as ResizeObserver,
    )
    await nextTick()

    const topPadAfter = Number.parseFloat(
      wrapper.get<HTMLElement>('.dou-virtual-list__pad').element.style.height,
    )
    expect(topPadAfter).toBe(topPadBefore)
    expect(viewport.element.scrollTop).toBe(scrollTopBefore)
    expect(wrapper.find('[data-id="message-50"]').exists()).toBe(true)

    // First-time measurement of an overscan item above scrollTop must subtract its cached 760px
    // estimate (consistent with offsets), not the new 360px estimate.
    itemObserver!.cb(
      [
        {
          target: aboveViewportItem,
          borderBoxSize: [{ blockSize: 450, inlineSize: 360 }],
        } as unknown as ResizeObserverEntry,
      ],
      {} as ResizeObserver,
    )
    await nextTick()
    expect(viewport.element.scrollTop - scrollTopBefore).toBe(450 - cachedEstimate760)
    expect(wrapper.find('[data-id="message-50"]').exists()).toBe(true)

    // Newly prepended history items estimate using the current 360px width.
    const beforePrepend = viewport.element.scrollTop
    await wrapper.setProps({
      items: [makeLongEntry('older-narrow'), ...items],
    })
    await nextTick()
    expect(viewport.element.scrollTop - beforePrepend).toBe(expectedEstimate360)
  } finally {
    wrapper.unmount()
  }
})
