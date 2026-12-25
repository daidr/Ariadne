import { watch, type Ref } from 'vue'

function editing() {
  return document.activeElement?.matches('textarea, input, [contenteditable="true"]')
}

// Use the gesture, not scroll deltas: the virtual list also scrolls when it
// prepends history, follows a reply or adjusts the space above the keyboard.
export function useHeaderScroll(
  viewport: () => HTMLElement | null | undefined,
  pinned: () => boolean,
  hidden: Ref<boolean>,
) {
  watch(
    [viewport, pinned],
    ([list, locked], _, cleanup) => {
      hidden.value = false
      if (!list || locked) return

      const element = list
      let distance = 0
      let lastWheel = -Infinity
      let touch: Touch | undefined
      function advance(delta: number) {
        if (!delta || editing()) return
        // Don't fold in response to an overscroll against the newest message.
        if (delta > 0 && element.scrollTop + element.clientHeight >= element.scrollHeight - 1)
          return
        if (Math.sign(distance) !== Math.sign(delta)) distance = 0
        distance += delta
        if (distance >= 40 || distance <= -16) {
          hidden.value = distance > 0
          distance = 0
        }
      }
      function start(event: TouchEvent) {
        distance = 0
        touch = event.touches.length === 1 ? event.touches[0] : undefined
      }
      function move(event: TouchEvent) {
        const previous = touch
        touch = event.touches.length === 1 ? event.touches[0] : undefined
        if (!touch || !previous || event.defaultPrevented) return
        const dy = previous.clientY - touch.clientY
        if (Math.abs(dy) > Math.abs(previous.clientX - touch.clientX)) advance(dy)
      }
      function wheel(event: WheelEvent) {
        if (
          event.ctrlKey ||
          event.defaultPrevented ||
          Math.abs(event.deltaX) >= Math.abs(event.deltaY)
        )
          return
        if (event.timeStamp - lastWheel > 180) distance = 0
        lastWheel = event.timeStamp
        const unit = event.deltaMode === 1 ? 16 : event.deltaMode === 2 ? element.clientHeight : 1
        advance(event.deltaY * unit)
      }
      function reveal() {
        hidden.value = false
        distance = 0
      }
      function onScroll() {
        if (element.scrollTop <= 0) reveal()
      }
      function onFocus() {
        if (editing()) reveal()
      }
      function onKey(event: KeyboardEvent) {
        if (event.key === 'Tab' || event.key === 'Escape') reveal()
      }
      const controller = new AbortController()
      const options = { passive: true, signal: controller.signal }
      list.addEventListener('touchstart', start, options)
      list.addEventListener('touchmove', move, options)
      list.addEventListener('wheel', wheel, options)
      list.addEventListener('scroll', onScroll, options)
      document.addEventListener('keydown', onKey, options)
      document.addEventListener('focusin', onFocus, options)
      cleanup(() => controller.abort())
    },
    { immediate: true, flush: 'post' },
  )
}
