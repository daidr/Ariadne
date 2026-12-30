// @vitest-environment happy-dom
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { toast } from 'dou-ui'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { defineComponent, h, ref } from 'vue'
import {
  api,
  ApiError,
  type ListedModel,
  type ModelSettings,
  type ModelSettingsInput,
  type UpdateStatus,
} from '../api'
import { locale } from '../i18n'
import { applyModelSettings, applyUpdateStatus, state } from '../store'
import ModelSettingsDialog from './ModelSettings.vue'
import { isSensitiveHeaderName } from './ProviderHeaders.vue'

const wrappers: VueWrapper[] = []

const openaiKind: ModelSettings['kinds'][number] = {
  kind: 'openai-compatible',
  title: { 'zh-CN': 'OpenAI 兼容接口', en: 'OpenAI-compatible' },
  settings: {
    type: 'object',
    properties: {
      baseUrl: { type: 'string', title: { 'zh-CN': '接口地址', en: 'Base URL' } },
      apiKey: { type: 'string', title: { 'zh-CN': 'API Key', en: 'API key' }, secret: true },
    },
  },
}

const anthropicKind: ModelSettings['kinds'][number] = {
  kind: 'anthropic',
  title: { 'zh-CN': 'Anthropic 接口', en: 'Anthropic' },
  settings: {
    type: 'object',
    properties: {
      baseUrl: { type: 'string', title: { 'zh-CN': '接口地址', en: 'Base URL' } },
      apiKey: { type: 'string', title: { 'zh-CN': 'API Key', en: 'API key' }, secret: true },
    },
  },
}

function makeModelSettings(anthropicEnabled: boolean): ModelSettings {
  return {
    kinds: anthropicEnabled ? [openaiKind, anthropicKind] : [openaiKind],
    providers: [
      {
        id: 'p-oa',
        kind: 'openai-compatible',
        name: 'OpenAI',
        settings: { baseUrl: 'https://api.openai.com/v1' },
        secretsSet: ['apiKey'],
        headers: [],
        env: [],
        extraBody: {},
        timeoutSeconds: null,
      },
      {
        id: 'p-anth',
        kind: 'anthropic',
        name: 'Claude',
        settings: anthropicEnabled ? { baseUrl: 'https://proxy.anthropic.example' } : {},
        secretsSet: anthropicEnabled ? ['apiKey'] : [],
        headers: [],
        env: [],
        extraBody: {},
        timeoutSeconds: null,
      },
    ],
    models: [
      { id: 'm-oa', provider: 'p-oa', model: 'gpt-5', contextTokens: 128000 },
      {
        id: 'm-anth',
        provider: 'p-anth',
        model: 'claude-sonnet',
        contextTokens: 200000,
      },
    ],
    roles: {
      thread: { model: 'm-oa', effort: null },
      coordinator: { model: null, effort: null },
      triage: { model: null, effort: null },
      research: { model: null, effort: null },
    },
    showCost: false,
  }
}

beforeEach(() => {
  locale.value = 'zh-CN'
  state.updateStatus = null
})

afterEach(() => {
  wrappers.splice(0).forEach((wrapper) => wrapper.unmount())
  toast.closeAll()
  vi.restoreAllMocks()
})

