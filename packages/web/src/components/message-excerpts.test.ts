// @vitest-environment happy-dom
import type { MessageExcerpt, MessageView } from '@ariadne/core'
import { afterEach, expect, test, vi } from 'vitest'
import {
  excerptRange,
  excerptTarget,
  revealExcerpt,
  selectedExcerpt,
  sourceChanged,
} from './message-excerpts'

const source = {
  id: 'msg_a',
  conversationId: 'thr_a',
  kind: 'chat',
  author: 'thread',
  editedAt: 42,
} as MessageView
const messages = new Map([[source.id, source]])

function row(id: string, html: string) {
  const el = document.createElement('div')
  el.dataset.messageId = id
  el.innerHTML = `<div class="dou-chat-message__text">${html}</div>`
  document.body.append(el)
  return el
}
function select(start: Node, from: number, end: Node, to: number) {
  const range = new Range()
  range.setStart(start, from)
  range.setEnd(end, to)
  const selection = window.getSelection()!
  selection.removeAllRanges()
  selection.addRange(range)
  return selection
}
afterEach(() => {
  vi.useRealTimers()
  vi.restoreAllMocks()
  window.getSelection()?.removeAllRanges()
  document.body.replaceChildren()
})

test.each([
  ['首句', 1020, 0],
  ['尾句', 3090, 0],
  ['顶栏下', 1818, 72], // Inside the viewport at y=8..32, but obscured by the header.
] as const)(
  'reveals %s after the virtual list finishes centering a 2100px row',
  (text, top, inset) => {
    const viewport = document.createElement('div')
    viewport.style.scrollPaddingBlockStart = `${inset}px`
    document.body.append(viewport)
    const el = row(source.id, '首句 … 顶栏下 … 尾句')
    viewport.append(el)
    const node = el.firstElementChild!.firstChild!
    const index = node.textContent!.indexOf(text)
    const { excerpt } = selectedExcerpt(
      viewport,
      messages,
      select(node, index, node, index + text.length),
    )!
    vi.spyOn(viewport, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 0, 500, 600))
    const position = () => new DOMRect(0, top - viewport.scrollTop, 68, 24)
    vi.spyOn(Range.prototype, 'getBoundingClientRect').mockImplementation(position)
    const queue: FrameRequestCallback[] = []
    vi.spyOn(window, 'requestAnimationFrame').mockImplementation((cb) => queue.push(cb))
    const clear = revealExcerpt(viewport, source.id, excerpt, false, 120, () => {})
    for (let frame = 0; frame < 6; frame++) {
      if (frame < 2) viewport.scrollTop = 1810
      for (const cb of queue.splice(0)) cb(frame * 16)
    }
    expect(position().top).toBeGreaterThanOrEqual(inset)
    expect(position().bottom).toBeLessThanOrEqual(480)
    clear()
  },
)

test.each(['match', 'cancel'] as const)(
  'a delayed link label in a long history row: %s',
  async (action) => {
    vi.useFakeTimers()
    const viewport = document.createElement('div')
    document.body.append(viewport)
    vi.spyOn(viewport, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 0, 500, 600))
    const position = () => new DOMRect(0, 1000 - viewport.scrollTop, 120, 24)
    const measured = vi.spyOn(Range.prototype, 'getBoundingClientRect').mockImplementation(position)
    const excerpt: MessageExcerpt = {
      conversationId: source.conversationId,
      messageId: source.id,
      author: source.author,
      citeId: '',
      text: '处理 #31 后再发布',
      note: '',
      offset: 0,
      editedAt: 42,
    }
    const clear = revealExcerpt(viewport, source.id, excerpt, false, 120, () => {})
    await vi.advanceTimersByTimeAsync(64)
    const el = row(source.id, '处理 <a>https://github.com/daidr/dou-ui/issues/31</a> 后再发布')
    viewport.append(el)
    viewport.scrollTop = 1810
    await vi.advanceTimersByTimeAsync(210)
    expect(position().top).toBe(-810)
    if (action === 'cancel') clear()
    el.querySelector('a')!.innerHTML = '<span>#31</span>'
    await vi.advanceTimersByTimeAsync(48)
    if (action === 'match') {
      expect(position().top).toBeGreaterThanOrEqual(0)
      expect(position().bottom).toBeLessThanOrEqual(480)
      expect(measured).toHaveBeenCalledTimes(1)
    }
    // Neither a finished jump nor one superseded by a new target may scroll again.
    viewport.scrollTop = 1810
    el.querySelector('a')!.textContent = '#31'
    await vi.advanceTimersByTimeAsync(48)
    expect(position().top).toBe(-810)
    clear()
  },
)

