<script setup lang="ts">
import {
  DouAlert,
  DouButton,
  DouChatInput,
  DouChatPlan,
  DouChatMessage,
  DouCollapse,
  DouCollapseItem,
  DouDropdown,
  DouDropdownItem,
  DouDropdownRadioGroup,
  DouDropdownSub,
  DouEmpty,
  DouInput,
  DouLink,
  DouPopover,
  DouText,
  type ChatInputOption,
  type ChatMessageProps,
} from 'dou-ui'
import type {
  ChangeTotals,
  ImageNote,
  MessageExcerpt,
  MessageView,
  NoticeView,
  ReplyDraft,
  ReplyDraftBlock,
} from '@ariadne/core'
import {
  CheckCircleIcon,
  ChevronDownIcon,
  CpuIcon,
  ListTreeIcon,
  MessagePlusIcon,
  MoreHorizontalIcon,
  PaperclipIcon,
  GlobeIcon,
  PauseIcon,
  PlayIcon,
  RotateCcwIcon,
  RotateCwIcon,
  ScanSearchIcon,
} from '@dou-ui/icons'
import {
  computed,
  defineComponent,
  inject,
  nextTick,
  onBeforeUnmount,
  provide,
  ref,
  useTemplateRef,
  watch,
  watchEffect,
  type PropType,
  type SlotsType,
  type VNodeChild,
} from 'vue'
import { openSettingsKey } from '../open-settings'
import { api, type Effort } from '../api'
import { effortsOf, effortWithin } from '../effort'
import { openFilePreview } from '../files/preview'
import { relayIdOf, shownAs, type ShownMessage } from '../relays'
import RelayLinks from './RelayLinks.vue'
import MessageQuote from './MessageQuote.vue'
import ExcerptAttachments from './ExcerptAttachments.vue'
import { useBrowser } from '../browser/live'
import BrowserAttachments from '../browser/BrowserAttachments.vue'
import ExcerptEditor from './ExcerptEditor.vue'
import { excerptTarget, revealExcerpt, sourceChanged } from './message-excerpts'
import { commonEmojis, shownReactions } from './reactions'
import { clockText, t, tm } from '../i18n'
import { placeTodo, todoPlan } from './todo'
import DelegationTodo from './DelegationTodo.vue'
import ImageLightbox from './ImageLightbox.vue'
import { type Draft, isInlineImage, shownAttachments, useAttachments } from './attachments'
import {
  composerFor,
  coordinatorComposerFor,
  emptyConversation,
  loadEarlier,
  openMain,
  openView as openFrom,
  type OpenedView,
  openThreadFrom,
  react,
  renderKeyOf,
  retryTurn,
  sendMessage,
  showWorkspace,
  state,
  reopenThread,
  resumeThread,
  removeThreadReference,
  keepThreadReference,
  setThreadModel,
  stopTurn,
  threadsById,
  undoMerge,
  undoNotice,
} from '../store'
import { offerNotifications } from '../notify'
import ContextUsage from './ContextUsage.vue'
import ReviewNotice from '../review/ReviewNotice.vue'
import { useSkills } from '../review/skills'
import LineComments from './LineComments.vue'
import ConversationActivity from './ConversationActivity.vue'
import ConversationLog from './ConversationLog.vue'
import { askDraftsKey, type AskDraft } from '../blocks/ask-drafts'
import ConversationBar from './ConversationBar.vue'
import ConversationStatusBar from './ConversationStatusBar.vue'
import ConversationMarker from './ConversationMarker.vue'
import { CONVERSATION_COLUMN_WIDTH, createConversationSizeEstimator } from './conversation-estimate'
import { stableMessageTimes, type MessageTimesSnapshot } from './conversation-timeline'
import { useCoordinatorUnread } from './coordinator-unread'
import { hasOpenBranch } from '../review/merge-offered'
import TurnChanges from './TurnChanges.vue'
import { useMentions } from './mentions'
import { elapsedText } from './command-text'
import { useServerSecond } from '../server-clock'
import ArtifactFeedbackNotice from './ArtifactFeedbackNotice.vue'
import ArtifactNotice from './ArtifactNotice.vue'
import { groupArtifactNotices } from './artifact-notices'
import RecapNotice from './RecapNotice.vue'
import AskBlock from '../blocks/AskBlock.vue'
import DraftBlock from '../blocks/DraftBlock.vue'
import ShowBlock from '../blocks/ShowBlock.vue'
import AgentText from '../markdown/AgentText.vue'
import MessageImage from '../markdown/MessageImage.vue'
import MessageLink from '../markdown/MessageLink.vue'
import { isBare, sanitizeUrl } from '../markdown/links'
import { lastPanel, registerPanel } from '../shortcuts'
import { stepHistory, type Recall } from './input-history'
import { provideFromThread } from '../opened-from'
import { reconcilePendingMessages } from '../optimistic-messages'

/** `threadId` shows that thread's conversation; otherwise the coordinator's. */
const props = withDefaults(
  defineProps<{
    threadId?: string
    active?: boolean
    flushRight?: boolean
    floatingHeader?: boolean
  }>(),
  {
    active: true,
  },
)
const active = computed(() => props.active)

// What opens from a thread shows full screen, with this thread beside it.
provideFromThread(() => props.threadId ?? null)
const openView = (view: OpenedView) => openFrom(view, { from: props.threadId ?? null })
const openSettings = inject(openSettingsKey, () => {})

// Unsent input is kept in the store, so opening trace/plan/artifacts or moving tabs keeps it.
const projectId = state.currentId ?? state.detail?.project.id ?? null
const composer = props.threadId
  ? composerFor(props.threadId)
  : projectId
    ? coordinatorComposerFor(projectId)
    : null
const conversationId = computed(() =>
  props.threadId ? props.threadId : (state.detail?.project.coordinatorId ?? null),
)
const browserEnabled = computed(
  () =>
    !!props.threadId &&
    !!state.detail &&
    !state.detail.project.settings?.tools?.includes('browser'),
)
const browser = useBrowser(
  conversationId,
  computed(() => active.value && browserEnabled.value),
)
function openBrowser(id?: string) {
  if (!browserEnabled.value || !props.threadId) return
  if (id) browser.value?.select(id)
  if (state.full?.view.kind === 'browser' && state.full.view.threadId === props.threadId) return
  openView({ kind: 'browser', threadId: props.threadId })
}
function openWebSource(url: string) {
  if (!browserEnabled.value || !browser.value) return
  browser.value.openSource(url)
  openBrowser()
}
const draft = composer?.draft ?? ref('')
const attachments = useAttachments(() => state.detail?.project.id ?? null, composer?.files)
const excerpts = composer?.excerpts ?? ref<MessageExcerpt[]>([])
const excerptEditor = useTemplateRef<InstanceType<typeof ExcerptEditor>>('excerptEditor')
const attachmentBar = useTemplateRef<HTMLElement>('attachmentBar')
// On resize to one pane, keep the conversation being annotated on screen.
watch(
  () => excerptEditor.value?.editing,
  (editing) => {
    if (!editing || state.full) return
    const level = props.threadId ? 'side' : 'coordinator'
    if (state.workspaceLevel !== level) showWorkspace(level)
  },
)
async function addedExcerpt(focus: boolean) {
  await nextTick()
  const bar = attachmentBar.value
  if (bar) bar.scrollLeft = bar.scrollWidth
  if (focus) input.value?.focus()
}
const picker = useTemplateRef<HTMLInputElement>('picker')
function pick(event: Event) {
  const input = event.target as HTMLInputElement
  if (input.files) attachments.add(input.files)
  input.value = ''
}
const canSubmit = computed(
  () =>
    (!!draft.value.trim() || attachments.files.value.length > 0 || excerpts.value.length > 0) &&
    attachments.ready() &&
    !excerptEditor.value?.editing,
)
// `@` offers threads, artifacts and files; what was picked goes with the message.
const input = useTemplateRef<{ focus: () => void; textarea: HTMLTextAreaElement | null }>('input')
const mentions = useMentions(
  draft,
  () => input.value?.textarea?.selectionStart ?? draft.value.length,
  () => conversationId.value,
  composer?.mentions,
)

// Images in the same message can be browsed together.
const preview = ref<{ images: Draft[]; index: number; history: boolean; note?: ImageNote }>()
const previewOpen = ref(false)
const previewFile = computed(() => preview.value?.images[preview.value.index])
const previewNoteIndex = computed(() =>
  preview.value?.note ? previewFile.value?.imageNotes?.indexOf(preview.value.note) : undefined,
)
const previewTarget = computed(() => {
  const file = previewFile.value
  if (!file) return undefined
  return attachments.files.value.find((d) =>
    preview.value?.history ? d.fileId === file.fileId && !d.browserNote : d.uid === file.uid,
  )
})
const previewNoteCount = computed(() => {
  const target = previewTarget.value
  if (target) return attachments.noteCount(target)
  // A historical image's own notes are not part of the new draft.
  return previewFile.value ? attachments.noteCount({ ...previewFile.value, imageNotes: [] }) : 0
})
const previewDisabled = computed(() => {
  const file = previewFile.value
  return (
    resolved.value ||
    !!file?.browserNote ||
    !['image/png', 'image/jpeg', 'image/webp'].includes(file?.type ?? '')
  )
})
watch([active, conversationId], () => {
  focusAfterPreview = false
  previewOpen.value = false
  preview.value = undefined
})
watch(
  () => attachments.files.value.map((f) => f.uid),
  (ids) => {
    if (
      previewOpen.value &&
      preview.value &&
      !preview.value.history &&
      preview.value.images.some((image) => !ids.includes(image.uid))
    )
      previewOpen.value = false
  },
)
function openAttachment(file: Draft, noteIndex?: number, message?: MessageView) {
  if (!isInlineImage(file.type)) {
    if (message)
      openFilePreview({ id: String(file.uid), name: file.name, mime: file.type, size: file.size })
    return
  }
  if (!file.url) return
  const files = message ? shownAttachments(message.attachments) : attachments.files.value
  const images =
    noteIndex === undefined ? files.filter((item) => item.url && isInlineImage(item.type)) : [file]
  const index = images.findIndex((item) => item.uid === file.uid)
  if (index < 0) return
  preview.value = {
    images,
    index,
    history: !!message,
    note: noteIndex === undefined ? undefined : file.imageNotes?.[noteIndex],
  }
  previewOpen.value = true
}
let focusAfterPreview = false
function closedPreview() {
  preview.value = undefined
  if (focusAfterPreview) void addedExcerpt(innerWidth > 640)
  focusAfterPreview = false
}
function addImageNote(note: ImageNote, editing: boolean) {
  const gallery = preview.value
  if (!gallery || resolved.value) return
  const file = gallery.images[gallery.index]
  if (!file || file.browserNote) return
  const target =
    previewTarget.value ?? (gallery.history ? attachments.historyDraft(file) : undefined)
  if (!target) return
  const notes = (target.imageNotes ??= [])
  const index = previewNoteIndex.value
  if (editing) {
    if (index !== undefined && index >= 0) notes[index] = note
  } else notes.push(note)
  // Wait for the dialog focus trap to release the thumbnail.
  focusAfterPreview = true
}

