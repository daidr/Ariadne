import type { AskBlock, BlockAnswer, NoticeView, ShowBlock } from '@ariadne/core'
import type { ShownMessage } from '../relays'
import type { ArtifactNoticeGroup } from './artifact-notices'

export type ConversationEntryLike =
  | { id: string; activity: true }
  | { id: string; todo: true }
  | ArtifactNoticeGroup
  | {
      id: string
      at: number
      message: ShownMessage | null
      notice: NoticeView | null
      pending: boolean
    }

export interface KeyLookup {
  has(key: string): boolean
}

export interface ConversationEstimateContext {
  /** Current viewport width in CSS px; falls back to a standard desktop column width. */
  viewportWidth?: number
  /** The adjacent Duo rail supplies the right gutter. */
  flushRight?: boolean
  /** Number of items in the inline todo checklist, when present. */
  todoCount: number
  /** Message IDs that render a `ConversationMarker` above the bubble. */
  markedIds: KeyLookup
  /** Message IDs that show an attached `TurnChanges` button under the reply. */
  changeMessageIds: KeyLookup
  /** IDs currently expanded in `DouCollapse`. */
  openCollapseIds: KeyLookup
}

// Calibrated to DouChatList / ConversationPanel CSS:
// `--dou-chat-list-gap: 30px` sits as top padding inside `.dou-virtual-list__item`.
const ITEM_GAP = 30
const LIST_PADDING = 16
const DEFAULT_VIEWPORT_WIDTH = 640
const MIN_CONTENT_WIDTH = 240
const PART_GAP = 12
const MARKER_HEIGHT = 30
const ACTIVITY_HEIGHT = 46 // 30px top padding + 32px slot - 16px negative margin-top
const COLLAPSED_HEADER_HEIGHT = 34
const SINGLE_LINE_NOTICE_HEIGHT = 22
const USER_LINE_HEIGHT = 22.4 // 14px * 1.6
const USER_BUBBLE_PADDING_Y = 16
const USER_BUBBLE_PADDING_X = 28
export const CONVERSATION_COLUMN_WIDTH = 720
const READING_WIDTH = 40 * 14 // ConversationPanel: 40 times --dou-font-size-md
const MARKDOWN_LINE_HEIGHT = 24.5 // 14px * 1.75
const MARKDOWN_GAP = 13 // ~0.95em at 14px
const CODE_LINE_HEIGHT = 22 // 13px * 1.7
const CODE_BLOCK_CHROME = 28
const IMAGE_PLACEHOLDER_HEIGHT = 140
// Bias multi-line wrapped text estimates slightly conservative (~90%) so residual measurement
// deltas lean positive, allowing iOS positive touch shifts to defer them without breaking momentum.
const TEXT_CONSERVATIVE_SCALE = 0.9

function lineVisualWidth(text: string, start: number, end: number): number {
  let width = 0
  for (let i = start; i < end; i++) {
    const code = text.charCodeAt(i)
    if (code >= 0x2e80) {
      width += 14
    } else if (
      code === 32 ||
      code === 39 ||
      code === 44 ||
      code === 46 ||
      code === 58 ||
      code === 59 ||
      code === 105 ||
      code === 108 ||
      code === 116
    ) {
      width += 5
    } else {
      width += 7.8
    }
  }
  return width
}

function wrappedLines(text: string, start: number, end: number, maxWidth: number): number {
  if (end <= start) return 1
  return Math.max(1, Math.ceil(lineVisualWidth(text, start, end) / maxWidth))
}

function estimatePlainTextHeight(text: string, maxWidth: number, lineHeight: number): number {
  let lines = 0
  let start = 0
  for (let i = 0; i <= text.length; i++) {
    if (i === text.length || text.charCodeAt(i) === 10) {
      lines += wrappedLines(text, start, i, maxWidth)
      start = i + 1
    }
  }
  if (lines <= 1) return lineHeight
  return lineHeight + (lines - 1) * lineHeight * TEXT_CONSERVATIVE_SCALE
}

