import type { MessageExcerpt, MessageView } from '@ariadne/core'
import { externalCites, relayIdOf } from '../relays'

export const MAX_EXCERPTS = 10
export const MAX_EXCERPT_TEXT = 16000
const bodySelector = '.dou-chat-message__text, .relay-content'

function bodyOf(node: Node) {
  const element = node instanceof Element ? node : node.parentElement
  return element?.closest<HTMLElement>(bodySelector)
}

export function excerptTarget(message: MessageView, excerpt: MessageExcerpt) {
  const index = excerpt.citeId
    ? externalCites(message).findIndex((cite) => cite.messageId === excerpt.citeId)
    : 0
  return index > 0 ? `${message.id}:${index}` : message.id
}

export function excerptRow(viewport: HTMLElement, target: string) {
  return viewport.querySelector<HTMLElement>(`[data-message-id="${CSS.escape(target)}"]`)
}

export function sourceChanged(excerpt: MessageExcerpt, source: MessageView | undefined) {
  return !!source && (source.editedAt ?? 0) !== excerpt.editedAt
}

// Chromium can serialize the status icon before a thread title as a newline.
// Locate those joins by character position, not title (which may repeat). Keep
// the browser's whitespace everywhere else, including paragraph and table breaks.
function selectionText(body: Element, range: Range, selected: string) {
  if (!selected.includes('\n') || !body.querySelector('.inline-ref')) return selected
  const fragment = range.cloneContents()
  if (fragment.textContent?.replace(/\s/g, '') !== selected.replace(/\s/g, '')) return selected
  const nodes = document.createTreeWalker(fragment, NodeFilter.SHOW_ELEMENT | NodeFilter.SHOW_TEXT)
  const joins = new Set<number>()
  let count = 0
  let lineStart = 0
  for (let node = nodes.nextNode(); node; node = nodes.nextNode()) {
    if (node instanceof Element) {
      if (node.matches('br, p, li, th, td, h1, h2, h3, h4, h5, h6')) lineStart = count
      if (count > lineStart && node.matches('.inline-ref')) joins.add(count)
    } else {
      count += node.textContent!.replace(/\s/g, '').length
    }
  }
  let position = 0
  return selected.replace(/\S+|\n/g, (run) => {
    if (run === '\n') return joins.has(position) ? '' : run
    position += run.length
    return run
  })
}

/** Both ends must belong to a single committed message body in this pane. */
export function selectedExcerpt(
  viewport: HTMLElement,
  messages: ReadonlyMap<string, MessageView>,
  selection: Selection | null,
) {
  if (!selection || selection.rangeCount !== 1 || selection.isCollapsed) return
  const range = selection.getRangeAt(0)
  const body = bodyOf(range.startContainer)
  if (!body || !viewport.contains(body) || bodyOf(range.endContainer) !== body) return
  const id = body.closest<HTMLElement>('[data-message-id]')?.dataset.messageId
  if (!id) return
  const message = messages.get(relayIdOf(id))
  if (!message) return // Still streaming or awaiting optimistic confirmation.
  for (const control of body.querySelectorAll('button, .edited-mark')) {
    if (range.intersectsNode(control)) return
  }
  const text = selectionText(body, range, selection.toString()).trim()
  // excerptRange indexes DOM text, not layout whitespace added by Selection.
  const leading = range.toString().search(/\S/)
  if (!text || leading < 0) return
  const cite =
    message.kind === 'relay' ? externalCites(message)[Number(id.split(':')[1] ?? 0)] : undefined
  const prefix = document.createRange()
  prefix.selectNodeContents(body)
  prefix.setEnd(range.startContainer, range.startOffset)
  const excerpt: MessageExcerpt = {
    conversationId: message.conversationId,
    messageId: message.id,
    citeId: cite?.messageId ?? '',
    author: cite ? 'user' : message.author,
    text,
    note: '',
    offset: prefix.toString().length + leading,
    editedAt: message.editedAt ?? 0,
  }
  // Keep the entire label even when the selection starts or ends inside it.
  for (const link of body.querySelectorAll<HTMLElement>('[data-excerpt-url]')) {
    const url = link.dataset.excerptUrl
    if (url && link.textContent && range.intersectsNode(link)) {
      excerpt.linkLabels ??= {}
      excerpt.linkLabels[url] = link.textContent
    }
  }
  return { excerpt, range: range.cloneRange() }
}

