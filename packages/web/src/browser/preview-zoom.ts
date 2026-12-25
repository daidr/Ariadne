import { computed, shallowRef, watch, type Ref } from 'vue'
import {
  clampScale,
  pointerDistance,
  pointerMidpoint,
  zoomAroundPoint,
  type Point,
} from '../components/image-viewport'

// Transform the whole page, including its annotation layer. Input is mapped back
// through its live bounding rect, without changing the shared Chromium viewport.
export function usePreviewZoom(
  stage: Ref<HTMLElement | null>,
  viewport: Ref<HTMLElement | null>,
  enabled: () => boolean,
  cancelInput: () => void,
) {
  const identity = { scale: 1, offset: { x: 0, y: 0 } }
  const state = shallowRef(identity)
  const zoomed = computed(() => state.value.scale > 1)
  const transform = computed(() => {
    const { scale, offset } = state.value
    return zoomed.value ? `translate3d(${offset.x}px,${offset.y}px,0) scale(${scale})` : undefined
  })
  const points = new Map<number, Point>()
  let local = false
  function resetZoom() {
    state.value = identity
    points.clear()
    local = false
  }
  function metrics() {
    const rect = stage.value!.getBoundingClientRect()
    const el = viewport.value!
    return {
      viewport: rect,
      baseSize: { width: el.offsetWidth, height: el.offsetHeight },
      baseCenter: { x: rect.left + rect.width / 2, y: rect.top + rect.height / 2 },
      centerOffset: { x: 0, y: 0 },
    }
  }
  function nativeSize(width: number) {
    if (!viewport.value?.offsetWidth) return
    const m = metrics()
    const start = { x: m.viewport.left, y: m.viewport.top }
    state.value = zoomAroundPoint(
      identity,
      Math.max(1, width / m.baseSize.width),
      start,
      start,
      0,
      m,
    )
  }
  watch(stage, (el, _, cleanup) => {
    if (!el) return
    const observer = new ResizeObserver(() => {
      if (!zoomed.value || !viewport.value) return
      const m = metrics()
      state.value = zoomAroundPoint(
        state.value,
        state.value.scale,
        m.baseCenter,
        m.baseCenter,
        0,
        m,
      )
    })
    observer.observe(el)
    cleanup(() => observer.disconnect())
  })
  function handle(e: PointerEvent) {
    if (e.pointerType !== 'touch') return
    const id = e.pointerId
    const next = { x: e.clientX, y: e.clientY }
    const previous = points.get(id)
    if (e.type === 'pointerdown') {
      if (!enabled() || !viewport.value) return
      if (e.isPrimary) {
        points.clear()
        local = false
      }
      points.set(id, next)
      if (points.size === 2) {
        cancelInput()
        local = true
      }
    } else if (!previous) return
    else if (e.type === 'pointermove' && viewport.value) {
      const other = Array.from(points.entries()).find(([key]) => key !== id)?.[1]
      const { scale } = state.value
      if (!local && zoomed.value && pointerDistance(previous, next) > 5) {
        const m = metrics()
        // Keep vertical page scrolling available on letterboxed desktop pages.
        if (
          m.baseSize.height * scale > m.viewport.height ||
          Math.abs(next.x - previous.x) > Math.abs(next.y - previous.y)
        ) {
          cancelInput()
          local = true
        } else points.set(id, next)
      }
      if (local) {
        points.set(id, next)
        const ratio = other
          ? pointerDistance(next, other) / Math.max(1, pointerDistance(previous, other))
          : 1
        state.value = zoomAroundPoint(
          state.value,
          clampScale(scale * ratio, 1, 8),
          other ? pointerMidpoint(previous, other) : previous,
          other ? pointerMidpoint(next, other) : next,
          0,
          metrics(),
        )
      }
    } else points.delete(id)
    if (local) {
      if (e.type === 'pointerdown') stage.value?.setPointerCapture(id)
      e.preventDefault()
      e.stopPropagation()
      if (!points.size) local = false
    }
  }
  return { transform, zoomed, resetZoom, nativeSize, handle }
}
