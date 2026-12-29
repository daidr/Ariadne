// @vitest-environment happy-dom
import type {
  ConversationView,
  MessageView,
  NoticeView,
  ProjectView,
  ThreadView,
  UsageTotals,
} from '@ariadne/core'
import { DouChatMessage } from 'dou-ui'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { nextTick } from 'vue'
import { compileStyle } from 'vue/compiler-sfc'
import source from './ConversationPanel.vue?raw'
import { api } from '../api'
import { locale } from '../i18n'
import { synchronizeServerClock } from '../server-clock'
import { emptyConversation, loadEarlier, merge, state } from '../store'
import * as timelineModule from './conversation-timeline'
import ConversationLog from './ConversationLog.vue'
import ConversationPanel from './ConversationPanel.vue'
import * as todoModule from './todo'

function emptyUsage(): UsageTotals {
  return {
    input: 0,
    output: 0,
    cached: 0,
    cacheWrite: 0,
    reasoning: 0,
    cost: { USD: 0, CNY: 0 },
  }
}

function makeConversation(id: string, overrides: Partial<ConversationView> = {}): ConversationView {
  return {
    id,
    projectId: 'prj_1',
    role: 'thread',
    turn: null,
    pendingSeq: 0,
    lastOutcome: 'completed',
    lastError: null,
    wait: null,
    contextTokens: 0,
    compactions: 0,
    usage: emptyUsage(),
    ...overrides,
  } as unknown as ConversationView
}

function makeMessage(
  id: string,
  conversationId: string,
  content: string,
  createdAt: number,
  author: 'user' | 'thread' = 'thread',
): MessageView {
  return {
    id,
    conversationId,
    author,
    kind: 'chat',
    content,
    blocks: [],
    ask: null,
    attachments: [],
    mentions: [],
    comments: [],
    cites: [],
    relayedTo: [],
    replyTo: null,
    reactions: [],
    createdAt,
    editedAt: null,
    editReason: null,
    originalContent: null,
    editedSinceRead: false,
  } as unknown as MessageView
}

function makeThread(id: string): ThreadView {
  return {
    id,
    projectId: 'prj_1',
    title: `Thread ${id}`,
    stage: 'idle',
    createdAt: 1,
    updatedAt: 1,
    lastMessageAt: 1,
    archived: false,
    auto: false,
    reviewOf: null,
    review: null,
    workspace: null,
    pullRequest: null,
    merged: null,
    stopped: null,
    aside: null,
    doing: null,
    lastHeadline: null,
    model: null,
    effort: null,
    references: [],
    endedReferences: [],
    changes: null,
  } as unknown as ThreadView
}

function emptyTodo(conversationId: string) {
  return { conversationId, items: [], updatedAt: 0 }
}

function logItemsOf(wrapper: VueWrapper): unknown[] {
  const log = wrapper.findComponent(ConversationLog)
  return (log.props() as { items: unknown[] }).items
}

const wrappers: VueWrapper[] = []

function mountArtifactReplies() {
  const reply: NoticeView = {
    conversationId: 'thr_1',
    artifactId: 'art_1',
    title: '交互稿',
    by: 'thr_1',
    kind: 'artifact-comment',
    action: 'reply',
    id: 'r1',
    createdAt: 2,
    body: '第一条',
  }
  state.threads.thr_1 = {
    ...emptyConversation(),
    conversation: makeConversation('thr_1'),
    notices: [reply, { ...reply, id: 'r2', createdAt: 3, body: '第二条' }],
  }
  const wrapper = mount(ConversationPanel, {
    props: { threadId: 'thr_1' },
    attachTo: document.body,
  })
  wrappers.push(wrapper)
  return wrapper
}

