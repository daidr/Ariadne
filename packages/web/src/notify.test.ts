// @vitest-environment happy-dom
import type { AnyStoredEvent } from '@ariadne/core'
import { flushPromises } from '@vue/test-utils'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { api } from './api'
import { notifications, notifyAbout } from './notify'
import { openProject, openThread, state } from './store'

vi.mock('./store', () => ({
  state: { currentId: 'b', projects: [], detail: null },
  threadsById: { value: new Map() },
  openProject: vi.fn(),
  openThread: vi.fn(),
}))
vi.mock('./push', () => ({ isWebPushActiveForDevice: () => false }))

type Project = Awaited<ReturnType<typeof api.getProject>>
const project = { threads: [] } as unknown as Project
const shown: FakeNotification[] = []
class FakeNotification extends EventTarget {
  static permission = 'granted'
  close() {}
  constructor(
    _title: string,
    readonly options: NotificationOptions,
  ) {
    super()
    shown.push(this)
  }
}

function report(seq: number, threadId = 't') {
  notifyAbout({
    seq,
    projectId: 'a',
    type: 'thread.reported',
    data: { threadId, report: 'done', summary: String(seq) },
  } as AnyStoredEvent)
}

beforeEach(() => {
  vi.stubGlobal('Notification', FakeNotification)
  vi.spyOn(document, 'hasFocus').mockReturnValue(false)
  vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
  vi.spyOn(api, 'getProject').mockResolvedValue(project)
  notifications.enabled = true
  state.currentId = 'b'
})

afterEach(() => {
  shown.length = 0
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

test('a late lookup cannot replace a newer notification for the same thread', async () => {
  const first = Promise.withResolvers<Project>()
  vi.mocked(api.getProject).mockReturnValueOnce(first.promise)
  report(1)
  report(2)
  report(3, 'other')
  await flushPromises()
  first.resolve(project)
  await flushPromises()
  expect(shown.map((n) => n.options.body)).toEqual(['2', '3'])
})

test('returning to the foreground during a lookup suppresses the notification', async () => {
  report(1)
  vi.mocked(document.hasFocus).mockReturnValue(true)
  await flushPromises()
  expect(shown).toHaveLength(0)
})

test('a local click cannot open a thread after switching away', async () => {
  vi.spyOn(window, 'focus').mockImplementation(() => {})
  const gate = Promise.withResolvers<void>()
  vi.mocked(openProject).mockImplementationOnce((id) => {
    state.currentId = id
    return gate.promise
  })
  report(1)
  await flushPromises()
  shown[0]!.dispatchEvent(new Event('click'))
  expect(state.currentId).toBe('a')
  state.currentId = 'b'
  gate.resolve()
  await flushPromises()
  expect(openThread).not.toHaveBeenCalled()
})