test('captures a selection across formatted runs and finds the same occurrence', () => {
  const el = row(source.id, '🪴开门时间 / <strong>开门</strong>时间 ')
  const body = el.firstElementChild!
  const start = body.querySelector('strong')!.firstChild!
  const selection = select(start, 0, body.lastChild!, 3)
  const picked = selectedExcerpt(el, messages, selection)!
  expect(picked.excerpt).toEqual({
    messageId: source.id,
    conversationId: 'thr_a',
    author: 'thread',
    citeId: '',
    text: '开门时间',
    note: '',
    offset: '🪴开门时间 / '.length,
    editedAt: 42,
  })
  selection.removeAllRanges()
  const range = excerptRange(el, picked.excerpt, false)!
  expect(range.startContainer).toBe(start)
  expect(range.toString()).toBe('开门时间')
  // Repeated text after an edit cannot be located safely by its old offset.
  expect(excerptRange(el, picked.excerpt, true)).toBeUndefined()
  expect(sourceChanged(picked.excerpt, source)).toBe(false)
  expect(sourceChanged(picked.excerpt, { ...source, editedAt: 51 })).toBe(true)
  el.firstElementChild!.innerHTML = '改为<em>开门</em>时间'
  expect(excerptRange(el, picked.excerpt, true)?.toString()).toBe('开门时间')
  el.firstElementChild!.textContent = '已取消'
  expect(excerptRange(el, picked.excerpt, true)).toBeUndefined()
})

test('quotes across thread icons without copying layout breaks or losing real line breaks', () => {
  const link = '<a class="inline-ref"><span><span role="img"></span>卡</span>片布局</a>'
  const el = row(
    source.id,
    `<p>前文。请先看${link}，再看 ${link} 的结果。</p><p>${link}<br>${link}</p>`,
  )
  const start = el.querySelector('p')!.firstChild!
  const end = el.querySelectorAll('a')[3]!.lastChild!
  const selection = select(start, 3, end, 2)
  // Chromium inserts a newline before the first letter beside each status icon.
  vi.spyOn(selection, 'toString').mockReturnValue(
    '请先看\n卡片布局，再看 \n卡片布局 的结果。\n\n卡片布局\n卡片布',
  )
  const { excerpt } = selectedExcerpt(el, messages, selection)!
  expect(excerpt.text).toBe('请先看卡片布局，再看 卡片布局 的结果。\n\n卡片布局\n卡片布')
  expect(excerpt.offset).toBe(3)
  expect(excerpt.linkLabels).toBeUndefined()
  const range = excerptRange(el, excerpt, false)!
  expect(range.startContainer).toBe(start)
  expect(range.endContainer).toBe(end)
  expect(range.endOffset).toBe(2)
})

test('selecting just the thread title locates the linked occurrence, not identical prose', () => {
  const el = row(source.id, '卡片布局：<a class="inline-ref"><span>卡</span>片布局</a>。')
  const link = el.querySelector('a')!
  const start = link.querySelector('span')!.firstChild!
  const selection = select(start, 0, link.lastChild!, 3)
  const { excerpt } = selectedExcerpt(el, messages, selection)!
  expect(excerpt.text).toBe('卡片布局')
  expect(excerptRange(el, excerpt, false)?.startContainer).toBe(start)
})