// A thread opening shows nothing until its conversation is in.
const blank = emptyConversation()
const view = computed(() =>
  props.threadId ? (state.threads[props.threadId] ?? blank) : state.coordinator,
)
/** The source the user allowed this thread alone on the card of that ask, while it has it. */
const ownReference = (attentionId: string) =>
  thread.value?.references.find((reference) => reference.attentionId === attentionId) ?? null
/** What became of the source of that ask once the user took it from the thread. */
const endedReference = (attentionId: string) =>
  thread.value?.endedReferences.findLast((ended) => ended.attentionId === attentionId) ?? null
const thread = computed(() =>
  props.threadId ? (threadsById.value.get(props.threadId) ?? null) : null,
)
/** For a reviewing thread: the thread whose changes it reviews. */
const reviewed = computed(() => {
  const id = thread.value?.reviewOf
  return id ? (threadsById.value.get(id) ?? null) : null
})
/** The brief the autopilot opened this thread with: its very first message. */
const autoBrief = computed(() =>
  thread.value?.auto && !view.value.more ? (view.value.messages[0]?.id ?? null) : null,
)
const working = computed(() => !!view.value.conversation?.turn)
// The command it is running now, if any, shown in the status line.
const live = computed(() =>
  conversationId.value ? (state.live[conversationId.value] ?? null) : null,
)
// What the thread left running between turns, and what the conversation waits for.
const background = computed(() =>
  (conversationId.value ? (state.background[conversationId.value] ?? []) : []).filter(
    (command) => !command.result,
  ),
)
const createdArtifacts = computed(() =>
  state.artifacts.filter((artifact) => artifact.createdBy === conversationId.value),
)
const backfilledChanges = ref<{ threadId: string; totals: ChangeTotals } | null>(null)
const attemptedBackfill = new Set<string>()
let backfillController: AbortController | null = null
let backfillKey: string | null = null
const abortBackfill = () => {
  if (!backfillController) return
  if (backfillKey !== null) {
    attemptedBackfill.delete(backfillKey)
    backfillKey = null
  }
  backfillController.abort()
  backfillController = null
}
onBeforeUnmount(abortBackfill)
watch(
  () => {
    const owner = reviewed.value ?? thread.value
    if (!hasOpenBranch(owner) || owner!.changes !== null) return null
    return `${owner!.id}\0${owner!.pullRequest?.headSha ?? ''}`
  },
  (key) => {
    abortBackfill()
    if (!key || attemptedBackfill.has(key)) return
    attemptedBackfill.add(key)
    const threadId = key.slice(0, key.indexOf('\0'))
    const controller = new AbortController()
    backfillController = controller
    backfillKey = key
    void api
      .getChanges(threadId, undefined, controller.signal)
      .then((result) => {
        if (controller.signal.aborted) return
        const repoList =
          result.repos && result.repos.length > 0
            ? result.repos.map((repo) => repo.changes)
            : result.changes
              ? [result.changes]
              : []
        if (!repoList.length) return
        const allFiles = repoList.flatMap((entry) => entry.files)
        if (allFiles.length === 0 && repoList.some((entry) => entry.uncommitted.length > 0)) return
        const totals = allFiles.reduce(
          (acc, file) => ({
            files: acc.files + 1,
            added: acc.added + (file.added ?? 0),
            removed: acc.removed + (file.removed ?? 0),
          }),
          { files: 0, added: 0, removed: 0 },
        )
        backfilledChanges.value = { threadId, totals }
      })
      .catch(() => {
        // Keep the pull-request fallback capsule if branch changes cannot be read right now.
      })
      .finally(() => {
        if (backfillController === controller) {
          backfillController = null
          backfillKey = null
        }
      })
  },
  { immediate: true },
)
const capsuleChanges = computed(() => {
  const owner = reviewed.value ?? thread.value
  if (!hasOpenBranch(owner)) return null
  const totals =
    owner!.changes ??
    (backfilledChanges.value?.threadId === owner!.id ? backfilledChanges.value.totals : null)
  if (totals) {
    return totals.files > 0 ? { threadId: owner!.id, totals } : null
  }
  return owner!.pullRequest ? { threadId: owner!.id, totals: null } : null
})
const showCapsules = computed(
  () =>
    !!browser.value?.tabs.value.length ||
    !!capsuleChanges.value ||
    createdArtifacts.value.length > 0 ||
    background.value.length > 0 ||
    !!thread.value?.pullRequest,
)
const wait = computed(() => (working.value ? null : (view.value.conversation?.wait ?? null)))
const reviewing = computed(() => (thread.value?.review?.reviewing ? thread.value.review : null))
// What it is doing, shown after the last message: what the model said beside its latest tool
// calls, else the todo it marked as under way. A thread needs no name for it; the
// coordinator does, as its column sits beside threads that work too.
const activity = computed(() =>
  // Once the reply shows, the line before the last tool calls is no longer what it does.
  activeDraftId.value !== null
    ? t('conversation.replying')
    : (view.value.conversation?.turn?.activity ??
      thread.value?.doing ??
      t(props.threadId ? 'conversation.working' : 'conversation.coordinatorWorking')),
)
const activeTurnStartedAt = computed(() =>
  working.value && !thread.value?.stopped
    ? (view.value.conversation?.turn?.startedAt ?? null)
    : null,
)
const turnNow = useServerSecond(() => activeTurnStartedAt.value !== null)
const elapsed = computed(() => {
  const startedAt = activeTurnStartedAt.value
  return startedAt ? elapsedText(turnNow.value - startedAt) : ''
})
// The model it uses now; a thread's picker also offers choosing thinking effort and returning to default.
function formatModelEffort(label: string, effort: Effort | null | undefined): string {
  return effort ? `${label} / ${t(`settings.effort.${effort}`)}` : label
}
const modelChoices = computed(() =>
  state.models.map((model) => ({
    ...model,
    acceptedEfforts: effortsOf(model.efforts),
  })),
)
const canSwitchModel = computed(
  () =>
    !!thread.value &&
    (modelChoices.value.length > 1 ||
      (modelChoices.value.length === 1 && modelChoices.value[0]!.acceptedEfforts.length > 0)),
)
const modelLabel = computed(() => {
  const id = view.value.model?.id
  const model = state.models.find((item) => item.id === id)
  if (!model) return null
  return formatModelEffort(model.label, view.value.model?.effort ?? null)
})
const defaultLabel = computed(() => {
  const projectThread = state.detail?.project.settings?.models?.thread
  const projectModel = projectThread?.model
    ? state.models.find((item) => item.id === projectThread.model)
    : undefined
  const model = projectModel ?? state.models.find((item) => item.id === state.threadDefault)
  if (!model) return ''
  const rawEffort = projectModel
    ? (projectThread?.effort as Effort | null | undefined)
    : state.threadDefaultEffort
  const defaultEffort = rawEffort ? effortWithin(rawEffort, effortsOf(model.efforts)) : null
  return formatModelEffort(model.label, defaultEffort)
})
// A model since removed from the settings falls back to the default, so that is shown.
const pickedModelId = computed(() => {
  const id = thread.value?.model
  return id && state.models.some((model) => model.id === id) ? id : ''
})
const pickedEffort = computed<Effort | ''>(() => {
  if (!pickedModelId.value) return ''
  const model = modelChoices.value.find((item) => item.id === pickedModelId.value)
  const raw = thread.value?.effort as Effort | null | undefined
  if (!model || !raw) return ''
  return effortWithin(raw, model.acceptedEfforts) ?? ''
})
const pickedEffortLabel = computed(() =>
  pickedEffort.value ? t(`settings.effort.${pickedEffort.value}`) : t('settings.effort.default'),
)
function encodeModelChoice(modelId: string, effort: Effort | ''): string {
  return JSON.stringify([modelId, effort])
}
const pickedChoice = computed(() =>
  pickedModelId.value ? encodeModelChoice(pickedModelId.value, pickedEffort.value) : '',
)
function pickModel(value: string | number | undefined) {
  if (!thread.value) return
  if (!value) {
    void setThreadModel(thread.value.id, null, null)
    return
  }
  try {
    const [modelId, effort] = JSON.parse(String(value)) as [string, Effort | '']
    if (typeof modelId === 'string' && modelId) {
      void setThreadModel(thread.value.id, modelId, effort || null)
    }
  } catch {
    // Ignore malformed choice values.
  }
}
const todo = computed(() => todoPlan(view.value.todo, working.value))
// New input is waiting for a free slot.
const queued = computed(() => !working.value && (view.value.conversation?.pendingSeq ?? 0) > 0)
const failure = computed(() =>
  view.value.conversation?.lastOutcome === 'failed' && !working.value
    ? view.value.conversation.lastError
    : null,
)
const cancelled = computed(
  () => view.value.conversation?.lastOutcome === 'cancelled' && !working.value,
)
// Its turn ended without a report, and it was told once already: the user decides.
const silent = computed(() => thread.value?.stage === 'silent')
// Completed discussions hide the composer until the user explicitly reopens them.
const resolved = computed(() => !!props.threadId && thread.value?.stage === 'done')
const canReopen = computed(() => resolved.value && !thread.value?.reviewOf)
const reopeningIds = ref(new Set<string>())
const reopening = computed(() => {
  const id = thread.value?.id
  return !!id && reopeningIds.value.has(id)
})
async function reopen() {
  const id = thread.value?.id
  if (!id || !canReopen.value || reopeningIds.value.has(id)) return
  const next = new Set(reopeningIds.value)
  next.add(id)
  reopeningIds.value = next
  try {
    const ok = await reopenThread(id)
    if (ok && thread.value?.id === id) {
      await nextTick()
      input.value?.focus()
    }
  } finally {
    const remaining = new Set(reopeningIds.value)
    remaining.delete(id)
    reopeningIds.value = remaining
  }
}

