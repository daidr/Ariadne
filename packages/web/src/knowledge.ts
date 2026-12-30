import { ref, shallowRef } from 'vue'
import type { api } from './api'
import { t } from './i18n'

export const knowledgeOpen = ref(false)
export const knowledgeVersion = shallowRef<{
  id: string
  version?: number
  commentThread?: string
} | null>(null)
export type Entry = Awaited<ReturnType<typeof api.listKnowledge>>['items'][number]

// Comments live on the current artifact even when the quoted version is old.
export function knowledgeArtifactTarget(
  e: Pick<Entry['evidence'][number], 'source' | 'sourceId' | 'version' | 'conversation'>,
) {
  return e.source === 'comment'
    ? { id: e.sourceId, commentThread: e.conversation }
    : { id: e.sourceId, version: e.version }
}

const topics = [
  'design',
  'delivery',
  'collaboration',
  'engineering',
  'preference',
  'other',
] as const
export function topicName(key: string) {
  const topic = topics.find((value) => value === key)
  return topic ? t(`knowledge.${topic}`) : key
}
const sources = [
  'pr',
  'issue',
  'artifact',
  'note',
  'memory',
  'decision',
  'instruction',
  'message',
  'coordinator',
  'user',
  'thread',
  'answer',
  'review',
  'comment',
] as const
export function sourceName(key: string) {
  const source = sources.find((value) => value === key)
  return source ? t(`knowledge.${source}`) : key
}

// The same issue or PR can be linked separately by more than one project.
export function entryKey(item: Pick<Entry, 'projectId' | 'id'>) {
  return `${item.projectId}/${item.id}`
}

export function knowledgeTree(
  items: readonly Pick<Entry, 'projectId' | 'id' | 'topic' | 'title'>[],
  label: string,
) {
  const groups = new Map<string, { id: string; label: string }[]>()
  for (const item of items) {
    const rows = groups.get(item.topic) ?? []
    const title = Array.from(item.title)
    const nodeLabel = title.length > 18 ? title.slice(0, 18).join('') + '…' : item.title
    rows.push({ id: entryKey(item), label: nodeLabel })
    groups.set(item.topic, rows)
  }
  return {
    id: 'library',
    label,
    children: Array.from(groups, ([topic, children]) => ({
      id: `topic:${topic}`,
      label: topicName(topic),
      children,
    })),
  }
}
