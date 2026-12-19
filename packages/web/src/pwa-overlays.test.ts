// @vitest-environment happy-dom
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { mount } from '@vue/test-utils'
import { DouToastViewport, toast } from 'dou-ui'
import { expect, test } from 'vitest'
import { nextTick } from 'vue'
import ProjectSearch from './components/ProjectSearch.vue'
import { state } from './store'

const style = (selector: string) => getComputedStyle(document.querySelector(selector)!)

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
