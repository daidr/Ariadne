// @vitest-environment happy-dom
import { flushPromises, mount } from '@vue/test-utils'
import { expect, test, vi } from 'vitest'
import { api, type PluginConfig } from '../api'
import { activePlugin, pluginRevision } from '../plugin-config'
import PluginConfigDialog from './PluginConfigDialog.vue'

test.each(['button', 'form'])(
  'edits made during save via %s stay open and can be saved separately',
  async (entry) => {
    const config: PluginConfig = {
      name: { 'zh-CN': '示例' },
      schema: {
        type: 'object',
        properties: { label: { type: 'string', title: { 'zh-CN': '名称' } } },
      },
      values: { label: 'A' },
      secretsSet: [],
      ready: true,
    }
    const ack = Promise.withResolvers<PluginConfig>()
    vi.spyOn(api, 'getPluginConfig').mockResolvedValue(config)
    const save = vi
      .spyOn(api, 'savePluginConfig')
      .mockReturnValueOnce(ack.promise)
      .mockResolvedValue({ ...config, values: { label: 'B' } })
    const revision = pluginRevision.value
    activePlugin.value = 'demo'
    const wrapper = mount(PluginConfigDialog, {
      global: {
        stubs: {
          DouDialog: { template: '<div><slot/><footer><slot name="footer" /></footer></div>' },
        },
      },
    })
    try {
      await flushPromises()
      if (entry === 'form') await wrapper.get('form').trigger('submit')
      else await wrapper.get('footer button:last-child').trigger('click')
      await flushPromises()
      expect(save).toHaveBeenCalledWith('demo', { label: 'A' })
      await wrapper.get('input').setValue('B')
      ack.resolve(config)
      await flushPromises()
      expect(activePlugin.value).toBe('demo')
      expect((wrapper.get('input').element as HTMLInputElement).value).toBe('B')
      await wrapper.get('footer button:last-child').trigger('click')
      await flushPromises()
      expect(save).toHaveBeenLastCalledWith('demo', { label: 'B' })
      expect(activePlugin.value).toBeNull()
    } finally {
      wrapper.unmount()
      activePlugin.value = null
      pluginRevision.value = revision
      vi.restoreAllMocks()
    }
  },
)
