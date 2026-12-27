import {
  defineFlowExtension,
  flowKit,
  type FlowDocument,
  type FlowExtensionContext,
  type FlowNode,
} from '@dou-ui/flow'
import { whiteboardKit, type WhiteboardTool, type WhiteboardUpload } from '@dou-ui/flow/whiteboard'
import { ref } from 'vue'
import { createDecisionGroupNode } from './decision-group-node'
import { createOptionNode } from './option-node'
import { pendingNode } from './pending-node'
import { createPrototypeNode } from './prototype-node'
import './whiteboard-nodes.css'

/**
 * The editor parts a whiteboard is drawn with. Every node type registered here must pass
 * core's content check (see the test next to this). `upload` turns an image people add
 * into the address the board keeps.
 */
export function whiteboardExtensions(upload?: WhiteboardUpload) {
  const activeContexts: FlowExtensionContext[] = []
  const getDoc = (node?: FlowNode): FlowDocument | null => {
    if (node) {
      for (let i = activeContexts.length - 1; i >= 0; i--) {
        const current = activeContexts[i]!.doc.value
        if (current.nodes.some((candidate) => candidate.id === node.id)) return current
      }
    }
    return activeContexts.at(-1)?.doc.value ?? null
  }

  const options = defineFlowExtension({
    name: 'ariadne-options',
    nodeTypes: [createOptionNode(getDoc), pendingNode, createPrototypeNode(getDoc)],
    setup(context) {
      activeContexts.push(context)
      return () => {
        const index = activeContexts.lastIndexOf(context)
        if (index !== -1) activeContexts.splice(index, 1)
      }
    },
  })

  const kit = flowKit().map((extension) =>
    extension.name === 'groups'
      ? { ...extension, nodeTypes: [createDecisionGroupNode(getDoc)] }
      : extension,
  )
  return [kit, whiteboardKit({ upload, tool: ref<WhiteboardTool>('hand') }), options]
}
