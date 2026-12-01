// @vitest-environment happy-dom
import type { FlowDocument, FlowNode } from '@dou-ui/flow'
import { mount } from '@vue/test-utils'
import { afterEach, describe, expect, test, vi } from 'vitest'
import { defineComponent, h, nextTick, ref, watch, type PropType } from 'vue'
import {
  PROTOTYPE_MAX_LIVE_IFRAMES,
  selectMountedPrototypeIds,
  type PrototypeMountCandidate,
} from './prototype-bridge'
import type { PrototypeNodeData } from './prototype-tweaks'

const mockDoc = ref<FlowDocument>({ version: 1, nodes: [], edges: [] })
const culledNodeIds = ref<Set<string>>(new Set())

vi.mock('@dou-ui/flow', async () => {
  const actual = await vi.importActual<Record<string, unknown>>('@dou-ui/flow')
  const MockDouFlowEditor = defineComponent({
    name: 'DouFlowEditor',
    props: {
      modelValue: {
        type: Object as PropType<FlowDocument>,
        required: true,
      },
      readonly: {
        type: Boolean,
        default: false,
      },
    },
    emits: [
      'update:modelValue',
      'update:viewport',
      'update:active-comment',
      'update:comments',
      'comment-action',
    ],
    setup(props, { emit, expose }) {
      watch(
        () => props.modelValue,
        (next) => {
          mockDoc.value = next
        },
        { immediate: true },
      )

      function updateNodeData(nodeId: string, patch: Record<string, unknown>) {
        const nextNodes = props.modelValue.nodes.map((node) =>
          node.id === nodeId ? { ...node, data: { ...node.data, ...patch } } : node,
        )
        const nextDoc: FlowDocument = { ...props.modelValue, nodes: nextNodes }
        mockDoc.value = nextDoc
        emit('update:modelValue', nextDoc)
      }

      expose({
        transact(
          fn: (tr: { updateData: (id: string, patch: Record<string, unknown>) => void }) => void,
        ) {
          fn({ updateData: updateNodeData })
        },
        fit: vi.fn(),
        getCommentAnchors: () => ({}),
      })

      return () =>
        h(
          'div',
          { class: 'mock-flow-editor' },
          props.modelValue.nodes
            .filter((node) => !culledNodeIds.value.has(node.id))
            .map((node) =>
              node.type === 'prototype'
                ? h(PrototypeNode, {
                    key: node.id,
                    node: node as FlowNode<PrototypeNodeData>,
                    data: (node.data ?? {}) as PrototypeNodeData,
                    ports: [],
                    selected: false,
                    readonly: props.readonly,
                    updateData: (patch: Partial<PrototypeNodeData>) =>
                      updateNodeData(node.id, patch),
                  })
                : null,
            ),
        )
    },
  })

  return {
    ...actual,
    DouFlowEditor: MockDouFlowEditor,
    DouFlowControls: defineComponent({
      name: 'DouFlowControls',
      render: () => null,
    }),
    renderFlowPNG: vi.fn(),
    useFlowEditor: () => ({
      doc: mockDoc,
      transact: vi.fn(),
    }),
  }
})

import PrototypeNode from './PrototypeNode.vue'
import WhiteboardBody from './WhiteboardBody.vue'

const SAMPLE_HTML = `<!doctype html><html><head>
  <script type="application/json" data-ariadne-tweaks>
    [{"key":"accent","label":"主色","kind":"color","default":"#2563eb"}]
  </script>
</head><body><main>Prototype</main></body></html>`

const mountedWrappers: Array<{ unmount: () => void }> = []

function makeProtoNode(
  index: number,
  overrides?: Partial<PrototypeNodeData>,
): FlowNode<PrototypeNodeData> {
  return {
    id: `proto-${index}`,
    type: 'prototype',
    x: (index - 1) * 520,
    y: 0,
    width: 480,
    height: 336,
    data: {
      title: `原型 ${index}`,
      html: SAMPLE_HTML,
      viewportWidth: 1280,
      viewportHeight: 800,
      ...overrides,
    },
  }
}

afterEach(() => {
  while (mountedWrappers.length) mountedWrappers.pop()?.unmount()
  document.body.innerHTML = ''
  mockDoc.value = { version: 1, nodes: [], edges: [] }
  culledNodeIds.value = new Set()
  vi.restoreAllMocks()
})

