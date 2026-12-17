<script setup lang="ts">
import type { MessageExcerpt, MessageView } from '@ariadne/core'
import { MessagePlusIcon } from '@dou-ui/icons'
import { DouButton, DouDrawer, DouPopover, DouTooltip, toast } from 'dou-ui'
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { t } from '../i18n'
import { openMessage } from '../store'
import ExcerptForm from './ExcerptForm.vue'
import {
  highlightExcerpt,
  MAX_EXCERPTS,
  MAX_EXCERPT_TEXT,
  selectedExcerpt,
  sourceChanged,
} from './message-excerpts'

const props = defineProps<{
  viewport: HTMLElement | null
  messages: ReadonlyMap<string, MessageView>
  bottomInset: number
}>()
const excerpts = defineModel<MessageExcerpt[]>({ required: true })
const emit = defineEmits<{ added: [focus: boolean] }>()
const media = window.matchMedia?.('(pointer: coarse), (max-width: 759px)')
const compact = ref(media?.matches ?? false)
const candidate = shallowRef<ReturnType<typeof selectedExcerpt>>()
const point = ref({ left: '', top: '' })
const editor = shallowRef<{ excerpt: MessageExcerpt; editing: boolean; box: DOMRect }>()
// The popover and drawer may replace one another during a single edit.
const annotation = ref('')
const overlay = computed(() => props.viewport?.closest<HTMLElement>('[role="dialog"]') ?? 'body')
const anchor = computed(() => {
  const box = editor.value?.box
  const pane = props.viewport?.getBoundingClientRect()
  if (!box || !pane) return undefined
  const center = Math.min(pane.right - 166, Math.max(pane.left + 166, box.left + box.width / 2))
  return { left: `${center}px`, top: `${box.top}px`, height: `${box.height}px` }
})
// Looking up the original from an attachment should not discard a note in progress.
const unsaved = new WeakMap<MessageExcerpt, string>()
let release: (() => void) | undefined
let timer: ReturnType<typeof setTimeout> | undefined
let holding = false

function clear() {
  clearTimeout(timer)
  candidate.value = undefined
  holding = false
}
function close() {
  clear()
  release?.()
  release = undefined
  editor.value = undefined
}
function position() {
  const range = candidate.value?.range
  const viewport = props.viewport
  if (!range || !viewport) return
  if (!viewport.contains(range.commonAncestorContainer) || range.collapsed) return clear()
  const bounds = viewport.getBoundingClientRect()
  const rects = [...range.getClientRects()].filter(
    (r) =>
      r.height && r.width && r.bottom > bounds.top && r.top < bounds.bottom - props.bottomInset,
  )
  const first = rects[0]
  if (!first) return clear()
  const above = first.top - bounds.top > 30
  const edge = above ? first : rects.at(-1)!
  const left = Math.min(bounds.right - 32, Math.max(bounds.left + 8, edge.right - 10))
  point.value = { left: `${left}px`, top: `${above ? edge.top - 28 : edge.bottom + 4}px` }
}
function selectionChanged() {
  if (editor.value || holding) return
  clear()
  const viewport = props.viewport
  const selection = window.getSelection()
  if (
    !viewport ||
    !selection?.anchorNode ||
    selection.isCollapsed ||
    !viewport.contains(selection.anchorNode)
  )
    return
  // Wait for selection handles to settle; do not intercept long-press or copy.
  timer = setTimeout(
    () => {
      candidate.value = selectedExcerpt(viewport, props.messages, window.getSelection())
      position()
    },
    compact.value ? 180 : 60,
  )
}
function resize() {
  compact.value = media?.matches ?? false
  position()
}
function key(event: KeyboardEvent) {
  if (!candidate.value || event.isComposing || event.defaultPrevented) return
  if (event.key === 'Escape') {
    clear()
    event.stopPropagation()
  } else if (event.key === 'Enter' && (event.ctrlKey || event.metaKey)) {
    event.preventDefault()
    open()
  }
}
watch(
  () => props.viewport,
  (viewport, _, cleanup) => {
    if (!viewport) return
    const controller = new AbortController()
    const { signal } = controller
    document.addEventListener('selectionchange', selectionChanged, { signal })
    document.addEventListener('keydown', key, { signal, capture: true })
    viewport.addEventListener('scroll', position, { signal, passive: true })
    window.addEventListener('resize', resize, { signal })
    media?.addEventListener('change', resize, { signal })
    cleanup(() => {
      controller.abort()
      close()
    })
  },
  { immediate: true, flush: 'post' },
)
watch(() => props.bottomInset, position)
onBeforeUnmount(close)

