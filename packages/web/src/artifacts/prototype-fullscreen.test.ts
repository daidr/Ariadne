// @vitest-environment happy-dom
import type { FlowDocument, FlowNode } from '@dou-ui/flow'
import { mount } from '@vue/test-utils'
import { afterEach, describe, expect, test, vi } from 'vitest'
import { defineComponent, h, nextTick, ref, watch, type PropType } from 'vue'
import type { OptionNodeData } from './option-node'
import {
  PROTOTYPE_TWEAKS_BRIDGE_KEY,
  type PrototypeTweaksFeedbackBridge,
  type PrototypeTweaksPreviewEntry,
  type PrototypeTweaksSubmitOptions,
} from './prototype-bridge'
import type { PrototypeNodeData } from './prototype-tweaks'

const mockDoc = ref<FlowDocument>({ version: 1, nodes: [], edges: [] })
const mockTransact = vi.fn()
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
            .map((node) => {
              if (node.type === 'prototype') {
                return h(PrototypeNode, {
                  key: node.id,
                  node: node as FlowNode<PrototypeNodeData>,
                  data: (node.data ?? {}) as PrototypeNodeData,
                  ports: [],
                  selected: false,
                  readonly: props.readonly,
                  updateData: (patch: Partial<PrototypeNodeData>) => updateNodeData(node.id, patch),
                })
              }
              if (node.type === 'option') {
                return h(OptionNode, {
                  key: node.id,
                  node: node as FlowNode<OptionNodeData>,
                  data: (node.data ?? {}) as OptionNodeData,
                  ports: [],
                  selected: false,
                  readonly: props.readonly,
                  updateData: (patch: Partial<OptionNodeData>) => updateNodeData(node.id, patch),
                })
              }
              return null
            }),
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
      transact: mockTransact,
    }),
  }
})

import OptionNode from './OptionNode.vue'
import PrototypeNode from './PrototypeNode.vue'
import PrototypeTweaksPanel from './PrototypeTweaksPanel.vue'
import WhiteboardBody from './WhiteboardBody.vue'

const SAMPLE_HTML = `<!doctype html><html><head>
  <script type="application/json" data-ariadne-tweaks>
    [
      {"key":"accent","label":"主色","kind":"color","default":"#2563eb","swatches":["#2563eb","#10b981"]},
      {"key":"radius","label":"圆角","kind":"range","default":12,"min":4,"max":24,"step":2,"unit":"px"},
      {"key":"compact","label":"紧凑模式","kind":"boolean","default":false}
    ]
  </script>
</head><body><button id="cta">Demo</button></body></html>`

const PLAIN_HTML = '<!doctype html><html><body><main>Plain prototype</main></body></html>'

const originalMatchMedia = window.matchMedia
const mountedWrappers: Array<{ unmount: () => void }> = []

function mockViewportWidth(width: number) {
  Object.defineProperty(window, 'innerWidth', { value: width, configurable: true })
  window.matchMedia = vi.fn((query: string) => {
    const match = /\(min-width:\s*(\d+)px\)/.exec(query)
    const min = match ? Number(match[1]) : 0
    return {
      matches: width >= min,
      media: query,
      onchange: null,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      addListener: vi.fn(),
      removeListener: vi.fn(),
      dispatchEvent: vi.fn(),
    } as unknown as MediaQueryList
  })
}

function track<T extends { unmount: () => void }>(wrapper: T): T {
  mountedWrappers.push(wrapper)
  return wrapper
}

function extractFrameId(srcdoc: string): string {
  const match = /"frameId":"([^"]+)"/.exec(srcdoc)
  if (!match?.[1]) throw new Error('Expected frameId inside sandboxed srcdoc')
  return match[1]
}

function activeFullscreenRoot(): HTMLElement | null {
  const el = document.body.querySelector<HTMLElement>('[data-proto-fullscreen]')
  if (!el) return null
  const dialogRoot = el.closest<HTMLElement>('.dou-dialog')
  if (dialogRoot && dialogRoot.style.display === 'none') return null
  return el
}

