import type { MessageView, NoticeView } from '@ariadne/core'
import { describe, expect, test, vi } from 'vitest'
import {
  CONVERSATION_COLUMN_WIDTH,
  createConversationSizeEstimator,
  estimateConversationEntrySize,
  type ConversationEntryLike,
  type ConversationEstimateContext,
} from './conversation-estimate'

const emptySet = new Set<string>()

function context(over: Partial<ConversationEstimateContext> = {}): ConversationEstimateContext {
  return {
    viewportWidth: 640,
    todoCount: 0,
    markedIds: emptySet,
    changeMessageIds: emptySet,
    openCollapseIds: emptySet,
    ...over,
  }
}

function makeMessage(over: Partial<MessageView> = {}): MessageView {
  return {
    id: 'msg_1',
    conversationId: 'thr_1',
    author: 'thread',
    kind: 'chat',
    content: '',
    blocks: [],
    ask: null,
    attachments: [],
    mentions: [],
    comments: [],
    cites: [],
    relayedTo: [],
    replyTo: null,
    reactions: [],
    createdAt: 1_000,
    editedAt: null,
    editReason: null,
    originalContent: null,
    editedSinceRead: false,
    ...over,
  }
}

function messageEntry(message: MessageView): ConversationEntryLike {
  return {
    id: message.id,
    at: message.createdAt,
    message,
    notice: null,
    pending: false,
  }
}

function noticeEntry(notice: NoticeView): ConversationEntryLike {
  return {
    id: notice.id,
    at: notice.createdAt,
    message: null,
    notice,
    pending: false,
  }
}

describe('estimateConversationEntrySize', () => {
  test('accounts for the 16px of message width recovered next to the Duo rail', () => {
    const reply = messageEntry(makeMessage({ content: '字'.repeat(26) }))
    const normal = estimateConversationEntrySize(reply, context({ viewportWidth: 382 }))
    const flush = estimateConversationEntrySize(
      reply,
      context({ viewportWidth: 382, flushRight: true }),
    )
    expect(flush).toBeLessThan(normal)
    expect(flush).toBe(estimateConversationEntrySize(reply, context({ viewportWidth: 398 })))
  })

  test('estimates short notices, short user bubbles, and collapsed relays below the old 120px default', () => {
    const notice = noticeEntry({
      id: 'ntc_1',
      conversationId: 'thr_1',
      createdAt: 1_000,
      kind: 'plan-changed',
      reason: '更新步骤',
      added: 0,
      revert: false,
    } as NoticeView)
    const user = messageEntry(
      makeMessage({
        id: 'msg_user',
        author: 'user',
        content: '认可，等 douui 修复发布',
      }),
    )
    const relay = messageEntry(
      makeMessage({
        id: 'msg_relay',
        kind: 'relay',
        content: '很长的转述内容\n'.repeat(20),
      }),
    )

    expect(estimateConversationEntrySize(notice, context())).toBeLessThan(70)
    expect(estimateConversationEntrySize(user, context())).toBeLessThan(85)
    expect(estimateConversationEntrySize(relay, context())).toBeLessThan(80)
    // Expanding the relay includes its markdown body.
    expect(
      estimateConversationEntrySize(relay, context({ openCollapseIds: new Set(['msg_relay']) })),
    ).toBeGreaterThan(250)
  })

  test('scales up for long markdown replies with headings, lists, and code blocks, and adapts to viewport width', () => {
    const reply = messageEntry(
      makeMessage({
        id: 'msg_long',
        content: [
          '## 根因分析',
          '',
          '1. 在 iOS Safari 上向上惯性滚动时，顶部插入历史消息会改变滚动总高度，导致旧逻辑触发偏移跳变。',
          '2. 当估算高度远大于短消息真实高度时，测量修正产生负差值，会中断原生惯性。',
          '',
          '```ts',
          'export function absorb(el: HTMLElement, delta: number) {',
          '  el.scrollBy({ top: delta, behavior: "instant" })',
          '}',
          '```',
          '',
          '另外我们保留时间标记稳定，避免旧消息上的时间分隔条来回闪动。',
        ].join('\n'),
      }),
    )

    const desktop = estimateConversationEntrySize(reply, context({ viewportWidth: 760 }))
    const mobile = estimateConversationEntrySize(reply, context({ viewportWidth: 390 }))
    expect(desktop).toBeGreaterThan(240)
    expect(mobile).toBeGreaterThan(desktop)
  })

  test('shares the reading width across markdown, reminders and approval descriptions', () => {
    const text = '字'.repeat(100)
    const wide = context({ viewportWidth: 1200 })
    const capped = context({ viewportWidth: 40 * 14 + 2 * 16 }) // 40em plus gutters
    const mobile = context({ viewportWidth: 390 })

    const base = { id: 'ntc_1', conversationId: 'thr_1', createdAt: 1000 }
    const approval = {
      block: {
        type: 'confirm',
        title: '发布？',
        description: text,
        tone: 'neutral',
        detail: null,
        approveText: null,
        denyText: null,
      },
      answer: null,
      withdrawn: null,
    } as const
    for (const entry of [
      ...[text, `- ${text}`, `1. ${text}`, `> ${text}`, `# ${text}`].map((content) =>
        messageEntry(makeMessage({ content })),
      ),
      noticeEntry({ ...base, kind: 'woken', how: 'due', note: text }),
      noticeEntry({ ...base, kind: 'routine-change', action: 'added', prompt: text }),
      noticeEntry({ ...base, kind: 'routine', routineId: 'r1', dueAt: 1000, prompt: text }),
      noticeEntry({ ...base, kind: 'approval', ...approval }),
      messageEntry(makeMessage({ ask: { attentionId: base.id, ...approval } })),
    ]) {
      const height = (ctx: ConversationEstimateContext) =>
        estimateConversationEntrySize(entry, {
          ...ctx,
          openCollapseIds: new Set([base.id]),
        })
      expect(height(wide)).toBe(height(capped))
      expect(height(mobile)).toBeGreaterThan(height(capped))
    }
  })

  test('keeps the wider column for user bubbles but stops expanding with the pane', () => {
    const user = messageEntry(makeMessage({ content: '字'.repeat(200), author: 'user' }))
    const height = (viewportWidth: number, flushRight = false) =>
      estimateConversationEntrySize(user, context({ viewportWidth, flushRight }))
    expect(height(1680)).toBe(height(CONVERSATION_COLUMN_WIDTH + 32))
    expect(height(1680)).toBe(height(CONVERSATION_COLUMN_WIDTH + 16, true))
    expect(height(1680)).toBeLessThan(height(40 * 14 + 32))
  })

  test('accounts for markers, structured blocks, ask blocks, attachments, changes, reactions, todo, and activity', () => {
    const base = makeMessage({ id: 'msg_rich', content: '请确认以下图表与步骤。' })
    const plain = estimateConversationEntrySize(messageEntry(base), context())

    const withExtras = makeMessage({
      ...base,
      replyTo: { messageId: 'msg_0', author: 'user', text: '上一条消息' },
      attachments: [
        {
          fileId: 'fil_1',
          name: 'shot.png',
          mime: 'image/png',
          size: 1024,
        },
      ],
      blocks: [
        {
          type: 'chart',
          title: '趋势',
          kind: 'line',
          x: 'day',
          y: ['v'],
          labels: { v: '值' },
          rows: [{ day: '1', v: 10 }],
          stacked: false,
          horizontal: false,
        },
      ],
      ask: {
        attentionId: 'att_1',
        block: {
          type: 'choice',
          question: '选择方案',
          options: [
            { label: '方案 A', consequence: '顺滑优先' },
            { label: '方案 B', consequence: '精准优先' },
          ],
          recommended: 0,
        },
        answer: null,
        withdrawn: null,
      },
      reactions: [{ emoji: '👍', by: 'user' }],
    })

    const rich = estimateConversationEntrySize(
      messageEntry(withExtras),
      context({
        markedIds: new Set(['msg_rich']),
        changeMessageIds: new Set(['msg_rich']),
      }),
    )
    expect(rich - plain).toBeGreaterThan(400)

    expect(
      estimateConversationEntrySize({ id: 'conversation-activity', activity: true }, context()),
    ).toBe(46)
    expect(
      estimateConversationEntrySize({ id: 'todo:thr_1', todo: true }, context({ todoCount: 4 })),
    ).toBeGreaterThan(120)
  })
})

