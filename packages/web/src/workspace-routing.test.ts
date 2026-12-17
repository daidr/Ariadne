import type {
  ArtifactSummary,
  ConversationView,
  PlanView,
  ProjectView,
  ThreadView,
} from '@ariadne/core'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { nextTick } from 'vue'
import { createMemoryHistory } from 'vue-router'
import { api } from './api'
import * as side from './side/layout'
import {
  artifactNavigation,
  backMain,
  openProjectSettings,
  captureWorkspace,
  closeFull,
  closePane,
  navigateArtifactInPlace,
  openGallery,
  openUsage,
  openMain,
  openProject,
  openProjectArtifact,
  openProjectThread,
  openThread,
  openView,
  setSide,
  showWorkspace,
  state,
} from './store'
import { createWorkspaceRouter } from './workspace-route'
import { connectWorkspaceRouter } from './workspace-routing'

const projects = ['prj_first', 'prj_second'].map(
  (id) => ({ id, coordinatorId: `crd_${id}` }) as ProjectView,
)
const thread = { id: 'thr_second' } as ThreadView
const artifact = { id: 'art_second', kind: 'document' } as ArtifactSummary
const boardArtifact = { id: 'art_board', kind: 'whiteboard' } as ArtifactSummary
const app = { render: () => null }
const bindings: ReturnType<typeof connectWorkspaceRouter>[] = []

beforeEach(() => {
  state.projects = projects
  state.projectSettingsOpen = false
  state.currentId = null
  state.detail = null
  vi.spyOn(api, 'getProject').mockImplementation(async (id) => ({
    project: projects.find((project) => project.id === id)!,
    threads: id === 'prj_second' ? [thread] : [],
    needsMe: [],
    hasTracker: false,
    sync: { cursor: '1', partial: false },
  }))
  vi.spyOn(api, 'getConversation').mockImplementation(async (id) => ({
    conversation: { id } as ConversationView,
    messages: [],
    notices: [],
    todo: { conversationId: id, items: [], updatedAt: 0 },
    model: null,
    more: false,
    lastSeq: 1,
  }))
  vi.spyOn(api, 'getPlan').mockResolvedValue({ plan: { nodes: [] } as unknown as PlanView })
  vi.spyOn(api, 'listArtifacts').mockResolvedValue({ artifacts: [artifact, boardArtifact] })
  vi.spyOn(api, 'listMemories').mockResolvedValue({ memories: [] })
})

afterEach(() => {
  for (const binding of bindings.splice(0)) binding.stop()
  vi.restoreAllMocks()
})

async function enter(path: string, saved = {}) {
  const history = createMemoryHistory()
  // Match createWebHistory: preserve the predecessor across replaceState.
  const { push, replace } = history
  history.push = (to, data) => push(to, { back: history.location, ...data })
  history.replace = (to, data) => replace(to, { ...history.state, ...data })
  const router = createWorkspaceRouter(history, app)
  const url = router.resolve(path)
  await router.replace({ path: url.path, query: url.query, state: { ...saved, back: null } })
  const binding = connectWorkspaceRouter(router)
  bindings.push(binding)
  await binding.restore()
  await vi.waitFor(() => expect(history.state.ariadneWorkspace).toBeTypeOf('string'))
  return { router, history, binding }
}