describe('ConversationPanel streaming pipeline and idle clock', () => {
  beforeEach(() => {
    locale.value = 'zh-CN'
    state.currentId = 'prj_1'
    state.models = [{ id: 'model-1', label: 'Gemini 4' }]
    state.threadDefault = 'model-1'
    state.artifacts = []
    state.live = {}
    state.background = {}
    state.writing = {}
    state.pendingMessages = {}
    state.statusBar = {}
    state.detail = {
      project: {
        id: 'prj_1',
        name: 'Ariadne',
        coordinatorId: 'crd_1',
        source: null,
        fileSources: [],
        references: [],
        mcp: [],
      } as unknown as ProjectView,
      threads: [makeThread('thr_1'), makeThread('thr_2')],
      plan: null,
      needsMe: [],
      issues: [],
      issueTotal: 0,
      hasMoreIssues: false,
      issueError: null,
    } as unknown as typeof state.detail
    state.threads = {
      thr_1: emptyConversation(),
      thr_2: emptyConversation(),
    }
    vi.spyOn(api, 'getSkills').mockResolvedValue({ skills: [] })
    vi.spyOn(api, 'markRead').mockResolvedValue(undefined as never)
  })

  afterEach(() => {
    wrappers.splice(0).forEach((wrapper) => wrapper.unmount())
    document.body.innerHTML = ''
    state.writing = {}
    state.pendingMessages = {}
    state.coordinator = emptyConversation()
    state.threads = {}
    state.detail = null
    state.currentId = null
    vi.useRealTimers()
    vi.restoreAllMocks()
  })

  test('places delegations and ordinary todo in one timeline row, never in the composer', async () => {
    const id = 'crd_1'
    const todo = {
      conversationId: id,
      updatedAt: 0,
      position: { at: 1, afterMessageId: 'request' },
      delegations: [
        {
          type: 'steps' as const,
          id: 'att_1',
          title: '画板组件库',
          items: [{ title: '等待发布', status: 'waiting' as const, description: null }],
        },
      ],
      items: [],
    }
    state.coordinator = {
      ...emptyConversation(),
      conversation: makeConversation(id, { role: 'coordinator' }),
      todo,
    }
    const panel = mount(ConversationPanel, { attachTo: document.body })
    wrappers.push(panel)
    expect(panel.get('.conversation-list .delegation-todo').text()).toContain('等待发布')
    expect(panel.find('.conversation-footer .delegation-todo').exists()).toBe(false)

    const items = [{ label: '验证拖动', status: 'doing' as const }]
    state.coordinator.messages = [
      makeMessage('request', id, '委派', 1, 'user'),
      makeMessage('later', id, '新消息', 2, 'user'),
    ]
    state.coordinator.todo = { ...todo, items, updatedAt: 3 }
    await nextTick()
    const rows = () => logItemsOf(panel).map((item) => (item as { id: string }).id)
    const expected = ['request', `todo:${id}`, 'later', 'conversation-activity']
    expect(rows()).toEqual(expected)
    const plan = panel.get('.todo-plan .dou-chat-plan__list')
    expect(plan.element.children).toHaveLength(2)
    expect(plan.element.children[0]?.textContent).toContain('验证拖动')
    expect(plan.element.children[1]?.querySelector('.delegation-todo')).toBeTruthy()
    await panel.get('.delegation-todo button').trigger('click')
    expect(panel.get('.delegation-todo').text()).not.toContain('验证拖动')

    // A second delegation with the same title has its own disclosure, even as
    // the first one ends and the second changes index.
    const second = { ...todo.delegations[0]!, id: 'att_2' }
    state.coordinator.todo = { ...todo, items, delegations: [...todo.delegations, second] }
    await nextTick()
    const buttons = () => panel.findAll('.delegation-todo button')
    const expanded = () => buttons().map((button) => button.attributes('aria-expanded'))
    expect(expanded()).toEqual(['true', 'false'])
    await buttons()[1]!.trigger('click')
    expect(expanded()).toEqual(['true', 'true'])
    await buttons()[0]!.trigger('click')
    expect(expanded()).toEqual(['false', 'true'])
    state.coordinator.todo = { ...todo, items, delegations: [second] }
    await nextTick()
    expect(expanded()).toEqual(['true'])

    state.coordinator.todo = { ...todo, items, delegations: [] }
    await nextTick()
    expect(rows()).toEqual(expected)
    expect(panel.find('.delegation-todo').exists()).toBe(false)
    expect(panel.get('.conversation-list .dou-chat-plan').text()).toContain('验证拖动')
    state.coordinator.todo = emptyTodo(id)
    await nextTick()
    expect(panel.find('.todo-plan').exists()).toBe(false)
  })

  test('limits notices, todo and text cards without narrowing user bubbles or tables', () => {
    const conversationId = 'thr_1'
    const reply = makeMessage('reply', conversationId, '检查结果', 2)
    reply.blocks = [
      { type: 'thread', threadId: 'thr_2' },
      { type: 'table', title: '版本', columns: [], rows: [] },
    ]
    state.threads.thr_1 = {
      ...emptyConversation(),
      conversation: makeConversation(conversationId),
      messages: [makeMessage('user', conversationId, '发布', 1, 'user'), reply],
      notices: [
        { id: 'wake', conversationId, createdAt: 3, kind: 'woken', how: 'due', note: '检查发布' },
        {
          id: 'run',
          conversationId,
          createdAt: 4,
          kind: 'routine',
          routineId: 'r',
          dueAt: 4,
          prompt: '检查发布',
        },
      ],
      todo: { conversationId, updatedAt: 5, items: [{ label: '检查', status: 'done' }] },
    }
    const panel = mount(ConversationPanel, {
      props: { threadId: conversationId },
      attachTo: document.body,
    })
    wrappers.push(panel)
    // Vitest skips SFC styles. Check the compiled selectors against real virtual rows.
    const root = panel.element as HTMLElement
    const sheet = document.createElement('style')
    sheet.textContent = compileStyle({
      filename: 'ConversationPanel.vue',
      source: source.match(/<style scoped>([\s\S]*?)<\/style>/)![1]!,
      scoped: true,
      id: root.getAttributeNames().find((name) => name.startsWith('data-v-'))!,
    }).code
    root.style.setProperty('--dou-font-size-md', '14px')
    document.body.append(sheet)
    const style = (selector: string) => getComputedStyle(panel.get(selector).element)
    const width = (selector: string) => style(selector).getPropertyValue('max-inline-size')
    const column = width('.conversation-footer')
    expect(column).toContain('720px')
    expect(width('.dou-virtual-list__item')).toBe(column)
    for (const selector of ['.dou-virtual-list__item', '.conversation-footer']) {
      expect(style(selector).getPropertyValue('margin-inline')).toBe('auto')
    }
    const reading = width('.dou-markdown p')
    expect(reading).toBeTruthy()
    expect(reading).not.toBe(column)
    for (const selector of ['.dou-chat-plan', '.thread-card', '.notice', '.notice:has(.routine)']) {
      expect(width(selector)).toBe(reading)
    }
    for (const selector of ['[data-message-id="user"]', '.show-block', '.message-marker']) {
      expect(width(selector)).not.toBe(reading)
    }
  })

  test('keeps expanded artifact results in order across appends and earlier pages', async () => {
    const artifact = { conversationId: 'thr_1', artifactId: 'art_1', title: '交互稿' }
    const feedback: NoticeView = {
      ...artifact,
      id: 'first',
      createdAt: 20,
      kind: 'artifact-feedback',
      done: true,
      round: 1,
      items: [{ kind: 'board', changes: ['移动', '重命名'] }],
      summary: '修改了画板',
    }
    const reply: NoticeView = {
      ...artifact,
      id: 'reply',
      createdAt: 30,
      kind: 'artifact-comment',
      by: 'thr_1',
      action: 'reply',
      body: '回复全文。'.repeat(60),
    }
    const page = {
      conversation: makeConversation('thr_1'),
      messages: [makeMessage('msg_1', 'thr_1', '继续', 10, 'user')],
      notices: [feedback],
      more: true,
      lastSeq: 1,
      todo: emptyTodo('thr_1'),
      model: null,
    }
    state.threads.thr_1 = { ...emptyConversation(), ...page, from: 'msg_1' }
    const wrapper = mount(ConversationPanel, {
      props: { threadId: 'thr_1' },
      attachTo: document.body,
    })
    wrappers.push(wrapper)
    expect(wrapper.get('.notice').text()).toContain('交互稿里的 2 处改动已处理')
    expect(wrapper.find('.artifact-group').exists()).toBe(false)

    state.threads.thr_1.notices.push(reply)
    await nextTick()
    const header = wrapper.get('.artifact-group button[aria-expanded]')
    expect(header.attributes('aria-expanded')).toBe('false')
    expect(header.text()).toContain('已处理 2 处改动 · 已回复 1 条评论')
    expect(wrapper.text()).not.toContain(reply.body)
    await header.trigger('click')
    const list = wrapper.getComponent({ name: 'DouChatList' })
    expect(list.props('autoScroll')).toBe(false)
    await wrapper.get('.feedback-toggle').trigger('click')
    expect(wrapper.get('.feedback-items').text()).toBe('改了画板 ×2')

    state.threads.thr_1.notices.push({
      ...feedback,
      id: 'next',
      round: 2,
      createdAt: 40,
      summary: '第二轮',
    })
    await nextTick()
    expect(header.text()).toContain('已处理 4 处改动 · 已回复 1 条评论')
    const content = wrapper.get('.artifact-updates').text()
    expect(content).toContain(reply.body)
    expect(content.indexOf('修改了画板')).toBeLessThan(content.indexOf(reply.body))
    expect(content.indexOf(reply.body)).toBeLessThan(content.indexOf('第二轮'))
    expect(wrapper.findAll('.feedback-toggle')).toHaveLength(2)
    expect(wrapper.findAll('.feedback-items')).toHaveLength(1)

    vi.spyOn(api, 'getConversation').mockResolvedValueOnce({
      ...page,
      messages: [makeMessage('msg_0', 'thr_1', '之前的消息', 1)],
      more: false,
      notices: [{ ...reply, id: 'old', createdAt: 5, body: '之前的回复' }],
    })
    await loadEarlier('thr_1')
    await nextTick()
    expect(wrapper.get('.artifact-notice').text()).toContain('之前的回复')
    expect(wrapper.get('.artifact-group button[aria-expanded]').element).toBe(header.element)
    expect(header.attributes('aria-expanded')).toBe('true')
    await header.trigger('click')
    expect(header.attributes('aria-expanded')).toBe('false')
    list.vm.$emit('at-bottom-change', true)
    await nextTick()
    expect(list.props('autoScroll')).toBe(true)
    await wrapper.get('.artifact-group .dou-link').trigger('click')
    expect(state.full).toMatchObject({ view: { kind: 'artifact', id: 'art_1' }, threadId: 'thr_1' })
    state.full = null
  })

  test('keeps replies open when their earlier pending feedback finishes', async () => {
    const wrapper = mountArtifactReplies()
    const feedback: NoticeView = {
      conversationId: 'thr_1',
      artifactId: 'art_1',
      title: '交互稿',
      kind: 'artifact-feedback',
      id: 'f',
      createdAt: 1,
      done: false,
      round: 1,
      items: [{ kind: 'edit', diff: '' }],
      summary: null,
    }
    const notices = state.threads.thr_1!.notices
    notices.unshift(feedback)
    await nextTick()
    const header = () => wrapper.get('.artifact-group button[aria-expanded]')
    await header().trigger('click')
    expect(header().text()).toContain('已回复 2 条评论')
    notices[0] = { ...feedback, done: true, summary: '已更新' }
    await nextTick()
    expect(header().attributes('aria-expanded')).toBe('true')
    expect(header().text()).toContain('已处理 1 处改动 · 已回复 2 条评论')
    expect(wrapper.get('.artifact-updates').text()).toMatch(/已更新.*第一条.*第二条/)
    await header().trigger('click')
    expect(header().attributes('aria-expanded')).toBe('false')
  })

  test('resumes following the same streaming draft after toggling a group that fits', async () => {
    const draft = { messageId: 'msg_draft', text: '正在回复', startedAt: 4 }
    state.writing.thr_1 = draft
    const wrapper = mountArtifactReplies()
    const items = logItemsOf(wrapper)
    const list = wrapper.getComponent({ name: 'DouChatList' })
    const header = wrapper.get('.artifact-group button[aria-expanded]')
    await header.trigger('click')
    await header.trigger('click')
    // Everything still fits: no bottom-change event and no new list items.
    await vi.waitFor(() => expect(list.props('autoScroll')).toBe(true))
    for (let i = 1; i <= 3; i++) {
      state.writing.thr_1 = { ...draft, text: '继续输出'.repeat(100 * i) }
      await nextTick()
      expect(logItemsOf(wrapper)).toBe(items)
      expect(wrapper.getComponent(DouChatMessage).props('parts')).toContainEqual(
        expect.objectContaining({ type: 'text', text: state.writing.thr_1.text, streaming: true }),
      )
      expect(list.props('autoScroll')).toBe(true)
    }
  })

  test('streams draft text and blocks without rebuilding or sorting the timeline', async () => {
    const baseAt = 1_800_000_000_000
    const history: MessageView[] = []
    for (let i = 0; i < 3; i++) {
      history.push(
        makeMessage(
          `msg_hist_${i}`,
          'thr_1',
          `历史消息 ${i}`,
          baseAt + i * 1_000,
          i % 2 === 0 ? 'user' : 'thread',
        ),
      )
    }

    state.threads.thr_1 = merge(state.threads.thr_1!, {
      conversation: makeConversation('thr_1', {
        turn: {
          id: 'trn_1',
          model: 'model-1',
          startedAt: baseAt + 200_000,
          activity: '思考中',
        },
      }),
      messages: history,
      notices: [],
      todo: emptyTodo('thr_1'),
      model: { id: 'model-1', contextTokens: 0, compactAt: 200_000, effort: null },
      more: false,
      lastSeq: 3,
    })

    const wrapper = mount(ConversationPanel, {
      props: { threadId: 'thr_1', active: true },
      attachTo: document.body,
    })
    wrappers.push(wrapper)
    await flushPromises()
    await nextTick()

    // Start streaming a new reply.
    const draftStartedAt = baseAt + 201_000
    state.writing['thr_1'] = {
      messageId: 'msg_live_1',
      text: '初始草稿',
      startedAt: draftStartedAt,
    }
    await nextTick()

    const entriesAfterStart = logItemsOf(wrapper)
    expect(wrapper.get('[data-message-id="msg_live_1"]').text()).toContain('初始草稿')

    // Subsequent streaming chunks must NOT sort timeline entries, recompute time marks,
    // re-place todo items, or allocate a new entries array for ConversationLog.
    let timelineSortCount = 0
    const origSort = Array.prototype.sort
    vi.spyOn(Array.prototype, 'sort').mockImplementation(function (
      this: unknown[],
      compareFn?: (a: unknown, b: unknown) => number,
    ) {
      if (this.length > 0 && typeof this[0] === 'object' && this[0] !== null && 'at' in this[0]) {
        timelineSortCount++
      }
      return origSort.call(this, compareFn)
    })
    const timeMarksSpy = vi.spyOn(timelineModule, 'stableMessageTimes')
    const placeTodoSpy = vi.spyOn(todoModule, 'placeTodo')

    for (let step = 1; step <= 30; step++) {
      state.writing['thr_1'] = {
        messageId: 'msg_live_1',
        text: `初始草稿 增量片段 ${step}`,
        blocks:
          step >= 20
            ? [{ type: 'preview', title: `预览卡片 ${step}`, description: '', labels: ['A'] }]
            : undefined,
        startedAt: draftStartedAt,
      }
      await nextTick()
      expect(logItemsOf(wrapper)).toBe(entriesAfterStart)
    }

    expect(timelineSortCount).toBe(0)
    expect(timeMarksSpy).not.toHaveBeenCalled()
    expect(placeTodoSpy).not.toHaveBeenCalled()
    const draftMessage = wrapper
      .findAllComponents(DouChatMessage)
      .find((component) => component.attributes('data-message-id') === 'msg_live_1')
    expect(draftMessage).toBeDefined()
    expect(draftMessage!.props('parts')).toEqual(
      expect.arrayContaining([
        expect.objectContaining({ type: 'text', text: '初始草稿 增量片段 30', streaming: true }),
      ]),
    )
    expect(wrapper.get('[data-message-id="msg_live_1"]').text()).toContain('预览卡片 30')

    // Posting flag flips streaming off without rebuilding entries either.
    state.writing['thr_1'] = {
      messageId: 'msg_live_1',
      text: '最终回复内容',
      startedAt: draftStartedAt,
      posted: true,
    }
    await nextTick()
    expect(logItemsOf(wrapper)).toBe(entriesAfterStart)
    expect(timelineSortCount).toBe(0)
    expect(timeMarksSpy).not.toHaveBeenCalled()
    expect(placeTodoSpy).not.toHaveBeenCalled()
    expect(draftMessage!.props('parts')).toEqual(
      expect.arrayContaining([
        expect.objectContaining({ type: 'text', text: '最终回复内容', streaming: false }),
      ]),
    )

    // When the committed message arrives with the same ID, it replaces the draft with no duplicate.
    state.threads.thr_1 = merge(state.threads.thr_1!, {
      conversation: makeConversation('thr_1'),
      messages: [
        ...history,
        makeMessage('msg_live_1', 'thr_1', '最终回复内容', draftStartedAt, 'thread'),
      ],
      notices: [],
      todo: emptyTodo('thr_1'),
      model: { id: 'model-1', contextTokens: 0, compactAt: 200_000, effort: null },
      more: false,
      lastSeq: 4,
    })
    await nextTick()

    expect(wrapper.findAll('[data-message-id="msg_live_1"]')).toHaveLength(1)
    const committedMessage = wrapper
      .findAllComponents(DouChatMessage)
      .find((component) => component.attributes('data-message-id') === 'msg_live_1')
    expect(committedMessage).toBeDefined()
    expect(committedMessage!.props('parts')).toEqual(
      expect.arrayContaining([
        expect.objectContaining({ type: 'text', text: '最终回复内容', streaming: false }),
      ]),
    )
    expect(committedMessage!.props('reactable')).toBe(true)
  })

  test('keeps a 120-message timeline reference stable across streaming chunks', async () => {
    const baseAt = 1_800_000_000_000
    const history: MessageView[] = []
    for (let i = 0; i < 120; i++) {
      history.push(
        makeMessage(
          `msg_hist_${i}`,
          'thr_1',
          `历史消息 ${i}`,
          baseAt + i * 1_000,
          i % 2 === 0 ? 'user' : 'thread',
        ),
      )
    }

    state.threads.thr_1 = merge(state.threads.thr_1!, {
      conversation: makeConversation('thr_1', {
        turn: {
          id: 'trn_1',
          model: 'model-1',
          startedAt: baseAt + 200_000,
          activity: '思考中',
        },
      }),
      messages: history,
      notices: [],
      todo: emptyTodo('thr_1'),
      model: { id: 'model-1', contextTokens: 0, compactAt: 200_000, effort: null },
      more: false,
      lastSeq: 120,
    })

    const wrapper = mount(ConversationPanel, {
      props: { threadId: 'thr_1', active: true },
      attachTo: document.body,
    })
    wrappers.push(wrapper)
    await flushPromises()
    await nextTick()

    const draftStartedAt = baseAt + 201_000
    state.writing['thr_1'] = {
      messageId: 'msg_live_120',
      text: '第 1 段',
      startedAt: draftStartedAt,
    }
    await nextTick()

    const entriesAfterStart = logItemsOf(wrapper)
    expect(entriesAfterStart).toHaveLength(122)

    let timelineSortCount = 0
    const origSort = Array.prototype.sort
    vi.spyOn(Array.prototype, 'sort').mockImplementation(function (
      this: unknown[],
      compareFn?: (a: unknown, b: unknown) => number,
    ) {
      if (this.length > 0 && typeof this[0] === 'object' && this[0] !== null && 'at' in this[0]) {
        timelineSortCount++
      }
      return origSort.call(this, compareFn)
    })
    const timeMarksSpy = vi.spyOn(timelineModule, 'stableMessageTimes')
    const placeTodoSpy = vi.spyOn(todoModule, 'placeTodo')

    for (let step = 1; step <= 40; step++) {
      state.writing['thr_1'] = {
        messageId: 'msg_live_120',
        text: `第 ${step} 段流式内容`,
        startedAt: draftStartedAt,
      }
      await nextTick()
      expect(logItemsOf(wrapper)).toBe(entriesAfterStart)
    }

    expect(timelineSortCount).toBe(0)
    expect(timeMarksSpy).not.toHaveBeenCalled()
    expect(placeTodoSpy).not.toHaveBeenCalled()
  })

  test('keeps zero 1-second timers while idle and shares one active clock across working panels', async () => {
    vi.useFakeTimers({ toFake: ['Date', 'performance', 'setInterval', 'clearInterval'] })
    const now = 1_800_000_000_000
    vi.setSystemTime(now)
    synchronizeServerClock(String(now))

    state.threads.thr_1 = merge(state.threads.thr_1!, {
      conversation: makeConversation('thr_1'),
      messages: [],
      notices: [],
      todo: emptyTodo('thr_1'),
      model: null,
      more: false,
      lastSeq: 0,
    })
    state.threads.thr_2 = merge(state.threads.thr_2!, {
      conversation: makeConversation('thr_2'),
      messages: [],
      notices: [],
      todo: emptyTodo('thr_1'),
      model: null,
      more: false,
      lastSeq: 0,
    })

    const panel1 = mount(ConversationPanel, {
      props: { threadId: 'thr_1', active: true },
      attachTo: document.body,
    })
    const panel2 = mount(ConversationPanel, {
      props: { threadId: 'thr_2', active: true },
      attachTo: document.body,
    })
    wrappers.push(panel1, panel2)
    await nextTick()

    // Both panels are idle -> zero interval timers.
    expect(vi.getTimerCount()).toBe(0)

    // Turn starts on panel 1 -> one shared 1-second timer starts.
    state.threads.thr_1 = merge(state.threads.thr_1!, {
      conversation: makeConversation('thr_1', {
        turn: { id: 'trn_1', model: 'model-1', startedAt: now, activity: '运行中' },
      }),
      messages: [],
      notices: [],
      todo: emptyTodo('thr_1'),
      model: null,
      more: false,
      lastSeq: 1,
    })
    await nextTick()
    expect(vi.getTimerCount()).toBe(1)
    expect(panel1.get('[data-conversation-activity]').text()).toContain('0:00')

    vi.advanceTimersByTime(5_000)
    await nextTick()
    expect(panel1.get('[data-conversation-activity]').text()).toContain('0:05')

    // Second panel also starts a turn -> still only one shared 1-second timer.
    state.threads.thr_2 = merge(state.threads.thr_2!, {
      conversation: makeConversation('thr_2', {
        turn: { id: 'trn_2', model: 'model-1', startedAt: now + 5_000, activity: '分析中' },
      }),
      messages: [],
      notices: [],
      todo: emptyTodo('thr_1'),
      model: null,
      more: false,
      lastSeq: 1,
    })
    await nextTick()
    expect(vi.getTimerCount()).toBe(1)

    vi.advanceTimersByTime(2_000)
    await nextTick()
    expect(panel1.get('[data-conversation-activity]').text()).toContain('0:07')
    expect(panel2.get('[data-conversation-activity]').text()).toContain('0:02')

    // Both turns complete -> timer stops completely.
    state.threads.thr_1 = merge(state.threads.thr_1!, {
      conversation: makeConversation('thr_1'),
      messages: [],
      notices: [],
      todo: emptyTodo('thr_1'),
      model: null,
      more: false,
      lastSeq: 2,
    })
    state.threads.thr_2 = merge(state.threads.thr_2!, {
      conversation: makeConversation('thr_2'),
      messages: [],
      notices: [],
      todo: emptyTodo('thr_1'),
      model: null,
      more: false,
      lastSeq: 2,
    })
    await nextTick()
    expect(vi.getTimerCount()).toBe(0)
  })
})
