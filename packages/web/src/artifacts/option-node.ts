import { defineNodeType } from '@dou-ui/flow'
import OptionNode from './OptionNode.vue'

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

export const optionNode = defineNodeType<OptionNodeData>({
  type: 'option',
  component: OptionNode,
  container: true,
  resizable: { minWidth: 200, minHeight: 120 },
  size: { width: 360, height: 280 },
  defaults: () => ({ title: '' }),
  label: (node) => node.data?.title ?? '',
  draw(node, draw) {
    const title = draw.style('dou-flow-group-node__title')
    const chosen = node.data?.chosen === true
    const fill = draw.color('var(--dou-color-bg-surface)')
    const stroke = chosen
      ? draw.color('var(--dou-color-primary)')
      : draw.color('var(--dou-color-border)')
    const strokeWidth = chosen ? 2 : 1
    const inset = strokeWidth / 2
    const note = node.data?.note?.trim() ?? ''
    const bodyText = node.data?.text?.trim() ?? ''
    const headHeight = note ? 36 : 40
    let bodyY = headHeight
    let noteMarkup = ''
    if (note) {
      const noteHeight = Math.min(44, Math.max(20, draw.height - headHeight - 16))
      noteMarkup = draw.text(
        note,
        { x: 12, y: 36, width: Math.max(0, draw.width - 24), height: noteHeight },
        {
          size: 12,
          weight: 400,
          color: draw.color('var(--dou-color-text-tertiary)'),
          valign: 'top',
          lineHeight: 17,
        },
      )
      bodyY = 36 + noteHeight + 6
    }
    let bodyMarkup = ''
    if (bodyText && draw.height > bodyY + 12) {
      const divider = `<line x1="1" y1="${bodyY}" x2="${Math.max(1, draw.width - 1)}" y2="${bodyY}" stroke="${draw.escape(draw.color('var(--dou-color-border-subtle)'))}" stroke-width="1"/>`
      bodyMarkup =
        divider +
        draw.text(
          bodyText,
          {
            x: 12,
            y: bodyY + 10,
            width: Math.max(0, draw.width - 24),
            height: Math.max(0, draw.height - bodyY - 20),
          },
          {
            size: 14,
            weight: 400,
            color: draw.color('var(--dou-color-text)'),
            valign: 'top',
            lineHeight: 22,
          },
        )
    }
    return (
      `<rect x="${inset}" y="${inset}" width="${Math.max(0, draw.width - strokeWidth)}" height="${Math.max(0, draw.height - strokeWidth)}" rx="${Math.max(0, 12 - inset)}" fill="${draw.escape(fill)}" stroke="${draw.escape(stroke)}" stroke-width="${strokeWidth}"/>` +
      draw.text(
        `${chosen ? '✓ ' : ''}${node.data?.title ?? ''}`,
        { x: 12, y: 0, width: Math.max(0, draw.width - 24), height: headHeight },
        {
          size: Number.parseFloat(title.fontSize) || 13,
          weight: 600,
          color: draw.color(title.color),
          valign: 'middle',
          nowrap: true,
          lineHeight: headHeight,
        },
      ) +
      noteMarkup +
      bodyMarkup
    )
  },
})