function makeCandidate(
  id: string,
  overrides: Partial<PrototypeMountCandidate> = {},
): PrototypeMountCandidate {
  return {
    id,
    pinned: false,
    inViewport: true,
    distanceSq: 0,
    activatedAt: 0,
    order: 0,
    ...overrides,
  }
}

describe('selectMountedPrototypeIds', () => {
  test('caps concurrent in-viewport iframes by proximity, excludes offscreen and fullscreen nodes', () => {
    const candidates: PrototypeMountCandidate[] = [
      makeCandidate('p1', { distanceSq: 500, order: 1 }),
      makeCandidate('p2', { distanceSq: 100, order: 2 }),
      makeCandidate('p3', { distanceSq: 50, order: 3 }),
      makeCandidate('p4', { distanceSq: 200, order: 4 }),
      makeCandidate('p5', { distanceSq: 300, order: 5 }),
      makeCandidate('p6', { inViewport: false, distanceSq: 10, order: 6 }),
      makeCandidate('p7', { distanceSq: 0, order: 7 }),
    ]
    const selected = selectMountedPrototypeIds(candidates, new Set(), {
      maxLive: 4,
      fullscreenNodeId: 'p7',
    })
    expect([...selected].toSorted()).toEqual(['p2', 'p3', 'p4', 'p5'])
  })

  test('preserves already-mounted in-viewport nodes (hysteresis) and promotes explicitly activated or pinned nodes', () => {
    const base: PrototypeMountCandidate[] = [
      makeCandidate('p1', { distanceSq: 400, order: 1 }),
      makeCandidate('p2', { distanceSq: 300, order: 2 }),
      makeCandidate('p3', { distanceSq: 200, order: 3 }),
      makeCandidate('p4', { distanceSq: 100, order: 4 }),
      makeCandidate('p5', { distanceSq: 10, order: 5 }),
    ]
    // p1..p4 were already mounted and stay visible: p5 does not thrash them out during pan.
    const kept = selectMountedPrototypeIds(base, new Set(['p1', 'p2', 'p3', 'p4']), { maxLive: 4 })
    expect([...kept].toSorted()).toEqual(['p1', 'p2', 'p3', 'p4'])

    // Explicitly activating p5 promotes it ahead of unactivated nodes and evicts the farthest (p1).
    const activated = selectMountedPrototypeIds(
      base.map((c) => (c.id === 'p5' ? { ...c, activatedAt: 10 } : c)),
      kept,
      { maxLive: 4 },
    )
    expect([...activated].toSorted()).toEqual(['p2', 'p3', 'p4', 'p5'])

    // Pinned nodes remain mounted even if offscreen or competing with activated nodes.
    const withPinned = selectMountedPrototypeIds(
      base.map((c) => {
        if (c.id === 'p1') return { ...c, pinned: true, inViewport: false }
        if (c.id === 'p5') return { ...c, activatedAt: 10 }
        return c
      }),
      kept,
      { maxLive: 4 },
    )
    expect(withPinned.has('p1')).toBe(true)
    expect(withPinned.has('p5')).toBe(true)
    expect(withPinned.size).toBe(4)
  })
})

