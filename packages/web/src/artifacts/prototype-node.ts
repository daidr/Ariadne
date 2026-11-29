import { defineNodeType, drawCard, type FlowDocument, type FlowNode } from '@dou-ui/flow'
import PrototypeNode from './PrototypeNode.vue'
import { resolveEmbeddedPrototypeLayout } from './prototype-bridge'
import {
  PROTOTYPE_DEFAULT_VIEWPORT_HEIGHT,
  PROTOTYPE_DEFAULT_VIEWPORT_WIDTH,
  PROTOTYPE_HEADER_HEIGHT,
  type PrototypeNodeData,
} from './prototype-tweaks'

const roundSvg = (value: number) => Math.round(value * 100) / 100

export function createPrototypeNode(getDoc: (node?: FlowNode) => FlowDocument | null = () => null) {
  return defineNodeType<PrototypeNodeData>({
    type: 'prototype',
    component: PrototypeNode,
    resizable: { minWidth: 240, minHeight: 180 },
    size: { width: 480, height: 336 },
    defaults: () => ({
      title: '',
      viewportWidth: PROTOTYPE_DEFAULT_VIEWPORT_WIDTH,
      viewportHeight: PROTOTYPE_DEFAULT_VIEWPORT_HEIGHT,
    }),
    label: (node) => node.data?.title || 'Prototype',
    draw(node, draw) {
      const titleStyle = draw.style('dou-flow-group-node__title')
      const title = node.data?.title || 'Prototype'
      const vw = node.data?.viewportWidth ?? PROTOTYPE_DEFAULT_VIEWPORT_WIDTH
      const vh = node.data?.viewportHeight ?? PROTOTYPE_DEFAULT_VIEWPORT_HEIGHT
      const layout = resolveEmbeddedPrototypeLayout(node, getDoc(node))
      const borderColor = draw.color('var(--dou-color-border)')
      const subtleBorder = draw.color('var(--dou-color-border-subtle)')
      const mutedColor = draw.color('var(--dou-color-text-tertiary)')
      const bgSubtle = draw.color('var(--dou-color-bg-muted)')

      if (layout.embedded && layout.parent) {
        if (layout.flush) {
          const parentChosen =
            (layout.parent.data as { chosen?: boolean } | undefined)?.chosen === true
          const parentStroke = parentChosen ? 2 : 1
          const parentW = layout.parent.width ?? 0
          const parentH = layout.parent.height ?? 0
          const leftPad = Math.max(0, layout.parent.x + parentStroke - node.x)
          const rightPad = Math.max(
            0,
            node.x + draw.width - (layout.parent.x + parentW - parentStroke),
          )
          const bottomPad = layout.flushBottom
            ? Math.max(0, node.y + draw.height - (layout.parent.y + parentH - parentStroke))
            : 0
          const x0 = roundSvg(leftPad)
          const x1 = roundSvg(Math.max(leftPad, draw.width - rightPad))
          const y1 = roundSvg(Math.max(0, draw.height - bottomPad))
          const innerW = Math.max(0, x1 - x0)
          const r = layout.flushBottom
            ? roundSvg(Math.min(Math.max(0, 12 - parentStroke), innerW / 2, y1 / 2))
            : 0
          const bgShape =
            r > 0
              ? `<path d="M${x0} 0 H${x1} V${roundSvg(y1 - r)} A${r} ${r} 0 0 1 ${roundSvg(x1 - r)} ${y1} H${roundSvg(x0 + r)} A${r} ${r} 0 0 1 ${x0} ${roundSvg(y1 - r)} Z" fill="${draw.escape(bgSubtle)}"/>`
              : `<rect x="${x0}" y="0" width="${roundSvg(innerW)}" height="${y1}" fill="${draw.escape(bgSubtle)}"/>`
          const topDivider = `<line x1="${x0}" y1="0.5" x2="${x1}" y2="0.5" stroke="${draw.escape(subtleBorder)}" stroke-width="1"/>`
          const bottomDivider = layout.flushBottom
            ? ''
            : `<line x1="${x0}" y1="${roundSvg(Math.max(0.5, y1 - 0.5))}" x2="${x1}" y2="${roundSvg(Math.max(0.5, y1 - 0.5))}" stroke="${draw.escape(subtleBorder)}" stroke-width="1"/>`
          return (
            bgShape +
            topDivider +
            bottomDivider +
            draw.text(
              `HTML Prototype · ${vw}×${vh}`,
              { x: x0 + 12, y: 0, width: Math.max(0, innerW - 24), height: y1 },
              {
                size: 12,
                weight: 500,
                color: mutedColor,
                align: 'center',
                valign: 'middle',
                nowrap: true,
              },
            )
          )
        }

        // Legacy padded embedded prototype inside an option card keeps a subtle rounded inner frame.
        return (
          `<rect x="0.5" y="0.5" width="${roundSvg(Math.max(0, draw.width - 1))}" height="${roundSvg(Math.max(0, draw.height - 1))}" rx="10" fill="${draw.escape(bgSubtle)}" stroke="${draw.escape(subtleBorder)}" stroke-width="1"/>` +
          draw.text(
            `HTML Prototype · ${vw}×${vh}`,
            { x: 12, y: 0, width: Math.max(0, draw.width - 24), height: draw.height },
            {
              size: 12,
              weight: 500,
              color: mutedColor,
              align: 'center',
              valign: 'middle',
              nowrap: true,
            },
          )
        )
      }

      const headH = Math.min(PROTOTYPE_HEADER_HEIGHT, draw.height)
      const bodyY = headH
      const bodyH = Math.max(0, draw.height - headH)
      const showSize = draw.width >= 300
      const titleWidth = showSize ? Math.max(0, draw.width - 96) : Math.max(0, draw.width - 20)

      return (
        drawCard(draw, []) +
        `<line x1="0" y1="${headH}" x2="${draw.width}" y2="${headH}" stroke="${draw.escape(borderColor)}" stroke-width="1"/>` +
        draw.text(
          title,
          { x: 10, y: 0, width: titleWidth, height: headH },
          {
            size: Number.parseFloat(titleStyle.fontSize) || 12,
            weight: 600,
            color: draw.color(titleStyle.color),
            valign: 'middle',
            nowrap: true,
            lineHeight: headH,
          },
        ) +
        (showSize
          ? draw.text(
              `${vw}×${vh}`,
              { x: Math.max(10, draw.width - 80), y: 0, width: 70, height: headH },
              {
                size: 11,
                weight: 400,
                color: mutedColor,
                align: 'end',
                valign: 'middle',
                nowrap: true,
                lineHeight: headH,
              },
            )
          : '') +
        `<rect x="1" y="${bodyY + 1}" width="${Math.max(0, draw.width - 2)}" height="${Math.max(0, bodyH - 2)}" fill="${draw.escape(bgSubtle)}"/>` +
        draw.text(
          'HTML Prototype',
          { x: 12, y: bodyY, width: Math.max(0, draw.width - 24), height: bodyH },
          {
            size: 12,
            weight: 500,
            color: mutedColor,
            align: 'center',
            valign: 'middle',
            nowrap: true,
          },
        )
      )
    },
  })
}

export const prototypeNode = createPrototypeNode()
