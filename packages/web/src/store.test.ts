import type {
  AnyStoredEvent,
  ConversationView,
  MessageView,
  NoticeView,
  ThreadView,
  TodoView,
} from '@ariadne/core'
import { beforeEach, describe, expect, test, vi } from 'vitest'
import { toast } from 'dou-ui'
import { api } from './api'
import {
  affectsProjectList,
  backMain,
  closeFull,
  closeView,
  createArtifact,
  dismissProposal,
  fullScreenPane,
  loadEarlier,
  merge,
  openedViewOf,
  openMain,
  openMessage,
  openPane,
  openThread,
  openView,
  partsOf,
  patchThreads,
  saveMemory,
  setSide,
  showWorkspace,
  startNewProject,
  state,
  threadsById,
  touchedConversationsOf,
  type ConversationState,
} from './store'
import * as side from './side/layout'

const conversation = { id: 'crd_1' } as ConversationView
const todo = { items: [] } as unknown as TodoView
const message = (id: string, content = id, createdAt = Number(id.slice(4))): MessageView =>
  ({ id, content, createdAt }) as MessageView
const notice = (id: string, createdAt: number, extra: object = {}): NoticeView =>
  ({ id, createdAt, kind: 'memory', ...extra }) as NoticeView

const shown = (over: Partial<ConversationState> = {}): ConversationState => ({
  conversation,
  messages: [message('msg_10'), message('msg_20')],
  notices: [notice('ntc_1', 15)],
  todo,
  model: null,
  more: true,
  from: 'msg_10',
  loadingEarlier: false,
  seq: 5,
  ...over,
})

const page = (over: { messages?: MessageView[]; notices?: NoticeView[]; lastSeq?: number }) => ({
  conversation,
  todo,
  model: null,
  more: false,
  messages: over.messages ?? [],
  notices: over.notices ?? [],
  lastSeq: over.lastSeq ?? 9,
})

describe('a conversation brought up to date', () => {
  test('adds new messages, replaces changed ones and keeps the rest', () => {
    const next = merge(
      shown(),
      page({ messages: [message('msg_20', '改过了'), message('msg_30')], lastSeq: 9 }),
    )
    expect(next.messages.map((m) => [m.id, m.content])).toEqual([
      ['msg_10', 'msg_10'],
      ['msg_20', '改过了'],
      ['msg_30', 'msg_30'],
    ])
    expect(next.seq).toBe(9)
    expect(next.more).toBe(true)
  })

  test('leaves out what lies before the first message shown; an earlier page brings it', () => {
    const next = merge(
      shown(),
      page({ messages: [message('msg_05')], notices: [notice('ntc_0', 5), notice('ntc_2', 25)] }),
    )
    expect(next.messages.map((m) => m.id)).toEqual(['msg_10', 'msg_20'])
    expect(next.notices.map((n) => n.id)).toEqual(['ntc_1', 'ntc_2'])
  })

  test('replaces a notice that changed, e.g. one undone', () => {
    const next = merge(shown(), page({ notices: [notice('ntc_1', 15, { undone: true })] }))
    expect(next.notices).toEqual([notice('ntc_1', 15, { undone: true })])
  })

  test('nothing new leaves the lists the ones they were', () => {
    const current = shown()
    const next = merge(current, page({}))
    expect(next.messages).toBe(current.messages)
    expect(next.notices).toBe(current.notices)
  })

  test('never goes back to an older event', () => {
    expect(merge(shown({ seq: 12 }), page({ lastSeq: 9 })).seq).toBe(12)
  })
})

const asEvent = (type: AnyStoredEvent['type'], data: Record<string, unknown>) =>
  ({ seq: 1, id: 'evt_1', projectId: 'prj_1', at: 0, type, data }) as unknown as AnyStoredEvent