describe('WhiteboardBody multi-prototype scalability', () => {
  test('consolidates global window listeners into one whiteboard-level set regardless of prototype count', async () => {
    const addedByType = new Map<string, number>()
    const removedByType = new Map<string, number>()
    const trackedTypes = new Set([
      'message',
      'keydown',
      'pointerdown',
      'pointerup',
      'pointercancel',
    ])
    const origAdd = window.addEventListener.bind(window)
    const origRemove = window.removeEventListener.bind(window)

    vi.spyOn(window, 'addEventListener').mockImplementation(((
      type: string,
      listener: EventListenerOrEventListenerObject,
      options?: boolean | AddEventListenerOptions,
    ) => {
      if (trackedTypes.has(type)) addedByType.set(type, (addedByType.get(type) ?? 0) + 1)
      return origAdd(type, listener, options)
    }) as typeof window.addEventListener)
    vi.spyOn(window, 'removeEventListener').mockImplementation(((
      type: string,
      listener: EventListenerOrEventListenerObject,
      options?: boolean | EventListenerOptions,
    ) => {
      if (trackedTypes.has(type)) removedByType.set(type, (removedByType.get(type) ?? 0) + 1)
      return origRemove(type, listener, options)
    }) as typeof window.removeEventListener)

    const nodes = Array.from({ length: 8 }, (_, idx) => makeProtoNode(idx + 1))
    const wrapper = mount(WhiteboardBody, {
      attachTo: document.body,
      props: {
        content: JSON.stringify({ version: 1, nodes, edges: [] }),
        projectId: 'prj_test',
        readonly: false,
      },
    })
    mountedWrappers.push(wrapper)
    await nextTick()

    // Despite 8 mounted PrototypeNodes, each global event type is attached at most once by the hub.
    for (const type of trackedTypes) {
      expect(addedByType.get(type)).toBe(1)
    }

    // Unmounting all prototype nodes detaches all 5 shared window listeners.
    culledNodeIds.value = new Set(nodes.map((n) => n.id))
    await nextTick()
    for (const type of trackedTypes) {
      expect(removedByType.get(type)).toBe(1)
    }
  })

  test('mounts iframes on demand under the live budget, activates standby cards on click, protects interacting cards, and unmounts inline iframe during fullscreen', async () => {
    const nodes = Array.from({ length: 7 }, (_, idx) =>
      makeProtoNode(idx + 1, idx === 4 ? { preview: '/api/files/fil_preview_5' } : undefined),
    )
    const wrapper = mount(WhiteboardBody, {
      attachTo: document.body,
      props: {
        content: JSON.stringify({ version: 1, nodes, edges: [] }),
        projectId: 'prj_test',
        readonly: false,
      },
    })
    mountedWrappers.push(wrapper)
    await nextTick()

    const protoById = (id: string) =>
      wrapper.findAllComponents(PrototypeNode).find((c) => c.props('node').id === id)!

    // Only PROTOTYPE_MAX_LIVE_IFRAMES (4) iframes mount initially; remaining 3 render standby shells.
    expect(wrapper.findAll('iframe.proto-iframe')).toHaveLength(PROTOTYPE_MAX_LIVE_IFRAMES)
    expect(wrapper.findAll('.proto-standby')).toHaveLength(7 - PROTOTYPE_MAX_LIVE_IFRAMES)
    expect(protoById('proto-5').find('img.proto-standby-img').attributes('src')).toBe(
      '/api/files/fil_preview_5',
    )

    // Pin proto-1 by entering interact mode.
    await protoById('proto-1').find('.proto-browse-shield').trigger('dblclick')
    await nextTick()
    expect(protoById('proto-1').classes()).toContain('is-interacting')

    // Clicking standby cards activates their previews under the live cap while pinned proto-1 stays alive;
    // clicking the explicit "Interact" button on a standby card mounts the iframe and enters interact mode directly.
    for (const id of ['proto-5', 'proto-6']) {
      await protoById(id).get('.proto-standby').trigger('click')
      await nextTick()
      expect(protoById(id).find('iframe.proto-iframe').exists()).toBe(true)
      expect(protoById(id).classes()).not.toContain('is-interacting')
      expect(protoById('proto-1').find('iframe.proto-iframe').exists()).toBe(true)
      expect(wrapper.findAll('iframe.proto-iframe')).toHaveLength(PROTOTYPE_MAX_LIVE_IFRAMES)
    }
    await protoById('proto-7').get('.proto-standby-btn').trigger('click')
    await nextTick()
    expect(protoById('proto-7').find('iframe.proto-iframe').exists()).toBe(true)
    expect(protoById('proto-7').classes()).toContain('is-interacting')
    expect(protoById('proto-1').find('iframe.proto-iframe').exists()).toBe(true)
    expect(wrapper.findAll('iframe.proto-iframe')).toHaveLength(PROTOTYPE_MAX_LIVE_IFRAMES)

    // Opening fullscreen on proto-5 unmounts its inline iframe (no duplicate iframe underneath).
    await protoById('proto-5').get('.proto-fullscreen-btn').trigger('click')
    await nextTick()
    expect(protoById('proto-5').find('iframe.proto-iframe').exists()).toBe(false)
    expect(document.body.querySelector('iframe.proto-fs-iframe')).not.toBeNull()

    // Closing fullscreen restores proto-5's inline iframe immediately.
    document.body.querySelector<HTMLButtonElement>('.proto-fs-exit-btn')!.click()
    await nextTick()
    expect(protoById('proto-5').find('iframe.proto-iframe').exists()).toBe(true)
  })
})
