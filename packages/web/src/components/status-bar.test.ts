// @vitest-environment happy-dom
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { api, type StatusBarItemView, type StatusBarSettings } from '../api'
import { locale } from '../i18n'
import { openSettingsKey } from '../open-settings'
import { state } from '../store'
import ConversationStatusBar from './ConversationStatusBar.vue'
import StatusBarSettingsView from './StatusBarSettings.vue'
import { computeVisibleStatusBarItems, defaultBuiltinEntries } from './status-bar-meta'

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
          id: 'builtin.tps',
          text: '58.4 tok/s',
          tone: 'primary',
          dot: true,
          streaming: true,
          icon: 'gauge',
          detail: {
            title: '输出速率',
            rows: [{ label: '当前', value: '58.4 tok/s', tone: 'primary' }],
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
    const tpsEl = wrapper.find('[data-status-bar-item="builtin.tps"]')
    expect(tpsEl.text()).toContain('58.4 tok/s')
    expect(tpsEl.classes()).toContain('is-primary')
    expect(tpsEl.classes()).toContain('is-streaming')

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

    // Open quick config popover, toggle TTFT off, verify immediate save.
    await wrapper.find('[data-status-bar-config]').trigger('click')
    await flushPromises()
    const ttftSwitch = document.body.querySelector<HTMLButtonElement>(
      'button[role="switch"][aria-label="TTFT 首字延迟"]',
    )
    expect(ttftSwitch).toBeTruthy()
    ttftSwitch!.click()
    await flushPromises()
    expect(saveSpy).toHaveBeenCalledTimes(1)
    const savedTTFT = saveSpy.mock.calls[0]![0].entries.find((e) => e.id === 'builtin.ttft')
    expect(savedTTFT?.enabled).toBe(false)

    // Global disable hides the bar completely.
    state.statusBarSettings = makeSettings({ enabled: false })
    await flushPromises()
    expect(wrapper.find('[data-conversation-status-bar]').exists()).toBe(false)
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

    // Move second entry (builtin.tps) up to become first.
    const tpsRow = wrapper.find('[data-status-bar-entry="builtin.tps"]')
    await tpsRow.find('button[aria-label="上移"]').trigger('click')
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
})