describe('events', () => {
  test('refresh only the parts they change', () => {
    expect(partsOf('prompt.recorded')).toEqual([])
    expect(partsOf('tool.finished')).toEqual([])
    expect(partsOf('turn.step')).toEqual(['detail', 'conversations'])
    expect(partsOf('turn.changed')).toEqual(['detail', 'conversations'])
    expect(partsOf('branch.changes_synced')).toEqual(['detail'])
    expect(partsOf('search.answered')).toEqual(['detail', 'conversations'])
    expect(partsOf('turn.finished')).toContain('plan')
    expect(partsOf('memory.saved')).toEqual(['memories', 'conversations'])
    expect(partsOf('artifact.created')).toContain('artifacts')
    expect(partsOf('message.posted')).not.toContain('artifacts')
    expect(partsOf('message.read')).toEqual(['conversations'])
    expect(partsOf('thread.node.set')).toEqual(['detail', 'conversations', 'plan'])
  })

  test('limit project-list refreshes to events that can change a ProjectView row', () => {
    expect(affectsProjectList('tool.finished')).toBe(false)
    expect(affectsProjectList('todo.updated')).toBe(false)
    expect(affectsProjectList('message.read')).toBe(false)
    expect(affectsProjectList('message.reacted')).toBe(false)
    expect(affectsProjectList('turn.changed')).toBe(false)
    expect(affectsProjectList('branch.changes_synced')).toBe(false)
    expect(affectsProjectList('artifact.revised')).toBe(false)
    expect(affectsProjectList('memory.saved')).toBe(false)
    expect(affectsProjectList('plan.proposed')).toBe(false)
    expect(affectsProjectList('message.posted')).toBe(true)
    expect(affectsProjectList('turn.started')).toBe(true)
    expect(affectsProjectList('turn.step')).toBe(true)
    expect(affectsProjectList('attention.opened')).toBe(true)
    expect(affectsProjectList('conversation.wait_set')).toBe(true)
    expect(affectsProjectList('conversation.model_retry')).toBe(false)
  })

  test('narrow conversation refreshes to touched conversation IDs when known', () => {
    expect(touchedConversationsOf(asEvent('turn.step', { conversationId: 'thr_1' }))).toEqual([
      'thr_1',
    ])
    expect(
      touchedConversationsOf(
        asEvent('message.posted', {
          conversationId: 'thr_1',
          author: 'thr_1',
          cites: [{ messageId: 'msg_1', conversationId: 'crd_1', content: 'hi', at: 1 }],
        }),
      ),
    ).toEqual(['thr_1', 'crd_1'])
    expect(
      touchedConversationsOf(
        asEvent('message.posted', { conversationId: 'thr_1', author: 'user' }),
        'crd_1',
      ),
    ).toEqual(['thr_1', 'crd_1'])
    expect(
      touchedConversationsOf(
        asEvent('message.posted', { conversationId: 'thr_1', author: 'user' }),
      ),
    ).toBeNull()
    expect(
      touchedConversationsOf(
        asEvent('message.posted', {
          conversationId: 'thr_1',
          author: 'user',
          comments: [{ path: 'a.ts', line: 1, body: 'fix' }],
        }),
        'crd_1',
      ),
    ).toEqual(['thr_1'])
    expect(
      touchedConversationsOf(asEvent('message.edited', { messageId: 'msg_1', content: 'x' })),
    ).toBeNull()
    expect(touchedConversationsOf(asEvent('attention.opened', { threadId: 'thr_1' }))).toBeNull()
  })
})

describe('back in the middle column', () => {
  test('returns to where a view was opened from, then to the coordinator', () => {
    openMain({ kind: 'conversation' })
    openMain({ kind: 'artifacts' })
    openMain({ kind: 'trace', conversationId: 'c_1' })
    backMain()
    expect(state.main).toEqual({ kind: 'artifacts' })
    backMain()
    expect(state.main).toEqual({ kind: 'conversation' })
    backMain()
    expect(state.main).toEqual({ kind: 'conversation' })
  })

  test('a view opened again is not visited twice on the way back', () => {
    openMain({ kind: 'conversation' })
    openMain({ kind: 'artifacts' })
    openMain({ kind: 'trace', conversationId: 'c_1' })
    openMain({ kind: 'artifacts' })
    backMain()
    expect(state.main).toEqual({ kind: 'trace', conversationId: 'c_1' })
    backMain()
    expect(state.main).toEqual({ kind: 'conversation' })
  })
})

const tabs = () => side.groupsOf(state.side.root).flatMap(side.tabsOf)

