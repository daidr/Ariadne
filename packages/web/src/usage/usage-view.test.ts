// @vitest-environment happy-dom
import { create } from '@bufbuild/protobuf'
import { GetUsageResponseSchema } from '@ariadne/proto'
import { mount, flushPromises } from '@vue/test-utils'
import type { TableColumn } from 'dou-ui'
import { afterEach, expect, test, vi } from 'vitest'
import { nextTick, reactive } from 'vue'
import { createMemoryHistory } from 'vue-router'
import { api } from '../api'
import { state } from '../store'
import { createWorkspaceRouter, workspaceLocation } from '../workspace-route'
import { usageState, usageReport } from './report'
import UsageView from './UsageView.vue'
import UsageTable from './UsageTable.vue'

const sample = (amount: bigint) => {
  const stats = { count: 1n, input: amount, output: 5n, cached: 1n, usdCount: 1n, usd: 1.75 }
  return usageReport(
    create(GetUsageResponseSchema, {
      through: amount,
      summary: stats,
      buckets: [stats],
      groups: [{ key: 'thread', projectId: 'p', title: 'Testing', stats }],
    }),
  )
}
const oldShowCost = state.showCost
afterEach(() => {
  state.showCost = oldShowCost
  vi.restoreAllMocks()
})

test('changing scope cancels stale reads and pins the same snapshot for drill-down', async () => {
  const first = Promise.withResolvers<ReturnType<typeof sample>>()
  const get = vi
    .spyOn(api, 'getUsage')
    .mockReturnValueOnce(first.promise)
    .mockResolvedValue(sample(120n))
  const router = createWorkspaceRouter(createMemoryHistory(), { render: () => null })
  await router.push('/usage')
  const view = reactive(usageState())
  state.showCost = true
  const wrapper = mount(UsageView, {
    props: { view, narrow: false },
    global: { plugins: [router], stubs: { DouChart: true } },
  })
  try {
    const initial = get.mock.calls[0]!
    expect(initial[0]).toMatchObject({ projectId: '', group: 'conversation' })
    view.projectId = 'p'
    await flushPromises()
    expect(initial[1]?.aborted).toBe(true)
    first.resolve(sample(3000n))
    await flushPromises()
    expect(view.through).toBe(120)
    expect(wrapper.text()).toContain('125')
    expect(wrapper.text()).toContain('$1.75')
    view.metric = 'cost'
    await nextTick()
    expect(get).toHaveBeenCalledTimes(2)
    state.showCost = false
    await nextTick()
    expect(wrapper.text()).not.toContain('$1.75')
    expect(wrapper.find('[aria-label="花费显示设置"]').exists()).toBe(false)
    view.selected = 0
    await flushPromises()
    expect(get.mock.calls.at(-1)?.[0]).toMatchObject({ selected: 0, through: 120, projectId: 'p' })
    view.conversationId = 'thread'
    await flushPromises()
    expect(get.mock.calls.at(-1)?.[0]).toMatchObject({
      group: 'turn',
      conversationId: 'thread',
      through: 120,
      selected: 0,
      projectId: 'p',
    })
  } finally {
    wrapper.unmount()
  }
})

test('a direct conversation retries its failed summary from the drawer before requesting turns', async () => {
  const router = createWorkspaceRouter(createMemoryHistory(), { render: () => null })
  await router.push('/usage?conversation=thread')
  const { main } = workspaceLocation(router.currentRoute.value)
  if (main.kind !== 'usage') throw Error('missing usage view')
  const view = reactive(main.usage)
  const next = Promise.withResolvers<ReturnType<typeof sample>>()
  const get = vi
    .spyOn(api, 'getUsage')
    .mockRejectedValueOnce(new Error('offline'))
    .mockReturnValueOnce(next.promise)
    .mockRejectedValueOnce(new Error('turns offline'))
    .mockResolvedValue(sample(99n))
  const wrapper = mount(UsageView, {
    attachTo: document.body,
    props: { view, narrow: true },
    global: { plugins: [router], stubs: { DouChart: true, transition: true } },
  })
  try {
    await flushPromises()
    const drawer = document.querySelector('[role=dialog]')
    const retry = () => {
      expect(drawer?.textContent).toContain('用量加载失败')
      const button = [...(drawer?.querySelectorAll('button') ?? [])].find((el) =>
        el.textContent?.includes('重试'),
      )
      expect(button).toBeDefined()
      button!.click()
    }
    expect(drawer?.textContent).not.toContain('协调器')
    retry()
    await flushPromises()
    expect(get).toHaveBeenCalledTimes(2)
    expect(get.mock.calls[1]?.[0]).toEqual(get.mock.calls[0]?.[0])
    expect(view.conversationId).toBe('thread')
    next.resolve(sample(99n))
    await flushPromises()
    expect(get).toHaveBeenCalledTimes(3)
    expect(get.mock.calls[2]?.[0]).toMatchObject({
      group: 'turn',
      through: 99,
      conversationId: 'thread',
    })
    expect(drawer?.textContent).toContain('Testing')
    retry()
    await flushPromises()
    expect(get).toHaveBeenCalledTimes(4)
    expect(get.mock.calls[3]?.[0]).toEqual(get.mock.calls[2]?.[0])
    expect(view.conversationId).toBe('thread')
    expect(drawer?.textContent).toContain('104')
  } finally {
    wrapper.unmount()
  }
})

test('sorts a CNY-only selection by the displayed amount even with USD selected on the trend', async () => {
  const report = usageReport(
    create(GetUsageResponseSchema, {
      summary: {},
      groups: [3, 1, 5].map((cny, i) => ({
        key: String(i),
        at: BigInt(i),
        title: String(cny),
        stats: { count: 1n, cnyCount: 1n, cny },
      })),
    }),
  )
  const table = mount(UsageTable, {
    props: {
      data: report.groups,
      compact: false,
      scope: '',
      group: 'conversation',
      list: { page: 1, sort: { key: 'cost', order: 'asc' } },
      display: { metric: 'tokens', currency: 'USD', rate: null, fees: true },
    },
  })
  try {
    const ordered = () => table.findAll('.name').map((row) => row.text())
    expect(ordered()).toEqual(['1', '3', '5'])
    await table.setProps({ list: { page: 1, sort: { key: 'cost', order: 'desc' } } })
    expect(ordered()).toEqual(['5', '3', '1'])
    const mixed = report.groups.map((g, i) =>
      i === 0 ? { ...g, stats: { ...g.stats, usdCount: 1 } } : g,
    )
    await table.setProps({ data: mixed })
    const columns = table.getComponent({ name: 'DouTable' }).props('columns') as TableColumn[]
    expect(columns.find((c) => c.key === 'cost')?.sortable).toBe(false)
  } finally {
    table.unmount()
  }
})
