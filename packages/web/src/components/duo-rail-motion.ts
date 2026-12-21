import { onBeforeUnmount, onMounted, ref, watch, type Ref } from 'vue'
import { createSpring, springSet, springTo, stepSpring } from '../duo-glass/core/spring'
import { resolveColor } from '../duo-glass/core/color'
import type { Shape, Rgba } from '../duo-glass/protocol'
import { mountRailButton, pressedLens, pressOverhang } from './duo-rail-press'
import type { GlassScene, GlassSurfaceHandle } from '../duo-glass/scene/scene'

// GlassMorph's vertical spread, with one independent spring per optional slot.
// Retargeting retains velocity and lets an exiting button be reused on reversal.
function slot(visible: boolean) {
  return { mounted: ref(visible), spring: createSpring(Number(visible)) }
}

function target(item: ReturnType<typeof slot>, visible: boolean) {
  const { spring, mounted } = item
  if (spring.target === Number(visible)) return
  if (visible) mounted.value = true
  springTo(
    spring,
    Number(visible),
    visible ? { response: 0.46, dampingRatio: 0.91 } : { response: 0.42, dampingRatio: 0.94 },
  )
}

// Ported from Liquid Glass's GlassMorph / GlassGroup. Only the label fades.
// The body stays opaque and joins the other bodies through the shader's smooth minimum.
const groupRadius = 24
const mergePerSpacing = groupRadius / 7.33

// All three bodies live in one fixed-size coordinate system. The clickable DOM
// elements keep their normal flex slots, so only the icons need to glide.
function piece(
  scene: GlassScene,
  element: HTMLElement,
  button: HTMLElement,
  rest: number,
  size: number,
  gap: number,
  tint: Rgba | null = null,
) {
  return (
    shapes: Shape[],
    y: number,
    progress: number,
    moving: boolean,
    labelProgress = progress,
  ) => {
    const folded = 1 - Math.max(0, Math.min(1, progress))
    const scale = 1 - folded * folded
    if (moving) {
      const fade = Math.max(0, Math.min(1, (labelProgress - 0.25) * 2))
      scene.glide(element, {
        translate: `0 ${y - rest}px`,
        scale: String(scale),
        opacity: String(fade * fade * (3 - 2 * fade)),
      })
      element.style.visibility = fade ? '' : 'hidden'
    }
    if (scale <= 0.001 || button.hasAttribute('data-lg-hidden')) return
    const pressed = pressedLens.get(button)
    const rect = pressed?.rect
    const inset = (size * (1 - scale)) / 2
    const width = (rect?.width ?? size) * scale
    const height = (rect?.height ?? size) * scale
    const radius = Math.min(width, height) / 2
    shapes.push({
      role: 'body',
      rect: {
        x: inset + (rect?.x ?? 0) * scale,
        y: y + inset + (rect?.y ?? 0) * scale,
        width,
        height,
      },
      radii: pressed && scale === 1 ? pressed.radii : [radius, radius, radius, radius],
      lift: 0,
      magnify: 1,
      alpha: 1,
      light: pressed?.light ?? 0,
      // GlassGroup needs a radius on both neighbours, including the stationary
      // one. Its 7.33px reach leaves the resting 12px gap completely clear.
      merge: moving ? gap * mergePerSpacing * scale : groupRadius,
      taperMerge: moving,
      tint,
    })
  }
}