function estimateMarkdownHeight(text: string, contentWidth: number): number {
  const proseWidth = Math.min(contentWidth, READING_WIDTH)
  let height = 0
  let blocks = 0
  let inCode = false
  let codeLines = 0
  let inList = false
  let inTable = false
  let lineStart = 0

  for (let i = 0; i <= text.length; i++) {
    if (i < text.length && text.charCodeAt(i) !== 10) continue
    const raw = text.slice(lineStart, i)
    lineStart = i + 1
    const trimmed = raw.trim()

    if (trimmed.startsWith('```') || trimmed.startsWith('~~~')) {
      if (inCode) {
        height += CODE_BLOCK_CHROME + Math.max(1, codeLines) * CODE_LINE_HEIGHT
        blocks++
        inCode = false
        codeLines = 0
      } else {
        inCode = true
        codeLines = 0
        inList = false
        inTable = false
      }
      continue
    }

    if (inCode) {
      codeLines++
      continue
    }

    if (!trimmed) {
      inList = false
      inTable = false
      continue
    }

    // Markdown image line: `![alt](src)`
    if (trimmed.startsWith('![') && trimmed.includes('](')) {
      height += IMAGE_PLACEHOLDER_HEIGHT
      blocks++
      inList = false
      inTable = false
      continue
    }

    // Heading: `#` .. `######`
    if (trimmed.startsWith('#') && /^#{1,6}\s/.test(trimmed)) {
      const headingWidth = Math.max(180, proseWidth)
      const lines = wrappedLines(trimmed, 2, trimmed.length, headingWidth)
      height += lines * 22 + (blocks > 0 ? 18 : 0)
      blocks++
      inList = false
      inTable = false
      continue
    }

    // Markdown table row
    if (trimmed.startsWith('|') && trimmed.endsWith('|')) {
      if (!inTable) {
        blocks++
        inTable = true
        inList = false
      }
      // Separator line (`| --- | --- |`) produces no visual row.
      if (!/^\|[\s:|-]+\|$/.test(trimmed)) {
        height += 32
      }
      continue
    }
    inTable = false

    // Bullet or ordered list item
    if (/^(?:[-*+]\s|\d+\.\s)/.test(trimmed)) {
      const listWidth = Math.max(180, proseWidth - 22)
      const lines = wrappedLines(trimmed, 2, trimmed.length, listWidth)
      height += lines * MARKDOWN_LINE_HEIGHT + (inList ? 7 : 0)
      if (!inList) {
        blocks++
        inList = true
      }
      continue
    }
    inList = false

    // Horizontal rule
    if (/^(?:[-*_]\s*){3,}$/.test(trimmed)) {
      height += 16
      blocks++
      continue
    }

    // Regular paragraph or blockquote line
    const quoteIndent = trimmed.startsWith('>') ? 18 : 0
    const lines = wrappedLines(trimmed, 0, trimmed.length, Math.max(180, proseWidth - quoteIndent))
    height += lines * MARKDOWN_LINE_HEIGHT
    blocks++
  }

  // Unclosed code fence (e.g. while streaming or truncated)
  if (inCode) {
    height += CODE_BLOCK_CHROME + Math.max(1, codeLines) * CODE_LINE_HEIGHT
    blocks++
  }

  if (blocks > 1) {
    height += (blocks - 1) * MARKDOWN_GAP
  }
  if (height <= MARKDOWN_LINE_HEIGHT) return height
  return MARKDOWN_LINE_HEIGHT + (height - MARKDOWN_LINE_HEIGHT) * TEXT_CONSERVATIVE_SCALE
}

function estimateShowBlockHeight(block: ShowBlock): number {
  const title = 'title' in block && block.title ? 24 : 0
  switch (block.type) {
    case 'chart':
      return title + 220
    case 'table':
      return title + Math.min(340, 36 + block.rows.length * 32)
    case 'steps':
      return title + Math.max(36, block.items.length * 38)
    case 'thread':
      return 58
    case 'connector':
      return 88
  }
}

