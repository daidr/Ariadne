import type { ArtifactFeedbackItem, NoticeView } from '@ariadne/core'
import { t } from '../i18n'

type ArtifactUpdate = Extract<NoticeView, { kind: 'artifact-feedback' | 'artifact-comment' }>

export interface ArtifactNoticeGroup {
  id: string
  artifactId: string
  artifactNotices: ArtifactUpdate[]
  title: string
  summary: string
}

export function feedbackCount(items: ArtifactFeedbackItem[]): number {
  return items.reduce((n, item) => {
    if (item.kind === 'board') return n + item.changes.length
    if (item.kind === 'answer') return n + Math.max(1, item.answers.length)
    if (item.kind === 'tweak') return n + Math.max(1, item.tweaks.length)
    return n + 1
  }, 0)
}

function summary(notices: ArtifactUpdate[]): string {
  let changes = 0
  let replies = 0
  for (const notice of notices) {
    if (notice.kind === 'artifact-feedback') changes += feedbackCount(notice.items)
    else replies++
  }
  const parts: string[] = []
  if (replies < notices.length) parts.push(t('notice.changesHandled', { count: changes }))
  if (replies) parts.push(t('notice.commentsReplied', { count: replies }))
  return parts.join(' · ')
}

function updateOf(entry: { notice?: NoticeView | null }): ArtifactUpdate | undefined {
  const notice = entry.notice
  if (notice?.kind === 'artifact-feedback' && notice.done && !notice.withdrawn) return notice
  if (notice?.kind === 'artifact-comment' && notice.action === 'reply' && notice.by !== 'user')
    return notice
}

/** Group only adjacent results in the final display order, after drafts and the checklist. */
export function groupArtifactNotices<T extends { id: string; notice?: NoticeView | null }>(
  entries: readonly T[],
): (T | ArtifactNoticeGroup)[] {
  const rows: (T | ArtifactNoticeGroup)[] = []
  for (let i = 0; i < entries.length; i++) {
    const entry = entries[i]!
    const first = updateOf(entry)
    if (!first) {
      rows.push(entry)
      continue
    }
    const notices = [first]
    while (i + 1 < entries.length) {
      const next = updateOf(entries[i + 1]!)
      if (!next || next.artifactId !== first.artifactId) break
      notices.push(next)
      i++
    }
    // Keep the first row's key as further results arrive or older messages are prepended.
    rows.push(
      notices.length === 1
        ? entry
        : {
            id: entry.id,
            artifactId: first.artifactId,
            artifactNotices: notices,
            title: notices.at(-1)!.title,
            summary: summary(notices),
          },
    )
  }
  return rows
}
