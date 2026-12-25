// Runs in the DevTools frame. Use this Chromium build's own menu and close
// button, while Ariadne owns the inspected page.
import * as Host from './core/host/host.js'
import * as UI from './ui/legacy/legacy.js'

let current = document.documentElement.dataset.dock === 'right' ? 'right' : 'bottom'
const notify = (name, detail) =>
  window.dispatchEvent(new CustomEvent('ariadne-' + name, { detail }))

// Let Chromium lay out the whole device view, including its responsive
// handles, presets, media queries, rulers and dock splitter. The actual
// browser stream stays mounted in Ariadne over InspectedPagePlaceholder.
UI.AppProvider.registerAppProvider({
  order: -1,
  async loadAppProvider() {
    const { AdvancedApp, DeviceModeToolbar } = await import('./panels/emulation/emulation.js')
    const controller = UI.DockController.DockController.instance()
    controller.setDockSide(current)
    controller.lastDockStateSetting?.set(current === 'right' ? 'bottom' : 'right')
    // Named devices disable these selectors. Show the device values instead
    // of the previous responsive settings, including fractional DPR.
    const toolbar = DeviceModeToolbar?.DeviceModeToolbar?.prototype
    const dprOptions = toolbar?.getDeviceScaleFactorOptions
    const uaOptions = toolbar?.getUserAgentOptions
    if (dprOptions)
      toolbar.getDeviceScaleFactorOptions = function () {
        if (!this.model?.device()) return dprOptions.call(this)
        const dpr = this.model.appliedDeviceScaleFactor()
        return [{ title: String(dpr), value: dpr, selected: true, jslogContext: 'dpr-default' }]
      }
    if (uaOptions)
      toolbar.getUserAgentOptions = function () {
        const options = uaOptions.call(this)
        if (this.model?.device()) {
          const ua = this.model.appliedUserAgentType()
          for (const option of options) option.selected = option.value === ua
        }
        return options
      }
    return {
      createApp(context) {
        const app = AdvancedApp.AdvancedApp.instance(context)
        return {
          presentUI(doc) {
            app.presentUI(doc)
            // A right dock can be narrower than the native one-line toolbar.
            const style = doc.createElement('style')
            style.textContent = `
              devtools-toolbar.main-toolbar { height:auto; flex-wrap:wrap; justify-content:center; overflow:visible }
              devtools-toolbar.main-toolbar > * { flex-shrink:0; max-width:100% }
            `
            const view = app.deviceModeView
            if (!view?.model?.enabledSetting) return notify('device-ready', false)
            view.element.shadowRoot?.append(style)
            const model = view.model
            const enabled = model.enabledSetting()
            const toolbarSize = new ResizeObserver(() => view.onResize())
            enabled.addChangeListener(() => {
              notify('devices', enabled.get())
              toolbarSize.disconnect()
              if (enabled.get())
                Promise.resolve(view.updateComplete).then(() => {
                  const bar = view.contentElement.querySelector('.device-mode-toolbar')
                  if (bar) toolbarSize.observe(bar)
                })
            })
            window.addEventListener('ariadne-toggle-devices', (event) => {
              if (enabled.get() !== event.detail) enabled.set(event.detail)
            })
            // Restoring before the primary target exists loses the metrics.
            targetReady.then(() => notify('device-ready', true))
          },
        }
      },
    }
  },
})

const host = Host.InspectorFrontendHost.InspectorFrontendHostInstance
host.zoomFactor = () => Number(document.documentElement.dataset.zoom) || 1
// Cut the page out of the DevTools layer so input reaches the live view.
// Chromium's menus and dialogs are siblings of the inspector, and can extend
// over the inspected page. Add them back with the outer path's winding.
let pageBounds
function layout() {
  if (!pageBounds || !window.frameElement) return
  const zoom = host.zoomFactor()
  const { x, y, width, height } = pageBounds
  const l = x / zoom,
    t = y / zoom,
    r = (x + width) / zoom,
    b = (y + height) / zoom
  let path = `M0 0H${innerWidth}V${innerHeight}H0Z M${l} ${t}V${b}H${r}V${t}Z`
  for (const pane of document.querySelectorAll('[data-devtools-glass-pane]')) {
    const box = pane.shadowRoot?.querySelector('.widget')?.getBoundingClientRect()
    if (box?.width && box.height)
      path += ` M${box.left} ${box.top}H${box.right}V${box.bottom}H${box.left}Z`
  }
  window.frameElement.style.clipPath = `path("${path}")`
}
host.setInspectedPageBounds = (rect) => {
  pageBounds = rect
  layout()
  notify('bounds', rect)
}
window.addEventListener('resize', layout)
// Keep Chromium's drag operation alive as it crosses the preview.
window.addEventListener('pointerdown', () => notify('drag', true), true)
for (const type of ['pointerup', 'pointercancel', 'blur']) {
  window.addEventListener(type, () => notify('drag', false), true)
}
// MainImpl calls this host callback after the early target initializers
// finish. The iframe load and WebSocket open events both fire too early.
const targetReady = new Promise((resolve) => {
  const ready = host.readyForTest.bind(host)
  host.readyForTest = () => {
    ready()
    resolve()
  }
})
const hostConfig = host.getHostConfig.bind(host)
host.getHostConfig = (done) =>
  hostConfig((config) =>
    done({
      ...config,
      devToolsPlusButton: { enabled: true },
      devToolsProtocolMonitor: { enabled: true },
      devToolsFlexibleLayout: { ...config.devToolsFlexibleLayout, verticalDrawerEnabled: true },
    }),
  )
