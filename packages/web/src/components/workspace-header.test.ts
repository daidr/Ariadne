// @vitest-environment happy-dom
import type { ProjectView } from '@ariadne/core'
import { LayersIcon, PanelRightIcon } from '@dou-ui/icons'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { DouConfigProvider } from 'dou-ui'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { computed, defineComponent, h, nextTick, ref } from 'vue'
import App from '../App.vue'
import { api, type UpdateStatus } from '../api'
import { douLocale, locale } from '../i18n'
import * as pwa from '../pwa'
import { applyUpdateStatus, state } from '../store'
import * as workspaceLayout from '../workspace-layout'
import type { WorkspaceLayoutMode } from '../workspace-layout'
import * as workspaceRouting from '../workspace-routing'
import WorkspaceHeader from './WorkspaceHeader.vue'

type ProjectResponse = Awaited<ReturnType<typeof api.getProject>>

function makeProjectSummary(id: string, name: string, needsMe = 0): ProjectView {
  return {
    id,
    name,
    coordinatorId: `crd_${id}`,
    needsMe,
    runningTurns: 0,
    hasWork: false,
    updatedAt: Date.now(),
  } as unknown as ProjectView
}

function makeProjectDetail(id: string, name: string): ProjectResponse {
  return {
    project: {
      id,
      name,
      coordinatorId: `crd_${id}`,
      source: null,
      fileSources: [],
      references: [],
      mcp: [],
      settings: {
        autopilot: { enabled: false },
      },
    },
    threads: [],
    needsMe: [],
    hasTracker: false,
    sync: { lastSeq: 0, cursor: '' },
  } as unknown as ProjectResponse
}

function visiblePopovers() {
  return [...document.querySelectorAll<HTMLElement>('.dou-popover')].filter(
    (el) => el.style.display !== 'none',
  )
}

function visibleDropdowns() {
  return [...document.querySelectorAll<HTMLElement>('.dou-dropdown')].filter(
    (el) => el.style.display !== 'none',
  )
}

const wrappers: VueWrapper[] = []

function mountHeader(
  options: {
    layoutMode?: WorkspaceLayoutMode
    projectsCollapsed?: boolean
    sideCollapsed?: boolean
    unauthorized?: boolean
  } = {},
) {
  const layoutMode = ref<WorkspaceLayoutMode>(options.layoutMode ?? 'medium')
  const projectsCollapsed = ref(options.projectsCollapsed ?? false)
  const sideCollapsed = ref(options.sideCollapsed ?? false)
  const unauthorized = ref(options.unauthorized ?? false)
  const projectsPopoverOpen = ref(false)
  const onToggleSide = vi.fn(() => {
    sideCollapsed.value = !sideCollapsed.value
  })
  const onToggleProjects = vi.fn(() => {
    projectsCollapsed.value = !projectsCollapsed.value
  })
  const onOpenSettings = vi.fn()

  const Host = defineComponent({
    setup() {
      return () =>
        h(DouConfigProvider, { locale: douLocale.value }, () =>
          h(WorkspaceHeader, {
            layoutMode: layoutMode.value,
            projectsCollapsed: projectsCollapsed.value,
            sideCollapsed: sideCollapsed.value,
            unauthorized: unauthorized.value,
            projectsPopoverOpen: projectsPopoverOpen.value,
            'onUpdate:projectsPopoverOpen': (value: boolean) => {
              projectsPopoverOpen.value = value
            },
            onToggleSide,
            onToggleProjects,
            onOpenSettings,
          }),
        )
    },
  })

  const wrapper = mount(Host, { attachTo: document.body })
  wrappers.push(wrapper)
  return {
    wrapper,
    layoutMode,
    projectsCollapsed,
    sideCollapsed,
    unauthorized,
    projectsPopoverOpen,
    onToggleSide,
    onToggleProjects,
    onOpenSettings,
  }
}