describe('narrow workspace navigation', () => {
  test('opens the project form from the list and returns from the dock without closing its tab', async () => {
    setSide(side.defaultLayout())
    showWorkspace('projects')
    startNewProject()
    expect(state.workspaceLevel).toBe('coordinator')
    expect(state.starting).toBe(true)
    showWorkspace('projects')
    expect(state.starting).toBe(false)
    openMain({ kind: 'conversation' })
    await openPane('threads')
    expect(state.workspaceLevel).toBe('side')
    showWorkspace('coordinator')
    expect(side.activeOf(side.focusedGroup(state.side))).toBe('threads')
  })

  test('returns to the right panel after opening a view from it', async () => {
    await openPane('plan')
    openMain({ kind: 'artifacts' })
    expect(state.workspaceLevel).toBe('coordinator')
    backMain()
    expect(state.workspaceLevel).toBe('side')
    expect(side.activeOf(side.focusedGroup(state.side))).toBe('plan')
    openMain({ kind: 'conversation' })
  })
})

describe('artifacts and changes', () => {
  test('open in a tab on the right side, beside the coordinator', async () => {
    setSide(side.defaultLayout())
    await openView({ kind: 'artifact', id: 'art_1' })
    expect(tabs()).toContain('artifact:art_1')
    expect(state.main).toEqual({ kind: 'conversation' })
    expect(state.full).toBeNull()
  })

  test('opened from a thread, show full screen with the thread beside them', async () => {
    setSide(side.defaultLayout())
    await openView({ kind: 'artifact', id: 'art_1' }, { from: 'th_1' })
    expect(state.full).toEqual({
      view: { kind: 'artifact', id: 'art_1' },
      threadId: 'th_1',
      fromSide: false,
    })
    expect(tabs()).not.toContain('artifact:art_1')
    closeFull()
    expect(state.full).toBeNull()
    expect(tabs()).not.toContain('artifact:art_1')
  })

  test('a tab taken full screen goes back to the side when closed', async () => {
    state.currentId = 'p_1'
    setSide(side.defaultLayout())
    const turn = {
      turnId: 'tu_1',
      from: 'a',
      to: 'b',
      files: [],
      total: { files: 0, added: 0, removed: 0 },
    }
    await openView({ kind: 'changes', threadId: 'th_1', turn })
    fullScreenPane('turn:th_1:tu_1')
    expect(tabs()).not.toContain('turn:th_1:tu_1')
    // The changes come with their thread beside them.
    expect(state.full?.threadId).toBe('th_1')
    closeFull()
    expect(tabs()).toContain('turn:th_1:tu_1')
    expect(openedViewOf('turn:th_1:tu_1')).toEqual({ kind: 'changes', threadId: 'th_1', turn })
    state.currentId = null
  })

  test('a merged branch closes, wherever it is shown', async () => {
    setSide(side.defaultLayout())
    await openView({ kind: 'changes', threadId: 'th_1' })
    closeView({ kind: 'changes', threadId: 'th_1' })
    expect(tabs()).not.toContain('changes:th_1')
    await openView({ kind: 'changes', threadId: 'th_1' }, { full: true })
    closeView({ kind: 'changes', threadId: 'th_1' })
    expect(state.full).toBeNull()
  })

  test('a tab taken full screen goes back to the side when something else takes its place', async () => {
    setSide(side.defaultLayout())
    await openView({ kind: 'changes', threadId: 'th_1' })
    fullScreenPane('changes:th_1')
    await openView({ kind: 'artifact', id: 'art_1' }, { from: 'th_1' })
    expect(state.full?.view).toEqual({ kind: 'artifact', id: 'art_1' })
    expect(tabs()).toContain('changes:th_1')
    closeFull()
  })

  test('a thread opened over a full-screen view shows beside it, not behind it', async () => {
    setSide(side.defaultLayout())
    await openView({ kind: 'changes', threadId: 'th_1' }, { from: 'th_2' })
    await openThread('th_1')
    expect(state.full).toEqual({
      view: { kind: 'changes', threadId: 'th_1' },
      threadId: 'th_1',
      fromSide: false,
    })
    expect(tabs()).not.toContain(side.threadKey('th_1'))
    closeFull()
    await openThread('th_1')
    expect(tabs()).toContain(side.threadKey('th_1'))
  })
})

