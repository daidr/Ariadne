import { onBeforeMount, onUnmounted, provide, ref, type InjectionKey } from 'vue'
import { createGlassScene, type GlassScene } from '../duo-glass/scene/scene'
import { mountRailButton } from './duo-rail-press'

export const railGlassKey: InjectionKey<() => GlassScene | undefined> = Symbol('Duo glass')
export const railMaterial = 'regular'
const dialogButtons = 'button:is(.dou-dialog__close,.duo-dialog-close)'

const appearance = () => (document.documentElement.dataset.douTheme === 'dark' ? 'dark' : 'light')

export function provideRailGlass() {
  const covered = ref(false)
  let scene: GlassScene | undefined
  const sceneOf = () => scene
  provide(railGlassKey, sceneOf)
  const buttons = new Map<HTMLElement, () => void>()
  function attach(button: HTMLElement) {
    if (!buttons.has(button)) buttons.set(button, mountRailButton(button, scene))
  }
  function detach(button: HTMLElement) {
    buttons.get(button)?.()
    buttons.delete(button)
  }
  // DouUI teleports dialogs to body and keeps them mounted with v-show.
  // Observe only the dialog roots, never the changing contents of the workspace.
  const visibility = new MutationObserver(syncDialogs)
  function syncDialogs() {
    visibility.disconnect()
    const active = new Set<HTMLElement>()
    let fullscreen = false
    for (const dialog of document.body.children) {
      if (!(dialog instanceof HTMLElement) || !dialog.classList.contains('dou-dialog')) continue
      visibility.observe(dialog, {
        attributes: true,
        attributeFilter: ['class', 'style', 'hidden'],
      })
      if (
        !dialog.classList.contains('is-fullscreen') ||
        dialog.hidden ||
        dialog.style.display === 'none'
      )
        continue
      fullscreen = true
      dialog.querySelectorAll<HTMLElement>(dialogButtons).forEach((button) => active.add(button))
    }
    covered.value = fullscreen
    for (const button of buttons.keys()) {
      if (!active.has(button)) detach(button)
    }
    active.forEach(attach)
  }

  const dialogs = new MutationObserver(syncDialogs)
  const theme = new MutationObserver(() => {
    if (scene && scene.appearance !== appearance()) scene.configure({ appearance: appearance() })
    scene?.requestFrame()
  })
  onBeforeMount(() => {
    if (
      typeof Worker !== 'undefined' &&
      typeof OffscreenCanvas !== 'undefined' &&
      'transferControlToOffscreen' in HTMLCanvasElement.prototype
    ) {
      scene = createGlassScene({
        root: document.body,
        material: railMaterial,
        appearance: appearance(),
      })
    }
    theme.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ['data-dou-theme', 'style'],
    })
    dialogs.observe(document.body, { childList: true })
    syncDialogs()
  })
  onUnmounted(() => {
    dialogs.disconnect()
    visibility.disconnect()
    theme.disconnect()
    for (const dispose of buttons.values()) dispose()
    buttons.clear()
    scene?.destroy()
  })

  return { covered, sceneOf }
}
