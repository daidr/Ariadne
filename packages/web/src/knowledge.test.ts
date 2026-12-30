import { describe, expect, it } from 'vitest'
import { knowledgeTree } from './knowledge'

describe('personal knowledge map', () => {
  it('keeps source order within topics and stable identities for equal titles', () => {
    const data = [
      { id: 'artifact:a', topic: 'Typography', title: 'Heading' },
      { id: 'pr:b', topic: 'Release', title: 'Publish' },
      { id: 'artifact:c', topic: 'Typography', title: 'Heading' },
    ]
    const tree = knowledgeTree(data, 'Library')
    expect(tree.children.map((group) => group.label)).toEqual(['Typography', 'Release'])
    expect(tree.children[0]?.children.map((node) => node.id)).toEqual(['artifact:a', 'artifact:c'])
    const filtered = knowledgeTree(data.slice(2), 'Library')
    expect(filtered.children[0]?.id).toBe(tree.children[0]?.id)
    expect(filtered.children[0]?.children).toEqual([{ id: 'artifact:c', label: 'Heading' }])
  })
  it('does not retain empty branches or other query results', () => {
    expect(knowledgeTree([], 'Empty')).toEqual({ id: 'library', label: 'Empty', children: [] })
  })
})
