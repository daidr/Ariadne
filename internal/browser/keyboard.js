// oxlint-disable-next-line no-unused-vars -- embedded by live.go
function keyboardTargets() {
  const textTypes = ['text', 'search', 'url', 'tel', 'email', 'password', 'number']
  function editable(el) {
    const target = el?.closest('label')?.control ?? el
    if (
      !target ||
      target.closest('[inputmode="none" i],[inert]') ||
      target.matches(':disabled') ||
      target.readOnly
    )
      return false
    return (
      target.isContentEditable ||
      target.localName === 'textarea' ||
      (target.localName === 'input' && textTypes.includes(target.type))
    )
  }
  // Cache only geometry. Never transport field values, labels or selectors.
  function visible() {
    const v = visualViewport
    const boxes = []
    let budget = 512
    function visit(doc, x, y, sx, sy, clip, depth) {
      for (const el of doc.querySelectorAll('input, textarea, [contenteditable], label, iframe')) {
        if (--budget < 0 || boxes.length >= 128) return
        const frame = el.localName === 'iframe' && el.contentDocument
        if (!frame && !editable(el)) continue
        const b = el.getBoundingClientRect()
        const l = Math.max(clip[0], x + b.left * sx),
          t = Math.max(clip[1], y + b.top * sy)
        const r = Math.min(clip[2], x + b.right * sx),
          bottom = Math.min(clip[3], y + b.bottom * sy)
        if (r <= l || bottom <= t) continue
        const hit = doc.elementFromPoint(((l + r) / 2 - x) / sx, ((t + bottom) / 2 - y) / sy)
        if (!hit || !el.contains(hit)) continue
        if (frame) {
          if (depth >= 5 || !el.offsetWidth || !el.offsetHeight) continue
          const dx = (sx * b.width) / el.offsetWidth,
            dy = (sy * b.height) / el.offsetHeight
          visit(
            frame,
            x + b.left * sx + el.clientLeft * dx,
            y + b.top * sy + el.clientTop * dy,
            dx,
            dy,
            [l, t, r, bottom],
            depth + 1,
          )
        } else if (editable(hit)) boxes.push([l, t, r, bottom])
      }
    }
    visit(
      document,
      -v.offsetLeft * v.scale,
      -v.offsetTop * v.scale,
      v.scale,
      v.scale,
      [0, 0, v.width * v.scale, v.height * v.scale],
      0,
    )
    return boxes
  }
  return { editable, visible }
}
