// @vitest-environment happy-dom
import { afterEach, expect, test, vi } from 'vitest'
import { applyFrame, browserSession, visibleRect } from './live'
import { matchesSurface, loopback } from './media'
import { inspectorPreferences } from './preferences'
import { addressHost, phoneViewport } from './phone'

vi.mock('../rpc', () => ({ getToken: () => 'test-token' }))

class Socket extends EventTarget {
  static OPEN = 1
  static latest: Socket
  readyState = 1
  sent: { name: string; tabId: string; request: number }[] = []
  constructor(readonly url: string) {
    super()
    Socket.latest = this
  }
  send(message: string) {
    this.sent.push(JSON.parse(message))
  }
  close() {
    this.readyState = 3
  }
  reply(message: unknown) {
    this.dispatchEvent(new MessageEvent('message', { data: JSON.stringify(message) }))
  }
}

afterEach(() => vi.unstubAllGlobals())

test('only the selected tab resumes its own audio preference', () => {
  vi.stubGlobal('WebSocket', Socket)
  const s = browserSession()
  const leave = s.attach('thr_audio', true)
  Socket.latest.reply({ tabs: [{ id: 'a' }, { id: 'b' }] })
  s.media.playing.value = true
  s.toggleSound()
  expect(s.media.muted.value).toBe(false)
  s.select('b')
  expect(s.media.muted.value).toBe(true)
  s.select('a')
  expect(s.media.muted.value).toBe(false)
  leave()
})

test('favor local encoding speed on loopback only', () => {
  for (const host of ['localhost', '127.0.0.1', '[::1]']) expect(loopback(host)).toBe(true)
  expect(loopback('localhost.example')).toBe(false)
})

test('remote preview requests one JPEG, then resumes live JPEG if media is unavailable', () => {
  vi.stubGlobal('WebSocket', Socket)
  vi.stubGlobal('location', {
    hostname: 'remote.example',
    host: 'remote.example',
    protocol: 'https:',
  })
  vi.stubGlobal('VideoDecoder', vi.fn())
  vi.stubGlobal('AudioDecoder', undefined)
  const session = browserSession()
  const leave = session.attach('thr_preview', true)
  const ws = Socket.latest
  ws.reply({ tabs: [{ id: 'a', url: 'https://example.org/' }] })
  const first = ws.sent.at(-1)!
  expect(first).toMatchObject({ name: 'watch', preview: true, tabId: 'a' })
  ws.reply({ watching: 'a', request: first.request })
  expect(session.media.fallback.value).toBe(true)
  expect(ws.sent.at(-1)).toMatchObject({ name: 'watch', tabId: 'a', request: first.request })
  expect(ws.sent.at(-1)).not.toHaveProperty('preview', true)
  leave()
})

test('reject cropped share-indicator frames but allow proportional adaptation', () => {
  const viewport = { width: 1280, height: 800 }
  for (const [w, h, ok] of [
    [1920, 1114, false],
    [1920, 1200, true],
    [1920, 1202, true],
    [2560, 1600, true],
    [2560, 1514, false],
    [1280, 800, true],
    [640, 400, true],
  ] as const)
    expect(matchesSurface(w, h, viewport)).toBe(ok)
})

test('fallback reconstructs splices only against the current subscription', () => {
  const raw = new Uint8Array([255, 216, 12, 23, 34, 45, 255, 217]).buffer
  const patch = new Uint8Array([0, 0, 0, 0, 3, 0, 0, 0, 2, 99, 98]).buffer
  expect(applyFrame(undefined, raw)).toBe(raw)
  expect(applyFrame(undefined, patch)).toBeUndefined()
  expect(applyFrame(raw, patch)).toEqual(new Uint8Array([255, 216, 12, 99, 98, 255, 217]).buffer)
})

test('DevTools starts with the host language and theme in a separate preference store', () => {
  const dark = inspectorPreferences('zh-CN', true)
  expect(dark.language).toBe('"zh"')
  expect(dark['ui-theme']).toBe('"dark"')
  const light = inspectorPreferences('en', false)
  expect(light.language).toBe('"en-US"')
  expect(light['ui-theme']).toBe('"default"')
  expect(dark.language).toBe('"zh"')
})

