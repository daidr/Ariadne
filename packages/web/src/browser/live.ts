import { onScopeDispose, shallowRef, watch, type Ref } from 'vue'
import type { BrowserNote } from '@ariadne/core'
import { getToken } from '../rpc'
import { loopback, tabMedia, transportKey, type Transport } from './media'
import type { DirectOffer } from './direct'

export interface BrowserTab {
  dpr?: number
  touch: boolean
  mobile: boolean
  document: number
  id: string
  url: string
  title: string
  createdBy: 'user' | 'agent'
  width: number
  height: number
  lastUser: number
  lastAgent: number
  viewed: boolean
  userActive: boolean
  revision: number
}
export type Rect = BrowserNote['rect']
export interface Capture {
  url: string
  width: number
  height: number
  rect?: Rect
}

export function tabTitle(tab: BrowserTab, fallback: string) {
  if (tab.title && tab.title !== 'about:blank') return tab.title
  if (tab.url === 'about:blank') return fallback
  try {
    return new URL(tab.url).host || fallback
  } catch {
    return fallback
  }
}
export function visibleRect(rect: Rect, width: number, height: number): Rect {
  const x = Math.max(0, Math.min(width, rect.x, rect.x + rect.w))
  const y = Math.max(0, Math.min(height, rect.y, rect.y + rect.h))
  return {
    ...rect,
    x,
    y,
    w: Math.max(0, Math.min(width, Math.max(rect.x, rect.x + rect.w)) - x),
    h: Math.max(0, Math.min(height, Math.max(rect.y, rect.y + rect.h)) - y),
  }
}
export interface Picker {
  kind: 'date' | 'time' | 'datetime-local' | 'month' | 'week' | 'color'
  value: string
  min: string
  max: string
  base: string
  step: string
  required: boolean
}
export interface Caret {
  x: number
  y: number
  height: number
}
export interface PageDialog {
  id: number
  type: 'alert' | 'confirm' | 'prompt' | 'beforeunload' | 'picker'
  picker?: Picker
  origin: string
  message: string
  default: string
}
interface Reply extends Partial<DirectOffer> {
  active?: boolean
  dialog?: PageDialog | null
  caret?: Caret
  selection?: PageSelection
  editable?: boolean
  boxes?: [number, number, number, number][]
  cursor?: string
  color?: string
  request?: number
  tabs?: BrowserTab[]
  agentTabId?: string
  name?: string
  created?: string
  watching?: string
  error?: string
  tabId?: string
  info?: Capture
  image?: string
}

export interface PageSelection {
  text: string
  url: string
  link: string
}

export function browserProtocols(token: string) {
  const auth = btoa(
    Array.from(new TextEncoder().encode(token), (b) => String.fromCharCode(b)).join(''),
  )
    .replaceAll('+', '-')
    .replaceAll('/', '_')
    .replace(/=+$/, '')
  return ['ariadne.browser', 'ariadne.auth.' + auth]
}

export function applyFrame(previous: ArrayBuffer | undefined, frame: ArrayBuffer) {
  const bytes = new Uint8Array(frame)
  if (bytes[0] === 255 && bytes[1] === 216) return frame
  if (!previous || frame.byteLength < 9 || bytes[0] !== 0) return
  const header = new DataView(frame)
  const start = header.getUint32(1),
    end = header.getUint32(5)
  if (start + end > previous.byteLength) return
  const next = new Uint8Array(start + frame.byteLength - 9 + end)
  next.set(new Uint8Array(previous, 0, start))
  next.set(bytes.subarray(9), start)
  next.set(new Uint8Array(previous, previous.byteLength - end), next.length - end)
  return next.buffer
}