type TimelineMessageEntry = {
  id: string
  at: number
  message: ShownMessage
  notice: null
  pending: boolean
  draft?: boolean
}

type TimelineNoticeEntry = {
  id: string
  at: number
  message: null
  notice: NoticeView
  pending: false
}

type TimelineEntry = TimelineMessageEntry | TimelineNoticeEntry

const committedMessages = computed(
  () => new Map(view.value.messages.map((message) => [message.id, message])),
)

const rawDraft = computed<ReplyDraft | null>(() => {
  const id = conversationId.value
  return id ? (state.writing[id] ?? null) : null
})

// Stable draft identity: only changes when a draft starts, finishes, or switches messageId.
// Streaming text/block deltas keep these primitives equal so history computeds stay cached.
const activeDraftId = computed<string | null>(() => {
  const reply = rawDraft.value
  if (!reply || committedMessages.value.has(reply.messageId)) return null
  return reply.messageId
})

const activeDraftStartedAt = computed<number | null>(() =>
  activeDraftId.value !== null ? (rawDraft.value?.startedAt ?? null) : null,
)

// The reply being written now, shown where its message will be: it keeps the message's id,
// so the same bubble goes on once the message is posted and loaded.
const activeDraftSlot = computed<TimelineMessageEntry | null>(() => {
  const id = conversationId.value
  const messageId = activeDraftId.value
  const startedAt = activeDraftStartedAt.value
  if (!id || !messageId || startedAt === null) return null
  const message: MessageView = {
    id: messageId,
    conversationId: id,
    author: props.threadId ? 'thread' : 'coordinator',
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
    createdAt: startedAt,
    editedAt: null,
    editReason: null,
    originalContent: null,
    editedSinceRead: false,
  }
  return {
    id: messageId,
    at: startedAt,
    message,
    notice: null,
    pending: false,
    draft: true,
  }
})

const recap = computed(() => view.value.notices.findLast((notice) => notice.kind === 'recap')?.id)
const pendingEntries = computed(() => {
  const id = conversationId.value
  return id ? (state.pendingMessages[id] ?? []) : []
})
const reconciledPending = computed(() =>
  reconcilePendingMessages(pendingEntries.value, view.value.messages),
)
function messageRenderKey(id: string): string {
  return reconciledPending.value.matchedKeys.get(id) ?? renderKeyOf(id)
}

// Messages and notices in the order they happened, independent of streaming draft deltas.
// A worktree removed after a merge goes unsaid: the merge's own line says what happened.
const baseTimeline = computed<TimelineEntry[]>(() => {
  const entries: TimelineEntry[] = []
  for (const source of view.value.messages) {
    for (const message of shownAs(source, state.detail?.project.coordinatorId)) {
      entries.push({
        id: message.id,
        at: message.createdAt,
        message,
        notice: null,
        pending: false,
      })
    }
  }
  for (const entry of reconciledPending.value.visible) {
    entries.push({
      id: entry.clientId,
      at: entry.message.createdAt,
      message: entry.message,
      notice: null,
      pending: true,
    })
  }
  const latestRecapId = recap.value
  for (const notice of view.value.notices) {
    // Only a removal the user made is worth a line: the others follow from what they see.
    if (notice.kind === 'worktree-removed' && notice.reason !== 'user') continue
    // Hide withdrawn artifact feedback notices once rolled back before consumption.
    if (notice.kind === 'artifact-feedback' && notice.withdrawn) continue
    // A newer recap takes the place of the one before it.
    if (notice.kind === 'recap' && notice.id !== latestRecapId) continue
    entries.push({
      id: notice.id,
      at: notice.createdAt,
      message: null,
      notice,
      pending: false,
    })
  }
  entries.sort((a, b) => a.at - b.at)
  return entries
})

type TurnChangesNotice = Extract<NoticeView, { kind: 'turn-changes' }>
/**
 * What a turn changed goes under the reply it ended with, beside what it says; one with
 * no reply of its own stays a line of the log.
 */
const baseShown = computed(() => {
  const changes = new Map<string, TurnChangesNotice>()
  const items: TimelineEntry[] = []
  let reply: { id: string; at: number } | null = null
  for (const item of baseTimeline.value) {
    if (item.message) {
      const agent = item.message.author !== 'user' && item.message.kind !== 'relay'
      reply = agent ? { id: item.message.id, at: item.message.createdAt } : null
    } else if (
      item.notice?.kind === 'turn-changes' &&
      reply &&
      !changes.has(reply.id) &&
      // A reply of an earlier turn: this one ended without saying anything.
      reply.at >= (item.notice.startedAt ?? 0)
    ) {
      changes.set(reply.id, item.notice)
      continue
    }
    items.push(item)
  }
  return { items, changes }
})

const shown = computed(() => {
  const base = baseShown.value
  const draftSlot = activeDraftSlot.value
  if (!draftSlot) return base
  const baseItems = base.items
  if (baseItems.length === 0 || baseItems[baseItems.length - 1]!.at <= draftSlot.at) {
    return { items: [...baseItems, draftSlot], changes: base.changes }
  }
  let insertAt = baseItems.length
  while (insertAt > 0 && baseItems[insertAt - 1]!.at > draftSlot.at) {
    insertAt--
  }
  const items = baseItems.slice()
  items.splice(insertAt, 0, draftSlot)
  const next = items[insertAt + 1]
  if (
    next?.notice?.kind === 'turn-changes' &&
    draftSlot.at >= (next.notice.startedAt ?? 0) &&
    !base.changes.has(draftSlot.id)
  ) {
    const changes = new Map(base.changes)
    changes.set(draftSlot.id, next.notice)
    items.splice(insertAt + 1, 1)
    return { items, changes }
  }
  return { items, changes: base.changes }
})
const entries = computed(() => [
  ...groupArtifactNotices(
    placeTodo(
      shown.value.items,
      view.value.todo,
      view.value.more ? view.value.messages[0] : undefined,
    ),
  ),
  { id: 'conversation-activity', activity: true as const },
])
const entryKey = (item: (typeof entries.value)[number]) =>
  'message' in item && item.message ? messageRenderKey(item.id) : item.id
type ConversationTimeMarks = MessageTimesSnapshot & { conversationId: string | null }
const timeMarks = computed<ConversationTimeMarks>((previous) => {
  const id = conversationId.value
  const carry = previous && previous.conversationId === id ? previous : undefined
  return {
    conversationId: id,
    ...stableMessageTimes(shown.value.items, carry),
  }
})
const times = computed(() => timeMarks.value.times)
const askDrafts = composer?.askDrafts ?? new Map<string, AskDraft>()
provide(askDraftsKey, askDrafts)
if (!composer) watch(conversationId, () => askDrafts.clear())

function issueNotice(notice: Extract<NoticeView, { kind: 'issue-written' }>) {
  const issue = `${notice.tracker}#${notice.number}`
  if (notice.action === 'comment') return t('notice.issueComment', { issue })
  if (notice.action === 'reopen') return t('notice.issueReopen', { issue })
  return t('notice.issueClose', {
    issue,
    reason: t(
      notice.text === 'not_planned' ? 'tracker.reason.not_planned' : 'tracker.reason.completed',
    ),
  })
}

/** How the host names the thread's pull request, e.g. `!12` on GitLab. */
function pullRequestRef(number: number): string {
  const pr = thread.value?.pullRequest
  return pr?.number === number && pr.reference ? pr.reference : `#${number}`
}

/** By the user's hand or the autopilot's, into the base or through the pull request. */
const undoing = ref(false)
async function undoLastMerge() {
  if (!props.threadId) return
  undoing.value = true
  await undoMerge(props.threadId)
  undoing.value = false
}

function mergedNotice(notice: Extract<NoticeView, { kind: 'merged' }>) {
  const base = notice.base
  if (notice.pullRequest) {
    return t('notice.mergedAutoPullRequest', {
      pullRequest: pullRequestRef(notice.pullRequest),
      base,
    })
  }
  const sha = notice.sha.slice(0, 7)
  if (notice.auto) {
    return t(notice.method === 'squash' ? 'notice.mergedAutoSquash' : 'notice.mergedAutoMerge', {
      base,
      sha,
    })
  }
  return t(notice.method === 'squash' ? 'notice.mergedSquash' : 'notice.mergedMerge', { base, sha })
}

function conflictNotice(notice: Extract<NoticeView, { kind: 'merge-conflict' }>) {
  if (notice.pullRequest) {
    return t('notice.mergeConflictPullRequest', {
      pullRequest: pullRequestRef(notice.pullRequest),
      base: notice.base,
    })
  }
  return t('notice.mergeConflict', { base: notice.base, files: notice.files.join('、') })
}

function planNotice(notice: Extract<NoticeView, { kind: 'plan-changed' }>) {
  const text = t(notice.revert ? 'notice.planReverted' : 'notice.planChanged', {
    reason: notice.reason,
  })
  return notice.added ? t('notice.planAdded', { text, count: notice.added }) : text
}
// Narrowed where they are called; the template cannot narrow inside a handler.
const threadIdOf = (notice: NoticeView) =>
  notice.kind === 'thread-auto-started' ? notice.threadId : ''
