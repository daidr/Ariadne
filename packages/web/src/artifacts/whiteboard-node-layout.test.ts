// @vitest-environment happy-dom
import type { FlowDocument, FlowDrawContext, FlowNode } from '@dou-ui/flow'
import { mount } from '@vue/test-utils'
import { describe, expect, test, vi } from 'vitest'
import { ref } from 'vue'
import { createOptionNode, type OptionNodeData } from './option-node'
import { createPrototypeNode } from './prototype-node'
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

function mountPrototype(width: number, height: number, data: PrototypeNodeData) {
  const node: FlowNode<PrototypeNodeData> = {
    id: 'proto-1',
    type: 'prototype',
    x: 0,
    y: 0,
    width,
    height,
    data,
  }
  return mount(PrototypeNode, {
    props: {
      node,
      data,
      ports: [],
      selected: false,
      readonly: false,
      updateData: vi.fn(),
    },
  })
}

function mountOption(option: FlowNode<OptionNodeData>, children: FlowNode[] = []) {
  mockDoc.value = { version: 1, nodes: [option, ...children], edges: [] }
  return mount(OptionNode, {
    props: {
      node: option,
      data: option.data!,
      ports: [],
      selected: false,
      readonly: false,
      updateData: vi.fn(),
    },
  })
}

describe('PrototypeNode header responsiveness', () => {
  const sampleHtml = `<!doctype html><html><head>
    <script type="application/json" data-ariadne-tweaks>
      [{"key":"accent","label":"主色","kind":"color","default":"#2563eb"}]
    </script>
  </head><body><div>Demo</div></body></html>`

  test('hides inline dimensions on narrow portrait cards and keeps full dimensions in tooltip', () => {
    const wrapper = mountPrototype(280, 640, {
      title: '移动端首页交互原型长标题验证',
      html: sampleHtml,
      viewportWidth: 390,
      viewportHeight: 844,
    })

    expect(wrapper.find('.proto-size').exists()).toBe(false)
    expect(wrapper.get('.proto-title-text').attributes('title')).toBe(
      '移动端首页交互原型长标题验证 (390×844)',
    )
    // At 280px, Tweaks and Interact buttons keep labels while Fullscreen stays compact icon-only.
    const buttons = wrapper.findAll('.proto-action-btn')
    expect(buttons).toHaveLength(3)
    expect(buttons[0]?.text()).toBeTruthy()
    expect(buttons[1]?.text()).toBeTruthy()
    expect(buttons[2]?.classes()).toContain('proto-fullscreen-btn')
    expect(buttons[2]?.text()).toBe('')
    wrapper.unmount()
  })

  test('collapses action button labels to icon-only on very narrow resized cards', () => {
    const wrapper = mountPrototype(240, 520, {
      title: '超窄卡片',
      html: sampleHtml,
      viewportWidth: 390,
      viewportHeight: 844,
    })

    expect(wrapper.find('.proto-size').exists()).toBe(false)
    const buttons = wrapper.findAll('.proto-action-btn')
    expect(buttons).toHaveLength(3)
    expect(buttons[0]?.text()).toBe('')
    expect(buttons[1]?.text()).toBe('')
    expect(buttons[2]?.text()).toBe('')
    wrapper.unmount()
  })

  test('renders inline dimensions alongside long titles on wide prototypes', async () => {
    const wrapper = mountPrototype(480, 336, {
      title: '桌面端工作台完整交互原型设计稿对比（带参数调节与长标题）',
      html: sampleHtml,
      viewportWidth: 1280,
      viewportHeight: 820,
    })

    expect(wrapper.get('.proto-size').text()).toBe('1280×820')
    expect(wrapper.get('.proto-title-text').classes()).toContain('is-truncate')

    // Entering interact mode shows mode tag and close action without breaking header structure.
    await wrapper.findAll('.proto-action-btn')[1]!.trigger('click')
    expect(wrapper.find('.proto-mode-tag').exists()).toBe(true)
    wrapper.unmount()
  })
})

