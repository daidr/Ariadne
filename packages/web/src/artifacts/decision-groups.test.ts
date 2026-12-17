import type { FlowDocument } from '@dou-ui/flow'
import { describe, expect, test } from 'vitest'
import {
  areNodesOutsideViewport,
  optionGroupId,
  optionPickMode,
  summarizeDecisionGroups,
} from './decision-groups'

function sampleBoard(): FlowDocument {
  return {
    version: 1,
    nodes: [
      {
        id: 'grp-r1',
        type: 'group',
        x: 0,
        y: 0,
        width: 800,
        height: 300,
        data: { label: 'Round 1', round: 1, pick: 'one', confirmed: true },
      },
      {
        id: 'opt-r1-a',
        type: 'option',
        parent: 'grp-r1',
        x: 20,
        y: 50,
        width: 300,
        height: 200,
        data: { title: 'R1 A', group: 'grp-r1', chosen: true },
      },
      {
        id: 'grp-layout',
        type: 'group',
        x: 0,
        y: 360,
        width: 800,
        height: 300,
        data: { label: 'Layout', round: 2, pick: 'one' },
      },
      {
        id: 'opt-l1',
        type: 'option',
        parent: 'grp-layout',
        x: 20,
        y: 410,
        width: 300,
        height: 200,
        data: { title: 'Sidebar', group: 'grp-layout', recommended: true },
      },
      {
        id: 'opt-l2',
        type: 'option',
        parent: 'grp-layout',
        x: 360,
        y: 410,
        width: 300,
        height: 200,
        data: { title: 'Topbar', group: 'grp-layout' },
      },
      {
        id: 'grp-tags',
        type: 'group',
        x: 0,
        y: 720,
        width: 800,
        height: 300,
        data: { label: 'Features', round: 2, pick: 'many' },
      },
      {
        id: 'opt-t1',
        type: 'option',
        parent: 'grp-tags',
        x: 20,
        y: 770,
        width: 300,
        height: 200,
        data: { title: 'Search', group: 'grp-tags', recommended: true },
      },
      {
        id: 'opt-t2',
        type: 'option',
        parent: 'grp-tags',
        x: 360,
        y: 770,
        width: 300,
        height: 200,
        data: { title: 'Export', group: 'grp-tags', recommended: true },
      },
      {
        id: 'grp-open',
        type: 'group',
        x: 0,
        y: 1080,
        width: 800,
        height: 300,
        data: { label: 'Naming', round: 2, pick: 'one' },
      },
      {
        id: 'opt-n1',
        type: 'option',
        parent: 'grp-open',
        x: 20,
        y: 1130,
        width: 300,
        height: 200,
        data: { title: 'Alpha', group: 'grp-open' },
      },
    ],
    edges: [],
  }
}

