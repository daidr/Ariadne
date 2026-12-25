// @vitest-environment happy-dom
import { mount } from '@vue/test-utils'
import { afterEach, expect, test, vi } from 'vitest'
import { nextTick } from 'vue'
import BrowserSurface from './BrowserSurface.vue'
import { browserSession, type BrowserTab } from './live'

vi.mock('../store', () => ({ state: { detail: { project: {} } }, composerFor: () => ({}) }))
vi.mock('../components/attachments', () => ({ useAttachments: () => ({}) }))
vi.mock('../rpc', () => ({ getToken: () => 'test-token' }))

afterEach(() => {
  vi.useRealTimers()
})

function surface(touch = false) {
  const session = browserSession()
  session.image.value = 'live.jpg'
  const send = vi.spyOn(session, 'send').mockReturnValue(true)
  const tab = { width: 1000, height: 600, touch } as BrowserTab
  const wrapper = mount(BrowserSurface, {
    props: {
      session,
      tab,
      marking: true,
      phone: touch,
      actualSize: false,
      conversationId: 'test',
      actions: [],
    },
    global: {
      stubs: {
        DouContextMenu: { inheritAttrs: false, template: '<slot />' },
        DouPopover: {
          inheritAttrs: false,
          props: ['open'],
          template: '<slot /><slot v-if="open" name="content" />',
        },
        ExcerptForm: { inheritAttrs: false, template: '<slot name="source" />' },
      },
    },
  })
  const viewport = wrapper.get('.viewport').element
  viewport.setPointerCapture = vi.fn()
  viewport.getBoundingClientRect = () => new DOMRect(10, 20, 500, 300)
  function pointer(type: string, x: number, y: number, init: PointerEventInit = {}) {
    viewport.dispatchEvent(
      new PointerEvent(type, {
        pointerType: touch ? 'touch' : 'mouse',
        pointerId: 1,
        isPrimary: true,
        clientX: x + 10,
        clientY: y + 20,
        bubbles: true,
        ...init,
      }),
    )
  }
  async function reply() {
    session.capture.value = {
      image: 'capture.jpg',
      info: {
        ...tab,
        url: 'https://example.org',
        rect: { x: 0, y: 0, w: 50, h: 30, tag: 'button' },
      },
    }
    await nextTick()
  }
  return { wrapper, session, send, pointer, reply }
}

test('hover inspects the latest point and a slight wobble selects the pressed element on release', async ({
  onTestFinished,
}) => {
  const { wrapper, session, send, pointer, reply } = surface()
  onTestFinished(() => wrapper.unmount())
  vi.useFakeTimers()
  vi.advanceTimersByTime(1)
  pointer('pointermove', 10, 10)
  vi.advanceTimersByTime(25)
  pointer('pointermove', 20, 15)
  vi.advanceTimersByTime(10)
  expect(send.mock.calls).toEqual([['inspect', { x: 40, y: 30 }]])
  session.hover.value = { x: 0, y: 0, w: 50, h: 30 }
  await nextTick()
  expect(wrapper.get('.box').attributes('style')).toContain('width: 5%')
  pointer('pointermove', 22, 15)
  pointer('pointerdown', 22, 15)
  pointer('pointermove', 25, 19, { buttons: 1 })
  vi.advanceTimersByTime(50)
  expect(send).toHaveBeenCalledTimes(1)
  pointer('pointerup', 25, 19)
  expect(send).toHaveBeenLastCalledWith('capture', { x: 44, y: 30 })
  await reply()
  expect(wrapper.get('.source').text()).toContain('<button>')
})

test('a reverse touch drag previews immediately and uses the final bounds instead of the screenshot hit test', async ({
  onTestFinished,
}) => {
  const { wrapper, send, pointer, reply } = surface(true)
  onTestFinished(() => wrapper.unmount())
  pointer('pointerdown', 250, 150)
  pointer('pointermove', 200, 120, { buttons: 1 })
  await nextTick()
  expect(wrapper.get('.box').attributes('style')).toContain('width: 10%')
  expect(wrapper.find('.source').exists()).toBe(false)
  expect(send).not.toHaveBeenCalled()
  pointer('pointerup', 150, 90)
  expect(send.mock.calls).toEqual([['capture', {}]])
  await reply()
  expect(wrapper.get('.box').attributes('style')).toContain('left: 30%')
  expect(wrapper.get('.source').text()).toContain('200 × 120')
  expect(wrapper.find('.source strong').exists()).toBe(false)
})

test('a tap dismissing the annotation does not tap the page underneath', async ({
  onTestFinished,
}) => {
  const { wrapper, send, pointer, reply } = surface(true)
  onTestFinished(() => wrapper.unmount())
  pointer('pointerdown', 25, 25)
  pointer('pointerup', 27, 26)
  await reply()
  pointer('pointerdown', 80, 80)
  expect(wrapper.emitted('update:marking')).toEqual([[false]])
  await wrapper.setProps({ marking: false })
  pointer('pointerup', 80, 80)
  expect(send.mock.calls).toEqual([['capture', { x: 50, y: 50 }]])
  pointer('pointerdown', 80, 80)
  pointer('pointerup', 80, 80)
  expect(send.mock.calls.map(([name]) => name)).toEqual(['capture', 'touchStart', 'touchEnd'])
})

test('cancelled, lost and collapsed gestures never select an element or reach the page', async ({
  onTestFinished,
}) => {
  const { wrapper, send, pointer } = surface()
  onTestFinished(() => wrapper.unmount())
  for (const end of ['pointercancel', 'lostpointercapture', 'pointerup']) {
    pointer('pointerdown', 10, 10)
    pointer('pointermove', 50, 50)
    pointer(end, 10, 10)
    await nextTick()
    expect(wrapper.find('.box').exists()).toBe(false)
  }
  pointer('pointerdown', 10, 10)
  window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
  expect(wrapper.emitted('update:marking')).toEqual([[false]])
  await wrapper.setProps({ marking: false })
  pointer('pointermove', 50, 50, { buttons: 1 })
  pointer('pointerup', 50, 50)
  expect(send).not.toHaveBeenCalled()
  pointer('pointerdown', 30, 30)
  pointer('pointerup', 30, 30)
  expect(send.mock.calls.map(([name]) => name)).toEqual(['mousePressed', 'mouseReleased'])
})