describe('OptionNode layered header and note layout', () => {
  test('renders note in a separate wrapped block below the header when inset space is reserved', () => {
    const option: FlowNode<OptionNodeData> = {
      id: 'opt-a',
      type: 'option',
      x: 0,
      y: 0,
      width: 360,
      height: 320,
      data: {
        title: '方案 A：三栏工作台布局',
        note: '这是一段很长的方案说明，需要在标题行下方换行展示并限制在卡片宽度内，不会压到推荐徽章或选这个按钮',
        recommended: true,
      },
    }
    const child: FlowNode = {
      id: 'opt-a-text',
      type: 'text',
      parent: 'opt-a',
      x: 16,
      y: 88,
      width: 328,
      height: 120,
      data: { text: '正文内容' },
    }

    const wrapper = mountOption(option, [child])

    expect(wrapper.find('.option-head.has-block-note').exists()).toBe(true)
    expect(wrapper.find('.option-note').exists()).toBe(true)
    // Title row only holds title and recommended tag, never the note text.
    expect(wrapper.get('.option-title').text()).toContain('方案 A：三栏工作台布局')
    expect(wrapper.get('.option-title').text()).not.toContain('这是一段很长的方案说明')
    expect(wrapper.get('.option-note-text').text()).toContain('这是一段很长的方案说明')
    expect(wrapper.get('.option-note-text').classes()).toContain('is-clamp')
    expect(wrapper.find('.option-pick').exists()).toBe(true)
    wrapper.unmount()
  })

  test('falls back to compact stacked header on legacy boards with 40px child inset', () => {
    const option: FlowNode<OptionNodeData> = {
      id: 'opt-legacy',
      type: 'option',
      x: 0,
      y: 0,
      width: 360,
      height: 240,
      data: {
        title: '旧版卡片标题',
        note: '旧版画板里的长说明应当在紧凑模式下单行截断且不遮挡下方子节点',
        recommended: true,
      },
    }
    const child: FlowNode = {
      id: 'opt-legacy-text',
      type: 'text',
      parent: 'opt-legacy',
      x: 16,
      y: 40,
      width: 328,
      height: 100,
      data: { text: '正文' },
    }

    const wrapper = mountOption(option, [child])

    expect(wrapper.find('.option-head.is-compact-note').exists()).toBe(true)
    expect(wrapper.find('.option-note').exists()).toBe(false)
    expect(wrapper.get('.option-note-compact').classes()).toContain('is-truncate')
    expect(wrapper.get('.option-note-compact').text()).toContain('旧版画板里的长说明')
    wrapper.unmount()
  })

  test('omits note row when option has no note', () => {
    const option: FlowNode<OptionNodeData> = {
      id: 'opt-plain',
      type: 'option',
      x: 0,
      y: 0,
      width: 360,
      height: 200,
      data: { title: '纯文字选项' },
    }

    const wrapper = mountOption(option)
    expect(wrapper.find('.option-note').exists()).toBe(false)
    expect(wrapper.find('.option-head.has-block-note').exists()).toBe(false)
    expect(wrapper.find('.option-head.is-compact-note').exists()).toBe(false)
    expect(wrapper.find('.option-body').exists()).toBe(false)
    wrapper.unmount()
  })

  test('keeps inline pure-text body when non-text children are dropped in and deduplicates only matching text children', () => {
    const option: FlowNode<OptionNodeData> = {
      id: 'opt-inline',
      type: 'option',
      x: 0,
      y: 0,
      width: 360,
      height: 240,
      data: {
        title: '方案 B：纯文本说明',
        note: '适合快速审阅文案细节',
        text: '第一段说明文字。\n第二段最后一行必须完整显示，不能被裁切。',
      },
    }

    const wrapper = mountOption(option)
    expect(wrapper.classes()).toContain('has-inline-body')
    expect(wrapper.find('.option-note').exists()).toBe(true)
    expect(wrapper.get('.option-body-text').text()).toBe(
      '第一段说明文字。\n第二段最后一行必须完整显示，不能被裁切。',
    )
    expect(wrapper.attributes('style')).toContain('min-height: 238px')
    wrapper.unmount()

    // Dragging a sticky note or image into a pure-text option keeps its inline body visible.
    const droppedSticky: FlowNode = {
      id: 'sticky-user-1',
      type: 'sticky',
      parent: 'opt-inline',
      x: 24,
      y: 96,
      width: 160,
      height: 120,
      data: { text: '用户补充批注' },
    }
    const droppedWrapper = mountOption(option, [droppedSticky])
    expect(droppedWrapper.classes()).toContain('has-inline-body')
    expect(droppedWrapper.get('.option-body-text').text()).toContain('第二段最后一行必须完整显示')
    droppedWrapper.unmount()

    // An explicit `<option.id>-text` child suppresses the inline body to avoid duplicate text.
    const legacyTextChild: FlowNode = {
      id: 'opt-inline-text',
      type: 'text',
      parent: 'opt-inline',
      x: 16,
      y: 88,
      width: 328,
      data: { text: '旧版文本子节点' },
    }
    const dedupedWrapper = mountOption(option, [legacyTextChild])
    expect(dedupedWrapper.classes()).not.toContain('has-inline-body')
    expect(dedupedWrapper.find('.option-body').exists()).toBe(false)
    dedupedWrapper.unmount()
  })
})

