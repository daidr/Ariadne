// @vitest-environment happy-dom
import { afterEach, describe, expect, test } from 'vitest'
import { effectScope, nextTick, ref, shallowRef } from 'vue'
import { useHeaderScroll } from './header-scroll'

function viewport() {
  const list = document.createElement('div')
  Object.defineProperties(list, { scrollHeight: { value: 1400 }, clientHeight: { value: 600 } })
  list.scrollTop = 400
  return list
}

function setup() {
  const list = shallowRef(viewport())
  const pinned = ref(false)
  const hidden = ref(false)
  const scope = effectScope()
  scope.run(() =>
    useHeaderScroll(
      () => list.value,
      () => pinned.value,
      hidden,
    ),
  )
  function wheel(deltaY: number, extra: WheelEventInit = {}) {
    const event = new WheelEvent('wheel', { deltaY, ...extra })
    if (extra.ctrlKey) Object.defineProperty(event, 'ctrlKey', { value: true })
    list.value.dispatchEvent(event)
  }
  function finger(type: 'touchstart' | 'touchmove', clientY: number, clientX = 10) {
    list.value.dispatchEvent(Object.assign(new Event(type), { touches: [{ clientX, clientY }] }))
  }
  return { list, pinned, hidden, wheel, finger, scope }
}

describe('coordinator header', () => {
  afterEach(() => document.body.replaceChildren())

  test('folds after 40px, unfolds after 16px and ignores horizontal movement and bounce', ({
    onTestFinished,
  }) => {
    const { list, hidden, finger, scope } = setup()
    onTestFinished(() => scope.stop())
    finger('touchstart', 300)
    finger('touchmove', 247, 190)
    finger('touchmove', 220, 190)
    expect(hidden.value).toBe(false)
    finger('touchmove', 207, 190)
    expect(hidden.value).toBe(true)
    finger('touchmove', 213, 190)
    expect(hidden.value).toBe(true)
    finger('touchmove', 223, 190)
    expect(hidden.value).toBe(false)
    list.value.scrollTop = 800
    finger('touchmove', 130, 190)
    expect(hidden.value).toBe(false)
  })

  test('programmatic scrolling cannot fold the header, reaching the top always restores it', ({
    onTestFinished,
  }) => {
    const { list, hidden, wheel, scope } = setup()
    onTestFinished(() => scope.stop())
    list.value.scrollTop += 300
    list.value.dispatchEvent(new Event('scroll'))
    wheel(60, { ctrlKey: true })
    wheel(50, { deltaX: 90 })
    expect(hidden.value).toBe(false)
    wheel(3, { deltaMode: 1 })
    expect(hidden.value).toBe(true)
    list.value.scrollTop = 400
    list.value.dispatchEvent(new Event('scroll'))
    expect(hidden.value).toBe(true)
    list.value.scrollTop = 0
    list.value.dispatchEvent(new Event('scroll'))
    expect(hidden.value).toBe(false)
  })

  test('restores controls for popovers, keyboard users and new conversations, then detaches', async ({
    onTestFinished,
  }) => {
    const { list, pinned, hidden, wheel, scope } = setup()
    onTestFinished(() => scope.stop())
    wheel(45)
    pinned.value = true
    await nextTick()
    wheel(60)
    expect(hidden.value).toBe(false)
    pinned.value = false
    await nextTick()
    wheel(60)
    expect(hidden.value).toBe(true)
    const old = list.value
    list.value = viewport()
    await nextTick()
    old.dispatchEvent(new WheelEvent('wheel', { deltaY: 60 }))
    expect(hidden.value).toBe(false)
    wheel(40)
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Tab' }))
    expect(hidden.value).toBe(false)
    wheel(40)
    const input = document.body.appendChild(document.createElement('textarea'))
    input.focus()
    wheel(60)
    expect(hidden.value).toBe(false)
    input.blur()
    scope.stop()
    wheel(60)
    expect(hidden.value).toBe(false)
  })
})
