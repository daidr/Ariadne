// @vitest-environment happy-dom
import { effectScope, nextTick, shallowRef } from 'vue'
import { expect, test, vi } from 'vitest'
import { useTabReveal } from './tab-reveal'

test('reveal the whole tab on selection and resize without disturbing manual scrolling', async () => {
  const list = document.createElement('div')
  const tab = list.appendChild(document.createElement('div'))
  tab.className = 'selected'
  tab.appendChild(document.createElement('button'))
  let width = 260
  let left = 180
  Object.defineProperty(list, 'clientWidth', { get: () => width })
  list.getBoundingClientRect = () => new DOMRect(10, 0, width, 42)
  tab.getBoundingClientRect = () => new DOMRect(10 + left - list.scrollLeft, 5, 110, 32)
  const strip = shallowRef<HTMLElement>()
  const selected = shallowRef('last')
  const scope = effectScope()
  let resize: () => void
  const disconnect = vi.fn()
  vi.stubGlobal(
    'ResizeObserver',
    class {
      constructor(callback: () => void) {
        resize = callback
      }
      observe() {}
      disconnect = disconnect
    },
  )
  try {
    scope.run(() =>
      useTabReveal(
        () => strip.value,
        () => selected.value,
        () => 3,
        '.selected',
      ),
    )
    strip.value = list
    await nextTick()
    expect(list.scrollLeft).toBe(30)
    list.scrollLeft = 0
    await nextTick()
    expect(list.scrollLeft).toBe(0)
    width = 200
    resize!()
    expect(list.scrollLeft).toBe(90)
    left = 0
    selected.value = 'first'
    await nextTick()
    expect(list.scrollLeft).toBe(0)
    expect(list.scrollTop).toBe(0)
    disconnect.mockClear()
    scope.stop()
    expect(disconnect).toHaveBeenCalledOnce()
  } finally {
    scope.stop()
    vi.unstubAllGlobals()
  }
})