describe('ModelSettings', () => {
  test('hydrates settings and secretsSet when a disabled model plugin is re-enabled in the same dialog', async () => {
    vi.spyOn(api, 'getStatusBarSettings').mockResolvedValue({
      enabled: false,
      entries: [],
      providers: [],
    })
    let anthropicEnabled = false
    vi.spyOn(api, 'getModelSettings').mockImplementation(async () =>
      makeModelSettings(anthropicEnabled),
    )
    vi.spyOn(api, 'getConcurrency').mockResolvedValue({ slots: 3, reserved: 0 })
    vi.spyOn(api, 'saveConcurrency').mockResolvedValue({ slots: 3, reserved: 0 })
    let savedInput: ModelSettingsInput | null = null
    vi.spyOn(api, 'saveModelSettings').mockImplementation(async (input) => {
      savedInput = input
      return { ...makeModelSettings(anthropicEnabled), problems: [] }
    })

    const PluginSettingsStub = defineComponent({
      name: 'PluginSettings',
      emits: ['changed'],
      setup(_, { emit }) {
        return () =>
          h(
            'button',
            {
              'data-testid': 'reenable-anthropic',
              onClick: () => {
                anthropicEnabled = true
                emit('changed')
              },
            },
            're-enable',
          )
      },
    })

    const wrapper = mount(ModelSettingsDialog, {
      props: { open: false, tab: 'models' },
      global: {
        stubs: {
          PluginSettings: PluginSettingsStub,
          SearchSettings: true,
          WorkSettings: true,
          InputSettings: true,
          NotificationSettings: true,
          StatusBarSettings: true,
          McpSettings: true,
          DataTab: true,
          UpdatesSettings: true,
          teleport: true,
        },
      },
    })
    wrappers.push(wrapper)

    await wrapper.setProps({ open: true })
    await flushPromises()

    // Switch to Plugins tab and re-enable Anthropic in the same open dialog.
    await wrapper.setProps({ tab: 'plugins' })
    await flushPromises()
    await wrapper.find('[data-testid="reenable-anthropic"]').trigger('click')
    await flushPromises()

    // Switch back to Models tab and select Anthropic: both baseUrl and apiKey secret state should be hydrated.
    await wrapper.setProps({ tab: 'models' })
    await flushPromises()
    await wrapper.find('[data-provider-id="p-anth"]').trigger('click')
    await flushPromises()
    const clearSecretButtons = wrapper
      .findAll('button')
      .filter((button) => button.text().includes('清除'))
    expect(clearSecretButtons.length).toBeGreaterThanOrEqual(1)
    expect(
      wrapper
        .findAll<HTMLInputElement>('input')
        .some((input) => input.element.value === 'https://proxy.anthropic.example'),
    ).toBe(true)

    const saveButton = wrapper.findAll('button').find((button) => button.text().trim() === '保存')
    expect(saveButton).toBeTruthy()
    await saveButton!.trigger('click')
    await flushPromises()

    expect(savedInput).not.toBeNull()
    const anthropicProvider = savedInput!.providers.find((provider) => provider.id === 'p-anth')
    expect(anthropicProvider?.settings).toEqual({ baseUrl: 'https://proxy.anthropic.example' })
  })

  test('filters models belonging to disabled built-in providers out of chat model choices', () => {
    applyModelSettings(makeModelSettings(false))
    expect(state.models.map((model) => model.id)).toEqual(['m-oa'])

    applyModelSettings(makeModelSettings(true))
    expect(state.models.map((model) => model.id)).toEqual(['m-oa', 'm-anth'])
  })

  test('removes fallback field and lets research model pick model and effort via DouCascader', async () => {
    const initial = makeModelSettings(true)
    initial.models[0]!.efforts = ['low', 'medium', 'high']
    initial.models[1]!.efforts = ['low', 'medium', 'high', 'max']
    initial.roles.research = { model: null, effort: 'low' }

    vi.spyOn(api, 'getModelSettings').mockResolvedValue(initial)
    vi.spyOn(api, 'getConcurrency').mockResolvedValue({ slots: 3, reserved: 0 })
    vi.spyOn(api, 'saveConcurrency').mockResolvedValue({ slots: 3, reserved: 0 })
    let savedInput: ModelSettingsInput | null = null
    vi.spyOn(api, 'saveModelSettings').mockImplementation(async (input) => {
      savedInput = input
      return {
        ...initial,
        roles: input.roles,
        problems: [],
      }
    })

    const wrapper = mount(ModelSettingsDialog, {
      props: { open: false, tab: 'models' },
      global: {
        stubs: {
          PluginSettings: true,
          SearchSettings: true,
          WorkSettings: true,
          InputSettings: true,
          NotificationSettings: true,
          StatusBarSettings: true,
          McpSettings: true,
          DataTab: true,
          UpdatesSettings: true,
          teleport: true,
        },
      },
    })
    wrappers.push(wrapper)

    await wrapper.setProps({ open: true })
    await flushPromises()
    await wrapper.find('[data-testid="roles-nav-item"]').trigger('click')
    await flushPromises()

    // Fallback field is no longer rendered.
    expect(wrapper.text()).not.toContain('备用模型')

    // All three visible roles (thread, coordinator, research) use DouCascader.
    const cascaders = wrapper.findAllComponents({ name: 'DouCascader' })
    expect(cascaders).toHaveLength(3)
    const researchCascader = cascaders[2]!
    expect(researchCascader.props('modelValue')).toEqual(['', 'low'])

    // Update research role to explicit model + effort and save.
    await researchCascader.vm.$emit('update:modelValue', ['m-anth', 'max'])
    await flushPromises()

    const saveButton = wrapper.findAll('button').find((button) => button.text().trim() === '保存')
    expect(saveButton).toBeTruthy()
    await saveButton!.trigger('click')
    await flushPromises()

    expect(savedInput).not.toBeNull()
    expect(savedInput!.roles.research).toEqual({ model: 'm-anth', effort: 'max' })
    expect('fallback' in savedInput!.roles.thread).toBe(false)
    expect('fallback' in savedInput!.roles.coordinator).toBe(false)
    expect('fallback' in savedInput!.roles.research).toBe(false)
  })

  test('defaults coordinator to low effort when inherited thread model supports low and preserves explicit overrides', async () => {
    const initial = makeModelSettings(true)
    initial.models = [
      { id: 'm-oa', provider: 'p-oa', model: 'gpt-5', contextTokens: 128000 },
      {
        id: 'm-medhigh',
        provider: 'p-anth',
        model: 'claude-medhigh',
        contextTokens: 200000,
        efforts: ['medium', 'high'],
      },
      {
        id: 'm-plain',
        provider: 'p-anth',
        model: 'claude-plain',
        contextTokens: 200000,
        efforts: [],
      },
    ]
    initial.roles.thread = { model: 'm-oa', effort: 'high' }
    initial.roles.coordinator = { model: null, effort: null }

    vi.spyOn(api, 'getModelSettings').mockResolvedValue(initial)
    vi.spyOn(api, 'getConcurrency').mockResolvedValue({ slots: 3, reserved: 0 })
    vi.spyOn(api, 'saveConcurrency').mockResolvedValue({ slots: 3, reserved: 0 })
    let savedInput: ModelSettingsInput | null = null
    vi.spyOn(api, 'saveModelSettings').mockImplementation(async (input) => {
      savedInput = input
      return {
        ...initial,
        roles: input.roles,
        problems: [],
      }
    })

    const wrapper = mount(ModelSettingsDialog, {
      props: { open: false, tab: 'models' },
      global: {
        stubs: {
          PluginSettings: true,
          SearchSettings: true,
          WorkSettings: true,
          InputSettings: true,
          NotificationSettings: true,
          StatusBarSettings: true,
          McpSettings: true,
          DataTab: true,
          UpdatesSettings: true,
          teleport: true,
        },
      },
    })
    wrappers.push(wrapper)

    await wrapper.setProps({ open: true })
    await flushPromises()
    await wrapper.find('[data-testid="roles-nav-item"]').trigger('click')
    await flushPromises()

    const cascaders = () => wrapper.findAllComponents({ name: 'DouCascader' })

    // Inherited model (unknown efforts -> common low/medium/high) defaults coordinator to ['','low'] ("沿用讨论串模型 / 低").
    expect(cascaders()[1]!.props('modelValue')).toEqual(['', 'low'])
    expect(cascaders()[1]!.text()).toContain('沿用讨论串模型 / 低')

    // Saving untouched keeps coordinator role unset so it stays adaptive.
    const saveButton = () =>
      wrapper.findAll('button').find((button) => button.text().trim() === '保存')!
    await saveButton().trigger('click')
    await flushPromises()
    expect(savedInput!.roles.coordinator).toEqual({ model: null, effort: null })

    // Reopen and switch thread model to one without low effort: coordinator falls back to default effort.
    await wrapper.setProps({ open: true })
    await flushPromises()
    await wrapper.find('[data-testid="roles-nav-item"]').trigger('click')
    await flushPromises()
    await cascaders()[0]!.vm.$emit('update:modelValue', ['m-medhigh', 'high'])
    await flushPromises()
    expect(cascaders()[1]!.props('modelValue')).toEqual(['', ''])
    expect(cascaders()[1]!.text()).toContain('沿用讨论串模型 / 默认')

    // Switch thread model to one without any effort support: coordinator has no effort suffix.
    await cascaders()[0]!.vm.$emit('update:modelValue', ['m-plain'])
    await flushPromises()
    expect(cascaders()[1]!.props('modelValue')).toEqual([''])

    // Switch back to m-oa and explicitly pick "沿用讨论串模型 / 默认" -> persists effort: 'default'.
    await cascaders()[0]!.vm.$emit('update:modelValue', ['m-oa', 'high'])
    await flushPromises()
    expect(cascaders()[1]!.props('modelValue')).toEqual(['', 'low'])
    await cascaders()[1]!.vm.$emit('update:modelValue', ['', ''])
    await flushPromises()
    expect(cascaders()[1]!.props('modelValue')).toEqual(['', ''])
    expect(cascaders()[1]!.text()).toContain('沿用讨论串模型 / 默认')
    await saveButton().trigger('click')
    await flushPromises()
    expect(savedInput!.roles.coordinator).toEqual({ model: null, effort: 'default' })

    // Reopen and pick an explicit model with default effort -> saves effort: null.
    await wrapper.setProps({ open: true })
    await flushPromises()
    await wrapper.find('[data-testid="roles-nav-item"]').trigger('click')
    await flushPromises()
    await cascaders()[1]!.vm.$emit('update:modelValue', ['m-medhigh', ''])
    await flushPromises()
    expect(cascaders()[1]!.props('modelValue')).toEqual(['m-medhigh', ''])
    await saveButton().trigger('click')
    await flushPromises()
    expect(savedInput!.roles.coordinator).toEqual({ model: 'm-medhigh', effort: null })
  })

  test('renders icons for every tab and adapts dialog fullscreen and tab placement by layoutMode', async () => {
    vi.spyOn(api, 'getModelSettings').mockResolvedValue(makeModelSettings(false))
    vi.spyOn(api, 'getConcurrency').mockResolvedValue({ slots: 3, reserved: 0 })

    const wrapper = mount(ModelSettingsDialog, {
      props: { open: false, tab: 'models', layoutMode: 'wide' },
      global: {
        stubs: {
          PluginSettings: true,
          SearchSettings: true,
          WorkSettings: true,
          InputSettings: true,
          NotificationSettings: true,
          StatusBarSettings: true,
          McpSettings: true,
          DataTab: true,
          UpdatesSettings: true,
          teleport: true,
        },
      },
    })
    wrappers.push(wrapper)

    await wrapper.setProps({ open: true })
    await flushPromises()

    const tabs = wrapper.findAll('[role="tab"]')
    expect(tabs).toHaveLength(11)
    for (const tab of tabs) {
      expect(tab.find('.dou-tabs__icon').exists()).toBe(true)
    }

    const dialog = () => wrapper.findComponent({ name: 'DouDialog' })
    const tabBar = () => wrapper.findComponent({ name: 'DouTabs' })

    expect(dialog().props('width')).toBe(920)
    expect(dialog().props('fullscreen')).toBe(false)
    expect(tabBar().props('placement')).toBe('start')
    expect(tabBar().props('height')).toBe(560)

    await wrapper.setProps({ layoutMode: 'medium' })
    await flushPromises()
    expect(dialog().props('fullscreen')).toBe(true)
    expect(tabBar().props('placement')).toBe('start')
    expect(tabBar().props('height')).toBe('100%')

    await wrapper.setProps({ layoutMode: 'narrow' })
    await flushPromises()
    expect(dialog().props('fullscreen')).toBe(true)
    expect(tabBar().props('placement')).toBe('top')
    expect(tabBar().props('height')).toBe('100%')
  })

  test('omits the read-only footer only when the fullscreen Duo close action is available', async () => {
    vi.spyOn(api, 'getModelSettings').mockResolvedValue(makeModelSettings(false))
    vi.spyOn(api, 'getConcurrency').mockResolvedValue({ slots: 3, reserved: 0 })
    const dirty = ref(false)
    const wrapper = mount(ModelSettingsDialog, {
      props: { open: false, tab: 'mcp', layoutMode: 'narrow', duoRailVisible: true },
      global: {
        stubs: {
          PluginSettings: true,
          SearchSettings: true,
          WorkSettings: true,
          InputSettings: true,
          NotificationSettings: true,
          StatusBarSettings: true,
          McpSettings: defineComponent({
            name: 'McpSettings',
            setup(_, { expose }) {
              expose({ dirty })
              return () => h('div')
            },
          }),
          DataTab: true,
          UpdatesSettings: true,
        },
      },
    })
    wrappers.push(wrapper)
    await wrapper.setProps({ open: true })
    await flushPromises()
    const dialog = document.querySelector('[role="dialog"]')!
    const footer = () => dialog.querySelector('.dou-dialog__footer')?.textContent?.trim()
    expect(footer()).toContain('保存')
    dirty.value = true
    await wrapper.setProps({ tab: 'data' })
    await flushPromises()
    expect(footer()).toContain('取消')
    expect(footer()).toContain('保存')
    dirty.value = false
    await flushPromises()
    for (const tab of ['plugins', 'updates', 'data'] as const) {
      await wrapper.setProps({ tab })
      expect(footer()).toBeUndefined()
    }
    await wrapper.setProps({ duoRailVisible: false })
    expect(footer()).toBe('关闭')
    await wrapper.setProps({ duoRailVisible: true, layoutMode: 'wide' })
    expect(footer()).toBe('关闭')
    await wrapper.setProps({ layoutMode: 'medium' })
    expect(footer()).toBeUndefined()
    dialog.querySelector<HTMLButtonElement>('.dou-dialog__close')!.click()
    await flushPromises()
    expect(wrapper.emitted('update:open')).toEqual([[false]])
  })

  test('unmounts child tabs on clean close so reopening loads fresh data, but preserves dirty tabs', async () => {
    const getModelSettings = vi
      .spyOn(api, 'getModelSettings')
      .mockResolvedValue(makeModelSettings(false))
    vi.spyOn(api, 'getConcurrency').mockResolvedValue({ slots: 3, reserved: 0 })

    const mcpMounted = vi.fn()
    const McpStub = defineComponent({
      name: 'McpSettings',
      setup() {
        const dirty = ref(false)
        mcpMounted()
        return { dirty, save: async () => true }
      },
      render() {
        return h('div', { class: 'mcp-stub' })
      },
    })

    const wrapper = mount(ModelSettingsDialog, {
      props: { open: false, tab: 'mcp' },
      global: {
        stubs: {
          PluginSettings: true,
          SearchSettings: true,
          WorkSettings: true,
          InputSettings: true,
          NotificationSettings: true,
          StatusBarSettings: true,
          McpSettings: McpStub,
          DataTab: true,
          UpdatesSettings: true,
        },
      },
    })
    wrappers.push(wrapper)

    await wrapper.setProps({ open: true })
    await flushPromises()
    expect(mcpMounted).toHaveBeenCalledTimes(1)
    expect(getModelSettings).toHaveBeenCalledTimes(1)

    // Clean close resets mounted so reopening remounts McpSettings and reloads settings.
    await wrapper.setProps({ open: false })
    await flushPromises()
    expect(wrapper.findComponent(McpStub).exists()).toBe(false)

    await wrapper.setProps({ open: true })
    await flushPromises()
    expect(mcpMounted).toHaveBeenCalledTimes(2)
    expect(getModelSettings).toHaveBeenCalledTimes(2)

    // Dirty child stays mounted across accidental close/reopen.
    ;(wrapper.findComponent(McpStub).vm as unknown as { dirty: boolean }).dirty = true
    await flushPromises()
    await wrapper.setProps({ open: false })
    await flushPromises()
    expect(wrapper.findComponent(McpStub).exists()).toBe(true)

    await wrapper.setProps({ open: true })
    await flushPromises()
    expect(mcpMounted).toHaveBeenCalledTimes(2)
    expect(getModelSettings).toHaveBeenCalledTimes(2)
  })

  test('keeps model row controls grouped and renders aligned model detail grid with distinct currency label', async () => {
    const initial = makeModelSettings(true)
    initial.models[0] = {
      ...initial.models[0]!,
      maxTokens: 32768,
      price: { currency: 'USD', input: 2, output: 10, cacheRead: 0.1 },
    }
    initial.models.push({
      id: 'm-oa-mini',
      provider: 'p-oa',
      model: 'gpt-5-mini',
      contextTokens: 128000,
    })
    vi.spyOn(api, 'getModelSettings').mockResolvedValue(initial)
    vi.spyOn(api, 'getConcurrency').mockResolvedValue({ slots: 3, reserved: 0 })

    const wrapper = mount(ModelSettingsDialog, {
      props: { open: false, tab: 'models' },
      global: {
        stubs: {
          PluginSettings: true,
          SearchSettings: true,
          WorkSettings: true,
          InputSettings: true,
          McpSettings: true,
          DataTab: true,
          UpdatesSettings: true,
          teleport: true,
        },
      },
    })
    wrappers.push(wrapper)

    await wrapper.setProps({ open: true })
    await flushPromises()

    const modelRows = wrapper.findAll('.settings-model-row')
    expect(modelRows).toHaveLength(2)
    for (const row of modelRows) {
      expect(row.find('.settings-model-actions').findAll('button')).toHaveLength(2)
    }

    // Expand the first model and verify detail layout sections and accessible labels.
    await modelRows[0]!.find('.settings-model-actions button').trigger('click')
    await flushPromises()

    const detail = wrapper.find('.settings-model-more')
    expect(detail.exists()).toBe(true)
    expect(detail.findAll('.settings-model-grid')).toHaveLength(2)
    expect(detail.findAll('.settings-number')).toHaveLength(6)
    expect(detail.text()).toContain('价格（每 1M token）')

    const dialogScopeId = wrapper
      .find('.model-workbench')
      .element.getAttributeNames()
      .find((name) => name.startsWith('data-v-'))
    expect(dialogScopeId).toBeTruthy()

    const dialogPanel = wrapper.find('[role="dialog"]')
    expect(dialogPanel.exists()).toBe(true)
    expect(dialogPanel.attributes(dialogScopeId!)).toBe('')

    const detailScopeId = detail.element
      .getAttributeNames()
      .find((name) => name.startsWith('data-v-'))
    expect(detailScopeId).toBeTruthy()

    const currencySelect = detail.find('.settings-currency[role="combobox"]')
    expect(currencySelect.exists()).toBe(true)
    expect(currencySelect.attributes(detailScopeId!)).toBe('')
    expect(currencySelect.attributes('aria-label')).toBe('币种')
    expect(currencySelect.attributes('aria-labelledby')).toBeUndefined()

    const imageSwitch = detail.find('[role="switch"]')
    expect(imageSwitch.exists()).toBe(true)
    expect(imageSwitch.attributes('aria-label')).toBe('看图片')
  })

  test('shows a status dot badge on the updates tab when an update or restart is pending', async () => {
    vi.spyOn(api, 'getModelSettings').mockResolvedValue(makeModelSettings(true))
    vi.spyOn(api, 'getConcurrency').mockResolvedValue({ slots: 3, reserved: 0 })

    const baseUpdate: UpdateStatus = {
      version: '0.1.0-alpha.23',
      preferences: { channel: 'preview', automatic: true },
      state: 'ready',
      release: {
        version: '0.1.0-alpha.24',
        notes: '',
        url: 'https://example.test/release',
        prerelease: true,
        installable: true,
      },
      canInstall: true,
      canRestart: true,
      restarting: false,
      restartPhase: 'waiting_idle',
      activeTurns: 1,
      activeBackground: 0,
      downloadPercent: 0,
    }
    applyUpdateStatus(baseUpdate, { trackVersion: false })

    const wrapper = mount(ModelSettingsDialog, {
      props: { open: true, tab: 'models' },
      global: {
        stubs: {
          PluginSettings: true,
          SearchSettings: true,
          WorkSettings: true,
          InputSettings: true,
          McpSettings: true,
          DataTab: true,
          UpdatesSettings: true,
          teleport: true,
        },
      },
    })
    wrappers.push(wrapper)
    await flushPromises()

    const updatesTab = () =>
      wrapper.findAll('[role="tab"]').find((el) => el.text().includes('更新'))

    expect(updatesTab()?.find('.dou-badge__mark.is-dot.dou-badge--primary').exists()).toBe(true)

    applyUpdateStatus(
      { ...baseUpdate, restarting: true, restartPhase: 'draining' },
      { trackVersion: false },
    )
    await flushPromises()
    expect(updatesTab()?.find('.dou-badge__mark.is-dot.dou-badge--warning').exists()).toBe(true)

    applyUpdateStatus(
      {
        ...baseUpdate,
        state: 'current',
        canRestart: false,
        restarting: false,
        restartPhase: '',
      },
      { trackVersion: false },
    )
    await flushPromises()
    expect(updatesTab()?.find('.dou-badge__mark').exists()).toBe(false)
  })

  test('edits and saves custom environment variables for env-capable program providers (Claude Code / ACP / Antigravity)', async () => {
    const programKind: ModelSettings['kinds'][number] = {
      kind: 'claude-code',
      title: { 'zh-CN': 'Claude Code', en: 'Claude Code' },
      program: true,
      supportsEnv: true,
      settings: {
        type: 'object',
        properties: {
          command: { type: 'string', title: { 'zh-CN': '命令', en: 'Command' }, default: 'claude' },
        },
      },
    }
    const initial: ModelSettings = {
      kinds: [openaiKind, programKind],
      providers: [
        {
          id: 'p-cc',
          kind: 'claude-code',
          name: 'Claude Code',
          settings: { command: 'claude' },
          secretsSet: [],
          headers: [],
          env: ['ANTHROPIC_BASE_URL'],
          extraBody: {},
          timeoutSeconds: null,
        },
      ],
      models: [{ id: 'm-cc', provider: 'p-cc', model: 'default' }],
      roles: {
        thread: { model: 'm-cc', effort: null },
        coordinator: { model: null, effort: null },
        triage: { model: null, effort: null },
        research: { model: null, effort: null },
      },
      showCost: false,
    }
    vi.spyOn(api, 'getModelSettings').mockResolvedValue(initial)
    vi.spyOn(api, 'getConcurrency').mockResolvedValue({ slots: 3, reserved: 1 })
    vi.spyOn(api, 'saveConcurrency').mockResolvedValue({ slots: 3, reserved: 1 })
    const listModelsSpy = vi.spyOn(api, 'listModels').mockResolvedValue({ models: [] })
    const saveSpy = vi.spyOn(api, 'saveModelSettings').mockImplementation(async (input) => ({
      ...initial,
      providers: [
        {
          ...initial.providers[0]!,
          env: (input.providers[0]?.env ?? []).map((entry) => entry.name),
        },
      ],
      problems: [],
    }))

    const wrapper = mount(ModelSettingsDialog, {
      props: { open: true, tab: 'models' },
      global: {
        stubs: {
          PluginSettings: true,
          SearchSettings: true,
          WorkSettings: true,
          InputSettings: true,
          McpSettings: true,
          DataTab: true,
          UpdatesSettings: true,
          teleport: true,
        },
      },
    })
    wrappers.push(wrapper)
    await flushPromises()

    // Stored env automatically expands the env section on program providers.
    expect(wrapper.text()).toContain('环境变量')
    const pairNameInputs = () => wrapper.findAll('input.pairs-name, .pairs-name input')
    const pairValueInputs = () => wrapper.findAll('input.pairs-value, .pairs-value input')
    expect(pairNameInputs()).toHaveLength(1)
    expect((pairNameInputs()[0]!.element as HTMLInputElement).value).toBe('ANTHROPIC_BASE_URL')

    // Add a new custom environment variable.
    const addPairButton = wrapper.find('.pairs-add')
    await addPairButton.trigger('click')
    await flushPromises()
    await pairNameInputs()[1]!.setValue('ANTHROPIC_AUTH_TOKEN')
    await pairValueInputs()[1]!.setValue('sk-draft-token')
    await flushPromises()

    // Focusing model autocomplete lists models with the draft env included.
    const autocomplete = wrapper.findComponent({ name: 'DouAutocomplete' })
    const fetchSuggestions = autocomplete.props('fetch') as (query: string) => Promise<unknown>
    await fetchSuggestions('')
    expect(listModelsSpy).toHaveBeenCalledWith({
      id: 'p-cc',
      kind: 'claude-code',
      settings: { command: 'claude' },
      env: [
        { name: 'ANTHROPIC_BASE_URL', value: '' },
        { name: 'ANTHROPIC_AUTH_TOKEN', value: 'sk-draft-token' },
      ],
    })

    // Save sends both preserved and newly typed env pairs.
    const saveButton = wrapper.findAll('button').find((btn) => btn.text().trim() === '保存')
    expect(saveButton).toBeTruthy()
    await saveButton!.trigger('click')
    await flushPromises()

    expect(saveSpy).toHaveBeenCalledTimes(1)
    expect(saveSpy.mock.calls[0]?.[0]?.providers[0]?.env).toEqual([
      { name: 'ANTHROPIC_BASE_URL', value: '' },
      { name: 'ANTHROPIC_AUTH_TOKEN', value: 'sk-draft-token' },
    ])
  })

  test('preserves disabled program provider env on save and does not expand HTTP request settings', async () => {
    const initial: ModelSettings = {
      kinds: [openaiKind],
      providers: [
        {
          id: 'p-oa',
          kind: 'openai-compatible',
          name: 'OpenAI',
          settings: { baseUrl: 'https://api.openai.com/v1' },
          secretsSet: ['apiKey'],
          headers: [],
          env: [],
          extraBody: {},
          timeoutSeconds: null,
        },
        {
          id: 'p-cc',
          kind: 'claude-code',
          name: 'Claude Code',
          settings: {},
          secretsSet: [],
          headers: [],
          env: ['ANTHROPIC_AUTH_TOKEN'],
          extraBody: {},
          timeoutSeconds: null,
        },
      ],
      models: [
        { id: 'm-oa', provider: 'p-oa', model: 'gpt-5' },
        { id: 'm-cc', provider: 'p-cc', model: 'default' },
      ],
      roles: {
        thread: { model: 'm-oa', effort: null },
        coordinator: { model: null, effort: null },
        triage: { model: null, effort: null },
        research: { model: null, effort: null },
      },
      showCost: false,
    }
    vi.spyOn(api, 'getModelSettings').mockResolvedValue(initial)
    vi.spyOn(api, 'getConcurrency').mockResolvedValue({ slots: 3, reserved: 1 })
    vi.spyOn(api, 'saveConcurrency').mockResolvedValue({ slots: 3, reserved: 1 })
    const saveSpy = vi.spyOn(api, 'saveModelSettings').mockResolvedValue({
      ...initial,
      problems: [],
    })

    const wrapper = mount(ModelSettingsDialog, {
      props: { open: true, tab: 'models' },
      global: {
        stubs: {
          PluginSettings: true,
          SearchSettings: true,
          WorkSettings: true,
          InputSettings: true,
          McpSettings: true,
          DataTab: true,
          UpdatesSettings: true,
          teleport: true,
        },
      },
    })
    wrappers.push(wrapper)
    await flushPromises()

    const providerItems = wrapper
      .findAll('.dou-menu__item')
      .filter((item) => item.find('[data-provider-id]').exists())
    expect(providerItems).toHaveLength(2)
    expect(providerItems[1]!.text()).toContain('已停用')
    await providerItems[1]!.trigger('click')
    await flushPromises()

    const detailPane = wrapper.find('.model-detail')
    // Disabled program provider hides both env and HTTP request settings.
    expect(detailPane.text()).toContain('提供方已停用')
    expect(detailPane.text()).not.toContain('环境变量')
    expect(detailPane.text()).not.toContain('请求参数')
    expect(detailPane.text()).not.toContain('请求头')
    expect(detailPane.text()).not.toContain('额外请求字段')
    expect(detailPane.text()).not.toContain('超时')

    // Saving keeps stored env keys for the disabled provider instead of sending [].
    const saveButton = wrapper.findAll('button').find((btn) => btn.text().trim() === '保存')
    expect(saveButton).toBeTruthy()
    await saveButton!.trigger('click')
    await flushPromises()

    expect(saveSpy).toHaveBeenCalledTimes(1)
    expect(saveSpy.mock.calls[0]?.[0]?.providers[1]?.env).toEqual([
      { name: 'ANTHROPIC_AUTH_TOKEN', value: '' },
    ])
  })

  test('clears stored env when switching provider kind and hides env UI for Codex', async () => {
    const claudeKind: ModelSettings['kinds'][number] = {
      kind: 'claude-code',
      title: { 'zh-CN': 'Claude Code', en: 'Claude Code' },
      program: true,
      supportsEnv: true,
      settings: {
        type: 'object',
        properties: {
          command: { type: 'string', title: { 'zh-CN': '命令', en: 'Command' }, default: 'claude' },
        },
      },
    }
    const acpKind: ModelSettings['kinds'][number] = {
      kind: 'acp',
      title: { 'zh-CN': 'ACP agent', en: 'ACP agent' },
      program: true,
      supportsEnv: true,
      settings: {
        type: 'object',
        properties: {
          command: { type: 'string', title: { 'zh-CN': '命令', en: 'Command' } },
        },
        required: ['command'],
      },
    }
    const codexKind: ModelSettings['kinds'][number] = {
      kind: 'codex',
      title: { 'zh-CN': 'Codex', en: 'Codex' },
      program: true,
      settings: {
        type: 'object',
        properties: {
          command: { type: 'string', title: { 'zh-CN': '命令', en: 'Command' }, default: 'codex' },
        },
      },
    }
    const initial: ModelSettings = {
      kinds: [openaiKind, claudeKind, acpKind, codexKind],
      providers: [
        {
          id: 'p-cc',
          kind: 'claude-code',
          name: 'Claude Code',
          settings: { command: 'claude' },
          secretsSet: [],
          headers: [],
          env: ['ANTHROPIC_AUTH_TOKEN'],
          extraBody: {},
          timeoutSeconds: null,
        },
      ],
      models: [{ id: 'm-cc', provider: 'p-cc', model: 'default' }],
      roles: {
        thread: { model: 'm-cc', effort: null },
        coordinator: { model: null, effort: null },
        triage: { model: null, effort: null },
        research: { model: null, effort: null },
      },
      showCost: false,
    }
    vi.spyOn(api, 'getModelSettings').mockResolvedValue(initial)
    vi.spyOn(api, 'getConcurrency').mockResolvedValue({ slots: 3, reserved: 1 })
    vi.spyOn(api, 'saveConcurrency').mockResolvedValue({ slots: 3, reserved: 1 })
    const listModelsSpy = vi.spyOn(api, 'listModels').mockResolvedValue({ models: [] })
    const saveSpy = vi.spyOn(api, 'saveModelSettings').mockResolvedValue({
      ...initial,
      providers: [
        {
          ...initial.providers[0]!,
          kind: 'codex',
          name: 'Codex',
          env: [],
        },
      ],
      problems: [],
    })

    const wrapper = mount(ModelSettingsDialog, {
      props: { open: true, tab: 'models' },
      global: {
        stubs: {
          PluginSettings: true,
          SearchSettings: true,
          WorkSettings: true,
          InputSettings: true,
          McpSettings: true,
          DataTab: true,
          UpdatesSettings: true,
          teleport: true,
        },
      },
    })
    wrappers.push(wrapper)
    await flushPromises()

    expect(wrapper.text()).toContain('环境变量')
    expect(wrapper.findAll('input.pairs-name, .pairs-name input')).toHaveLength(1)

    // Switch provider kind from claude-code to acp (env-capable program).
    const kindSelect = wrapper.findComponent({ name: 'DouSelect' })
    await kindSelect.vm.$emit('update:modelValue', 'acp')
    await flushPromises()

    // Old stored env entries are cleared and the env section collapses cleanly while staying available.
    expect(wrapper.text()).toContain('环境变量')
    expect(wrapper.findAll('input.pairs-name, .pairs-name input')).toHaveLength(0)

    const autocomplete = wrapper.findComponent({ name: 'DouAutocomplete' })
    const fetchSuggestions = autocomplete.props('fetch') as (query: string) => Promise<unknown>
    await fetchSuggestions('')
    expect(listModelsSpy).toHaveBeenLastCalledWith({
      id: 'p-cc',
      kind: 'acp',
      settings: { command: 'claude' },
      env: [],
    })

    // Switch provider kind to codex (program without custom env support).
    await kindSelect.vm.$emit('update:modelValue', 'codex')
    await flushPromises()

    // Codex shows neither env vars nor HTTP request options.
    expect(wrapper.text()).not.toContain('环境变量')
    expect(wrapper.text()).not.toContain('请求')
    expect(wrapper.findAll('input.pairs-name, .pairs-name input')).toHaveLength(0)

    // Listing models for Codex omits env completely.
    await fetchSuggestions('')
    expect(listModelsSpy).toHaveBeenLastCalledWith({
      id: 'p-cc',
      kind: 'codex',
      settings: { command: 'claude' },
    })

    // Saving sends empty env for Codex.
    const saveButton = wrapper.findAll('button').find((btn) => btn.text().trim() === '保存')
    expect(saveButton).toBeTruthy()
    await saveButton!.trigger('click')
    await flushPromises()

    expect(saveSpy).toHaveBeenCalledTimes(1)
    expect(saveSpy.mock.calls[0]?.[0]?.providers[0]?.kind).toBe('codex')
    expect(saveSpy.mock.calls[0]?.[0]?.providers[0]?.env).toEqual([])
  })

  test('sensitive header detection locks credential headers without false positives', () => {
    expect(isSensitiveHeaderName('Authorization')).toBe(true)
    expect(isSensitiveHeaderName('Proxy-Authorization')).toBe(true)
    expect(isSensitiveHeaderName('Cookie')).toBe(true)
    expect(isSensitiveHeaderName('X-Api-Key')).toBe(true)
    expect(isSensitiveHeaderName('x-auth-token')).toBe(true)
    expect(isSensitiveHeaderName('X-Gateway-Secret')).toBe(true)
    expect(isSensitiveHeaderName('X-Session-Id')).toBe(false)
    expect(isSensitiveHeaderName('X-Trace-Id')).toBe(false)
    expect(isSensitiveHeaderName('X-Max-Tokens')).toBe(false)
    expect(isSensitiveHeaderName('X-Author')).toBe(false)
    expect(isSensitiveHeaderName('Anthropic-Beta')).toBe(false)
  })

  test('supports per-row header secret toggle, auto-lock, and per-field variable insertion/copy', async () => {
    const initial: ModelSettings = {
      kinds: [openaiKind],
      providers: [
        {
          id: 'p-http',
          kind: 'openai-compatible',
          name: 'OpenAI 兼容接口',
          settings: { baseUrl: 'https://api.example.test/v1' },
          secretsSet: ['apiKey'],
          headers: ['X-Gateway-Key', 'X-Session-Id'],
          headerItems: [
            { name: 'X-Gateway-Key', value: '', secret: true },
            { name: 'X-Session-Id', value: '{{session_id}}', secret: false },
          ],
          env: [],
          extraBody: { metadata: { trace: 'base-' } },
          timeoutSeconds: null,
        },
      ],
      models: [{ id: 'm-1', provider: 'p-http', model: 'gpt-5' }],
      roles: {
        thread: { model: 'm-1', effort: null },
        coordinator: { model: null, effort: null },
        triage: { model: null, effort: null },
        research: { model: null, effort: null },
      },
      showCost: false,
    }
    vi.spyOn(api, 'getModelSettings').mockResolvedValue(initial)
    vi.spyOn(api, 'getConcurrency').mockResolvedValue({ slots: 3, reserved: 1 })
    vi.spyOn(api, 'saveConcurrency').mockResolvedValue({ slots: 3, reserved: 1 })
    const listModelsSpy = vi.spyOn(api, 'listModels').mockResolvedValue({ models: [] })
    const saveSpy = vi.spyOn(api, 'saveModelSettings').mockImplementation(async (input) => ({
      ...initial,
      providers: [
        {
          ...initial.providers[0]!,
          headers: (input.providers[0]?.headers ?? []).map((header) => header.name),
          headerItems: (input.providers[0]?.headers ?? []).map((header) => ({
            name: header.name,
            value: header.secret ? '' : header.value,
            secret: header.secret !== false,
          })),
          extraBody: input.providers[0]?.extraBody ?? {},
        },
      ],
      problems: [],
    }))
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText },
      configurable: true,
    })
    const toastSuccess = vi.spyOn(toast, 'success')

    const wrapper = mount(ModelSettingsDialog, {
      props: { open: true, tab: 'models' },
      attachTo: document.body,
      global: {
        stubs: {
          PluginSettings: true,
          SearchSettings: true,
          WorkSettings: true,
          InputSettings: true,
          McpSettings: true,
          DataTab: true,
          UpdatesSettings: true,
          teleport: true,
        },
      },
    })
    wrappers.push(wrapper)
    await flushPromises()

    const nameInputs = () => wrapper.findAll<HTMLInputElement>('.pairs-name input')
    const valueInputs = () => wrapper.findAll<HTMLInputElement>('.pairs-value input')
    const lockButtons = () => wrapper.findAll('button.pairs-secret')

    // Stored secret header is masked & readonly name; stored plain header is visible & editable.
    expect(nameInputs()).toHaveLength(2)
    expect(nameInputs()[0]!.element.value).toBe('X-Gateway-Key')
    expect(nameInputs()[0]!.element.readOnly).toBe(true)
    expect(valueInputs()[0]!.element.type).toBe('password')
    expect(valueInputs()[0]!.element.placeholder).toBe('已设置，留空则保持不变')
    expect(lockButtons()[0]!.attributes('aria-pressed')).toBe('true')

    expect(nameInputs()[1]!.element.value).toBe('X-Session-Id')
    expect(nameInputs()[1]!.element.readOnly).toBe(false)
    expect(valueInputs()[1]!.element.type).toBe('text')
    expect(valueInputs()[1]!.element.value).toBe('{{session_id}}')
    expect(lockButtons()[1]!.attributes('aria-pressed')).toBe('false')

    // Unfocused Headers variable picker copies to clipboard with a toast.
    const pickers = () => wrapper.findAllComponents({ name: 'RequestVarPicker' })
    expect(pickers()).toHaveLength(2)
    await pickers()[0]!.find('button.req-vars-trigger').trigger('click')
    await flushPromises()
    const pickerItems = (index: number) => pickers()[index]!.findAll('button.req-vars-item')
    expect(pickerItems(0)).toHaveLength(6)
    await pickerItems(0)[0]!.trigger('click')
    await flushPromises()
    expect(writeText).toHaveBeenCalledWith('{{session_id}}')
    expect(toastSuccess).toHaveBeenCalledWith('已复制 {{session_id}}')

    // Add a new header row: defaults to plain; sensitive name auto-locks; manual toggle wins.
    const addHeaderBtn = wrapper.find('button.pairs-add')
    await addHeaderBtn.trigger('click')
    await flushPromises()
    expect(valueInputs()[2]!.element.type).toBe('text')
    expect(lockButtons()[2]!.attributes('aria-pressed')).toBe('false')

    await nameInputs()[2]!.setValue('X-Api-Key')
    await flushPromises()
    expect(valueInputs()[2]!.element.type).toBe('password')
    expect(lockButtons()[2]!.attributes('aria-pressed')).toBe('true')

    // Renaming back to a non-sensitive header auto-unlocks before manual override.
    await nameInputs()[2]!.setValue('X-Trace-Id')
    await flushPromises()
    expect(valueInputs()[2]!.element.type).toBe('text')
    expect(lockButtons()[2]!.attributes('aria-pressed')).toBe('false')

    // Focusing header value and placing caret inserts variable at exact cursor position.
    await valueInputs()[2]!.setValue('req--end')
    const valEl = valueInputs()[2]!.element
    valEl.focus()
    valEl.setSelectionRange(4, 4)
    await valueInputs()[2]!.trigger('focus')
    await valueInputs()[2]!.trigger('click')

    await pickers()[0]!.find('button.req-vars-trigger').trigger('click')
    await flushPromises()
    const turnItem = pickerItems(0).find((btn) => btn.text().includes('{{turn_id}}'))
    expect(turnItem).toBeTruthy()
    await turnItem!.trigger('click')
    await flushPromises()
    expect(valueInputs()[2]!.element.value).toBe('req-{{turn_id}}-end')

    // Manual lock override is respected even if the name changes afterwards.
    await lockButtons()[2]!.trigger('click')
    await flushPromises()
    expect(lockButtons()[2]!.attributes('aria-pressed')).toBe('true')
    await nameInputs()[2]!.setValue('X-Trace-Id-2')
    await flushPromises()
    expect(lockButtons()[2]!.attributes('aria-pressed')).toBe('true')

    // Focusing a header name input targets that row's value input so header names stay valid.
    await nameInputs()[2]!.trigger('focus')
    await pickers()[0]!.find('button.req-vars-trigger').trigger('click')
    await flushPromises()
    const modelItem = pickerItems(0).find((btn) => btn.text().includes('{{model}}'))
    expect(modelItem).toBeTruthy()
    await modelItem!.trigger('click')
    await flushPromises()
    expect(nameInputs()[2]!.element.value).toBe('X-Trace-Id-2')
    expect(valueInputs()[2]!.element.value).toBe('req-{{turn_id}}-end{{model}}')

    // Unfocused ExtraBody variable picker copies to clipboard with a toast.
    await pickers()[1]!.find('button.req-vars-trigger').trigger('click')
    await flushPromises()
    const roleItem = pickerItems(1).find((btn) => btn.text().includes('{{role}}'))
    expect(roleItem).toBeTruthy()
    await roleItem!.trigger('click')
    await flushPromises()
    expect(writeText).toHaveBeenCalledWith('{{role}}')
    expect(toastSuccess).toHaveBeenCalledWith('已复制 {{role}}')

    // ExtraBody variable picker inserts at focused textarea cursor position.
    const textarea = wrapper.find<HTMLTextAreaElement>('textarea.dou-textarea__native')
    const rawJson = textarea.element.value
    const insertAt = rawJson.indexOf('base-') + 'base-'.length
    textarea.element.focus()
    textarea.element.setSelectionRange(insertAt, insertAt)
    await textarea.trigger('focus')
    await textarea.trigger('click')

    await pickers()[1]!.find('button.req-vars-trigger').trigger('click')
    await flushPromises()
    const sessionItem = pickerItems(1).find((btn) => btn.text().includes('{{session_id}}'))
    expect(sessionItem).toBeTruthy()
    await sessionItem!.trigger('click')
    await flushPromises()
    expect(textarea.element.value).toContain('"trace": "base-{{session_id}}"')

    // Listing models on HTTP provider includes draft headers with secret flags.
    const autocomplete = wrapper.findComponent({ name: 'DouAutocomplete' })
    const fetchSuggestions = autocomplete.props('fetch') as (query: string) => Promise<unknown>
    await fetchSuggestions('')
    expect(listModelsSpy).toHaveBeenCalledWith({
      id: 'p-http',
      kind: 'openai-compatible',
      settings: { baseUrl: 'https://api.example.test/v1' },
      headers: [
        { name: 'X-Gateway-Key', value: '', secret: true },
        { name: 'X-Session-Id', value: '{{session_id}}', secret: false },
        { name: 'X-Trace-Id-2', value: 'req-{{turn_id}}-end{{model}}', secret: true },
      ],
    })

    // Saving preserves secret/plain flags and templated extraBody.
    const saveButton = wrapper.findAll('button').find((btn) => btn.text().trim() === '保存')
    expect(saveButton).toBeTruthy()
    await saveButton!.trigger('click')
    await flushPromises()

    expect(saveSpy).toHaveBeenCalledTimes(1)
    expect(saveSpy.mock.calls[0]?.[0]?.providers[0]?.headers).toEqual([
      { name: 'X-Gateway-Key', value: '', secret: true },
      { name: 'X-Session-Id', value: '{{session_id}}', secret: false },
      { name: 'X-Trace-Id-2', value: 'req-{{turn_id}}-end{{model}}', secret: true },
    ])
    expect(saveSpy.mock.calls[0]?.[0]?.providers[0]?.extraBody).toEqual({
      metadata: { trace: 'base-{{session_id}}' },
    })
    toast.closeAll()
  })

  test('omits unlocked empty secret headers from listModels, resets storedSecret on rename, and drops withheld secret headers on kind switch', async () => {
    const initial: ModelSettings = {
      kinds: [openaiKind, anthropicKind],
      providers: [
        {
          id: 'p-http',
          kind: 'openai-compatible',
          name: 'OpenAI 兼容接口',
          settings: { baseUrl: 'https://api.example.test/v1' },
          secretsSet: ['apiKey'],
          headers: ['X-Gateway-Key', 'X-Session-Id'],
          headerItems: [
            { name: 'X-Gateway-Key', value: '', secret: true },
            { name: 'X-Session-Id', value: '{{session_id}}', secret: false },
          ],
          env: [],
          extraBody: {},
          timeoutSeconds: null,
        },
      ],
      models: [{ id: 'm-1', provider: 'p-http', model: 'gpt-5' }],
      roles: {
        thread: { model: 'm-1', effort: null },
        coordinator: { model: null, effort: null },
        triage: { model: null, effort: null },
        research: { model: null, effort: null },
      },
      showCost: false,
    }
    vi.spyOn(api, 'getModelSettings').mockResolvedValue(initial)
    vi.spyOn(api, 'getConcurrency').mockResolvedValue({ slots: 3, reserved: 1 })
    vi.spyOn(api, 'saveConcurrency').mockResolvedValue({ slots: 3, reserved: 1 })
    const listModelsSpy = vi.spyOn(api, 'listModels').mockResolvedValue({ models: [] })

    const wrapper = mount(ModelSettingsDialog, {
      props: { open: true, tab: 'models' },
      attachTo: document.body,
      global: {
        stubs: {
          PluginSettings: true,
          SearchSettings: true,
          WorkSettings: true,
          InputSettings: true,
          McpSettings: true,
          DataTab: true,
          UpdatesSettings: true,
          teleport: true,
        },
      },
    })
    wrappers.push(wrapper)
    await flushPromises()

    const nameInputs = () => wrapper.findAll<HTMLInputElement>('.pairs-name input')
    const valueInputs = () => wrapper.findAll<HTMLInputElement>('.pairs-value input')
    const lockButtons = () => wrapper.findAll('button.pairs-secret')
    const fetchSuggestions = () =>
      (
        wrapper.findComponent({ name: 'DouAutocomplete' }).props('fetch') as (
          query: string,
        ) => Promise<unknown>
      )('')

    // 1. Unlocking a stored secret header without entering a new value omits it from listModels.
    await lockButtons()[0]!.trigger('click')
    await flushPromises()
    expect(nameInputs()[0]!.element.readOnly).toBe(false)
    expect(valueInputs()[0]!.element.placeholder).toBe('值')

    await fetchSuggestions()
    expect(listModelsSpy).toHaveBeenLastCalledWith({
      id: 'p-http',
      kind: 'openai-compatible',
      settings: { baseUrl: 'https://api.example.test/v1' },
      headers: [{ name: 'X-Session-Id', value: '{{session_id}}', secret: false }],
    })

    // 2. Renaming the unlocked stored secret header clears storedSecret even if re-locked.
    await nameInputs()[0]!.setValue('X-Other')
    await flushPromises()
    await lockButtons()[0]!.trigger('click')
    await flushPromises()
    expect(nameInputs()[0]!.element.readOnly).toBe(false)
    expect(valueInputs()[0]!.element.placeholder).toBe('值')

    // Re-locked renamed header with empty value is still omitted from listModels.
    await valueInputs()[1]!.setValue('{{turn_id}}')
    await flushPromises()
    listModelsSpy.mockClear()
    await fetchSuggestions()
    expect(listModelsSpy).toHaveBeenCalledWith({
      id: 'p-http',
      kind: 'openai-compatible',
      settings: { baseUrl: 'https://api.example.test/v1' },
      headers: [{ name: 'X-Session-Id', value: '{{turn_id}}', secret: false }],
    })

    // 3. Reloading with a locked stored secret header and switching kind drops withheld secret headers while keeping plain ones.
    const wrapper2 = mount(ModelSettingsDialog, {
      props: { open: true, tab: 'models' },
      attachTo: document.body,
      global: {
        stubs: {
          PluginSettings: true,
          SearchSettings: true,
          WorkSettings: true,
          InputSettings: true,
          McpSettings: true,
          DataTab: true,
          UpdatesSettings: true,
          teleport: true,
        },
      },
    })
    wrappers.push(wrapper2)
    await flushPromises()

    const kindSelect = wrapper2.findComponent({ name: 'DouSelect' })
    kindSelect.vm.$emit('update:modelValue', 'anthropic')
    await flushPromises()

    const namesAfterSwitch = wrapper2
      .findAll<HTMLInputElement>('.pairs-name input')
      .map((input) => input.element.value)
    expect(namesAfterSwitch).toEqual(['X-Session-Id'])

    listModelsSpy.mockClear()
    const fetch2 = wrapper2.findComponent({ name: 'DouAutocomplete' }).props('fetch') as (
      query: string,
    ) => Promise<unknown>
    await fetch2('')
    expect(listModelsSpy).toHaveBeenLastCalledWith({
      id: 'p-http',
      kind: 'anthropic',
      settings: { baseUrl: 'https://api.example.test/v1' },
      headers: [{ name: 'X-Session-Id', value: '{{session_id}}', secret: false }],
    })
  })

  test('always shows provider name field, shows search only at 5+ providers, and jumps from roles chips', async () => {
    const initial: ModelSettings = {
      kinds: [openaiKind, anthropicKind],
      providers: [1, 2, 3, 4].map((index) => ({
        id: `p-${index}`,
        kind: index % 2 === 0 ? 'anthropic' : 'openai-compatible',
        name: `Provider ${index}`,
        settings: { baseUrl: `https://api-${index}.example.test/v1` },
        secretsSet: ['apiKey'],
        headers: [],
        env: [],
        extraBody: {},
        timeoutSeconds: null,
      })),
      models: [
        { id: 'm-1', provider: 'p-1', model: 'gpt-5', contextTokens: 200000 },
        { id: 'm-2', provider: 'p-2', model: 'claude-sonnet', contextTokens: 200000 },
        { id: 'm-3', provider: 'p-3', model: 'deepseek-r1', contextTokens: 128000 },
        { id: 'm-4', provider: 'p-4', model: 'claude-opus', contextTokens: 200000 },
      ],
      roles: {
        thread: { model: 'm-1', effort: null },
        coordinator: { model: null, effort: null },
        triage: { model: null, effort: null },
        research: { model: null, effort: null },
      },
      showCost: false,
    }
    vi.spyOn(api, 'getModelSettings').mockResolvedValue(initial)
    vi.spyOn(api, 'getConcurrency').mockResolvedValue({ slots: 3, reserved: 0 })

    const wrapper = mount(ModelSettingsDialog, {
      props: { open: true, tab: 'models', layoutMode: 'wide' },
      global: {
        stubs: {
          PluginSettings: true,
          SearchSettings: true,
          WorkSettings: true,
          InputSettings: true,
          NotificationSettings: true,
          McpSettings: true,
          DataTab: true,
          UpdatesSettings: true,
          teleport: true,
        },
      },
    })
    wrappers.push(wrapper)
    await flushPromises()

    // Always displays the provider name input even when a single kind is selected.
    expect(wrapper.find('.model-detail').text()).toContain('名称')
    // Search bar stays hidden below 5 providers.
    expect(wrapper.find('[data-testid="provider-search-input"]').exists()).toBe(false)

    // Adding a 5th provider selects it and reveals the search bar.
    await wrapper.find('[data-testid="add-provider-button"]').trigger('click')
    await flushPromises()
    expect(wrapper.findAll('[data-provider-id]')).toHaveLength(5)
    const searchInput = wrapper.find<HTMLInputElement>('[data-testid="provider-search-input"]')
    expect(searchInput.exists()).toBe(true)

    // Filtering matches by model name as well as provider name.
    await searchInput.setValue('deepseek')
    await flushPromises()
    const filteredItems = wrapper.findAll('[data-provider-id]')
    expect(filteredItems).toHaveLength(1)
    expect(filteredItems[0]!.attributes('data-provider-id')).toBe('p-3')

    // Navigating to Defaults & roles and clicking a configured model shortcut jumps to its provider.
    await searchInput.setValue('')
    await flushPromises()
    await wrapper.find('[data-testid="roles-nav-item"]').trigger('click')
    await flushPromises()
    const shortcut = wrapper
      .findAll('[data-testid="roles-model-shortcut"]')
      .find((item) => item.text().includes('claude-opus'))
    expect(shortcut).toBeTruthy()
    await shortcut!.trigger('click')
    await flushPromises()
    expect(wrapper.find('.provider-title').text()).toBe('Provider 4')
  })

  test('supports quick fetch models button with cache reuse and toast error reporting', async () => {
    const initial = makeModelSettings(true)
    vi.spyOn(api, 'getModelSettings').mockResolvedValue(initial)
    vi.spyOn(api, 'getConcurrency').mockResolvedValue({ slots: 3, reserved: 0 })
    const listModelsSpy = vi.spyOn(api, 'listModels').mockResolvedValueOnce({
      models: [
        { id: 'gpt-5', title: 'GPT-5' },
        { id: 'gpt-5-mini', title: 'GPT-5 Mini' },
      ],
    })
    const toastSuccess = vi.spyOn(toast, 'success')
    const toastDanger = vi.spyOn(toast, 'danger')

    const wrapper = mount(ModelSettingsDialog, {
      props: { open: true, tab: 'models', layoutMode: 'wide' },
      global: {
        stubs: {
          PluginSettings: true,
          SearchSettings: true,
          WorkSettings: true,
          InputSettings: true,
          NotificationSettings: true,
          McpSettings: true,
          DataTab: true,
          UpdatesSettings: true,
          teleport: true,
        },
      },
    })
    wrappers.push(wrapper)
    await flushPromises()

    await wrapper.find('[data-testid="fetch-models-button"]').trigger('click')
    await flushPromises()
    expect(listModelsSpy).toHaveBeenCalledTimes(1)
    expect(toastSuccess).toHaveBeenCalledWith('已拉取 2 个可用模型')

    // Subsequent autocomplete fetch reuses the freshly fetched cache without another RPC.
    const autocomplete = wrapper.findComponent({ name: 'DouAutocomplete' })
    const suggest = autocomplete.props('fetch') as (query: string) => Promise<{ value: string }[]>
    const options = await suggest('mini')
    expect(options).toEqual([{ value: 'gpt-5-mini', description: 'GPT-5 Mini' }])
    expect(listModelsSpy).toHaveBeenCalledTimes(1)

    // Failing fetch reports error via toast.danger and marks provider item in sidebar without inline alert banner.
    listModelsSpy.mockRejectedValueOnce(new Error('HTTP 401 unauthorized'))
    await wrapper.find('[data-testid="fetch-models-button"]').trigger('click')
    await flushPromises()
    expect(toastDanger).toHaveBeenCalledWith(
      'HTTP 401 unauthorized',
      expect.objectContaining({ closable: true }),
    )
    expect(wrapper.find('.model-detail').findComponent({ name: 'DouAlert' }).exists()).toBe(false)
    const oaMenuItem = wrapper
      .findAll('.dou-menu__item')
      .find((item) => item.find('[data-provider-id="p-oa"]').exists())
    expect(oaMenuItem?.text()).toContain('拉取模型失败')
  })

  test('uses list-to-detail drill-down on narrow viewports and auto-selects provider with save problems', async () => {
    const initial = makeModelSettings(true)
    vi.spyOn(api, 'getModelSettings').mockResolvedValue(initial)
    vi.spyOn(api, 'getConcurrency').mockResolvedValue({ slots: 3, reserved: 0 })
    vi.spyOn(api, 'saveConcurrency').mockResolvedValue({ slots: 3, reserved: 0 })
    vi.spyOn(api, 'saveModelSettings').mockResolvedValue({
      ...initial,
      problems: [
        {
          model: 'm-anth',
          provider: 'p-anth',
          problem: { key: 'error.modelCheck', params: { detail: 'HTTP 401' } },
        },
      ],
    })
    const toastDanger = vi.spyOn(toast, 'danger')

    const wrapper = mount(ModelSettingsDialog, {
      attachTo: document.body,
      props: { open: true, tab: 'models', layoutMode: 'narrow' },
      global: {
        stubs: {
          PluginSettings: true,
          SearchSettings: true,
          WorkSettings: true,
          InputSettings: true,
          NotificationSettings: true,
          McpSettings: true,
          DataTab: true,
          UpdatesSettings: true,
          teleport: true,
        },
      },
    })
    wrappers.push(wrapper)
    await flushPromises()

    // Starts on master list in narrow mode.
    expect(wrapper.find('.model-master').isVisible()).toBe(true)
    expect(wrapper.find('.model-detail').isVisible()).toBe(false)

    // Clicking a provider opens detail with DouPageHeader back button.
    await wrapper.find('[data-provider-id="p-oa"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('.model-master').isVisible()).toBe(false)
    expect(wrapper.find('.model-detail').isVisible()).toBe(true)
    const backButton = wrapper.find('.dou-page-header__back')
    expect(backButton.exists()).toBe(true)

    // Clicking back returns to the master list without leaving selected highlight on either menu.
    await backButton.trigger('click')
    await flushPromises()
    expect(wrapper.find('.model-master').isVisible()).toBe(true)
    expect(wrapper.find('.model-detail').isVisible()).toBe(false)
    expect(wrapper.findAll('.dou-menu__item.is-selected')).toHaveLength(0)
    expect(wrapper.findAll('.model-master [aria-current="page"]')).toHaveLength(0)

    // Drilling into roles and returning back also leaves zero selected items across both menus,
    // and re-opening the same provider works cleanly.
    await wrapper.find('[data-testid="roles-nav-item"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('.model-detail').isVisible()).toBe(true)
    await wrapper.find('.dou-page-header__back').trigger('click')
    await flushPromises()
    expect(wrapper.find('.model-master').isVisible()).toBe(true)
    expect(wrapper.findAll('.dou-menu__item.is-selected')).toHaveLength(0)
    expect(wrapper.findAll('.model-master [aria-current="page"]')).toHaveLength(0)

    await wrapper.find('[data-provider-id="p-oa"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('.model-detail').isVisible()).toBe(true)
    expect(wrapper.find('.provider-title').text()).toBe('OpenAI')
    await wrapper.find('.dou-page-header__back').trigger('click')
    await flushPromises()
    expect(wrapper.findAll('.dou-menu__item.is-selected')).toHaveLength(0)

    // Saving when a non-selected provider has a problem opens directly on that provider and pops a danger toast.
    const saveButton = wrapper.findAll('button').find((button) => button.text().trim() === '保存')
    expect(saveButton).toBeTruthy()
    await saveButton!.trigger('click')
    await flushPromises()

    expect(wrapper.find('.model-detail').isVisible()).toBe(true)
    expect(wrapper.find('.provider-title').text()).toBe('Claude')
    expect(wrapper.find('.model-detail').text()).toContain('HTTP 401')
    expect(toastDanger).toHaveBeenCalledWith(
      expect.stringContaining('HTTP 401'),
      expect.objectContaining({ closable: true }),
    )
  })

  test('tracks per-provider fetch loading independently and ignores stale fetch results after edits or close', async () => {
    const initial = makeModelSettings(true)
    vi.spyOn(api, 'getModelSettings').mockResolvedValue(initial)
    vi.spyOn(api, 'getConcurrency').mockResolvedValue({ slots: 3, reserved: 0 })

    const pending = new Map<
      string,
      { resolve: (value: { models: ListedModel[] }) => void; reject: (error: unknown) => void }[]
    >()
    vi.spyOn(api, 'listModels').mockImplementation((input) => {
      return new Promise((resolve, reject) => {
        const queue = pending.get(input.id) ?? []
        queue.push({ resolve, reject })
        pending.set(input.id, queue)
      })
    })
    const toastSuccess = vi.spyOn(toast, 'success')
    const toastDanger = vi.spyOn(toast, 'danger')

    const wrapper = mount(ModelSettingsDialog, {
      props: { open: true, tab: 'models', layoutMode: 'wide' },
      global: {
        stubs: {
          PluginSettings: true,
          SearchSettings: true,
          WorkSettings: true,
          InputSettings: true,
          NotificationSettings: true,
          McpSettings: true,
          DataTab: true,
          UpdatesSettings: true,
          teleport: true,
        },
      },
    })
    wrappers.push(wrapper)
    await flushPromises()

    const fetchButton = () =>
      wrapper
        .findAllComponents({ name: 'DouButton' })
        .find((btn) => btn.attributes('data-testid') === 'fetch-models-button')!

    // Start fetch on p-oa, then switch to p-anth and start a second concurrent fetch.
    await wrapper.find('[data-testid="fetch-models-button"]').trigger('click')
    expect(fetchButton().props('loading')).toBe(true)

    await wrapper.find('[data-provider-id="p-anth"]').trigger('click')
    await flushPromises()
    expect(fetchButton().props('loading')).toBe(false)
    await wrapper.find('[data-testid="fetch-models-button"]').trigger('click')
    expect(fetchButton().props('loading')).toBe(true)

    // Completing p-anth clears only p-anth loading while p-oa stays loading.
    pending
      .get('p-anth')![0]!
      .resolve({ models: [{ id: 'claude-sonnet', title: 'Claude Sonnet' }] })
    await flushPromises()
    expect(fetchButton().props('loading')).toBe(false)
    expect(toastSuccess).toHaveBeenCalledTimes(1)

    await wrapper.find('[data-provider-id="p-oa"]').trigger('click')
    await flushPromises()
    expect(fetchButton().props('loading')).toBe(true)

    // Editing p-oa baseUrl immediately stops loading for the old request key and ignores its stale rejection.
    const baseUrlInput = wrapper
      .findAll<HTMLInputElement>('input')
      .find((input) => input.element.value === 'https://api.openai.com/v1')
    expect(baseUrlInput).toBeTruthy()
    await baseUrlInput!.setValue('https://api.openai.com/v2')
    await flushPromises()
    expect(fetchButton().props('loading')).toBe(false)

    pending.get('p-oa')![0]!.reject(new Error('stale timeout'))
    await flushPromises()
    expect(toastDanger).not.toHaveBeenCalled()
    const oaMenuItem = wrapper
      .findAll('.dou-menu__item')
      .find((item) => item.find('[data-provider-id="p-oa"]').exists())
    expect(oaMenuItem?.text()).not.toContain('拉取模型失败')

    // Starting a fetch and closing the dialog suppresses any late toast.
    await wrapper.find('[data-testid="fetch-models-button"]').trigger('click')
    await wrapper.setProps({ open: false })
    await flushPromises()
    pending.get('p-oa')![1]!.resolve({ models: [{ id: 'gpt-5', title: 'GPT-5' }] })
    await flushPromises()
    expect(toastSuccess).toHaveBeenCalledTimes(1)
  })

  test('refreshes DouAutocomplete candidates on refocus after manual fetch succeeds following an initial failure', async () => {
    const initial = makeModelSettings(true)
    initial.models[0]!.model = ''
    vi.spyOn(api, 'getModelSettings').mockResolvedValue(initial)
    vi.spyOn(api, 'getConcurrency').mockResolvedValue({ slots: 3, reserved: 0 })

    const listModelsSpy = vi
      .spyOn(api, 'listModels')
      .mockRejectedValueOnce(
        new ApiError(502, { key: 'error.modelCheck', params: { detail: 'HTTP 401' } }),
      )
      .mockResolvedValueOnce({
        models: [
          { id: 'gpt-5.1', title: 'GPT-5.1' },
          { id: 'gpt-5.1-mini', title: 'GPT-5.1 Mini' },
        ],
      })

    const wrapper = mount(ModelSettingsDialog, {
      attachTo: document.body,
      props: { open: true, tab: 'models', layoutMode: 'wide' },
      global: {
        stubs: {
          PluginSettings: true,
          SearchSettings: true,
          WorkSettings: true,
          InputSettings: true,
          NotificationSettings: true,
          McpSettings: true,
          DataTab: true,
          UpdatesSettings: true,
          teleport: true,
        },
      },
    })
    wrappers.push(wrapper)
    await flushPromises()

    // First focus fails and caches empty suggestions inside DouAutocomplete for query "".
    const firstInput = wrapper.find<HTMLInputElement>('.settings-model-input input')
    await firstInput.trigger('focus')
    await flushPromises()
    expect(listModelsSpy).toHaveBeenCalledTimes(1)
    await firstInput.trigger('blur')
    await flushPromises()

    // Clicking "拉取模型" refreshes models and remounts DouAutocomplete with fresh cache.
    await wrapper.find('[data-testid="fetch-models-button"]').trigger('click')
    await flushPromises()
    expect(listModelsSpy).toHaveBeenCalledTimes(2)

    // Focusing the model input again without editing text shows the newly fetched models.
    const refreshedInput = wrapper.find<HTMLInputElement>('.settings-model-input input')
    await refreshedInput.trigger('focus')
    await flushPromises()
    expect(listModelsSpy).toHaveBeenCalledTimes(2)
    expect(wrapper.find('.dou-autocomplete__menu').text()).toContain('gpt-5.1')
    expect(wrapper.find('.dou-autocomplete__menu').text()).toContain('gpt-5.1-mini')
  })

  test('keeps role selectors visible with only disabled providers and keeps showCost visible when concurrency is unavailable', async () => {
    const disabledOnly: ModelSettings = {
      kinds: [openaiKind],
      providers: [
        {
          id: 'p-anth',
          kind: 'anthropic',
          name: 'Claude',
          secretsSet: [],
          settings: {},
          headers: [],
          env: [],
          extraBody: {},
          timeoutSeconds: null,
        },
      ],
      models: [
        {
          id: 'm-anth',
          provider: 'p-anth',
          model: 'claude-sonnet',
          contextTokens: 200000,
          price: { currency: 'USD', input: 3, output: 15 },
        },
      ],
      roles: {
        thread: { model: 'm-anth', effort: null },
        coordinator: { model: null, effort: null },
        triage: { model: null, effort: null },
        research: { model: null, effort: null },
      },
      showCost: true,
    }
    vi.spyOn(api, 'getModelSettings').mockResolvedValue(disabledOnly)
    vi.spyOn(api, 'getConcurrency').mockRejectedValue(new Error('concurrency unavailable'))

    // Even if concurrency load fails alongside getModelSettings, test ModelRolesPanel directly via
    // normal load where concurrency resolves to null-like empty state as well as disabled-only providers.
    vi.spyOn(api, 'getConcurrency').mockResolvedValueOnce(
      null as unknown as { slots: number; reserved: number },
    )

    const wrapper = mount(ModelSettingsDialog, {
      props: { open: true, tab: 'models', layoutMode: 'wide' },
      global: {
        stubs: {
          PluginSettings: true,
          SearchSettings: true,
          WorkSettings: true,
          InputSettings: true,
          NotificationSettings: true,
          McpSettings: true,
          DataTab: true,
          UpdatesSettings: true,
          teleport: true,
        },
      },
    })
    wrappers.push(wrapper)
    await flushPromises()

    await wrapper.find('[data-testid="roles-nav-item"]').trigger('click')
    await flushPromises()

    // Role cascaders remain visible because threadOptions includes m-anth, even though overviewModels is empty.
    expect(wrapper.findAllComponents({ name: 'DouCascader' })).toHaveLength(3)
    expect(wrapper.findAll('[data-testid="roles-model-shortcut"]')).toHaveLength(0)
    // Show cost toggle remains visible even when concurrency is null.
    expect(wrapper.find('[role="switch"][aria-label="用量里显示估算花费"]').exists()).toBe(true)
  })

  test('clears providerSearch when jumping from roles, failing extraBody validation, or focusing save problems on a hidden provider', async () => {
    const initial: ModelSettings = {
      kinds: [openaiKind, anthropicKind],
      providers: [1, 2, 3, 4, 5].map((index) => ({
        id: `p-${index}`,
        kind: index % 2 === 0 ? 'anthropic' : 'openai-compatible',
        name: `Provider ${index}`,
        secretsSet: [],
        settings: {},
        headers: [],
        env: [],
        extraBody: index === 4 ? { keep: true } : {},
        timeoutSeconds: null,
      })),
      models: [
        { id: 'm-1', provider: 'p-1', model: 'gpt-5', contextTokens: 200000 },
        { id: 'm-2', provider: 'p-2', model: 'claude-sonnet', contextTokens: 200000 },
        { id: 'm-3', provider: 'p-3', model: 'deepseek-r1', contextTokens: 128000 },
        { id: 'm-4', provider: 'p-4', model: 'claude-opus', contextTokens: 200000 },
        { id: 'm-5', provider: 'p-5', model: 'gemini-pro', contextTokens: 200000 },
      ],
      roles: {
        thread: { model: 'm-1', effort: null },
        coordinator: { model: null, effort: null },
        triage: { model: null, effort: null },
        research: { model: null, effort: null },
      },
      showCost: false,
    }
    vi.spyOn(api, 'getModelSettings').mockResolvedValue(initial)
    vi.spyOn(api, 'getConcurrency').mockResolvedValue({ slots: 3, reserved: 0 })
    vi.spyOn(api, 'saveConcurrency').mockResolvedValue({ slots: 3, reserved: 0 })
    const saveSpy = vi.spyOn(api, 'saveModelSettings').mockResolvedValue({
      ...initial,
      problems: [
        {
          model: 'm-4',
          provider: 'p-4',
          problem: { key: 'error.modelCheck', params: { detail: 'HTTP 403' } },
        },
      ],
    })
    const toastDanger = vi.spyOn(toast, 'danger')

    const wrapper = mount(ModelSettingsDialog, {
      props: { open: true, tab: 'models', layoutMode: 'wide' },
      global: {
        stubs: {
          PluginSettings: true,
          SearchSettings: true,
          WorkSettings: true,
          InputSettings: true,
          NotificationSettings: true,
          McpSettings: true,
          DataTab: true,
          UpdatesSettings: true,
          teleport: true,
        },
      },
    })
    wrappers.push(wrapper)
    await flushPromises()

    const searchInput = () =>
      wrapper.find<HTMLInputElement>('[data-testid="provider-search-input"]')

    // 1. Filter to deepseek (p-3 only), jump from roles shortcut to p-4 -> clears search.
    await searchInput().setValue('deepseek')
    await flushPromises()
    expect(wrapper.findAll('[data-provider-id]')).toHaveLength(1)

    await wrapper.find('[data-testid="roles-nav-item"]').trigger('click')
    await flushPromises()
    const shortcut = wrapper
      .findAll('[data-testid="roles-model-shortcut"]')
      .find((item) => item.text().includes('claude-opus'))
    await shortcut!.trigger('click')
    await flushPromises()
    expect(wrapper.find('.provider-title').text()).toBe('Provider 4')
    expect(wrapper.findAll('[data-provider-id]')).toHaveLength(5)

    // 2. Break p-4 extraBody JSON, switch to p-3 with filter active, save -> focuses p-4 and clears search.
    const textarea = wrapper.find<HTMLTextAreaElement>('textarea')
    await textarea.setValue('{invalid')
    await flushPromises()
    await searchInput().setValue('deepseek')
    await flushPromises()
    await wrapper.find('[data-provider-id="p-3"]').trigger('click')
    await flushPromises()
    expect(wrapper.findAll('[data-provider-id]')).toHaveLength(1)

    const saveButton = () =>
      wrapper.findAll('button').find((button) => button.text().trim() === '保存')!
    await saveButton().trigger('click')
    await flushPromises()
    expect(saveSpy).not.toHaveBeenCalled()
    expect(toastDanger).toHaveBeenCalled()
    expect(wrapper.find('.provider-title').text()).toBe('Provider 4')
    expect(wrapper.findAll('[data-provider-id]')).toHaveLength(5)

    // 3. Fix p-4 extraBody JSON, filter out p-4, save returning problem on p-4 -> focuses p-4 and clears search.
    await wrapper.find<HTMLTextAreaElement>('textarea').setValue('{"keep": true}')
    await flushPromises()
    await searchInput().setValue('deepseek')
    await flushPromises()
    await wrapper.find('[data-provider-id="p-3"]').trigger('click')
    await flushPromises()
    expect(wrapper.findAll('[data-provider-id]')).toHaveLength(1)

    await saveButton().trigger('click')
    await flushPromises()
    expect(saveSpy).toHaveBeenCalledTimes(1)
    expect(wrapper.find('.provider-title').text()).toBe('Provider 4')
    expect(wrapper.findAll('[data-provider-id]')).toHaveLength(5)
  })

  test('keeps DouAutocomplete suggest bound to its provider when selection switches to another provider or roles', async () => {
    const initial = makeModelSettings(true)
    vi.spyOn(api, 'getModelSettings').mockResolvedValue(initial)
    vi.spyOn(api, 'getConcurrency').mockResolvedValue({ slots: 3, reserved: 0 })
    const listModelsSpy = vi.spyOn(api, 'listModels').mockResolvedValue({ models: [] })

    const wrapper = mount(ModelSettingsDialog, {
      props: { open: true, tab: 'models', layoutMode: 'wide' },
      global: {
        stubs: {
          PluginSettings: true,
          SearchSettings: true,
          WorkSettings: true,
          InputSettings: true,
          NotificationSettings: true,
          McpSettings: true,
          DataTab: true,
          UpdatesSettings: true,
          teleport: true,
        },
      },
    })
    wrappers.push(wrapper)
    await flushPromises()

    const oaFetch = wrapper.findComponent({ name: 'DouAutocomplete' }).props('fetch') as (
      query: string,
    ) => Promise<unknown>

    // Switch to roles (selectedProvider becomes null) and call the previously bound fetch.
    await wrapper.find('[data-testid="roles-nav-item"]').trigger('click')
    await flushPromises()
    await expect(oaFetch('')).resolves.toEqual([])
    expect(listModelsSpy).toHaveBeenLastCalledWith(
      expect.objectContaining({ id: 'p-oa', kind: 'openai-compatible' }),
    )

    // Switch to p-anth and invoke the captured p-oa fetch again — must still target p-oa.
    await wrapper.find('[data-provider-id="p-anth"]').trigger('click')
    await flushPromises()
    await expect(oaFetch('gpt')).resolves.toEqual([])
    expect(listModelsSpy).toHaveBeenLastCalledWith(
      expect.objectContaining({ id: 'p-oa', kind: 'openai-compatible' }),
    )
  })

  test('removing a provider while search is active stays inside filtered results and clears search when no match remains', async () => {
    const sevenProviders: ModelSettings = {
      kinds: [openaiKind],
      providers: Array.from({ length: 7 }, (_, index) => ({
        id: `p-${index + 1}`,
        kind: 'openai-compatible',
        name: index === 2 ? 'Alpha One' : index === 4 ? 'Alpha Two' : `Provider ${index + 1}`,
        secretsSet: [],
        settings: {},
        headers: [],
        env: [],
        extraBody: {},
        timeoutSeconds: null,
      })),
      models: Array.from({ length: 7 }, (_, index) => ({
        id: `m-${index + 1}`,
        provider: `p-${index + 1}`,
        model: `model-${index + 1}`,
      })),
      roles: {
        thread: { model: 'm-1', effort: null },
        coordinator: { model: null, effort: null },
        triage: { model: null, effort: null },
        research: { model: null, effort: null },
      },
      showCost: false,
    }
    vi.spyOn(api, 'getModelSettings').mockResolvedValue(sevenProviders)
    vi.spyOn(api, 'getConcurrency').mockResolvedValue({ slots: 3, reserved: 0 })

    const wrapper = mount(ModelSettingsDialog, {
      props: { open: true, tab: 'models', layoutMode: 'wide' },
      global: {
        stubs: {
          PluginSettings: true,
          SearchSettings: true,
          WorkSettings: true,
          InputSettings: true,
          NotificationSettings: true,
          McpSettings: true,
          DataTab: true,
          UpdatesSettings: true,
          teleport: true,
        },
      },
    })
    wrappers.push(wrapper)
    await flushPromises()

    const searchInput = () =>
      wrapper.find<HTMLInputElement>('[data-testid="provider-search-input"]')
    const removeProviderButton = () =>
      wrapper
        .find('.detail-page-header')
        .findAll('button')
        .find((button) => button.attributes('aria-label') === '删除')!

    // Filter to [p-3 (Alpha One), p-5 (Alpha Two)] while p-4 is hidden.
    await searchInput().setValue('Alpha')
    await flushPromises()
    expect(
      wrapper.findAll('[data-provider-id]').map((el) => el.attributes('data-provider-id')),
    ).toEqual(['p-3', 'p-5'])

    // Select p-3 and delete it -> should select p-5 (adjacent filtered match), not hidden p-4.
    await wrapper.find('[data-provider-id="p-3"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('.provider-title').text()).toBe('Alpha One')

    await removeProviderButton().trigger('click')
    await flushPromises()
    expect(searchInput().element.value).toBe('Alpha')
    expect(
      wrapper.findAll('[data-provider-id]').map((el) => el.attributes('data-provider-id')),
    ).toEqual(['p-5'])
    expect(wrapper.find('.provider-title').text()).toBe('Alpha Two')
    expect(wrapper.find('.dou-menu__item.is-selected [data-provider-id="p-5"]').exists()).toBe(true)

    // Delete p-5 (the last filtered match, 5 providers still remain so search box stays mounted) ->
    // search clears automatically and selection falls back to adjacent remaining provider p-6.
    await removeProviderButton().trigger('click')
    await flushPromises()
    expect(searchInput().element.value).toBe('')
    expect(wrapper.findAll('[data-provider-id]')).toHaveLength(5)
    expect(wrapper.find('.provider-title').text()).toBe('Provider 6')
    expect(wrapper.find('.dou-menu__item.is-selected [data-provider-id="p-6"]').exists()).toBe(true)
  })

  test('reuses in-flight manual fetch and defers DouAutocomplete remount until blur so active typing is never interrupted', async () => {
    const initial = makeModelSettings(true)
    initial.models[0]!.model = ''
    vi.spyOn(api, 'getModelSettings').mockResolvedValue(initial)
    vi.spyOn(api, 'getConcurrency').mockResolvedValue({ slots: 3, reserved: 0 })

    const deferreds: Array<{
      resolve: (value: { models: Array<{ id: string; title?: string }> }) => void
      reject: (cause: unknown) => void
    }> = []
    const listModelsSpy = vi.spyOn(api, 'listModels').mockImplementation(
      () =>
        new Promise((resolve, reject) => {
          deferreds.push({ resolve, reject })
        }),
    )

    const wrapper = mount(ModelSettingsDialog, {
      attachTo: document.body,
      props: { open: true, tab: 'models', layoutMode: 'wide' },
      global: {
        stubs: {
          PluginSettings: true,
          SearchSettings: true,
          WorkSettings: true,
          InputSettings: true,
          NotificationSettings: true,
          McpSettings: true,
          DataTab: true,
          UpdatesSettings: true,
          teleport: true,
        },
      },
    })
    wrappers.push(wrapper)
    await flushPromises()

    // Click "拉取模型" while request stays in flight.
    await wrapper.find('[data-testid="fetch-models-button"]').trigger('click')
    expect(listModelsSpy).toHaveBeenCalledTimes(1)

    // Focus the model input while the fetch is still pending — reuses the in-flight Promise (no duplicate request).
    const inputWrapper = wrapper.find<HTMLInputElement>('.settings-model-input input')
    const inputEl = inputWrapper.element
    inputEl.focus()
    await inputWrapper.trigger('focus')
    await flushPromises()
    expect(listModelsSpy).toHaveBeenCalledTimes(1)
    expect(document.activeElement).toBe(inputEl)

    // Resolve the fetch while focused — must NOT remount the input or steal focus, and suggestions appear live.
    deferreds[0]!.resolve({
      models: [
        { id: 'gpt-5.4', title: 'GPT-5.4' },
        { id: 'gpt-5.4-mini', title: 'GPT-5.4 Mini' },
      ],
    })
    await flushPromises()
    expect(wrapper.find<HTMLInputElement>('.settings-model-input input').element).toBe(inputEl)
    expect(document.activeElement).toBe(inputEl)
    expect(wrapper.find('.dou-autocomplete__menu').text()).toContain('gpt-5.4')

    // Blur applies the deferred listingKey sync cleanly while unfocused.
    await inputWrapper.trigger('blur')
    await flushPromises()
    const remountedEl = wrapper.find<HTMLInputElement>('.settings-model-input input').element
    expect(remountedEl).not.toBe(inputEl)

    // Now test the failure path while focused: start another fetch, focus while pending, reject ->
    // input stays mounted during typing, then after blur + refocus it retries api.listModels.
    await wrapper.find('[data-testid="fetch-models-button"]').trigger('click')
    expect(listModelsSpy).toHaveBeenCalledTimes(2)
    const secondInput = wrapper.find<HTMLInputElement>('.settings-model-input input')
    const secondEl = secondInput.element
    secondEl.focus()
    await secondInput.trigger('focus')
    await flushPromises()
    expect(listModelsSpy).toHaveBeenCalledTimes(2)

    deferreds[1]!.reject(
      new ApiError(502, { key: 'error.modelCheck', params: { detail: 'HTTP 401' } }),
    )
    await flushPromises()
    expect(wrapper.find<HTMLInputElement>('.settings-model-input input').element).toBe(secondEl)
    expect(document.activeElement).toBe(secondEl)

    await secondInput.trigger('blur')
    await flushPromises()
    const afterFailureBlur = wrapper.find<HTMLInputElement>('.settings-model-input input')
    expect(afterFailureBlur.element).not.toBe(secondEl)
    await afterFailureBlur.trigger('focus')
    await flushPromises()
    expect(listModelsSpy).toHaveBeenCalledTimes(3)
    deferreds[2]!.resolve({ models: [{ id: 'gpt-5.4', title: 'GPT-5.4' }] })
    await flushPromises()
  })
})
