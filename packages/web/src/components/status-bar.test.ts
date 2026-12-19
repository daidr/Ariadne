// @vitest-environment happy-dom
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { DouForm } from 'dou-ui'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { api, type StatusBarItemView, type StatusBarSettings } from '../api'
import { locale } from '../i18n'
import { openSettingsKey } from '../open-settings'
import { pluginsChanged } from '../plugin-config'
import {
  state,
  applyStatusBarSettings,
  refreshStatusBarSettings,
  refreshConversationStatusBar,
} from '../store'
import ConversationStatusBar from './ConversationStatusBar.vue'
import StatusBarSettingsView from './StatusBarSettings.vue'
import {
  BUILTIN_STATUS_BAR_LIST,
  computeVisibleStatusBarItems,
  defaultBuiltinEntries,
} from './status-bar-meta'

const wrappers: VueWrapper[] = []

function makeSettings(overrides?: Partial<StatusBarSettings>): StatusBarSettings {
  return {
    enabled: true,
    entries: [
      ...defaultBuiltinEntries(),
      { id: 'plugin:quota', enabled: true, scope: 'all', align: 'right' },
    ],
    providers: [
      {
        kind: 'quota',
        title: { 'zh-CN': 'API 配额', en: 'API Quota' },
        settings: {
          type: 'object',
          properties: {
            token: { type: 'string', secret: true, title: { 'zh-CN': '令牌', en: 'Token' } },
          },
          required: ['token'],
        },
        scope: 'all',
        cacheScope: 'global',
        minIntervalSec: 30,
        usesNetwork: true,
        supportsCheck: true,
        values: {},
        secretsSet: ['token'],
        ready: true,
      },
    ],
    ...overrides,
  }
}

function makeItem(
  overrides: Partial<StatusBarItemView> & { id: string; text: string },
): StatusBarItemView {
  return {
    providerId: overrides.id,
    tone: 'neutral',
    dot: false,
    align: 'left',
    streaming: false,
    ...overrides,
  }
}

beforeEach(() => {
  locale.value = 'zh-CN'
  state.statusBar = {}
  state.statusBarSettings = makeSettings()
})

afterEach(() => {
  wrappers.splice(0).forEach((wrapper) => wrapper.unmount())
  state.statusBar = {}
  state.statusBarSettings = null
  vi.restoreAllMocks()
})

describe('computeVisibleStatusBarItems', () => {
  const items: StatusBarItemView[] = [
    makeItem({ id: 'a', text: 'TTFT 0.6s', align: 'left' }),
    makeItem({ id: 'b', text: '64.0 tok/s', align: 'left' }),
    makeItem({ id: 'c', text: '42% (84k/200k)', align: 'left' }),
    makeItem({ id: 'd', text: 'Pro 82%', align: 'right' }),
  ]
  const widths = new Map<string, number>([
    ['a', 70],
    ['b', 80],
    ['c', 100],
    ['d', 70],
  ])

  test('shows every item when container width fits all groups', () => {
    const res = computeVisibleStatusBarItems(items, widths, 480)
    expect(res.left.map((item) => item.id)).toEqual(['a', 'b', 'c'])
    expect(res.right.map((item) => item.id)).toEqual(['d'])
    expect(res.overflow).toEqual([])
  })

  test('overflows lower-priority items in order when narrow', () => {
    // Budget = 240 - 22 = 218; effectiveBudget = 218 - 34 - 10 = 174
    // a (70) + gap (10) + b (80) = 160 <= 174; adding c (100) => 270 > 174
    const res = computeVisibleStatusBarItems(items, widths, 240)
    expect(res.left.map((item) => item.id)).toEqual(['a', 'b'])
    expect(res.right).toEqual([])
    expect(res.overflow.map((item) => item.id)).toEqual(['c', 'd'])
  })

  test('keeps the highest-priority item on very narrow viewports', () => {
    const res = computeVisibleStatusBarItems(items, widths, 120)
    expect(res.left.map((item) => item.id)).toEqual(['a'])
    expect(res.overflow.map((item) => item.id)).toEqual(['b', 'c', 'd'])
  })

  test('falls back to showing all items before measurements exist', () => {
    const res = computeVisibleStatusBarItems(items, new Map(), 0)
    expect(res.left.length + res.right.length).toBe(4)
    expect(res.overflow).toEqual([])
  })
})

