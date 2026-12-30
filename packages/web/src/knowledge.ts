import { ref, shallowRef } from 'vue'
import type { api } from './api'
import { t } from './i18n'

export const knowledgeOpen = ref(false)
export const knowledgeVersion = shallowRef<{ id: string; version: number } | null>(null)
export type Entry = Awaited<ReturnType<typeof api.listKnowledge>>['items'][number]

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
const sources = ['pr', 'issue', 'artifact', 'note', 'memory', 'decision', 'instruction'] as const
export function sourceName(key: string) {
  const source = sources.find((value) => value === key)
  return source ? t(`knowledge.${source}`) : key
}

export function knowledgeTree(
  items: readonly Pick<Entry, 'id' | 'topic' | 'title'>[],
  label: string,
) {
  const groups = new Map<string, { id: string; label: string }[]>()
  for (const item of items) {
    const rows = groups.get(item.topic) ?? []
    rows.push({ id: item.id, label: item.title })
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