const titleOf = (notice: NoticeView) =>
  notice.kind === 'thread-auto-started'
    ? (threadsById.value.get(notice.threadId)?.title ?? notice.title)
    : ''

function memoryNotice(notice: Extract<NoticeView, { kind: 'memory' | 'memory-everywhere' }>) {
  if (notice.kind === 'memory-everywhere') {
    return t(notice.action === 'saved' ? 'notice.everywhereAdded' : 'notice.everywhereRemoved', {
      text: notice.text,
    })
  }
  if (notice.action === 'removed') return t('notice.memoryRemoved', { text: notice.text })
  if (notice.previous === null) return t('notice.memoryAdded', { text: notice.text })
  return t('notice.memoryChanged', { previous: notice.previous, text: notice.text })
}

/** The files sent with it, the text, then tables, charts and steps, then what it asks. */
function partsOfMessage(message: ShownMessage): ChatMessageProps['parts'] {
  // The user's files lead, as they were sent before the words; an agent's follow its text.
  const files =
    message.attachments.length || message.excerpts?.length ? [{ type: 'attachments' }] : []
  const own = message.author === 'user'
  return [
    ...(message.replyTo ? [{ type: 'quote' }] : []),
    ...(own ? files : []),
    ...(message.content
      ? [{ type: 'text' as const, text: message.content, streaming: false }]
      : []),
    ...(own ? [] : files),
    ...(message.comments.length ? [{ type: 'comments' }] : []),
    ...message.blocks.map((_, index) => ({ type: 'block', index })),
    ...(message.ask ? [{ type: 'ask' }] : []),
    ...(shown.value.changes.has(message.id) ? [{ type: 'changes' }] : []),
    ...(message.relayedFrom || message.relayedTo.length ? [{ type: 'relayed' }] : []),
  ]
}

function partsOfDraft(message: MessageView, reply: ReplyDraft | null): ChatMessageProps['parts'] {
  // Still being written while it is the draft, not yet a message of the log.
  const streaming = !reply?.posted
  const blocks =
    reply && reply.messageId === message.id
      ? (reply.blocks ?? []).map((block) => ({ type: 'draft-block', block }))
      : []
  return [
    ...(message.content ? [{ type: 'text' as const, text: message.content, streaming }] : []),
    ...blocks,
    ...(shown.value.changes.has(message.id) ? [{ type: 'changes' }] : []),
  ]
}

interface MessageRowSlotProps {
  message: ShownMessage
  isDraft: boolean
  parts: ChatMessageProps['parts']
}

/**
 * Isolates reactive reads of `state.writing` to the active draft bubble so streaming chunks
 * do not trigger `DouVirtualList` or historical message re-renders.
 */
const MessageRow = defineComponent({
  name: 'MessageRow',
  props: {
    message: { type: Object as PropType<ShownMessage>, required: true },
    draft: { type: Boolean, default: false },
  },
  slots: Object as SlotsType<{ default: (props: MessageRowSlotProps) => VNodeChild }>,
  setup(rowProps, { slots }) {
    const rowState = computed<MessageRowSlotProps>(() => {
      if (!rowProps.draft) {
        return {
          message: rowProps.message,
          isDraft: false,
          parts: partsOfMessage(rowProps.message),
        }
      }
      const reply = rawDraft.value
      const liveMessage: MessageView =
        reply && reply.messageId === rowProps.message.id
          ? { ...rowProps.message, content: reply.text }
          : rowProps.message
      return {
        message: liveMessage,
        isDraft: true,
        parts: partsOfDraft(liveMessage, reply),
      }
    })
    return () => slots.default?.(rowState.value)
  },
})

/**
 * Whether the user can put emojis on it: an agent's message of the log, not the one still
 * being written. Their own words (a relay's bubbles too) only show what agents put there.
 */
function reactable(message: MessageView, isDraft = false): boolean {
  return message.author !== 'user' && message.kind !== 'relay' && !isDraft
}

function sender(message: MessageView) {
  return message.author === 'user' ? 'user' : 'assistant'
}

function readingBlock(block: ReplyDraftBlock) {
  return block.type !== 'chart' && block.type !== 'table'
}

/** Agents write Markdown; the user's own words are shown as typed. */
const markdown = { linkTarget: '_blank', sanitizeUrl } as const

async function submit(value: string) {
  const id = conversationId.value
  if (!id || !canSubmit.value) return
  offerNotifications()
  draft.value = ''
  const files = attachments.take()
  const selected = excerpts.value
  excerpts.value = []
  // The next draft can already have picks by the time this request settles.
  const references = [...mentions.inText(value), ...skills.inText(value)]
  const restoreMentions = mentions.reset()
  const restoreSkills = skills.reset()
  const request = sendMessage(
    id,
    value,
    {
      attachments: files.attachments,
      ...(selected.length ? { excerpts: selected } : {}),
      mentions: references,
    },
    { attachments: files.previews },
  )
  void nextTick(() => list.value?.scrollToBottom())
  const sent = await request
  files.settle(sent)
  if (!sent && selected.length) excerpts.value = [...selected, ...excerpts.value]
  if (!sent && !draft.value) {
    draft.value = value
    restoreMentions()
    restoreSkills()
  }
}

function stop() {
  escArmed.value = false
  if (conversationId.value) void stopTurn(conversationId.value)
}

// Escape is pressed out of habit to close things, so one press only arms the stop: a
// second one soon after stops the turn. Never while there is text in the input.
const ESC_WINDOW_MS = 1500
const escArmed = ref(false)
let disarm: ReturnType<typeof setTimeout> | undefined
function escape(): boolean {
  if (!working.value || draft.value.trim() || excerpts.value.length || excerptEditor.value?.editing)
    return false
  if (escArmed.value) {
    clearTimeout(disarm)
    stop()
    return true
  }
  escArmed.value = true
  clearTimeout(disarm)
  disarm = setTimeout(() => (escArmed.value = false), ESC_WINDOW_MS)
  return true
}
watch(working, (busy) => {
  if (!busy) escArmed.value = false
})
onBeforeUnmount(() => clearTimeout(disarm))

// The keyboard reaches this conversation: `/` puts the caret in its input, Escape stops it.
const kind = props.threadId ?? 'coordinator'
watchEffect(
  (cleanup) => {
    if (!active.value) return
    cleanup(
      registerPanel(kind, {
        focus: () => input.value?.focus(),
        stop: escape,
      }),
    )
  },
  { flush: 'post' },
)

// ↑ in an empty input brings back what the user sent here before, newest first.
const sent = computed(() =>
  [...view.value.messages, ...reconciledPending.value.visible.map((entry) => entry.message)]
    .filter((message) => message.author === 'user' && message.content.trim())
    .map((message) => message.content)
    .toReversed(),
)
let recall: Recall | null = null
watch(conversationId, () => (recall = null))