test('DevTools retains layout and devices without sharing history or page overrides', () => {
  const store = window.localStorage
  store.setItem('unrelated', 'keep')
  const first = inspectorPreferences('zh-CN', false, store)
  first['panel-selected-tab'] = '"network"'
  first['show-media-query-inspector'] = 'true'
  first['emulation.show-rulers'] = 'true'
  first['inspector-view.split-view-state'] = '{"vertical":{"size":410}}'
  first.setItem('custom-emulated-device-list', '[{"title":"Tablet"}]')
  first.setItem('__remote__preserve-console-log', 'true')
  first['console-history'] = '["private"]'
  first['cache-disabled'] = 'true'
  first['emulation.show-device-mode'] = 'true'
  const second = inspectorPreferences('en', true, store)
  expect(second['panel-selected-tab']).toBe('"network"')
  expect(second['show-media-query-inspector']).toBe('true')
  expect(second['emulation.show-rulers']).toBe('true')
  expect(second['inspector-view.split-view-state']).toBe('{"vertical":{"size":410}}')
  expect(second.getItem('custom-emulated-device-list')).toBe('[{"title":"Tablet"}]')
  expect(second['__remote__preserve-console-log']).toBe('true')
  expect(second['ui-theme']).toBe('"dark"')
  expect(second['console-history']).toBeUndefined()
  expect(second['cache-disabled']).toBeUndefined()
  expect(second['emulation.show-device-mode']).toBeUndefined()
  second.clear()
  expect(inspectorPreferences('en', false, store)['panel-selected-tab']).toBeUndefined()
  expect(store.getItem('unrelated')).toBe('keep')
  store.removeItem('unrelated')
})

test('color samples are scoped to one viewport and the latest click', () => {
  vi.stubGlobal('WebSocket', Socket)
  const session = browserSession()
  const leave = session.attach('thr_sample', true)
  const ws = Socket.latest
  const tab = { id: 'a', width: 460, height: 720, document: 1, dpr: 2.5 }
  ws.reply({ tabs: [tab] })
  const done = vi.fn()
  const click = () => session.sampleColor({ x: 32.5, y: 16 }, session.tabs.value[0]!, done)
  click()
  const stale = { ...ws.sent.at(-1), color: '#ffffff' }
  expect(stale).toMatchObject({
    name: 'sampleColor',
    tabId: 'a',
    x: 32.5,
    y: 16,
    width: 460,
    height: 720,
  })
  click()
  ws.reply(stale)
  expect(done).not.toHaveBeenCalled()
  ws.reply({ ...ws.sent.at(-1), color: '#3286cc' })
  expect(done).toHaveBeenCalledWith('#3286cc')
  click()
  const late = { ...ws.sent.at(-1), color: '#ffffff' }
  ws.reply({ tabs: [{ ...tab, document: 2 }] })
  ws.reply(late)
  expect(done).toHaveBeenLastCalledWith(undefined)
  leave()
})

test('web quotes reuse a matching tab or open the source instead of an empty default tab', () => {
  vi.stubGlobal('WebSocket', Socket)
  const session = browserSession()
  const address = 'https://local.test/quotes'
  const leave = session.attach('thr_quotes', false)
  const ws = Socket.latest
  session.openSource(address)
  const close = session.attach('thr_quotes', true)
  ws.reply({ tabs: [] })
  expect(ws.sent.filter((m) => m.name === 'new' || m.name === 'ensureTab')).toEqual([
    expect.objectContaining({ name: 'new', url: address }),
  ])
  ws.reply({
    tabs: [
      { id: 'x', url: 'about:blank' },
      { id: 'y', url: address },
    ],
  })
  session.openSource(address)
  expect(session.selected.value).toBe('y')
  expect(ws.sent.filter((m) => m.name === 'new')).toHaveLength(1)
  close()
  leave()
})

