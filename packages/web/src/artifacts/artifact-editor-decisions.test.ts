// @vitest-environment happy-dom
import type { FlowDocument } from '@dou-ui/flow'
import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { defineComponent, ref, shallowRef, watchEffect, type PropType } from 'vue'
import * as Y from 'yjs'
import { api } from '../api'
import { setLocale } from '../i18n'
import { knowledgeVersion } from '../knowledge'
import { state } from '../store'
import type { BoardNodeSnapshot } from './board-snapshot'
import { summarizeDecisionGroups } from './decision-groups'
import { clearPendingArtifactFeedback } from './feedback-pending'

const id = 'art_decisions'
const live = ref<FlowDocument>({ version: 1, nodes: [], edges: [] })
const applyRecommended = vi.fn()
const pictures = vi.fn(async () => [])

let socket: EventTarget & { send: ReturnType<typeof vi.fn>; readyState: number }
let doc: Y.Doc
vi.mock('./shared', () => ({
  useSharedArtifact: () => ({
    doc,
    provider: shallowRef({ ws: socket, synced: true }),
    ready: ref(true),
    connected: ref(true),
  }),
}))

vi.mock('./WhiteboardBody.vue', () => ({
  __esModule: true,
  default: defineComponent({
    name: 'WhiteboardBody',
    props: { decisionBaseline: Object as PropType<BoardNodeSnapshot> },
    emits: ['decisionSummary', 'comment'],
    setup(props, { emit, expose }) {
      watchEffect(() =>
        emit('decisionSummary', summarizeDecisionGroups(live.value, props.decisionBaseline)),
      )
      expose({ applyRecommendedPicks: applyRecommended, markedPictures: pictures })
      return () => null
    },
  }),
}))

import ArtifactEditor from './ArtifactEditor.vue'

function board(chosen = false): FlowDocument {
  return {
    version: 1,
    nodes: [
      { id: 'layout', type: 'group', x: 0, y: 0, data: { round: 1, pick: 'one' } },
      { id: 'list', type: 'option', parent: 'layout', x: 0, y: 0, data: { recommended: true } },
      { id: 'card', type: 'option', parent: 'layout', x: 0, y: 0, data: { chosen } },
      { id: 'sync', type: 'group', x: 0, y: 0, data: { round: 1, pick: 'many' } },
      { id: 'files', type: 'option', parent: 'sync', x: 0, y: 0, data: { recommended: true } },
    ],
    edges: [],
  }
}

function detail(version: number, content: FlowDocument, base: number, pendingComments: number) {
  return {
    artifact: {
      id,
      projectId: 'prj_1',
      kind: 'whiteboard' as const,
      title: 'Decisions',
      nodeId: null,
      content: JSON.stringify(content),
      version,
      createdBy: 'agent',
      updatedBy: 'user',
      createdAt: 1,
      updatedAt: 2,
      commentedAt: 0,
      openComments: pendingComments,
      preview: { kind: 'whiteboard' as const, items: 5, connectors: 0, texts: [] },
    },
    versions: [],
    comments: [],
    whiteboardBaseline: { version: base, pendingComments },
  }
}

async function openBoard(notes: number, picked = false, alreadySent = false, baseline = board()) {
  socket = Object.assign(new EventTarget(), { send: vi.fn(), readyState: WebSocket.OPEN })
  doc = new Y.Doc()
  live.value = board(picked)
  const draft = detail(2, live.value, alreadySent ? 2 : 1, notes)
  const get = vi
    .spyOn(api, 'getArtifact')
    .mockImplementation(async (_, options) =>
      options?.version === 1
        ? detail(1, baseline, 1, 0)
        : options?.version
          ? { ...draft, whiteboardBaseline: undefined }
          : draft,
    )
  const send = vi.spyOn(api, 'sendFeedback').mockImplementation(async () => {
    draft.whiteboardBaseline = { version: 2, pendingComments: 0 }
    draft.artifact.content = JSON.stringify(live.value)
    return {
      feedback: {
        artifactId: id,
        round: 1,
        version: 2,
        notify: 'thr_1',
        createdAt: 3,
        items: [],
        images: [],
        doneBy: null,
        doneAt: null,
        summary: null,
      },
    }
  })
  const wrapper = mount(ArtifactEditor, {
    props: { id, place: 'full' },
    global: {
      stubs: {
        ViewActions: true,
        ArtifactHistory: true,
        CommentList: true,
        DouPopover: defineComponent({
          name: 'DouPopover',
          props: { open: Boolean },
          emits: ['update:open'],
          template: `<div><slot/><slot v-if="open" name="content" :close="() => {}" /></div>`,
        }),
      },
    },
  })
  await flushPromises()
  await flushPromises()
  const button = () => wrapper.get('.artifact-feedback-bar button')
  return { wrapper, get, send, button, draft }
}

