<script setup lang="ts">
import { onBeforeUnmount, onMounted, shallowRef, watch } from 'vue'
import { DouButton } from 'dou-ui'
import { locale, t } from '../i18n'
import { inspectorPreferences, readSize, saveSize } from './preferences'
import { authorizationHeader, getToken } from '../rpc'
import { browserProtocols } from './live'

const props = defineProps<{
  conversationId: string
  tabId: string
  dark: boolean
  right: boolean
  devices: boolean
}>()
const emit = defineEmits<{
  dock: [right: boolean]
  close: []
  open: [url: string]
  devices: [active: boolean]
  bounds: [value?: { x: number; y: number; width: number; height: number }]
  drag: [value: boolean]
  fallback: [value: boolean]
  picker: [active: boolean]
}>()
const base = '/api/conversations/' + encodeURIComponent(props.conversationId) + '/browser/'
const endpoint = location.host + base + 'debug/' + encodeURIComponent(props.tabId)
const scheme = location.protocol === 'https:' ? 'wss' : 'ws'
const url =
  base + 'devtools/panel.html?can_dock=true&hasOtherClients=true&' + scheme + '=' + endpoint
const state = shallowRef<'loading' | 'ready' | 'error'>('loading')
const controller = new AbortController()
let timer: ReturnType<typeof setTimeout>
const zoom = shallowRef(readSize('zoom', 1, 0.5, 2))
let panel: Window | null = null
let native = false
function send(name: string, detail: unknown) {
  panel?.dispatchEvent(new CustomEvent('ariadne-' + name, { detail }))
}
function color(rgb?: { r: number; g: number; b: number; a: number }) {
  send('color', rgb)
  emit('picker', false)
}
defineExpose({ color })
watch(
  () => props.devices,
  (value) => {
    if (native) send('toggle-devices', value)
  },
)
function reset() {
  native = false
  panel = null
  emit('picker', false)
  emit('bounds')
  emit('drag', false)
}

async function start() {
  state.value = 'loading'
  try {
    const response = await fetch(base + 'devtools', {
      headers: { Authorization: authorizationHeader() },
      signal: controller.signal,
    })
    if (!response.ok) throw Error()
    state.value = 'ready'
    timer = setTimeout(failed, 20000)
  } catch {
    failed()
  }
}
function failed() {
  clearTimeout(timer)
  if (!controller.signal.aborted) {
    reset()
    emit('fallback', true)
    state.value = 'error'
  }
}
function load(event: Event) {
  const frame = (event.target as HTMLIFrameElement).contentWindow as
    (Window & typeof globalThis) | null
  if (
    !frame ||
    frame.location.href !== new URL(url, location.href).href ||
    frame.document.title !== 'DevTools'
  ) {
    failed()
    return
  }
  panel = frame
  let storage: Storage | undefined
  try {
    storage = localStorage
  } catch {
    /* blocked storage */
  }
  Object.defineProperty(frame, 'localStorage', {
    value: inspectorPreferences(locale.value, props.dark, storage),
  })
  const listen = (name: string, fn: (value: unknown) => void) =>
    frame.addEventListener(
      'ariadne-' + name,
      (e) => {
        if (panel === frame) fn((e as CustomEvent).detail)
      },
      { signal: controller.signal },
    )
  listen('device-ready', (ready) => {
    clearTimeout(timer)
    native = ready === true
    emit('fallback', !native)
    if (native && props.devices) send('toggle-devices', true)
  })
  listen('devices', (value) => emit('devices', value === true))
  listen('bounds', (value) => {
    if (!value || typeof value !== 'object') return
    const { x, y, width, height } = value as DOMRect
    if ([x, y, width, height].every(Number.isFinite) && width > 0 && height > 0)
      emit('bounds', { x, y, width, height })
  })
  listen('drag', (value) => emit('drag', value === true))
  listen('open', (value) => {
    if (typeof value !== 'string') return
    try {
      const link = new URL(value)
      if (['http:', 'https:'].includes(link.protocol)) emit('open', link.href)
    } catch {
      /* malformed link */
    }
  })
  listen('zoom', (step) => {
    if (step !== 0 && step !== 1 && step !== -1) return
    zoom.value =
      step === 0 ? 1 : Math.max(0.5, Math.min(2, Math.round(zoom.value * 10 + step) / 10))
    frame.document.documentElement.dataset.zoom = String(zoom.value)
    saveSize('zoom', zoom.value)
  })
  listen('picker', (active) => emit('picker', active === true))
  frame.addEventListener('ariadne-close', () => emit('close'), { signal: controller.signal })
  frame.addEventListener(
    'ariadne-dock',
    (change) => {
      const side = (change as CustomEvent).detail
      if (side === 'bottom' || side === 'right') emit('dock', side === 'right')
    },
    { signal: controller.signal },
  )
  frame.document.documentElement.dataset.zoom = String(zoom.value)
  frame.document.documentElement.lang = locale.value
  frame.document.documentElement.dataset.dock = props.right ? 'right' : 'bottom'
  frame.document.documentElement.style.colorScheme = props.dark ? 'dark' : 'light'
  // Keep the credential out of URLs and authorize only the selected page.
  // The stock DevTools app constructs its WebSocket from the ws/wss parameter.
  frame.WebSocket = class extends frame.WebSocket {
    constructor(address: string | URL) {
      const token = getToken()
      if (!token || String(address) !== scheme + '://' + endpoint) throw Error()
      super(address, browserProtocols(token))
      controller.signal.addEventListener('abort', () => this.close(), { once: true })
      this.addEventListener('close', failed)
    }
  }
  const script = frame.document.createElement('script')
  script.type = 'module'
  script.src = './ariadne.js'
  script.addEventListener('error', failed)
  frame.document.head.append(script)
}
onMounted(start)
onBeforeUnmount(() => {
  controller.abort()
  reset()
  clearTimeout(timer)
})
</script>
<template>
  <div v-if="state === 'ready'" class="frame">
    <iframe
      :title="t('browser.devtools')"
      :src="url"
      :style="{
        width: 100 / zoom + '%',
        height: 100 / zoom + '%',
        transform: 'scale(' + zoom + ')',
      }"
      @load="load"
    />
  </div>
  <div v-else class="message">
    <template v-if="state === 'error'">
      {{ t('browser.debugFailed') }}
      <DouButton size="sm" @click="start">{{ t('browser.retry') }}</DouButton>
    </template>
    <template v-else>{{ t('browser.connecting') }}</template>
  </div>
</template>
<style scoped>
.message {
  position: absolute;
  bottom: 0;
  height: 40%;
}
.frame {
  display: block;
  overflow: hidden;
}
iframe {
  position: relative;
  z-index: 2;
  transform-origin: 0 0;
}
iframe,
div {
  display: block;
  width: 100%;
  height: 100%;
  border: 0;
}
div {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  color: var(--dou-color-text-secondary);
  font-size: 13px;
}
</style>
