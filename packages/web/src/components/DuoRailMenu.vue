<script setup lang="ts">
import { MenuIcon } from '@dou-ui/icons'
import { useResizeObserver, useLayer } from 'dou-ui'
import { computed, inject, nextTick, onBeforeUnmount, ref, useTemplateRef, watch } from 'vue'
import { t } from '../i18n'
import { railGlassKey } from './duo-rail-glass'
import { createMenuMotion } from './duo-menu-motion'

const open = defineModel<boolean>('open', { required: true })
const anchor = useTemplateRef('anchor')
const panel = useTemplateRef('panel')
const placement = ref({ side: 'top' as 'top' | 'bottom', edge: 0, right: 0, available: 0 })

// Use the rail's actual padding for the camera/status exclusions. The right inset
// is where the menu belongs, so the usual workspace popover bounds don't apply.
function place() {
  const target = anchor.value
  const rail = target?.closest<HTMLElement>('[data-duo-safe-rail]')
  if (!target || !rail || !open.value) return
  const button = target.getBoundingClientRect()
  const bounds = rail.getBoundingClientRect()
  const css = getComputedStyle(rail)
  const top = bounds.top + (parseFloat(css.paddingTop) || 0)
  const bottom = bounds.bottom - (parseFloat(css.paddingBottom) || 0)
  const up = button.bottom - top
  const down = bottom - button.top
  const side = up >= down ? 'top' : 'bottom'
  placement.value = {
    side,
    edge: side === 'top' ? window.innerHeight - button.bottom : button.top,
    right: window.innerWidth - button.right,
    available: Math.max(0, up, down),
  }
}

const style = computed(() => {
  const { side, edge, right, available } = placement.value
  return {
    [side === 'top' ? 'bottom' : 'top']: edge + 'px',
    right: right + 'px',
    maxWidth: `calc(100vw - var(--ariadne-safe-left) - ${right + 8}px)`,
    '--duo-menu-available': available + 'px',
  }
})
watch(
  open,
  (shown, _, onCleanup) => {
    if (!shown) return
    place()
    window.addEventListener('resize', place)
    onCleanup(() => window.removeEventListener('resize', place))
  },
  { flush: 'post' },
)
useResizeObserver(
  () =>
    open.value ? [anchor.value?.parentElement, anchor.value?.closest('[data-duo-safe-rail]')] : [],
  place,
)

function dismiss() {
  open.value = false
  anchor.value?.querySelector('button')?.focus({ preventScroll: true })
}

useLayer({
  open,
  elements: () => [anchor.value, panel.value],
  onOutside() {
    open.value = false
  },
  onEscape(event) {
    event.preventDefault()
    dismiss()
  },
})

const pointer = ref(false)
let focusLast = false
function show(event: KeyboardEvent) {
  pointer.value = false
  if (event.key !== 'ArrowDown' && event.key !== 'ArrowUp') return
  event.preventDefault()
  focusLast = event.key === 'ArrowUp'
  open.value = true
}

function options() {
  return Array.from(
    panel.value?.querySelectorAll<HTMLButtonElement>('button[role="menuitem"]:not([disabled])') ??
      [],
  )
}

let prefix = ''
let typedAt = 0
function navigate(event: KeyboardEvent) {
  pointer.value = false
  const items = options()
  const current = items.indexOf(document.activeElement as HTMLButtonElement)
  let index: number
  switch (event.key) {
    case 'ArrowDown':
      index = (current + 1) % items.length
      break
    case 'ArrowUp':
      index = (current + items.length - 1) % items.length
      break
    case 'Home':
      index = 0
      break
    case 'End':
      index = items.length - 1
      break
    case 'Tab':
      dismiss()
      return
    default: {
      if (
        event.key.length !== 1 ||
        !event.key.trim() ||
        event.ctrlKey ||
        event.metaKey ||
        event.altKey
      )
        return
      prefix = (event.timeStamp - typedAt > 600 ? '' : prefix) + event.key.toLocaleLowerCase()
      typedAt = event.timeStamp
      index = items.findIndex((item) =>
        item.textContent?.trim().toLocaleLowerCase().startsWith(prefix),
      )
    }
  }
  event.preventDefault()
  items[index]?.focus()
}