function onInputKeydown(event: KeyboardEvent) {
  if (resolved.value) return
  // The `/` menu moves through its entries with the arrows and has already taken them.
  if (event.defaultPrevented || event.isComposing) return
  if (event.key !== 'ArrowUp' && event.key !== 'ArrowDown') return
  if (event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return
  const next = stepHistory(sent.value, recall, draft.value, event.key === 'ArrowUp' ? 1 : -1)
  if (!next) return
  event.preventDefault()
  recall = next.recall
  draft.value = next.draft
  void caretToEnd()
}

async function caretToEnd() {
  await nextTick()
  const el = input.value?.textarea
  el?.setSelectionRange(el.value.length, el.value.length)
}

// `/` at the start offers the skills to work by, then the user's snippets; picking a
// snippet puts its text in the input, picking a skill names it there.
const MANAGE = ':manage'
const skills = useSkills(() => conversationId.value, composer?.skills)
const commands = computed<ChatInputOption[]>(() => [
  ...skills.options.value,
  ...state.input.snippets.map((snippet) => ({
    value: snippet.id,
    label: snippet.name,
    description: snippet.text.split('\n', 1)[0],
  })),
  { value: MANAGE, label: t('snippets.manage') },
])
function useSnippet(option: ChatInputOption) {
  if (option.value === MANAGE) {
    openSettings('input')
    return
  }
  const named = skills.pick(option)
  if (named) {
    draft.value = `${named} ${draft.value}`
    void nextTick(() => {
      const el = input.value?.textarea
      el?.setSelectionRange(named.length + 1, named.length + 1)
    })
    return
  }
  const snippet = state.input.snippets.find((item) => item.id === option.value)
  if (!snippet) return
  draft.value = snippet.text + draft.value
  void nextTick(() => {
    const el = input.value?.textarea
    el?.setSelectionRange(snippet.text.length, snippet.text.length)
  })
}

function retry() {
  if (conversationId.value) void retryTurn(conversationId.value)
}

// Scrolled to the top: the page before. A first page too short to scroll fetches the
// next one by itself, since there is no top to reach.
const list = useTemplateRef<{
  viewport: HTMLElement | null
  scrollToBottom(behavior?: ScrollBehavior): void
  scrollToMessage(id: string): void
  holdPosition(): void
}>('list')
defineExpose({
  get viewport() {
    return list.value?.viewport ?? null
  },
})
const unread = props.threadId
  ? undefined
  : useCoordinatorUnread(
      () => view.value,
      () => list.value?.viewport,
      () => active.value && !state.full && state.currentId === view.value.conversation?.projectId,
    )
const newMessagesAt = computed(() => unread?.boundary.value)
const footer = useTemplateRef<HTMLElement>('footer')
const footerHeight = ref(0)
watch(
  footer,
  (element, _, cleanup) => {
    if (!element) {
      footerHeight.value = 0
      return
    }
    const measure = () => (footerHeight.value = element.getBoundingClientRect().height)
    measure()
    if (typeof ResizeObserver === 'undefined') return
    const observer = new ResizeObserver(measure)
    observer.observe(element, { box: 'border-box' })
    cleanup(() => observer.disconnect())
  },
  { flush: 'post' },
)
function earlier() {
  if (active.value && conversationId.value && view.value.more)
    void loadEarlier(conversationId.value)
}
watch(
  [list, active, () => view.value.more, () => view.value.messages.length],
  ([chat, visible, more], _, cleanup) => {
    const viewport = chat?.viewport
    if (!visible || !more || !viewport) return
    const loadIfShort = () => {
      if (
        !view.value.loadingEarlier &&
        viewport.clientHeight &&
        viewport.scrollHeight <= viewport.clientHeight
      ) {
        earlier()
      }
    }
    loadIfShort()
    if (typeof ResizeObserver === 'undefined') return
    const observer = new ResizeObserver(loadIfShort)
    observer.observe(viewport)
    // The estimates can initially overflow even when the measured messages fit.
    if (viewport.firstElementChild) observer.observe(viewport.firstElementChild)
    cleanup(() => observer.disconnect())
  },
  { flush: 'post' },
)

// A message the search found: scroll to it and mark it for a moment. A message from the
// coordinator to a thread is folded, so it opens.
const focused = ref<string | null>(null)
const TOP_PRELOAD_THRESHOLD = 600
const openRelays = ref<string[]>([])
const openCollapseIds = computed(() => new Set(openRelays.value))
// Feedback may finish after its replies are already open. Move their expansion
// to the new leading notice, including when two open groups join.
watch(entries, (rows) => {
  if (!openRelays.value.length) return
  const open = new Set(openRelays.value)
  let changed = false
  for (const row of rows) {
    if (!('artifactNotices' in row)) continue
    for (const notice of row.artifactNotices) {
      if (notice.id === row.id || !open.delete(notice.id)) continue
      open.add(row.id)
      changed = true
    }
  }
  if (changed) openRelays.value = [...open]
})
const markedIds = computed(() => {
  const boundary = newMessagesAt.value
  if (!boundary || times.value.has(boundary)) return times.value
  const next = new Set(times.value)
  next.add(boundary)
  return next
})
const estimateEntrySize = createConversationSizeEstimator({
  conversationId: () => conversationId.value,
  keyOf: entryKey,
  context: () => ({
    viewportWidth: list.value?.viewport?.clientWidth,
    flushRight: props.flushRight,
    todoCount: todo.value.length,
    markedIds: markedIds.value,
    changeMessageIds: shown.value.changes,
    openCollapseIds: openCollapseIds.value,
  }),
})
let unmark: ReturnType<typeof setTimeout> | undefined
let clearExcerpt: (() => void) | undefined
function clearMessageFocus() {
  clearTimeout(unmark)
  clearExcerpt?.()
  clearExcerpt = undefined
  focused.value = null
}
onBeforeUnmount(clearMessageFocus)
watch(
  [() => state.focus, active, list, conversationId],
  async ([focus, visible, chat, id]) => {
    if (focus || !visible || !chat) clearMessageFocus()
    if (!visible || !chat || !focus || focus.conversationId !== id) return
    state.focus = null
    const message = committedMessages.value.get(focus.messageId)
    const excerpt = focus.excerpt
    const target = message && excerpt ? excerptTarget(message, excerpt) : focus.messageId
    if (message?.kind === 'relay' && !openRelays.value.includes(message.id)) {
      openRelays.value = [...openRelays.value, message.id]
    }
    await nextTick()
    if (!active.value || list.value !== chat || conversationId.value !== id) return
    chat.scrollToMessage(messageRenderKey(target))
    focused.value = focus.messageId
    if (excerpt && chat.viewport) {
      clearExcerpt = revealExcerpt(
        chat.viewport,
        target,
        excerpt,
        sourceChanged(excerpt, message),
        footerHeight.value,
        () => {
          focused.value = null
        },
      )
    }
    unmark = setTimeout(clearMessageFocus, 2000)
  },
  { flush: 'post' },
)

// Threads keep their read behavior. The coordinator tracks the visible tail.
let lastRead = ''
watch([() => view.value.messages.at(-1)?.id, active], ([last, visible]) => {
  if (!visible || !last || !props.threadId || last === lastRead) return
  lastRead = last
  void api.markRead(props.threadId, last).catch(() => {
    if (lastRead === last) lastRead = ''
  })
})
</script>

<template>
  <div
    class="conversation"
    :class="{ 'is-flush-right': flushRight, 'has-floating-header': floatingHeader }"
    :style="{
      '--conversation-column-width': `${CONVERSATION_COLUMN_WIDTH}px`,
      '--conversation-footer-height': footerHeight ? `${footerHeight}px` : undefined,
    }"
    :data-panel="kind"
    @focusin="lastPanel = kind"
    @pointerdown="lastPanel = kind"
  >
    <ConversationLog
      v-if="shown.items.length || todo.length || working || queued || wait || reviewing"
      :key="conversationId ?? undefined"
      ref="list"
      class="conversation-list"
      :items="entries"
      :item-key="entryKey"
      :estimate-size="estimateEntrySize"
      :top-threshold="TOP_PRELOAD_THRESHOLD"
      :loading-earlier="view.loadingEarlier"
      :bottom-inset="footerHeight || undefined"
      :bottom-fade="Boolean(state.detail)"
      @bottom-change="unread?.onBottomChange($event)"
      @earlier="earlier"
    >
      <template #default="{ item }">
        <ConversationActivity
          v-if="'activity' in item"
          class="reading-width"
          :conversation-id="conversationId"
          :working="working && !thread?.stopped"
          :queued="queued && !thread?.stopped"
          :live="live"
          :activity="activity"
          :elapsed="elapsed"
          :esc-armed="escArmed"
          :wait="wait"
          :reviewing="reviewing"
        />
        <DouChatPlan
          v-else-if="'todo' in item"
          class="todo-plan reading-width"
          :items="todo"
          :title="t('todo.title')"
          :show-header="false"
          :live="working"
        >
          <template #item="{ index }">
            <DelegationTodo
              v-if="todo[index]?.delegation"
              v-model="openRelays"
              :group="todo[index].delegation"
              @change="list?.holdPosition()"
            />
          </template>
        </DouChatPlan>
        <DouCollapse
          v-else-if="'artifactNotices' in item"
          v-model="openRelays"
          class="artifact-group reading-width"
          @change="list?.holdPosition()"
        >
          <DouCollapseItem :value="item.id">
            <template #title>
              <span class="artifact-heading">
                <DouText size="sm" variant="secondary">{{ item.title }}</DouText>
                <DouText size="sm" variant="tertiary">{{ item.summary }}</DouText>
              </span>
            </template>
            <template #extra>
              <DouLink
                underline="hover"
                @click="openView({ kind: 'artifact', id: item.artifactId })"
                >{{ t('notice.openArtifact') }}</DouLink
              >
            </template>
            <div class="artifact-updates">
              <template v-for="notice in item.artifactNotices" :key="notice.id">
                <ArtifactFeedbackNotice
                  v-if="notice.kind === 'artifact-feedback'"
                  :notice="notice"
                  grouped
                />
                <DouText v-else size="sm" variant="tertiary">{{
                  t('notice.commentReply', { body: notice.body })
                }}</DouText>
              </template>
            </div>
          </DouCollapseItem>
        </DouCollapse>
        <div v-else-if="item.notice" class="notice reading-width">
          <AskBlock
            v-if="item.notice.kind === 'approval'"
            :attention-id="item.notice.id"
            :block="item.notice.block"
            :answer="item.notice.answer"
            :withdrawn="item.notice.withdrawn"
          />
          <template
            v-else-if="item.notice.kind === 'memory' || item.notice.kind === 'memory-everywhere'"
          >
            <DouText variant="tertiary" size="sm" class="notice-text">
              {{ memoryNotice(item.notice) }}
            </DouText>
            <DouText v-if="item.notice.undone" variant="tertiary" size="sm">
              {{ t('notice.undone') }}
            </DouText>
            <DouButton v-else size="sm" variant="ghost" @click="undoNotice(item.notice.id)">
              {{ t('notice.undo') }}
            </DouButton>
          </template>
          <!-- Which work this conversation pointed at which issue. -->
          <DouText
            v-else-if="item.notice.kind === 'issue-linked'"
            variant="tertiary"
            size="sm"
            class="notice-text"
          >
            {{
              t(item.notice.linked ? 'notice.issueLinked' : 'notice.issueUnlinked', {
                issue: `${item.notice.tracker}#${item.notice.number}`,
                node: item.notice.nodeTitle,
              })
            }}
          </DouText>
          <!-- A change made to an issue in the user's name, with a link to see it there. -->
          <DouText
            v-else-if="item.notice.kind === 'issue-written'"
            variant="tertiary"
            size="sm"
            class="notice-text"
          >
            {{ issueNotice(item.notice) }}
            <DouLink v-if="item.notice.url" :href="item.notice.url" external>
              {{ t('notice.issueOpen') }}
            </DouLink>
          </DouText>
          <DouText
            v-else-if="item.notice.kind === 'model-retry'"
            variant="tertiary"
            size="sm"
            class="notice-text"
          >
            {{
              t('notice.modelRetry', {
                attempt: item.notice.attempt,
                seconds: Math.max(1, Math.round(item.notice.delayMs / 1000)),
                detail: item.notice.detail,
              })
            }}
          </DouText>
          <DouText
            v-else-if="item.notice.kind === 'model-fallback'"
            variant="tertiary"
            size="sm"
            class="notice-text"
          >
            {{ t('notice.modelFallback', { from: item.notice.from, to: item.notice.to }) }}
          </DouText>
          <DouText
            v-else-if="item.notice.kind === 'woken'"
            variant="tertiary"
            size="sm"
            class="notice-text"
          >
            {{
              t(item.notice.how === 'now' ? 'notice.wokenByUser' : 'notice.wokenDue', {
                note: item.notice.note,
              })
            }}
          </DouText>
          <!-- A routine's prompt is there for whoever wants it, out of the way otherwise. -->
          <DouCollapse
            v-else-if="item.notice.kind === 'routine'"
            v-model="openRelays"
            class="relay routine"
          >
            <DouCollapseItem
              :value="item.notice.id"
              :title="t('notice.routine', { time: clockText(item.notice.dueAt) })"
            >
              <DouText size="sm" class="routine-prompt">{{ item.notice.prompt }}</DouText>
            </DouCollapseItem>
          </DouCollapse>
          <!-- What happened to its branch and worktree. -->
          <template v-else-if="item.notice.kind === 'merged'">
            <DouText variant="tertiary" size="sm" class="notice-text">
              {{ mergedNotice(item.notice) }}
            </DouText>
            <DouText v-if="item.notice.undone" variant="tertiary" size="sm">
              {{ t('notice.undone') }}
            </DouText>
            <!-- Only its last merge, made here, can be taken back. -->
            <DouButton
              v-else-if="
                thread && !item.notice.pullRequest && thread.merged?.sha === item.notice.sha
              "
              size="sm"
              variant="ghost"
              :loading="undoing"
              @click="undoLastMerge"
            >
              {{ t('notice.undo') }}
            </DouButton>
          </template>
          <DouText
            v-else-if="item.notice.kind === 'autopilot-held'"
            tone="warning"
            size="sm"
            class="notice-text"
          >
            {{ t(`notice.autopilotHeld.${item.notice.reason}`, { detail: item.notice.detail }) }}
          </DouText>
          <DouText
            v-else-if="item.notice.kind === 'merge-conflict'"
            tone="warning"
            size="sm"
            class="notice-text"
          >
            {{ conflictNotice(item.notice) }}
          </DouText>
          <DouText
            v-else-if="item.notice.kind === 'worktree-removed'"
            variant="tertiary"
            size="sm"
            class="notice-text"
          >
            {{ t('notice.worktreeRemovedUser') }}
          </DouText>
          <ArtifactNotice
            v-else-if="
              item.notice.kind === 'artifact-edited' || item.notice.kind === 'artifact-comment'
            "
            :notice="item.notice"
          />
          <ArtifactFeedbackNotice
            v-else-if="item.notice.kind === 'artifact-feedback'"
            :notice="item.notice"
          />
          <TurnChanges v-else-if="item.notice.kind === 'turn-changes'" :notice="item.notice" />
          <DouText
            v-else-if="item.notice.kind === 'plan-changed'"
            variant="tertiary"
            size="sm"
            class="notice-text"
          >
            {{ planNotice(item.notice) }}
          </DouText>
          <DouText
            v-else-if="item.notice.kind === 'thread-auto-started'"
            variant="tertiary"
            size="sm"
            class="notice-text"
          >
            {{ t('notice.autoStarted') }}
            <DouLink
              underline="hover"
              @click="(event: MouseEvent) => openThreadFrom(event, threadIdOf(item.notice))"
            >
              {{ titleOf(item.notice) }}
            </DouLink>
          </DouText>
          <ReviewNotice v-else-if="item.notice.kind === 'review'" :notice="item.notice" />
          <RecapNotice v-else-if="item.notice.kind === 'recap'" :notice="item.notice" />
          <DouText
            v-else-if="item.notice.kind === 'routine-change'"
            variant="tertiary"
            size="sm"
            class="notice-text"
          >
            {{
              t(item.notice.action === 'added' ? 'notice.routineAdded' : 'notice.routineRemoved', {
                prompt: item.notice.prompt,
              })
            }}
          </DouText>
          <DouText
            v-else-if="item.notice.kind === 'compaction-failed'"
            tone="warning"
            size="sm"
            class="notice-text"
          >
            {{ t('notice.compactionFailed', { detail: item.notice.detail }) }}
          </DouText>
        </div>
        <div
          v-for="entryMessage in item.message ? [item.message] : []"
          v-else
          :key="messageRenderKey(entryMessage.id)"
        >
          <ConversationMarker
            v-if="entryMessage.id === newMessagesAt || times.has(entryMessage.id)"
            :at="entryMessage.createdAt"
            :unread="entryMessage.id === newMessagesAt"
          />
          <!-- What the coordinator told a thread: there for whoever wants it, out of the way otherwise. -->
          <DouCollapse
            v-if="entryMessage.kind === 'relay'"
            v-model="openRelays"
            :data-message-id="entryMessage.id"
            :class="['relay', { 'conversation-focused': focused === entryMessage.id }]"
          >
            <DouCollapseItem
              :value="entryMessage.id"
              :title="
                entryMessage.id === autoBrief
                  ? t('message.fromAutopilot')
                  : t('message.fromCoordinator')
              "
            >
              <AgentText :content="entryMessage.content" class="relay-content" />
            </DouCollapseItem>
          </DouCollapse>
          <MessageRow
            v-else
            v-slot="{ message, isDraft, parts }"
            :message="entryMessage"
            :draft="item.draft"
          >
            <DouChatMessage
              :sender="sender(message)"
              :parts="parts"
              :markdown="sender(message) === 'assistant' && markdown"
              :status="item.pending ? 'sending' : undefined"
              :data-message-id="message.id"
              :data-pending="item.pending ? '' : undefined"
              :highlighted="!!focused && focused === relayIdOf(message.id)"
              :reactions="shownReactions(message.reactions)"
              :reactable="reactable(message, isDraft)"
              actions-visible="hover"
              @react="(emoji, reaction) => react(message.id, emoji, !!reaction?.reacted)"
            >
              <template v-if="reactable(message, isDraft)" #reaction-picker="{ react: pick }">
                <div class="reaction-picker">
                  <DouButton
                    v-for="emoji in commonEmojis"
                    :key="emoji"
                    variant="ghost"
                    size="sm"
                    :aria-label="t('message.reactWith', { emoji })"
                    @click="pick(emoji)"
                  >
                    {{ emoji }}
                  </DouButton>
                </div>
              </template>
              <template #markdown-link="{ node, href, external, children }">
                <MessageLink
                  :href="href"
                  :external="external"
                  :bare="isBare(node)"
                  :children="children"
                />
              </template>
              <template #markdown-image="{ src, alt, title }">
                <!-- A workspace path becomes a stored file only once posted: none while written. -->
                <MessageImage
                  v-if="!isDraft || /^([a-z][a-z0-9+.-]*:|\/\/)/i.test(src ?? '')"
                  :src="src"
                  :alt="alt"
                  :title="title"
                />
              </template>
              <template #part="{ part }">
                <MessageQuote
                  v-if="part.type === 'quote' && message.replyTo"
                  :class="{ 'reading-width': message.author !== 'user' }"
                  :quote="message.replyTo"
                  :conversation-id="message.conversationId"
                />
                <div v-else-if="part.type === 'attachments'" class="attachment-bar">
                  <BrowserAttachments
                    v-if="message.attachments.length"
                    :model-value="shownAttachments(message.attachments)"
                    readonly
                    @open="(file, index) => openAttachment(file, index, message)"
                  />
                  <ExcerptAttachments
                    v-if="message.excerpts?.length"
                    readonly
                    :model-value="message.excerpts"
                    :sources="committedMessages"
                    @open="(excerpt, button) => excerptEditor?.preview(excerpt, button)"
                  />
                </div>
                <AskBlock
                  v-else-if="part.type === 'ask' && message.ask"
                  class="reading-width"
                  :attention-id="message.ask.attentionId"
                  :block="message.ask.block"
                  :answer="message.ask.answer"
                  :withdrawn="message.ask.withdrawn"
                >
                  <!-- A source allowed for this thread alone can be taken back or kept. -->
                  <template v-if="ownReference(message.ask.attentionId)" #after>
                    <span class="own-reference">
                      <DouLink
                        underline="hover"
                        @click="
                          removeThreadReference(
                            threadId!,
                            ownReference(message.ask.attentionId)!.id,
                          )
                        "
                        >{{ t('reference.own.revoke') }}</DouLink
                      >
                      <DouLink
                        underline="hover"
                        @click="
                          keepThreadReference(threadId!, ownReference(message.ask.attentionId)!.id)
                        "
                        >{{ t('reference.own.keep') }}</DouLink
                      >
                    </span>
                  </template>
                  <template v-else-if="endedReference(message.ask.attentionId)" #after>
                    <DouText variant="tertiary" size="sm">{{
                      t(
                        endedReference(message.ask.attentionId)!.kept
                          ? 'reference.own.kept'
                          : 'reference.own.revoked',
                      )
                    }}</DouText>
                  </template>
                </AskBlock>
                <LineComments
                  v-else-if="part.type === 'comments'"
                  :comments="message.comments"
                  :thread-id="message.conversationId"
                />
                <ShowBlock
                  v-else-if="part.type === 'block'"
                  :class="{ 'reading-width': readingBlock(message.blocks[part.index as number]!) }"
                  :block="message.blocks[part.index as number]!"
                />
                <DraftBlock
                  v-else-if="part.type === 'draft-block'"
                  :class="{ 'reading-width': readingBlock(part.block as ReplyDraftBlock) }"
                  :block="part.block as ReplyDraftBlock"
                />
                <RelayLinks v-else-if="part.type === 'relayed'" :message="message" />
                <TurnChanges
                  v-else-if="part.type === 'changes' && shown.changes.has(message.id)"
                  :notice="shown.changes.get(message.id)!"
                  class="turn-changes"
                />
              </template>
              <template v-if="message.editedAt" #trailing>
                <!-- Right after the text, as chat apps do: why it changed and what it said before. -->
                {{ ' ' }}
                <DouPopover trigger="click" :title="t('message.editedTitle')" :width="360">
                  <DouLink class="edited-mark" underline="hover">{{ t('message.edited') }}</DouLink>
                  <template #content>
                    <div class="edit-details">
                      <DouText v-if="message.editReason" size="sm">
                        {{ t('message.editReason') }}{{ message.editReason }}
                      </DouText>
                      <template v-if="message.originalContent !== null">
                        <DouText variant="tertiary" size="sm">{{ t('message.original') }}</DouText>
                        <AgentText
                          v-if="message.author !== 'user'"
                          :content="message.originalContent"
                          class="edit-original edit-original-markdown"
                        />
                        <DouText v-else size="sm" class="edit-original">{{
                          message.originalContent
                        }}</DouText>
                      </template>
                    </div>
                  </template>
                </DouPopover>
              </template>
            </DouChatMessage>
          </MessageRow>
        </div>
      </template>
    </ConversationLog>
    <div v-else class="conversation-empty">
      <DouEmpty v-if="props.threadId" :title="thread?.title" :description="t('thread.empty')" />
      <DouEmpty v-else-if="state.modelReady === false" :description="t('error.noModel')">
        <DouButton size="sm" tone="primary" @click="openSettings()">
          {{ t('conversation.openSettings') }}
        </DouButton>
      </DouEmpty>
      <DouEmpty v-else :title="t('coordinator.title')" :description="t('coordinator.empty')" />
    </div>

    <ImageLightbox
      v-if="preview"
      v-model:open="previewOpen"
      v-model:index="preview.index"
      :images="preview.images"
      :history="preview.history"
      :note-index="previewNoteIndex"
      :note-count="previewNoteCount"
      :disabled="previewDisabled"
      @add="addImageNote"
      @closed="closedPreview"
    />
    <ExcerptEditor
      v-if="active && composer && state.detail"
      ref="excerptEditor"
      :resolved="resolved"
      :browser-enabled="browserEnabled"
      @web-source="openWebSource"
      v-model="excerpts"
      :draft="composer.excerptDraft"
      :viewport="list?.viewport ?? null"
      :messages="committedMessages"
      :bottom-inset="footerHeight"
      @added="addedExcerpt"
    />
    <div
      v-if="state.detail || thread?.stopped || failure || cancelled || silent"
      ref="footer"
      class="conversation-footer"
    >
      <!-- A stopped thread is not scheduled, so its reason and 继续 win over "queued". -->
      <DouAlert v-if="thread?.stopped" tone="warning" class="conversation-alert">
        {{
          t(thread.stopped.by === 'user' ? 'thread.stoppedByUser' : 'thread.stoppedByCoordinator', {
            reason: thread.stopped.reason,
          })
        }}
        <template #action>
          <DouButton size="sm" variant="outline" @click="resumeThread(thread.id)">
            <template #leading><PlayIcon /></template>
            {{ t('thread.resume') }}
          </DouButton>
        </template>
      </DouAlert>
      <DouAlert v-else-if="failure" tone="danger" class="conversation-alert">
        {{ tm(failure) }}
        <template #action>
          <DouButton v-if="failure.key === 'error.noModel'" size="sm" @click="openSettings()">
            {{ t('conversation.openSettings') }}
          </DouButton>
          <DouButton size="sm" variant="outline" @click="retry">
            <template #leading><RotateCwIcon /></template>
            {{ t('conversation.retry') }}
          </DouButton>
        </template>
      </DouAlert>
      <DouAlert v-else-if="cancelled || silent" tone="neutral" class="conversation-alert">
        {{ t(cancelled ? 'conversation.cancelled' : 'conversation.silent') }}
        <template #action>
          <DouButton size="sm" variant="outline" @click="retry">
            <template #leading><PlayIcon /></template>
            {{ t('conversation.continue') }}
          </DouButton>
        </template>
      </DouAlert>

      <div
        v-if="state.detail"
        class="conversation-input"
        data-message-input
        @keydown="onInputKeydown"
      >
        <ConversationBar
          v-if="conversationId && showCapsules"
          :key="conversationId"
          :conversation-id="conversationId"
          :changes="capsuleChanges"
          :artifacts="createdArtifacts"
          :tabs="browser?.tabs.value"
          :selected-tab="browser?.selected.value"
          @browser="openBrowser"
          :background="background"
          :thread="thread"
          class="conversation-capsules"
        />
        <div v-if="resolved" class="conversation-resolved" data-thread-resolved>
          <div class="conversation-resolved-status">
            <ScanSearchIcon
              v-if="thread?.reviewOf"
              class="conversation-resolved-icon is-review"
              aria-hidden="true"
            />
            <CheckCircleIcon v-else class="conversation-resolved-icon" aria-hidden="true" />
            <DouText variant="secondary" size="sm" class="conversation-resolved-text">
              {{ t(thread?.reviewOf ? 'review.ended' : 'thread.resolved') }}
            </DouText>
          </div>
          <DouButton
            v-if="canReopen"
            size="sm"
            variant="outline"
            class="conversation-resolved-action"
            :loading="reopening"
            @click="reopen"
          >
            <template #leading><RotateCcwIcon /></template>
            {{ t('thread.reopen') }}
          </DouButton>
        </div>
        <DouChatInput
          v-else
          ref="input"
          v-model="draft"
          :submit-on="state.input.submitOn"
          :commands="commands"
          :mentions="mentions.options.value"
          @command="useSnippet"
          @mention="mentions.pick"
          :placeholder="props.threadId ? t('thread.placeholder') : t('coordinator.placeholder')"
          :disabled="!state.detail"
          :can-submit="canSubmit"
          :loading="working"
          @submit="submit"
          @stop="stop"
          @attach="attachments.add"
        >
          <template v-if="attachments.files.value.length || excerpts.length" #header>
            <div ref="attachmentBar" class="attachment-bar" aria-live="polite">
              <BrowserAttachments
                v-model="attachments.files.value"
                @open="openAttachment"
                @remove="attachments.release"
              />
              <DouButton
                v-for="file in attachments.files.value.filter((f) => f.failedUpload)"
                :key="file.uid"
                :loading="file.status === 'running'"
                size="sm"
                variant="outline"
                :title="file.name"
                @click="attachments.retry(file)"
                >{{ t('conversation.retry') }}</DouButton
              >
              <ExcerptAttachments
                v-model="excerpts"
                :sources="committedMessages"
                @open="(excerpt, button) => excerptEditor?.edit(excerpt, button)"
              />
            </div>
          </template>
          <template #actions>
            <input ref="picker" type="file" multiple hidden @change="pick" />
            <DouButton
              variant="ghost"
              size="sm"
              :aria-label="t('composer.attach')"
              :title="t('composer.attach')"
              :disabled="!state.detail"
              @click="picker?.click()"
            >
              <PaperclipIcon />
            </DouButton>
            <DouButton
              v-if="browserEnabled"
              size="sm"
              variant="ghost"
              :aria-label="t('browser.open')"
              :title="t('browser.open')"
              @click="openBrowser()"
              ><GlobeIcon
            /></DouButton>
            <!-- On touch, use the model label's space while selecting so the toolbar
                 doesn't grow a row under the native selection handles. -->
            <DouButton
              v-if="excerptEditor?.touchReady"
              class="touch-excerpt"
              size="sm"
              variant="ghost"
              @pointerdown="excerptEditor?.hold()"
              @mousedown.prevent
              @click="excerptEditor?.open()"
            >
              <template #leading><MessagePlusIcon /></template>{{ t('excerpt.action') }}
            </DouButton>
            <DouDropdown v-else-if="canSwitchModel" placement="top-start">
              <DouButton variant="ghost" size="sm" :title="t('thread.model')">
                <template #leading><CpuIcon /></template>
                <span class="conversation-model">{{ modelLabel ?? t('thread.noModel') }}</span>
                <template #trailing><ChevronDownIcon /></template>
              </DouButton>
              <template #menu>
                <DouDropdownRadioGroup :model-value="pickedChoice" @update:model-value="pickModel">
                  <DouDropdownItem value="">
                    {{ t('thread.modelDefault', { label: defaultLabel }) }}
                  </DouDropdownItem>
                  <template v-for="model in modelChoices" :key="model.id">
                    <DouDropdownSub v-if="model.acceptedEfforts.length" :title="model.label">
                      <template #title>
                        <span class="model-option-title">
                          <span class="model-option-name">{{ model.label }}</span>
                          <span v-if="pickedModelId === model.id" class="model-option-effort">
                            {{ pickedEffortLabel }}
                          </span>
                        </span>
                      </template>
                      <DouDropdownItem :value="encodeModelChoice(model.id, '')">
                        {{ t('settings.effort.default') }}
                      </DouDropdownItem>
                      <DouDropdownItem
                        v-for="effort in model.acceptedEfforts"
                        :key="effort"
                        :value="encodeModelChoice(model.id, effort)"
                      >
                        {{ t(`settings.effort.${effort}`) }}
                      </DouDropdownItem>
                    </DouDropdownSub>
                    <DouDropdownItem v-else :value="encodeModelChoice(model.id, '')">
                      {{ model.label }}
                    </DouDropdownItem>
                  </template>
                </DouDropdownRadioGroup>
              </template>
            </DouDropdown>
            <DouText v-else-if="modelLabel" variant="tertiary" size="sm" class="conversation-model">
              {{ modelLabel }}
            </DouText>
            <ContextUsage
              v-if="view.model && view.conversation?.contextTokens"
              :used="view.conversation.contextTokens"
              :total="view.model.compactAt"
              :compactions="view.conversation.compactions"
              :usage="view.conversation.usage"
            />
          </template>
        </DouChatInput>
        <ConversationStatusBar
          v-if="conversationId"
          :conversation-id="conversationId"
          :thread-id="props.threadId"
        />
      </div>
    </div>
  </div>