test('selection is cleared across tabs and ignores late replies', () => {
  vi.stubGlobal('WebSocket', Socket)
  const session = browserSession()
  const leave = session.attach('thr_selection', true)
  const ws = Socket.latest
  ws.reply({ tabs: [{ id: 'a' }, { id: 'b' }] })
  session.readSelection({ x: 12, y: 23 })
  const reply = {
    ...ws.sent.at(-1),
    selection: { text: 'example', url: 'https://example.org', link: '' },
  }
  ws.reply(reply)
  expect(session.selection.value?.text).toBe('example')
  session.select('b')
  ws.reply(reply)
  expect(session.selection.value).toBeUndefined()
  leave()
})

test('touch viewers can hit-test before a socket reply, without reusing stale field positions', async () => {
  vi.stubGlobal('WebSocket', Socket)
  vi.stubGlobal('navigator', { maxTouchPoints: 1 })
  const session = browserSession()
  const leave = session.attach('thr_fields', true)
  const socket = Socket.latest
  try {
    socket.reply({ tabs: [{ id: 'a' }, { id: 'b' }] })
    socket.reply({ watching: 'a', request: socket.sent.at(-1)!.request })
    await vi.waitFor(() => expect(socket.sent.at(-1)?.name).toBe('keyboardMap'))
    const reply = { ...socket.sent.at(-1), boxes: [[10, 20, 60, 50]] }
    socket.reply(reply)
    expect(session.keyboardAt({ x: 11, y: 21 })).toBe(true)
    expect(session.keyboardAt({ x: 60, y: 21 })).toBe(false)
    session.select('b')
    socket.reply(reply)
    expect(session.keyboardAt({ x: 11, y: 21 })).toBe(false)
  } finally {
    leave()
  }
})

test('a keyboard probe can only answer the latest gesture on the current page once', () => {
  vi.stubGlobal('WebSocket', Socket)
  const session = browserSession()
  const leave = session.attach('thr_keyboard', true)
  const socket = Socket.latest
  socket.reply({ tabs: [{ id: 'first' }, { id: 'second' }] })
  const focus = vi.fn()
  function probe() {
    session.probeKeyboard({ x: 10, y: 20 }, focus)
    return { ...socket.sent.at(-1), editable: true }
  }
  const stale = probe()
  const latest = probe()
  socket.reply(stale)
  expect(focus).not.toHaveBeenCalled()
  socket.reply(latest)
  socket.reply(latest)
  expect(focus).toHaveBeenCalledWith(true)
  const cancelled = probe()
  session.clearSelection()
  socket.reply(cancelled)
  const switched = probe()
  session.select('second')
  socket.reply(switched)
  expect(focus).toHaveBeenCalledTimes(1)
  leave()
})

test('cursor feedback belongs to the watched tab and accepts CSS keywords only', () => {
  vi.stubGlobal('WebSocket', Socket)
  vi.stubGlobal('CSS', { supports: () => true })
  const session = browserSession()
  const leave = session.attach('thr_cursor', true)
  const socket = Socket.latest
  socket.reply({ tabs: [{ id: 'first' }, { id: 'second' }] })
  socket.reply({ watching: 'first', request: socket.sent.at(-1)!.request })
  session.send('mouseMoved')
  const feedback = { ...socket.sent.at(-1), name: 'cursor', cursor: 'pointer' }
  socket.reply(feedback)
  expect(session.cursor.value).toBe('pointer')
  socket.reply({ ...feedback, cursor: 'url(https://example.invalid/cursor), pointer' })
  expect(session.cursor.value).toBe('default')
  session.select('second')
  socket.reply(feedback)
  expect(session.cursor.value).toBe('default')
  leave()
})