const getScene = inject(railGlassKey)!
const motion = createMenuMotion()
onBeforeUnmount(motion.clear)

function morph(el: Element, done: () => void) {
  const trigger = anchor.value?.querySelector('button')
  if (!(el instanceof HTMLElement) || !trigger) return done()
  el.inert = !open.value
  motion.play(getScene(), trigger, el, open.value, placement.value.side, done)
}

async function leave(el: Element, done: () => void) {
  // A menu action can also change the rail. Collapse into the new resting slot.
  if (el instanceof HTMLElement) el.inert = true
  await nextTick()
  if (open.value) return done()
  morph(el, done)
}

async function enter(el: Element, done: () => void) {
  await nextTick()
  if (!open.value || el !== panel.value) return done()
  prefix = ''
  options()
    .at(focusLast ? -1 : 0)
    ?.focus({ preventScroll: true })
  focusLast = false
  morph(el, done)
}
</script>

<template>
  <div
    ref="anchor"
    class="duo-menu-anchor"
    :class="{ 'is-open': open, 'opens-down': placement.side === 'bottom' }"
    @keydown="show"
    @pointerdown="pointer = true"
  >
    <slot />
  </div>
  <Teleport to="body">
    <Transition
      :css="false"
      @enter="enter"
      @leave="leave"
      @enter-cancelled="motion.stop"
      @leave-cancelled="motion.stop"
    >
      <div
        v-if="open"
        ref="panel"
        class="duo-menu-panel"
        data-lg-menu-popup
        :style="style"
        role="menu"
        :aria-label="t('nav.menu')"
        :data-lg-pointer="pointer || undefined"
        @pointerdown="pointer = true"
        @keydown="navigate"
      >
        <span data-lg-menu-face-proxy data-lg-ignore aria-hidden="true">
          <MenuIcon />
        </span>
        <div class="duo-menu-scroll" data-lg-ignore>
          <slot name="content" />
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.duo-menu-anchor {
  display: flex;
}
.duo-menu-anchor.is-open > :deep(.duo-rail-slot),
.duo-menu-anchor > :deep(.duo-rail-slot:has([data-lg-hidden])) {
  opacity: 0;
}
.duo-menu-panel {
  position: fixed;
  z-index: 1000;
  width: 248px;
  color: var(--dou-color-text);
  border-radius: 32px;
}
.duo-menu-panel[data-lg-pointer] :deep([role='menuitem']:focus) {
  outline: none;
}
[data-lg-menu-face-proxy] {
  position: absolute;
  display: grid;
  place-items: center;
  pointer-events: none;
  opacity: 0;
}
[data-lg-menu-face-proxy] svg {
  width: 20px;
  height: 20px;
}
.duo-menu-scroll {
  position: relative;
  border-radius: inherit;
  overflow: hidden auto;
  overscroll-behavior: contain;
  max-height: var(--duo-menu-available);
}
.duo-menu-panel:not([data-lg-entered]) .duo-menu-scroll {
  background: var(--dou-color-bg-surface);
  box-shadow: var(--dou-shadow-md);
}
.duo-menu-panel[data-lg-surface]:not([data-lg-entered], [data-lg-fallback]) .duo-menu-scroll {
  opacity: 0;
}
@media (prefers-reduced-transparency: reduce), (forced-colors: active) {
  .duo-menu-panel :deep([data-lg-canvas]) {
    visibility: hidden;
  }
  .duo-menu-scroll {
    background: var(--dou-color-bg-surface);
    outline: 1px solid var(--dou-color-border);
  }
}
</style>