describe('WorkspaceHeader', () => {
  let getProjectActivity: ReturnType<typeof vi.spyOn>
  let getProject: ReturnType<typeof vi.spyOn>

  beforeEach(() => {
    vi.useFakeTimers()
    locale.value = 'zh-CN'
    state.projects = [
      makeProjectSummary('prj_1', 'Ariadne', 0),
      makeProjectSummary('prj_2', 'Sandbox', 2),
    ]
    state.currentId = 'prj_1'
    state.detail = makeProjectDetail('prj_1', 'Ariadne')
    state.starting = false
    state.planWide = false
    state.workspaceLevel = 'coordinator'
    state.main = { kind: 'conversation' }
    state.updateStatus = null

    vi.spyOn(api, 'sourceKinds').mockResolvedValue({ kinds: [] })
    getProjectActivity = vi.spyOn(api, 'getProjectActivity').mockResolvedValue({
      coordinator: { status: 'idle' },
      threads: [],
    })
    getProject = vi
      .spyOn(api, 'getProject')
      .mockImplementation(async (id) =>
        makeProjectDetail(id, id === 'prj_2' ? 'Sandbox' : 'Ariadne'),
      )
    vi.spyOn(api, 'getConversation').mockResolvedValue({
      conversation: null,
      messages: [],
      more: false,
      model: null,
    } as unknown as Awaited<ReturnType<typeof api.getConversation>>)
    vi.spyOn(api, 'getPlan').mockResolvedValue({ nodes: [], edges: [] } as unknown as Awaited<
      ReturnType<typeof api.getPlan>
    >)
    vi.spyOn(api, 'listArtifacts').mockResolvedValue({ artifacts: [] } as unknown as Awaited<
      ReturnType<typeof api.listArtifacts>
    >)
    vi.spyOn(api, 'listMemories').mockResolvedValue({ memories: [] } as unknown as Awaited<
      ReturnType<typeof api.listMemories>
    >)
  })

  afterEach(() => {
    while (wrappers.length) wrappers.pop()?.unmount()
    state.searchOpen = false
    document.body.innerHTML = ''
    vi.restoreAllMocks()
    vi.useRealTimers()
  })

  test('keeps the search query and results when folding a split workspace onto the side pane', async () => {
    vi.spyOn(workspaceRouting, 'useWorkspaceRouting').mockImplementation(() => {})
    const mode = ref<WorkspaceLayoutMode>('medium')
    vi.spyOn(workspaceLayout, 'resolveWorkspaceLayout').mockImplementation(() => mode.value)
    const usePwaEnvironment = pwa.usePwaEnvironment
    vi.spyOn(pwa, 'usePwaEnvironment').mockImplementation(() => ({
      ...usePwaEnvironment(),
      standalone: computed(() => true),
    }))
    const search = vi.spyOn(api, 'search').mockResolvedValue({
      terms: ['部署'],
      threads: [],
      artifacts: [],
      messages: [
        {
          kind: 'message',
          id: 'm1',
          conversationId: 'crd_prj_1',
          where: null,
          snippet: '部署时间',
          at: 1000,
          projectId: 'prj_1',
          projectName: 'Ariadne',
        },
      ],
    })
    state.workspaceLevel = 'side'
    const wrapper = mount(App, {
      global: { stubs: { ConversationPanel: true, SideLayout: true, FullView: true } },
    })
    wrappers.push(wrapper)
    await wrapper.get('.is-floating button[aria-label="搜索"]').trigger('click')
    const input = document.querySelector<HTMLInputElement>('.dou-command-dialog input')!
    input.value = '部署'
    input.dispatchEvent(new Event('input', { bubbles: true }))
    await nextTick()
    await vi.advanceTimersByTimeAsync(250)
    expect(document.body.textContent).toContain('部署时间')

    mode.value = 'narrow'
    await nextTick()
    expect(wrapper.find('.is-floating').exists()).toBe(false)
    expect(state.searchOpen).toBe(true)
    expect(document.querySelector('.dou-command-dialog input')).toBe(input)
    expect(input.value).toBe('部署')
    expect(document.body.textContent).toContain('部署时间')
    expect(search).toHaveBeenCalledTimes(1)
  })

  test('hands narrow Back navigation to the mounted Duo rail and restores it when the rail closes', async () => {
    vi.spyOn(workspaceRouting, 'useWorkspaceRouting').mockImplementation(() => {})
    vi.spyOn(workspaceLayout, 'resolveWorkspaceLayout').mockReturnValue('narrow')
    const active = ref(false)
    const usePwaEnvironment = pwa.usePwaEnvironment
    vi.spyOn(pwa, 'usePwaEnvironment').mockImplementation(() => ({
      ...usePwaEnvironment(),
      duoRail: computed(() => ({ active: active.value, compactHeight: false })),
    }))
    state.projects[0]!.name = 'Mobile'
    const wrapper = mount(App, {
      global: { stubs: { ConversationPanel: true, SideLayout: true, FullView: true } },
    })
    wrappers.push(wrapper)
    const headerBack = () => wrapper.find('.header-brand .header-navigation')
    expect(headerBack().attributes('aria-label')).toBe('返回项目列表')
    expect(wrapper.find('.header-logo').exists()).toBe(false)
    expect(wrapper.get('.header-title').text()).toBe('Mobile')
    const panel = wrapper.get('.header-actions [aria-label="打开项目面板"]')
    expect(panel.findComponent(LayersIcon).exists()).toBe(true)
    expect(wrapper.find('button[aria-label="设置"]').exists()).toBe(false)
    await wrapper.get('[data-logo-menu-trigger]').trigger('click')
    await flushPromises()
    expect(visibleDropdowns()[0]?.textContent).toContain('项目设置')
    expect(visibleDropdowns()[0]?.textContent).toContain('用量分析')
    expect(wrapper.find('.workspace-header-rail').exists()).toBe(false)

    active.value = true
    await nextTick()
    expect(headerBack().exists()).toBe(true)
    await vi.dynamicImportSettled()
    expect(wrapper.find('[data-duo-rail-back]').exists()).toBe(true)
    expect(wrapper.find('.dou-layout-header.workspace-header-rail').exists()).toBe(true)
    expect(headerBack().exists()).toBe(false)
    expect(wrapper.find('.header-actions [aria-label="打开项目面板"]').exists()).toBe(false)
    expect(wrapper.find('[data-logo-menu-trigger]').exists()).toBe(false)
    expect(wrapper.get('.coordinator-pane .is-floating .header-title').text()).toBe('Mobile')
    await wrapper.get('[data-duo-rail-side]').trigger('click')
    expect(wrapper.find('.is-floating').exists()).toBe(false)
    expect(headerBack().exists()).toBe(false)
    expect(wrapper.get('[data-duo-rail-back]').attributes('aria-label')).toBe('返回协调器')

    active.value = false
    await nextTick()
    expect(wrapper.find('[data-duo-safe-rail]').exists()).toBe(false)
    expect(wrapper.find('.workspace-header-rail').exists()).toBe(false)
    expect(headerBack().attributes('aria-label')).toBe('返回协调器')
    await headerBack().trigger('click')
    expect(state.workspaceLevel).toBe('coordinator')
    await headerBack().trigger('click')
    expect(state.workspaceLevel).toBe('projects')
    expect(wrapper.find('.header-logo').exists()).toBe(true)
    expect(wrapper.find('.is-floating').exists()).toBe(false)
  })

  test('opens project list in a popover, switches project, auto-closes and suppresses hover activity', async () => {
    const { wrapper, projectsPopoverOpen } = mountHeader({ layoutMode: 'medium' })

    const trigger = wrapper.find<HTMLButtonElement>('button.header-project-trigger')
    expect(trigger.exists()).toBe(true)
    expect(trigger.text()).toContain('Ariadne')
    expect(trigger.text()).toContain('2')

    await trigger.trigger('click')
    await nextTick()
    expect(projectsPopoverOpen.value).toBe(true)
    expect(visiblePopovers()).toHaveLength(1)

    const target = document.querySelector<HTMLButtonElement>('button[data-project-id="prj_2"]')
    expect(target).not.toBeNull()
    expect(target!.getAttribute('aria-expanded')).toBeNull()

    // Hovering inside the popover must not trigger a nested activity popover.
    target!.dispatchEvent(
      new PointerEvent('pointerenter', { bubbles: false, pointerType: 'mouse' }),
    )
    vi.advanceTimersByTime(600)
    await flushPromises()
    expect(getProjectActivity).not.toHaveBeenCalled()
    expect(visiblePopovers()).toHaveLength(1)

    // Selecting a project switches to it and closes the popover.
    target!.click()
    await nextTick()
    await flushPromises()

    expect(state.currentId).toBe('prj_2')
    expect(getProject).toHaveBeenCalledWith('prj_2', undefined)
    expect(projectsPopoverOpen.value).toBe(false)
    expect(visiblePopovers()).toHaveLength(0)
  })

  test('closes the project popover when starting a new project or leaving medium layout', async () => {
    const { wrapper, layoutMode, projectsPopoverOpen } = mountHeader({ layoutMode: 'medium' })
    const trigger = wrapper.find<HTMLButtonElement>('button.header-project-trigger')

    await trigger.trigger('click')
    await nextTick()
    expect(projectsPopoverOpen.value).toBe(true)

    const newBtn = document.querySelector<HTMLButtonElement>('button[aria-label="新建项目"]')
    expect(newBtn).not.toBeNull()
    newBtn!.click()
    await nextTick()
    expect(state.starting).toBe(true)
    expect(projectsPopoverOpen.value).toBe(false)

    // Reopen popover and resize to wide layout -> popover closes cleanly.
    state.starting = false
    await nextTick()
    await trigger.trigger('click')
    await nextTick()
    expect(projectsPopoverOpen.value).toBe(true)

    layoutMode.value = 'wide'
    await nextTick()
    expect(projectsPopoverOpen.value).toBe(false)
    expect(visiblePopovers()).toHaveLength(0)
    expect(wrapper.find('button.header-project-trigger').exists()).toBe(false)
  })

  test('toggles the side pane in medium mode and updates aria-expanded', async () => {
    const { wrapper, sideCollapsed, onToggleSide } = mountHeader({
      layoutMode: 'medium',
      sideCollapsed: false,
    })

    const sideBtn = wrapper.find<HTMLButtonElement>('button[aria-label="收起项目面板"]')
    expect(sideBtn.findComponent(PanelRightIcon).exists()).toBe(true)
    expect(sideBtn.attributes('aria-expanded')).toBe('true')

    await sideBtn.trigger('click')
    await nextTick()
    expect(onToggleSide).toHaveBeenCalledTimes(1)
    expect(sideCollapsed.value).toBe(true)

    const expandBtn = wrapper.find<HTMLButtonElement>('button[aria-label="展开项目面板"]')
    expect(expandBtn.findComponent(PanelRightIcon).exists()).toBe(true)
    expect(expandBtn.attributes('aria-expanded')).toBe('false')
  })

  test('merges update indicator into settings badge only on narrow project views', async () => {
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
      activeTurns: 2,
      activeBackground: 0,
      downloadPercent: 0,
    }
    applyUpdateStatus(baseUpdate, { trackVersion: false })

    const { wrapper, layoutMode, onOpenSettings } = mountHeader({ layoutMode: 'narrow' })

    // Narrow project inner page: standalone indicator is hidden; settings button shows a primary dot badge.
    expect(wrapper.find('button.update-indicator').exists()).toBe(false)
    const settingsBtn = wrapper.find<HTMLButtonElement>('button[aria-label="设置 · 空闲后重启"]')
    expect(settingsBtn.exists()).toBe(true)
    expect(settingsBtn.find('.dou-badge__mark.is-dot.dou-badge--primary').exists()).toBe(true)

    await settingsBtn.trigger('click')
    expect(onOpenSettings).toHaveBeenCalledTimes(1)

    // Draining switches the settings dot badge to warning tone.
    applyUpdateStatus(
      { ...baseUpdate, restarting: true, restartPhase: 'draining' },
      { trackVersion: false },
    )
    await nextTick()
    const drainingSettingsBtn = wrapper.find<HTMLButtonElement>(
      'button[aria-label="设置 · 排空等待重启"]',
    )
    expect(drainingSettingsBtn.exists()).toBe(true)
    expect(drainingSettingsBtn.find('.dou-badge__mark.is-dot.dou-badge--warning').exists()).toBe(
      true,
    )

    // Narrow project list home: standalone indicator returns with label, settings badge hides.
    state.workspaceLevel = 'projects'
    await nextTick()
    const standaloneOnHome = wrapper.find<HTMLButtonElement>('button.update-indicator')
    expect(standaloneOnHome.exists()).toBe(true)
    expect(standaloneOnHome.text()).toContain('排空等待重启')
    const plainSettingsBtn = wrapper.find<HTMLButtonElement>('button[aria-label="设置"]')
    expect(plainSettingsBtn.exists()).toBe(true)
    expect(plainSettingsBtn.find('.dou-badge__mark').exists()).toBe(false)

    // Wide desktop inside project: standalone indicator is shown and settings badge stays hidden.
    state.workspaceLevel = 'coordinator'
    layoutMode.value = 'wide'
    await nextTick()
    expect(wrapper.find('button.update-indicator').exists()).toBe(true)
    expect(wrapper.find('button[aria-label="设置"] .dou-badge__mark').exists()).toBe(false)

    // Back to narrow project inner page with no pending update/restart: badge disappears.
    layoutMode.value = 'narrow'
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
    await nextTick()
    expect(wrapper.find('button.update-indicator').exists()).toBe(false)
    expect(wrapper.find('button[aria-label="设置"] .dou-badge__mark').exists()).toBe(false)
  })

  test('opens logo menu to navigate to gallery and pulse with active state and no header pulse pill', async () => {
    const { wrapper } = mountHeader({ layoutMode: 'wide' })
    await nextTick()

    expect(wrapper.find('[data-pulse-pill]').exists()).toBe(false)
    const trigger = wrapper.get<HTMLButtonElement>('[data-logo-menu-trigger]')
    expect(trigger.text()).toContain('Ariadne')
    expect(trigger.attributes('aria-haspopup')).toBe('menu')
    expect(trigger.attributes('aria-expanded')).toBe('false')

    await trigger.trigger('click')
    await nextTick()
    expect(trigger.attributes('aria-expanded')).toBe('true')
    expect(visibleDropdowns()).toHaveLength(1)

    const galleryItem = document.querySelector<HTMLElement>('[data-logo-menu-item="gallery"]')
    const pulseItem = document.querySelector<HTMLElement>('[data-logo-menu-item="pulse"]')
    expect(galleryItem).not.toBeNull()
    expect(pulseItem).not.toBeNull()
    expect(galleryItem!.textContent).toContain('产物画廊')
    expect(pulseItem!.textContent).toContain('协作时间线')
    expect(galleryItem!.getAttribute('aria-current')).toBeNull()
    expect(pulseItem!.getAttribute('aria-current')).toBeNull()

    // Choose gallery: navigates to gallery, closes menu, hides vertical project divider.
    galleryItem!.click()
    await nextTick()
    expect(state.main).toEqual({ kind: 'gallery' })
    expect(visibleDropdowns()).toHaveLength(0)
    expect(wrapper.find('.header-actions .dou-divider').exists()).toBe(false)

    // Reopen menu: gallery is marked active.
    await trigger.trigger('click')
    await nextTick()
    const activeGallery = document.querySelector<HTMLElement>('[data-logo-menu-item="gallery"]')!
    const inactivePulse = document.querySelector<HTMLElement>('[data-logo-menu-item="pulse"]')!
    expect(activeGallery.getAttribute('aria-current')).toBe('page')
    expect(activeGallery.classList.contains('logo-menu-item-active')).toBe(true)
    expect(activeGallery.querySelector('.logo-menu-check')).not.toBeNull()
    expect(inactivePulse.getAttribute('aria-current')).toBeNull()

    // Choose pulse: navigates to pulse and closes menu.
    inactivePulse.click()
    await nextTick()
    await flushPromises()
    expect(state.main).toEqual({ kind: 'pulse' })
    expect(visibleDropdowns()).toHaveLength(0)

    // Reopen menu: pulse is marked active.
    await trigger.trigger('click')
    await nextTick()
    const activePulse = document.querySelector<HTMLElement>('[data-logo-menu-item="pulse"]')!
    expect(activePulse.getAttribute('aria-current')).toBe('page')
    expect(activePulse.classList.contains('logo-menu-item-active')).toBe(true)
    expect(activePulse.querySelector('.logo-menu-check')).not.toBeNull()
    expect(
      document
        .querySelector<HTMLElement>('[data-logo-menu-item="gallery"]')!
        .getAttribute('aria-current'),
    ).toBeNull()
  })

  test('supports keyboard navigation in the logo menu and closes on Escape', async () => {
    const { wrapper } = mountHeader({ layoutMode: 'wide' })
    await nextTick()

    const trigger = wrapper.get<HTMLButtonElement>('[data-logo-menu-trigger]')
    trigger.element.focus()
    await trigger.trigger('keydown', { key: 'ArrowDown' })
    await nextTick()

    const menu = visibleDropdowns()[0]
    expect(menu).toBeDefined()
    const galleryItem = document.querySelector<HTMLElement>('[data-logo-menu-item="gallery"]')!
    const pulseItem = document.querySelector<HTMLElement>('[data-logo-menu-item="pulse"]')!
    expect(document.activeElement).toBe(galleryItem)

    menu!.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true }))
    await nextTick()
    expect(document.activeElement).toBe(pulseItem)

    menu!.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }))
    await nextTick()
    await flushPromises()
    expect(state.main).toEqual({ kind: 'pulse' })
    expect(visibleDropdowns()).toHaveLength(0)
    expect(document.activeElement).toBe(trigger.element)

    // ArrowDown opens again and Escape closes cleanly.
    await trigger.trigger('keydown', { key: 'ArrowDown' })
    await nextTick()
    expect(visibleDropdowns()).toHaveLength(1)
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    await nextTick()
    expect(visibleDropdowns()).toHaveLength(0)
  })

  test('coordinates logo menu across medium, narrow, unauthorized, and no-project states', async () => {
    const { wrapper, layoutMode, projectsPopoverOpen, unauthorized } = mountHeader({
      layoutMode: 'medium',
    })
    await nextTick()

    // Medium layout: icon-only logo button sits beside the project switcher and closes it mutually.
    const logoTrigger = wrapper.get<HTMLButtonElement>('[data-logo-menu-trigger]')
    expect(logoTrigger.classes()).toContain('is-icon-only')
    expect(wrapper.find('button[aria-label="收起项目面板"]').exists()).toBe(true)

    await wrapper.get<HTMLButtonElement>('button.header-project-trigger').trigger('click')
    await nextTick()
    expect(projectsPopoverOpen.value).toBe(true)

    await logoTrigger.trigger('click')
    await nextTick()
    expect(visibleDropdowns()).toHaveLength(1)
    expect(projectsPopoverOpen.value).toBe(false)

    // Entering pulse from medium hides the side-pane toggle button.
    document.querySelector<HTMLElement>('[data-logo-menu-item="pulse"]')!.click()
    await nextTick()
    await flushPromises()
    expect(state.main).toEqual({ kind: 'pulse' })
    expect(wrapper.find('button[aria-label="收起项目面板"]').exists()).toBe(false)

    // Resizing to narrow inner page keeps icon-only logo trigger next to Back button and hides vertical divider.
    layoutMode.value = 'narrow'
    state.workspaceLevel = 'coordinator'
    await nextTick()
    expect(visibleDropdowns()).toHaveLength(0)
    expect(wrapper.find('button[aria-label="返回项目列表"]').exists()).toBe(true)
    expect(wrapper.get('[data-logo-menu-trigger]').classes()).toContain('is-icon-only')
    expect(wrapper.find('.header-actions .dou-divider').exists()).toBe(false)

    // Backing out to narrow projects home shows branded logo trigger and clears page active mark.
    state.workspaceLevel = 'projects'
    await nextTick()
    const narrowHomeTrigger = wrapper.get<HTMLButtonElement>('[data-logo-menu-trigger]')
    expect(narrowHomeTrigger.classes()).not.toContain('is-icon-only')
    expect(narrowHomeTrigger.text()).toContain('Ariadne')
    await narrowHomeTrigger.trigger('click')
    await nextTick()
    expect(
      document
        .querySelector<HTMLElement>('[data-logo-menu-item="pulse"]')!
        .getAttribute('aria-current'),
    ).toBeNull()

    // Cold gallery load with no currentId still opens the first project into pulse.
    state.currentId = null
    state.detail = null
    state.main = { kind: 'gallery' }
    state.workspaceLevel = 'coordinator'
    await nextTick()
    await wrapper.get<HTMLButtonElement>('[data-logo-menu-trigger]').trigger('click')
    await nextTick()
    document.querySelector<HTMLElement>('[data-logo-menu-item="pulse"]')!.click()
    await nextTick()
    await flushPromises()
    expect(state.currentId).toBe('prj_1')
    expect(state.main).toEqual({ kind: 'pulse' })

    // When there are zero projects, pulse menu item is disabled.
    state.projects = []
    state.currentId = null
    state.detail = null
    state.main = { kind: 'gallery' }
    await nextTick()
    await wrapper.get<HTMLButtonElement>('[data-logo-menu-trigger]').trigger('click')
    await nextTick()
    expect(
      document
        .querySelector<HTMLElement>('[data-logo-menu-item="pulse"]')!
        .getAttribute('aria-disabled'),
    ).toBe('true')

    // Unauthorized renders static brand without interactive menu trigger.
    unauthorized.value = true
    await nextTick()
    expect(wrapper.find('[data-logo-menu-trigger]').exists()).toBe(false)
    expect(wrapper.text()).toContain('Ariadne')
  })

  test('closes an open logo menu when project, level, main view, or starting state changes externally', async () => {
    const { wrapper } = mountHeader({ layoutMode: 'narrow' })
    await nextTick()

    const openMenu = async () => {
      await wrapper.get<HTMLButtonElement>('[data-logo-menu-trigger]').trigger('click')
      await nextTick()
      expect(visibleDropdowns()).toHaveLength(1)
    }

    await openMenu()
    state.currentId = 'prj_2'
    await nextTick()
    expect(visibleDropdowns()).toHaveLength(0)

    await openMenu()
    state.workspaceLevel = 'projects'
    await nextTick()
    expect(visibleDropdowns()).toHaveLength(0)

    await openMenu()
    state.main = { kind: 'trace', conversationId: 'crd_prj_2' }
    await nextTick()
    expect(visibleDropdowns()).toHaveLength(0)

    await openMenu()
    state.starting = true
    await nextTick()
    expect(visibleDropdowns()).toHaveLength(0)
  })
})