test('a navigation restarts capture and discards stale answers, with explicit retry in JPEG mode', () => {
  vi.stubGlobal('WebSocket', Socket)
  const s = browserSession()
  const leave = s.attach('thr_media', true)
  const ws = Socket.latest
  const state = (document: number, width: number) =>
    ws.reply({ tabs: [{ id: 'a', document, url: 'https://local.test', width, height: 800 }] })
  state(1, 1280)
  const request = ws.sent.at(-1)!.request
  state(1, 1280)
  expect(ws.sent).toHaveLength(1)
  state(2, 1280)
  ws.reply({ watching: 'a', request })
  expect(s.media.fallback.value).toBe(false)
  ws.reply({ watching: 'a', request: ws.sent.at(-1)!.request })
  expect(s.media.fallback.value).toBe(true)
  s.toggleSound()
  expect(ws.sent).toHaveLength(3)
  expect(s.media.fallback.value).toBe(false)
  state(2, 390)
  // The retry is still negotiating. A resize must not restart it.
  expect(ws.sent).toHaveLength(3)
  ws.reply({ watching: 'a', request: ws.sent.at(-1)!.request })
  state(2, 460)
  expect(ws.sent).toHaveLength(4)
  expect(s.media.fallback.value).toBe(true)
  expect(ws.sent.at(-1)).toMatchObject({ name: 'watch', tabId: 'a' })
  leave()
  expect(ws.sent.at(-1)).toMatchObject({ name: 'watch', tabId: '' })
})

test('resize and DPR changes keep the active media session and invalidate coordinates', () => {
  vi.stubGlobal('WebSocket', Socket)
  const s = browserSession()
  const leave = s.attach('thr_resize', true)
  const ws = Socket.latest
  const state = (width: number, height: number, dpr: number) =>
    ws.reply({ tabs: [{ id: 'a', document: 1, width, height, dpr, url: 'https://example.org' }] })
  state(1280, 800, 1)
  s.media.direct.value = s.media.active.value = 'websocket'
  s.media.playing.value = true
  s.media.muted.value = false
  const sample = vi.fn()
  s.sampleColor({ x: 21, y: 10 }, s.tabs.value[0]!, sample)
  state(390, 844, 2)
  state(390, 844, 3)
  state(844, 390, 3)
  expect(sample).toHaveBeenCalledWith(undefined)
  expect(ws.sent.filter((cmd) => cmd.name === 'watch')).toHaveLength(1)
  expect(s.media.playing.value).toBe(true)
  expect(s.media.muted.value).toBe(false)
  s.setTransport('websocket')
  expect(ws.sent.filter((cmd) => cmd.name === 'watch')).toHaveLength(2)
  leave()
})

test('only the current capture can fail a selection', () => {
  vi.stubGlobal('WebSocket', Socket)
  const s = browserSession()
  const leave = s.attach('thr_capture', true)
  const ws = Socket.latest
  ws.reply({ tabs: [{ id: 'one' }] })
  s.send('capture')
  const stale = { ...ws.sent.at(-1), error: 'late' }
  s.resetSelection()
  s.send('capture')
  const current = { ...ws.sent.at(-1), error: 'capture failed' }
  ws.reply(stale)
  ws.reply({ ...current, tabId: 'other' })
  expect(s.error.value).toBe('')
  expect(s.capture.value).toBeUndefined()
  ws.reply(current)
  expect(s.capture.value).toBeNull()
  expect(s.error.value).toBe('capture failed')
  leave()
})

test('only the visible pane streams and agent focus does not override a selected bubble', () => {
  vi.stubGlobal('WebSocket', Socket)
  const s = browserSession()
  const leave = s.attach('thr_a', false)
  const socket = Socket.latest
  expect(socket.url).toMatch(/\/api\/conversations\/thr_a\/browser$/)
  const state = { tabs: [{ id: 'one' }, { id: 'two' }], agentTabId: 'one' }
  socket.reply(state)
  expect(s.selected.value).toBe('one')
  s.select('two')
  expect(socket.sent).toEqual([])
  const hide = s.attach('thr_a', true)
  expect(socket.sent.at(-1)).toMatchObject({ name: 'watch', tabId: 'two' })
  socket.reply(state)
  expect(s.selected.value).toBe('two')
  s.send('capture')
  const capture = {
    ...socket.sent.at(-1),
    image: 'frame',
    info: { url: 'https://local.test', width: 1280, height: 800 },
  }
  s.resetSelection()
  socket.reply(capture)
  expect(s.capture.value).toBeUndefined()
  s.send('capture')
  socket.reply({ ...capture, ...socket.sent.at(-1) })
  expect(s.capture.value?.image).toContain('frame')
  s.select('one')
  expect(s.capture.value).toBeUndefined()
  hide()
  expect(socket.sent.at(-1)).toMatchObject({ name: 'watch', tabId: '' })
  expect(socket.readyState).toBe(1)
  leave()
  expect(socket.readyState).toBe(3)
})