</template>

<style scoped>
.notice {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 4px 0;
}

/* A recap with nothing left to tell draws nothing, and leaves no gap either. */
.notice:empty {
  display: none;
}

/* Under the reply's text, lined up with it: the button's own padding sits outside. */
.turn-changes {
  align-self: flex-start;
  margin-inline-start: -8px;
}

.notice-text {
  overflow-wrap: anywhere;
  user-select: text;
  -webkit-user-select: text;
}

/* A quiet mark after the text; on touch screens it takes taps from 40px around it. */
.edited-mark {
  --dou-link-tone: var(--dou-color-text-tertiary);
  position: relative;
  font-size: var(--dou-font-size-sm);
  font-weight: inherit;
}

@media (pointer: coarse) {
  .edited-mark::after {
    position: absolute;
    inset: min(0px, calc(50% - 20px));
    content: '';
  }
}

.edit-details {
  display: flex;
  flex-direction: column;
  gap: 4px;
  user-select: text;
  -webkit-user-select: text;
}

.edit-original {
  max-height: 240px;
  overflow: auto;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}

.edit-original-markdown {
  font-size: var(--dou-font-size-sm);
  white-space: normal;
}

/* Shown while the pointer is on the card, like a message's own actions. */
.own-reference {
  display: inline-flex;
  gap: 12px;
  font-size: var(--dou-font-size-sm);
  opacity: 0;
  transition: opacity 0.15s;
}

