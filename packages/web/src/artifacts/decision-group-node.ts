import { defineNodeType, drawCard, type FlowDocument, type FlowNode } from '@dou-ui/flow'
import DecisionGroupNode from './DecisionGroupNode.vue'
import { groupOptionsMap, isDecisionGroupNode, type DecisionGroupData } from './decision-groups'

/**
 * Whiteboard group frame. Keeps standard container & collapse behavior for user groups
 * while rendering decision-group metadata (round, multi-select, note, selection status).
 */
export function createDecisionGroupNode(
  getDoc: (node?: FlowNode) => FlowDocument | null = () => null,
) {
  return defineNodeType<DecisionGroupData>({
    type: 'group',
    component: DecisionGroupNode,
    container: true,
    resizable: { minWidth: 160, minHeight: 96 },
    size: { width: 320, height: 200 },
    defaults: () => ({ label: '' }),
    draw(node, draw) {
      const doc = getDoc(node)
      const title = draw.style('dou-flow-group-node__title')
      const data = node.data
      const label = data?.label || draw.messages.group
      const prefix = data?.round ? `[R${data.round}] ` : ''
      const isDecision = isDecisionGroupNode(
        node,
        doc ? groupOptionsMap(doc).optionsByGroup : undefined,
      )
      const frame = isDecision
        ? `<rect x="0.5" y="0.5" width="${Math.max(0, draw.width - 1)}" height="${Math.max(0, draw.height - 1)}" rx="15.5" fill="${draw.escape(draw.color('color-mix(in oklab, var(--dou-color-text) 2.2%, transparent)'))}" stroke="${draw.escape(draw.color('color-mix(in oklab, var(--dou-color-border) 58%, transparent)'))}" stroke-width="1"/>`
        : drawCard(draw, ['is-container'].concat(data?.collapsed ? ['is-collapsed'] : []))
      const noteMarkup =
        data?.note && !data?.collapsed
          ? draw.text(
              data.note,
              { x: 14, y: 38, width: Math.max(0, draw.width - 28), height: 22 },
              {
                size: 12,
                weight: 400,
                color: draw.color('var(--dou-color-text-tertiary)'),
                valign: 'middle',
                nowrap: true,
                lineHeight: 20,
              },
            )
          : ''
      return (
        frame +
        draw.text(
          `${prefix}${label}`,
          { x: 14, y: 0, width: Math.max(0, draw.width - 28), height: 40 },
          {
            size: Number.parseFloat(title.fontSize) || 13,
            weight: title.fontWeight,
            color: draw.color(title.color),
            valign: 'middle',
            nowrap: true,
            lineHeight: 40,
          },
        ) +
        noteMarkup
      )
    },
  })
}

export const decisionGroupNode = createDecisionGroupNode()