function estimateAskBlockHeight(
  block: AskBlock,
  answer: BlockAnswer | null,
  withdrawn: string | null,
  contentWidth: number,
): number {
  const closed = Boolean(answer || withdrawn)
  switch (block.type) {
    case 'choice':
      return closed ? 54 : 64 + block.options.length * 42
    case 'confirm': {
      let height = closed ? 56 : 96
      if (block.description && !withdrawn) {
        // The base height already includes one line of description.
        const width = Math.max(180, contentWidth - (closed ? 120 : 48))
        height += estimatePlainTextHeight(block.description, width, 20) - 20
      }
      if (block.detail && !withdrawn) {
        const lines = Math.min(12, Math.max(1, block.detail.split('\n').length))
        height += CODE_BLOCK_CHROME + lines * CODE_LINE_HEIGHT
      }
      if (!closed && block.allowProjectReference) height += 30
      return height
    }
    case 'form': {
      if (withdrawn) return 60
      if (answer) return 52 + block.fields.length * 24
      const desc = block.description
        ? estimatePlainTextHeight(block.description, Math.max(180, contentWidth - 48), 20)
        : 0
      return 84 + desc + block.fields.length * 54
    }
  }
}

function estimateNoticeHeight(
  notice: NoticeView,
  contentWidth: number,
  openCollapseIds: KeyLookup,
): number {
  if (notice.kind === 'approval') {
    return estimateAskBlockHeight(notice.block, notice.answer, notice.withdrawn, contentWidth)
  }
  if (notice.kind === 'routine') {
    if (!openCollapseIds.has(notice.id)) return COLLAPSED_HEADER_HEIGHT
    return (
      COLLAPSED_HEADER_HEIGHT +
      16 +
      estimatePlainTextHeight(notice.prompt, Math.max(180, contentWidth - 24), 20)
    )
  }
  if (notice.kind === 'woken' || notice.kind === 'routine-change') {
    const text = notice.kind === 'woken' ? notice.note : notice.prompt
    return estimatePlainTextHeight(text, contentWidth, SINGLE_LINE_NOTICE_HEIGHT)
  }
  if (notice.kind === 'recap' || notice.kind === 'turn-changes') {
    return 28
  }
  return SINGLE_LINE_NOTICE_HEIGHT
}

function estimateMessageHeight(
  message: ShownMessage,
  contentWidth: number,
  context: ConversationEstimateContext,
): number {
  const marker = context.markedIds.has(message.id) ? MARKER_HEIGHT : 0

  if (message.kind === 'relay') {
    if (!context.openCollapseIds.has(message.id)) {
      return marker + COLLAPSED_HEADER_HEIGHT
    }
    return (
      marker +
      COLLAPSED_HEADER_HEIGHT +
      16 +
      estimateMarkdownHeight(message.content, Math.max(180, contentWidth - 24))
    )
  }

  const own = message.author === 'user'
  let partsHeight = 0
  let partCount = 0
  const addPart = (size: number) => {
    if (size <= 0) return
    partsHeight += size
    partCount++
  }

  if (message.replyTo) addPart(22)
  if (message.excerpts?.length) {
    const width = Math.max(160, contentWidth * 0.8 - USER_BUBBLE_PADDING_X)
    addPart(
      message.excerpts.reduce(
        (height, e) =>
          height +
          8 +
          estimatePlainTextHeight(e.text, width, USER_LINE_HEIGHT) +
          (e.note ? estimatePlainTextHeight(e.note, width, USER_LINE_HEIGHT) : 0),
        0,
      ),
    )
  }
  if (message.attachments.length) addPart(54)

  if (message.content) {
    if (own) {
      const bubbleWidth = Math.max(160, contentWidth * 0.8 - USER_BUBBLE_PADDING_X)
      addPart(
        USER_BUBBLE_PADDING_Y +
          estimatePlainTextHeight(message.content, bubbleWidth, USER_LINE_HEIGHT),
      )
    } else {
      addPart(estimateMarkdownHeight(message.content, contentWidth))
    }
  }

  if (message.comments.length) {
    addPart(26 + message.comments.length * 42)
  }
  for (const block of message.blocks) {
    addPart(estimateShowBlockHeight(block))
  }
  if (message.ask) {
    addPart(
      estimateAskBlockHeight(
        message.ask.block,
        message.ask.answer,
        message.ask.withdrawn,
        Math.min(contentWidth, READING_WIDTH),
      ),
    )
  }
  if (context.changeMessageIds.has(message.id)) addPart(28)
  if (message.relayedFrom || message.relayedTo.length) addPart(20)

  const innerGap = partCount > 1 ? (partCount - 1) * PART_GAP : 0
  const reactions = message.reactions.length ? 30 : 0
  return marker + Math.max(24, partsHeight + innerGap) + reactions
}