function createTweaksBridge() {
  const previews = new Map<string, PrototypeTweaksPreviewEntry>()
  const previewRevision = ref(0)
  const sending = ref(false)
  const sendingNodeId = ref<string | null>(null)
  const submitTweaks = vi.fn(async (_options: PrototypeTweaksSubmitOptions) => true)
  const bridge: PrototypeTweaksFeedbackBridge = {
    submitTweaks,
    sending,
    sendingNodeId,
    previewRevision,
    getPreview: (nodeId) => previews.get(nodeId),
    setPreview: (nodeId, entry) => {
      previews.set(nodeId, {
        specsKey: entry.specsKey,
        savedKey: entry.savedKey,
        liveValues: { ...entry.liveValues },
      })
      previewRevision.value++
    },
    clearPreview: (nodeId) => {
      if (previews.delete(nodeId)) previewRevision.value++
    },
  }
  return { bridge, submitTweaks, previews }
}

function mountWhiteboard(
  doc: FlowDocument,
  options?: { readonly?: boolean; tweaksBridge?: PrototypeTweaksFeedbackBridge },
) {
  return track(
    mount(WhiteboardBody, {
      attachTo: document.body,
      props: {
        content: JSON.stringify(doc),
        projectId: 'prj_test',
        readonly: options?.readonly ?? false,
      },
      global: options?.tweaksBridge
        ? { provide: { [PROTOTYPE_TWEAKS_BRIDGE_KEY as symbol]: options.tweaksBridge } }
        : undefined,
    }),
  )
}

async function dispatchRealPointerClickAndVerifyPopoverClosed(el: HTMLElement) {
  el.dispatchEvent(
    new PointerEvent('pointerdown', {
      bubbles: true,
      composed: true,
      button: 0,
      pointerType: 'mouse',
    }),
  )
  await nextTick()
  // Confirm DouPopover's document-capture layer listener closed the popover before click runs.
  const openPopoverPanel = [...document.body.querySelectorAll<HTMLElement>('.dou-popover')].find(
    (panel) => panel.style.display !== 'none',
  )
  expect(openPopoverPanel).toBeUndefined()
  el.dispatchEvent(
    new PointerEvent('pointerup', {
      bubbles: true,
      composed: true,
      button: 0,
      pointerType: 'mouse',
    }),
  )
  el.dispatchEvent(new MouseEvent('click', { bubbles: true, composed: true, button: 0 }))
}

afterEach(() => {
  while (mountedWrappers.length) mountedWrappers.pop()?.unmount()
  document.body.innerHTML = ''
  window.matchMedia = originalMatchMedia
  mockDoc.value = { version: 1, nodes: [], edges: [] }
  culledNodeIds.value = new Set()
  mockTransact.mockReset()
})

