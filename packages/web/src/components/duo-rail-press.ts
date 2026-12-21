import type { Radii, Shape } from '../duo-glass/protocol'
import { press } from '../duo-glass/motion/constants'
import { createPressMachine, pressShapes } from '../duo-glass/motion/press'
import type { GlassScene } from '../duo-glass/scene/scene'

export const pressedLens = new WeakMap<HTMLElement, Shape>()
export const pressOverhang =
  (press.measuredSize * (press.scale - 1)) / 2 + press.pullLimit * (press.drift + 0.5) + 3

// The hit target stays still. The worker grows the lens while the icon follows the
// same spring on the scene clock, including WebKit's inter-frame interpolation.
export function mountRailButton(
  button: HTMLElement,
  scene: GlassScene | undefined,
  repaintRail?: () => void,
) {
  // Only a fullscreen dialog's close button owns a separate surface.
  const surface = repaintRail
    ? undefined
    : scene?.addSurface(button, {
        radius: 'capsule',
        overhang: pressOverhang,
      })
  let corners: Radii = [0, 0, 0, 0]
  const machine = createPressMachine({ reducedMotion: () => !!scene?.reducedMotion })
  const icon = button.querySelector<SVGElement>('svg')
  let contact: { id: number; rect: DOMRect } | undefined
  let stop: (() => void) | undefined
  function wake() {
    if (!scene || scene.error) return
    if (stop) return scene.requestFrame()
    stop = scene.animate(
      (_, dt) => {
        const { width, height } = rest
        const frame = machine.advance(dt)
        const body = frame.body
        const resting = !frame.moving && !machine.pressed
        const shapes = resting ? [] : pressShapes(frame, corners)
        if (shapes[0]) pressedLens.set(button, shapes[0])
        else pressedLens.delete(button)
        surface?.setShapes(shapes, 'press')
        repaintRail?.()
        if (icon) {
          const x = body.x + (body.width - width) / 2
          const y = body.y + (body.height - height) / 2
          const transform = resting
            ? ''
            : `translate3d(${x}px,${y}px,0) scale(${body.width / width},${body.height / height})`
          scene.glide(icon, { transform })
        }
        if (!frame.moving) {
          stop?.()
          stop = undefined
        }
        return frame.moving
      },
      { movesLayout: false },
    )
  }

  let rest = { width: 0, height: 0 }
  function start(id: number) {
    if (contact) return
    const rect = button.getBoundingClientRect()
    // The element can be partway through a split. Measure its unscaled size once.
    rest = { width: button.offsetWidth || rect.width, height: button.offsetHeight || rect.height }
    if (!rest.width || !rest.height) return
    const radius = Math.min(rest.width, rest.height) / 2
    corners = [radius, radius, radius, radius]
    contact = { id, rect }
    button.setAttribute('data-rail-contact', '')
    machine.size(rest.width, rest.height)
    machine.press()
    wake()
  }
  function move(point: Pick<PointerEvent, 'clientX' | 'clientY'>) {
    if (!contact) return
    machine.move({ x: point.clientX - contact.rect.left, y: point.clientY - contact.rect.top })
    wake()
  }
  function release(event?: PointerEvent) {
    if (!contact || (event && event.pointerId !== contact.id)) return
    contact = undefined
    button.removeAttribute('data-rail-contact')
    machine.release()
    wake()
  }

  const listeners = new AbortController()
  const { signal } = listeners
  button.addEventListener(
    'pointerdown',
    (event) => {
      if (event.defaultPrevented || !event.isPrimary || event.button !== 0) return
      start(event.pointerId)
    },
    { signal },
  )
  button.addEventListener(
    'pointermove',
    (event) => {
      if (contact?.id === event.pointerId) move(event)
    },
    { signal },
  )
  if (scene?.controllers)
    button.addEventListener(
      'touchmove',
      (event) => {
        const touch = event.targetTouches[0]
        if (touch && event.targetTouches.length === 1) move(touch)
      },
      { passive: true, signal },
    )
  button.addEventListener('pointerup', release, { signal })
  button.addEventListener('pointercancel', release, { signal })
  button.addEventListener('lostpointercapture', release, { signal })
  button.addEventListener(
    'pointerleave',
    (event) => {
      if (!button.hasPointerCapture?.(event.pointerId)) release(event)
    },
    { signal },
  )
  button.addEventListener(
    'keydown',
    (event) => {
      if (!event.repeat && (event.key === ' ' || event.key === 'Enter')) start(-1)
    },
    { signal },
  )
  button.addEventListener(
    'keyup',
    (event) => {
      if (contact?.id === -1 && (event.key === ' ' || event.key === 'Enter')) release()
    },
    { signal },
  )
  button.addEventListener('blur', () => release(), { signal })

  return () => {
    listeners.abort()
    stop?.()
    pressedLens.delete(button)
    if (icon) scene?.glide(icon, null)
    surface?.remove()
  }
}