/**
 * Estimate the rendered border-box height (including `.dou-virtual-list__item` top gap)
 * for one unmeasured conversation entry.
 */
export function estimateConversationEntrySize(
  entry: ConversationEntryLike,
  context: ConversationEstimateContext,
): number {
  if ('activity' in entry) return ACTIVITY_HEIGHT
  if ('todo' in entry) {
    return ITEM_GAP + 18 + Math.max(1, context.todoCount) * 26
  }
  const viewportWidth =
    context.viewportWidth && context.viewportWidth > 0
      ? context.viewportWidth
      : DEFAULT_VIEWPORT_WIDTH
  const padding = context.flushRight ? LIST_PADDING : 2 * LIST_PADDING
  const contentWidth = Math.min(
    CONVERSATION_COLUMN_WIDTH,
    Math.max(MIN_CONTENT_WIDTH, viewportWidth - padding),
  )
  const readingWidth = Math.min(READING_WIDTH, contentWidth)

  if ('artifactNotices' in entry) {
    const width = readingWidth - 24
    let height =
      ITEM_GAP +
      12 +
      estimatePlainTextHeight(
        `${entry.title} ${entry.summary}`,
        width - 64,
        SINGLE_LINE_NOTICE_HEIGHT,
      )
    if (context.openCollapseIds.has(entry.id)) {
      for (const notice of entry.artifactNotices) {
        const text = notice.kind === 'artifact-comment' ? notice.body : `\n${notice.summary ?? ''}`
        height += PART_GAP + estimatePlainTextHeight(text, width, SINGLE_LINE_NOTICE_HEIGHT)
      }
    }
    return Math.round(height)
  }
  if (entry.notice) {
    return Math.round(
      ITEM_GAP + estimateNoticeHeight(entry.notice, readingWidth, context.openCollapseIds),
    )
  }
  if (entry.message) {
    return Math.round(ITEM_GAP + estimateMessageHeight(entry.message, contentWidth, context))
  }
  return ITEM_GAP + SINGLE_LINE_NOTICE_HEIGHT
}

export interface ConversationSizeEstimatorOptions<T extends ConversationEntryLike> {
  conversationId: () => string | null
  keyOf: (item: T) => string
  context: () => ConversationEstimateContext
}

/**
 * Memoize the first width-aware estimate per entry key for the active conversation.
 *
 * Keeps unmeasured entries above the viewport at stable offsets when the column width changes
 * (preventing uncompensated scroll jumps when `DouVirtualList` recomputes offsets after a
 * `ResizeObserver` update) and avoids re-scanning Markdown on every measurement tick.
 */
export function createConversationSizeEstimator<T extends ConversationEntryLike>(
  options: ConversationSizeEstimatorOptions<T>,
): (item: T) => number {
  let cachedConversationId: string | null | undefined
  const cache = new Map<string, number>()

  return (item: T) => {
    const id = options.conversationId()
    if (id !== cachedConversationId) {
      cache.clear()
      cachedConversationId = id
    }
    const key = options.keyOf(item)
    const cached = cache.get(key)
    if (cached !== undefined) return cached

    const ctx = options.context()
    const size = estimateConversationEntrySize(item, ctx)
    if (ctx.viewportWidth && ctx.viewportWidth > 0) {
      cache.set(key, size)
    }
    return size
  }
}
