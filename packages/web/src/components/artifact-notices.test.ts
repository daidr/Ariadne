import type { NoticeView } from '@ariadne/core'
import { expect, test } from 'vitest'
import { groupArtifactNotices } from './artifact-notices'

const common = { id: 'n1', conversationId: 'thr', createdAt: 1, artifactId: 'art', title: '交互稿' }
const feedback: NoticeView = {
  ...common,
  kind: 'artifact-feedback',
  round: 1,
  done: true,
  summary: '已处理',
  items: [
    {
      kind: 'answer',
      answers: [
        { id: 'a', question: 'A', values: [] },
        { id: 'b', question: 'B', values: [] },
      ],
    },
    {
      kind: 'tweak',
      tweaks: [
        { nodeId: 'a', title: 'A', changes: [] },
        { nodeId: 'b', title: 'B', changes: [] },
      ],
    },
    { kind: 'edit', diff: '' },
  ],
}
const reply: NoticeView = {
  ...common,
  id: 'n2',
  kind: 'artifact-comment',
  action: 'reply',
  by: 'thr',
  body: '回复',
}
const entry = (notice: NoticeView) => ({ id: notice.id, notice })

test('keeps separate artifacts, messages, checklist, pending feedback and other comments as boundaries', () => {
  for (const separator of [
    { id: 'message', notice: null },
    { id: 'todo', todo: true },
    entry({ ...reply, id: 'other', artifactId: 'other' }),
    entry({ ...feedback, id: 'pending', done: false }),
    entry({ ...reply, id: 'user', by: 'user' }),
    entry({ ...reply, id: 'new', action: 'create' }),
    entry({ ...common, id: 'edit', kind: 'artifact-edited', version: 2 }),
  ]) {
    const rows = [entry(feedback), separator, entry(reply)]
    expect(groupArtifactNotices(rows)).toEqual(rows)
  }
})

test('counts changes within rounds, groups by ID after renames and omits absent kinds', () => {
  const next = { ...feedback, id: 'next', round: 2, title: '新版' }
  const more = { ...reply, id: 'more' }
  expect(
    groupArtifactNotices([
      entry(feedback),
      entry(next),
      { id: 'message' },
      entry(reply),
      entry(more),
    ]),
  ).toMatchObject([
    { id: 'n1', title: '新版', artifactNotices: [feedback, next], summary: '已处理 10 处改动' },
    { id: 'message' },
    { id: 'n2', artifactNotices: [reply, more], summary: '已回复 2 条评论' },
  ])
})
