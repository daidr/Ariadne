// @vitest-environment happy-dom
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { mount } from '@vue/test-utils'
import { DouPopconfirm, DouToastViewport, toast } from 'dou-ui'
import { expect, test, vi } from 'vitest'
import { h, nextTick, reactive } from 'vue'
import ProjectSearch from './components/ProjectSearch.vue'
import { state } from './store'

const style = (selector: string) => getComputedStyle(document.querySelector(selector)!)

test('an open worktree confirmation follows changing safe insets without a window resize', async () => {
  const insets = reactive({ left: 0, right: 0 })
  const dialog = mount(DouPopconfirm, {
    attachTo: document.body,
    props: { title: '移除工作区？', open: true, width: 320 },
    slots: { default: () => h('button', '移除') },
    global: { provide: { 'dou-floating-insets': insets } },
  })
  try {
    await nextTick()
    const panel = document.querySelector<HTMLElement>('.dou-popconfirm')!
    const anchor = vi.spyOn(dialog.get('button').element, 'getBoundingClientRect')
    anchor.mockReturnValue(new DOMRect(324, 300, 28, 28))
    vi.spyOn(document.documentElement, 'clientWidth', 'get').mockReturnValue(466)
    const width = vi.spyOn(panel, 'offsetWidth', 'get').mockReturnValue(320)

    insets.right = 84
    await nextTick()
    expect(panel.style.left).toBe('54px') // 466 - 84 - 8 - 320
    insets.right = 0
    await nextTick()
    expect(panel.style.left).toBe('138px')
    anchor.mockReturnValue(new DOMRect(90, 300, 28, 28))
    insets.left = 84
    await nextTick()
    expect(panel.style.left).toBe('92px')

    // A side placement that would only fit behind the rail needs to flip.
    anchor.mockReturnValue(new DOMRect(281, 300, 28, 28))
    width.mockReturnValue(100)
    insets.left = 0
    await dialog.setProps({ placement: 'right' })
    expect(panel.dataset.placement).toBe('right')
    insets.right = 84
    await nextTick()
    expect(panel.dataset.placement).toBe('left')
  } finally {
    dialog.unmount()
    vi.restoreAllMocks()
  }
})

test.each(['0px', '84px'])('search and toast stacks respect a %s right inset', async (right) => {
  const sheet = document.createElement('style')
  sheet.textContent = `${readFileSync(resolve(import.meta.dirname, 'pwa.css'), 'utf8')}
    :root { --ariadne-safe-left: 0px; --ariadne-safe-right: ${right}; }`
  document.head.append(sheet)
  const search = mount(ProjectSearch, { attachTo: document.body })
  const viewport = mount(DouToastViewport)
  try {
    state.searchOpen = true
    toast.loading('Connecting')
    toast.loading('Saving', { placement: 'bottom-right' })
    await nextTick()
    const dialog = style('.dou-command-dialog')
    const top = style('.dou-toast--top')
    expect(dialog.marginRight).toBe(right)
    expect(dialog.maxWidth).toBe(`calc(100% - 0px - ${right})`)
    expect(top.maxWidth).toBe(dialog.maxWidth)
    expect(top.left).toBe(`calc((100% + 0px - ${right}) / 2)`)
    expect(style('.dou-toast--bottom-right').right).toBe(right)
  } finally {
    state.searchOpen = false
    toast.closeAll()
    viewport.unmount()
    search.unmount()
    sheet.remove()
  }
})
