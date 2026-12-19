// @vitest-environment happy-dom
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { api, type McpSettings } from '../api'
import { ensureLocale, locale } from '../i18n'
import McpSettingsPanel from './McpSettings.vue'

const wrappers: VueWrapper[] = []

function makeMcpSettings(): McpSettings {
  return {
    servers: [
      {
        id: 'github',
        name: 'GitHub',
        transport: 'http',
        url: 'https://example.invalid/mcp',
        env: [],
        headers: [],
        tools: { search_issues: 'ask' },
      },
    ],
    status: [
      {
        id: 'github',
        state: 'ready',
        error: null,
        log: null,
        info: { name: 'github-mcp', version: '1.0.0', protocolVersion: '2025-03-26' },
        tools: [
          {
            name: 'search_issues',
            title: 'Search Issues',
            description:
              'Search issues across the connected repository with optional label, state, and query filters for project coordination',
          },
        ],
      },
    ],
  }
}

beforeEach(async () => {
  locale.value = 'zh-CN'
  await ensureLocale('zh-CN')
})

afterEach(() => {
  wrappers.splice(0).forEach((wrapper) => wrapper.unmount())
  vi.restoreAllMocks()
})

describe('McpSettings', () => {
  test('marks tool permission segmented controls as non-shrinking alongside truncating descriptions', async () => {
    vi.spyOn(api, 'getMcpSettings').mockResolvedValue(makeMcpSettings())

    const wrapper = mount(McpSettingsPanel)
    wrappers.push(wrapper)
    await flushPromises()

    const row = wrapper.find('.mcp-tool')
    expect(row.exists()).toBe(true)

    const textCol = row.find('.mcp-tool-text')
    expect(textCol.exists()).toBe(true)

    const markControl = row.find('.dou-segmented-control')
    expect(markControl.exists()).toBe(true)
    expect(markControl.classes()).toContain('mcp-tool-mark')

    const scopeId = row.element.getAttributeNames().find((name) => name.startsWith('data-v-'))
    expect(scopeId).toBeTruthy()
    expect(markControl.attributes(scopeId!)).toBeDefined()
  })
})

test('concurrent checks keep the tools of both connected servers', async () => {
  const settings = makeMcpSettings()
  const ready = settings.status[0]!
  settings.servers.push({ ...settings.servers[0]!, id: 'second', name: 'Second' })
  settings.status = []
  vi.spyOn(api, 'getMcpSettings').mockResolvedValue(settings)
  const first = Promise.withResolvers<Awaited<ReturnType<typeof api.checkMcpServer>>>()
  const second = Promise.withResolvers<Awaited<ReturnType<typeof api.checkMcpServer>>>()
  vi.spyOn(api, 'checkMcpServer')
    .mockReturnValueOnce(first.promise)
    .mockReturnValueOnce(second.promise)
  const wrapper = mount(McpSettingsPanel)
  wrappers.push(wrapper)
  await flushPromises()
  const buttons = wrapper.findAll('.mcp-status button')
  await buttons[0]!.trigger('click')
  await buttons[1]!.trigger('click')
  first.resolve({ status: ready })
  await flushPromises()
  expect(wrapper.findAll('.mcp-tool')).toHaveLength(1)
  second.resolve({ status: { ...ready, id: 'second' } })
  await flushPromises()
  expect(wrapper.findAll('.mcp-tool')).toHaveLength(2)
})