describe('decision-groups helpers', () => {
  test('resolves group id and inherits pick mode from group', () => {
    const doc = sampleBoard()
    const byId = new Map(doc.nodes.map((n) => [n.id, n]))
    expect(optionGroupId(byId.get('opt-l1')!, byId)).toBe('grp-layout')
    expect(optionPickMode(byId.get('opt-l1')!, byId)).toBe('one')
    expect(optionPickMode(byId.get('opt-t1')!, byId)).toBe('many')
  })

  test('recommendations are hints, not answers, even when the last pick is cleared', () => {
    const doc = sampleBoard()
    const before = new Map(structuredClone(doc.nodes).map((node) => [node.id, node]))
    const summary = () => summarizeDecisionGroups(doc, before)
    expect(summary()).toEqual({
      totalGroups: 3,
      pickedGroups: 0,
      hasActiveDecisionGroups: true,
      selectedOptionIds: ['opt-r1-a'],
      choicesChanged: false,
      editsChanged: false,
    })
    const layout = doc.nodes.find((n) => n.id === 'opt-l2')!
    layout.data = { ...layout.data, chosen: true }
    expect(summary()).toMatchObject({ pickedGroups: 1, choicesChanged: true, editsChanged: false })
    layout.data = { ...layout.data, chosen: undefined }
    expect(summary()).toMatchObject({ pickedGroups: 0, choicesChanged: false, editsChanged: false })
  })

  test('compares multi-select IDs, not counts; clearing an already submitted choice is a change', () => {
    const doc = sampleBoard()
    const first = doc.nodes.find((n) => n.id === 'opt-t1')!
    const second = doc.nodes.find((n) => n.id === 'opt-t2')!
    first.data = { ...first.data, chosen: true }
    const before = new Map(structuredClone(doc.nodes).map((node) => [node.id, node]))
    const summary = () => summarizeDecisionGroups(doc, before)
    expect(summary()).toMatchObject({ pickedGroups: 1, choicesChanged: false })
    first.data = { ...first.data, chosen: undefined }
    expect(summary()).toMatchObject({ pickedGroups: 0, choicesChanged: true })
    second.data = { ...second.data, chosen: true }
    expect(summary()).toMatchObject({ pickedGroups: 1, choicesChanged: true })
    first.data = { ...first.data, chosen: true }
    expect(summary()).toMatchObject({ pickedGroups: 1, choicesChanged: true })
    expect(first.data?.chosen).toBe(true)
    expect(second.data?.chosen).toBe(true)
  })

  test('comment pins and layout changes are not edits; added and undone marks are compared', () => {
    const doc = sampleBoard()
    const before = new Map(structuredClone(doc.nodes).map((node) => [node.id, node]))
    const summary = () => summarizeDecisionGroups(doc, before)
    Object.assign(doc.nodes[0]!, { x: 90, commentPins: { note: { x: 0, y: 1 } } })
    expect(summary()).toMatchObject({ choicesChanged: false, editsChanged: false })
    doc.nodes.push({ id: 'mark', type: 'sticky', x: 0, y: 0, data: { text: 'Question' } })
    expect(summary()).toMatchObject({ choicesChanged: false, editsChanged: true })
    doc.nodes.pop()
    expect(summary().editsChanged).toBe(false)
  })

  test('uses the current defaults and includes persisted keys without a definition', () => {
    const doc = sampleBoard()
    const data = {
      tweaks: [
        { key: 'gap', kind: 'range', default: 12 },
        { key: 'dense', kind: 'boolean', default: false },
      ],
      tweakValues: {} as Record<string, unknown>,
    }
    doc.nodes.push({ id: 'preview', type: 'prototype', x: 0, y: 0, data })
    const before = new Map(structuredClone(doc.nodes).map((node) => [node.id, node]))
    data.tweaks[0]!.default = 24
    data.tweakValues = { gap: 24, dense: false }
    expect(summarizeDecisionGroups(doc, before).editsChanged).toBe(false)
    data.tweakValues = { gap: 12, dense: false }
    expect(summarizeDecisionGroups(doc, before).editsChanged).toBe(true)
    data.tweakValues = { extra: 'new' }
    expect(summarizeDecisionGroups(doc, before).editsChanged).toBe(true)
  })

  test('a previously cleared option stored as {} is not a new answer after reloading', () => {
    const doc = sampleBoard()
    const option = doc.nodes.find((node) => node.id === 'opt-l1')!
    option.data = { ...option.data, chosen: {} }
    const before = new Map(structuredClone(doc.nodes).map((node) => [node.id, node]))
    option.data = { ...option.data, chosen: false }
    expect(summarizeDecisionGroups(doc, before)).toMatchObject({
      pickedGroups: 0,
      choicesChanged: false,
    })
    option.data = { ...option.data, chosen: {} }
    expect(summarizeDecisionGroups(doc, before).pickedGroups).toBe(0)
  })

  test('detects when newly added nodes fall outside the current viewport', () => {
    const doc = sampleBoard()
    const grpOpen = doc.nodes.find((n) => n.id === 'grp-open')!
    const grpR1 = doc.nodes.find((n) => n.id === 'grp-r1')!
    const viewport = { x: 0, y: 0, zoom: 1 }
    const canvas = { width: 900, height: 600 }

    expect(areNodesOutsideViewport([grpR1], viewport, canvas)).toBe(false)
    expect(areNodesOutsideViewport([grpOpen], viewport, canvas)).toBe(true)
  })
})
