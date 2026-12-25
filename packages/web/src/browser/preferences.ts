// Chromium's hosted frontend enumerates and clears window.localStorage.
// Give it an independent store so "Reset DevTools" never clears app settings.
// Never persist arbitrary inspector data (console history, URLs, request
// filters, snippets, overrides or breakpoints) across inspected sites.
const preferenceKeys = new Set([
  'panel-selected-tab',
  'panel-tab-order',
  'drawer-view-selected-tab',
  'drawer-view-tab-order',
  'closeable-tabs',
  'views-location-override',
  'sidebar-position',
  'inspector.drawer-split-view-state',
  'inspector-view.split-view-state',
  'show-media-query-inspector',
  'emulation.show-rulers',
  'styles-pane-sidebar-tab-order',
  'styles-pane-sidebar-selected-tab',
  'elements.styles.sidebar.width',
  'console-timestamps-enabled',
  'console-group-similar',
  'console-show-settings-toolbar',
  'monitoring-xhr-enabled',
  'preserve-console-log',
  'console-shows-cors-errors',
  'network-log.preserve-log',
  'network-log-large-rows',
  'network-log-show-overview',
  'network.group-by-frame',
  'network-color-code-resource-types',
  'network-hide-data-url',
  'network-hide-chrome-extensions',
  'network-show-settings-toolbar',
  'network-log-columns',
  'network-sidebar-selected-tab',
  'active-keybind-set',
  'dom-word-wrap',
  'show-ua-shadow-dom',
  'text-editor-indent',
  'show-html-comments',
  'show-inherited-computed-style-properties',
  'emulation.show-device-scale-factor',
  'emulation.show-user-agent-type',
  'emulation.device-mode-value',
  'emulation.device-width',
  'emulation.device-height',
  'emulation.device-scale-factor',
  'emulation.device-ua',
  'emulation.auto-adjust-scale',
  'emulation.device-scale-map',
  'custom-emulated-device-list',
])
const prefixKey = 'ariadne.browser.devtools.'
export function inspectorPreferences(language: string, dark: boolean, storage?: Storage) {
  const data: Record<string, string> = Object.create(null)
  function persist(key: string, value?: string) {
    if (!storage || !preferenceKeys.has(key.replace(/^__(remote|custom)__/, ''))) return
    try {
      if (value === undefined) storage.removeItem(prefixKey + key)
      else storage.setItem(prefixKey + key, value)
    } catch {
      /* blocked or full storage */
    }
  }
  const prefs = new Proxy(data, {
    set(target, key: string, value) {
      if (!Reflect.set(target, key, String(value))) return false
      persist(key, String(value))
      return true
    },
    deleteProperty(target, key: string) {
      persist(key)
      return Reflect.deleteProperty(target, key)
    },
  })
  Object.defineProperties(data, {
    length: { get: () => Object.keys(data).length },
    key: { value: (index: number) => Object.keys(data)[index] ?? null },
    getItem: { value: (key: string) => data[key] ?? null },
    setItem: {
      value: (key: string, value: string) => {
        prefs[key] = value
      },
    },
    removeItem: {
      value: (key: string) => {
        delete prefs[key]
      },
    },
    clear: {
      value: () => {
        for (const key of Object.keys(data)) delete prefs[key]
      },
    },
  })
  for (const prefix of ['', '__remote__', '__custom__']) {
    data[prefix + 'console-timestamps-enabled'] = 'true'
    data[prefix + 'emulation.show-device-scale-factor'] = 'true'
    data[prefix + 'emulation.show-user-agent-type'] = 'true'
    if (storage) {
      for (const key of preferenceKeys) {
        try {
          const value = storage.getItem(prefixKey + prefix + key)
          if (value != null) {
            JSON.parse(value)
            data[prefix + key] = value
          }
        } catch {
          /* ignore malformed preferences */
        }
      }
    }
    data[prefix + 'language'] = JSON.stringify(language === 'zh-CN' ? 'zh' : 'en-US')
    data[prefix + 'ui-theme'] = JSON.stringify(dark ? 'dark' : 'default')
    data[prefix + 'disable-locale-info-bar'] = 'true'
  }
  return prefs as Record<string, string> & Storage
}

export function readSize(key: string, fallback: number, min: number, max: number) {
  try {
    const value = Number(localStorage.getItem(prefixKey + key))
    if (value >= min && value <= max) return value
  } catch {
    /* private browsing */
  }
  return fallback
}
export function saveSize(key: string, value: number) {
  try {
    localStorage.setItem(prefixKey + key, String(value))
  } catch {
    /* private browsing */
  }
}