host.openInNewTab = (url) => notify('open', url)
host.openSearchResultsInNewTab = host.openInNewTab
host.zoomIn = () => notify('zoom', 1)
host.zoomOut = () => notify('zoom', -1)
host.resetZoom = () => notify('zoom', 0)
window.addEventListener(
  'keydown',
  (event) => {
    if (!(event.ctrlKey || event.metaKey) || event.altKey) return
    if (!['+', '=', '-', '0'].includes(event.key)) return
    event.preventDefault()
    event.stopImmediatePropagation()
    notify('zoom', event.key === '0' ? 0 : event.key === '-' ? -1 : 1)
  },
  true,
)

// Both the modern Spectrum widget and the legacy contrast picker must
// sample the inspected tab, not the user's desktop.
let picking = false
function setPicking(active) {
  picking = active
  notify('picker', active)
}
host.setEyeDropperActive = setPicking
window.addEventListener(
  'keydown',
  (event) => {
    if (event.key !== 'Escape' || !picking) return
    event.preventDefault()
    event.stopImmediatePropagation()
    notify('color', null)
  },
  true,
)
window.addEventListener('ariadne-color', (event) => {
  setPicking(false)
  if (event.detail)
    host.events.dispatchEventToListeners(
      Host.InspectorFrontendHostAPI.Events.EyeDropperPickedColor,
      event.detail,
    )
})
window.EyeDropper = class {
  open({ signal } = {}) {
    return new Promise((resolve, reject) => {
      const done = (event) => {
        window.removeEventListener('ariadne-color', done)
        signal?.removeEventListener('abort', done)
        setPicking(false)
        if (!event.detail) return reject(new DOMException('Cancelled', 'AbortError'))
        const { r, g, b } = event.detail
        resolve({ sRGBHex: '#' + [r, g, b].map((c) => c.toString(16).padStart(2, '0')).join('') })
      }
      if (signal?.aborted) return done({})
      signal?.addEventListener('abort', done, { once: true })
      window.addEventListener('ariadne-color', done)
      setPicking(true)
    })
  }
}
host.closeWindow = () => window.dispatchEvent(new Event('ariadne-close'))
host.setIsDocked = (_, done) => {
  const controller = UI.DockController.DockController.instance()
  const side = controller.dockSide()
  if (side === 'bottom' || side === 'right') {
    current = side
    window.dispatchEvent(new CustomEvent('ariadne-dock', { detail: side }))
  } else {
    queueMicrotask(() => controller.setDockSide(current))
  }
  setTimeout(done, 0)
}

// Chromium has no per-side capability flags. Limit the native menu and its
// arrow-key navigation to the placements supported by the embedded browser.
const overlays = new ResizeObserver(layout)
new MutationObserver((changes) => {
  for (const change of changes) {
    for (const node of change.removedNodes) {
      if (!(node instanceof Element) || !node.hasAttribute('data-devtools-glass-pane')) continue
      const widget = node.shadowRoot?.querySelector('.widget')
      if (widget) overlays.unobserve(widget)
      layout()
    }
    for (const node of change.addedNodes) {
      if (!(node instanceof Element) || !node.hasAttribute('data-devtools-glass-pane')) continue
      const widget = node.shadowRoot?.querySelector('.widget')
      if (widget) overlays.observe(widget)
      const menu = node.shadowRoot?.querySelector('.location-menu')
      if (!menu) continue
      for (const button of menu.querySelectorAll('devtools-button')) {
        if (/current-dock-state-(left|undock)/.test(button.getAttribute('jslog'))) button.remove()
      }
    }
  }
}).observe(document.body, { childList: true })

await import('./entrypoints/devtools_app/devtools_app.js')