test('only the viewed tab can offer takeover, and visibility pauses are distinct from leaving', () => {
  vi.stubGlobal('WebSocket', Socket)
  const session = browserSession()
  const leave = session.attach('thr_control', false)
  const close = session.attach('thr_control', true)
  const socket = Socket.latest
  const state = { tabs: [{ id: 'one' }, { id: 'two' }], agentTabId: 'one' }
  socket.reply(state)
  const activity = { name: 'agentActivity', tabId: 'one', active: true }
  socket.reply({ ...activity, tabId: 'two' })
  expect(session.agentActivity.value).toBe('')
  socket.reply(activity)
  expect(session.agentActivity.value).toBe('one')
  session.send('take')
  expect(socket.sent.at(-1)).toMatchObject({ name: 'take', tabId: 'one' })
  socket.reply({ ...activity, active: false })
  expect(session.agentActivity.value).toBe('')
  session.select('two')
  socket.reply(activity)
  expect(session.agentActivity.value).toBe('')
  expect(socket.sent.at(-1)).toMatchObject({ name: 'watch', tabId: 'two', paused: false })
  const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(true)
  try {
    document.dispatchEvent(new Event('visibilitychange'))
    expect(socket.sent.at(-1)).toMatchObject({ name: 'watch', tabId: '', paused: true })
    close()
    expect(socket.sent.at(-1)).toMatchObject({ name: 'watch', tabId: '', paused: false })
  } finally {
    hidden.mockRestore()
    leave()
  }
})

test('only new tabs use phone metrics, measured at creation and detached with the view', () => {
  vi.stubGlobal('WebSocket', Socket)
  const s = browserSession()
  const leave = s.attach('thread', false)
  const socket = Socket.latest
  socket.reply({ tabs: [] })
  let height = 743
  const hide = s.attach('thread', true, () => phoneViewport(390, height, 3))
  expect(socket.sent.at(-1)).toMatchObject({
    name: 'ensureTab',
    width: 390,
    height: 743,
    touch: true,
    mobile: true,
    dpr: 3,
  })
  socket.reply({ tabs: [{ id: 'desktop', width: 1280, height: 800, url: 'about:blank' }] })
  expect(socket.sent.map((m) => m.name)).toEqual(['ensureTab', 'watch'])
  height = 630
  s.command('new', { url: 'https://example.org' })
  expect(socket.sent.at(-1)).toMatchObject({ name: 'new', width: 390, height: 630, dpr: 3 })
  socket.reply({
    tabs: [
      { id: 'phone', mobile: true, dpr: 3 },
      { id: 'remote', mobile: true, dpr: 3 },
    ],
  })
  socket.reply({ name: 'new', created: 'phone' })
  expect([...s.phoneTabs]).toEqual(['phone'])
  s.command('open', { url: 'https://example.org' })
  expect(socket.sent.at(-1)).not.toHaveProperty('width')
  hide()
  expect(s.phoneTabs.size).toBe(0)
  const close = s.attach('thread', true)
  s.command('new')
  expect(socket.sent.at(-1)).not.toHaveProperty('width')
  close()
  leave()
})

test('the compact location hides paths but preserves ports', () => {
  expect(addressHost('https://example.org:8080/a?b')).toBe('example.org:8080')
  expect(addressHost('chrome://version/')).toBe('version')
  expect(addressHost('')).toBe('')
})