.ask-block:hover .own-reference,
.own-reference:focus-within {
  opacity: 1;
}

@media (hover: none) {
  .own-reference {
    opacity: 1;
  }
}

.conversation {
  --conversation-right-padding: 16px;
  /* safe-area-inset-bottom (e.g. 34px on iOS) already clears the Home Indicator with
     built-in breathing room; adding 16px on top stacks two bottom gaps (50px). */
  --conversation-footer-padding: max(16px, var(--ariadne-safe-bottom));
  position: relative;
  display: flex;
  flex-direction: column;
  height: 100%;
  min-height: 0;
}

.conversation.is-flush-right {
  --conversation-right-padding: 0px;
}

/* Center rows and the composer in the pane, keeping the scroll surface full width. */
.conversation-list
  :deep(.dou-chat-list__viewport > .dou-virtual-list__spacer > .dou-virtual-list__item),
.conversation-footer {
  box-sizing: border-box;
  max-inline-size: calc(
    var(--conversation-column-width) + 16px + var(--conversation-right-padding)
  );
  margin-inline: auto;
  padding-inline: 16px var(--conversation-right-padding);
}

.conversation-list {
  /* Use the body font even for smaller notices and larger headings. */
  --conversation-reading-width: calc(40 * var(--dou-font-size-md));
}

