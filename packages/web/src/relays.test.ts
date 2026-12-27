// @vitest-environment happy-dom
import type { MessageView, ProjectView } from '@ariadne/core'
import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, test, vi } from 'vitest'
import { api } from './api'
import ConversationPanel from './components/ConversationPanel.vue'
import { relayIdOf, shownAs } from './relays'
import { emptyConversation, state } from './store'

const base: MessageView = {
  id: 'msg_r',
  conversationId: 'thr_a',
  author: 'coordinator',
  kind: 'relay',
  content: '请处理',
  blocks: [],
  ask: null,
  attachments: [],
  mentions: [],
  comments: [],
  cites: [],
  relayedTo: [],
  replyTo: null,
  reactions: [],
  createdAt: 10,
  editedAt: null,
  editReason: null,
  originalContent: null,
  editedSinceRead: false,
}

describe('a relay in the thread panel', () => {
  test("without the user's messages it shows as it is", () => {
    expect(shownAs(base)).toEqual([base])
  })

  test("with them, only the user's words show, the first under the relay's id", () => {
    const shown = shownAs({
      ...base,
      cites: [
        { messageId: 'msg_1', conversationId: 'crd_x', content: '一', at: 1 },
        { messageId: 'msg_2', conversationId: 'thr_b', content: '二', at: 2 },
        // Written in this thread: already shown above.
        { messageId: 'msg_3', conversationId: 'thr_a', content: '三', at: 3 },
      ],
    })
    expect(shown.map((m) => [m.id, m.author, m.kind, m.content, m.createdAt])).toEqual([
      ['msg_r', 'user', 'chat', '一', 10],
      ['msg_r:1', 'user', 'chat', '二', 10],
    ])
    expect(shown.map((m) => relayIdOf(m.id))).toEqual(['msg_r', 'msg_r'])
  })

  test("passing back only what was written in this thread, it is the coordinator's message", () => {
    const back = {
      ...base,
      cites: [{ messageId: 'msg_3', conversationId: 'thr_a', content: '三', at: 3 }],
    }
    expect(shownAs(back)).toEqual([back])
  })

  test('an unavailable coordinator or a missing source id leaves the copy unlinked', () => {
    const cite = { conversationId: 'crd_x', messageId: 'msg_1', content: '一', at: 1 }
    expect(shownAs({ ...base, cites: [cite] })[0]?.relayedFrom).toBeUndefined()
    expect(
      shownAs({ ...base, cites: [{ ...cite, messageId: '' }] }, 'crd_x')[0]?.relayedFrom,
    ).toBeUndefined()
  })

  test('each coordinator copy links to its own original outside the selectable text', async () => {
    const previous = { ...state }
    vi.spyOn(api, 'getSkills').mockResolvedValue({ skills: [] })
    vi.spyOn(api, 'markRead').mockResolvedValue(undefined)
    const original = (id: string): MessageView => ({
      ...base,
      id,
      conversationId: 'crd_x',
      author: 'user',
      kind: 'chat',
      content: '相同的文字',
    })
    state.currentId = 'prj_1'
    state.detail = {
      project: { id: 'prj_1', coordinatorId: 'crd_x' } as ProjectView,
      threads: [],
      needsMe: [],
      hasTracker: false,
    }
    state.coordinator = { ...emptyConversation(), messages: [original('msg_2')], more: true }
    const load = vi.spyOn(api, 'getConversation').mockResolvedValue({
      conversation: { id: 'crd_x' } as NonNullable<typeof state.coordinator.conversation>,
      messages: [original('msg_1'), original('msg_2')],
      notices: [],
      more: false,
      lastSeq: 1,
      todo: { conversationId: 'crd_x', items: [], updatedAt: 0 },
      model: null,
    })
    state.threads = {
      thr_a: {
        ...emptyConversation(),
        messages: [
          { ...original('msg_local'), conversationId: 'thr_a' },
          {
            ...base,
            cites: [
              { conversationId: 'crd_x', messageId: 'msg_1', content: '相同的文字', at: 1 },
              { conversationId: 'thr_a', messageId: 'msg_local', content: '相同的文字', at: 2 },
              { conversationId: 'thr_b', messageId: 'msg_other', content: '相同的文字', at: 3 },
              { conversationId: 'crd_x', messageId: 'msg_2', content: '相同的文字', at: 4 },
            ],
          },
        ],
      },
    }
    const wrapper = mount(ConversationPanel, { props: { threadId: 'thr_a' } })
    try {
      const links = wrapper.findAll('.relay-links')
      expect(links.map((link) => link.text())).toEqual(['来自协调器', '来自协调器'])
      expect(wrapper.find('.dou-chat-message__text .relay-links').exists()).toBe(false)
      await wrapper.get('[data-message-id="msg_r:2"] .dou-link').trigger('click')
      expect(load).not.toHaveBeenCalled()
      expect(state.focus).toMatchObject({ conversationId: 'crd_x', messageId: 'msg_2' })
      await wrapper.get('[data-message-id="msg_r"] .dou-link').trigger('click')
      await flushPromises()
      expect(load).toHaveBeenCalledWith('crd_x', { from: 'msg_1' })
      expect(state.focus).toMatchObject({ conversationId: 'crd_x', messageId: 'msg_1' })
    } finally {
      wrapper.unmount()
      Object.assign(state, previous)
      vi.restoreAllMocks()
    }
  })
})
