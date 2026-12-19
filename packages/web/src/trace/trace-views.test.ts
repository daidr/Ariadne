// @vitest-environment happy-dom
import type { TraceRequestDetail, TraceTurn } from '@ariadne/core'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { DouConfigProvider } from 'dou-ui'
import { afterEach, describe, expect, test, vi } from 'vitest'
import { defineComponent, h, nextTick } from 'vue'
import { api } from '../api'
import { douLocale, t } from '../i18n'
import TraceMessages from './TraceMessages.vue'
import TraceView from './TraceView.vue'

const wrappers: VueWrapper[] = []

afterEach(() => {
  while (wrappers.length) wrappers.pop()!.unmount()
  document.body.innerHTML = ''
  vi.restoreAllMocks()
})

function mountWithProvider(render: () => ReturnType<typeof h>) {
  const Host = defineComponent({
    setup() {
      return () => h(DouConfigProvider, { locale: douLocale.value }, render)
    },
  })
  const wrapper = mount(Host, { attachTo: document.body })
  wrappers.push(wrapper)
  return wrapper
}

describe('TraceMessages lazy collapsed rendering', () => {
  test('defers JSON serialization and DOM mounting for collapsed messages and tools until opened', async () => {
    const toolsPayload = [
      {
        name: 'big_tool',
        description: 'Huge schema payload',
        parameters: { type: 'object', properties: { query: { type: 'string' } } },
      },
    ]
    const detail: TraceRequestDetail = {
      effort: null,
      systemChanged: false,
      newFrom: 2,
      body: null,
      call: null,
      messages: [
        { role: 'system', content: 'SYSTEM_PROMPT_LARGE_BODY' },
        { role: 'user', content: 'OLD_USER_MESSAGE_COLLAPSED' },
        { role: 'user', content: 'NEW_USER_MESSAGE_OPEN' },
      ],
      tools: toolsPayload,
    }

    const stringifySpy = vi.spyOn(JSON, 'stringify')
    const wrapper = mountWithProvider(() => h(TraceMessages, { detail }))
    await nextTick()

    // Only the new message (index 2 >= newFrom) mounts its <pre>; collapsed items and tools do not.
    const initialPres = wrapper.findAll('pre.trace-input-text')
    expect(initialPres).toHaveLength(1)
    expect(initialPres[0]!.text()).toBe('NEW_USER_MESSAGE_OPEN')
    expect(stringifySpy.mock.calls.some((call) => call[0] === toolsPayload)).toBe(false)

    // Expand the tools item: JSON.stringify runs once and mounts the tools <pre>.
    const triggers = wrapper.findAll('button[aria-expanded]')
    expect(triggers).toHaveLength(4)
    const toolsTrigger = triggers.at(-1)!
    await toolsTrigger.trigger('click')
    await nextTick()

    expect(stringifySpy.mock.calls.filter((call) => call[0] === toolsPayload)).toHaveLength(1)
    expect(wrapper.findAll('pre.trace-input-text')).toHaveLength(2)
    expect(wrapper.findAll('pre.trace-input-text')[1]!.text()).toContain('"big_tool"')

    // Collapse tools again: <pre> unmounts from DOM.
    await toolsTrigger.trigger('click')
    await nextTick()
    expect(wrapper.findAll('pre.trace-input-text')).toHaveLength(1)

    // Re-expand tools: reuses cached formatted text without re-calling JSON.stringify.
    await toolsTrigger.trigger('click')
    await nextTick()
    expect(stringifySpy.mock.calls.filter((call) => call[0] === toolsPayload)).toHaveLength(1)
    expect(wrapper.findAll('pre.trace-input-text')).toHaveLength(2)

    // Expand collapsed system message (index 0) and then collapse it again.
    await triggers[0]!.trigger('click')
    await nextTick()
    expect(wrapper.findAll('pre.trace-input-text').map((el) => el.text())).toContain(
      'SYSTEM_PROMPT_LARGE_BODY',
    )

    await triggers[0]!.trigger('click')
    await nextTick()
    expect(wrapper.findAll('pre.trace-input-text').map((el) => el.text())).not.toContain(
      'SYSTEM_PROMPT_LARGE_BODY',
    )
  })
})

