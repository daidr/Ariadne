// @vitest-environment happy-dom
import { mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import { toast } from 'dou-ui'
import { describe, expect, test, vi } from 'vitest'
import { projectSelection } from './image-selection'
import ImageLightbox from './ImageLightbox.vue'

describe('image selections', () => {
  test('preserves both corners through pan, scale, all quarter turns and mirrors', () => {
    const bounds = { x: -213, y: 84, width: 725, height: 349 }
    for (const degrees of [-90, 0, 90, 180, 270])
      for (const x of [-1, 1])
        for (const y of [-1, 1]) {
          for (const rect of [
            { x: 0.15, y: 0.2, w: 0.6, h: 0.31 },
            { x: 1, y: 0, w: 0, h: 0 },
          ]) {
            const screen = projectSelection(rect, bounds, degrees, { x, y }, false)
            const saved = projectSelection(screen, bounds, degrees, { x, y }, true)
            for (const k of ['x', 'y', 'w', 'h'] as const) expect(saved[k]).toBeCloseTo(rect[k], 10)
          }
        }
  })
  test('blocks keyboard, controls and a queued swipe until annotation ends', async () => {
    const wrapper = mount(ImageLightbox, {
      attachTo: document.body,
      props: {
        open: true,
        history: false,
        disabled: false,
        images: [
          { uid: 'a', name: 'a.png', url: 'blob:a' },
          { uid: 'b', name: 'b.png', url: 'blob:b' },
        ],
      },
    })
    try {
      await nextTick()
      const image = document.querySelector<HTMLImageElement>('.surface img')!
      Object.defineProperty(image, 'naturalWidth', { value: 300 })
      image.getBoundingClientRect = () => new DOMRect(0, 0, 300, 200)
      const point = (type: string, x: number) =>
        image.dispatchEvent(
          new PointerEvent(type, {
            clientX: x,
            clientY: 100,
            pointerId: 1,
            pointerType: 'touch',
            button: 0,
            bubbles: true,
          }),
        )
      const tool = document.querySelector<HTMLButtonElement>('.bar [aria-pressed]')!
      const next = document.querySelector<HTMLButtonElement>('.chrome .after')!
      const right = () =>
        tool.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true }))
      vi.useFakeTimers()
      point('pointerdown', 280)
      point('pointermove', 20)
      point('pointerup', 20)
      tool.click()
      await nextTick()
      vi.advanceTimersByTime(300)
      right()
      expect(next.disabled).toBe(true)
      point('pointerdown', 100)
      point('pointerup', 100)
      await nextTick()
      await nextTick()
      const field = document.querySelector<HTMLTextAreaElement>('.region-pop textarea')!
      field.value = 'unsaved'
      field.dispatchEvent(new Event('input', { bubbles: true }))
      next.click()
      right()
      await nextTick()
      expect(wrapper.emitted('update:index')).toBeUndefined()
      expect(document.querySelector<HTMLTextAreaElement>('.region-pop textarea')?.value).toBe(
        'unsaved',
      )
      document.querySelector<HTMLButtonElement>('.region-pop .actions button')!.click()
      await nextTick()
      expect(next.disabled).toBe(false)
      right()
      expect(wrapper.emitted('update:index')).toEqual([[1]])
    } finally {
      vi.useRealTimers()
      wrapper.unmount()
    }
  })
  test.each([true, false])(
    'checks dimensions and note count before marking, history=%s',
    async (history) => {
      const notify = vi.spyOn(toast, 'danger')
      const wrapper = mount(ImageLightbox, {
        attachTo: document.body,
        props: {
          history,
          open: true,
          disabled: false,
          images: [{ uid: 'a', name: 'a.png', url: 'blob:a' }],
        },
      })
      try {
        await nextTick()
        const image = document.querySelector<HTMLImageElement>('.surface img')!
        Object.defineProperty(image, 'naturalWidth', { value: 8000 })
        Object.defineProperty(image, 'naturalHeight', { value: 4200, configurable: true })
        const tool = document.querySelector<HTMLButtonElement>('.bar [aria-pressed]')!
        tool.click()
        await nextTick()
        expect(tool.getAttribute('aria-pressed')).toBe('false')
        expect(notify).toHaveBeenCalledTimes(1)
        Object.defineProperty(image, 'naturalHeight', { value: 4000 })
        await wrapper.setProps({ noteCount: 32 })
        tool.click()
        await nextTick()
        expect(tool.getAttribute('aria-pressed')).toBe('false')
        expect(notify).toHaveBeenCalledTimes(2)
        await wrapper.setProps({ noteCount: 31 })
        tool.click()
        await nextTick()
        expect(tool.getAttribute('aria-pressed')).toBe('true')
      } finally {
        wrapper.unmount()
        notify.mockRestore()
      }
    },
  )
  test.each([false, true])('adds a single normalized annotation, drag=%s', async (drag) => {
    const wrapper = mount(ImageLightbox, {
      attachTo: document.body,
      props: {
        open: true,
        images: [{ uid: 'test', name: 'a.png', url: 'blob:local' }],
        history: false,
        disabled: false,
      },
    })
    try {
      await nextTick()
      const image = document.querySelector<HTMLImageElement>('.surface img')!
      Object.defineProperty(image, 'naturalWidth', { value: 300 })
      image.getBoundingClientRect = () => new DOMRect(10, 30, 300, 200)
      document.querySelector<HTMLButtonElement>('.bar [aria-pressed]')!.click()
      await nextTick()
      function point(type: string, x: number, y: number, id = 1) {
        image.dispatchEvent(
          new PointerEvent(type, {
            clientX: x,
            clientY: y,
            pointerId: id,
            button: 0,
            pointerType: 'touch',
            bubbles: true,
          }),
        )
      }
      if (drag) {
        point('pointerdown', 130, 100)
        point('pointermove', 80, 60)
        await nextTick()
        expect(document.querySelector('.picked')).not.toBeNull()
        point('pointerdown', 160, 60, 2)
        point('pointermove', 240, 60, 2)
        point('pointerup', 240, 60, 2)
        point('pointerup', 80, 60)
        await nextTick()
        expect(document.querySelector('.picked')).toBeNull()
        expect(document.querySelector('.region-pop')).toBeNull()
        expect(document.querySelector('.percent')?.textContent).toBe('200%')
      }
      point('pointerdown', 160, 130)
      if (drag) point('pointermove', 85, 80)
      point('pointerup', drag ? 85 : 160, drag ? 80 : 130)
      await nextTick()
      await nextTick()
      expect(document.querySelector('.region-pop textarea')).not.toBeNull()
      document.querySelector<HTMLButtonElement>('.region-pop .actions button:last-child')!.click()
      expect(wrapper.emitted('add')).toEqual([
        [
          drag
            ? { x: 0.25, y: 0.25, w: 0.25, h: 0.25, note: '' }
            : { x: 0.5, y: 0.5, w: 0, h: 0, note: '' },
          false,
        ],
      ])
      expect(wrapper.emitted('update:open')).toEqual([[false]])
    } finally {
      wrapper.unmount()
    }
  })
})
