// @vitest-environment happy-dom
import type { ProjectView } from '@ariadne/core'
import { LayersIcon, PanelRightIcon } from '@dou-ui/icons'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { DouConfigProvider } from 'dou-ui'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { defineComponent, h, nextTick, ref } from 'vue'
import type { api } from '../api'
import { douLocale, locale } from '../i18n'
import { openMain, showWorkspace, state } from '../store'
import type { WorkspaceLayoutMode } from '../workspace-layout'
import DuoSafeAreaRail from './DuoSafeAreaRail.vue'
import { resolveMaterial } from '../duo-glass/core/material'
import { createPressMachine } from '../duo-glass/motion/press'
import { arrangeShapes } from '../duo-glass/render/glass'
import type { GlassScene } from '../duo-glass/scene/scene'
import type { Shape } from '../duo-glass/protocol'
import { railMaterial } from './duo-rail-glass'
import { useRailMotion } from './duo-rail-motion'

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

const wrappers: VueWrapper[] = []

function mountRail(
  options: {
    layoutMode?: WorkspaceLayoutMode
    projectsCollapsed?: boolean
    sideCollapsed?: boolean
    compactHeight?: boolean
  } = {},
) {
  const layoutMode = ref<WorkspaceLayoutMode>(options.layoutMode ?? 'narrow')
  const projectsCollapsed = ref(options.projectsCollapsed ?? false)
  const sideCollapsed = ref(options.sideCollapsed ?? false)
  const compactHeight = ref(options.compactHeight ?? false)
  const onOpenProjects = vi.fn()
  const onToggleProjects = vi.fn()
  const onToggleSide = vi.fn(() => {
    sideCollapsed.value = !sideCollapsed.value
  })
  const onOpenSettings = vi.fn()

  const Host = defineComponent({
    setup() {
      return () =>
        h(DouConfigProvider, { locale: douLocale.value }, () =>
          h(DuoSafeAreaRail, {
            layoutMode: layoutMode.value,
            projectsCollapsed: projectsCollapsed.value,
            sideCollapsed: sideCollapsed.value,
            compactHeight: compactHeight.value,
            onOpenProjects,
            onToggleProjects,
            onToggleSide,
            onOpenSettings,
          }),
        )
    },
  })

  const wrapper = mount(Host, { attachTo: document.body, global: { stubs: { transition: false } } })
  wrappers.push(wrapper)
  return {
    wrapper,
    layoutMode,
    projectsCollapsed,
    sideCollapsed,
    compactHeight,
    onOpenProjects,
    onToggleProjects,
    onToggleSide,
    onOpenSettings,
  }
}

function mountMotion() {
  const side = ref(false)
  const back = ref(false)
  let tick: ((now: number, dt: number) => boolean) | undefined
  let bodies: readonly Shape[] = []
  const remove = vi.fn()
  const active = ref(false)
  const addSurface = vi.fn((element: HTMLElement) => ({
    element,
    remove,
    setShapes: (next: Shape[]) => {
      bodies = next
    },
  }))
  const scene = {
    addSurface,
    requestFrame: vi.fn(),
    glide: (el: HTMLElement, style: object | null) => Object.assign(el.style, style),
    animate(callback: typeof tick) {
      tick = callback
      return () => {
        tick = undefined
      }
    },
  } as unknown as GlassScene
  const wrapper = mount(
    defineComponent({
      setup() {
        const nav = ref<HTMLElement | null>(null)
        const { mountSide, mountBack } = useRailMotion(
          nav,
          () => scene,
          side,
          back,
          ref(false),
          active,
        )
        return () =>
          h('nav', { ref: nav, style: { rowGap: '12px' } }, [
            h('span', { class: 'duo-rail-morph', 'data-lg-entered': '' }),
            h('div', { class: 'duo-menu-anchor' }, [
              h('span', { class: 'duo-rail-button', 'data-duo-rail-menu': '' }),
            ]),
            mountSide.value && h('button', { class: 'duo-rail-button', 'data-duo-rail-side': '' }),
            mountBack.value && h('button', { class: 'duo-rail-button', 'data-duo-rail-back': '' }),
          ])
      },
    }),
    { attachTo: document.body },
  )
  wrappers.push(wrapper)
  const menu = wrapper.get<HTMLElement>('.duo-menu-anchor').element
  vi.spyOn(menu, 'offsetHeight', 'get').mockReturnValue(48)
  vi.spyOn(wrapper.get<HTMLElement>('nav').element, 'offsetHeight', 'get').mockReturnValue(48)
  const trigger = wrapper.get('[data-duo-rail-menu]').element
  return {
    wrapper,
    menu,
    trigger,
    side,
    back,
    active,
    remove,
    addSurface,
    get bodies() {
      return bodies
    },
    get tick() {
      return tick
    },
  }
}