type ViewportProvider = () => Record<string, unknown> | undefined
export function browserSession() {
  const tabs = shallowRef<BrowserTab[]>([])
  const selected = shallowRef('')
  const agentActivity = shallowRef('')
  const dialog = shallowRef<PageDialog>()
  const caret = shallowRef<Caret>()
  function answerDialog(id: number, accept: boolean, text: string) {
    if (dialog.value?.id !== id) return
    if (send('answerDialog', { request: id, accept, text })) dialog.value = undefined
  }
  const connected = shallowRef(false)
  const error = shallowRef('')
  const busy = shallowRef(false)
  const image = shallowRef('')
  // undefined while idle or waiting; null when this selection's capture failed.
  const capture = shallowRef<{ info: Capture; image: string } | null>()
  const hover = shallowRef<Rect>()
  const cursor = shallowRef('default')
  const selection = shallowRef<PageSelection>()
  let selectionRequest = 0
  let keyboardRequest = 0
  let boxes: NonNullable<Reply['boxes']> = []
  let mapTimer: ReturnType<typeof setTimeout> | undefined
  let mapRequest = 0
  function refreshKeyboardMap(delay = 0) {
    clearTimeout(mapTimer)
    if (!watching || !navigator.maxTouchPoints || document.hidden) return
    mapTimer = setTimeout(() => {
      if (watching !== selected.value || !watching || document.hidden) return
      send('keyboardMap', { request: ++mapRequest })
      refreshKeyboardMap(1500)
    }, delay)
  }
  function keyboardAt({ x, y }: { x: number; y: number }) {
    return boxes.some(([l, t, r, b]) => x >= l && x < r && y >= t && y < b)
  }
  let onKeyboard: ((editable: boolean) => void) | undefined
  function probeKeyboard(pos: { x: number; y: number }, done: (editable: boolean) => void) {
    onKeyboard = done
    send('keyboard', { ...pos, request: ++keyboardRequest })
  }
  function readSelection(pos?: { x: number; y: number }) {
    send('selection', { ...pos, request: ++selectionRequest })
  }
  function clearSelection() {
    onKeyboard = undefined
    selectionRequest++
    selection.value = undefined
  }
  let socket: WebSocket | undefined
  let lastFrame: ArrayBuffer | undefined
  let watching = ''
  let requested = ''
  let documentKey = ''
  let geometry = ''
  let generation = 0
  let colorRequest = 0
  let onColor: ((hex?: string) => void) | undefined
  function sampleColor(
    pos: { x: number; y: number },
    tab: BrowserTab,
    done: (hex?: string) => void,
  ) {
    const id = ++colorRequest
    const timeout = setTimeout(() => finish(), 5000)
    function finish(hex?: string) {
      clearTimeout(timeout)
      if (onColor !== finish) return
      onColor = undefined
      done(hex)
    }
    onColor = finish
    if (
      tab.id !== selected.value ||
      !send('sampleColor', { ...pos, width: tab.width, height: tab.height, request: id })
    )
      finish()
  }
  const audible = new Set<string>()
  const media = tabMedia(send, () => ({
    url,
    protocols: ['ariadne.media', ...browserProtocols(getToken() ?? '').slice(1)],
  }))
  let timer: ReturnType<typeof setTimeout> | undefined
  let request = 0
  function resetSelection() {
    clearSelection()
    request++
    capture.value = undefined
    hover.value = undefined
  }
  let views = 0
  const viewportProviders = new Set<ViewportProvider>()
  // Only the client which created or explicitly fitted a tab may follow rotation.
  const phoneTabs = new Set<string>()
  let opening = false
  let sourceUrl = ''
  let users = 0
  let url = ''
  let retry = 500
  function send(name: string, options: Record<string, unknown> = {}) {
    if (!socket || socket.readyState !== WebSocket.OPEN) return false
    socket.send(JSON.stringify({ name, tabId: selected.value, request, ...options }))
    return true
  }
  function clearImage() {
    onColor?.()
    caret.value = undefined
    clearTimeout(mapTimer)
    mapRequest++
    boxes = []
    lastFrame = undefined
    clearSelection()
    cursor.value = 'default'
    if (image.value) URL.revokeObjectURL(image.value)
    image.value = ''
  }
  function subscribe() {
    // Only the first visible view needs a default tab. Background chips
    // also receive state, and closing the last tab should leave it closed.
    if ((opening || sourceUrl) && views && connected.value && !document.hidden) {
      opening = false
      if (sourceUrl) {
        const address = sourceUrl
        sourceUrl = ''
        const existing = tabs.value.find((tab) => tab.url === address)
        if (existing) select(existing.id)
        else command('new', { url: address })
      } else if (!tabs.value.length) command('ensureTab')
    }
    const item =
      views && !document.hidden ? tabs.value.find((t) => t.id === selected.value) : undefined
    const tab = item?.id ?? ''
    const paused = !!(views && selected.value && document.hidden)
    const key = item
      ? [tab, item.document, item.url === 'about:blank'].join('/')
      : paused
        ? 'paused'
        : ''
    if (!views || agentActivity.value !== selected.value) agentActivity.value = ''
    const nextGeometry = item ? [item.width, item.height, item.dpr].join('/') : ''
    if (key === documentKey && geometry === nextGeometry) return
    geometry = nextGeometry
    if (key === documentKey && item && item.url !== 'about:blank') {
      // The capture track follows the tab. Keep its decoder, audio and
      // transport alive, but invalidate viewport-relative interactions.
      resetSelection()
      clearImage()
      if (media.fallback.value) {
        // The JPEG screencast has fixed dimensions. Renew only that watch,
        // without retrying video negotiation for every resize.
        watching = ''
        send('watch', { tabId: tab, request: ++generation, delta: true })
      } else if (watching) refreshKeyboardMap()
      return
    }
    watching = ''
    media.close()
    media.muted.value = !audible.has(tab)
    clearImage()
    // Don't queue a continuous JPEG stream ahead of the media handshake
    // on a remote link. A fallback watch explicitly resumes live JPEG.
    const preview =
      !!item &&
      item.url !== 'about:blank' &&
      typeof VideoDecoder !== 'undefined' &&
      !loopback(location.hostname)
    if (send('watch', { tabId: tab, request: ++generation, delta: true, preview, paused })) {
      if (requested !== tab) dialog.value = undefined
      requested = tab
      documentKey = key
    }
  }
  function select(id: string) {
    if (selected.value !== id) resetSelection()
    selected.value = id
    error.value = ''
    subscribe()
  }
  function toggleSound() {
    if (media.fallback.value) {
      documentKey = ''
      subscribe()
    } else if (media.playing.value) {
      media.toggleSound()
      if (media.muted.value) audible.delete(selected.value)
      else audible.add(selected.value)
    }
  }
  function setTransport(value: Transport) {
    media.preferred.value = value
    try {
      localStorage.setItem(transportKey, value)
    } catch {
      /* private browsing */
    }
    documentKey = ''
    subscribe()
  }
  function command(name: string, options: Record<string, unknown> = {}) {
    error.value = ''
    if ((name === 'new' || name === 'ensureTab') && !('width' in options)) {
      const viewport = viewportProviders.values().next().value?.()
      if (viewport) options = { ...viewport, ...options }
    }
    if (send(name, options)) busy.value = true
  }
  function connect() {
    if (!users || socket || typeof WebSocket === 'undefined') return
    const token = getToken()
    if (!token) return
    const ws = new WebSocket(url, browserProtocols(token))
    ws.binaryType = 'arraybuffer'
    socket = ws
    ws.addEventListener('message', (event) => {
      if (socket !== ws) return
      if (typeof event.data !== 'string') {
        if (!watching || watching !== requested || watching !== selected.value) return
        media.jpegBytes(event.data.byteLength)
        lastFrame = applyFrame(lastFrame, event.data)
        if (!lastFrame) return
        const previous = image.value
        image.value = URL.createObjectURL(new Blob([lastFrame], { type: 'image/jpeg' }))
        if (previous) requestAnimationFrame(() => URL.revokeObjectURL(previous))
        return
      }
      const msg = JSON.parse(event.data) as Reply
      if (msg.name === 'agentActivity') {
        if (views && msg.tabId === selected.value) agentActivity.value = msg.active ? msg.tabId : ''
        return
      }
      if (msg.name === 'caret') {
        if (msg.tabId === requested && msg.tabId === selected.value) caret.value = msg.caret
        return
      }
      if (msg.name === 'dialog') {
        if (msg.tabId === requested && msg.tabId === selected.value)
          dialog.value = msg.dialog ?? undefined
        return
      }
      if (msg.watching !== undefined) {
        if (msg.request !== generation) return
        lastFrame = undefined
        watching = msg.watching
        refreshKeyboardMap()
        if (
          watching &&
          watching === requested &&
          !media.fallback.value &&
          tabs.value.find((t) => t.id === watching)?.url !== 'about:blank'
        )
          void media.start(generation)
        return
      }
      if (msg.name === 'mediaOffer') {
        if (msg.tabId === watching && msg.request === generation && msg.transport)
          media.offer({
            transport: msg.transport,
            ticket: msg.ticket,
            pin: msg.pin,
            port: msg.port,
          })
        return
      }
      if (msg.name === 'sampleColor') {
        if (msg.request === colorRequest && msg.tabId === selected.value) onColor?.(msg.color)
        return
      }
      if (msg.name === 'cursor') {
        if (
          msg.request === request &&
          msg.tabId === selected.value &&
          watching === selected.value
        ) {
          const keyword = msg.cursor ?? ''
          cursor.value =
            /^[a-z-]{1,30}$/.test(keyword) && CSS.supports('cursor', keyword) ? keyword : 'default'
        }
        return
      }
      if (msg.name === 'keyboardMap') {
        if (msg.request === mapRequest && msg.tabId === watching && watching === selected.value)
          boxes = msg.boxes ?? []
        return
      }
      if (msg.name === 'keyboard') {
        if (msg.request === keyboardRequest && msg.tabId === selected.value) {
          const done = onKeyboard
          onKeyboard = undefined
          done?.(msg.editable === true)
        }
        return
      }
      if (msg.name === 'selection') {
        if (msg.request === selectionRequest && msg.tabId === selected.value && msg.selection)
          selection.value = msg.selection
        return
      }
      if (msg.tabs) {
        tabs.value = msg.tabs
        for (const id of phoneTabs)
          if (!msg.tabs.some((t) => t.id === id && t.mobile && t.dpr)) phoneTabs.delete(id)
        for (const id of audible) if (!tabs.value.some((tab) => tab.id === id)) audible.delete(id)
        connected.value = true
        retry = 500
        if (!msg.tabs.some((t) => t.id === selected.value)) {
          selected.value =
            msg.tabs.find((t) => t.id === msg.agentTabId)?.id ?? msg.tabs[0]?.id ?? ''
        }
        subscribe()
        return
      }
      if (msg.name === 'capture' || msg.name === 'inspect') {
        if (msg.request !== request || msg.tabId !== selected.value) return
        if (msg.name === 'capture') {
          capture.value =
            msg.info && msg.image
              ? { info: msg.info, image: 'data:image/jpeg;base64,' + msg.image }
              : null
        } else hover.value = msg.info?.rect
        if (!msg.error) return
      }
      if (msg.error) {
        error.value = msg.error
        busy.value = false
        return
      }
      busy.value = false
      if (
        (msg.name === 'new' || msg.name === 'ensureTab') &&
        msg.created &&
        tabs.value.some((t) => t.id === msg.created && t.mobile && t.dpr)
      )
        phoneTabs.add(msg.created)
      if (msg.name === 'new' && msg.created) select(msg.created)
    })
    ws.addEventListener('close', () => {
      if (socket !== ws) return
      socket = undefined
      agentActivity.value = ''
      dialog.value = undefined
      connected.value = busy.value = false
      requested = watching = documentKey = ''
      media.close()
      clearImage()
      timer = setTimeout(connect, retry)
      retry = Math.min(10000, retry * 2)
    })
  }
  function attach(id: string, view: boolean, viewport?: ViewportProvider) {
    users++
    if (view) {
      if (viewport) viewportProviders.add(viewport)
      if (!views) opening = true
      views++
    }
    url =
      (location.protocol === 'https:' ? 'wss://' : 'ws://') +
      location.host +
      '/api/conversations/' +
      encodeURIComponent(id) +
      '/browser'
    if (users === 1) document.addEventListener('visibilitychange', subscribe)
    connect()
    subscribe()
    return () => {
      if (viewport) viewportProviders.delete(viewport)
      if (view) views--
      if (!views) phoneTabs.clear()
      subscribe()
      if (--users === 0) {
        document.removeEventListener('visibilitychange', subscribe)
        clearTimeout(timer)
        socket?.close()
        socket = undefined
        dialog.value = undefined
        requested = watching = documentKey = ''
        media.close()
        connected.value = busy.value = false
        clearImage()
      }
      return users
    }
  }
  return {
    phoneTabs,
    openSource(address: string) {
      sourceUrl = address
      subscribe()
    },
    media,
    setTransport,
    toggleSound,
    dialog,
    caret,
    answerDialog,
    inUse: () => users > 0,
    resetSelection,
    tabs,
    selected,
    agentActivity,
    image,
    connected,
    error,
    busy,
    capture,
    hover,
    cursor,
    selection,
    readSelection,
    probeKeyboard,
    sampleColor,
    refreshKeyboardMap,
    keyboardAt,
    clearSelection,
    select,
    send,
    command,
    attach,
  }
}
type Session = ReturnType<typeof browserSession>
const sessions = new Map<string, Session>()
export function useBrowser(
  id: Ref<string | null>,
  active: Ref<boolean>,
  view = false,
  viewport?: ViewportProvider,
) {
  const session = shallowRef<Session>()
  const stop = watch(
    [id, active],
    ([key, enabled], _, cleanup) => {
      if (!key || !enabled) {
        session.value = undefined
        return
      }
      const s = sessions.get(key) ?? browserSession()
      sessions.set(key, s)
      session.value = s
      const release = s.attach(key, view, viewport)
      cleanup(() => {
        // Opening the lazy-loaded pane deactivates the thread before the
        // new view mounts. Keep its selected ID across that transition.
        if (!release())
          setTimeout(() => {
            if (!s.inUse() && sessions.get(key) === s) sessions.delete(key)
          }, 5000)
      })
    },
    { immediate: true },
  )
  onScopeDispose(stop)
  return session
}