describe('Whiteboard decision feedback', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    setLocale('zh-CN')
    state.artifacts = []
  })
  afterEach(() => {
    clearPendingArtifactFeedback(id)
    vi.useRealTimers()
    vi.restoreAllMocks()
    vi.clearAllMocks()
  })

  test('opens the latest knowledge source with a live baseline and submits a new pick', async () => {
    knowledgeVersion.value = { id, version: 2 }
    const { wrapper, button, get, send } = await openBoard(0)
    expect(get).not.toHaveBeenCalledWith(id, expect.objectContaining({ version: 2 }))
    live.value = board(true)
    await flushPromises()
    expect(button().attributes('disabled')).toBeUndefined()
    await button().trigger('click')
    await flushPromises()
    expect(send).toHaveBeenCalledWith(
      id,
      [],
      false,
      { optionIds: ['card'], baseline: { version: 1, pendingComments: 0 } },
      true,
    )
    wrapper.unmount()
  })

  test.each(['delayed', 'timeout', 'changed'])(
    'finalizing waits for the room to receive the last edit (%s)',
    async (mode) => {
      const { wrapper } = await openBoard(0)
      const save = vi.spyOn(api, 'saveArtifact').mockResolvedValue(detail(3, board(true), 1, 0))
      const finalize = vi.spyOn(api, 'changeKnowledge').mockResolvedValue()
      vi.spyOn(api, 'listKnowledge').mockResolvedValue({ enabledProjects: ['prj_1'], items: [] })
      doc.getMap('nodes').set('card', true)
      wrapper.findComponent({ name: 'DouPopover' }).vm.$emit('update:open', true)
      await flushPromises()
      await wrapper.findAll('.artifact-menu-item').at(-1)!.trigger('click')
      await flushPromises()
      expect(socket.send).toHaveBeenCalledTimes(1)
      const frame = socket.send.mock.calls[0]![0] as Uint8Array
      expect(frame.slice(0, 2)).toEqual(new Uint8Array([0, 0]))
      expect(frame.slice(3)).toEqual(Y.encodeStateVector(doc))
      const receive = (type: number) =>
        socket.dispatchEvent(
          new MessageEvent('message', { data: new Uint8Array([0, type, 2, 0, 0]).buffer }),
        )
      receive(2)
      await vi.advanceTimersByTimeAsync(mode === 'timeout' ? 5100 : 350)
      expect(save).not.toHaveBeenCalled()
      expect(finalize).not.toHaveBeenCalled()
      if (mode === 'changed') doc.getMap('nodes').set('card', false)
      receive(1)
      await flushPromises()
      if (mode === 'delayed') {
        expect(save).toHaveBeenCalledTimes(1)
        expect(finalize).toHaveBeenCalledWith({
          action: 'finalize',
          projectId: 'prj_1',
          id,
          revision: 3,
        })
      } else {
        expect(finalize).not.toHaveBeenCalled()
      }
      wrapper.unmount()
    },
  )

  test('keeps a newer title editable and submits it against the acknowledged version', async () => {
    const { wrapper } = await openBoard(0)
    const ack = Promise.withResolvers<Awaited<ReturnType<typeof api.saveArtifact>>>()
    const first = detail(3, board(), 1, 0)
    first.artifact.title = 'A'
    const second = detail(4, board(), 1, 0)
    second.artifact.title = 'B'
    const save = vi
      .spyOn(api, 'saveArtifact')
      .mockReturnValueOnce(ack.promise)
      .mockResolvedValue(second)
    try {
      await wrapper.get('.artifact-title button').trigger('click')
      const input = wrapper.get('.artifact-title input')
      await input.setValue('A')
      await wrapper.get('form.artifact-title').trigger('submit')
      expect(save).toHaveBeenCalledWith(id, expect.objectContaining({ title: 'A', baseVersion: 2 }))
      await input.setValue('B')
      ack.resolve(first)
      await flushPromises()
      expect((wrapper.get('.artifact-title input').element as HTMLInputElement).value).toBe('B')
      await wrapper.get('form.artifact-title').trigger('submit')
      await flushPromises()
      expect(save).toHaveBeenCalledTimes(2)
      expect(save).toHaveBeenLastCalledWith(
        id,
        expect.objectContaining({ title: 'B', baseVersion: 3 }),
      )
      expect(wrapper.find('.artifact-title input').exists()).toBe(false)
      expect(wrapper.get('.artifact-title').text()).toContain('B')
    } finally {
      wrapper.unmount()
    }
  })

  test('recommendations and undoing the only draft pick do not enable sending', async () => {
    const { wrapper, button, send } = await openBoard(0)
    expect(button().attributes('disabled')).toBeDefined()
    expect(wrapper.get('.artifact-feedback-bar').text()).not.toContain('推荐')
    live.value = board(true)
    await flushPromises()
    expect(button().text()).toBe('发送选择')
    expect(button().attributes('disabled')).toBeUndefined()
    live.value = board(false)
    await flushPromises()
    expect(button().attributes('disabled')).toBeDefined()
    expect(send).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  test.each([false, true])(
    'restores a pending comment and only includes changed manual answers (picked=%s)',
    async (picked) => {
      const { wrapper, button, send, get } = await openBoard(1, picked)
      expect(get).toHaveBeenCalledWith(
        id,
        expect.objectContaining({ version: 1, lightweight: true }),
      )
      expect(button().text()).toBe(picked ? '发送选择和批注' : '发送批注')
      expect(wrapper.get('.artifact-feedback-bar').text()).toContain(
        `已选 ${picked ? 1 : 0}/2，含 1 条批注`,
      )
      const before = JSON.stringify(live.value)
      await button().trigger('click')
      await flushPromises()
      expect(send).toHaveBeenCalledExactlyOnceWith(
        id,
        [],
        false,
        {
          optionIds: picked ? ['card'] : [],
          baseline: { version: 1, pendingComments: 1 },
        },
        true,
      )
      expect(pictures).not.toHaveBeenCalled()
      expect(applyRecommended).not.toHaveBeenCalled()
      expect(JSON.stringify(live.value)).toBe(before)
      await vi.advanceTimersByTimeAsync(61000)
      expect(button().attributes('disabled')).toBeDefined()
      wrapper.unmount()
    },
  )

  test('retries a comment-only send with the same empty selection when a deselection is in transit', async () => {
    const { wrapper, button, send } = await openBoard(1)
    send.mockResolvedValueOnce({ feedback: null })
    await button().trigger('click')
    await vi.advanceTimersByTimeAsync(300)
    const expected = { optionIds: [], baseline: { version: 1, pendingComments: 1 } }
    expect(send.mock.calls).toEqual([
      [id, [], false, expected, true],
      [id, [], false, expected, true],
    ])
    expect(wrapper.get('.artifact-feedback-bar').text()).toContain('反馈已发送')
    wrapper.unmount()
  })

  test('a previously sent answer does not turn a follow-up comment into another answer', async () => {
    const { wrapper, button } = await openBoard(1, true, true)
    expect(button().text()).toBe('发送批注')
    live.value = board(false)
    await flushPromises()
    expect(button().text()).toBe('发送选择和批注')
    wrapper.unmount()
  })

  test('stops and refreshes the button when another tab withdraws a previous answer', async () => {
    const { wrapper, button, draft, send } = await openBoard(1, true, true)
    expect(button().text()).toBe('发送批注')
    // The artifact version, comment timestamp and live option IDs did not change.
    draft.whiteboardBaseline = { version: 1, pendingComments: 1 }
    send.mockResolvedValueOnce({ feedback: null, baselineChanged: true })
    await button().trigger('click')
    await vi.advanceTimersByTimeAsync(500)
    await flushPromises()
    expect(send).toHaveBeenCalledExactlyOnceWith(
      id,
      [],
      false,
      {
        optionIds: ['card'],
        baseline: { version: 2, pendingComments: 1 },
      },
      true,
    )
    expect(button().text()).toBe('发送选择和批注')
    expect(button().attributes('disabled')).toBeUndefined()
    wrapper.unmount()
  })

  test.each([0, 1])(
    'restoring saved prototype parameters to defaults is a real edit (comments=%s)',
    async (notes) => {
      const saved = board()
      saved.nodes.push({
        id: 'preview',
        type: 'prototype',
        x: 0,
        y: 0,
        data: {
          tweaks: [{ kind: 'color', key: 'accent', default: '#000000' }],
          tweakValues: { accent: '#ff0000' },
        },
      })
      const { wrapper, button } = await openBoard(notes, false, false, saved)
      live.value = structuredClone(saved)
      await flushPromises()
      expect(button().text()).toBe(notes ? '发送批注' : '发送反馈')
      delete live.value.nodes.at(-1)!.data!.tweakValues
      await flushPromises()
      expect(button().text()).toBe('发送反馈')
      expect(button().attributes('disabled')).toBeUndefined()
      wrapper.unmount()
    },
  )

  test('waits for the comment to be saved before offering to send it with a pick', async () => {
    const { wrapper, button, draft } = await openBoard(0, true)
    let finish!: () => void
    vi.spyOn(api, 'createArtifactComment').mockImplementation(async () => {
      await new Promise<void>((resolve) => {
        finish = resolve
      })
      draft.whiteboardBaseline = { version: 1, pendingComments: 1 }
      return { comments: [] }
    })
    wrapper.getComponent({ name: 'WhiteboardBody' }).vm.$emit(
      'comment',
      {
        type: 'create',
        thread: { id: 'question', comments: [{ id: 'c1', body: '请解释第二题。' }] },
      },
      { node: 'sync' },
    )
    await flushPromises()
    expect(button().attributes('disabled')).toBeDefined()
    finish()
    await flushPromises()
    expect(button().text()).toBe('发送选择和批注')
    expect(button().attributes('disabled')).toBeUndefined()
    wrapper.unmount()
  })
})
