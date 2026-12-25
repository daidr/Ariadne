import { watch } from 'vue'

// Keep the entire tab (including its close button) visible without scrolling
// ancestor panes. Manual pans are left alone until the tab or layout changes.
export function useTabReveal(
  list: () => HTMLElement | null | undefined,
  selected: () => string | number | undefined,
  count: () => number | undefined,
  selector: string,
) {
  watch(
    [list, selected, count],
    ([el], _, cleanup) => {
      if (!el) return
      const reveal = () => {
        const current = el.querySelector<HTMLElement>(selector)
        if (!current || !el.clientWidth) return
        const bounds = el.getBoundingClientRect()
        const rect = current.getBoundingClientRect()
        if (rect.left < bounds.left) el.scrollLeft += rect.left - bounds.left
        else if (rect.right > bounds.right) el.scrollLeft += rect.right - bounds.right
      }
      reveal()
      if (typeof ResizeObserver === 'undefined') return
      const observer = new ResizeObserver(reveal)
      observer.observe(el)
      cleanup(() => observer.disconnect())
    },
    { flush: 'post' },
  )
}