test('only opening an empty browser view requests an initial tab, once per opening', () => {
  vi.stubGlobal('WebSocket', Socket)
  const session = browserSession()
  const leave = session.attach('thr_empty', false)
  const socket = Socket.latest
  socket.reply({ tabs: [] })
  expect(socket.sent).toEqual([])
  const hide = session.attach('thr_empty', true)
  const hideSecond = session.attach('thr_empty', true)
  socket.reply({ tabs: [] })
  expect(socket.sent.map((m) => m.name)).toEqual(['ensureTab'])
  socket.reply({ tabs: [{ id: 'blank', url: 'about:blank' }] })
  expect(session.selected.value).toBe('blank')
  socket.reply({ tabs: [] })
  hideSecond()
  hide()
  const reopen = session.attach('thr_empty', true)
  expect(socket.sent.filter((m) => m.name === 'ensureTab')).toHaveLength(2)
  reopen()
  leave()
})

test('opening before the first server state preserves existing tabs', () => {
  vi.stubGlobal('WebSocket', Socket)
  const session = browserSession()
  const leave = session.attach('thr_existing', true)
  const socket = Socket.latest
  expect(socket.sent).toEqual([])
  socket.reply({ tabs: [{ id: 'existing' }] })
  expect(socket.sent.map((m) => m.name)).toEqual(['watch'])
  leave()
})

test('IME coordinates and picker replies belong to the active viewer and tab', () => {
  vi.stubGlobal('WebSocket', Socket)
  const session = browserSession()
  const leave = session.attach('thr_ime', true)
  const socket = Socket.latest
  socket.reply({ tabs: [{ id: 'first' }, { id: 'second' }] })
  const caret = { x: 212, y: 328, height: 22 }
  const event = { name: 'caret', tabId: 'first', caret }
  socket.reply(event)
  expect(session.caret.value).toEqual(caret)
  session.select('second')
  socket.reply(event)
  expect(session.caret.value).toBeUndefined()
  const picker = { kind: 'time', value: '10:15', step: '900' }
  socket.reply({ name: 'dialog', tabId: 'second', dialog: { id: 12, type: 'picker', picker } })
  session.answerDialog(12, true, '11:45')
  expect(socket.sent.at(-1)).toMatchObject({
    name: 'answerDialog',
    request: 12,
    tabId: 'second',
    text: '11:45',
    accept: true,
  })
  leave()
})

test('dialogs follow the watched tab and only the active prompt can receive a reply', () => {
  vi.stubGlobal('WebSocket', Socket)
  const session = browserSession()
  const leave = session.attach('thr_dialog', true)
  const socket = Socket.latest
  socket.reply({ tabs: [{ id: 'a' }, { id: 'b' }] })
  const prompt = {
    id: 5,
    type: 'prompt',
    message: 'Name?',
    default: 'example',
    origin: 'https://example.com',
  }
  const event = { name: 'dialog', tabId: 'a', dialog: prompt }
  socket.reply(event)
  expect(session.dialog.value).toEqual(prompt)
  session.answerDialog(4, true, 'stale')
  expect(socket.sent.at(-1)?.name).toBe('watch')
  session.answerDialog(5, true, '')
  expect(socket.sent.at(-1)).toMatchObject({
    name: 'answerDialog',
    tabId: 'a',
    request: 5,
    accept: true,
    text: '',
  })
  expect(session.dialog.value).toBeUndefined()
  socket.reply(event)
  session.select('b')
  expect(session.dialog.value).toBeUndefined()
  socket.reply(event)
  expect(session.dialog.value).toBeUndefined()
  socket.reply({ ...event, tabId: 'b' })
  expect(session.dialog.value).toEqual(prompt)
  socket.reply({ ...event, tabId: 'b', dialog: null })
  expect(session.dialog.value).toBeUndefined()
  leave()
})

test('reverse drags and partially visible elements use clipped source pixels', () => {
  expect(visibleRect({ x: 80, y: 120, w: -100, h: -95 }, 100, 100)).toEqual({
    x: 0,
    y: 25,
    w: 80,
    h: 75,
  })
  const rect = visibleRect({ x: 20, y: -5, w: 90, h: 30, tag: 'button' }, 100, 100)
  expect(rect).toEqual({ x: 20, y: 0, w: 80, h: 25, tag: 'button' })
})