// A tap can collapse the system selection before its click is delivered.
function hold() {
  holding = true
  clearTimeout(timer)
  timer = setTimeout(() => {
    holding = false
    selectionChanged()
  }, 700)
}
function open() {
  const selected = candidate.value
  if (!selected) return
  clear()
  const { excerpt, range } = selected
  if (excerpts.value.length >= MAX_EXCERPTS)
    return toast.danger(t('error.tooManyExcerpts', { max: MAX_EXCERPTS }))
  if (excerpt.text.length > MAX_EXCERPT_TEXT)
    return toast.danger(t('error.excerptTooLong', { max: MAX_EXCERPT_TEXT }))
  annotation.value = ''
  editor.value = { excerpt, editing: false, box: range.getBoundingClientRect() }
  release = highlightExcerpt(range, 'chat-selection')
  window.getSelection()?.removeAllRanges()
}
function edit(excerpt: MessageExcerpt, button: HTMLElement) {
  close()
  annotation.value = unsaved.get(excerpt) ?? excerpt.note
  editor.value = { excerpt, editing: true, box: button.getBoundingClientRect() }
}
function jump() {
  if (!editor.value) return
  const { excerpt } = editor.value
  unsaved.set(excerpt, annotation.value)
  close()
  void openMessage(excerpt.conversationId, excerpt.messageId, excerpt)
}
function save() {
  if (!editor.value) return
  const { excerpt, editing } = editor.value
  const updated = { ...excerpt, note: annotation.value.trim() }
  if (editing) excerpts.value = excerpts.value.map((item) => (item === excerpt ? updated : item))
  else excerpts.value = [...excerpts.value, updated]
  close()
  emit('added', !compact.value)
}
function cancel() {
  if (editor.value) unsaved.delete(editor.value.excerpt)
  close()
}
const form = computed(
  () =>
    editor.value && {
      excerpt: editor.value.excerpt,
      editing: editor.value.editing,
      changed: sourceChanged(
        editor.value.excerpt,
        props.messages.get(editor.value.excerpt.messageId),
      ),
      compact: compact.value,
    },
)
defineExpose({
  edit,
  open,
  hold,
  touchReady: computed(() => !!candidate.value && compact.value),
  editing: computed(() => !!editor.value),
})
</script>

<template>
  <Teleport :to="overlay">
    <DouTooltip
      v-if="candidate && !compact"
      :content="t('excerpt.action')"
      :show-delay="480"
      placement="top"
    >
      <DouButton
        class="excerpt-marker"
        variant="outline"
        size="xs"
        :aria-label="t('excerpt.action')"
        :style="point"
        @pointerdown="hold"
        @mousedown.prevent
        @click="open"
      >
        <MessagePlusIcon />
      </DouButton>
    </DouTooltip>
    <DouPopover
      v-if="!compact"
      :open="!!editor"
      :width="322"
      placement="top"
      @update:open="(v) => !v && cancel()"
    >
      <span class="anchor" tabindex="-1" :style="anchor" />
      <template #content>
        <ExcerptForm
          v-if="form"
          v-model="annotation"
          v-bind="form"
          @save="save"
          @cancel="cancel"
          @jump="jump"
        />
      </template>
    </DouPopover>
    <DouDrawer
      v-else
      placement="bottom"
      :closable="false"
      size="auto"
      :open="!!editor"
      :title="editor?.editing ? t('excerpt.edit') : t('excerpt.action')"
      @update:open="(v) => !v && cancel()"
      destroy-on-close
    >
      <ExcerptForm
        v-if="form"
        v-model="annotation"
        v-bind="form"
        @save="save"
        @cancel="cancel"
        @jump="jump"
      />
    </DouDrawer>
  </Teleport>
</template>

<style scoped>
.excerpt-marker {
  position: fixed;
  z-index: 8;
  --dou-button-border: var(--dou-color-border);
}
.excerpt-marker svg {
  font-size: 15px;
}
.excerpt-marker:not(:hover, :focus-visible) {
  color: var(--dou-color-text-secondary);
}
.anchor {
  position: fixed;
  pointer-events: none;
  width: 1px;
  outline: none;
}
</style>