const row = (id: string, title = id) => ({ id, title }) as ThreadView

describe('patchThreads', () => {
  const had = [row('a'), row('b')]

  test('puts the changed threads in place of the ones had, keeping the rest', () => {
    const changed = row('b', 'renamed')
    const next = patchThreads(had, [changed], undefined)
    expect(next).toEqual([had[0], changed])
    expect(next![0]).toBe(had[0])
    expect(patchThreads(had, [], undefined)).toEqual(had)
  })

  test('follows the ids when threads came or went', () => {
    const added = row('c')
    expect(patchThreads(had, [added], ['a', 'b', 'c'])).toEqual([...had, added])
    expect(patchThreads(had, [], ['b'])).toEqual([had[1]])
  })

  test('gives up on a thread it was never sent', () => {
    expect(patchThreads(had, [row('c')], undefined)).toBeNull()
    expect(patchThreads(had, [], ['a', 'b', 'c'])).toBeNull()
  })
})

describe('threadsById', () => {
  test('stays in sync with state.detail.threads', () => {
    const previous = state.detail
    try {
      state.detail = {
        project: { id: 'prj_idx', name: 'Idx', coordinatorId: 'crd_idx' },
        threads: [row('t1', 'First'), row('t2', 'Second')],
        needsMe: [],
      } as unknown as typeof state.detail

      expect(threadsById.value.size).toBe(2)
      expect(threadsById.value.get('t1')?.title).toBe('First')
      expect(threadsById.value.get('t2')?.title).toBe('Second')
      expect(threadsById.value.get('missing')).toBeUndefined()

      state.detail = {
        ...state.detail!,
        threads: [row('t2', 'Renamed'), row('t3', 'Third')],
      }
      expect(threadsById.value.has('t1')).toBe(false)
      expect(threadsById.value.get('t2')?.title).toBe('Renamed')
      expect(threadsById.value.get('t3')?.title).toBe('Third')
    } finally {
      state.detail = previous
    }
  })
})

describe('loadEarlier', () => {
  test('fetches an 80-message history page before the oldest shown message and prepends it', async () => {
    const prevDetail = state.detail
    const prevCoordinator = state.coordinator
    const spy = vi.spyOn(api, 'getConversation').mockResolvedValue({
      ...page({
        messages: [message('msg_01'), message('msg_02')],
        notices: [notice('ntc_0', 2)],
        lastSeq: 5,
      }),
      more: true,
    })
    try {
      state.detail = {
        project: { id: 'prj_1', name: 'P', coordinatorId: 'crd_1' },
        threads: [],
        needsMe: [],
      } as unknown as typeof state.detail
      state.coordinator = shown()

      await loadEarlier('crd_1')

      expect(spy).toHaveBeenCalledWith('crd_1', { before: 'msg_10', limit: 80 })
      expect(state.coordinator.messages.map((m) => m.id)).toEqual([
        'msg_01',
        'msg_02',
        'msg_10',
        'msg_20',
      ])
      expect(state.coordinator.from).toBe('msg_01')
      expect(state.coordinator.loadingEarlier).toBe(false)
    } finally {
      spy.mockRestore()
      state.detail = prevDetail
      state.coordinator = prevCoordinator
    }
  })
})

function selectTestProject(id: string) {
  state.currentId = id
  state.detail = {
    project: { id, coordinatorId: 'crd_1' },
    threads: [],
    needsMe: [],
  } as unknown as typeof state.detail
}

