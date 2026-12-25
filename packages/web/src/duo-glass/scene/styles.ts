import { TONE_FADE_S } from '../core/tone'

// The Vue components own control styles. Keep canvas, pacing and adaptive labels.
export const boostClass = 'lg-boost'
export const boostPacerClass = 'lg-boost-pacer'
export const boostMarkClass = 'lg-boost-mark'
export const padClass = 'lg-pad'
export const padScrollerClass = 'lg-pad-scroller'

/** These scrollers supply input and display pacing. They never move a page anchor. */
export function internalScroll(event: Event): boolean {
  const target = event.target
  return (
    target instanceof Element &&
    (target.classList.contains(boostPacerClass) || target.classList.contains(padScrollerClass))
  )
}
export const tripwireClass = 'lg-tripwire'
export const freshClass = 'lg-fresh'

const css = `
[data-lg-canvas]{position:absolute;display:block;z-index:-1;pointer-events:none;margin:0;padding:0;border:0;max-width:none;max-height:none;background:none}
[data-lg-surface]{isolation:isolate}
.${boostClass}{position:fixed;top:0;left:0;width:1px;height:1px;pointer-events:none}
.${boostPacerClass}{position:absolute;top:0;left:0;width:8px;height:8px;overflow:scroll;scrollbar-width:none;pointer-events:none}
.${boostPacerClass}::-webkit-scrollbar{display:none}
.${boostPacerClass}>*{visibility:hidden}
.${boostMarkClass}{position:absolute;top:0;left:0;width:1px;height:1px;pointer-events:none;background:color-mix(in srgb,currentColor 1%,transparent);animation:lg-rate 1s linear infinite}
@keyframes lg-rate{to{transform:translateX(1px)}}
.${freshClass}{position:fixed;top:0;left:0;width:1px;height:1px;pointer-events:none;animation:lg-scroll-fresh linear both;animation-timeline:scroll(root)}
@keyframes lg-scroll-fresh{from,to{outline-color:transparent}}
.${tripwireClass}{position:absolute;left:0;width:1px;pointer-events:none;opacity:0;contain:strict}
.${padClass}{position:absolute;inset:0;z-index:1;overflow:hidden;-webkit-tap-highlight-color:transparent;-webkit-user-select:none;user-select:none;-webkit-touch-callout:none}
.${padScrollerClass}{position:absolute;top:0;left:0;transform-origin:0 0;overflow:scroll;overscroll-behavior:contain;touch-action:pan-x pan-y;-webkit-overflow-scrolling:touch;scrollbar-width:none}
.${padScrollerClass}::-webkit-scrollbar{display:none}
.${padScrollerClass}>*{visibility:hidden}
@layer liquid-glass{
[data-lg-labels],[data-lg-labels] *{color:transparent!important;-webkit-text-fill-color:transparent!important;text-shadow:none!important;text-decoration-color:transparent!important}
[data-lg-labels] svg,[data-lg-labels] svg *{fill:transparent!important;stroke:transparent!important}
[data-lg-labels] :is(img,picture,video){opacity:0!important}
[data-lg-surface][data-lg-appearance=dark][data-lg-tone=light]:not([data-lg-labels]){color:var(--lg-label-light,#000)!important}
[data-lg-surface][data-lg-appearance=light][data-lg-tone=dark]:not([data-lg-labels]){color:var(--lg-label-dark,#fff)!important}
[data-lg-surface][data-lg-fading]:not([data-lg-labels],[data-lg-lifted]){transition:color ${TONE_FADE_S}s cubic-bezier(.45,0,.55,1)!important}
}
`

const injected = new WeakSet<Document>()

export function injectStyles(
  doc: Document | undefined = typeof document === 'undefined' ? undefined : document,
): void {
  if (!doc || injected.has(doc)) return
  const host = doc.head ?? doc.documentElement
  if (!host) return
  injected.add(doc)
  const style = doc.createElement('style')
  style.setAttribute('data-lg-styles', '')
  style.textContent = css
  // A layer's priority is fixed where it is first declared. If the page already placed
  // `liquid-glass`, appending keeps that place; otherwise going first makes it the lowest layer.
  if (declaresLayer(doc, 'liquid-glass')) host.append(style)
  else host.prepend(style)
}

/** Whether any stylesheet the page can read already declares the named cascade layer. */
function declaresLayer(doc: Document, name: string): boolean {
  const hasStatement = typeof CSSLayerStatementRule !== 'undefined'
  const hasBlock = typeof CSSLayerBlockRule !== 'undefined'
  if (!hasStatement && !hasBlock) return false
  const visit = (rules: CSSRuleList): boolean => {
    for (const rule of rules) {
      if (hasStatement && rule instanceof CSSLayerStatementRule && rule.nameList.includes(name))
        return true
      if (hasBlock && rule instanceof CSSLayerBlockRule && rule.name === name) return true
    }
    return false
  }
  for (const sheet of doc.styleSheets) {
    try {
      if (visit(sheet.cssRules)) return true
    } catch {
      // A cross-origin sheet's rules can't be read; it can't be the page's declaration we need.
    }
  }
  return false
}