test('uses DOM whitespace for the offset when the selection starts before a repeated title', () => {
  const el = row(source.id, '说明卡片布局： <a class="inline-ref"><span>卡</span>片布局</a>！')
  const link = el.querySelector('a')!
  const selection = select(link.previousSibling!, '说明卡片布局：'.length, link.lastChild!, 3)
  vi.spyOn(selection, 'toString').mockReturnValue(' \n卡片布局')
  const { excerpt } = selectedExcerpt(el, messages, selection)!
  expect(excerpt.text).toBe('卡片布局')
  expect(excerpt.offset).toBe('说明卡片布局： '.length)
  expect(excerptRange(el, excerpt, false)?.startContainer).toBe(
    link.querySelector('span')!.firstChild,
  )
})

test('keeps plain text and real breaks even when a later thread has the same title', () => {
  const el = row(source.id, '<p>原文<br>卡片布局</p><p>详见<a class="inline-ref">卡片布局</a></p>')
  const p = el.querySelector('p')!
  const selection = select(p.firstChild!, 0, p.lastChild!, 4)
  vi.spyOn(selection, 'toString').mockReturnValue('原文\n卡片布局')
  const { excerpt } = selectedExcerpt(el, messages, selection)!
  expect(excerpt.text).toBe('原文\n卡片布局')
  expect(excerptRange(el, excerpt, false)?.endContainer).toBe(p.lastChild)
})

test('only shortened links touched by the selection supply their URL and complete label', () => {
  const pr = 'https://github.com/daidr/dou-ui/pull/472'
  const issue = 'https://github.com/daidr/dou-ui/issues/31'
  const el = row(
    source.id,
    `参见 <a data-excerpt-url="${pr}">#472</a> 的更新，处理 <a data-excerpt-url="${issue}">#31</a>。`,
  )
  const [first, second] = el.querySelectorAll('a')
  const start = el.firstElementChild!.firstChild!
  const both = selectedExcerpt(el, messages, select(start, 0, second!.firstChild!, 2))!.excerpt
  expect(both).toMatchObject({
    text: '参见 #472 的更新，处理 #3',
    linkLabels: { [pr]: '#472', [issue]: '#31' },
  })
  const one = selectedExcerpt(el, messages, select(start, 0, first!.firstChild!, 4))!.excerpt
  expect(one.linkLabels).toEqual({ [pr]: '#472' })
})

test('ignores other panes, uncommitted rows, cross-message ranges, buttons and whitespace', () => {
  const a = row(source.id, '  你好<button>复制</button>世界')
  const b = row('msg_b', '新消息')
  const start = a.firstElementChild!.firstChild!
  const end = b.firstElementChild!.firstChild!
  expect(selectedExcerpt(b, messages, select(start, 2, start, 4))).toBeUndefined()
  expect(selectedExcerpt(a, new Map(), select(start, 2, start, 4))).toBeUndefined()
  expect(selectedExcerpt(document.body, messages, select(start, 2, end, 1))).toBeUndefined()
  expect(
    selectedExcerpt(a, messages, select(start, 2, a.firstElementChild!.lastChild!, 2)),
  ).toBeUndefined()
  expect(selectedExcerpt(a, messages, select(start, 0, start, 2))).toBeUndefined()
  expect(selectedExcerpt(a, messages, select(start, 1, start, 1))).toBeUndefined()
})

test('a relayed selection uses the real relay and external cite ids, not a synthetic DOM id', () => {
  const relay: MessageView = {
    ...source,
    author: 'coordinator',
    kind: 'relay',
    editedAt: null,
    cites: [
      { messageId: 'a', conversationId: 'thr_a', at: 1, content: 'already here' },
      { messageId: 'b', conversationId: 'crd', at: 2, content: 'first' },
      { messageId: 'c', conversationId: 'crd', at: 3, content: 'second' },
    ],
  }
  const el = row(`${source.id}:1`, 'second')
  const start = el.firstElementChild!.firstChild!
  const excerpt: MessageExcerpt = selectedExcerpt(
    el,
    new Map([[relay.id, relay]]),
    select(start, 0, start, 6),
  )!.excerpt
  expect(excerpt).toMatchObject({
    messageId: source.id,
    citeId: 'c',
    author: 'user',
    text: 'second',
    editedAt: 0,
  })
  expect(excerptTarget(relay, excerpt)).toBe(el.dataset.messageId)
})