describe('Prototype fullscreen interaction', () => {
  test('opens standalone prototype in fullscreen, renders interactive sandbox iframe, and exits via button or Esc', async () => {
    mockViewportWidth(1440)
    const node: FlowNode<PrototypeNodeData> = {
      id: 'proto-standalone',
      type: 'prototype',
      x: 0,
      y: 0,
      width: 480,
      height: 336,
      data: {
        title: '工作台仪表盘',
        html: PLAIN_HTML,
        viewportWidth: 1280,
        viewportHeight: 800,
      },
    }
    const wrapper = mountWhiteboard({ version: 1, nodes: [node], edges: [] })
    const proto = wrapper.findComponent(PrototypeNode)

    // Enter inline interact mode first, then escalate to fullscreen.
    await proto.findAll('.proto-action-btn')[0]!.trigger('click')
    expect(proto.classes()).toContain('is-interacting')

    await proto.get('.proto-fullscreen-btn').trigger('click')
    await nextTick()

    // Inline interact border clears cleanly while fullscreen overlay mounts in document.body.
    expect(proto.classes()).not.toContain('is-interacting')
    const fsRoot = activeFullscreenRoot()
    expect(fsRoot).not.toBeNull()
    expect(fsRoot?.querySelector('.proto-fs-title-text')?.textContent?.trim()).toBe('工作台仪表盘')
    expect(fsRoot?.querySelector('.proto-fs-size')?.textContent?.trim()).toBe('1280×800')
    expect(fsRoot?.querySelector('.proto-fs-tweaks-btn')).toBeNull()

    const iframe = fsRoot?.querySelector<HTMLIFrameElement>('iframe.proto-fs-iframe')
    expect(iframe).not.toBeNull()
    expect(iframe?.getAttribute('sandbox')).toBe('allow-scripts')
    const srcdoc = iframe?.getAttribute('srcdoc') ?? ''
    expect(srcdoc).toContain('Plain prototype')
    const firstFrameId = extractFrameId(srcdoc)

    // Clicking the header exit button closes fullscreen.
    fsRoot?.querySelector<HTMLButtonElement>('.proto-fs-exit-btn')?.click()
    await nextTick()
    expect(activeFullscreenRoot()).toBeNull()

    // Reopen fullscreen and exit via Escape forwarded from inside the sandboxed iframe.
    await proto.get('.proto-fullscreen-btn').trigger('click')
    await nextTick()
    const reopened = activeFullscreenRoot()
    expect(reopened).not.toBeNull()
    const reopenedIframe = reopened?.querySelector<HTMLIFrameElement>('iframe.proto-fs-iframe')
    expect(reopenedIframe).not.toBeNull()
    const reopenedFrameId = extractFrameId(reopenedIframe?.getAttribute('srcdoc') ?? '')
    expect(reopenedFrameId).not.toBe(firstFrameId)

    // Stale or unrelated frameId must be ignored.
    window.dispatchEvent(
      new MessageEvent('message', {
        data: { type: 'ariadne:escape', frameId: firstFrameId },
        source: reopenedIframe?.contentWindow ?? null,
      }),
    )
    await nextTick()
    expect(activeFullscreenRoot()).not.toBeNull()

    // Matching frameId and contentWindow exits fullscreen.
    window.dispatchEvent(
      new MessageEvent('message', {
        data: { type: 'ariadne:escape', frameId: reopenedFrameId },
        source: reopenedIframe?.contentWindow ?? null,
      }),
    )
    await nextTick()
    expect(activeFullscreenRoot()).toBeNull()

    // Reopen and exit via host document Escape (DouDialog layer handling).
    await proto.get('.proto-fullscreen-btn').trigger('click')
    await nextTick()
    expect(activeFullscreenRoot()).not.toBeNull()
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    await nextTick()
    expect(activeFullscreenRoot()).toBeNull()
  })

  test('syncs live tweaks in desktop fullscreen aside without reloading the iframe', async () => {
    mockViewportWidth(1440)
    const node: FlowNode<PrototypeNodeData> = {
      id: 'proto-tweaks',
      type: 'prototype',
      x: 0,
      y: 0,
      width: 480,
      height: 336,
      data: {
        title: '带参数原型',
        html: SAMPLE_HTML,
        viewportWidth: 1280,
        viewportHeight: 800,
      },
    }
    const wrapper = mountWhiteboard({ version: 1, nodes: [node], edges: [] })
    const proto = wrapper.findComponent(PrototypeNode)

    await proto.get('.proto-fullscreen-btn').trigger('click')
    await nextTick()

    const fsRoot = activeFullscreenRoot()
    expect(fsRoot).not.toBeNull()
    const iframe = fsRoot!.querySelector<HTMLIFrameElement>('iframe.proto-fs-iframe')!
    const initialSrcdoc = iframe.getAttribute('srcdoc')
    const postSpy = vi.spyOn(iframe.contentWindow!, 'postMessage')

    // Tweaks aside is initially collapsed when entering fullscreen with closed popover.
    expect(fsRoot!.querySelector('.proto-fs-tweaks-aside')).toBeNull()

    // Click Tweaks toggle to open the desktop side panel.
    fsRoot!.querySelector<HTMLButtonElement>('.proto-fs-tweaks-btn')!.click()
    await nextTick()
    const aside = fsRoot!.querySelector('.proto-fs-tweaks-aside')
    expect(aside).not.toBeNull()

    // Toggle the boolean tweak switch inside the aside.
    const toggle = aside!.querySelector<HTMLButtonElement>('[role="switch"]')
    expect(toggle).not.toBeNull()
    toggle!.click()
    await nextTick()

    // Badge updates in both fullscreen header and card header; iframe receives postMessage without reloading srcdoc.
    expect(fsRoot!.querySelector('.proto-fs-tweak-count')?.textContent?.trim()).toBe('1')
    expect(proto.find('.proto-tweak-count').text()).toBe('1')
    expect(iframe.getAttribute('srcdoc')).toBe(initialSrcdoc)
    expect(postSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        type: 'ariadne:tweaks',
        values: expect.objectContaining({ compact: true }),
      }),
      '*',
    )

    // Reset defaults inside the aside clears the badge and restores values.
    const resetBtn = aside!.querySelector<HTMLButtonElement>('.tweaks-reset')
    expect(resetBtn).not.toBeNull()
    resetBtn!.click()
    await nextTick()
    expect(fsRoot!.querySelector('.proto-fs-tweak-count')).toBeNull()
    expect(proto.find('.proto-tweak-count').exists()).toBe(false)
  })

  test('uses bottom drawer for tweaks on narrow viewports, allows drawer swipe propagation, marks sliders no-swipe, and closes drawer before fullscreen on Esc', async () => {
    mockViewportWidth(390)
    const node: FlowNode<PrototypeNodeData> = {
      id: 'proto-mobile',
      type: 'prototype',
      x: 0,
      y: 0,
      width: 320,
      height: 540,
      data: {
        title: '移动端原型',
        html: SAMPLE_HTML,
        viewportWidth: 390,
        viewportHeight: 844,
      },
    }
    const wrapper = mountWhiteboard({ version: 1, nodes: [node], edges: [] })
    const proto = wrapper.findComponent(PrototypeNode)

    await proto.get('.proto-fullscreen-btn').trigger('click')
    await nextTick()

    const fsRoot = activeFullscreenRoot()
    expect(fsRoot).not.toBeNull()
    // Compact header hides viewport dimensions inline to preserve title space.
    expect(fsRoot!.querySelector('.proto-fs-size')).toBeNull()

    // Opening tweaks on narrow viewport mounts bottom DouDrawer rather than side aside.
    fsRoot!.querySelector<HTMLButtonElement>('.proto-fs-tweaks-btn')!.click()
    await nextTick()
    expect(fsRoot!.querySelector('.proto-fs-tweaks-aside')).toBeNull()
    const drawerSheet = document.body.querySelector<HTMLElement>('.proto-fs-tweaks-sheet')
    expect(drawerSheet).not.toBeNull()

    // Panel layout inside DouDrawer must NOT stop pointerdown/wheel propagation so useDrawerSwipe works.
    const drawerPanel = document.body.querySelector<HTMLElement>('.dou-drawer__panel')
    expect(drawerPanel).not.toBeNull()
    const panelBody = drawerSheet!.querySelector<HTMLElement>('.tweaks-body')!
    const pointerBubbleSpy = vi.fn()
    const wheelBubbleSpy = vi.fn()
    drawerPanel!.addEventListener('pointerdown', pointerBubbleSpy)
    drawerPanel!.addEventListener('wheel', wheelBubbleSpy)
    panelBody.dispatchEvent(
      new PointerEvent('pointerdown', { bubbles: true, pointerType: 'touch' }),
    )
    panelBody.dispatchEvent(new WheelEvent('wheel', { bubbles: true, deltaY: 20 }))
    expect(pointerBubbleSpy).toHaveBeenCalledTimes(1)
    expect(wheelBubbleSpy).toHaveBeenCalledTimes(1)

    // Range sliders inside tweaks panel declare data-dou-no-swipe so dragging a slider does not swipe the drawer.
    const sliderEl = drawerSheet!.querySelector<HTMLElement>('.dou-slider')
    expect(sliderEl).not.toBeNull()
    expect(sliderEl!.hasAttribute('data-dou-no-swipe')).toBe(true)

    const iframe = fsRoot!.querySelector<HTMLIFrameElement>('iframe.proto-fs-iframe')!
    const fsFrameId = extractFrameId(iframe.getAttribute('srcdoc') ?? '')

    // First Escape closes the tweaks drawer while keeping fullscreen open.
    window.dispatchEvent(
      new MessageEvent('message', {
        data: { type: 'ariadne:escape', frameId: fsFrameId },
        source: iframe.contentWindow,
      }),
    )
    await nextTick()
    const drawerRoot = document.body.querySelector<HTMLElement>('.dou-drawer')
    expect(drawerRoot === null || drawerRoot.style.display === 'none').toBe(true)
    expect(activeFullscreenRoot()).not.toBeNull()

    // Second Escape closes fullscreen itself.
    window.dispatchEvent(
      new MessageEvent('message', {
        data: { type: 'ariadne:escape', frameId: fsFrameId },
        source: iframe.contentWindow,
      }),
    )
    await nextTick()
    expect(activeFullscreenRoot()).toBeNull()
  })

  test('popover layout of PrototypeTweaksPanel still blocks pointerdown and wheel propagation to protect canvas', () => {
    const outerPointerdown = vi.fn()
    const outerWheel = vi.fn()
    const host = document.createElement('div')
    document.body.appendChild(host)
    host.addEventListener('pointerdown', outerPointerdown)
    host.addEventListener('wheel', outerWheel)

    const panelWrapper = track(
      mount(PrototypeTweaksPanel, {
        attachTo: host,
        props: {
          specs: [{ key: 'compact', label: '紧凑模式', kind: 'boolean', default: false }],
          values: { compact: false },
        },
      }),
    )

    panelWrapper.element.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true }))
    panelWrapper.element.dispatchEvent(new WheelEvent('wheel', { bubbles: true }))
    expect(outerPointerdown).not.toHaveBeenCalled()
    expect(outerWheel).not.toHaveBeenCalled()
  })

  test('preserves open tweaks popover when entering fullscreen via real pointerdown + click on both standalone and embedded OptionNode headers', async () => {
    mockViewportWidth(1440)
    const standalone: FlowNode<PrototypeNodeData> = {
      id: 'proto-standalone-pop',
      type: 'prototype',
      x: 0,
      y: 0,
      width: 480,
      height: 336,
      data: {
        title: '独立原型',
        html: SAMPLE_HTML,
        viewportWidth: 1280,
        viewportHeight: 800,
      },
    }
    const option: FlowNode<OptionNodeData> = {
      id: 'opt-pop',
      type: 'option',
      x: 600,
      y: 0,
      width: 512,
      height: 361,
      data: {
        title: '方案 A：融合选项原型',
      },
    }
    const embedded: FlowNode<PrototypeNodeData> = {
      id: 'opt-pop-proto',
      type: 'prototype',
      parent: 'opt-pop',
      x: 601,
      y: 40,
      width: 510,
      height: 320,
      data: {
        title: '内部原型',
        html: SAMPLE_HTML,
        viewportWidth: 1280,
        viewportHeight: 800,
      },
    }

    const wrapper = mountWhiteboard({
      version: 1,
      nodes: [standalone, option, embedded],
      edges: [],
    })
    const standaloneProto = wrapper
      .findAllComponents(PrototypeNode)
      .find((comp) => comp.props('node').id === 'proto-standalone-pop')!
    const optionComp = wrapper.findComponent(OptionNode)

    // 1. Open standalone tweaks popover, then click fullscreen with real pointerdown -> pointerup -> click.
    const standaloneTweaksBtn = standaloneProto.findAll('.proto-action-btn')[0]!
    await standaloneTweaksBtn.trigger('click')
    await nextTick()
    expect(document.body.querySelector('.tweaks-panel')).not.toBeNull()

    const standaloneFsBtn = standaloneProto.get<HTMLButtonElement>('.proto-fullscreen-btn').element
    await dispatchRealPointerClickAndVerifyPopoverClosed(standaloneFsBtn)
    await nextTick()

    let fsRoot = activeFullscreenRoot()
    expect(fsRoot).not.toBeNull()
    expect(fsRoot!.querySelector('.proto-fs-tweaks-aside')).not.toBeNull()

    fsRoot!.querySelector<HTMLButtonElement>('.proto-fs-exit-btn')!.click()
    await nextTick()
    expect(activeFullscreenRoot()).toBeNull()

    // 2. Pressing fullscreen while popover is open then releasing outside cancels pending state.
    await standaloneTweaksBtn.trigger('click')
    await nextTick()
    standaloneFsBtn.dispatchEvent(
      new PointerEvent('pointerdown', { bubbles: true, composed: true, button: 0 }),
    )
    document.body.dispatchEvent(
      new PointerEvent('pointerup', { bubbles: true, composed: true, button: 0 }),
    )
    await nextTick()
    // Subsequent keyboard click (without pointerdown) when popover is already closed must not auto-open aside.
    await standaloneProto.get('.proto-fullscreen-btn').trigger('click')
    await nextTick()
    fsRoot = activeFullscreenRoot()
    expect(fsRoot).not.toBeNull()
    expect(fsRoot!.querySelector('.proto-fs-tweaks-aside')).toBeNull()

    fsRoot!.querySelector<HTMLButtonElement>('.proto-fs-exit-btn')!.click()
    await nextTick()

    // 3. Embedded prototype inside OptionNode: open popover from fused header, then real pointer click on fullscreen.
    const optionTweaksBtn = optionComp.findAll('.option-proto-btn')[0]!
    await optionTweaksBtn.trigger('click')
    await nextTick()

    const optionFsBtn = optionComp.get<HTMLButtonElement>('.option-proto-fullscreen-btn').element
    await dispatchRealPointerClickAndVerifyPopoverClosed(optionFsBtn)
    await nextTick()

    fsRoot = activeFullscreenRoot()
    expect(fsRoot).not.toBeNull()
    expect(fsRoot!.querySelector('.proto-fs-title-text')?.textContent?.trim()).toBe(
      '方案 A：融合选项原型',
    )
    expect(fsRoot!.querySelector('.proto-fs-tweaks-aside')).not.toBeNull()
  })

  test('keeps fullscreen alive when @dou-ui/flow culls PrototypeNode and OptionNode, syncs tweaks across remount, and closes only when node is removed from board', async () => {
    mockViewportWidth(1440)
    const { bridge, submitTweaks } = createTweaksBridge()
    const option: FlowNode<OptionNodeData> = {
      id: 'opt-fs',
      type: 'option',
      x: 100,
      y: 100,
      width: 512,
      height: 361,
      data: {
        title: '方案 B：极简卡片视图',
        recommended: true,
      },
    }
    const embedded: FlowNode<PrototypeNodeData> = {
      id: 'opt-fs-prototype',
      type: 'prototype',
      parent: 'opt-fs',
      x: 101,
      y: 140,
      width: 510,
      height: 320,
      data: {
        title: '默认内部原型名',
        html: SAMPLE_HTML,
        viewportWidth: 390,
        viewportHeight: 844,
      },
    }

    const wrapper = mountWhiteboard(
      { version: 1, nodes: [option, embedded], edges: [] },
      { tweaksBridge: bridge },
    )
    await nextTick()
    const optionComp = wrapper.findComponent(OptionNode)

    // Launch fullscreen directly from the fused OptionNode header.
    await optionComp.get('.option-proto-fullscreen-btn').trigger('click')
    await nextTick()

    const fsRoot = activeFullscreenRoot()
    expect(fsRoot).not.toBeNull()
    expect(fsRoot!.querySelector('.proto-fs-title-text')?.textContent?.trim()).toBe(
      '方案 B：极简卡片视图',
    )
    expect(fsRoot!.querySelector('.proto-fs-frame')?.classList.contains('is-framed')).toBe(true)
    const fsIframe = fsRoot!.querySelector<HTMLIFrameElement>('iframe.proto-fs-iframe')!

    // Simulate viewport culling (e.g. window resize / rotation) unmounting both OptionNode and PrototypeNode.
    culledNodeIds.value = new Set(['opt-fs', 'opt-fs-prototype'])
    await nextTick()
    expect(wrapper.findComponent(PrototypeNode).exists()).toBe(false)
    expect(wrapper.findComponent(OptionNode).exists()).toBe(false)

    // Fullscreen overlay and its iframe survive intact.
    expect(activeFullscreenRoot()).toBe(fsRoot)
    expect(fsRoot!.querySelector<HTMLIFrameElement>('iframe.proto-fs-iframe')).toBe(fsIframe)

    // Adjust tweaks and submit to AI while PrototypeNode is still unmounted.
    fsRoot!.querySelector<HTMLButtonElement>('.proto-fs-tweaks-btn')!.click()
    await nextTick()
    const aside = fsRoot!.querySelector('.proto-fs-tweaks-aside')!
    aside.querySelector<HTMLButtonElement>('[role="switch"]')!.click()
    await nextTick()
    expect(fsRoot!.querySelector('.proto-fs-tweak-count')?.textContent?.trim()).toBe('1')

    const sendBtn = aside.querySelector<HTMLButtonElement>('.tweaks-footer button')!
    expect(sendBtn.disabled).toBe(false)
    sendBtn.click()
    await nextTick()
    expect(submitTweaks).toHaveBeenCalledTimes(1)
    expect(submitTweaks).toHaveBeenCalledWith(
      expect.objectContaining({
        nodeId: 'opt-fs-prototype',
        nextDiff: { compact: true },
      }),
    )

    // Restore nodes into viewport: freshly remounted PrototypeNode + OptionNode reflect the updated tweak count.
    culledNodeIds.value = new Set()
    await nextTick()
    await nextTick()
    expect(wrapper.findComponent(PrototypeNode).exists()).toBe(true)
    expect(wrapper.findComponent(OptionNode).find('.option-proto-tweak-count').text()).toBe('1')

    // Removing the prototype node from the board document closes fullscreen cleanly.
    await wrapper.setProps({
      content: JSON.stringify({ version: 1, nodes: [option], edges: [] }),
    })
    await nextTick()
    expect(activeFullscreenRoot()).toBeNull()
  })
})