describe('ConversationStatusBar component', () => {
  test('renders items, hides when globally disabled, and handles quick config & actions', async () => {
    const openSettingsSpy = vi.fn()
    const refreshSpy = vi.spyOn(api, 'refreshStatusBar').mockResolvedValue({ ok: true })
    const saveSpy = vi.spyOn(api, 'saveStatusBarSettings').mockImplementation(async (input) => ({
      enabled: input.enabled,
      entries: input.entries,
      providers: makeSettings().providers,
    }))

    state.statusBar['thr_1'] = {
      projectId: 'prj_1',
      conversationId: 'thr_1',
      updatedAt: Date.now(),
      items: [
        makeItem({
          id: 'builtin.ttft',
          text: 'TTFT 600ms',
          tone: 'neutral',
          dot: false,
          streaming: false,
          icon: 'bolt',
          detail: {
            title: '首字延迟（TTFT）',
            rows: [{ label: '首字延迟', value: '600ms' }],
          },
        }),
        makeItem({
          id: 'builtin.tps',
          text: '58.4 tok/s',
          tone: 'neutral',
          dot: false,
          streaming: false,
          icon: 'gauge',
          detail: {
            title: '输出速率（TPS）',
            rows: [{ label: '本步速率', value: '58.4 tok/s' }],
          },
          action: { kind: 'refresh' },
        }),
        makeItem({
          id: 'plugin:quota:rem',
          providerId: 'plugin:quota',
          text: 'Pro 82%',
          tone: 'success',
          icon: 'sparkles',
          align: 'right',
          action: { kind: 'open_settings' },
        }),
      ],
    }

    const wrapper = mount(ConversationStatusBar, {
      props: { conversationId: 'thr_1', threadId: 'thr_1' },
      global: {
        provide: { [openSettingsKey as symbol]: openSettingsSpy },
      },
      attachTo: document.body,
    })
    wrappers.push(wrapper)
    await flushPromises()

    expect(wrapper.find('[data-conversation-status-bar]').exists()).toBe(true)
    const ttftEl = wrapper.find('[data-status-bar-item="builtin.ttft"]')
    expect(ttftEl.text()).toContain('TTFT 600ms')
    expect(ttftEl.classes()).toContain('is-neutral')
    expect(ttftEl.classes()).not.toContain('is-streaming')
    expect(ttftEl.find('.status-bar-dot').exists()).toBe(false)

    const tpsEl = wrapper.find('[data-status-bar-item="builtin.tps"]')
    expect(tpsEl.text()).toContain('58.4 tok/s')
    expect(tpsEl.classes()).toContain('is-neutral')
    expect(tpsEl.classes()).not.toContain('is-streaming')
    expect(tpsEl.find('.status-bar-dot').exists()).toBe(false)

    // Lazy value update replaces text silently without introducing tone/dot/streaming changes.
    state.statusBar['thr_1'] = {
      ...state.statusBar['thr_1'],
      updatedAt: Date.now() + 1000,
      items: state.statusBar['thr_1'].items.map((item) => {
        if (item.id === 'builtin.ttft') return { ...item, text: 'TTFT 2.4s' }
        if (item.id === 'builtin.tps') return { ...item, text: '72.0 tok/s' }
        return item
      }),
    }
    await flushPromises()
    expect(wrapper.find('[data-status-bar-item="builtin.ttft"]').text()).toContain('TTFT 2.4s')
    expect(wrapper.find('[data-status-bar-item="builtin.ttft"]').classes()).toContain('is-neutral')
    expect(wrapper.find('[data-status-bar-item="builtin.ttft"]').classes()).not.toContain(
      'is-streaming',
    )
    expect(wrapper.find('[data-status-bar-item="builtin.tps"]').text()).toContain('72.0 tok/s')
    expect(wrapper.find('[data-status-bar-item="builtin.tps"]').classes()).toContain('is-neutral')
    expect(wrapper.find('[data-status-bar-item="builtin.tps"]').classes()).not.toContain(
      'is-streaming',
    )

    // Settings preview metadata also keeps TTFT and TPS in calm neutral tone.
    expect(BUILTIN_STATUS_BAR_LIST.find((item) => item.id === 'builtin.ttft')?.previewTone).toBe(
      'neutral',
    )
    expect(BUILTIN_STATUS_BAR_LIST.find((item) => item.id === 'builtin.tps')?.previewTone).toBe(
      'neutral',
    )

    // Click direct-action item without detail => opens statusBar settings tab.
    await wrapper.find('[data-status-bar-item="plugin:quota:rem"]').trigger('click')
    expect(openSettingsSpy).toHaveBeenCalledWith('statusBar')

    // Open detail popover and click its refresh action.
    await tpsEl.trigger('click')
    await flushPromises()
    const detailRefresh = [...document.body.querySelectorAll('button')].find((btn) =>
      btn.textContent?.includes('刷新'),
    )
    expect(detailRefresh).toBeTruthy()
    detailRefresh!.click()
    await flushPromises()
    expect(refreshSpy).toHaveBeenCalledWith('thr_1', { providerKind: undefined, force: true })

    // Open quick config menu, toggle TTFT off, verify immediate save preserves unloaded plugins too.
    const settings = makeSettings({
      entries: [
        ...defaultBuiltinEntries(),
        { id: 'plugin:quota', enabled: true, scope: 'all', align: 'right' },
        { id: 'plugin:unloaded', enabled: true, scope: 'all', align: 'right' },
      ],
    })
    const getSettings = vi.spyOn(api, 'getStatusBarSettings').mockResolvedValue(settings)
    await wrapper.find('[data-status-bar-config]').trigger('click')
    await flushPromises()
    expect(getSettings).toHaveBeenCalledTimes(1)
    const ttftItem = document.body.querySelector<HTMLElement>(
      '[data-status-bar-quick-entry="builtin.ttft"]',
    )
    expect(ttftItem).toBeTruthy()
    expect(ttftItem!.getAttribute('aria-checked')).toBe('true')
    ttftItem!.click()
    await flushPromises()
    expect(saveSpy).toHaveBeenCalledTimes(1)
    const savedTTFT = saveSpy.mock.calls[0]![0].entries.find((e) => e.id === 'builtin.ttft')
    expect(savedTTFT?.enabled).toBe(false)
    expect(saveSpy.mock.calls[0]![0].entries.some((e) => e.id === 'plugin:unloaded')).toBe(true)

    // Global disable hides the bar completely.
    state.statusBarSettings = makeSettings({ enabled: false })
    await flushPromises()
    expect(wrapper.find('[data-conversation-status-bar]').exists()).toBe(false)
  })

  test('reuses a single ResizeObserver across updates, coalesces probe reads via rAF, and avoids forced reflow on resize', async () => {
    const observerInstances: Array<{
      callback: ResizeObserverCallback
      observed: Element[]
      disconnected: number
    }> = []
    class MockResizeObserver {
      private record: (typeof observerInstances)[number]
      constructor(callback: ResizeObserverCallback) {
        this.record = { callback, observed: [], disconnected: 0 }
        observerInstances.push(this.record)
      }
      observe(target: Element) {
        this.record.observed.push(target)
      }
      unobserve() {}
      disconnect() {
        this.record.disconnected++
      }
    }
    vi.stubGlobal('ResizeObserver', MockResizeObserver)

    const rafQueue: FrameRequestCallback[] = []
    vi.spyOn(window, 'requestAnimationFrame').mockImplementation((cb) => {
      rafQueue.push(cb)
      return rafQueue.length
    })
    vi.spyOn(window, 'cancelAnimationFrame').mockImplementation(() => {})
    const flushRaf = () => {
      const pending = rafQueue.splice(0)
      for (const cb of pending) cb(performance.now())
    }

    const probeWidths = new Map<string, number>([
      ['builtin.ttft', 80],
      ['builtin.tps', 80],
      ['builtin.context', 100],
    ])
    const measuredIds: string[] = []
    const origRect = HTMLElement.prototype.getBoundingClientRect
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (
      this: HTMLElement,
    ) {
      const id = this.dataset?.sbMeasureId
      if (id) {
        measuredIds.push(id)
        const width = probeWidths.get(id) ?? 0
        return {
          width,
          height: 16,
          top: 0,
          left: 0,
          bottom: 16,
          right: width,
          x: 0,
          y: 0,
          toJSON: () => ({}),
        } as DOMRect
      }
      return origRect.call(this)
    })
    const getComputedStyleSpy = vi.spyOn(window, 'getComputedStyle')

    state.statusBar['thr_perf'] = {
      projectId: 'prj_1',
      conversationId: 'thr_perf',
      updatedAt: Date.now(),
      items: [
        makeItem({ id: 'builtin.ttft', text: 'TTFT 600ms', icon: 'bolt' }),
        makeItem({ id: 'builtin.tps', text: '58.4 tok/s', icon: 'gauge' }),
        makeItem({ id: 'builtin.context', text: 'Ctx 42%', icon: 'layers' }),
      ],
    }

    try {
      const wrapper = mount(ConversationStatusBar, {
        props: { conversationId: 'thr_perf', threadId: 'thr_perf' },
        attachTo: document.body,
      })
      wrappers.push(wrapper)
      await flushPromises()

      // Exactly one ResizeObserver is created on mount.
      expect(observerInstances).toHaveLength(1)
      expect(observerInstances[0]!.disconnected).toBe(0)

      const barEl = wrapper.get('[data-conversation-status-bar]').element as HTMLElement
      // ResizeObserver reports contentBoxSize directly — no getComputedStyle or probe reflow.
      getComputedStyleSpy.mockClear()
      observerInstances[0]!.callback(
        [
          {
            target: barEl,
            contentBoxSize: [{ inlineSize: 400, blockSize: 16 }],
            contentRect: { width: 400, height: 16 } as DOMRectReadOnly,
          } as unknown as ResizeObserverEntry,
        ],
        observerInstances[0] as unknown as ResizeObserver,
      )
      expect(getComputedStyleSpy).not.toHaveBeenCalled()

      // First rAF measures each probe node once.
      flushRaf()
      await flushPromises()
      expect(measuredIds).toEqual(['builtin.ttft', 'builtin.tps', 'builtin.context'])
      expect(wrapper.find('[data-status-bar-overflow]').exists()).toBe(false)

      // Container narrows -> ResizeObserver updates overflow without re-measuring probes or getComputedStyle.
      measuredIds.length = 0
      getComputedStyleSpy.mockClear()
      observerInstances[0]!.callback(
        [
          {
            target: barEl,
            contentBoxSize: [{ inlineSize: 220, blockSize: 16 }],
            contentRect: { width: 220, height: 16 } as DOMRectReadOnly,
          } as unknown as ResizeObserverEntry,
        ],
        observerInstances[0] as unknown as ResizeObserver,
      )
      await flushPromises()
      expect(measuredIds).toEqual([])
      expect(getComputedStyleSpy).not.toHaveBeenCalled()
      expect(wrapper.find('[data-status-bar-overflow]').exists()).toBe(true)

      // Multiple streaming updates on builtin.tps within a single frame:
      // - ResizeObserver is NOT recreated or disconnected
      // - Updates coalesce into one rAF
      // - Only the dirty probe (builtin.tps) is measured, never unchanged probes or getComputedStyle
      for (const tps of ['59.1 tok/s', '60.4 tok/s', '61.2 tok/s', '62.8 tok/s']) {
        state.statusBar['thr_perf'] = {
          projectId: 'prj_1',
          conversationId: 'thr_perf',
          updatedAt: Date.now(),
          items: [
            makeItem({ id: 'builtin.ttft', text: 'TTFT 600ms', icon: 'bolt' }),
            makeItem({ id: 'builtin.tps', text: tps, icon: 'gauge' }),
            makeItem({ id: 'builtin.context', text: 'Ctx 42%', icon: 'layers' }),
          ],
        }
        await flushPromises()
      }
      expect(observerInstances).toHaveLength(1)
      expect(observerInstances[0]!.disconnected).toBe(0)
      expect(rafQueue).toHaveLength(1)

      flushRaf()
      await flushPromises()
      expect(measuredIds).toEqual(['builtin.tps'])
      expect(getComputedStyleSpy).not.toHaveBeenCalled()

      wrapper.unmount()
      expect(observerInstances[0]!.disconnected).toBe(1)
    } finally {
      vi.unstubAllGlobals()
    }
  })
})

