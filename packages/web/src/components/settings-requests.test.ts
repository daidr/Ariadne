// @vitest-environment happy-dom
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { DouAutocomplete, DouPopconfirm, DouSegmentedControl } from 'dou-ui'
import { afterEach, expect, test, vi } from 'vitest'
import { api, DEFAULT_KEYS, type DataUsage, type InputSettings } from '../api'
import { state } from '../store'
import DataSettings from './DataSettings.vue'
import DirectoryInput from './DirectoryInput.vue'
import InputPanel from './InputSettings.vue'

const initial = state.input
let wrapper: VueWrapper
afterEach(() => {
  wrapper?.unmount()
  state.input = initial
  vi.restoreAllMocks()
})

test('initial settings arriving late preserve the edited shortcut and snippet', async () => {
  const request = Promise.withResolvers<InputSettings>()
  state.input = { submitOn: 'enter', keys: DEFAULT_KEYS, snippets: [] }
  vi.spyOn(api, 'getInputSettings').mockReturnValue(request.promise)
  const panel = mount(InputPanel)
  wrapper = panel
  panel.getComponent(DouSegmentedControl).vm.$emit('update:modelValue', 'mod-enter')
  await panel.get('.input-heading + button').trigger('click')
  await panel.get('.snippet input').setValue('review')
  request.resolve(state.input)
  await flushPromises()
  expect(panel.vm.dirty).toBe(true)
  expect(panel.getComponent(DouSegmentedControl).props('modelValue')).toBe('mod-enter')
  expect((panel.get('.snippet input').element as HTMLInputElement).value).toBe('review')
})

function usage(...names: string[]): DataUsage {
  return {
    home: '/data',
    database: 1,
    plugins: null,
    backupsDir: '/backups',
    backups: names.map((name) => ({ name, size: 10, auto: false, createdAt: 1000 })),
  }
}

test('an older backup refresh cannot bring a deleted backup back', async () => {
  const older = Promise.withResolvers<DataUsage>()
  vi.spyOn(api, 'getDataUsage')
    .mockResolvedValueOnce(usage('X.db'))
    .mockReturnValueOnce(older.promise)
    .mockResolvedValueOnce(usage('Y.db'))
  vi.spyOn(api, 'backupData').mockResolvedValue({ backup: usage('Y.db').backups[0]! })
  vi.spyOn(api, 'removeBackup').mockResolvedValue(undefined)
  wrapper = mount(DataSettings, { props: { storage: null, measuring: false } })
  await flushPromises()
  await wrapper.get('.data-head button').trigger('click')
  await flushPromises()
  wrapper.getComponent(DouPopconfirm).vm.$emit('confirm')
  await flushPromises()
  expect(wrapper.text()).toContain('Y.db')
  older.resolve(usage('X.db', 'Y.db'))
  await flushPromises()
  expect(wrapper.text()).not.toContain('X.db')
})

test.each(['success', 'failure'])(
  'late directory %s cannot replace the current error',
  async (outcome) => {
    const first = Promise.withResolvers<null>()
    const browse = vi.fn().mockReturnValueOnce(first.promise).mockRejectedValueOnce('error B')
    wrapper = mount(DirectoryInput, {
      props: { browse },
      global: {
        stubs: {
          DouAutocomplete: { props: ['fetch'], template: '<div><slot name="empty" /></div>' },
        },
      },
    })
    const suggest = wrapper.getComponent(DouAutocomplete).props('fetch')!
    const pending = suggest('A')
    await suggest('B')
    await flushPromises()
    expect(wrapper.text()).toBe('error B')
    if (outcome === 'failure') first.reject('error A')
    else first.resolve(null)
    await pending
    await flushPromises()
    expect(wrapper.text()).toBe('error B')
  },
)