export function useRailMotion(
  nav: Readonly<Ref<HTMLElement | null>>,
  sceneOf: () => GlassScene | undefined,
  showSide: Readonly<Ref<boolean>>,
  showBack: Readonly<Ref<boolean>>,
  menuOpen: Readonly<Ref<boolean>>,
  sideActive: Readonly<Ref<boolean>>,
) {
  const side = slot(showSide.value)
  const back = slot(showBack.value)
  const slots = [side, back]
  const buttons = new Map<HTMLElement, () => void>()
  let group: GlassSurfaceHandle | undefined
  let stop: (() => void) | undefined
  let draw: (() => void) | undefined
  let resize: ResizeObserver | undefined
  let changes: MutationObserver | undefined

  const repaint = () => draw?.()
  function settle() {
    stop?.()
    stop = undefined
    for (const item of slots) {
      springSet(item.spring, item.spring.target)
      item.mounted.value = !!item.spring.target
    }
    nav.value
      ?.querySelectorAll<HTMLElement>(':scope > .duo-menu-anchor,:scope > .duo-rail-button')
      .forEach((el) => {
        sceneOf()?.glide(el, null)
        el.style.translate = el.style.scale = el.style.opacity = el.style.visibility = ''
      })
    repaint()
  }

  // Rebind only when slots, layout or theme change. No layout reads on a press
  // or spring tick, and a press updates just the corresponding shape.
  function layout() {
    const root = nav.value
    const scene = sceneOf()
    const menu = root?.querySelector<HTMLElement>('.duo-menu-anchor')
    const trigger = menu?.querySelector<HTMLElement>('[data-duo-rail-menu]')
    if (!root || !menu || !trigger) return
    const panel = root.querySelector<HTMLElement>('[data-duo-rail-side]')
    const arrow = root.querySelector<HTMLElement>('[data-duo-rail-back]')
    const members = [trigger, panel, arrow]
    for (const [button, detach] of buttons) {
      if (!members.includes(button)) {
        detach()
        buttons.delete(button)
      }
    }
    for (const button of members)
      if (button && !buttons.has(button))
        buttons.set(button, mountRailButton(button, scene, repaint))

    if (!group || !scene || scene.error) return
    const pinnedTop = root.parentElement?.classList.contains('is-compact-height')
    const size = menu.offsetHeight
    if (!size) return
    const gap = parseFloat(getComputedStyle(root).rowGap) || 0
    const step = size + gap
    const count = Number(!!panel) + Number(!!arrow)
    const rest = pinnedTop ? 0 : (2 - count) * step
    const tint = panel && sideActive.value ? resolveColor('var(--duo-glass-tint)', panel) : null
    const drawMenu = piece(scene, menu, trigger, rest, size, gap)
    const drawSide = panel && piece(scene, panel, panel, rest + step, size, gap, tint)
    const drawBack = arrow && piece(scene, arrow, arrow, rest + count * step, size, gap)
    draw = () => {
      const s = side.spring.value
      const b = back.spring.value
      const origin = pinnedTop ? 0 : (2 - s - b) * step
      const moving = side.spring.active || back.spring.active
      const shapes: Shape[] = []
      drawMenu(shapes, origin, 1, moving)
      if (!menu.classList.contains('is-open') || !menu.classList.contains('opens-down')) {
        drawSide?.(shapes, origin + step * s, s, moving)
        // Keep the Back glyph inside its lens until it clears the side button.
        const distance = b + Math.min(s, b)
        drawBack?.(shapes, origin + step * distance, b, moving, distance - s)
      }
      // An empty body list would otherwise draw the default rectangular body.
      group?.element.toggleAttribute('data-lg-hidden', shapes.length === 0)
      group?.setShapes(shapes)
    }
    repaint()
    if (stop || !(side.spring.active || back.spring.active)) return
    stop = scene.animate(
      (_, dt) => {
        if (scene.reducedMotion || scene.error) {
          settle()
          return false
        }
        // Let a popup finish collapsing into the menu before splitting the rail.
        if (trigger.hasAttribute('data-lg-hidden')) return true
        let moving = false
        for (const { spring } of slots)
          if (stepSpring(spring, dt) && Math.abs(spring.value - spring.target) > 0.001)
            moving = true
        if (moving) repaint()
        else settle()
        return moving
      },
      { movesLayout: false },
    )
  }

  onMounted(() => {
    const root = nav.value
    const scene = sceneOf()
    const host = root?.querySelector<HTMLElement>('.duo-rail-morph')
    const menu = root?.querySelector<HTMLElement>('.duo-menu-anchor')
    const trigger = menu?.querySelector<HTMLElement>('[data-duo-rail-menu]')
    if (!root || !host || !menu || !trigger) return
    if (!scene || scene.error) return layout()
    group = scene.addSurface(host, { overhang: pressOverhang })
    changes = new MutationObserver((records) => {
      if (records.some((r) => r.target !== trigger && r.target !== menu)) layout()
      else repaint()
    })
    changes.observe(trigger, { attributeFilter: ['data-lg-hidden'] })
    changes.observe(menu, { attributeFilter: ['class'] })
    if (root.parentElement) changes.observe(root.parentElement, { attributeFilter: ['class'] })
    changes.observe(document.documentElement, { attributeFilter: ['data-dou-theme', 'style'] })
    resize = new ResizeObserver(layout)
    resize.observe(menu)
    layout()
  })

  watch([showSide, showBack], ([s, b]) => {
    target(side, s)
    target(back, b)
    const scene = sceneOf()
    if (
      !scene ||
      scene.error ||
      scene.reducedMotion ||
      !group?.element.hasAttribute('data-lg-entered') ||
      !nav.value?.offsetHeight
    )
      settle()
  })
  watch([showSide, showBack, side.mounted, back.mounted, sideActive], layout, { flush: 'post' })
  watch(menuOpen, (open) => {
    if (open && stop) settle()
  })
  onBeforeUnmount(() => {
    changes?.disconnect()
    resize?.disconnect()
    stop?.()
    for (const detach of buttons.values()) detach()
    buttons.clear()
    group?.remove()
    draw = undefined
  })
  return { mountSide: side.mounted, mountBack: back.mounted }
}
