// @vitest-environment happy-dom
import type { DelegationPlan } from '@ariadne/core'
import { mount } from '@vue/test-utils'
import { expect, test } from 'vitest'
import DelegationTodo from './DelegationTodo.vue'

const group: DelegationPlan = {
  type: 'steps',
  title: '画板组件库 · 默认手形工具',
  items: [
    { title: 'PR 已合并', status: 'done', description: 'https://example.org/board/pull/42' },
    { title: '等待发布', status: 'waiting', description: null },
  ],
}

test('the collapsed summary yields to the same step in the expanded coordinator plan', async () => {
  const wrapper = mount(DelegationTodo, {
    props: { groups: [group], todo: [{ label: '验证拖动行为', status: 'pending' }], live: false },
  })
  const heading = wrapper.get('button')
  expect(heading.attributes('aria-expanded')).toBe('false')
  expect(heading.get('.summary').text()).toBe('等待发布')
  expect(heading.find('.waiting').exists()).toBe(true)
  await heading.trigger('click')
  expect(heading.get('.summary').attributes('aria-hidden')).toBe('true')
  const plans = wrapper.get('.plans')
  expect(plans.text()).toContain('等待发布')
  expect(plans.text()).toContain('验证拖动行为')
  expect(plans.get('a').attributes('href')).toBe('https://example.org/board/pull/42')
  expect(plans.get('a').text()).toBe('#42')
  await heading.trigger('click')
  await wrapper.setProps({
    groups: [
      { ...group, items: [{ title: '需要处理', status: 'failed', description: '等待审批' }] },
      group,
    ],
  })
  expect(heading.get('.summary').attributes('aria-hidden')).toBe('false')
  expect(heading.get('.summary').text()).toBe('需要处理')
  expect(heading.text()).toContain('+1')
  expect(heading.find('.blocked').exists()).toBe(true)
  await wrapper.setProps({
    groups: [{ ...group, items: [{ title: '处理中', status: 'current', description: null }] }],
  })
  expect(heading.find('.dou-status-dot').exists()).toBe(true)
  wrapper.unmount()
})