describe('workspace routes', () => {
  test('usage scope is separate from the working project and survives a round trip through trace and thread', async () => {
    const { router, history } = await enter('/projects/prj_first')
    setSide(side.defaultLayout('threads'))
    const source = JSON.parse(JSON.stringify(state.side))
    openUsage()
    await vi.waitFor(() => expect(router.currentRoute.value.fullPath).toBe('/usage'))
    expect(state.main).toMatchObject({
      kind: 'usage',
      usage: { projectId: '', days: 7, metric: 'tokens' },
    })
    openUsage('prj_second')
    await vi.waitFor(() => expect(router.currentRoute.value.query.project).toBe('prj_second'))
    expect(state.currentId).toBe('prj_first')
    if (state.main.kind !== 'usage') throw Error('missing usage view')
    const view = state.main.usage
    Object.assign(view, {
      model: 'custom',
      selected: 2,
      scrollTop: 480,
      through: 20,
      metric: 'tools',
      list: { page: 3, selected: thread.id },
    })
    await nextTick()
    expect(history.state.ariadneWorkspace).toContain('custom')
    view.conversationId = thread.id
    await vi.waitFor(() => expect(router.currentRoute.value.query.conversation).toBe(thread.id))
    view.trace = {
      projectId: 'prj_second',
      conversationId: thread.id,
      title: 'Example',
      tool: 'run_command',
      from: 12,
      before: 18,
      key: '13:command',
    }
    await vi.waitFor(() => expect(router.currentRoute.value.query.trace).toBe('12'))
    const nonce = state.sideRevealNonce
    await router.push({
      name: 'workspace',
      params: { projectId: 'prj_second' },
      query: { tab: side.threadKey(thread.id), pane: 'side' },
    })
    await vi.waitFor(() => expect(state.currentId).toBe('prj_second'))
    await vi.waitFor(() => expect(history.state.ariadneWorkspace).toBeTypeOf('string'))
    expect(state.sideRevealNonce).toBeGreaterThan(nonce)
    expect(side.focusedThread(state.side)).toBe(thread.id)
    router.back()
    await vi.waitFor(() =>
      expect(state.main).toMatchObject({ kind: 'usage', usage: { trace: { key: '13:command' } } }),
    )
    router.back()
    await vi.waitFor(() => expect(captureWorkspace().snapshot.usage?.trace).toBeUndefined())
    expect(captureWorkspace().snapshot.usage?.conversationId).toBe(thread.id)
    router.back()
    await vi.waitFor(() =>
      expect(captureWorkspace().snapshot.usage?.conversationId).toBeUndefined(),
    )
    expect(captureWorkspace().snapshot.usage).toMatchObject({
      model: 'custom',
      selected: 2,
      metric: 'tools',
      list: { page: 3, selected: thread.id },
      scrollTop: 480,
      through: 20,
    })
    backMain()
    await vi.waitFor(() => expect(router.currentRoute.value.params.projectId).toBe('prj_first'))
    expect(state.currentId).toBe('prj_first')
    expect(state.detail?.project.id).toBe('prj_first')
    expect(state.side).toEqual(side.parseLayout(source, true))
    expect(state.projectSettingsOpen).toBe(false)
  })

  test('changing the project filter does not reopen usage after exiting to the source', async () => {
    const { router, history } = await enter('/projects/prj_second')
    const previous = router.currentRoute.value.fullPath
    await router.push('/projects/prj_first?tab=threads')
    await vi.waitFor(() => expect(state.detail?.project.id).toBe('prj_first'))
    const source = router.currentRoute.value.fullPath
    openUsage()
    await vi.waitFor(() => expect(router.currentRoute.value.fullPath).toBe('/usage'))
    if (state.main.kind !== 'usage') throw Error('missing usage view')
    state.main.usage.projectId = 'prj_second'
    await vi.waitFor(() => expect(router.currentRoute.value.query.project).toBe('prj_second'))
    expect(history.state.back).toBe(source)
    backMain()
    await vi.waitFor(() => expect(router.currentRoute.value.fullPath).toBe(source))
    router.back()
    await vi.waitFor(() => expect(router.currentRoute.value.fullPath).toBe(previous))
    expect(state.main.kind).toBe('conversation')
  })

  test.each(['', 'prj_first'])(
    'project usage opened from search over analysis restores its underlying scope %s',
    async (scope) => {
      const { router, history } = await enter('/projects/prj_first')
      openUsage(scope)
      await vi.waitFor(() => expect(router.currentRoute.value.name).toBe('usage'))
      if (state.main.kind !== 'usage') throw Error('missing usage view')
      const source = router.currentRoute.value.fullPath
      Object.assign(state.main.usage, { model: 'custom', selected: 2, scrollTop: 480 })
      openProjectSettings('usage') // The command menu action.
      await nextTick()
      openUsage('prj_first')
      expect(state.projectSettingsOpen).toBe(false)
      await vi.waitFor(() => expect(history.state.back).toBe(source))
      expect(state.main.usage.projectId).toBe('prj_first')
      expect(state.main.usage.model).toBeUndefined()
      backMain()
      await vi.waitFor(() => expect(history.state.back).not.toBe(source))
      expect(state.projectSettingsOpen).toBe(true)
      expect(state.projectSettingsTab).toBe('usage')
      expect(state.main).toMatchObject({
        kind: 'usage',
        usage: { projectId: scope, model: 'custom', selected: 2, scrollTop: 480 },
      })
      openUsage('prj_first')
      await vi.waitFor(() => expect(history.state.back).toBe(source))
      router.back()
      await vi.waitFor(() => expect(state.projectSettingsOpen).toBe(true))
      expect(state.main.usage.model).toBe('custom')
      state.projectSettingsOpen = false
      await nextTick()
      backMain()
      await vi.waitFor(() => expect(router.currentRoute.value.params.projectId).toBe('prj_first'))
      expect(state.projectSettingsOpen).toBe(false)
    },
  )

  test('refresh preserves the source project, layout and usage settings independently from filters', async () => {
    const { router, history, binding } = await enter('/projects/prj_second')
    await openThread(thread.id, { beside: 'vertical' })
    await vi.waitFor(() =>
      expect(router.currentRoute.value.query.tab).toBe(side.threadKey(thread.id)),
    )
    openProjectSettings('usage')
    await nextTick()
    openUsage('prj_second')
    expect(state.projectSettingsOpen).toBe(false)
    if (state.main.kind !== 'usage') throw Error('missing usage view')
    state.main.usage.projectId = 'prj_first'
    await vi.waitFor(() =>
      expect(router.currentRoute.value.fullPath).toBe('/usage?project=prj_first'),
    )
    binding.stop()
    state.currentId = null
    state.detail = null
    state.side = side.defaultLayout()
    const refreshed = await enter(router.currentRoute.value.fullPath, history.state)
    expect(state.currentId).toBe('prj_second')
    expect(state.projectSettingsOpen).toBe(false)
    backMain()
    await vi.waitFor(() =>
      expect(refreshed.router.currentRoute.value.params.projectId).toBe('prj_second'),
    )
    expect(state.projectSettingsOpen).toBe(true)
    expect(state.projectSettingsTab).toBe('usage')
    expect(side.focusedThread(state.side)).toBe(thread.id)
    expect(state.workspaceLevel).toBe('side')
  })

  test('a second Back from restored usage settings closes the old project dialog', async () => {
    const { router, history } = await enter('/projects/prj_first?tab=threads')
    const previous = router.currentRoute.value.fullPath
    // On first load the project has threads and no plan, so its default tab
    // changes once the server responds. This is still a single visit.
    await openProject('prj_second')
    await vi.waitFor(() =>
      expect(router.currentRoute.value.fullPath).toBe('/projects/prj_second?tab=threads'),
    )
    expect(history.state.back).toBe(previous)
    openProjectSettings('usage')
    await nextTick()
    openUsage('prj_second')
    await vi.waitFor(() => expect(router.currentRoute.value.name).toBe('usage'))
    router.back()
    await vi.waitFor(() => expect(state.projectSettingsOpen).toBe(true))
    expect(state.detail?.project.id).toBe('prj_second')
    expect(state.projectSettingsTab).toBe('usage')
    router.back()
    await vi.waitFor(() => expect(state.detail?.project.id).toBe('prj_first'))
    expect(router.currentRoute.value.fullPath).toBe(previous)
    expect(state.projectSettingsOpen).toBe(false)
    expect(
      JSON.parse(String(history.state.ariadneWorkspace)).snapshot.projectUsageId,
    ).toBeUndefined()
    router.forward()
    await vi.waitFor(() => expect(state.projectSettingsOpen).toBe(true))
    expect(state.detail?.project.id).toBe('prj_second')
  })

  test('a manually selected tab keeps its own history entry after the default settles', async () => {
    const { router, history } = await enter('/projects/prj_first?tab=threads')
    await openProject('prj_second')
    await vi.waitFor(() =>
      expect(router.currentRoute.value.fullPath).toBe('/projects/prj_second?tab=threads'),
    )
    setSide(side.activate(state.side, 'plan'))
    await vi.waitFor(() => expect(router.currentRoute.value.query.tab).toBe('plan'))
    expect(history.state.back).toBe('/projects/prj_second?tab=threads')
    router.back()
    await vi.waitFor(() => expect(side.activeOf(side.focusedGroup(state.side))).toBe('threads'))
    expect(state.currentId).toBe('prj_second')
  })

  test('closing a direct conversation replaces it when its parent is not in history', async () => {
    const { router, history } = await enter('/projects/prj_first?tab=threads')
    const source = router.currentRoute.value.fullPath
    await router.push('/usage?conversation=thr_second')
    await vi.waitFor(() =>
      expect(captureWorkspace().snapshot.usage?.conversationId).toBe(thread.id),
    )
    backMain()
    await vi.waitFor(() => expect(router.currentRoute.value.fullPath).toBe('/usage'))
    expect(history.state.back).toBe(source)
    router.back()
    await vi.waitFor(() => expect(router.currentRoute.value.fullPath).toBe(source))
    expect(state.main.kind).toBe('conversation')
  })

  test('closing a drawer opened in analysis consumes the matching history entry', async () => {
    const { router, history } = await enter('/projects/prj_first?tab=threads')
    const source = router.currentRoute.value.fullPath
    openUsage()
    await vi.waitFor(() => expect(router.currentRoute.value.fullPath).toBe('/usage'))
    if (state.main.kind !== 'usage') throw Error('missing usage view')
    state.main.usage.conversationId = thread.id
    await vi.waitFor(() => expect(router.currentRoute.value.query.conversation).toBe(thread.id))
    backMain()
    await vi.waitFor(() => expect(router.currentRoute.value.fullPath).toBe('/usage'))
    expect(history.state.back).toBe(source)
    router.back()
    await vi.waitFor(() => expect(router.currentRoute.value.fullPath).toBe(source))
  })

  test('browser Back returns to project usage only if it was open at the source', async () => {
    const { router } = await enter('/projects/prj_first')
    openProjectSettings('usage')
    await nextTick()
    openUsage('prj_first')
    await vi.waitFor(() => expect(router.currentRoute.value.name).toBe('usage'))
    router.back()
    await vi.waitFor(() => expect(state.projectSettingsOpen).toBe(true))
    expect(state.projectSettingsTab).toBe('usage')
    state.projectSettingsOpen = false
    await nextTick()
    openUsage()
    await vi.waitFor(() => expect(router.currentRoute.value.name).toBe('usage'))
    backMain()
    await vi.waitFor(() => expect(router.currentRoute.value.name).toBe('workspace'))
    expect(state.projectSettingsOpen).toBe(false)
  })

  test('refresh restores the project, dock, a turn diff and a document modal', async () => {
    const { router, history, binding } = await enter('/projects/prj_second')
    await openThread(thread.id, { beside: 'vertical' })
    const turn = {
      turnId: 'tu_second',
      from: 'a',
      to: 'b',
      files: [],
      total: { files: 0, added: 0, removed: 0 },
    }
    await openView({ kind: 'changes', threadId: thread.id, turn, path: 'example.txt' })
    await openView({ kind: 'artifact', id: artifact.id }, { from: thread.id })
    await vi.waitFor(() =>
      expect(router.currentRoute.value.query.modal).toBe('artifact:art_second'),
    )
    const address = router.currentRoute.value.fullPath
    if (state.side.root.type !== 'split') throw new Error('expected a split dock')
    setSide({ ...state.side, root: { ...state.side.root, size: 37 } })
    await nextTick()
    const before = JSON.parse(JSON.stringify(captureWorkspace()))

    binding.stop()
    state.currentId = null
    state.detail = null
    const refreshed = await enter(address, history.state)

    expect(refreshed.router.currentRoute.value.fullPath).toBe(address)
    expect(captureWorkspace()).toEqual(before)
    expect(state.threads[thread.id]?.conversation?.id).toBe(thread.id)
    closeFull()
    closePane(side.turnKey(thread.id, turn.turnId))
    expect(side.focusedThread(state.side)).toBe(thread.id)
  })

  test('refresh keeps background tab changes that do not change the URL', async () => {
    const { router, history, binding } = await enter('/projects/prj_second?pane=side&tab=threads')
    await openView({ kind: 'artifact', id: artifact.id })
    setSide(side.activate(state.side, 'threads'))
    await vi.waitFor(() => expect(router.currentRoute.value.query.tab).toBe('threads'))
    await vi.waitFor(() => expect(history.state.ariadneWorkspace).toContain('artifact:art_second'))
    const address = router.currentRoute.value.fullPath
    const before = history.state.ariadneWorkspace
    closePane(side.artifactKey(artifact.id))
    await vi.waitFor(() => expect(history.state.ariadneWorkspace).not.toBe(before))
    expect(router.currentRoute.value.fullPath).toBe(address)
    binding.stop()
    state.currentId = null
    state.detail = null
    await enter(address, history.state)
    expect(side.groupsOf(state.side.root).flatMap(side.tabsOf)).toEqual(side.LISTS)
    expect(state.workspaceLevel).toBe('side')
  })

  test('browser back restores the previous project and selected tab', async () => {
    const { router } = await enter('/projects/prj_second?pane=side&tab=thread:thr_second')
    await openProject('prj_first')
    await vi.waitFor(() => expect(router.currentRoute.value.params.projectId).toBe('prj_first'))
    router.back()
    await vi.waitFor(() => expect(state.detail?.project.id).toBe('prj_second'))
    expect(side.focusedThread(state.side)).toBe(thread.id)
    expect(state.workspaceLevel).toBe('side')
  })

  test('a missing project falls back to the project list and a removed tab falls back to a list', async () => {
    const { router } = await enter('/projects/prj_missing?pane=side&tab=thread:thr_missing')
    expect(state.currentId).toBe('prj_first')
    expect(state.workspaceLevel).toBe('projects')
    await router.push('/projects/prj_second?pane=side&tab=thread:thr_missing')
    await vi.waitFor(() => expect(state.detail?.project.id).toBe('prj_second'))
    expect(side.focusedThread(state.side)).toBeNull()
    expect(state.workspaceLevel).toBe('side')
    showWorkspace('coordinator')
    await vi.waitFor(() => expect(router.currentRoute.value.query.pane).toBeUndefined())
  })

  test('gallery route loads directly and browser back returns to gallery after opening a project artifact', async () => {
    const { router } = await enter('/gallery')
    expect(state.main).toEqual({ kind: 'gallery' })
    expect(state.workspaceLevel).toBe('coordinator')
    expect(router.currentRoute.value.fullPath).toBe('/gallery')

    await openProjectArtifact('prj_second', artifact.id)
    await vi.waitFor(() =>
      expect(router.currentRoute.value.fullPath).toContain('/projects/prj_second'),
    )
    expect(state.main.kind).toBe('conversation')

    router.back()
    await vi.waitFor(() => expect(state.main).toEqual({ kind: 'gallery' }))
    expect(router.currentRoute.value.fullPath).toBe('/gallery')

    await openProject('prj_first')
    await vi.waitFor(() => expect(router.currentRoute.value.params.projectId).toBe('prj_first'))
    openGallery()
    await vi.waitFor(() => expect(router.currentRoute.value.fullPath).toBe('/gallery'))

    // Opening a thread in the already-loaded project while on /gallery exits the gallery view.
    await openProject('prj_second')
    openGallery()
    await vi.waitFor(() => expect(state.main).toEqual({ kind: 'gallery' }))
    await openProjectThread('prj_second', thread.id)
    expect(state.main.kind).toBe('conversation')
    expect(side.focusedThread(state.side)).toBe(thread.id)

    // Opening gallery while a FullView modal is active clears state.full so the gallery is not covered.
    await openView({ kind: 'artifact', id: artifact.id }, { from: thread.id })
    await vi.waitFor(() =>
      expect(router.currentRoute.value.query.modal).toBe(`artifact:${artifact.id}`),
    )
    expect(state.full).not.toBeNull()

    openGallery()
    expect(state.full).toBeNull()
    expect(state.main).toEqual({ kind: 'gallery' })
    await vi.waitFor(() => expect(router.currentRoute.value.fullPath).toBe('/gallery'))

    // Browser back returns to the project's full-screen artifact view.
    router.back()
    await vi.waitFor(() => expect(state.full?.view).toEqual({ kind: 'artifact', id: artifact.id }))
  })

  test('refresh and browser back preserve artifact Back/Forward history', async () => {
    const { router, history, binding } = await enter('/projects/prj_second')
    await openView({ kind: 'artifact', id: artifact.id }, { from: thread.id })
    await vi.waitFor(() =>
      expect(router.currentRoute.value.query.modal).toBe(`artifact:${artifact.id}`),
    )

    navigateArtifactInPlace({
      place: 'full',
      fromId: artifact.id,
      toId: boardArtifact.id,
      focusNodeId: 'grp-nav',
    })
    await vi.waitFor(() =>
      expect(router.currentRoute.value.query.modal).toBe(`artifact:${boardArtifact.id}`),
    )
    const address = router.currentRoute.value.fullPath
    const savedState = history.state

    // Browser back moves back to the original document while keeping forward history.
    router.back()
    await vi.waitFor(() => expect(state.full?.view).toEqual({ kind: 'artifact', id: artifact.id }))
    expect(artifactNavigation('full', artifact.id)).toEqual({
      back: null,
      forward: { id: boardArtifact.id, focusNodeId: 'grp-nav' },
    })

    // Refreshing on the navigated artifact restores its Back history from history.state.
    binding.stop()
    state.currentId = null
    state.detail = null
    await enter(address, savedState)
    expect(state.full?.view).toEqual({ kind: 'artifact', id: boardArtifact.id })
    expect(artifactNavigation('full', boardArtifact.id)).toEqual({
      back: { id: artifact.id },
      forward: null,
    })
  })

  test('syncs and restores the full-width pulse view via ?view=pulse', async () => {
    const { router, history, binding } = await enter('/projects/prj_second')
    openMain({ kind: 'pulse' })
    await vi.waitFor(() => expect(router.currentRoute.value.query.view).toBe('pulse'))
    const address = router.currentRoute.value.fullPath
    expect(address).toContain('view=pulse')

    binding.stop()
    state.currentId = null
    state.detail = null
    await enter(address, history.state)
    expect(state.main).toEqual({ kind: 'pulse' })
  })
})