describe('TraceView native DouTable tree virtualization', () => {
  test('renders only a visible window of tree rows for large traces and keeps folding functional', async () => {
    const turns: TraceTurn[] = Array.from({ length: 60 }, (_, idx) => {
      const seq = idx + 1
      const base = 1_700_000_000_000 + idx * 5_000
      return {
        turnId: `turn_${seq}`,
        seq,
        model: 'claude-sonnet',
        startedAt: base,
        finishedAt: base + 2_000,
        outcome: 'completed',
        error: null,
        usage: { input: 200, output: 80 },
        items: [
          {
            kind: 'request',
            seq: seq * 10 + 1,
            number: 1,
            purpose: 'step',
            startedAt: base + 100,
            finishedAt: base + 800,
            provider: 'anthropic',
            model: 'claude-sonnet',
            effort: null,
            firstOutputAt: base + 200,
            finish: 'tool-calls',
            usage: { input: 100, output: 40 },
            reasoning: [],
            text: '',
            toolCalls: [
              {
                id: `tc_${seq}`,
                name: 'read_file',
                arguments: '{"path":"a.go"}',
                startedAt: base + 850,
                result: {
                  finishedAt: base + 1_100,
                  isError: false,
                  content: 'ok',
                  files: [],
                },
              },
            ],
          },
        ],
      }
    })

    vi.spyOn(api, 'getTrace').mockResolvedValue({ turns, more: false })

    const wrapper = mountWithProvider(() =>
      h(TraceView, { conversationId: 'conv_trace_1', name: 'Trace 测试' }),
    )
    await flushPromises()
    await nextTick()

    // 60 turns + 60 requests + 60 tools = 180 visible tree rows; virtual table renders only a viewport window.
    const table = wrapper.findComponent({ name: 'DouTable' })
    expect(table.exists()).toBe(true)
    expect(table.props('virtual')).toBe(true)
    const renderedRows = wrapper.findAll('tr[data-row-key]')
    expect(renderedRows.length).toBeGreaterThan(0)
    expect(renderedRows.length).toBeLessThan(60)

    // Folding the first turn removes its child request row from the rendered tree.
    const firstTurnKey = turns[0]!.turnId
    const firstItem = turns[0]!.items[0]!
    const firstChildKey = firstItem.kind === 'request' ? String(firstItem.seq) : ''
    expect(wrapper.find(`tr[data-row-key="${firstChildKey}"]`).exists()).toBe(true)
    await wrapper.get(`tr[data-row-key="${firstTurnKey}"] .dou-table__toggle`).trigger('click')
    await nextTick()
    expect(wrapper.find(`tr[data-row-key="${firstChildKey}"]`).exists()).toBe(false)
  })
})

function turn(seq: number): TraceTurn {
  return {
    turnId: 'turn_' + seq,
    seq,
    model: 'demo',
    startedAt: seq * 1000,
    finishedAt: seq * 1000 + 500,
    outcome: 'completed',
    error: null,
    usage: { input: 1, output: 1 },
    items: [],
  }
}

describe('TraceView history pagination', () => {
  test.each(['alert', 'toolbar'])(
    'retries the failed history page from the %s and clears the error',
    async (entry) => {
      const get = vi
        .spyOn(api, 'getTrace')
        .mockResolvedValueOnce({ turns: [turn(11), turn(20)], more: true })
        .mockRejectedValueOnce(new Error('offline'))
        .mockResolvedValueOnce({ turns: [turn(1)], more: false })
      const wrapper = mountWithProvider(() => h(TraceView, { conversationId: 'trace' }))
      await flushPromises()
      const earlier = () =>
        wrapper.findAll('button').find((button) => button.text() === t('trace.earlier'))
      await earlier()!.trigger('click')
      await flushPromises()
      expect(wrapper.get('.trace-problem').text()).toContain('offline')
      const retry = entry === 'alert' ? wrapper.get('.trace-problem button') : earlier()!
      await retry.trigger('click')
      await flushPromises()
      expect(get.mock.calls[2]?.[1]).toMatchObject({ before: 11 })
      expect(wrapper.find('.trace-problem').exists()).toBe(false)
      expect(earlier()).toBeUndefined()
    },
  )
})

test('a successful live refresh leaves a failed history page retryable', async () => {
  const get = vi
    .spyOn(api, 'getTrace')
    .mockResolvedValueOnce({ turns: [turn(11), turn(20)], more: true })
    .mockRejectedValueOnce(new Error('offline'))
    .mockResolvedValueOnce({ turns: [turn(20), turn(21)], more: false })
    .mockResolvedValueOnce({ turns: [turn(1)], more: false })
  const wrapper = mountWithProvider(() => h(TraceView, { conversationId: 'trace' }))
  await flushPromises()
  await wrapper
    .findAll('button')
    .find((button) => button.text() === t('trace.earlier'))!
    .trigger('click')
  await flushPromises()
  document.dispatchEvent(new Event('visibilitychange'))
  await flushPromises()
  expect(get.mock.calls[2]?.[1]).toMatchObject({ from: 20 })
  await wrapper.get('.trace-problem button').trigger('click')
  await flushPromises()
  expect(get.mock.calls[3]?.[1]).toMatchObject({ before: 11 })
  expect(wrapper.find('.trace-problem').exists()).toBe(false)
})
