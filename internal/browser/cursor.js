// oxlint-disable-next-line no-unused-vars -- evaluated in the viewed page by live.go
function cursorAt(px, py) {
  const v = visualViewport
  let x = v.offsetLeft + px / v.scale
  let y = v.offsetTop + py / v.scale
  let root = document
  for (let depth = 0; depth < 16; depth++) {
    const el = root.elementFromPoint(x, y)
    if (!el) break
    if (el.shadowRoot?.elementFromPoint) {
      const child = el.shadowRoot.elementFromPoint(x, y)
      if (child && child !== el) {
        root = el.shadowRoot
        continue
      }
    }
    if (el.localName === 'iframe' && el.contentDocument) {
      const rect = el.getBoundingClientRect()
      x = ((x - rect.left) * el.offsetWidth) / rect.width - el.clientLeft
      y = ((y - rect.top) * el.offsetHeight) / rect.height - el.clientTop
      root = el.contentDocument
      continue
    }
    const style = el.ownerDocument.defaultView.getComputedStyle(el)
    // Forward only a keyword, never a page-supplied cursor image.
    const keyword = style.cursor.split(',').pop().trim()
    if (keyword !== 'auto') return keyword
    if (el.closest('a[href],area[href]')) return 'pointer'
    if (el.isContentEditable) return 'text'
    if (style.userSelect !== 'none') {
      const caret = el.ownerDocument.caretRangeFromPoint?.(x, y)
      const node = caret?.startContainer
      if (node?.nodeType === 3 && el.contains(node)) {
        caret.selectNodeContents(node)
        for (const r of caret.getClientRects()) {
          if (x >= r.left && x <= r.right && y >= r.top && y <= r.bottom) return 'text'
        }
      }
    }
    break
  }
  return 'default'
}