describe('StatusBarSettings component', () => {
  test('loads settings, tracks dirty changes, tests plugin provider, and saves', async () => {
    const initial = makeSettings()
    vi.spyOn(api, 'getStatusBarSettings').mockResolvedValue(initial)
    const checkSpy = vi.spyOn(api, 'checkStatusBarProvider').mockResolvedValue({
      ok: true,
      status: 200,
      message: { 'zh-CN': '配额接口正常', en: 'Quota OK' },
    })
    const saveSpy = vi.spyOn(api, 'saveStatusBarSettings').mockImplementation(async (input) => ({
      enabled: input.enabled,
      entries: input.entries,
      providers: initial.providers,
    }))

    const wrapper = mount(StatusBarSettingsView, { attachTo: document.body })
    wrappers.push(wrapper)
    await flushPromises()

    const vm = wrapper.vm as unknown as { dirty: boolean; save: () => Promise<boolean> }
    expect(vm.dirty).toBe(false)
    expect(wrapper.find('[data-status-bar-entry="builtin.ttft"]').exists()).toBe(true)
    expect(wrapper.find('[data-status-bar-entry="plugin:quota"]').exists()).toBe(true)
    // Provider settings fields must be wrapped inside DouForm so DouFormItem spacing applies.
    expect(wrapper.findComponent(DouForm).exists()).toBe(true)

    // Reorder entries via DouSortable so builtin.tps becomes first.
    const sortable = wrapper.findComponent({ name: 'DouSortable' })
    expect(sortable.exists()).toBe(true)
    const reordered = [initial.entries[1]!, initial.entries[0]!, ...initial.entries.slice(2)]
    sortable.vm.$emit('update:modelValue', reordered)
    await flushPromises()
    expect(vm.dirty).toBe(true)

    // Click provider check button.
    const checkBtn = wrapper.findAll('button').find((btn) => btn.text().includes('测试连接'))
    expect(checkBtn).toBeTruthy()
    await checkBtn!.trigger('click')
    await flushPromises()
    expect(checkSpy).toHaveBeenCalledWith('quota', { values: {} })

    // Save persists reordered entries and clears dirty flag.
    const ok = await vm.save()
    expect(ok).toBe(true)
    expect(saveSpy).toHaveBeenCalledTimes(1)
    expect(saveSpy.mock.calls[0]![0].entries[0]!.id).toBe('builtin.tps')
    expect(vm.dirty).toBe(false)
    expect(state.statusBarSettings?.entries[0]!.id).toBe('builtin.tps')
  })

  test('removing an unloaded plugin entry marks dirty and persists removal on save', async () => {
    const initial = makeSettings({
      entries: [
        ...defaultBuiltinEntries(),
        { id: 'plugin:quota', enabled: true, scope: 'all', align: 'right' },
        { id: 'plugin:gone', enabled: true, scope: 'thread', align: 'right' },
      ],
    })
    vi.spyOn(api, 'getStatusBarSettings').mockResolvedValue(initial)
    const saveSpy = vi.spyOn(api, 'saveStatusBarSettings').mockImplementation(async (input) => ({
      enabled: input.enabled,
      entries: input.entries,
      providers: initial.providers,
    }))

    const wrapper = mount(StatusBarSettingsView, { attachTo: document.body })
    wrappers.push(wrapper)
    await flushPromises()

    const vm = wrapper.vm as unknown as { dirty: boolean; save: () => Promise<boolean> }
    expect(vm.dirty).toBe(false)
    const goneRow = wrapper.find('[data-status-bar-entry="plugin:gone"]')
    expect(goneRow.exists()).toBe(true)

    await goneRow.find('button[aria-label="移除"]').trigger('click')
    await flushPromises()
    expect(vm.dirty).toBe(true)
    expect(wrapper.find('[data-status-bar-entry="plugin:gone"]').exists()).toBe(false)

    const ok = await vm.save()
    expect(ok).toBe(true)
    expect(saveSpy).toHaveBeenCalledTimes(1)
    expect(saveSpy.mock.calls[0]![0].entries.some((e) => e.id === 'plugin:gone')).toBe(false)
    expect(vm.dirty).toBe(false)
  })

  test('disabling an unsaved plugin clears its entry without marking clean settings dirty', async () => {
    const initial = makeSettings()
    const afterDisable = makeSettings({
      entries: defaultBuiltinEntries(),
      providers: [],
    })
    const getSpy = vi
      .spyOn(api, 'getStatusBarSettings')
      .mockResolvedValueOnce(initial)
      .mockResolvedValueOnce(afterDisable)

    const wrapper = mount(StatusBarSettingsView, { attachTo: document.body })
    wrappers.push(wrapper)
    await flushPromises()

    const vm = wrapper.vm as unknown as { dirty: boolean }
    expect(vm.dirty).toBe(false)
    expect(wrapper.find('[data-status-bar-entry="plugin:quota"]').exists()).toBe(true)

    pluginsChanged()
    await flushPromises()

    expect(getSpy).toHaveBeenCalledTimes(2)
    expect(wrapper.find('[data-status-bar-entry="plugin:quota"]').exists()).toBe(false)
    expect(vm.dirty).toBe(false)
  })

  test('plugin reload while dirty drops invalidated unsaved entries, preserves draft removals, and appends new plugins', async () => {
    const initial = makeSettings({
      entries: [
        ...defaultBuiltinEntries(),
        { id: 'plugin:quota', enabled: true, scope: 'all', align: 'right' },
        { id: 'plugin:gone', enabled: true, scope: 'thread', align: 'right' },
      ],
    })
    const afterPluginChange = makeSettings({
      entries: [
        ...defaultBuiltinEntries(),
        { id: 'plugin:gone', enabled: true, scope: 'thread', align: 'right' },
        { id: 'plugin:fresh', enabled: true, scope: 'all', align: 'right' },
      ],
      providers: [
        {
          kind: 'fresh',
          title: { 'zh-CN': '新插件', en: 'Fresh Plugin' },
          settings: { type: 'object', properties: {} },
          scope: 'all',
          cacheScope: 'global',
          minIntervalSec: 30,
          usesNetwork: false,
          supportsCheck: false,
          values: {},
          secretsSet: [],
          ready: true,
        },
      ],
    })
    vi.spyOn(api, 'getStatusBarSettings')
      .mockResolvedValueOnce(initial)
      .mockResolvedValueOnce(afterPluginChange)
    const saveSpy = vi.spyOn(api, 'saveStatusBarSettings').mockImplementation(async (input) => ({
      enabled: input.enabled,
      entries: input.entries,
      providers: afterPluginChange.providers,
    }))

    const wrapper = mount(StatusBarSettingsView, { attachTo: document.body })
    wrappers.push(wrapper)
    await flushPromises()

    const vm = wrapper.vm as unknown as { dirty: boolean; save: () => Promise<boolean> }
    expect(vm.dirty).toBe(false)

    // Remove the saved-but-unloaded entry in draft.
    await wrapper
      .find('[data-status-bar-entry="plugin:gone"] button[aria-label="移除"]')
      .trigger('click')
    await flushPromises()
    expect(vm.dirty).toBe(true)

    // Simulate disabling unsaved plugin:quota and enabling plugin:fresh on the Plugins tab.
    pluginsChanged()
    await flushPromises()

    // Invalidated unsaved plugin:quota must be removed; draft removal of plugin:gone must not be undone; plugin:fresh must be appended.
    expect(wrapper.find('[data-status-bar-entry="plugin:quota"]').exists()).toBe(false)
    expect(wrapper.find('[data-status-bar-entry="plugin:gone"]').exists()).toBe(false)
    expect(wrapper.find('[data-status-bar-entry="plugin:fresh"]').exists()).toBe(true)
    expect(vm.dirty).toBe(true)

    const ok = await vm.save()
    expect(ok).toBe(true)
    expect(saveSpy).toHaveBeenCalledTimes(1)
    const savedIds = saveSpy.mock.calls[0]![0].entries.map((entry) => entry.id)
    expect(savedIds).not.toContain('plugin:quota')
    expect(savedIds).not.toContain('plugin:gone')
    expect(savedIds).toContain('plugin:fresh')
    expect(vm.dirty).toBe(false)
  })
})

