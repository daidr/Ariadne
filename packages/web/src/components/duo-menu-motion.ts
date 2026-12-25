// Vue binding for the upstream panel morph. Both bodies share one WebGL surface.
// Keep DOM labels in phase with frames actually presented by WebKit.
import {
  contentBlur,
  createMorph,
  morphFrame,
  retarget,
  setFilter,
  stepMorph,
} from '../duo-glass/motion/menu'
import type { Rect } from '../duo-glass/protocol'
import type { GlassScene, GlassSurfaceHandle } from '../duo-glass/scene/scene'
import { pressedLens } from './duo-rail-press'

const radius = 32
type MorphView = ReturnType<typeof morphFrame>

function menuBody(rect: Rect, rounding: number, merge: number) {
  const corner = Math.min(rounding, rect.width / 2, rect.height / 2)
  return {
    role: 'body' as const,
    rect,
    radii: [corner, corner, corner, corner] as const,
    lift: 0,
    magnify: 1,
    alpha: 1,
    merge,
    tint: null,
    light: 0,
  }
}

export function createMenuMotion() {
  let state = createMorph()
  let surface: GlassSurfaceHandle | undefined
  let cancel: (() => void) | undefined
  let source: HTMLElement | undefined

  function stop() {
    cancel?.()
    cancel = undefined
  }
  function clear() {
    stop()
    surface?.remove()
    surface = undefined
    source?.removeAttribute('data-lg-hidden')
    source = undefined
    state = createMorph()
  }
  function play(
    scene: GlassScene | undefined,
    trigger: HTMLElement,
    panel: HTMLElement,
    opening: boolean,
    side: 'top' | 'bottom',
    done: () => void,
  ) {
    stop()
    const mask = panel.querySelector<HTMLElement>('.duo-menu-scroll')!
    const inner = panel.querySelector<HTMLElement>('.duo-rail-menu')!
    const proxy = panel.querySelector<HTMLElement>('[data-lg-menu-face-proxy]')!
    if (!scene || scene.error || !panel.offsetWidth) {
      clear()
      return done()
    }
    if (surface && surface.element !== panel) clear()
    source = trigger
    surface ??= scene.addSurface(panel, {
      body: true,
      floating: true,
      liftable: true,
      shadowLift: 1,
      tint: null,
      radius,
    })
    const glass = surface
    const box = panel.getBoundingClientRect()
    const button = trigger.getBoundingClientRect()
    const geometry = {
      button: {
        x: button.x - box.x,
        y: button.y - box.y,
        width: button.width,
        height: button.height,
      },
      panel: { x: 0, y: 0, width: box.width, height: box.height },
      side,
    }
    const instant = scene.reducedMotion
    retarget(state, opening, instant)
    const b = geometry.button,
      bounds = geometry.panel
    const pull = pressedLens.get(trigger)?.rect
    const reach = pull
      ? Math.max(-pull.x, -pull.y, pull.x + pull.width - b.width, pull.y + pull.height - b.height)
      : 0
    glass.update({
      overhang: Math.ceil(
        Math.max(0, -b.x, -b.y, b.x + b.width - bounds.width, b.y + b.height - bounds.height) +
          Math.min(b.width, b.height) * 0.43 +
          Math.max(8, reach),
      ),
    })
    trigger.setAttribute('data-lg-hidden', '')
    Object.assign(proxy.style, {
      left: b.x + 'px',
      top: b.y + 'px',
      width: b.width + 'px',
      height: b.height + 'px',
      color: getComputedStyle(trigger).color,
    })
    const ios = scene.controllers
    const pending: { frame: number; view: MorphView }[] = []
    const apply = (final = false) => {
      let view = morphFrame(state, {
        ...geometry,
        pressed: pressedLens.get(trigger)?.rect,
        seedless: false,
        radius,
      })
      const shapes = [menuBody(view.panel, view.corner, view.merge)]
      if (view.buttonScale > 0.01) shapes.push(menuBody(view.button, Infinity, view.merge))
      glass.setShapes(shapes, 'morph')
      if (ios && !instant && !final) {
        const { next, shown } = scene.frameOf(panel)
        // Several unposted steps can have the same sequence. Only the last
        // sample for that sequence can ever appear on the canvas.
        if (pending.at(-1)?.frame === next) pending.pop()
        pending.push({ frame: next, view })
        let visible: MorphView | undefined
        while (pending[0] && pending[0].frame <= shown) visible = pending.shift()!.view
        if (!visible) {
          // Seed the mask before the first paint. On a reversal keep the
          // previous styles until the worker has presented the new direction.
          if (state.open.value !== 0 || !opening) return
        } else view = visible
      }

      const p = view.panel
      const { width: w, height: h } = geometry.panel
      mask.style.clipPath =
        view.grown >= 0.998 && opening
          ? ''
          : `inset(${p.y}px ${w - p.x - p.width}px ${h - p.y - p.height}px ${p.x}px round ${view.corner}px)`
      const still =
        Math.abs(view.contentScale - 1) < 0.0005 &&
        Math.abs(view.shift.x) < 0.05 &&
        Math.abs(view.shift.y) < 0.05
      inner.style.transformOrigin = still ? '' : view.anchorRest
      inner.style.transform = still
        ? ''
        : `translate3d(${view.shift.x}px,${view.shift.y}px,0) scale(${view.contentScale})`
      inner.style.opacity = view.contentAlpha >= 0.999 ? '' : String(view.contentAlpha)
      setFilter(inner, opening ? contentBlur(view.blur, view.contentAlpha) : '')

      proxy.style.opacity = view.buttonScale > 0.01 ? String(view.iconAlpha) : '0'
      proxy.style.transform = `translate3d(${view.tx}px,${view.ty}px,0) scale(${view.buttonScale},${view.buttonScaleY})`
    }
    function finish() {
      stop()
      if (opening) glass.setShapes([], 'morph')
      else clear()
      done()
    }
    apply()
    if (instant) return finish()
    let last = performance.now()
    cancel = scene.animate(
      (now) => {
        const dt = Math.max(0, (now - last) / 1000)
        last = Math.max(now, last)
        const moving = stepMorph(state, dt)
        // The label spring has a long, subpixel tail. Don't redraw overlapping
        // glass underneath a submenu while the last fractions of a pixel settle.
        const settled =
          ios &&
          opening &&
          Math.abs(state.open.value - 1) < 0.00015 &&
          Math.abs(state.open.velocity) < 0.004 &&
          Math.abs(state.scale.value - 1) < 0.0005 &&
          Math.abs(state.scale.velocity) < 0.01 &&
          Math.abs(state.kick.value) < 0.0003 &&
          Math.abs(state.round.value) < 0.001
        if (settled) retarget(state, true, true)
        apply(!moving || !!settled)
        if (
          !moving ||
          settled ||
          (!opening && state.open.value <= 0.006 && Math.abs(1 - state.trigger.value) < 0.012)
        ) {
          finish()
          return false
        }
        return true
      },
      { movesLayout: false },
    )
  }
  return { play, stop, clear }
}