function sendKey(key: string) {
  document.activeElement!.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true }))
}

describe('DuoSafeAreaRail', () => {
  beforeEach(() => {
    locale.value = 'zh-CN'
    state.projects = [
      makeProjectSummary('prj_1', 'Ariadne', 1),
      makeProjectSummary('prj_2', 'Sandbox', 2),
    ]
    state.currentId = 'prj_1'
    state.detail = makeProjectDetail('prj_1', 'Ariadne')
    state.starting = false
    state.planWide = false
    state.main = { kind: 'conversation' }
    state.workspaceLevel = 'coordinator'
    state.searchOpen = false
    state.projectSettingsOpen = false
  })

  afterEach(() => {
    for (const wrapper of wrappers.splice(0)) wrapper.unmount()
  })

  test('uses regular frosted glass for both controls and the floating panel', () => {
    const base = {
      kind: railMaterial,
      appearance: 'light',
      width: 48,
      height: 48,
      tint: null,
    } as const
    expect(resolveMaterial(base)).toMatchObject({
      kind: 'regular',
      frost: 10,
      bezel: 15,
      pull: 1 / 3,
      dispersion: 0,
      falloff: 2.5,
    })
    expect(resolveMaterial({ ...base, appearance: 'dark', floating: true })).toMatchObject({
      frost: 10,
      tint: null,
    })
  })

  test('retains one rail canvas across slot changes, tint and popup ownership', async () => {
    const motion = mountMotion()
    const { side, back, wrapper, trigger, remove, addSurface, active } = motion
    side.value = back.value = true
    await nextTick()
    motion.tick!(0, 1)
    expect(motion.bodies.map((b) => b.rect.y)).toEqual([0, 60, 120])
    expect(motion.bodies.every((b) => !b.tint)).toBe(true)
    expect(arrangeShapes({ shapes: motion.bodies }).merge).toEqual([0, 0, 0])
    wrapper
      .get<HTMLElement>('[data-duo-rail-side]')
      .element.style.setProperty('--duo-glass-tint', '#ff0000')
    active.value = true
    await nextTick()
    expect(motion.bodies.map((b) => b.tint)).toEqual([null, [1, 0, 0, 1], null])
    trigger.setAttribute('data-lg-hidden', '')
    await flushPromises()
    expect(motion.bodies.map((b) => b.rect.y)).toEqual([60, 120])
    trigger.removeAttribute('data-lg-hidden')
    await flushPromises()
    expect(motion.bodies).toHaveLength(3)
    side.value = back.value = false
    await nextTick()
    motion.tick!(0, 1)
    await nextTick()
    expect(motion.bodies.map((b) => b.rect.y)).toEqual([120])
    expect(addSurface).toHaveBeenCalledOnce()
    expect(addSurface.mock.calls[0]?.[0]).toBe(wrapper.get('.duo-rail-morph').element)
    expect(remove).not.toHaveBeenCalled()
    expect(motion.tick).toBeUndefined()
  })

  test('presses one lens without moving its neighbours or allocating a new canvas', async () => {
    const motion = mountMotion()
    motion.side.value = motion.back.value = true
    await nextTick()
    motion.tick!(0, 1)
    const resting = motion.bodies
    const button = motion.wrapper.get<HTMLElement>('[data-duo-rail-side]').element
    vi.spyOn(button, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 60, 48, 48))
    const pointer = (type: string) =>
      button.dispatchEvent(new PointerEvent(type, { pointerId: 1, isPrimary: true, button: 0 }))
    pointer('pointerdown')
    motion.tick!(0, 0.1)
    expect(motion.bodies[1]!.rect.width).toBeGreaterThan(48)
    expect(motion.bodies[0]).toEqual(resting[0])
    expect(motion.bodies[2]).toEqual(resting[2])
    pointer('pointercancel')
    motion.tick!(0, 2)
    expect(motion.bodies).toEqual(resting)
    expect(motion.addSurface).toHaveBeenCalledOnce()
    expect(motion.tick).toBeUndefined()
  })

  test('melts into the approached neighbour and separates during the return spring', async () => {
    const motion = mountMotion()
    motion.side.value = motion.back.value = true
    await nextTick()
    motion.tick!(0, 1)
    const button = motion.wrapper.get<HTMLElement>('[data-duo-rail-side]').element
    vi.spyOn(button, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 60, 48, 48))
    const move = (type: string, clientY: number, dt = 0.5) => {
      button.dispatchEvent(
        new PointerEvent(type, { pointerId: 1, isPrimary: true, button: 0, clientX: 24, clientY }),
      )
      motion.tick!(0, dt)
      return arrangeShapes({ shapes: motion.bodies }).merge
    }
    expect(move('pointerdown', 84)).toEqual([0, 0, 0])
    const near = move('pointermove', 40)
    expect(near[1]).toBeGreaterThan(0)
    expect(near[2]).toBe(0)
    const above = move('pointermove', -12)
    expect(above[1]).toBeGreaterThan(near[1]!)
    expect(above[2]).toBe(0)
    expect(move('pointermove', 84)).toEqual([0, 0, 0])
    const below = move('pointermove', 180)
    expect(below[1]).toBe(0)
    expect(below[2]).toBeGreaterThan(0)
    expect(move('pointerup', 180, 2)).toEqual([0, 0, 0])
    expect(motion.addSurface).toHaveBeenCalledOnce()
    expect(motion.tick).toBeUndefined()
  })

  test('moves the existing menu, reverses in place and releases the scene clock', async () => {
    const motion = mountMotion()
    const { side, back, wrapper, trigger, menu, remove, addSurface } = motion
    trigger.setAttribute('data-lg-hidden', '')
    side.value = back.value = true
    await nextTick()
    const button = wrapper.get<HTMLElement>('[data-duo-rail-side]').element
    expect(button.style.visibility).toBe('hidden')
    expect(motion.tick!(0, 0.2)).toBe(true)
    expect(motion.bodies).toHaveLength(0)
    trigger.removeAttribute('data-lg-hidden')
    expect(motion.tick!(0, 0)).toBe(true)
    expect(addSurface).toHaveBeenCalledOnce()
    expect(motion.bodies).toHaveLength(1)
    expect(motion.bodies[0]?.rect.y).toBe(120)
    expect(motion.tick!(0, 0.1)).toBe(true)
    expect(motion.bodies).toHaveLength(3)
    expect(motion.bodies.every((s) => s.taperMerge && s.alpha === 1 && s.merge > 0)).toBe(true)
    expect(motion.bodies[1]!.rect.y).toBeLessThan(motion.bodies[0]!.rect.y + 48)
    const position = menu.style.translate
    expect(position).not.toBe('')
    expect(Number(button.style.opacity)).toBeGreaterThan(0)
    expect(Number(button.style.opacity)).toBeLessThan(1)
    side.value = back.value = false
    await nextTick()
    expect(menu.style.translate).toBe(position)
    expect(wrapper.get('[data-duo-rail-side]').element).toBe(button)
    expect(motion.tick!(0, 1)).toBe(false)
    await nextTick()
    expect(wrapper.get('.duo-menu-anchor').element).toBe(menu)
    expect(menu.style.translate).toBe('')
    expect(wrapper.findAll('button')).toHaveLength(0)
    expect(remove).not.toHaveBeenCalled()
    expect(motion.tick).toBeUndefined()
  })

  test('keeps the worker lens and icon on the same press trajectory', () => {
    const press = createPressMachine()
    press.size(48, 48)
    press.press()
    press.move({ x: 64, y: 24 })
    const held = press.advance(0.5)
    expect(held.scale).toBeCloseTo(1 + 16 / 90, 2)
    expect(held.body.width).toBeGreaterThan(held.body.height)
    press.release()
    expect(press.advance(2).body).toEqual({ x: 0, y: 0, width: 48, height: 48 })
  })

  test('excludes rail icons from capture and suspends the rail only for visible fullscreen dialogs', async () => {
    const { wrapper } = mountRail()
    const rail = wrapper.get<HTMLElement>('[data-duo-safe-rail]').element
    expect(wrapper.get('[data-duo-rail-menu]').element.closest('[data-lg-ignore]')).not.toBeNull()
    const dialog = document.createElement('div')
    dialog.className = 'dou-dialog'
    const second = document.createElement('div')
    second.className = 'dou-dialog is-fullscreen'
    try {
      document.body.append(dialog)
      await flushPromises()
      expect(rail.style.display).not.toBe('none')
      dialog.classList.add('is-fullscreen')
      await flushPromises()
      expect(rail.style.display).toBe('none')
      document.body.append(second)
      dialog.style.display = 'none'
      await flushPromises()
      expect(rail.style.display).toBe('none')
      second.remove()
      await flushPromises()
      expect(rail.style.display).not.toBe('none')
      dialog.style.display = ''
      await flushPromises()
      expect(rail.style.display).toBe('none')
      dialog.classList.remove('is-fullscreen')
      await flushPromises()
      expect(rail.style.display).not.toBe('none')
    } finally {
      dialog.remove()
      second.remove()
    }
  })

  test('navigates the glass menu and restores focus on Escape', async () => {
    const { wrapper } = mountRail()
    const button = wrapper.get('[data-duo-rail-menu]')
    await button.trigger('keydown', { key: 'ArrowUp' })
    await flushPromises()
    expect(button.attributes('aria-expanded')).toBe('true')
    expect(button.attributes('aria-pressed')).toBeUndefined()
    expect(button.classes()).not.toContain('is-active')
    const menu = document.querySelector('[role="menu"]')!
    const items = menu.querySelectorAll('button[role="menuitem"]')
    expect(items.length).toBeGreaterThan(2)
    expect(document.activeElement).toBe(items[items.length - 1])
    sendKey('ArrowDown')
    expect(document.activeElement).toBe(items[0])
    sendKey('搜')
    expect(document.activeElement?.textContent?.trim()).toBe('搜索')
    sendKey('Escape')
    await flushPromises()
    expect(button.attributes('aria-expanded')).toBe('false')
    expect(document.activeElement).toBe(button.element)
  })

  test('grows from the button edge and adapts to the safe height while open', async () => {
    const { wrapper } = mountRail()
    const rail = wrapper.get<HTMLElement>('[data-duo-safe-rail]').element
    const anchor = wrapper.get('.duo-menu-anchor').element
    const bounds = vi.spyOn(rail, 'getBoundingClientRect')
    const trigger = vi.spyOn(anchor, 'getBoundingClientRect')
    rail.style.paddingTop = '180px'
    rail.style.paddingBottom = '20px'
    bounds.mockReturnValue(new DOMRect(0, 0, window.innerWidth, window.innerHeight))
    trigger.mockReturnValue(new DOMRect(window.innerWidth - 66, window.innerHeight - 188, 48, 48))
    await wrapper.get('[data-duo-rail-menu]').trigger('click')
    await flushPromises()
    const menu = document.querySelector<HTMLElement>('.duo-menu-panel')!
    expect(menu.style.right).toBe('18px')
    expect(menu.style.bottom).toBe('140px')

    rail.style.paddingTop = '20px'
    rail.style.paddingBottom = '120px'
    bounds.mockReturnValue(new DOMRect(0, 0, window.innerWidth, 466))
    trigger.mockReturnValue(new DOMRect(window.innerWidth - 66, 20, 48, 48))
    window.dispatchEvent(new Event('resize'))
    await nextTick()
    expect(menu.style.right).toBe('18px')
    expect(menu.style.bottom).toBe('')
    expect(menu.style.top).toBe('20px')
    expect(menu.style.getPropertyValue('--duo-menu-available')).toBe('326px')
  })

  test('tracks the pressing finger and clears contact on release, cancellation or exit', () => {
    const { wrapper } = mountRail()
    const button = wrapper.get<HTMLButtonElement>('[data-duo-rail-menu]').element
    const icon = button.querySelector('svg')!
    const bounds = vi
      .spyOn(button, 'getBoundingClientRect')
      .mockReturnValue(new DOMRect(10, 20, 48, 48))
    function pointer(type: string, clientX: number, pointerId = 1) {
      const target = type === 'pointerleave' ? button : icon
      target.dispatchEvent(
        new PointerEvent(type, {
          bubbles: type !== 'pointerleave',
          pointerId,
          isPrimary: pointerId === 1,
          clientX,
          clientY: 44,
        }),
      )
    }

    for (const end of ['pointerup', 'pointercancel', 'pointerleave']) {
      pointer('pointerdown', 34)

      pointer('pointermove', 46)
      pointer('pointerup', 46, 2)

      expect(button.hasAttribute('data-rail-contact')).toBe(true)
      pointer(end, 46)
      expect(button.hasAttribute('data-rail-contact')).toBe(false)
    }
    expect(bounds).toHaveBeenCalledTimes(3)
    expect(button.getAttribute('aria-expanded')).toBe('false')
  })

  test('uses the same panel icon in the rail and menu until the layout changes', async () => {
    const { wrapper, layoutMode } = mountRail({ layoutMode: 'narrow' })
    const side = () => wrapper.get('[data-duo-rail-side]')
    for (const [mode, icon] of [
      ['narrow', LayersIcon],
      ['medium', PanelRightIcon],
    ] as const) {
      layoutMode.value = mode
      await nextTick()
      expect(side().findComponent(icon).exists()).toBe(true)
      await side().trigger('click')
      expect(side().findComponent(icon).exists()).toBe(true)

      await wrapper.get('[data-duo-rail-menu]').trigger('click')
      await flushPromises()
      const item = wrapper
        .findAllComponents(icon)
        .map((entry) => entry.element.closest('button[role="menuitem"]'))
        .find(Boolean)
      expect(item?.textContent?.trim()).toBe(side().attributes('aria-label'))
      await wrapper.get('[data-duo-rail-menu]').trigger('click')
    }
    layoutMode.value = 'wide'
    await nextTick()
    expect(wrapper.find('[data-duo-rail-side]').exists()).toBe(false)
  })

  test('navigates between side, coordinator and projects in narrow folded layout', async () => {
    const { wrapper } = mountRail({ layoutMode: 'narrow' })

    const sideButton = wrapper.get('[data-duo-rail-side]')
    expect(sideButton.attributes('aria-pressed')).toBe('false')
    await sideButton.trigger('click')
    expect(state.workspaceLevel).toBe('side')

    await nextTick()
    expect(wrapper.get('[data-duo-rail-side]').attributes('aria-pressed')).toBe('true')
    expect(wrapper.get('[data-duo-rail-side]').classes()).toContain('is-active')

    const backButton = wrapper.get('[data-duo-rail-back]')
    expect(backButton.attributes('aria-label')).toBe('返回协调器')
    await backButton.trigger('click')
    expect(state.workspaceLevel).toBe('coordinator')

    await nextTick()
    expect(wrapper.get('[data-duo-rail-back]').attributes('aria-label')).toBe('返回项目列表')
    await wrapper.get('[data-duo-rail-back]').trigger('click')
    expect(state.workspaceLevel).toBe('projects')

    await nextTick()
    expect(wrapper.find('[data-duo-rail-side]').exists()).toBe(false)
    expect(wrapper.find('[data-duo-rail-back]').exists()).toBe(false)
    expect(wrapper.find('[data-duo-rail-menu]').exists()).toBe(true)
  })

  test('shows Back only while a medium layout has a return action', async () => {
    const { wrapper } = mountRail({ layoutMode: 'medium' })
    expect(wrapper.find('[data-duo-rail-back]').exists()).toBe(false)

    openMain({ kind: 'plan' })
    await nextTick()
    await wrapper.get('[data-duo-rail-back]').trigger('click')
    expect(state.main.kind).toBe('conversation')
    expect(wrapper.find('[data-duo-rail-back]').exists()).toBe(false)
  })

  test('returns from main sub-views such as plan and trace before leaving the workspace level', async () => {
    openMain({ kind: 'trace', conversationId: 'crd_prj_1' })
    const { wrapper, layoutMode } = mountRail({ layoutMode: 'medium' })

    expect(wrapper.find('[data-duo-rail-side]').exists()).toBe(false)
    const backButton = wrapper.get('[data-duo-rail-back]')
    expect((backButton.element as HTMLButtonElement).disabled).toBe(false)

    // In medium and wide trace views, WorkspaceHeader hides project controls so the rail menu should too.
    await wrapper.get('[data-duo-rail-menu]').trigger('click')
    await flushPromises()
    let menuTexts = [...document.querySelectorAll<HTMLButtonElement>('.duo-rail-menu-item')].map(
      (button) => button.textContent?.trim() ?? '',
    )
    expect(menuTexts.some((text) => text.includes('切换项目'))).toBe(false)

    layoutMode.value = 'wide'
    await nextTick()
    await wrapper.get('[data-duo-rail-menu]').trigger('click')
    await flushPromises()
    menuTexts = [...document.querySelectorAll<HTMLButtonElement>('.duo-rail-menu-item')].map(
      (button) => button.textContent?.trim() ?? '',
    )
    expect(menuTexts.some((text) => text.includes('项目列表'))).toBe(false)

    // Narrow mode still allows jumping back to the project list from trace.
    layoutMode.value = 'narrow'
    await nextTick()
    await wrapper.get('[data-duo-rail-menu]').trigger('click')
    await flushPromises()
    menuTexts = [...document.querySelectorAll<HTMLButtonElement>('.duo-rail-menu-item')].map(
      (button) => button.textContent?.trim() ?? '',
    )
    expect(menuTexts.some((text) => text.includes('项目'))).toBe(true)

    await backButton.trigger('click')
    expect(state.main.kind).toBe('conversation')
  })

  test('opens the quick menu popover with project switcher, search, and settings in medium layout', async () => {
    const { wrapper, onOpenProjects, onToggleSide, onOpenSettings } = mountRail({
      layoutMode: 'medium',
      compactHeight: true,
    })

    expect(wrapper.get('[data-duo-safe-rail]').classes()).toContain('is-compact-height')
    expect(wrapper.get('.duo-rail-badge').text()).toBe('3')

    await wrapper.get('[data-duo-rail-side]').trigger('click')
    expect(onToggleSide).toHaveBeenCalledTimes(1)

    await wrapper.get('[data-duo-rail-menu]').trigger('click')
    await flushPromises()

    const menuButtons = [...document.querySelectorAll<HTMLButtonElement>('.duo-rail-menu-item')]
    const findByText = (text: string) =>
      menuButtons.find((button) => button.textContent?.includes(text))

    findByText('切换项目')?.click()
    expect(onOpenProjects).toHaveBeenCalledTimes(1)

    await wrapper.get('[data-duo-rail-menu]').trigger('click')
    await flushPromises()
    const reopenButtons = [...document.querySelectorAll<HTMLButtonElement>('.duo-rail-menu-item')]
    reopenButtons.find((button) => button.textContent?.includes('搜索'))?.click()
    expect(state.searchOpen).toBe(true)

    await wrapper.get('[data-duo-rail-menu]').trigger('click')
    await flushPromises()
    const settingsButtons = [...document.querySelectorAll<HTMLButtonElement>('.duo-rail-menu-item')]
    settingsButtons
      .find(
        (button) =>
          button.textContent?.includes('设置') && !button.textContent?.includes('项目设置'),
      )
      ?.click()
    expect(onOpenSettings).toHaveBeenCalledTimes(1)

    showWorkspace('projects')
    await nextTick()
  })

  test('opens gallery and pulse views from the quick menu with active state indicators', async () => {
    const { wrapper } = mountRail({ layoutMode: 'narrow' })

    await wrapper.get('[data-duo-rail-menu]').trigger('click')
    await flushPromises()

    const galleryItem = document.querySelector<HTMLButtonElement>('[data-duo-rail-gallery]')!
    const pulseItem = document.querySelector<HTMLButtonElement>('[data-duo-rail-pulse]')!
    expect(galleryItem.getAttribute('aria-current')).toBeNull()
    expect(pulseItem.getAttribute('aria-current')).toBeNull()

    galleryItem.click()
    await flushPromises()
    expect(state.main).toEqual({ kind: 'gallery' })

    await wrapper.get('[data-duo-rail-menu]').trigger('click')
    await flushPromises()
    expect(
      document
        .querySelector<HTMLButtonElement>('[data-duo-rail-gallery]')
        ?.getAttribute('aria-current'),
    ).toBe('page')
    expect(
      document
        .querySelector<HTMLButtonElement>('[data-duo-rail-pulse]')
        ?.getAttribute('aria-current'),
    ).toBeNull()

    document.querySelector<HTMLButtonElement>('[data-duo-rail-pulse]')!.click()
    await flushPromises()
    expect(state.main).toEqual({ kind: 'pulse' })

    await wrapper.get('[data-duo-rail-menu]').trigger('click')
    await flushPromises()
    expect(
      document
        .querySelector<HTMLButtonElement>('[data-duo-rail-pulse]')
        ?.getAttribute('aria-current'),
    ).toBe('page')
    expect(
      document
        .querySelector<HTMLButtonElement>('[data-duo-rail-gallery]')
        ?.getAttribute('aria-current'),
    ).toBeNull()
  })
})