describe('OptionNode and embedded PrototypeNode header fusion', () => {
  const sampleHtml = `<!doctype html><html><head>
    <script type="application/json" data-ariadne-tweaks>
      [{"key":"accent","label":"主色","kind":"color","default":"#2563eb"}]
    </script>
  </head><body><button>Demo</button></body></html>`

  test('hides embedded prototype header and routes tweaks and interact controls through OptionNode', async () => {
    const option: FlowNode<OptionNodeData> = {
      id: 'opt-proto',
      type: 'option',
      x: 100,
      y: 100,
      width: 512,
      height: 361,
      data: {
        title: '方案 A：融合原型卡片',
        recommended: true,
      },
    }
    const embedded: FlowNode<PrototypeNodeData> = {
      id: 'opt-proto-prototype',
      type: 'prototype',
      parent: 'opt-proto',
      x: 101,
      y: 140,
      width: 510,
      height: 320,
      data: {
        title: '方案 A：融合原型卡片',
        html: sampleHtml,
        viewportWidth: 1280,
        viewportHeight: 800,
      },
    }
    mockDoc.value = { version: 1, nodes: [option, embedded], edges: [] }

    const protoWrapper = mount(PrototypeNode, {
      props: {
        node: embedded,
        data: embedded.data!,
        ports: [],
        selected: false,
        readonly: false,
        updateData: vi.fn(),
      },
    })
    const optionWrapper = mount(OptionNode, {
      props: {
        node: option,
        data: option.data!,
        ports: [],
        selected: false,
        readonly: false,
        updateData: vi.fn(),
      },
    })

    // Embedded prototype sheds its duplicate 36px header and marks flush classes.
    expect(protoWrapper.find('.proto-head').exists()).toBe(false)
    expect(protoWrapper.classes()).toContain('is-embedded')
    expect(protoWrapper.classes()).toContain('is-flush')
    expect(protoWrapper.classes()).toContain('is-flush-bottom')

    // OptionNode hosts the prototype's Tweaks, Interact, and Fullscreen buttons in its single header.
    const protoButtons = optionWrapper.findAll('.option-proto-btn')
    expect(protoButtons).toHaveLength(3)
    expect(protoButtons[2]?.classes()).toContain('option-proto-fullscreen-btn')
    expect(optionWrapper.find('.option-pick').exists()).toBe(true)

    // Clicking Interact in OptionNode switches PrototypeNode into interactive mode and retains Fullscreen + Exit.
    await protoButtons[1]!.trigger('click')
    expect(protoWrapper.classes()).toContain('is-interacting')
    expect(protoWrapper.get('.proto-iframe').classes()).toContain('is-interactive')
    expect(optionWrapper.find('.option-proto-mode-tag').exists()).toBe(true)
    expect(optionWrapper.find('.option-proto-fullscreen-btn').exists()).toBe(true)

    // Clicking Exit Interact in OptionNode exits interactive mode cleanly.
    const exitBtn = optionWrapper.findAll('.option-proto-btn').at(-1)
    await exitBtn!.trigger('click')
    expect(protoWrapper.classes()).not.toContain('is-interacting')
    expect(optionWrapper.find('.option-proto-mode-tag').exists()).toBe(false)

    optionWrapper.unmount()
    protoWrapper.unmount()
  })

  test('keeps non-flush framing for legacy padded embedded prototypes while still removing duplicate header', () => {
    const option: FlowNode<OptionNodeData> = {
      id: 'opt-legacy-proto',
      type: 'option',
      x: 100,
      y: 100,
      width: 512,
      height: 392,
      data: { title: '旧版内嵌原型' },
    }
    const legacyEmbedded: FlowNode<PrototypeNodeData> = {
      id: 'opt-legacy-proto-prototype',
      type: 'prototype',
      parent: 'opt-legacy-proto',
      x: 116,
      y: 140,
      width: 480,
      height: 336,
      data: {
        title: '旧版内嵌原型',
        html: sampleHtml,
        viewportWidth: 1280,
        viewportHeight: 800,
      },
    }
    mockDoc.value = { version: 1, nodes: [option, legacyEmbedded], edges: [] }

    const protoWrapper = mount(PrototypeNode, {
      props: {
        node: legacyEmbedded,
        data: legacyEmbedded.data!,
        ports: [],
        selected: false,
        readonly: false,
        updateData: vi.fn(),
      },
    })

    expect(protoWrapper.find('.proto-head').exists()).toBe(false)
    expect(protoWrapper.classes()).toContain('is-embedded')
    expect(protoWrapper.classes()).not.toContain('is-flush')
    expect(protoWrapper.classes()).not.toContain('is-flush-bottom')
    protoWrapper.unmount()
  })
})