describe('late responses', () => {
  beforeEach(() => {
    const previous = { ...state }
    return () => {
      Object.assign(state, previous)
      vi.restoreAllMocks()
    }
  })
  test('a switch during a memory write skips the follow-up list request', async () => {
    selectTestProject('a')
    vi.spyOn(api, 'addMemory').mockResolvedValue({ memory: { id: 'm' } } as Awaited<
      ReturnType<typeof api.addMemory>
    >)
    const list = vi.spyOn(api, 'listMemories').mockResolvedValue({ memories: [] })
    const done = saveMemory(null, 'text')
    selectTestProject('b')
    expect(await done).toBeNull()
    expect(list).not.toHaveBeenCalled()
  })

  test('a switch during creation skips refreshing the new project', async () => {
    selectTestProject('a')
    vi.spyOn(api, 'createArtifact').mockResolvedValue({ artifact: { id: 'doc_a' } } as Awaited<
      ReturnType<typeof api.createArtifact>
    >)
    const request = vi.spyOn(api, 'getProject').mockRejectedValue(new Error('unexpected refresh'))
    const done = createArtifact('document')
    selectTestProject('b')
    await done
    expect(request).not.toHaveBeenCalled()
    expect(side.groupWith(state.side, side.artifactKey('doc_a'))).toBeNull()
  })

  test('a memory list returned after switching projects stays out of the new project', async () => {
    const list = Promise.withResolvers<Awaited<ReturnType<typeof api.listMemories>>>()
    vi.spyOn(api, 'addMemory').mockResolvedValue({ memory: { id: 'm' } } as Awaited<
      ReturnType<typeof api.addMemory>
    >)
    const request = vi.spyOn(api, 'listMemories').mockReturnValue(list.promise)
    selectTestProject('a')
    const done = saveMemory(null, 'text')
    await Promise.resolve()
    expect(request).toHaveBeenCalledWith('a')
    selectTestProject('b')
    state.memories = []
    list.resolve({ memories: [{ id: 'm' } as (typeof state.memories)[number]] })
    expect(await done).toBeNull()
    expect(state.memories).toEqual([])
  })

  test('dismissing a proposal cannot replace another project’s plan', async () => {
    selectTestProject('a')
    vi.spyOn(api, 'dismissProposal').mockResolvedValue({
      plan: {} as NonNullable<typeof state.plan>,
    })
    const done = dismissProposal('p')
    selectTestProject('b')
    state.plan = null
    await done
    expect(state.plan).toBeNull()
  })

  test('a switch during the post-create refresh prevents opening the old artifact', async () => {
    selectTestProject('a')
    vi.spyOn(api, 'createArtifact').mockResolvedValue({ artifact: { id: 'doc_a' } } as Awaited<
      ReturnType<typeof api.createArtifact>
    >)
    const request = vi.spyOn(api, 'getProject').mockImplementation(async () => {
      const detail = state.detail!
      selectTestProject('b')
      return { ...detail, sync: { partial: false, cursor: '' } }
    })
    await createArtifact('document')
    expect(request).toHaveBeenCalled()
    expect(side.groupWith(state.side, side.artifactKey('doc_a'))).toBeNull()
  })

  test('a missing jump target does not replace the current history or focus a different message', async () => {
    selectTestProject('a')
    state.coordinator = shown()
    state.focus = null
    const danger = vi.spyOn(toast, 'danger').mockImplementation(vi.fn())
    vi.spyOn(api, 'getConversation').mockResolvedValue(page({ messages: [message('msg_20')] }))
    await openMessage('crd_1', 'msg_15')
    expect(state.coordinator).toEqual(shown())
    expect(state.focus).toBeNull()
    expect(danger).toHaveBeenCalledOnce()
  })

  test('an older jump page reveals its target without reverting a newer refresh', async () => {
    selectTestProject('a')
    state.coordinator = shown()
    vi.spyOn(api, 'getConversation').mockResolvedValue(
      page({
        messages: [message('msg_01'), message('msg_10'), message('msg_20')],
        notices: [notice('ntc_1', 15)],
        lastSeq: 5,
      }),
    )
    const done = openMessage('crd_1', 'msg_01')
    state.coordinator = merge(
      state.coordinator,
      page({
        messages: [message('msg_20', 'updated'), message('msg_30')],
        notices: [notice('ntc_1', 15, { undone: true })],
        lastSeq: 9,
      }),
    )
    await done
    expect(state.coordinator.seq).toBe(9)
    expect(state.coordinator.messages.map((m) => m.content)).toEqual([
      'msg_01',
      'msg_10',
      'updated',
      'msg_30',
    ])
    expect(state.coordinator.notices).toEqual([notice('ntc_1', 15, { undone: true })])
    expect(state.coordinator.from).toBe('msg_01')
    expect(state.focus?.messageId).toBe('msg_01')
  })
})
