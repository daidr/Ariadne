// @vitest-environment happy-dom
import { PluginDraftSchema } from '@ariadne/proto'
import { create } from '@bufbuild/protobuf'
import { mount } from '@vue/test-utils'
import { afterEach, expect, test, vi } from 'vitest'
import { defineComponent, nextTick } from 'vue'
import { api, ApiError } from '../api'
import { usePluginDraft } from './use-plugin-draft'

const draft = (revision: string, source: string) =>
  create(PluginDraftSchema, { id: 'web-test', revision, source })
let cleanup: () => void
function setup() {
  vi.useFakeTimers()
  let editor!: ReturnType<typeof usePluginDraft>
  const wrapper = mount(
    defineComponent({
      setup() {
        editor = usePluginDraft(draft('a', 'one'), vi.fn())
        return () => null
      },
    }),
  )
  cleanup = () => wrapper.unmount()
  return editor
}
afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  vi.useRealTimers()
})

test('typing during a save uses the newly acknowledged revision without replacing the buffer', async () => {
  const editor = setup()
  const first = Promise.withResolvers<ReturnType<typeof draft>>()
  const save = vi
    .spyOn(api, 'savePluginDraft')
    .mockReturnValueOnce(first.promise)
    .mockResolvedValueOnce(draft('c', 'three'))
  editor.edit('two')
  const pending = editor.flush()
  editor.edit('three')
  first.resolve(draft('b', 'two'))
  expect(await pending).toBe(true)
  expect(save.mock.calls).toEqual([
    ['web-test', 'a', 'two'],
    ['web-test', 'b', 'three'],
  ])
  expect(editor.dirty.value).toBe(false)
  expect(editor.source.value).toBe('three')
})

test('an old preview cannot enable publish after an edit', async () => {
  const editor = setup()
  const result = Promise.withResolvers<Awaited<ReturnType<typeof api.previewPluginDraft>>>()
  const preview = vi.spyOn(api, 'previewPluginDraft').mockReturnValueOnce(result.promise)
  const publish = vi.spyOn(api, 'publishPluginDraft')
  await vi.advanceTimersByTimeAsync(120)
  editor.edit('different')
  await nextTick()
  expect(preview.mock.calls[0]![4].aborted).toBe(true)
  result.resolve({ items: [], name: 'stale', diagnostic: '' })
  await result.promise
  await editor.publish('apply')
  expect(editor.ready.value).toBe(false)
  expect(publish).not.toHaveBeenCalled()
})

test('conflicting edits remain separate until the author chooses a version', async () => {
  const editor = setup()
  const latest = draft('b', 'theirs')
  vi.spyOn(api, 'openPluginDraft').mockResolvedValue({ draft: latest, models: [] })
  const save = vi
    .spyOn(api, 'savePluginDraft')
    .mockRejectedValueOnce(new ApiError(409, { key: 'plugins.conflict', params: {} }))
    .mockResolvedValueOnce(draft('c', 'mine'))
  editor.edit('mine')
  expect(await editor.flush()).toBe(false)
  expect(editor.source.value).toBe('mine')
  expect(editor.conflict.value?.source).toBe('theirs')
  expect(save).toHaveBeenCalledTimes(1)
  editor.resolve(true)
  await editor.flush()
  expect(save).toHaveBeenLastCalledWith('web-test', 'b', 'mine')
})

test('AI changes only the draft, with a local undo and no implicit publish', async () => {
  const editor = setup()
  const chat = vi.spyOn(api, 'chatPluginDraft').mockResolvedValue(draft('b', 'edited'))
  const publish = vi.spyOn(api, 'publishPluginDraft')
  await editor.send('change it', 'chosen-model')
  expect(chat).toHaveBeenCalledWith(
    'web-test',
    'a',
    'change it',
    'chosen-model',
    expect.any(AbortSignal),
  )
  expect(editor.source.value).toBe('edited')
  expect(editor.oldCode.value).toBe('one')
  expect(publish).not.toHaveBeenCalled()
})
