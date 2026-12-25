// Runs in a CDP isolated world in each frame, not in the site's JS context.
;(() => {
  if (!['http:', 'https:', 'about:'].includes(location.protocol)) return
  const notify = globalThis.ariadneControl
  const emit = (data) => notify(JSON.stringify(data))
  const types = new Set(['date', 'time', 'datetime-local', 'month', 'week', 'color'])
  let seq = 0
  let pending
  function available(field) {
    return field.isConnected && !field.matches(':disabled, [readonly]') && !field.closest('[inert]')
  }
  function open(event) {
    if (!event.isTrusted || event.defaultPrevented) return
    if (
      event.type === 'keydown' &&
      !(event.altKey && event.key === 'ArrowDown') &&
      !['F4', ' ', 'Enter'].includes(event.key)
    )
      return
    const field = event.composedPath()[0]
    if (!(field instanceof HTMLInputElement) || !types.has(field.type) || !available(field)) return
    event.preventDefault()
    const kind = field.type
    const value = field.value
    pending = { field, kind, value }
    emit({
      seq: ++seq,
      origin: location.origin,
      picker: {
        kind,
        value,
        min: field.min.slice(0, 64),
        max: field.max.slice(0, 64),
        step: field.step.slice(0, 64),
        base: field.defaultValue.slice(0, 64),
        required: field.required,
      },
    })
  }
  globalThis.ariadneFinishPicker = (id, next) => {
    if (!pending || id !== seq) return
    const { field, kind, value } = pending
    pending = undefined
    if (
      next === null ||
      !available(field) ||
      field.type !== kind ||
      field.value !== value ||
      next === value
    )
      return
    const check = field.cloneNode(false)
    check.value = next
    if ((next && !check.value) || !check.validity.valid || check.value === value) return
    field.value = check.value
    field.dispatchEvent(new Event('input', { bubbles: true, composed: true }))
    field.dispatchEvent(new Event('change', { bubbles: true }))
  }
  window.addEventListener('click', open)
  window.addEventListener('keydown', open)

  // Send viewport geometry only, never input text or the composition string.
  function caretRect(field) {
    if (field?.localName === 'input' || field?.localName === 'textarea') {
      if (field.selectionStart == null || field.readOnly) return
      const at = field.selectionDirection === 'backward' ? field.selectionStart : field.selectionEnd
      if (field.createValueRange) {
        const range = field.createValueRange(at, at)
        const rect = range.getBoundingClientRect()
        range.disconnect?.()
        if (rect.height) return rect
      }
      // Older Chromium: retain the last click for wrapped or masked text.
      if (at && (field.type === 'password' || field.localName === 'textarea')) return
      const style = getComputedStyle(field)
      const bounds = field.getBoundingClientRect()
      const height = parseFloat(style.lineHeight) || parseFloat(style.fontSize) * 1.2
      const canvas = document.createElement('canvas').getContext('2d')
      canvas.font = style.font
      const width = canvas.measureText(field.value.slice(0, at)).width
      return {
        left:
          bounds.left + field.clientLeft + parseFloat(style.paddingLeft) + width - field.scrollLeft,
        top:
          bounds.top +
          (field.localName === 'textarea'
            ? field.clientTop + parseFloat(style.paddingTop)
            : (bounds.height - height) / 2),
        height,
      }
    }
    if (!field?.isContentEditable) return
    const doc = field.ownerDocument
    const selection = field.getRootNode().getSelection?.() ?? doc.getSelection()
    if (!selection?.focusNode) return
    const range = doc.createRange()
    range.setStart(selection.focusNode, selection.focusOffset)
    range.collapse(true)
    const r = range.getBoundingClientRect()
    if (r.height) return r
    const bounds = field.getBoundingClientRect()
    const style = getComputedStyle(field)
    return {
      left: bounds.left + field.clientLeft + parseFloat(style.paddingLeft),
      top: bounds.top + field.clientTop + parseFloat(style.paddingTop),
      height: parseFloat(style.lineHeight) || parseFloat(style.fontSize) * 1.2,
    }
  }
  function report() {
    scheduled = false
    let field = document.activeElement
    for (let i = 0; i < 12; i++) {
      const inner = field?.shadowRoot?.activeElement ?? field?.contentDocument?.activeElement
      if (!inner) break
      field = inner
    }
    const rect = caretRect(field)
    if (!rect) return
    let { left: x, top: y, height } = rect
    let win = field.ownerDocument.defaultView
    while (win !== win.parent) {
      const frame = win.frameElement
      if (!frame || !frame.offsetWidth || !frame.offsetHeight) return
      const b = frame.getBoundingClientRect()
      const sx = b.width / frame.offsetWidth,
        sy = b.height / frame.offsetHeight
      x = b.left + (frame.clientLeft + x) * sx
      y = b.top + (frame.clientTop + y) * sy
      height *= sy
      win = win.parent
    }
    const v = win.visualViewport
    emit({
      caret: {
        x: (x - v.offsetLeft) * v.scale,
        y: (y - v.offsetTop) * v.scale,
        height: height * v.scale,
      },
    })
  }
  let scheduled = false
  function schedule() {
    if (scheduled || !document.hasFocus()) return
    scheduled = true
    requestAnimationFrame(report)
  }
  for (const name of [
    'selectionchange',
    'focusin',
    'input',
    'keyup',
    'pointerup',
    'scroll',
    'resize',
  ]) {
    window.addEventListener(name, schedule, { capture: true, passive: true })
  }
  visualViewport?.addEventListener('resize', schedule)
  visualViewport?.addEventListener('scroll', schedule)
})()
