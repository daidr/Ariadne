// Chromium's default menu lives outside the captured tab. Use its in-page
// picker just for the interaction, leaving page styles and form events intact.
;(() => {
  if (!CSS.supports('appearance', 'base-select') || !/^https?:$/.test(location.protocol)) return
  let clear
  function prepare(event) {
    if (!event.isTrusted || event.defaultPrevented) return
    if (event.type === 'pointerdown' && event.button !== 0) return
    if (
      event.type === 'keydown' &&
      ![' ', 'Enter', 'F4'].includes(event.key) &&
      !(event.altKey && ['ArrowUp', 'ArrowDown'].includes(event.key))
    )
      return
    const field = event.composedPath().find((node) => node instanceof HTMLSelectElement)
    if (!field || field.multiple || field.size > 1 || field.matches(':disabled, :open')) return
    clear?.()
    const style = getComputedStyle(field)
    if (style.appearance === 'base-select') return
    const width = style.width
    const height = style.height
    const root = field.getRootNode()
    const sheet = new CSSStyleSheet()
    const target = 'select:is(:active, :focus, :open):not([multiple])'
    sheet.replaceSync(`
      ${target}, ${target}::picker(select) { appearance: base-select !important; }
      ${target} {
        display: ${style.display.startsWith('inline') ? 'inline-flex' : 'flex'} !important;
        align-items: center;
        justify-content: space-between;
        box-sizing: ${style.boxSizing};
        width: ${width} !important;
        height: ${height} !important;
      }
      ${target}::picker-icon { font-size: 0.75em; }
      ${target}::picker(select) {
        max-height: min(50vh, 24rem);
        overflow: auto;
        border: 1px solid color-mix(in srgb, CanvasText 20%, transparent);
        background: Canvas;
        color: CanvasText;
        border-radius: 8px;
        box-shadow: 0 5px 20px #0002;
        padding: 4px;
      }
      ${target} option { padding: 6px 10px; border-radius: 4px; }
    `)
    root.adoptedStyleSheets.push(sheet)
    const start = performance.now()
    let opened = false
    let timer
    clear = () => {
      clearTimeout(timer)
      const index = root.adoptedStyleSheets.indexOf(sheet)
      if (index >= 0) root.adoptedStyleSheets.splice(index, 1)
      clear = undefined
    }
    function check() {
      if (field.matches(':open')) opened = true
      else if (opened || performance.now() - start > 650 || !field.isConnected) {
        clear()
        return
      }
      timer = setTimeout(check, opened ? 80 : 32)
    }
    timer = setTimeout(check, 32)
  }
  window.addEventListener('pointerdown', prepare, true)
  window.addEventListener('keydown', prepare, true)
})()
