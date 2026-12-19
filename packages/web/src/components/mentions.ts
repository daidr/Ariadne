import { fileIconOf, MessageIcon } from '@dou-ui/icons'
import type { ChatInputOption } from 'dou-ui'
import { computed, ref, watch, type Ref } from 'vue'
import { api, type MentionInput } from '../api'
import { kindIcon } from '../artifacts/kinds'
import { t } from '../i18n'
import { state } from '../store'

/** The `@…` being typed just before the caret: what follows the `@`, or `null`. */
export function mentionQuery(text: string, caret: number): string | null {
  const match = /(?:^|\s)@(\S*)$/.exec(text.slice(0, caret))
  return match ? match[1]! : null
}

/** A title as it is typed after `@`: one word, so the text still reads as written. */
export const handleOf = (title: string) => title.replace(/\s+/g, '') || title

/**
 * What the input offers after `@`: the project's threads and artifacts, and the files the
 * conversation can read, asked for as the user types. What was picked and is still in the
 * text goes with the message.
 */
export function useMentions(
  draft: Ref<string>,
  caret: () => number,
  conversationId: () => string | null,
  /** What was picked so far; kept elsewhere when the input outlives this component. */
  picked: Map<string, MentionInput> = new Map(),
) {
  const files = ref<string[]>([])

  // One word per thread or artifact; a title used twice gets a short tail of its id.
  const entries = computed(() => {
    const used = new Set<string>()
    const unique = (title: string, id: string) => {
      let value = handleOf(title)
      if (used.has(value)) value = `${value}~${id.slice(-4)}`
      used.add(value)
      return value
    }
    const self = conversationId()
    const named = [
      ...(state.detail?.threads ?? [])
        // Archived threads are out of the way here too; the thread list still has them.
        .filter((thread) => thread.id !== self && !thread.archived)
        .map((thread) => ({
          option: {
            value: unique(thread.title, thread.id),
            label: thread.title,
            description: t('mention.thread'),
            icon: MessageIcon,
          },
          mention: { kind: 'thread' as const, id: thread.id },
        })),
      ...state.artifacts.map((artifact) => ({
        option: {
          value: unique(artifact.title, artifact.id),
          label: artifact.title,
          description: t('mention.artifact'),
          icon: kindIcon[artifact.kind],
        },
        mention: { kind: 'artifact' as const, id: artifact.id },
      })),
    ]
    // DouChatInput inserts the value verbatim. Keep both tokens usable in one message.
    const paths = files.value.map((path) => {
      let value = path
      while (used.has(value)) value = './' + value
      used.add(value)
      const slash = path.lastIndexOf('/')
      return {
        option: {
          value,
          label: path.slice(slash + 1),
          ...(slash > 0 ? { description: path.slice(0, slash) } : {}),
          icon: fileIconOf(path.split('.').at(-1) ?? ''),
        },
        mention: { kind: 'file' as const, path },
      }
    })
    return [...named, ...paths]
  })
  const options = computed<ChatInputOption[]>(() => entries.value.map((item) => item.option))

  // Files are asked for as the query changes, a moment after typing stops.
  watch(
    [
      () => mentionQuery(draft.value, caret()),
      () => state.detail?.project.id,
      conversationId,
    ] as const,
    ([query, projectId, id], _, onCleanup) => {
      if (query == null || !projectId || !id) return
      let current = true
      const timer = setTimeout(async () => {
        try {
          const { files: found } = await api.mentionFiles(projectId, id, query)
          if (current) files.value = found
        } catch {
          if (current) files.value = []
        }
      }, 150)
      onCleanup(() => {
        current = false
        clearTimeout(timer)
      })
    },
  )

  function pick(option: ChatInputOption) {
    const item = entries.value.find((entry) => entry.option.value === option.value)
    if (item) picked.set(option.value, item.mention)
  }

  /** The picked mentions still in `text`, once each. */
  function inText(text: string): MentionInput[] {
    return [...picked.entries()]
      .filter(([value]) =>
        new RegExp(`(?:^|\\s)@${escape(value)}(?=$|[\\s,.;:!?，。；：！？、])`).test(text),
      )
      .map(([, mention]) => mention)
  }

  function reset() {
    const previous = new Map(picked)
    picked.clear()
    return () => previous.forEach((mention, key) => picked.set(key, mention))
  }

  return { options, pick, inText, reset }
}

const escape = (text: string) => text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