.reading-width {
  box-sizing: border-box;
  max-inline-size: var(--conversation-reading-width);
}

/* The disclosure arrow occupies the same column as an ordinary task's status. */
.todo-plan :deep(.dou-chat-plan__mark:has(+ .dou-chat-plan__text > .delegation-todo)) {
  display: none;
}

.todo-plan :deep(.dou-chat-plan__text:has(> .delegation-todo)) {
  flex: 1;
}

.conversation-list :deep(.dou-chat-list) {
  --dou-chat-list-gap: 30px;
}

/* Keep this inset constant through the transition so virtual rows never shift. */
.has-floating-header .conversation-list :deep(.dou-chat-list) {
  --dou-chat-list-padding-top: 72px;
}

.has-floating-header .conversation-list :deep(.dou-chat-list__viewport) {
  scroll-padding-block-start: 72px;
}

.has-floating-header .conversation-list :deep(.earlier) {
  inset-block-start: 52px;
}

/*
 * Chat reading rhythm: wrapped lines < list items < paragraphs < heading top < consecutive messages.
 * Suppressing the top margin of the block right after a heading keeps headings bound to their body.
 */
.conversation-list :deep(.dou-markdown) {
  --dou-markdown-gap: 0.95em;
  line-height: 1.75;
}

/* Cap each paragraph independently so a later wide block cannot reflow earlier text. */
.conversation-list :deep(.dou-markdown > p:not(:has(.message-image))),
.conversation-list :deep(.dou-markdown :where(h1, h2, h3, h4, h5, h6, hr)) {
  max-inline-size: var(--conversation-reading-width);
}

.conversation-list :deep(.dou-markdown blockquote > p:not(:has(.message-image))) {
  max-inline-size: calc(var(--conversation-reading-width) - 1em - 2px);
}

/* Tight Markdown lists put text directly in li; loose lists wrap it in p. Keep the
   same measure through that transition, allowing for DouUI's 1.5em list indent. */
.conversation-list :deep(.dou-markdown :where(ul, ol)) {
  container-type: inline-size;
}

.conversation-list :deep(.dou-markdown li:not(:has(> .message-image))) {
  max-inline-size: calc(var(--conversation-reading-width) - 1.5em);
}

/* Wide blocks use the list's content width, independent of the text in their item. */
.conversation-list
  :deep(
    .dou-markdown
      li
      > :where(ul, ol, blockquote, .dou-markdown__table, .dou-markdown__code, p:has(.message-image))
  ) {
  box-sizing: border-box;
  min-inline-size: 100cqi;
}

.conversation-list :deep(.dou-markdown :where(h1, h2, h3, h4, h5, h6)) {
  margin-block: 0;
  line-height: 1.45;
}

.conversation-list :deep(.dou-markdown :where(h1, h2):not(:first-child)) {
  margin-block-start: 1.65em;
}

.conversation-list :deep(.dou-markdown :where(h1, h2):not(:last-child)) {
  margin-block-end: 0.45em;
}

.conversation-list :deep(.dou-markdown :where(h3):not(:first-child)) {
  margin-block-start: 1.5em;
}

.conversation-list :deep(.dou-markdown :where(h3):not(:last-child)) {
  margin-block-end: 0.35em;
}

.conversation-list :deep(.dou-markdown :where(h4, h5, h6):not(:first-child)) {
  margin-block-start: 1.35em;
}

.conversation-list :deep(.dou-markdown :where(h4, h5, h6):not(:last-child)) {
  margin-block-end: 0.3em;
}

.conversation-list
  :deep(
    .dou-markdown
      :where(h1, h2, h3, h4, h5, h6)
      + :where(
        p,
        ul,
        ol,
        blockquote,
        .dou-markdown__table,
        .dou-markdown__code,
        .dou-markdown__custom,
        .dou-markdown__callout,
        .dou-markdown__container,
        div.dou-markdown__trailing
      )
  ) {
  margin-block-start: 0;
}

.conversation-list :deep(.dou-markdown :where(li + li)) {
  margin-block-start: 0.5em;
}

.conversation-list :deep(.dou-markdown :where(li > ul, li > ol)) {
  margin-block: 0.45em;
}

.conversation-list :deep(.dou-markdown :where(li > p)) {
  margin-block: 0.55em;
}

.conversation-list :deep(.dou-markdown :where(code:not(.dou-code-block__code))) {
  font-size: 0.875em;
  padding: 0.1em 0.36em;
}

.conversation-list :deep(.dou-markdown .dou-link--soft) {
  font-size: 0.93em;
  padding-block: 0.05em;
  padding-inline: 0.35em;
}

.reaction-picker {
  display: flex;
  gap: 2px;
  margin: -4px;
}

.conversation-empty {
  flex: 1;
  display: grid;
  place-items: center;
  padding-block-end: var(--conversation-footer-height, 0px);
}

.routine-prompt {
  display: block;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  user-select: text;
  -webkit-user-select: text;
}

.conversation-footer {
  position: absolute;
  inset-inline: 0;
  inset-block-end: 0;
  z-index: 3;
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding-block-end: var(--conversation-footer-padding);
  pointer-events: none;
}

.conversation-footer:has([data-conversation-status-bar]) {
  padding-block-end: max(8px, var(--ariadne-safe-bottom));
}

/* The last action's expanded touch target can widen the log even while the toolbar is hidden. */
@media (pointer: coarse) {
  .conversation.is-flush-right
    :deep(.dou-chat-message--assistant .dou-chat-message__actions > button:last-child::after) {
    right: 0;
  }
}

.conversation.is-flush-right .conversation-input :deep(.dou-chat-input:focus-within) {
  box-shadow: inset 0 0 0 2px var(--dou-chat-input-ring);
}

.conversation-input {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}

.attachment-bar {
  display: flex;
  gap: 8px;
  min-width: 0;
  overflow: auto;
  overscroll-behavior-x: contain;
  margin: -6px;
  padding: 6px;
  max-width: 100%;
  scrollbar-width: thin;
  align-items: center;
}
.attachment-bar :deep(.dou-chat-attachments) {
  flex-wrap: nowrap;
  flex-shrink: 0;
}
.touch-excerpt {
  position: relative;
  color: var(--dou-color-text-secondary);
}
.touch-excerpt::after {
  position: absolute;
  inset: -6px 0;
  content: '';
}

.conversation-alert,
.conversation-capsules :deep(button),
.conversation-capsules :deep(a),
.conversation-resolved,
.conversation-input :deep(.dou-chat-input) {
  pointer-events: auto;
}

.conversation-resolved {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  min-width: 0;
  min-height: 48px;
  padding: 9px 10px 9px 14px;
  border: 1px solid var(--dou-color-border);
  border-radius: 16px;
  background-color: var(--dou-color-bg-surface);
  color: var(--dou-color-text-secondary);
}

.conversation-resolved-status {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.conversation-resolved-icon {
  flex: none;
  width: 16px;
  height: 16px;
  font-size: 16px;
  color: var(--dou-color-success);
}

.conversation-resolved-icon.is-review {
  color: var(--dou-color-text-tertiary);
}

.conversation-resolved-text {
  min-width: 0;
  overflow-wrap: anywhere;
}

.conversation-resolved-action {
  flex: none;
}

.conversation-input :deep(.dou-chat-input:not(:focus-within)) {
  box-shadow: none;
}

.conversation-model {
  max-width: min(240px, 44vw);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.model-option-title {
  display: inline-flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  width: 100%;
  min-width: 0;
}

.model-option-name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.model-option-effort {
  flex: none;
  font-size: 11px;
  color: var(--dou-color-primary);
  font-weight: var(--dou-font-weight-medium);
}

/* A folded message from the coordinator the search led to, marked like a chat message. */
.relay.conversation-focused {
  outline: 1px solid var(--dou-color-primary);
  outline-offset: 4px;
  border-radius: var(--dou-radius-container);
}

.artifact-group,
.relay {
  --dou-collapse-border: transparent;
  --dou-collapse-header-padding-y: 6px;
  font-size: var(--dou-font-size-sm);
}

/* Faded and small: the user can read it, but it does not compete with the conversation. */
.relay {
  opacity: 0.7;
}

.relay-content {
  font-size: var(--dou-font-size-sm);
}

.artifact-group {
  overflow-wrap: anywhere;
}

.artifact-heading {
  display: flex;
  flex-wrap: wrap;
  column-gap: 12px;
  line-height: 1.6;
}

.artifact-updates {
  display: grid;
  gap: 12px;
  white-space: pre-wrap;
  user-select: text;
  -webkit-user-select: text;
}
</style>
