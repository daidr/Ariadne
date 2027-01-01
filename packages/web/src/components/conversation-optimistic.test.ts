// @vitest-environment happy-dom
import type { ConversationView, MessageView, ProjectView } from '@ariadne/core'
import { flushPromises, mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { api } from '../api'
import { coordinatorComposerFor, emptyConversation, merge, state } from '../store'
import ImageLightbox from './ImageLightbox.vue'
import ConversationPanel from './ConversationPanel.vue'

function makeMessage(
  id: string,
  content: string,
  overrides: Partial<MessageView> = {},
): MessageView {
  return {
    id,
    conversationId: 'crd_1',
    author: 'user',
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
    createdAt: 1000,
    editedAt: null,
    editReason: null,
    originalContent: null,
    editedSinceRead: false,
    ...overrides,
  }
}

const project = {
  id: 'prj_1',
  name: 'Project 1',
  coordinatorId: 'crd_1',
  source: null,
} as unknown as ProjectView

const conversation = {
  id: 'crd_1',
  projectId: 'prj_1',
  turn: null,
  pendingSeq: 0,
  lastOutcome: 'completed',
  lastError: null,
  wait: null,
  contextTokens: 0,
  compactions: 0,
  usage: { input: 0, output: 0, cached: 0, cacheWrite: 0, reasoning: 0, costUsd: 0, costCny: 0 },
} as unknown as ConversationView

describe('ConversationPanel optimistic user messages', () => {
  beforeEach(() => {
    vi.stubGlobal(
      'ResizeObserver',
      class {
        observe() {}
        unobserve() {}
        disconnect() {}
      },
    )
    vi.spyOn(api, 'getSkills').mockResolvedValue({ skills: [] })
    vi.spyOn(api, 'markRead').mockResolvedValue(undefined)
    state.currentId = 'prj_1'
    state.detail = { project, threads: [], needsMe: [], hasTracker: false }
    state.coordinator = { ...emptyConversation(), conversation, seq: 1 }
    state.threads = {}
    state.artifacts = []
    state.writing = {}
    state.live = {}
    state.background = {}
    state.pendingMessages = {}
    state.modelReady = true
    coordinatorComposerFor('prj_1').draft.value = ''
    coordinatorComposerFor('prj_1').files.value = []
    coordinatorComposerFor('prj_1').excerpts.value = []
  })

  afterEach(() => {
    coordinatorComposerFor('prj_1').mentions.clear()
    coordinatorComposerFor('prj_1').skills.clear()
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
    state.pendingMessages = {}
  })

  test('confirming the previous send preserves the next draft’s references', async () => {
    const ack = Promise.withResolvers<{ message: MessageView }>()
    const post = vi
      .spyOn(api, 'postMessage')
      .mockReturnValueOnce(ack.promise)
      .mockResolvedValue({ message: makeMessage('two', '@doc /review') })
    const wrapper = mount(ConversationPanel, { attachTo: document.body })
    try {
      const textarea = wrapper.get('textarea')
      await textarea.setValue('first')
      await textarea.trigger('keydown', { key: 'Enter' })
      const composer = coordinatorComposerFor('prj_1')
      composer.mentions.set('doc', { kind: 'file', path: 'doc' })
      composer.skills.add('review')
      await textarea.setValue('@doc /review')
      ack.resolve({ message: makeMessage('one', 'first') })
      await flushPromises()
      await textarea.trigger('keydown', { key: 'Enter' })
      await flushPromises()
      expect(post.mock.calls[1]?.[3]?.mentions).toEqual([
        { kind: 'file', path: 'doc' },
        { kind: 'skill', name: 'review' },
      ])
    } finally {
      wrapper.unmount()
    }
  })

  test('renders immediately while sending and reuses the same DOM node on confirmation', async () => {
    let resolvePost!: (value: { message: MessageView }) => void
    vi.spyOn(api, 'postMessage').mockImplementation(
      () =>
        new Promise((resolve) => {
          resolvePost = resolve
        }),
    )

    const wrapper = mount(ConversationPanel, { attachTo: document.body })
    const textarea = wrapper.get('textarea')
    await textarea.setValue('马上上屏的消息')
    await textarea.trigger('keydown', { key: 'Enter' })
    await nextTick()

    // Draft cleared and optimistic message rendered immediately.
    expect((textarea.element as HTMLTextAreaElement).value).toBe('')
    const pendingNodes = wrapper.findAll('[data-message-id]')
    expect(pendingNodes).toHaveLength(1)
    const bubbleEl = pendingNodes[0]!.element
    expect(pendingNodes[0]!.attributes('data-message-id')).toMatch(/^pending:/)
    expect(pendingNodes[0]!.attributes('data-pending')).toBe('')
    expect(pendingNodes[0]!.classes()).toContain('is-sending')
    expect(pendingNodes[0]!.attributes('aria-busy')).toBe('true')
    expect(pendingNodes[0]!.find('.dou-chat-message__status .dou-spinner').exists()).toBe(true)
    expect(pendingNodes[0]!.find('.dou-chat-message__actions').exists()).toBe(false)
    expect(pendingNodes[0]!.text()).toContain('马上上屏的消息')

    // Confirm from server: same DOM element stays mounted without flicker or duplication.
    resolvePost({ message: makeMessage('msg_server_1', '马上上屏的消息', { createdAt: 2000 }) })
    await flushPromises()
    await nextTick()

    const confirmedNodes = wrapper.findAll('[data-message-id]')
    expect(confirmedNodes).toHaveLength(1)
    expect(confirmedNodes[0]!.element).toBe(bubbleEl)
    expect(confirmedNodes[0]!.attributes('data-message-id')).toBe('msg_server_1')
    expect(confirmedNodes[0]!.attributes('data-pending')).toBeUndefined()
    expect(confirmedNodes[0]!.classes()).not.toContain('is-sending')
    expect(confirmedNodes[0]!.attributes('aria-busy')).toBeUndefined()
    expect(confirmedNodes[0]!.find('.dou-chat-message__status .dou-spinner').exists()).toBe(false)
    expect(confirmedNodes[0]!.find('.dou-chat-message__actions').exists()).toBe(true)

    wrapper.unmount()
  })

  test('deduplicates smoothly when a conversation refresh arrives before postMessage resolves', async () => {
    let resolvePost!: (value: { message: MessageView }) => void
    vi.spyOn(api, 'postMessage').mockImplementation(
      () =>
        new Promise((resolve) => {
          resolvePost = resolve
        }),
    )

    const wrapper = mount(ConversationPanel, { attachTo: document.body })
    const textarea = wrapper.get('textarea')
    await textarea.setValue('事件先到达的消息')
    await textarea.trigger('keydown', { key: 'Enter' })
    await nextTick()

    const bubbleEl = wrapper.get('[data-message-id]').element
    const confirmed = makeMessage('msg_sse_first', '事件先到达的消息', { createdAt: 2000 })

    // Simulate an event-driven conversation refresh arriving before HTTP response returns.
    state.coordinator = merge(state.coordinator, {
      conversation,
      messages: [confirmed],
      notices: [],
      todo: { conversationId: 'crd_1', items: [], updatedAt: 1 },
      model: null,
      more: false,
      lastSeq: 2,
    })
    await nextTick()

    const nodesDuringRace = wrapper.findAll('[data-message-id]')
    expect(nodesDuringRace).toHaveLength(1)
    expect(nodesDuringRace[0]!.element).toBe(bubbleEl)
    expect(nodesDuringRace[0]!.attributes('data-message-id')).toBe('msg_sse_first')
    expect(nodesDuringRace[0]!.attributes('data-pending')).toBeUndefined()
    expect(nodesDuringRace[0]!.classes()).not.toContain('is-sending')
    expect(nodesDuringRace[0]!.find('.dou-chat-message__status .dou-spinner').exists()).toBe(false)

    // Now the HTTP response resolves: still 1 bubble, same DOM node.
    resolvePost({ message: confirmed })
    await flushPromises()
    await nextTick()

    const nodesAfter = wrapper.findAll('[data-message-id]')
    expect(nodesAfter).toHaveLength(1)
    expect(nodesAfter[0]!.element).toBe(bubbleEl)
    expect(nodesAfter[0]!.attributes('data-message-id')).toBe('msg_sse_first')

    wrapper.unmount()
  })

  test('selecting, attaching without a note and editing keep the draft and file without sending', async () => {
    const composer = coordinatorComposerFor('prj_1')
    composer.draft.value = '还没写完'
    composer.files.value = [{ uid: 'a', name: 'doc.txt', fileId: 'file_1' }]
    state.coordinator.messages = [makeMessage('msg_a', '活动时间待定', { author: 'coordinator' })]
    const post = vi.spyOn(api, 'postMessage')
    const dialog = document.createElement('div')
    dialog.setAttribute('role', 'dialog')
    document.body.append(dialog)
    const wrapper = mount(ConversationPanel, { attachTo: dialog })
    try {
      await nextTick()
      const viewport = wrapper.get('[role="log"]').element
      vi.spyOn(viewport, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 0, 540, 800))
      vi.spyOn(Range.prototype, 'getClientRects').mockReturnValue([
        new DOMRect(32, 90, 60, 16),
      ] as unknown as DOMRectList)
      const text = wrapper.get('.dou-chat-message__text p').element.firstChild!
      const selection = window.getSelection()!
      const range = document.createRange()
      range.setStart(text, 0)
      range.setEnd(text, 4)
      selection.addRange(range)
      document.dispatchEvent(new Event('selectionchange'))
      await vi.waitFor(() => expect(dialog.querySelector('.excerpt-marker')).not.toBeNull())
      dialog.querySelector<HTMLElement>('.excerpt-marker')!.click()
      await flushPromises()
      const saveButton = '.excerpt-form .actions button:last-child'
      document.querySelector<HTMLElement>(saveButton)!.click()
      await flushPromises()
      expect(composer.excerpts.value).toMatchObject([
        { messageId: 'msg_a', text: '活动时间', note: '' },
      ])
      await wrapper.get('.excerpt-card').trigger('click')
      await flushPromises()
      const note = document.querySelector<HTMLTextAreaElement>('.excerpt-form textarea')!
      note.value = '周六'
      note.dispatchEvent(new Event('input'))
      await nextTick()
      document.querySelector<HTMLElement>(saveButton)!.click()
      await flushPromises()
      expect(composer.excerpts.value).toMatchObject([{ text: '活动时间', note: '周六' }])
      expect(composer.draft.value).toBe('还没写完')
      expect(composer.files.value[0]?.fileId).toBe('file_1')
      expect(post).not.toHaveBeenCalled()
    } finally {
      window.getSelection()?.removeAllRanges()
      wrapper.unmount()
      dialog.remove()
    }
  })

  test('shares an unconfirmed annotation across the popover and drawer, and cancels without mutating its attachment', async () => {
    const media = window.matchMedia('(max-width: 759px)')
    const match = window.matchMedia.bind(window)
    vi.spyOn(window, 'matchMedia').mockImplementation((query) =>
      query.includes('759px') ? media : match(query),
    )
    const size = vi.spyOn(media, 'matches', 'get').mockReturnValue(false)
    const composer = coordinatorComposerFor('prj_1')
    composer.excerpts.value = [
      {
        conversationId: 'crd_1',
        messageId: 'msg_1',
        author: 'coordinator',
        text: '第一步',
        note: '原批注',
        offset: 0,
        editedAt: 0,
        citeId: '',
      },
    ]
    state.workspaceLevel = 'projects'
    state.coordinator.messages = [makeMessage('msg_1', '第一步', { author: 'coordinator' })]
    const wrapper = mount(ConversationPanel, { attachTo: document.body })
    try {
      await wrapper.get('.excerpt-card').trigger('click')
      await flushPromises()
      expect(state.workspaceLevel).toBe('coordinator')
      const field = '.excerpt-form textarea'
      const desktop = document.querySelector<HTMLTextAreaElement>(field)!
      desktop.value = '暂未保存'
      desktop.dispatchEvent(new Event('input'))
      size.mockReturnValue(true)
      media.dispatchEvent(new Event('change'))
      await flushPromises()
      const drawer = document.querySelector<HTMLTextAreaElement>(field)!
      expect(drawer).not.toBe(desktop)
      expect(drawer.value).toBe('暂未保存')
      drawer.value = '又改了'
      drawer.dispatchEvent(new Event('input'))
      size.mockReturnValue(false)
      media.dispatchEvent(new Event('change'))
      await flushPromises()
      expect(document.querySelector<HTMLTextAreaElement>(field)!.value).toBe('又改了')
      expect(composer.excerpts.value[0]?.note).toBe('原批注')
      document.querySelector<HTMLElement>('.excerpt-form .actions button:first-child')!.click()
      await flushPromises()
      expect(composer.excerpts.value[0]?.note).toBe('原批注')
    } finally {
      wrapper.unmount()
    }
  })

  test('sends an excerpt alone and restores it before newly attached excerpts on failure', async () => {
    const composer = coordinatorComposerFor('prj_1')
    const first = {
      conversationId: 'crd_1',
      messageId: 'msg_a',
      author: 'coordinator' as const,
      citeId: '',
      text: '原文片段',
      note: '',
      offset: 0,
      editedAt: 0,
    }
    const second = { ...first, text: '另一处', note: '改一下' }
    const request = Promise.withResolvers<{ message: MessageView }>()
    const post = vi.spyOn(api, 'postMessage').mockReturnValue(request.promise)
    composer.excerpts.value = [first]
    const wrapper = mount(ConversationPanel, { attachTo: document.body })
    await wrapper.get('.dou-chat-input__submit').trigger('click')
    expect(post).toHaveBeenCalledWith(
      'prj_1',
      'crd_1',
      '',
      expect.objectContaining({ excerpts: [first] }),
    )
    expect(wrapper.get('[data-pending] .sent-excerpts').text()).toContain(first.text)
    expect(composer.excerpts.value).toEqual([])
    composer.excerpts.value = [second]
    request.reject(new Error('network down'))
    await flushPromises()
    expect(wrapper.find('[data-pending]').exists()).toBe(false)
    expect(composer.excerpts.value).toEqual([first, second])
    expect(wrapper.findAll('.excerpt-card')).toHaveLength(2)
    await wrapper.get('.excerpt-attachments .remove').trigger('click')
    expect(composer.excerpts.value).toEqual([second])
    wrapper.unmount()
  })

  test('rolls back the optimistic bubble and restores draft on send failure', async () => {
    let rejectPost!: (error: Error) => void
    vi.spyOn(api, 'postMessage').mockImplementation(
      () =>
        new Promise((_, reject) => {
          rejectPost = reject
        }),
    )

    const wrapper = mount(ConversationPanel, { attachTo: document.body })
    const textarea = wrapper.get('textarea')
    const composer = coordinatorComposerFor('prj_1')
    composer.mentions.set('doc', { kind: 'file', path: 'doc' })
    composer.skills.add('review')
    await textarea.setValue('@doc /review')
    await textarea.trigger('keydown', { key: 'Enter' })
    await nextTick()

    expect(wrapper.findAll('[data-message-id]')).toHaveLength(1)
    expect((textarea.element as HTMLTextAreaElement).value).toBe('')

    rejectPost(new Error('network down'))
    await flushPromises()
    await nextTick()

    expect(wrapper.findAll('[data-message-id]')).toHaveLength(0)
    expect((textarea.element as HTMLTextAreaElement).value).toBe('@doc /review')
    expect(composer.mentions.get('doc')).toEqual({ kind: 'file', path: 'doc' })
    expect(composer.skills.has('review')).toBe(true)

    wrapper.unmount()
  })

  test('merges notes on the same historical file after a failed send, including an open edit', async () => {
    const request = Promise.withResolvers<{ message: MessageView }>()
    const post = vi
      .spyOn(api, 'postMessage')
      .mockReturnValueOnce(request.promise)
      .mockResolvedValueOnce({ message: makeMessage('retry', '') })
    const composer = coordinatorComposerFor('prj_1')
    const input = { fileId: 'image', name: 'a.png' }
    const a = { x: 0, y: 0.1, w: 0, h: 0, note: 'A' },
      b = { ...a, x: 0.3, note: 'B' }
    state.coordinator.messages = [
      makeMessage('history', '', {
        attachments: [{ ...input, size: 100, mime: 'image/png', imageNotes: [a] }],
      }),
    ]
    const wrapper = mount(ConversationPanel, { attachTo: document.body })
    const add = async (note: typeof a, count: number) => {
      await wrapper.get('[data-message-id="history"] .attachment-bar img').trigger('click')
      const box = wrapper.getComponent(ImageLightbox)
      expect(box.props('noteCount')).toBe(count)
      box.vm.$emit('add', note, false)
      box.vm.$emit('closed')
      await nextTick()
    }
    try {
      await add(a, 0)
      const uid = composer.files.value[0]!.uid
      expect(uid).not.toBe('image')
      await wrapper.get('textarea').trigger('keydown', { key: 'Enter' })
      await nextTick()
      await add(b, 1)
      expect(composer.files.value[0]!.uid).not.toBe(uid)
      await wrapper.get('.dou-chat-input .web-pick button').trigger('click')
      const box = wrapper.getComponent(ImageLightbox)
      expect(box.props('noteIndex')).toBe(0)
      request.reject(new Error('offline'))
      await flushPromises()
      expect(composer.files.value).toHaveLength(1)
      expect(composer.files.value[0]?.imageNotes).toEqual([a, b])
      expect(box.props('noteIndex')).toBe(1)
      const edited = { ...b, note: 'edited B' }
      box.vm.$emit('add', edited, true)
      box.vm.$emit('closed')
      await nextTick()
      await wrapper.get('textarea').trigger('keydown', { key: 'Enter' })
      await flushPromises()
      expect(post).toHaveBeenLastCalledWith(
        'prj_1',
        'crd_1',
        '',
        expect.objectContaining({ attachments: [{ ...input, imageNotes: [a, edited] }] }),
      )
    } finally {
      wrapper.unmount()
    }
  })

  test('keeps image notes attached to the original across removal, send and retry', async () => {
    const request = Promise.withResolvers<{ message: MessageView }>()
    const post = vi.spyOn(api, 'postMessage').mockReturnValueOnce(request.promise)
    const composer = coordinatorComposerFor('prj_1')
    const point = { x: 0.3, y: 0.6, w: 0, h: 0, note: '' }
    const rect = { x: 0.1, y: 0.2, w: 0.25, h: 0.5, note: 'align' }
    const input = { fileId: 'image', name: 'panel.png' }
    composer.files.value = [
      {
        ...input,
        uid: 'draft',
        type: 'image/png',
        size: 100,
        url: 'blob:local',
        imageNotes: [point, rect],
      },
    ]
    const wrapper = mount(ConversationPanel, { attachTo: document.body })
    try {
      expect(wrapper.findAll('.web-pick')).toHaveLength(2)
      await wrapper.get('.web-pick button + button').trigger('click')
      expect(composer.files.value[0]?.imageNotes).toEqual([rect])
      await wrapper.get('textarea').trigger('keydown', { key: 'Enter' })
      await nextTick()
      expect(post).toHaveBeenCalledWith(
        'prj_1',
        'crd_1',
        '',
        expect.objectContaining({ attachments: [{ ...input, imageNotes: [rect] }] }),
      )
      expect(wrapper.get('[data-pending] .web-pick strong').text()).toBe('align')
      expect(wrapper.findAll('[data-pending] .web-pick button')).toHaveLength(1)
      request.reject(new Error('offline'))
      await flushPromises()
      expect(composer.files.value[0]?.imageNotes).toEqual([rect])
      expect(wrapper.get('.web-pick small').text()).toBe('panel.png')
    } finally {
      wrapper.unmount()
    }
  })

  test.each(['', '这里需要调整'])(
    'keeps browser notes as cards when sending %j',
    async (content) => {
      const request = Promise.withResolvers<{ message: MessageView }>()
      const post = vi.spyOn(api, 'postMessage').mockReturnValueOnce(request.promise)
      const browserNote = {
        url: 'https://local.test/orders',
        width: 1280,
        height: 800,
        rect: { x: 419, y: 212, w: 451, h: 373 },
        note: '检查下拉框\n第二行',
      }
      const input = { fileId: 'file_capture', name: '网页批注 1.jpg', browserNote }
      coordinatorComposerFor('prj_1').files.value = [
        {
          ...input,
          uid: 'draft',
          size: 1024,
          type: 'image/jpeg',
          url: 'blob:capture',
          status: 'done',
        },
      ]
      const wrapper = mount(ConversationPanel, { attachTo: document.body })
      try {
        const draft = wrapper.get('.web-pick .lines').text()
        expect(draft).toContain(browserNote.note)
        expect(wrapper.findAll('.web-pick button')).toHaveLength(2)
        const textarea = wrapper.get('textarea')
        await textarea.setValue(content)
        await textarea.trigger('keydown', { key: 'Enter' })
        await nextTick()
        expect(post).toHaveBeenCalledWith(
          'prj_1',
          'crd_1',
          content,
          expect.objectContaining({ attachments: [input] }),
        )
        const checkCard = () => {
          const bubble = wrapper.get('[data-message-id]')
          expect(bubble.get('.web-pick .lines').text()).toBe(draft)
          expect(bubble.findAll('.web-pick button')).toHaveLength(1)
          expect(bubble.get('.web-pick img').attributes('src')).toBe('/api/files/file_capture')
          expect(bubble.text()).not.toContain(input.name)
          expect(bubble.text()).not.toContain('x=419')
          if (content) expect(bubble.text()).toContain(content)
        }
        checkCard()
        request.resolve({
          message: makeMessage('msg_capture', content, {
            attachments: [{ ...input, mime: 'image/jpeg', size: 1024 }],
          }),
        })
        await flushPromises()
        expect(wrapper.get('[data-message-id]').attributes('data-message-id')).toBe('msg_capture')
        checkCard()
        await wrapper.get('.web-pick button').trigger('click')
        await flushPromises()
        expect(document.querySelector('.zoom img')?.getAttribute('src')).toBe(
          '/api/files/file_capture',
        )
        expect(document.querySelector('p.note')?.textContent).toBe(browserNote.note)
      } finally {
        wrapper.unmount()
      }
    },
  )

  test('shows uploaded attachment previews immediately on an optimistic message and restores them on failure', async () => {
    let rejectPost!: (error: Error) => void
    vi.spyOn(api, 'postMessage').mockImplementation(
      () =>
        new Promise((_, reject) => {
          rejectPost = reject
        }),
    )
    coordinatorComposerFor('prj_1').files.value = [
      {
        uid: 'att_1',
        name: 'design.png',
        size: 1024,
        type: 'image/png',
        url: 'blob:design',
        fileId: 'file_design',
        status: 'done',
      },
    ]

    const wrapper = mount(ConversationPanel, { attachTo: document.body })
    const textarea = wrapper.get('textarea')
    await textarea.setValue('看看这张图')
    await textarea.trigger('keydown', { key: 'Enter' })
    await nextTick()

    expect(coordinatorComposerFor('prj_1').files.value).toHaveLength(0)
    const node = wrapper.get('[data-message-id]')
    expect(node.attributes('data-pending')).toBe('')
    expect(node.text()).toContain('看看这张图')
    expect(node.html()).toContain('/api/files/file_design')

    rejectPost(new Error('upload confirm failed'))
    await flushPromises()
    await nextTick()

    expect(wrapper.findAll('[data-message-id]')).toHaveLength(0)
    expect(coordinatorComposerFor('prj_1').files.value).toHaveLength(1)
    expect(coordinatorComposerFor('prj_1').files.value[0]?.fileId).toBe('file_design')

    wrapper.unmount()
  })

  test('keeps the second identical pending bubble visible and preserves both DOM nodes across confirmation', async () => {
    const resolvers: Array<(value: { message: MessageView }) => void> = []
    vi.spyOn(api, 'postMessage').mockImplementation(
      () =>
        new Promise((resolve) => {
          resolvers.push(resolve)
        }),
    )

    const wrapper = mount(ConversationPanel, { attachTo: document.body })
    const textarea = wrapper.get('textarea')

    await textarea.setValue('相同的消息')
    await textarea.trigger('keydown', { key: 'Enter' })
    await nextTick()

    await textarea.setValue('相同的消息')
    await textarea.trigger('keydown', { key: 'Enter' })
    await nextTick()

    const initialNodes = wrapper.findAll('[data-message-id]')
    expect(initialNodes).toHaveLength(2)
    const firstEl = initialNodes[0]!.element
    const secondEl = initialNodes[1]!.element
    expect(initialNodes[0]!.attributes('data-pending')).toBe('')
    expect(initialNodes[1]!.attributes('data-pending')).toBe('')

    // First message confirms while the second is still in flight: both stay rendered, neither remounts.
    resolvers[0]!({ message: makeMessage('msg_same_1', '相同的消息', { createdAt: 2000 }) })
    await flushPromises()
    await nextTick()

    const midNodes = wrapper.findAll('[data-message-id]')
    expect(midNodes).toHaveLength(2)
    expect(midNodes[0]!.element).toBe(firstEl)
    expect(midNodes[0]!.attributes('data-message-id')).toBe('msg_same_1')
    expect(midNodes[0]!.attributes('data-pending')).toBeUndefined()
    expect(midNodes[0]!.find('.dou-chat-message__status .dou-spinner').exists()).toBe(false)
    expect(midNodes[1]!.element).toBe(secondEl)
    expect(midNodes[1]!.attributes('data-message-id')).toMatch(/^pending:/)
    expect(midNodes[1]!.attributes('data-pending')).toBe('')
    expect(midNodes[1]!.find('.dou-chat-message__status .dou-spinner').exists()).toBe(true)

    // Second message confirms: both keep their exact DOM nodes.
    resolvers[1]!({ message: makeMessage('msg_same_2', '相同的消息', { createdAt: 2001 }) })
    await flushPromises()
    await nextTick()

    const finalNodes = wrapper.findAll('[data-message-id]')
    expect(finalNodes).toHaveLength(2)
    expect(finalNodes[0]!.element).toBe(firstEl)
    expect(finalNodes[0]!.attributes('data-message-id')).toBe('msg_same_1')
    expect(finalNodes[0]!.attributes('data-pending')).toBeUndefined()
    expect(finalNodes[1]!.element).toBe(secondEl)
    expect(finalNodes[1]!.attributes('data-message-id')).toBe('msg_same_2')
    expect(finalNodes[1]!.attributes('data-pending')).toBeUndefined()

    wrapper.unmount()
  })
})
