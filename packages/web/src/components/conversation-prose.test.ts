// @vitest-environment happy-dom
import { mount } from '@vue/test-utils'
import { DouMarkdown } from 'dou-ui'
import { expect, test, vi } from 'vitest'
import { compileStyle } from 'vue/compiler-sfc'
import source from './ConversationPanel.vue?raw'

test('appending a wide block does not remove the measure of earlier list or quote text', async () => {
  // Vitest skips SFC styles. Compile :deep() and check the cascade on DouUI's real markup.
  const sheet = document.createElement('style')
  sheet.textContent = compileStyle({
    filename: 'ConversationPanel.vue',
    source: source.match(/<style scoped>([\s\S]*?)<\/style>/)![1]!,
    scoped: true,
    id: 'data-v-prose',
  }).code
  const host = document.createElement('div')
  host.className = 'conversation-list'
  host.setAttribute('data-v-prose', '')
  document.body.append(sheet, host)
  const text = '字'.repeat(100)
  const content = `1. ${text}\n2. 示例`
  const wrapper = mount(DouMarkdown, { attachTo: host, props: { content, smooth: false } })
  const style = (selector: string) => getComputedStyle(wrapper.get(selector).element)
  try {
    const measure = style('li').getPropertyValue('max-inline-size')
    expect(measure).toContain('em')
    const code = '   ~~~ts\n   const n = 1\n   ~~~'
    const quote = `> ${text}\n>\n> | A |\n> |---|\n> | 1 |`
    await wrapper.setProps({ content: [content, code, quote].join('\n\n') })
    await vi.waitFor(() =>
      expect(wrapper.find('blockquote .dou-markdown__table').exists()).toBe(true),
    )
    expect(style('li').getPropertyValue('max-inline-size')).toBe(measure)
    expect(style('li .dou-markdown__code').getPropertyValue('min-inline-size')).toBe('100cqi')
    expect(style('blockquote > p').getPropertyValue('max-inline-size')).toContain('em')
    expect(
      style('blockquote .dou-markdown__table').getPropertyValue('max-inline-size'),
    ).not.toContain('em')
  } finally {
    wrapper.unmount()
    host.remove()
    sheet.remove()
  }
})
