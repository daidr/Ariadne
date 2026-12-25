// @vitest-environment happy-dom
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { DouAutocomplete, DouSegmentedControl } from 'dou-ui'
import { afterEach, expect, test, vi } from 'vitest'
import { api, DEFAULT_KEYS, type InputSettings } from '../api'
import { formatBytes } from '../bytes'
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

test('data settings show disk usage without requesting a plugin scan', async () => {
  const getUsage = vi.spyOn(api, 'getDataUsage').mockResolvedValue({
    home: '/data',
    database: 4096,
    plugins: null,
  })
  wrapper = mount(DataSettings, { props: { storage: null, measuring: false } })
  await flushPromises()
  expect(getUsage).toHaveBeenCalledWith(false, expect.any(AbortSignal))
  expect(wrapper.text()).toContain('/data')
  expect(wrapper.text()).toContain(formatBytes(4096))
  expect(wrapper.find('button').exists()).toBe(false)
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