function makeDrawContext(width: number, height: number): FlowDrawContext {
  const wideRe = /[\u2E80-\u9FFF\uAC00-\uD7AF\uF900-\uFAFF\uFE30-\uFE4F\uFF00-\uFFEF]/
  const measure = (value: string, size: number) => {
    let total = 0
    for (const ch of value) total += wideRe.test(ch) ? size : size * 0.55
    return total
  }
  return {
    width,
    height,
    ports: new Map(),
    port: () => '',
    messages: { group: 'Group' } as FlowDrawContext['messages'],
    style: () => ({ fontSize: '13px', fontWeight: '600', color: '#111111' }) as CSSStyleDeclaration,
    color: (value: string) => value,
    escape: (value: string) => value,
    icon: () => '',
    image: () => '',
    text: (value, box, options = {}) => {
      const size = options.size ?? 14
      const lineHeight = options.lineHeight ?? size * 1.5
      const lines: string[] = []
      if (options.nowrap) {
        lines.push(value)
      } else {
        for (const para of value.split('\n')) {
          let cur = ''
          for (const ch of para) {
            if (cur && measure(cur + ch, size) > box.width) {
              lines.push(cur)
              cur = ch
            } else {
              cur += ch
            }
          }
          lines.push(cur)
        }
      }
      const room = Math.max(1, Math.floor((box.height + 0.5) / lineHeight))
      const kept = lines.slice(0, room)
      const spans = kept
        .map(
          (line, i) =>
            `<tspan x="${box.x}" y="${box.y + lineHeight * i + lineHeight / 2}">${line}</tspan>`,
        )
        .join('')
      return `<text data-box-y="${box.y}" data-box-h="${box.height}">${spans}</text>`
    },
  }
}