describe('createConversationSizeEstimator', () => {
  test('memoizes first valid width estimate per key, ignores unmounted/hidden widths, estimates new keys at current width, and resets on conversation change', () => {
    const longBody = '这是一段用于触发窄屏折行高度差异的长文本内容。'.repeat(12)
    const existing = messageEntry(makeMessage({ id: 'msg_existing', content: longBody }))
    const prepended = messageEntry(makeMessage({ id: 'msg_older', content: longBody }))

    let conversationId: string | null = 'crd_1'
    let viewportWidth: number | undefined
    const readContext = vi.fn(() => context({ viewportWidth }))
    const estimate = createConversationSizeEstimator({
      conversationId: () => conversationId,
      keyOf: (item) => item.id,
      context: readContext,
    })

    // Before mount (undefined) and while hidden (0), fallback estimates are not cached.
    const preMount = estimate(existing)
    viewportWidth = 0
    const hidden = estimate(existing)
    expect(preMount).toBe(hidden)
    expect(readContext).toHaveBeenCalledTimes(2)

    // First real width (390px) computes a taller narrow-screen estimate and caches it.
    viewportWidth = 390
    const narrow = estimate(existing)
    expect(narrow).toBeGreaterThan(preMount)
    expect(readContext).toHaveBeenCalledTimes(3)

    // Column resize (760px) or hiding (0) keeps the cached estimate in O(1) without reading context.
    viewportWidth = 760
    expect(estimate(existing)).toBe(narrow)
    viewportWidth = 0
    expect(estimate(existing)).toBe(narrow)
    expect(readContext).toHaveBeenCalledTimes(3)

    // Newly prepended entries use the current live width (760px) and cache it.
    viewportWidth = 760
    const wide = estimate(prepended)
    expect(wide).toBeLessThan(narrow)
    expect(readContext).toHaveBeenCalledTimes(4)
    viewportWidth = 390
    expect(estimate(prepended)).toBe(wide)
    expect(readContext).toHaveBeenCalledTimes(4)

    // Switching conversations clears the cache and re-estimates at the current width.
    conversationId = 'thr_2'
    viewportWidth = 760
    expect(estimate(existing)).toBe(wide)
    expect(readContext).toHaveBeenCalledTimes(5)
  })
})
