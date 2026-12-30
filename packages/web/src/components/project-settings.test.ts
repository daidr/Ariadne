// @vitest-environment happy-dom
import { readFileSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { defineComponent, h, ref } from 'vue'
import { api, type ProjectDetail, type ProjectSettingsView } from '../api'
import { locale } from '../i18n'
import { state } from '../store'
import ProjectSettingsDialog from './ProjectSettings.vue'

const wrappers: VueWrapper[] = []

function makeProjectSettingsView(): ProjectSettingsView {
  return {
    settings: {
      instructions: '',
      delivery: { mode: 'merge', instructions: '' },
      tools: [],
      workspace: {
        retention: 'auto',
        setup: '',
        check: '',
        auto: { setup: true, check: true },
        shell: 'auto',
        branchPrefix: '',
      },
      routines: [],
      review: { enabled: false },
      autopilot: { enabled: false, method: 'squash' },
      models: {
        thread: { model: null, effort: null },
        coordinator: { model: null, effort: null },
        research: { model: null, effort: null },
      },
    },
    detected: { setup: null, check: null },
    env: [],
    tools: ['fetch', 'search', 'commands', 'issueWrites'],
    hostedMerge: false,
  }
}

function makeProjectDetail(): ProjectDetail {
  const view = makeProjectSettingsView()
  return {
    project: {
      id: 'prj_test',
      name: '示例项目',
      unnamed: false,
      coordinatorId: 'thr_coord',
      createdAt: 1,
      updatedAt: 1,
      needsMe: 0,
      source: null,
      references: [],
      slots: null,
      mcp: [],
      settings: view.settings,
      detected: view.detected,
      autopilotPaused: false,
      usage: {
        input: 0,
        output: 0,
        cached: 0,
        cacheWrite: 0,
        reasoning: 0,
        cost: { USD: 0, CNY: 0 },
      },
    },
    threads: [],
    needsMe: [],
    hasTracker: false,
  }
}

beforeEach(() => {
  locale.value = 'zh-CN'
  state.detail = makeProjectDetail()
  state.currentId = state.detail.project.id
  state.projectSettingsOpen = false
  state.projectSettingsTab = 'source'
})

afterEach(() => {
  state.projectSettingsOpen = false
  state.detail = null
  state.currentId = null
  wrappers.splice(0).forEach((wrapper) => wrapper.unmount())
  vi.restoreAllMocks()
})

describe('ProjectSettings', () => {
  test.each(['none', 'normal', 'compact'])(
    'keeps the fullscreen close action in the dialog with %s Duo rail',
    async (railMode) => {
      vi.spyOn(api, 'getProjectSettings').mockResolvedValue(makeProjectSettingsView())
      vi.spyOn(api, 'getMcpSettings').mockResolvedValue({ servers: [], status: [] })
      vi.spyOn(api, 'getConcurrency').mockResolvedValue({ slots: 3, reserved: 0 })
      const sheet = document.createElement('style')
      const css = readFileSync(
        resolve(dirname(fileURLToPath(import.meta.url)), '../pwa.css'),
        'utf8',
      )
      const right = railMode === 'none' ? '0px' : '84px'
      sheet.textContent = `${css}
        :root { --ariadne-safe-bottom: 34px; --ariadne-safe-right: ${right}; }
        .project-settings-dialog-fullscreen { --dou-dialog-padding: 16px; }`
      const rail = document.createElement('aside')
      rail.setAttribute('data-duo-safe-rail', '')
      rail.classList.toggle('is-compact-height', railMode === 'compact')
      if (railMode !== 'none') document.body.append(rail)
      document.head.append(sheet)
      try {
        state.projectSettingsOpen = true
        wrappers.push(
          mount(ProjectSettingsDialog, {
            props: { layoutMode: 'narrow', duoRailVisible: railMode !== 'none' },
            global: {
              stubs: {
                FileSourcesForm: true,
                SourceNotes: true,
                MemoryList: true,
                ProjectUsage: true,
                SecretPairs: true,
              },
            },
          }),
        )
        await flushPromises()
        const dialog = document.body.querySelector('.project-settings-dialog-fullscreen')!
        const footer = getComputedStyle(dialog.querySelector('.dou-dialog__footer')!)
        expect(footer.paddingBottom).toBe('calc(12px + 34px)')
        expect(footer.paddingRight).toBe(`calc(16px + ${right})`)
        const close = dialog.querySelector<HTMLButtonElement>('.dou-dialog__close')!
        const style = getComputedStyle(close)
        expect(style.position === 'fixed').toBe(railMode !== 'none')
        if (railMode !== 'none') expect(style.width).toBe('48px')
        if (railMode === 'compact') expect(style.bottom).toBe('auto')
        state.projectSettingsTab = 'usage'
        await flushPromises()
        if (railMode === 'none') {
          expect(dialog.querySelector('.dou-dialog__footer')?.textContent?.trim()).toBe('关闭')
        } else {
          expect(dialog.querySelector('.dou-dialog__footer')).toBeNull()
          expect(getComputedStyle(dialog.querySelector('.dou-dialog__body')!).marginBottom).toBe(
            '34px',
          )
        }
        close.click()
        await flushPromises()
        expect(state.projectSettingsOpen).toBe(false)
      } finally {
        sheet.remove()
        rail.remove()
      }
    },
  )

  test('renders icons for every tab and adapts dialog fullscreen and tab placement by layoutMode', async () => {
    const view = makeProjectSettingsView()
    view.settings.routines = [
      {
        id: 'rtn_1',
        prompt: '每天整理新 issue',
        days: [1, 2, 3, 4, 5],
        time: '09:00',
        enabled: true,
      },
    ]
    vi.spyOn(api, 'getProjectSettings').mockResolvedValue(view)
    vi.spyOn(api, 'getMcpSettings').mockResolvedValue({ servers: [], status: [] })
    vi.spyOn(api, 'getConcurrency').mockResolvedValue({ slots: 3, reserved: 0 })

    const wrapper = mount(ProjectSettingsDialog, {
      props: { layoutMode: 'wide' },
      global: {
        stubs: {
          FileSourcesForm: true,
          SourceNotes: true,
          MemoryList: true,
          ProjectUsage: true,
          SecretPairs: true,
          teleport: true,
        },
      },
    })
    wrappers.push(wrapper)

    state.projectSettingsOpen = true
    await flushPromises()

    const tabs = wrapper.findAll('[role="tab"]')
    expect(tabs).toHaveLength(6)
    for (const tab of tabs) {
      expect(tab.find('.dou-tabs__icon').exists()).toBe(true)
    }

    const dialog = () => wrapper.findComponent({ name: 'DouDialog' })
    const tabBar = () => wrapper.findComponent({ name: 'DouTabs' })

    expect(dialog().props('fullscreen')).toBe(false)
    expect(tabBar().props('placement')).toBe('start')
    expect(tabBar().props('height')).toBe(560)

    await wrapper.setProps({ layoutMode: 'medium' })
    await flushPromises()
    expect(dialog().props('fullscreen')).toBe(true)
    expect(tabBar().props('placement')).toBe('start')
    expect(tabBar().props('height')).toBe('100%')

    const scopeId = wrapper
      .find('.project-settings-body')
      .element.getAttributeNames()
      .find((name) => name.startsWith('data-v-'))
    expect(scopeId).toBeTruthy()
    const dialogPanel = wrapper.find('[role="dialog"]')
    expect(dialogPanel.exists()).toBe(true)
    expect(dialogPanel.attributes(scopeId!)).toBe('')

    await wrapper.setProps({ layoutMode: 'narrow' })
    await flushPromises()
    expect(dialog().props('fullscreen')).toBe(true)
    expect(tabBar().props('placement')).toBe('top')
    expect(tabBar().props('height')).toBe('100%')

    state.projectSettingsTab = 'autopilot'
    await flushPromises()
    expect(wrapper.text()).not.toContain('每个讨论串最多用')
    expect(wrapper.text()).not.toContain('整个项目最多用')

    const routineTimePicker = wrapper.find('.project-routine-time.dou-picker')
    expect(routineTimePicker.exists()).toBe(true)
    expect(routineTimePicker.attributes(scopeId!)).toBe('')
  })

  test('loads settings immediately when mounted with projectSettingsOpen already true', async () => {
    const getProjectSettings = vi
      .spyOn(api, 'getProjectSettings')
      .mockResolvedValue(makeProjectSettingsView())
    vi.spyOn(api, 'getMcpSettings').mockResolvedValue({ servers: [], status: [] })
    vi.spyOn(api, 'getConcurrency').mockResolvedValue({ slots: 3, reserved: 0 })

    state.projectSettingsOpen = true

    const wrapper = mount(ProjectSettingsDialog, {
      props: { layoutMode: 'wide' },
      global: {
        stubs: {
          FileSourcesForm: true,
          SourceNotes: true,
          MemoryList: true,
          ProjectUsage: true,
          SecretPairs: true,
          teleport: true,
        },
      },
    })
    wrappers.push(wrapper)

    await flushPromises()

    expect(getProjectSettings).toHaveBeenCalledTimes(1)
    expect(getProjectSettings).toHaveBeenCalledWith('prj_test')
    expect(wrapper.findAll('[role="tab"]')).toHaveLength(6)
  })

  test.each(['load', 'save'])(
    'switching projects discards a late %s from the previous settings dialog',
    async (phase) => {
      const first = makeProjectSettingsView()
      first.settings.instructions = 'only for A'
      state.detail!.project.mcp = ['a-only']
      const second = makeProjectSettingsView()
      second.settings.instructions = 'only for B'
      const pending = Promise.withResolvers<ProjectSettingsView>()
      const sourceSave = Promise.withResolvers<boolean>()
      const save = vi.fn(() => sourceSave.promise)
      const get = vi
        .spyOn(api, 'getProjectSettings')
        .mockReturnValueOnce(pending.promise)
        .mockResolvedValue(second)
      vi.spyOn(api, 'getMcpSettings').mockResolvedValue({ servers: [], status: [] })
      vi.spyOn(api, 'getConcurrency').mockResolvedValue({ slots: 3, reserved: 0 })
      const update = vi
        .spyOn(api, 'updateProject')
        .mockResolvedValue({ ...second, project: state.detail!.project })
      const source = defineComponent({
        name: 'FileSourcesForm',
        setup() {
          return { save, dirty: false }
        },
        render() {
          return h('div')
        },
      })
      state.projectSettingsOpen = true
      const wrapper = mount(ProjectSettingsDialog, {
        props: { layoutMode: 'wide' },
        global: {
          stubs: {
            FileSourcesForm: source,
            SourceNotes: true,
            MemoryList: true,
            ProjectUsage: true,
            SecretPairs: true,
            teleport: true,
          },
        },
      })
      wrappers.push(wrapper)
      if (phase === 'save') {
        pending.resolve(first)
        await flushPromises()
        const button = wrapper.findAll('button').find((btn) => btn.text().trim() === '保存')
        await button!.trigger('click')
        expect(save).toHaveBeenCalledOnce()
      }
      const b = makeProjectDetail()
      b.project.id = 'prj_b'
      b.project.name = 'B'
      b.project.mcp = ['b-only']
      // The dialog can close and reopen in the same Vue tick on navigation.
      state.projectSettingsOpen = false
      state.detail = b
      state.currentId = b.project.id
      state.projectSettingsTab = 'instructions'
      state.projectSettingsOpen = true
      await flushPromises()
      if (phase === 'load') pending.resolve(first)
      else sourceSave.resolve(true)
      await flushPromises()
      expect(update).not.toHaveBeenCalled()
      expect(get).toHaveBeenLastCalledWith('prj_b')
      expect(state.projectSettingsOpen).toBe(true)
      expect(wrapper.findAll('textarea').map((x) => x.element.value)).toContain('only for B')
      expect(wrapper.findAll('textarea').map((x) => x.element.value)).not.toContain('only for A')
    },
  )

  test('tracks FileSourcesForm dirty state on usage tab and across close/reopen', async () => {
    const getProjectSettings = vi
      .spyOn(api, 'getProjectSettings')
      .mockResolvedValue(makeProjectSettingsView())
    vi.spyOn(api, 'getMcpSettings').mockResolvedValue({ servers: [], status: [] })
    vi.spyOn(api, 'getConcurrency').mockResolvedValue({ slots: 3, reserved: 0 })

    const FileSourcesStub = defineComponent({
      name: 'FileSourcesForm',
      setup() {
        const dirty = ref(false)
        return { dirty, ready: true, save: async () => true }
      },
      render() {
        return h('div', { class: 'sources-stub' })
      },
    })

    const wrapper = mount(ProjectSettingsDialog, {
      props: { layoutMode: 'wide' },
      global: {
        stubs: {
          FileSourcesForm: FileSourcesStub,
          SourceNotes: true,
          MemoryList: true,
          ProjectUsage: true,
          SecretPairs: true,
        },
      },
    })
    wrappers.push(wrapper)

    state.projectSettingsOpen = true
    await flushPromises()
    expect(getProjectSettings).toHaveBeenCalledTimes(1)

    // Real Teleport preserves parent scopeId and reactive dialog classes on the panel.
    const bodyEl = document.body.querySelector('.project-settings-body')
    const scopeId = bodyEl?.getAttributeNames().find((name) => name.startsWith('data-v-'))
    const dialogPanel = document.body.querySelector('[role="dialog"]')
    expect(scopeId).toBeTruthy()
    expect(dialogPanel?.getAttribute(scopeId!)).toBe('')
    await wrapper.setProps({ layoutMode: 'medium' })
    await flushPromises()
    expect(dialogPanel?.classList.contains('project-settings-dialog-fullscreen')).toBe(true)
    expect(dialogPanel?.classList.contains('project-settings-dialog-narrow')).toBe(false)
    await wrapper.setProps({ layoutMode: 'narrow' })
    await flushPromises()
    expect(dialogPanel?.classList.contains('project-settings-dialog-fullscreen')).toBe(true)
    expect(dialogPanel?.classList.contains('project-settings-dialog-narrow')).toBe(true)
    await wrapper.setProps({ layoutMode: 'wide' })
    await flushPromises()

    // Clean usage tab hides Save and only shows Close.
    state.projectSettingsTab = 'usage'
    await flushPromises()
    expect(
      Array.from(document.body.querySelectorAll('button')).some(
        (b) => b.textContent?.trim() === '保存',
      ),
    ).toBe(false)

    // Dirty FileSourcesForm keeps Save visible on usage tab and preserves form across close/reopen.
    ;(wrapper.findComponent(FileSourcesStub).vm as unknown as { dirty: boolean }).dirty = true
    await flushPromises()
    expect(
      Array.from(document.body.querySelectorAll('button')).some(
        (b) => b.textContent?.trim() === '保存',
      ),
    ).toBe(true)

    state.projectSettingsOpen = false
    await flushPromises()
    expect(wrapper.findComponent(FileSourcesStub).exists()).toBe(true)

    state.projectSettingsOpen = true
    await flushPromises()
    expect(getProjectSettings).toHaveBeenCalledTimes(1)
  })

  test('edits and saves per-project thread, coordinator, and research model overrides', async () => {
    const view = makeProjectSettingsView()
    vi.spyOn(api, 'getProjectSettings').mockResolvedValue(view)
    vi.spyOn(api, 'getMcpSettings').mockResolvedValue({ servers: [], status: [] })
    vi.spyOn(api, 'getConcurrency').mockResolvedValue({ slots: 3, reserved: 0 })
    const updateSpy = vi.spyOn(api, 'updateProject').mockResolvedValue({
      project: state.detail!.project,
      ...view,
    })
    vi.spyOn(api, 'getProject').mockResolvedValue({
      ...state.detail!,
      sync: { cursor: 'c1', partial: false },
    })
    const getConvSpy = vi.spyOn(api, 'getConversation').mockResolvedValue({
      conversation: {
        id: 'thr_coord',
        projectId: 'prj_test',
        role: 'coordinator',
        pendingSeq: 0,
        turn: null,
        lastOutcome: null,
        lastError: null,
        usage: state.detail!.project.usage,
        contextTokens: 0,
        compactions: 0,
        wait: null,
      },
      messages: [],
      notices: [],
      more: false,
      lastSeq: 0,
      todo: { conversationId: 'thr_coord', items: [], updatedAt: 0 },
      model: { id: 'm-global', contextTokens: 128000, compactAt: 96000, effort: 'low' },
    })

    state.currentId = 'prj_test'
    state.models = [
      { id: 'm-global', label: 'OpenAI / gpt-5', efforts: ['low', 'medium', 'high'] },
      { id: 'm-special', label: 'Claude Code / opus', efforts: ['low', 'medium', 'high', 'max'] },
    ]
    state.threadDefault = 'm-global'
    state.threadDefaultEffort = 'high'
    state.globalRoles = {
      thread: { model: 'm-global', effort: 'high' },
      coordinator: { model: null, effort: null },
      triage: { model: null, effort: null },
      research: { model: null, effort: null },
    }
    state.projectSettingsTab = 'models'

    const wrapper = mount(ProjectSettingsDialog, {
      props: { layoutMode: 'wide' },
      global: {
        stubs: {
          FileSourcesForm: true,
          SourceNotes: true,
          MemoryList: true,
          ProjectUsage: true,
          SecretPairs: true,
          teleport: true,
        },
      },
    })
    wrappers.push(wrapper)

    state.projectSettingsOpen = true
    await flushPromises()

    const cascaders = wrapper.findAllComponents({ name: 'DouCascader' })
    expect(cascaders).toHaveLength(3)

    // Initially all three roles show dynamic global inheritance previews.
    expect(cascaders[0]!.props('options')[0].label).toBe('跟随全局（OpenAI / gpt-5 / 高）')
    expect(cascaders[1]!.props('options')[0].label).toBe('跟随全局（OpenAI / gpt-5 / 低）')
    expect(cascaders[2]!.props('options')[0].label).toBe('跟随全局（和提问的一方相同）')

    // Overriding thread model immediately updates coordinator's inherited preview.
    await cascaders[0]!.vm.$emit('update:modelValue', ['m-special', 'medium'])
    await flushPromises()
    expect(cascaders[1]!.props('options')[0].label).toBe('跟随全局（Claude Code / opus / 低）')

    // Override coordinator and research as well, then save.
    await cascaders[1]!.vm.$emit('update:modelValue', ['m-global', 'low'])
    await cascaders[2]!.vm.$emit('update:modelValue', ['m-special', ''])
    await flushPromises()

    const saveButton = wrapper.findAll('button').find((btn) => btn.text().trim() === '保存')
    expect(saveButton).toBeTruthy()
    await saveButton!.trigger('click')
    await flushPromises()

    expect(updateSpy).toHaveBeenCalledTimes(1)
    expect(updateSpy.mock.calls[0]?.[1]?.settings?.models).toEqual({
      thread: { model: 'm-special', effort: 'medium' },
      coordinator: { model: 'm-global', effort: 'low' },
      research: { model: 'm-special', effort: null },
    })
    expect(getConvSpy).toHaveBeenCalledWith('thr_coord', expect.any(Object))

    // Cleanup shared model state for subsequent tests.
    state.currentId = null
    state.models = []
    state.threadDefault = null
    state.threadDefaultEffort = null
    state.globalRoles = null
  })
})
