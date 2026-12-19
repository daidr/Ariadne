// @vitest-environment happy-dom
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, expect, test, vi } from 'vitest'
import { api } from '../api'
import { t } from '../i18n'
import { saveFileSources, saveMemory, state } from '../store'
import MemoryList from './MemoryList.vue'
import FileSourcesForm from './FileSourcesForm.vue'

vi.mock('../store', () => ({
  state: {
    memories: ['A', 'B'].map((id) => ({ id, text: id, author: 'user' })),
    detail: { project: { id: 'P', references: [] } },
  },
  saveMemory: vi.fn(),
  saveFileSources: vi.fn(),
  removeReference: vi.fn(),
}))

let wrapper: VueWrapper
afterEach(() => {
  wrapper.unmount()
  vi.restoreAllMocks()
  vi.clearAllMocks()
})

async function editA() {
  wrapper = mount(MemoryList)
  await wrapper.get(`button[aria-label="${t('memory.edit')}"]`).trigger('click')
  await wrapper.get('textarea').setValue('first')
}

test('a successful save keeps a newer edit open for the next save', async () => {
  const ack = Promise.withResolvers<string | null>()
  vi.mocked(saveMemory).mockReturnValueOnce(ack.promise).mockResolvedValue(null)
  await editA()
  await wrapper.get('.memory-actions button:last-child').trigger('click')
  expect(saveMemory).toHaveBeenCalledWith('A', 'first')
  await wrapper.get('textarea').setValue('second')
  ack.resolve(null)
  await flushPromises()
  expect((wrapper.get('textarea').element as HTMLTextAreaElement).value).toBe('second')
  await wrapper.get('.memory-actions button:last-child').trigger('click')
  await flushPromises()
  expect(saveMemory).toHaveBeenLastCalledWith('A', 'second')
  expect(wrapper.find('textarea').exists()).toBe(false)
})

test('deleting B does not dismiss the unsaved draft of A', async () => {
  vi.mocked(saveMemory).mockResolvedValue(null)
  await editA()
  await wrapper.get(`button[aria-label="${t('memory.remove')}"]`).trigger('click')
  await flushPromises()
  expect(saveMemory).toHaveBeenCalledWith('B', null)
  expect((wrapper.get('textarea').element as HTMLTextAreaElement).value).toBe('first')
})

test('switching primary during save keeps the latest selection dirty until saved again', async () => {
  const sources = ['A', 'B'].map((id) => ({
    id,
    name: id,
    kind: 'local',
    settings: { path: id },
  }))
  vi.spyOn(api, 'sourceKinds').mockResolvedValue({ kinds: [] })
  vi.spyOn(api, 'getFileSources').mockResolvedValue({ sources, primaryId: 'A', secretsSet: {} })
  const ack = Promise.withResolvers<string | null>()
  vi.mocked(saveFileSources).mockReturnValueOnce(ack.promise).mockResolvedValue(null)
  const form = mount(FileSourcesForm, { props: { projectId: 'P' } })
  wrapper = form
  await flushPromises()
  const change = () =>
    form
      .findAll('button')
      .find((b) => b.text() === t('project.sources.makePrimary'))!
      .trigger('click')
  await change()
  const pending = form.vm.save()
  expect(saveFileSources).toHaveBeenCalledWith('P', expect.objectContaining({ primaryIndex: 1 }))
  await change()
  state.detail!.project.fileSources = { sources, primaryId: 'B' }
  ack.resolve(null)
  const saved = await pending
  expect(form.vm.input().primaryIndex).toBe(0)
  expect(form.vm.dirty).toBe(true)
  expect(saved).toBe(false)
  state.detail!.project.fileSources = { sources, primaryId: 'A' }
  expect(await form.vm.save()).toBe(true)
  expect(saveFileSources).toHaveBeenLastCalledWith(
    'P',
    expect.objectContaining({ primaryIndex: 0 }),
  )
  expect(form.vm.dirty).toBe(false)
})
