// @vitest-environment happy-dom
import type { FlowDocument, FlowNode } from '@dou-ui/flow'
import { mount } from '@vue/test-utils'
import { afterEach, describe, expect, test, vi } from 'vitest'
import { nextTick, ref } from 'vue'
import type { OptionNodeData } from './option-node'
import type { PrototypeNodeData } from './prototype-tweaks'

const mockDoc = ref<FlowDocument>({ version: 1, nodes: [], edges: [] })
const mockTransact = vi.fn()

vi.mock('@dou-ui/flow', async () => {
  const actual = await vi.importActual<Record<string, unknown>>('@dou-ui/flow')
  return {
    ...actual,
    useFlowEditor: () => ({
      doc: mockDoc,
      transact: mockTransact,
    }),
  }
})

import OptionNode from './OptionNode.vue'
import PrototypeNode from './PrototypeNode.vue'

const SAMPLE_HTML = `<!doctype html><html><head>
  <script type="application/json" data-ariadne-tweaks>
    [
      {"key":"accent","label":"主色","kind":"color","default":"#2563eb","swatches":["#2563eb","#10b981"]},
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

afterEach(() => {
  while (mountedWrappers.length) mountedWrappers.pop()?.unmount()
  document.body.innerHTML = ''
  window.matchMedia = originalMatchMedia
  mockDoc.value = { version: 1, nodes: [], edges: [] }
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
    mockDoc.value = { version: 1, nodes: [node], edges: [] }

    const wrapper = track(
      mount(PrototypeNode, {
        attachTo: document.body,
        props: {
          node,
          data: node.data!,
          ports: [],
          selected: false,
          readonly: false,
          updateData: vi.fn(),
        },
      }),
    )

    // Enter inline interact mode first, then escalate to fullscreen.
    await wrapper.findAll('.proto-action-btn')[0]!.trigger('click')
    expect(wrapper.classes()).toContain('is-interacting')

    await wrapper.get('.proto-fullscreen-btn').trigger('click')
    await nextTick()

    // Inline interact border clears cleanly while fullscreen overlay mounts in document.body.
    expect(wrapper.classes()).not.toContain('is-interacting')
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
    const fsFrameId = extractFrameId(srcdoc)

    // Clicking the header exit button closes fullscreen.
    fsRoot?.querySelector<HTMLButtonElement>('.proto-fs-exit-btn')?.click()
    await nextTick()
    expect(activeFullscreenRoot()).toBeNull()

    // Reopen fullscreen and exit via Escape forwarded from inside the sandboxed iframe.
    await wrapper.get('.proto-fullscreen-btn').trigger('click')
    await nextTick()
    const reopened = activeFullscreenRoot()
    expect(reopened).not.toBeNull()
    const reopenedIframe = reopened?.querySelector<HTMLIFrameElement>('iframe.proto-fs-iframe')
    expect(reopenedIframe).not.toBeNull()

    // Unrelated frameId or source must be ignored.
    window.dispatchEvent(
      new MessageEvent('message', {
        data: { type: 'ariadne:escape', frameId: 'wrong-frame' },
        source: reopenedIframe?.contentWindow ?? null,
      }),
    )
    await nextTick()
    expect(activeFullscreenRoot()).not.toBeNull()

    // Matching frameId and contentWindow exits fullscreen.
    window.dispatchEvent(
      new MessageEvent('message', {
        data: { type: 'ariadne:escape', frameId: fsFrameId },
        source: reopenedIframe?.contentWindow ?? null,
      }),
    )
    await nextTick()
    expect(activeFullscreenRoot()).toBeNull()

    // Reopen and exit via host document Escape (DouDialog layer handling).
    await wrapper.get('.proto-fullscreen-btn').trigger('click')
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
    mockDoc.value = { version: 1, nodes: [node], edges: [] }

    const wrapper = track(
      mount(PrototypeNode, {
        attachTo: document.body,
        props: {
          node,
          data: node.data!,
          ports: [],
          selected: false,
          readonly: false,
          updateData: vi.fn(),
        },
      }),
    )

    await wrapper.get('.proto-fullscreen-btn').trigger('click')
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
    expect(wrapper.find('.proto-tweak-count').text()).toBe('1')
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
    expect(wrapper.find('.proto-tweak-count').exists()).toBe(false)
  })

  test('uses bottom drawer for tweaks on narrow viewports and closes drawer before fullscreen on Esc', async () => {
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
    mockDoc.value = { version: 1, nodes: [node], edges: [] }

    const wrapper = track(
      mount(PrototypeNode, {
        attachTo: document.body,
        props: {
          node,
          data: node.data!,
          ports: [],
          selected: false,
          readonly: false,
          updateData: vi.fn(),
        },
      }),
    )

    await wrapper.get('.proto-fullscreen-btn').trigger('click')
    await nextTick()

    const fsRoot = activeFullscreenRoot()
    expect(fsRoot).not.toBeNull()
    // Compact header hides viewport dimensions inline to preserve title space.
    expect(fsRoot!.querySelector('.proto-fs-size')).toBeNull()

    // Opening tweaks on narrow viewport mounts bottom DouDrawer rather than side aside.
    fsRoot!.querySelector<HTMLButtonElement>('.proto-fs-tweaks-btn')!.click()
    await nextTick()
    expect(fsRoot!.querySelector('.proto-fs-tweaks-aside')).toBeNull()
    const drawerSheet = document.body.querySelector('.proto-fs-tweaks-sheet')
    expect(drawerSheet).not.toBeNull()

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

  test('opens embedded prototype fullscreen from OptionNode header with parent option title and synced tweaks', async () => {
    mockViewportWidth(1440)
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
    mockDoc.value = { version: 1, nodes: [option, embedded], edges: [] }

    track(
      mount(PrototypeNode, {
        attachTo: document.body,
        props: {
          node: embedded,
          data: embedded.data!,
          ports: [],
          selected: false,
          readonly: false,
          updateData: vi.fn(),
        },
      }),
    )
    const optionWrapper = track(
      mount(OptionNode, {
        attachTo: document.body,
        props: {
          node: option,
          data: option.data!,
          ports: [],
          selected: false,
          readonly: false,
          updateData: vi.fn(),
        },
      }),
    )

    // Launch fullscreen directly from the fused OptionNode header.
    await optionWrapper.get('.option-proto-fullscreen-btn').trigger('click')
    await nextTick()

    const fsRoot = activeFullscreenRoot()
    expect(fsRoot).not.toBeNull()
    // Fullscreen displays the parent option's title and frames the portrait mobile prototype cleanly on desktop.
    expect(fsRoot!.querySelector('.proto-fs-title-text')?.textContent?.trim()).toBe(
      '方案 B：极简卡片视图',
    )
    expect(fsRoot!.querySelector('.proto-fs-frame')?.classList.contains('is-framed')).toBe(true)

    // Tweak changes inside fullscreen reflect immediately back onto OptionNode's fused header badge.
    fsRoot!.querySelector<HTMLButtonElement>('.proto-fs-tweaks-btn')!.click()
    await nextTick()
    const toggle = fsRoot!.querySelector<HTMLButtonElement>(
      '.proto-fs-tweaks-aside [role="switch"]',
    )
    toggle!.click()
    await nextTick()
    expect(optionWrapper.find('.option-proto-tweak-count').text()).toBe('1')

    // Exit fullscreen cleanly.
    fsRoot!.querySelector<HTMLButtonElement>('.proto-fs-exit-btn')!.click()
    await nextTick()
    expect(activeFullscreenRoot()).toBeNull()
  })
})