describe('SVG export draw() alignment for option and prototype nodes', () => {
  test('prototype draw() renders standalone header for group-parented and multi-prototype options, and rounded border-safe fill for flush embedded prototypes', () => {
    const groupProto: FlowNode<PrototypeNodeData> = {
      id: 'proto-in-group',
      type: 'prototype',
      parent: 'grp-1',
      x: 20,
      y: 60,
      width: 480,
      height: 336,
      data: { title: '分组里的独立原型', viewportWidth: 1280, viewportHeight: 800 },
    }
    const multiProtoA: FlowNode<PrototypeNodeData> = {
      id: 'multi-proto-a',
      type: 'prototype',
      parent: 'opt-multi',
      x: 20,
      y: 440,
      width: 480,
      height: 336,
      data: { title: '多原型 A', viewportWidth: 1280, viewportHeight: 800 },
    }
    const multiProtoB: FlowNode<PrototypeNodeData> = {
      id: 'multi-proto-b',
      type: 'prototype',
      parent: 'opt-multi',
      x: 20,
      y: 790,
      width: 480,
      height: 336,
      data: { title: '多原型 B', viewportWidth: 1280, viewportHeight: 800 },
    }
    const chosenOption: FlowNode<OptionNodeData> = {
      id: 'opt-chosen',
      type: 'option',
      x: 600,
      y: 0,
      width: 512,
      height: 361,
      data: { title: '已选方案', chosen: true },
    }
    const flushProto: FlowNode<PrototypeNodeData> = {
      id: 'opt-chosen-prototype',
      type: 'prototype',
      parent: 'opt-chosen',
      x: 601,
      y: 40,
      width: 510,
      height: 320,
      data: { title: '已选方案', viewportWidth: 1280, viewportHeight: 800 },
    }
    const legacyOption: FlowNode<OptionNodeData> = {
      id: 'opt-padded',
      type: 'option',
      x: 1200,
      y: 0,
      width: 512,
      height: 400,
      data: { title: '旧版内边距原型' },
    }
    const paddedProto: FlowNode<PrototypeNodeData> = {
      id: 'opt-padded-prototype',
      type: 'prototype',
      parent: 'opt-padded',
      x: 1216,
      y: 48,
      width: 480,
      height: 336,
      data: { title: '旧版内边距原型', viewportWidth: 1280, viewportHeight: 800 },
    }

    const doc: FlowDocument = {
      version: 1,
      nodes: [
        {
          id: 'grp-1',
          type: 'group',
          x: 0,
          y: 0,
          width: 520,
          height: 420,
          data: { label: '普通分组' },
        },
        groupProto,
        {
          id: 'opt-multi',
          type: 'option',
          x: 0,
          y: 400,
          width: 520,
          height: 740,
          data: { title: '双原型方案' },
        },
        multiProtoA,
        multiProtoB,
        chosenOption,
        flushProto,
        legacyOption,
        paddedProto,
      ],
      edges: [],
    }
    const spec = createPrototypeNode(() => doc)

    // Group-parented prototype must NOT be treated as headerless embedded.
    const groupSvg = spec.draw!(groupProto, makeDrawContext(480, 336))
    expect(groupSvg).toContain('分组里的独立原型')
    expect(groupSvg).toContain('y1="36"')

    // Option with multiple prototypes keeps standalone headers on both.
    const multiSvg = spec.draw!(multiProtoA, makeDrawContext(480, 336))
    expect(multiSvg).toContain('多原型 A')
    expect(multiSvg).toContain('y1="36"')

    // Flush-bottom embedded prototype in a chosen option (2px border) insets by 1px and rounds bottom corners (r=10).
    const flushSvg = spec.draw!(flushProto, makeDrawContext(510, 320))
    expect(flushSvg).toContain(
      '<path d="M1 0 H509 V309 A10 10 0 0 1 499 319 H11 A10 10 0 0 1 1 309 Z"',
    )
    expect(flushSvg).toContain('HTML Prototype · 1280×800')
    expect(flushSvg).not.toContain('y1="36"')

    // Legacy padded embedded prototype renders an inner rounded frame without a duplicate header.
    const paddedSvg = spec.draw!(paddedProto, makeDrawContext(480, 336))
    expect(paddedSvg).toContain('rx="10"')
    expect(paddedSvg).not.toContain('y1="36"')
  })

  test('option draw() sizes note dynamically without 44px cap and matches canvas inline body deduplication', () => {
    const shortNoteOpt: FlowNode<OptionNodeData> = {
      id: 'opt-short-note',
      type: 'option',
      x: 0,
      y: 0,
      width: 360,
      height: 300,
      data: { title: '单行说明方案', note: '简短说明', text: '正文内容' },
    }
    const longNoteOpt: FlowNode<OptionNodeData> = {
      id: 'opt-long-note',
      type: 'option',
      x: 400,
      y: 0,
      width: 360,
      height: 340,
      data: {
        title: '长说明方案',
        note: '第一行说明内容用于验证三行以上备注不会被四十四像素上限提前截断；第二行继续补充不同屏幕宽度与中英文混排条件下的换行计算细节；第三行确认分割线与正文起点会随实际渲染行数动态下移到全部备注之后。',
        text: '正文应该在完整多行备注下方展示',
      },
    }
    const legacyDupOpt: FlowNode<OptionNodeData> = {
      id: 'opt-legacy-dup',
      type: 'option',
      x: 800,
      y: 0,
      width: 360,
      height: 260,
      data: { title: '含旧文本子节点', text: '不应重复绘制的正文' },
    }
    const legacyDupChild: FlowNode = {
      id: 'opt-legacy-dup-text',
      type: 'text',
      parent: 'opt-legacy-dup',
      x: 816,
      y: 40,
      width: 328,
      data: { text: '子节点正文' },
    }
    const droppedStickyOpt: FlowNode<OptionNodeData> = {
      id: 'opt-with-sticky',
      type: 'option',
      x: 1200,
      y: 0,
      width: 360,
      height: 260,
      data: { title: '拖入便签的方案', text: '拖入便签后依然保留的正文' },
    }
    const droppedStickyChild: FlowNode = {
      id: 'sticky-dropped',
      type: 'sticky',
      parent: 'opt-with-sticky',
      x: 1220,
      y: 120,
      width: 140,
      height: 100,
      data: { text: '评审便签' },
    }

    const doc: FlowDocument = {
      version: 1,
      nodes: [
        shortNoteOpt,
        longNoteOpt,
        legacyDupOpt,
        legacyDupChild,
        droppedStickyOpt,
        droppedStickyChild,
      ],
      edges: [],
    }
    const spec = createOptionNode(() => doc)

    // 1-line note places divider tightly at y=65 (38 + 1*19 + 8), not pushed down to y=86.
    const shortSvg = spec.draw!(shortNoteOpt, makeDrawContext(360, 300))
    expect(shortSvg).toContain('y1="65"')
    expect(shortSvg).toContain('正文内容')

    // 3+ line note is NOT truncated at 44px (2 lines) and shifts divider below all rendered lines.
    const longSvg = spec.draw!(longNoteOpt, makeDrawContext(360, 340))
    expect(longSvg).toContain('全部备注之后。')
    const dividerMatch = longSvg.match(/<line[^>]*y1="([0-9.]+)"/)
    expect(dividerMatch).not.toBeNull()
    expect(Number(dividerMatch![1])).toBeGreaterThanOrEqual(110)

    // `<option.id>-text` suppresses inline body drawing in SVG export.
    const dupSvg = spec.draw!(legacyDupOpt, makeDrawContext(360, 260))
    expect(dupSvg).not.toContain('不应重复绘制的正文')
    expect(dupSvg).not.toContain('<line')

    // Non-text dropped child keeps inline body visible in SVG export too.
    const stickySvg = spec.draw!(droppedStickyOpt, makeDrawContext(360, 260))
    expect(stickySvg).toContain('拖入便签后依然保留的正文')
    expect(stickySvg).toContain('<line')
  })
})
