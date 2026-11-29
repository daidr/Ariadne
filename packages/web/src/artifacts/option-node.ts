import { defineNodeType, type FlowDocument, type FlowNode } from '@dou-ui/flow'
import OptionNode from './OptionNode.vue'
import {
  OPTION_NOTE_LINE_HEIGHT,
  resolveOptionInlineText,
  resolveOptionNoteLayout,
} from './decision-groups'

/**
 * One option of several the agent lays out for the user to compare and pick, with what
 * shows it (screenshots, notes, inline text, or an embedded prototype) inside. `pick: 'many'`
 * lets more than one be picked; by default picking one unpicks the others.
 */
export interface OptionNodeData {
  [key: string]: unknown
  title: string
  note?: string
  text?: string
  chosen?: boolean
  pick?: 'one' | 'many'
  group?: string
  recommended?: boolean
}

const WIDE_CHAR = /[\u2E80-\u9FFF\uAC00-\uD7AF\uF900-\uFAFF\uFE30-\uFE4F\uFF00-\uFFEF]/
const TSPAN_Y_RE = /<tspan\b[^>]*\by="([0-9.+-]+)"/g

function estimateWrappedLines(text: string, fontSize: number, maxWidth: number): number {
  const limit = Math.max(fontSize, maxWidth)
  let total = 0
  for (const paragraph of text.split('\n')) {
    if (!paragraph) {
      total += 1
      continue
    }
    let width = 0
    for (const ch of paragraph) {
      width += WIDE_CHAR.test(ch) ? fontSize : fontSize * 0.56
    }
    total += Math.max(1, Math.ceil(width / limit))
  }
  return Math.max(1, total)
}

function measureRenderedLines(
  markup: string,
  lineHeight: number,
  fallbackText: string,
  fontSize: number,
  maxWidth: number,
  maxLines: number,
): number {
  let firstY: number | null = null
  let lastY: number | null = null
  TSPAN_Y_RE.lastIndex = 0
  for (let match = TSPAN_Y_RE.exec(markup); match; match = TSPAN_Y_RE.exec(markup)) {
    const y = Number.parseFloat(match[1]!)
    if (!Number.isFinite(y)) continue
    if (firstY === null) firstY = y
    lastY = y
  }
  if (firstY !== null && lastY !== null) {
    const measured = Math.round((lastY - firstY) / lineHeight) + 1
    return Math.min(maxLines, Math.max(1, measured))
  }
  return Math.min(maxLines, estimateWrappedLines(fallbackText, fontSize, maxWidth))
}

export function createOptionNode(getDoc: (node?: FlowNode) => FlowDocument | null = () => null) {
  return defineNodeType<OptionNodeData>({
    type: 'option',
    component: OptionNode,
    container: true,
    resizable: { minWidth: 200, minHeight: 120 },
    size: { width: 360, height: 280 },
    defaults: () => ({ title: '' }),
    label: (node) => node.data?.title ?? '',
    draw(node, draw) {
      const doc = getDoc(node)
      const title = draw.style('dou-flow-group-node__title')
      const chosen = node.data?.chosen === true
      const fill = draw.color('var(--dou-color-bg-surface)')
      const stroke = chosen
        ? draw.color('var(--dou-color-primary)')
        : draw.color('var(--dou-color-border)')
      const strokeWidth = chosen ? 2 : 1
      const inset = strokeWidth / 2
      const note = node.data?.note?.trim() ?? ''

      let minChildOffset: number | null = null
      if (doc) {
        for (const child of doc.nodes) {
          if (child.parent !== node.id) continue
          const offset = child.y - node.y
          if (minChildOffset === null || offset < minChildOffset) minChildOffset = offset
        }
      }

      const noteLayout = resolveOptionNoteLayout(note, draw.height, minChildOffset)
      const textWidth = Math.max(0, draw.width - 24)
      const titleSize = Number.parseFloat(title.fontSize) || 13
      const titleColor = draw.color(title.color)
      const titleText = `${chosen ? '✓ ' : ''}${node.data?.title ?? ''}`

      let titleMarkup = ''
      let noteMarkup = ''
      let bodyY = 40

      if (noteLayout.mode === 'compact') {
        titleMarkup = draw.text(
          titleText,
          { x: 12, y: 3, width: textWidth, height: 18 },
          {
            size: titleSize,
            weight: 600,
            color: titleColor,
            valign: 'middle',
            nowrap: true,
            lineHeight: 18,
          },
        )
        noteMarkup = draw.text(
          note,
          { x: 12, y: 21, width: textWidth, height: 15 },
          {
            size: 12,
            weight: 400,
            color: draw.color('var(--dou-color-text-tertiary)'),
            valign: 'middle',
            nowrap: true,
            lineHeight: 15,
          },
        )
        bodyY = 40
      } else if (noteLayout.mode === 'block') {
        const headHeight = 36
        const noteFontSize = 13
        const noteLineHeight = OPTION_NOTE_LINE_HEIGHT
        const maxNoteHeight = Math.max(noteLineHeight, noteLayout.maxLines * noteLineHeight)
        titleMarkup = draw.text(
          titleText,
          { x: 12, y: 0, width: textWidth, height: headHeight },
          {
            size: titleSize,
            weight: 600,
            color: titleColor,
            valign: 'middle',
            nowrap: true,
            lineHeight: headHeight,
          },
        )
        noteMarkup = draw.text(
          note,
          { x: 12, y: 38, width: textWidth, height: maxNoteHeight },
          {
            size: noteFontSize,
            weight: 400,
            color: draw.color('var(--dou-color-text-tertiary)'),
            valign: 'top',
            lineHeight: noteLineHeight,
          },
        )
        const actualLines = measureRenderedLines(
          noteMarkup,
          noteLineHeight,
          note,
          noteFontSize,
          textWidth,
          noteLayout.maxLines,
        )
        bodyY = 38 + actualLines * noteLineHeight + 8
      } else {
        titleMarkup = draw.text(
          titleText,
          { x: 12, y: 0, width: textWidth, height: 40 },
          {
            size: titleSize,
            weight: 600,
            color: titleColor,
            valign: 'middle',
            nowrap: true,
            lineHeight: 40,
          },
        )
        bodyY = 40
      }

      const bodyText = resolveOptionInlineText(node, doc).trim()
      let bodyMarkup = ''
      if (bodyText && draw.height > bodyY + 12) {
        const divider = `<line x1="${strokeWidth}" y1="${bodyY}" x2="${Math.max(strokeWidth, draw.width - strokeWidth)}" y2="${bodyY}" stroke="${draw.escape(draw.color('var(--dou-color-border-subtle)'))}" stroke-width="1"/>`
        bodyMarkup =
          divider +
          draw.text(
            bodyText,
            {
              x: 12,
              y: bodyY + 10,
              width: textWidth,
              height: Math.max(0, draw.height - bodyY - 24),
            },
            {
              size: 14,
              weight: 400,
              color: draw.color('var(--dou-color-text)'),
              valign: 'top',
              lineHeight: 22.4,
            },
          )
      }

      return (
        `<rect x="${inset}" y="${inset}" width="${Math.max(0, draw.width - strokeWidth)}" height="${Math.max(0, draw.height - strokeWidth)}" rx="${Math.max(0, 12 - inset)}" fill="${draw.escape(fill)}" stroke="${draw.escape(stroke)}" stroke-width="${strokeWidth}"/>` +
        titleMarkup +
        noteMarkup +
        bodyMarkup
      )
    },
  })
}

export const optionNode = createOptionNode()
