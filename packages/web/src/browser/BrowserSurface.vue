<script setup lang="ts">
import { computed, nextTick, shallowRef, useTemplateRef, watch, onBeforeUnmount } from 'vue'
import {
  DouButton,
  DouPopover,
  DouContextMenu,
  useClipboard,
  toast,
  type ContextMenuItem,
} from 'dou-ui'
import { CopyIcon, QuoteIcon, MousePointerClickIcon, PlusIcon, RotateCwIcon } from '@dou-ui/icons'
import ExcerptForm from '../components/ExcerptForm.vue'
import { MAX_EXCERPTS, MAX_EXCERPT_TEXT } from '../components/message-excerpts'
import { t } from '../i18n'
import { composerFor, state, report, closeFull, openThread } from '../store'
import { groupWith, threadKey } from '../side/layout'
import { useAttachments } from '../components/attachments'
import { visibleRect, type BrowserTab, type Rect, type browserSession } from './live'
import { annotationFile } from './annotation'
import { usePreviewZoom } from './preview-zoom'

const props = defineProps<{
  actions: ContextMenuItem[]
  conversationId: string
  tab: BrowserTab
  actualSize: boolean
  phone: boolean
  picker?: boolean
  session: ReturnType<typeof browserSession>
}>()
const marking = defineModel<boolean>('marking', { required: true })
const emit = defineEmits<{ color: [value?: { r: number; g: number; b: number; a: number }] }>()
let colorGeneration = 0
onBeforeUnmount(() => colorGeneration++)
watch(
  () => props.picker,
  (enabled, _, cleanup) => {
    colorGeneration++
    if (!enabled) return
    window.addEventListener('keydown', cancelPicker, true)
    cleanup(() => window.removeEventListener('keydown', cancelPicker, true))
  },
)
function cancelPicker(event: KeyboardEvent) {
  if (event.key !== 'Escape') return
  event.preventDefault()
  event.stopImmediatePropagation()
  emit('color')
}
function sample(e: PointerEvent) {
  const generation = ++colorGeneration
  props.session.sampleColor(point(e), props.tab, (hex) => {
    if (!props.picker || generation !== colorGeneration) return
    if (!hex || !/^#[0-9a-f]{6}$/.test(hex)) return emit('color')
    const rgb = Number.parseInt(hex.slice(1), 16)
    emit('color', { r: rgb >> 16, g: (rgb >> 8) & 255, b: rgb & 255, a: 255 })
  })
}
const project = state.detail!.project
const composer = composerFor(props.conversationId)
const uploads = useAttachments(() => project.id, composer.files)
const root = useTemplateRef<HTMLElement>('root')
const viewport = useTemplateRef<HTMLElement>('viewport')
const keyboard = useTemplateRef<HTMLTextAreaElement>('keyboard')
// The OS anchors its composition window to the focused local textarea.
// Position it before focus and refine it when Chromium reports the real caret.
function positionKeyboard({ x, y, height }: Point & { height?: number }) {
  const el = keyboard.value
  if (!el) return
  el.style.setProperty('--ime-x', (100 * x) / props.tab.width + '%')
  el.style.setProperty('--ime-y', (100 * y) / props.tab.height + '%')
  el.style.setProperty('--ime-height', height ? (100 * height) / props.tab.height + '%' : '16px')
}
watch(
  () => props.session.caret.value,
  (caret) => {
    if (caret) positionKeyboard(caret)
  },
)
const note = shallowRef('')
const saving = shallowRef(false)
const area = shallowRef<Rect>()
const capture = computed(() => (marking.value ? props.session.capture.value : undefined))
const size = computed(() => capture.value?.info ?? props.tab)
const src = computed(() => capture.value?.image ?? props.session.image.value)
const media = props.session.media
const videoStyle = computed(() => ({
  width: (100 * (media.size.value?.width ?? props.tab.width)) / props.tab.width + '%',
  height: (100 * (media.size.value?.height ?? props.tab.height)) / props.tab.height + '%',
}))
// The first CDP frames may include the same window padding as tab capture.
// CaptureScreenshot already returns just the viewport for annotations.
function fitFrame(event: Event) {
  const img = event.target as HTMLImageElement
  if (!capture.value) media.jpegDrawn(img.naturalWidth, img.naturalHeight)
  const { width, height } = props.tab
  const sw = Math.max(544, Math.ceil(width / 4) * 4)
  const sh = Math.max(360, Math.ceil(height / 4) * 4)
  const padded =
    !capture.value && Math.abs(img.naturalWidth * sh - img.naturalHeight * sw) <= 2 * (sw + sh)
  img.style.width = padded ? (100 * sw) / width + '%' : '100%'
  img.style.height = padded ? (100 * sh) / height + '%' : '100%'
}
const selection = computed(() => area.value ?? capture.value?.info.rect)
const notePlacement = computed(() => {
  const rect = selection.value
  return rect && 2 * rect.y + rect.h < size.value.height ? 'bottom' : 'top'
})
const box = computed(() => {
  const r =
    selection.value ?? (marking.value && !capture.value ? props.session.hover.value : undefined)
  if (!r) return undefined
  const { width, height } = size.value
  const { x, y, w, h } = visibleRect(r, width, height)
  return {
    left: (x / width) * 100 + '%',
    top: (y / height) * 100 + '%',
    width: (w / width) * 100 + '%',
    height: (h / height) * 100 + '%',
  }
})
type Point = { x: number; y: number }
let start: { pointerId: number; clientX: number; clientY: number; pos: Point } | undefined
const selected = computed(() => props.session.selection.value?.text)
const clipboard = useClipboard()
async function copy(text: string) {
  try {
    await clipboard.copy(text)
    toast.success(t('statusBar.copied'))
  } catch {
    toast.danger(t('thread.copyFailed'))
  }
}
async function revealDraft() {
  if (!root.value || root.value.closest('.full-split')) return
  if (state.full) closeFull()
  const pane = threadKey(props.conversationId)
  if (groupWith(state.side, pane)?.active !== pane) await openThread(props.conversationId)
}
function quote() {
  const s = props.session.selection.value
  const text = s?.text.trim()
  if (!s || !text) return
  if (composer.excerpts.value.length >= MAX_EXCERPTS)
    return toast.danger(t('error.tooManyExcerpts', { max: MAX_EXCERPTS }))
  if (text.length > MAX_EXCERPT_TEXT)
    return toast.danger(t('error.excerptTooLong', { max: MAX_EXCERPT_TEXT }))
  if (!/^https?:\/\/|^chrome:\/\//i.test(s.url) || new TextEncoder().encode(s.url).length > 8192)
    return toast.danger(t('excerpt.invalidWebUrl'))
  const draft = composer.excerptDraft
  draft.annotation.value = ''
  draft.selection.value = {
    editing: false,
    excerpt: {
      conversationId: props.conversationId,
      messageId: '',
      citeId: '',
      author: 'web',
      text,
      webUrl: s.url,
      note: '',
      offset: 0,
      editedAt: 0,
    },
  }
  props.session.clearSelection()
  void revealDraft().catch(report)
}
let contextPoint: Point | undefined
const menuOpen = shallowRef(false)
function beforeMenu(event: MouseEvent) {
  if (
    !viewport.value ||
    marking.value ||
    event.shiftKey ||
    !(event.target instanceof Node) ||
    !viewport.value.contains(event.target)
  )
    return false
  contextPoint = point(event)
  props.session.readSelection(contextPoint)
  return true
}
async function annotate() {
  if (!contextPoint) return
  marking.value = true
  await nextTick()
  props.session.send('capture', contextPoint)
}
const items = computed<ContextMenuItem[]>(() => {
  const list: ContextMenuItem[] = []
  const s = props.session.selection.value
  if (s?.text)
    list.push(
      { key: 'copy', label: t('browser.copy'), icon: CopyIcon, run: () => copy(s.text) },
      { key: 'quote', label: t('browser.quote'), icon: QuoteIcon, run: quote },
    )
  if (s?.link)
    list.push(
      {
        key: 'link',
        label: t('browser.link'),
        icon: PlusIcon,
        run: () => props.session.command('new', { url: s.link }),
      },
      { key: 'copyLink', label: t('browser.copyLink'), icon: CopyIcon, run: () => copy(s.link) },
    )
  list.push({
    key: 'reload',
    label: t('browser.reload'),
    icon: RotateCwIcon,
    divided: !!list.length,
    run: () => props.session.command('reload'),
  })
  list.push({
    key: 'annotate',
    label: t('browser.annotate'),
    icon: MousePointerClickIcon,
    run: annotate,
  })
  return [...list, ...props.actions]
})
let touch: Point | undefined
// Prefer an exact hit test. On a fast tap the visible field map lets us
// focus within the user gesture, even over a slow connection.
let tap:
  | {
      x: number
      y: number
      released: boolean
      editable?: boolean
      pos: Point
      focus: Element | null
      expires: number
    }
  | undefined
function finishTap() {
  if (!tap?.released || tap.editable === undefined) return
  const pending = tap
  tap = undefined
  if (
    marking.value ||
    performance.now() > pending.expires ||
    document.activeElement !== pending.focus
  )
    return
  if (pending.editable) focusKeyboard()
  else keyboard.value?.blur()
}
function focusKeyboard() {
  tap = undefined
  keyboard.value?.focus({ preventScroll: true })
}
const annotating = computed(() => !!(selection.value && capture.value))
const compact = window.matchMedia?.('(pointer: coarse)')?.matches ?? false
const stage = useTemplateRef<HTMLElement>('stage')
const { transform, zoomed, resetZoom, nativeSize, handle } = usePreviewZoom(
  stage,
  viewport,
  () => props.phone && !props.actualSize && !marking.value && !props.picker,
  () => {
    tap = touch = downAt = undefined
    if (emulating) props.session.send('touchCancel')
    emulating = false
    stopMove()
  },
)
watch(
  [
    () => props.phone,
    () => props.tab.document,
    () => props.tab.width,
    () => props.tab.height,
    () => props.actualSize,
  ],
  resetZoom,
)
defineExpose({ focusKeyboard, zoomed, resetZoom, nativeSize })
const dragThreshold = 6
function trackTap(e: PointerEvent) {
  if (
    tap &&
    (e.type === 'pointercancel' || Math.hypot(tap.x - e.clientX, tap.y - e.clientY) > dragThreshold)
  )
    tap = undefined
}
let emulating = false
let scrolling = false
let lastMove = 0
let inspectPoint: Point
let inspectTimer: ReturnType<typeof setTimeout> | undefined
let moveTimer: ReturnType<typeof setTimeout> | undefined
let cursorTimer: ReturnType<typeof setTimeout> | undefined
function stopMove() {
  clearTimeout(inspectTimer)
  inspectTimer = undefined
  clearTimeout(moveTimer)
  clearTimeout(cursorTimer)
}
function cancel() {
  marking.value = false
}
function escape(e: KeyboardEvent) {
  if (e.key !== 'Escape' || e.isComposing || !marking.value) return
  e.preventDefault()
  e.stopPropagation()
  cancel()
}
function resetMark() {
  stopMove()
  props.session.resetSelection()
  start = undefined
  area.value = undefined
}
// Removing a captured viewport sends lostpointercapture to the document instead.
watch([viewport, () => props.tab.document], ([el, doc], [, previousDoc]) => {
  if (marking.value && !annotating.value && (!el || doc !== previousDoc)) resetMark()
})
watch(capture, (shot) => {
  if (shot === null) area.value = undefined
})
watch(
  marking,
  (value, _, cleanup) => {
    tap = undefined
    resetMark()
    note.value = ''
    if (value) window.addEventListener('keydown', escape, true)
    cleanup(() => {
      window.removeEventListener('keydown', escape, true)
    })
  },
  { immediate: true },
)
onBeforeUnmount(resetMark)
async function add() {
  const shot = capture.value
  const r = selection.value
  if (!shot || !r || saving.value) return
  saving.value = true
  try {
    const info = shot.info
    const meta = { ...info, rect: visibleRect(r, info.width, info.height), note: note.value.trim() }
    const file = await annotationFile(
      shot.image,
      meta,
      uploads.files.value.map((f) => f.name),
    )
    if (!root.value || shot !== capture.value) return
    uploads.add([file], meta)
    cancel()
    await revealDraft()
  } catch (err) {
    report(err)
  } finally {
    saving.value = false
  }
}
function point(e: MouseEvent): Point {
  const bounds = viewport.value!.getBoundingClientRect()
  const { width, height } = size.value
  return {
    x: Math.max(0, Math.min(width, ((e.clientX - bounds.left) * width) / bounds.width)),
    y: Math.max(0, Math.min(height, ((e.clientY - bounds.top) * height) / bounds.height)),
  }
}
function modifiers(e: MouseEvent | KeyboardEvent) {
  return +e.altKey + 2 * +e.ctrlKey + 4 * +e.metaKey + 8 * +e.shiftKey
}
let lastClick = 0
let downAt: Point | undefined
let clicks = 1
function mouse(name: string, e: PointerEvent, pos = point(e)) {
  const button = ['left', 'middle', 'right'][e.button] ?? (e.buttons & 1 ? 'left' : 'none')
  props.session.send(name, {
    ...pos,
    button,
    buttons: e.buttons,
    modifiers: modifiers(e),
    clicks: name === 'mouseMoved' ? 0 : clicks,
  })
}
function down(e: PointerEvent) {
  if (!e.isPrimary) return
  if (e.button === 2 && !e.shiftKey) return
  stopMove()
  const pos = point(e)
  if (marking.value) {
    if (e.button !== 0 || start) return
    // Consume the press that dismisses the form before returning to page input.
    if (annotating.value) return cancel()
    viewport.value?.setPointerCapture(e.pointerId)
    // Invalidate any late capture from a previous gesture before drawing a new box.
    props.session.resetSelection()
    area.value = undefined
    start = { pointerId: e.pointerId, clientX: e.clientX, clientY: e.clientY, pos }
    return
  }
  props.session.clearSelection()
  viewport.value?.setPointerCapture(e.pointerId)
  tap = undefined
  positionKeyboard(pos)
  if (e.pointerType === 'touch' || e.pointerType === 'pen') {
    const pending = {
      pos,
      x: e.clientX,
      y: e.clientY,
      released: false,
      focus: document.activeElement,
      expires: performance.now() + 1200,
    }
    tap = pending
    props.session.probeKeyboard(pos, (editable) => {
      if (tap !== pending) return
      tap.editable = editable
      finishTap()
    })
  } else keyboard.value?.focus({ preventScroll: true })
  if (props.tab.touch) {
    emulating = true
    props.session.send('touchStart', pos)
    return
  }
  clicks = e.timeStamp - lastClick < 400 && clicks === 1 && lastClick ? 2 : 1
  lastClick = e.timeStamp
  if (e.pointerType === 'touch') {
    touch = pos
    scrolling = false
    return
  }
  mouse('mousePressed', e, pos)
  downAt = pos
}
function draw(e: PointerEvent, pos: Point) {
  if (!start || start.pointerId !== e.pointerId) return
  // Measure drift on the viewer, but draw in page coordinates, even when zoomed.
  if (
    !area.value &&
    Math.hypot(e.clientX - start.clientX, e.clientY - start.clientY) <= dragThreshold
  )
    return
  area.value = { ...start.pos, w: pos.x - start.pos.x, h: pos.y - start.pos.y }
}
function abortMark(e: PointerEvent) {
  if (start?.pointerId !== e.pointerId) return
  start = undefined
  area.value = undefined
}
function finishMark(e: PointerEvent) {
  if (!start || start.pointerId !== e.pointerId) return
  if (e.type === 'pointercancel') return abortMark(e)
  draw(e, point(e))
  const rect = area.value
  if (rect && (Math.abs(rect.w) < 3 || Math.abs(rect.h) < 3)) return abortMark(e)
  if (!props.session.send('capture', rect ? {} : start.pos)) return abortMark(e)
  start = undefined
}
function move(e: PointerEvent) {
  if (!e.isPrimary) return
  trackTap(e)
  const pos = point(e)
  if (marking.value) {
    if (start) draw(e, pos)
    else if (!capture.value && !area.value && !e.buttons) {
      inspectPoint = pos
      inspectTimer ??= setTimeout(() => {
        inspectTimer = undefined
        props.session.send('inspect', inspectPoint)
      }, 35)
    }
    return
  }
  if (e.buttons && !downAt && !touch && !emulating) return
  if (props.tab.touch) {
    if (emulating && e.timeStamp - lastMove > 14) {
      props.session.send('touchMove', pos)
      lastMove = e.timeStamp
    }
    return
  }
  if (touch) {
    if (props.actualSize) return
    const deltaX = touch.x - pos.x,
      deltaY = touch.y - pos.y
    // trackTap measures finger drift on the phone. Six remote pixels may
    // be less than two screen pixels when showing a desktop page.
    if (!tap) {
      scrolling = true
      props.session.send('mouseWheel', { ...pos, deltaX, deltaY })
      touch = pos
    }
    return
  }
  stopMove()
  const flush = () => {
    mouse('mouseMoved', e, pos)
    lastMove = e.timeStamp
  }
  const delay = 24 - (e.timeStamp - lastMove)
  if (delay > 0) moveTimer = setTimeout(flush, delay)
  else flush()
}
function up(e: PointerEvent) {
  if (!e.isPrimary) return
  if (e.button === 2 && !e.shiftKey) return
  stopMove()
  if (marking.value) return finishMark(e)
  // Escape or an outside click may have closed the annotation during this press.
  if (!downAt && !touch && !emulating) return
  trackTap(e)
  if (e.pointerType === 'touch' || e.pointerType === 'pen') props.session.refreshKeyboardMap(120)
  if (touch && !tap) scrolling = true
  if (tap) {
    tap.released = true
    if (tap.editable === undefined && props.session.keyboardAt(tap.pos)) tap.editable = true
    finishTap()
  }
  if (emulating) {
    emulating = false
    props.session.send(e.type === 'pointercancel' ? 'touchCancel' : 'touchEnd')
    return
  }
  if (e.type === 'pointercancel' && touch) {
    touch = undefined
    return
  }
  if (touch && !scrolling)
    props.session.send('mousePressed', { ...touch, button: 'left', buttons: 1, clicks: 1 })
  if (!touch || !scrolling) {
    const pos = point(e)
    if (downAt && e.button === 0 && Math.hypot(pos.x - downAt.x, pos.y - downAt.y) > 2) {
      // The throttled trailing move may have been cancelled by pointerup.
      props.session.send('mouseMoved', {
        ...pos,
        button: 'left',
        buttons: 1,
        modifiers: modifiers(e),
      })
    }
    downAt = undefined
    mouse('mouseReleased', e, pos)
    props.session.readSelection(pos)
  }
  touch = undefined
}
function wheel(e: WheelEvent) {
  if (marking.value) return
  props.session.refreshKeyboardMap(120)
  const pos = point(e)
  stopMove()
  if (!props.tab.touch) cursorTimer = setTimeout(() => props.session.send('cursor', pos), 90)
  const scale = e.deltaMode === 1 ? 18 : e.deltaMode === 2 ? props.tab.height : 1
  props.session.send('mouseWheel', {
    ...pos,
    deltaX: e.deltaX * scale,
    deltaY: e.deltaY * scale,
    modifiers: modifiers(e),
  })
}
let forwardedText = ''
function key(e: KeyboardEvent) {
  forwardedText = ''
  if (marking.value || e.isComposing || e.keyCode === 229) return
  if ((e.ctrlKey || e.metaKey) && e.code === 'KeyV') return
  if ((e.ctrlKey || e.metaKey) && e.code === 'KeyC' && selected.value) {
    e.preventDefault()
    if (e.type === 'keydown') void copy(selected.value)
    return
  }
  e.preventDefault()
  const text =
    e.type === 'keydown' && !e.ctrlKey && !e.metaKey && !e.altKey
      ? e.key.length === 1
        ? e.key
        : e.key === 'Enter'
          ? '\r'
          : ''
      : ''
  forwardedText = text
  props.session.send(e.type === 'keydown' ? 'keyDown' : 'keyUp', {
    key: e.key,
    code: e.code,
    keyCode: e.keyCode,
    text,
    modifiers: modifiers(e),
  })
  if (e.type === 'keyup' && !['Control', 'Meta', 'Shift', 'Alt'].includes(e.key))
    props.session.readSelection()
}
function insert(e: Event) {
  if ((e as InputEvent).isComposing || !keyboard.value) return
  const text = keyboard.value.value
  // Some input sources send a separate character event after a handled
  // keydown. Paste, IME commits and soft keyboards still need insertText.
  if (
    text &&
    !marking.value &&
    (text !== forwardedText || (e as InputEvent).inputType !== 'insertText')
  )
    props.session.send('text', { text })
  forwardedText = ''
  keyboard.value.value = ''
}
</script>
<template>
  <div ref="root" class="surface">
    <DouContextMenu
      v-model:open="menuOpen"
      :items="items"
      :before-open="beforeMenu"
      @select="menuOpen = false"
    >
      <div
        ref="stage"
        class="stage"
        :class="{ actual: actualSize, phone }"
        @pointerdown.capture="handle"
        @pointermove.capture="handle"
        @pointerup.capture="handle"
        @pointercancel.capture="handle"
      >
        <div
          v-if="src || media.direct.value"
          ref="viewport"
          class="viewport"
          :class="{ picking: marking }"
          :style="{
            '--ratio': size.width / size.height,
            '--native': size.width + 'px',
            transform,
            cursor: marking ? 'crosshair' : tab.touch ? 'default' : session.cursor.value,
          }"
          @pointerdown.prevent="down"
          @pointermove="move"
          @pointerleave="stopMove"
          @pointerup="up"
          @pointercancel="up"
          @lostpointercapture="abortMark"
          @wheel.prevent="wheel"
          @contextmenu="
            (e) => {
              if (e.shiftKey || marking) e.preventDefault()
            }
          "
        >
          <canvas
            v-if="media.direct.value"
            v-show="media.playing.value"
            :key="media.surfaceKey.value"
            :aria-label="t('browser.live')"
            :ref="media.canvas"
            :style="videoStyle"
          />
          <img
            v-if="src && (capture || !media.playing.value)"
            draggable="false"
            :src="src"
            @load="fitFrame"
            :alt="t('browser.live')"
          />
          <textarea
            ref="keyboard"
            wrap="off"
            :aria-label="t('browser.keyboard')"
            autocomplete="off"
            autocorrect="off"
            autocapitalize="off"
            spellcheck="false"
            @keydown.stop="key"
            @keyup.stop="key"
            @input="insert"
            @compositionend="insert"
          />
          <DouPopover
            v-if="box"
            trigger="manual"
            :open="annotating"
            :teleport="root?.closest('.full-view') ? '.full-view' : 'body'"
            :width="322"
            :placement="notePlacement"
            :offset="10"
            @update:open="(open) => !open && annotating && cancel()"
          >
            <div class="box" :style="box" tabindex="-1" />
            <template #content>
              <ExcerptForm
                v-if="annotating && selection && capture"
                v-model="note"
                :compact="compact"
                :saving="saving"
                :save-label="t('browser.add')"
                @save="add"
                @cancel="cancel"
              >
                <template #source>
                  <div class="source">
                    <strong v-if="selection.tag">&lt;{{ selection.tag }}&gt;</strong>
                    <span v-else>{{ t('browser.area') }}</span>
                    <span
                      >{{ Math.round(Math.abs(selection.w)) }} ×
                      {{ Math.round(Math.abs(selection.h)) }}</span
                    >
                  </div>
                  <div class="source-url" :title="capture.info.url">{{ capture.info.url }}</div>
                </template>
              </ExcerptForm>
            </template>
          </DouPopover>
          <div
            v-if="picker"
            class="eyedropper"
            @pointerdown.prevent.stop
            @pointerup.prevent.stop="sample"
            @pointermove.stop
            @contextmenu.prevent.stop
          />
        </div>
        <span v-else>{{
          t(session.connected.value ? 'browser.loading' : 'browser.disconnected')
        }}</span>
      </div>
    </DouContextMenu>
    <div v-if="selected && !marking && !menuOpen" class="text-actions" @pointerdown.prevent>
      <DouButton size="sm" variant="ghost" @click="copy(selected)">
        <template #leading><CopyIcon /></template>
        {{ t('browser.copy') }}
      </DouButton>
      <DouButton size="sm" variant="ghost" @click="quote">
        <template #leading><QuoteIcon /></template>
        {{ t('browser.quote') }}
      </DouButton>
    </div>
  </div>
</template>
<style scoped>
.surface {
  position: relative;
  min-width: 0;
  display: flex;
  flex: 1;
  flex-direction: column;
  min-height: 0;
}
.text-actions {
  position: absolute;
  top: 10px;
  left: 50%;
  transform: translateX(-50%);
  display: flex;
  gap: 2px;
  padding: 4px;
  background: var(--dou-color-bg-surface);
  border: 1px solid var(--dou-color-border);
  border-radius: 10px;
  box-shadow: 0 3px 12px #0002;
  white-space: nowrap;
}
.stage {
  flex: 1;
  min-height: 0;
  display: grid;
  place-items: center;
  background: var(--dou-color-bg-muted);
  container-type: size;
  color: var(--dou-color-text-secondary);
  font-size: 13px;
}
.viewport {
  position: relative;
  overflow: hidden;
  width: min(100cqw, calc(100cqh * var(--ratio)));
  aspect-ratio: var(--ratio);
  touch-action: none;
  user-select: none;
}
.viewport img,
.viewport canvas {
  max-width: none;
  max-height: none;
  object-fit: fill;
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  pointer-events: none;
}
.stage.phone {
  overflow: clip;
  touch-action: none;
}
.actual {
  overflow: auto;
  overscroll-behavior: contain;
  place-items: safe center;
}
.actual .viewport {
  width: var(--native);
}
.eyedropper {
  position: absolute;
  inset: 0;
  cursor: crosshair;
  touch-action: none;
}
.actual .viewport:not(.picking) {
  touch-action: pan-x pan-y;
}
textarea {
  font-size: 16px;
  opacity: 0;
  pointer-events: none;
  position: absolute;
  box-sizing: border-box;
  border: 0;
  padding: 0;
  margin: 0;
  overflow: hidden;
  resize: none;
  line-height: 1;
  left: clamp(0px, var(--ime-x, 50%), 100% - 1px);
  top: clamp(0px, var(--ime-y, 50%), 100% - var(--ime-height, 16px));
  width: clamp(1px, 100% - var(--ime-x, 50%), 20em);
  height: var(--ime-height, 16px);
}
.box {
  position: absolute;
  outline: 2px solid #e33f31;
  box-shadow: 0 0 0 3px white;
  background: #e33f3110;
  pointer-events: none;
}
.source {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 8px;
  font-size: var(--dou-font-size-sm);
}
.source span:last-child {
  flex: none;
  color: var(--dou-color-text-secondary);
}
.source strong,
.source-url {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.source-url {
  margin-top: -6px;
  color: var(--dou-color-text-secondary);
  font-size: var(--dou-font-size-sm);
}
</style>