/** Selection adds whitespace between blocks that textContent doesn't. Only fall back
 * to a unique match; an edit must never make us highlight an unrelated duplicate. */
export function excerptRange(row: HTMLElement, excerpt: MessageExcerpt, changed: boolean) {
  const body = row.querySelector(bodySelector)
  if (!body) return
  const raw = body.textContent ?? ''
  const positions: number[] = []
  for (let i = 0; i < raw.length; i++) if (/\S/.test(raw[i]!)) positions.push(i)
  const compact = raw.replace(/\s/g, '')
  const needle = excerpt.text.replace(/\s/g, '')
  if (!needle) return
  const hint = changed ? -1 : positions.indexOf(excerpt.offset)
  let index = hint
  if (hint < 0 || !compact.startsWith(needle, hint)) {
    index = compact.indexOf(needle)
    if (index < 0 || compact.lastIndexOf(needle) !== index) return
  }
  const start = positions[index]!
  const end = positions[index + needle.length - 1]! + 1
  const nodes = document.createTreeWalker(body, NodeFilter.SHOW_TEXT)
  const range = document.createRange()
  let pos = 0
  for (let node = nodes.nextNode(); node; node = nodes.nextNode()) {
    const next = pos + node.textContent!.length
    if (start >= pos && start < next) range.setStart(node, start - pos)
    if (end <= next) {
      range.setEnd(node, end - pos)
      return range
    }
    pos = next
  }
}

/** CSS highlights don't change the browser selection or mutate Vue's Markdown nodes. */
export function highlightExcerpt(range: Range, name: 'chat-selection' | 'chat-source') {
  if (typeof Highlight === 'undefined' || !globalThis.CSS?.highlights) return
  const marks = CSS.highlights.get(name) ?? new Highlight()
  marks.add(range)
  CSS.highlights.set(name, marks)
  return () => {
    marks.delete(range)
    if (!marks.size) CSS.highlights.delete(name)
  }
}

/** Wait for the virtual list to mount this row. If the words no longer match,
 * keep the whole-message highlight instead of guessing at a position. */
export function revealExcerpt(
  viewport: HTMLElement,
  target: string,
  excerpt: MessageExcerpt,
  changed: boolean,
  bottomInset: number,
  onMatch: () => void,
) {
  let release: (() => void) | undefined
  let observer: MutationObserver | undefined
  let frame: number
  let tries = 0
  const reveal = () => {
    // DouVirtualList re-centres the measured row for two frames after a jump
    // by key. Only then align the passage inside a multi-screen message.
    if (++tries <= 2) {
      frame = requestAnimationFrame(reveal)
      return
    }
    const row = excerptRow(viewport, target)
    if (!row) {
      if (tries < 12) frame = requestAnimationFrame(reveal)
      return
    }
    const range = excerptRange(row, excerpt, changed)
    if (!range) {
      // An asynchronously resolved link can replace the URL with the short
      // label in the excerpt. Watch only this message until the focus expires.
      observer ??= new MutationObserver(() => {
        observer?.disconnect()
        frame = requestAnimationFrame(reveal)
      })
      observer.observe(row.querySelector(bodySelector) ?? row, {
        subtree: true,
        childList: true,
        characterData: true,
      })
      return
    }
    release = highlightExcerpt(range, 'chat-source')
    if (release) onMatch()
    const bounds = viewport.getBoundingClientRect()
    const rect = range.getBoundingClientRect()
    // Manual scrolling must respect the same inset as native scrollIntoView.
    const top = bounds.top + (parseFloat(getComputedStyle(viewport).scrollPaddingBlockStart) || 0)
    const bottom = bounds.bottom - bottomInset
    if (rect.top < top || rect.bottom > bottom) {
      viewport.scrollTop += rect.top - top - Math.max(0, bottom - top) / 3
    }
  }
  frame = requestAnimationFrame(reveal)
  return () => {
    observer?.disconnect()
    cancelAnimationFrame(frame)
    release?.()
  }
}