describe('status bar response ordering', () => {
  test.each([false, true])(
    'an old refresh cannot replace a newer update (cleared: %s)',
    async (empty) => {
      const old = Promise.withResolvers<Awaited<ReturnType<typeof api.refreshStatusBar>>>()
      const update = {
        conversationId: 'C',
        projectId: 'P',
        updatedAt: 200,
        items: empty ? [] : [makeItem({ id: 'rate', text: 'new' })],
      }
      vi.spyOn(api, 'refreshStatusBar')
        .mockReturnValueOnce(old.promise)
        .mockResolvedValueOnce({ ok: true, update })
      const pending = refreshConversationStatusBar('C')
      await refreshConversationStatusBar('C')
      old.resolve({
        ok: true,
        update: { ...update, updatedAt: 100, items: [makeItem({ id: 'rate', text: 'old' })] },
      })
      await pending
      expect(state.statusBar.C?.items ?? []).toEqual(update.items)
    },
  )

  test('a quick settings read cannot roll back a saved toggle', async () => {
    const read = Promise.withResolvers<StatusBarSettings>()
    vi.spyOn(api, 'getStatusBarSettings').mockReturnValue(read.promise)
    const pending = refreshStatusBarSettings()
    const saved = makeSettings()
    saved.entries[0]!.enabled = false
    applyStatusBarSettings(saved)
    const old = makeSettings()
    old.entries[0]!.enabled = true
    read.resolve(old)
    await pending
    expect(state.statusBarSettings?.entries[0]?.enabled).toBe(false)
  })

  test('editing the master switch during save keeps the dialog dirty and allows another save', async () => {
    const ack = Promise.withResolvers<StatusBarSettings>()
    vi.spyOn(api, 'getStatusBarSettings').mockResolvedValue(makeSettings())
    const save = vi
      .spyOn(api, 'saveStatusBarSettings')
      .mockReturnValueOnce(ack.promise)
      .mockResolvedValue(makeSettings())
    const wrapper = mount(StatusBarSettingsView, { attachTo: document.body })
    wrappers.push(wrapper)
    await flushPromises()
    const master = wrapper.get('.sb-master [role="switch"]')
    await master.trigger('click')
    const pending = wrapper.vm.save()
    expect(save.mock.calls[0]?.[0].enabled).toBe(false)
    await master.trigger('click')
    ack.resolve(makeSettings({ enabled: false }))
    const close = await pending
    await flushPromises()
    expect(master.attributes('aria-checked')).toBe('true')
    expect(wrapper.vm.dirty).toBe(true)
    expect(close).toBe(false)
    expect(await wrapper.vm.save()).toBe(true)
    expect(save.mock.calls[1]?.[0].enabled).toBe(true)
    expect(wrapper.vm.dirty).toBe(false)
  })
})
