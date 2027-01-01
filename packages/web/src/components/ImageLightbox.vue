<script setup lang="ts">
import { ref, computed, nextTick, watch, onBeforeUnmount } from 'vue'
import { DouDialog, DouButton, DouTooltip, DouPopover, DouText, toast } from 'dou-ui'
import {
  MessagePlusIcon,
  ChevronLeftIcon,
  ChevronRightIcon,
  CloseIcon,
  FlipHorizontalIcon,
  FlipVerticalIcon,
  MaximizeIcon,
  RotateCcwIcon,
  RotateCwIcon,
  ZoomInIcon,
  ZoomOutIcon,
} from '@dou-ui/icons'
import { useImageViewport } from './use-image-viewport'
import ExcerptForm from './ExcerptForm.vue'
import { t } from '../i18n'
import { type Draft, MAX_IMAGE_NOTES, MAX_IMAGE_NOTE_PIXELS } from './attachments'
import type { ImageNote } from '@ariadne/core'
import { projectSelection, type Box } from './image-selection'
const props = defineProps<{
  images: Draft[]
  noteIndex?: number
  noteCount?: number
  history: boolean
  disabled: boolean
}>()
const failed = ref(false)
const selected = ref<Box>()
const open = defineModel<boolean>('open', { required: true }),
  index = defineModel<number>('index', { default: 0 }),
  emit = defineEmits<{ closed: []; add: [r: ImageNote, editing: boolean] }>()
const stage = ref<HTMLElement | null>(null),
  image = ref<HTMLImageElement | null>(null)
const viewport = useImageViewport({ stage, image }),
  { zoomBy, scale, rotate, flip, transformStyle, reset, turn, mirror } = viewport
const viewportWidth = ref(innerWidth),
  compact = ref(innerWidth <= 640),
  marking = ref(false),
  outline = ref<Box>(),
  visible = ref(false),
  text = ref(''),
  existing = ref(false),
  readonly = computed(() => props.history && existing.value)
const active = computed(() => props.images[index.value]),
  single = computed(() => props.images.length < 2)
const selection = computed(() =>
  props.noteIndex === undefined ? undefined : active.value?.imageNotes?.[props.noteIndex],
)
const rectStyle = computed(
  () =>
    outline.value && {
      left: outline.value.x + 'px',
      top: outline.value.y + 'px',
      width: outline.value.w + 'px',
      height: outline.value.h + 'px',
    },
)
const place = computed(() => {
  const r = outline.value
  if (!r) return 'bottom'
  if (!compact.value) {
    if (r.x > 360) return 'left'
    if (innerWidth - r.x - r.w > 360) return 'right'
  }
  return r.y + r.h / 2 < innerHeight / 2 ? 'bottom' : 'top'
})
function project(r: Box, inverse: boolean) {
  return projectSelection(
    r,
    image.value!.getBoundingClientRect(),
    rotate.value,
    flip.value,
    inverse,
  )
}
let ready = false
function opened() {
  ready = true
  loaded()
}
watch(open, () => (ready = false))
function loaded() {
  viewport.reclamp()
  if (ready && selection.value && !visible.value && open.value && image.value?.naturalWidth) {
    existing.value = true
    marking.value = !props.history
    selected.value = selection.value
    outline.value = project(selection.value, false)
    text.value = selection.value.note
    visible.value = true
  }
}
function clear() {
  selected.value = undefined
  outline.value = undefined
  marking.value = false
  visible.value = false
  existing.value = false
  text.value = ''
  first = latest = undefined
}
function canAdd() {
  const img = image.value
  if (!img?.naturalWidth) return false
  if (img.naturalWidth * img.naturalHeight > MAX_IMAGE_NOTE_PIXELS) {
    toast.danger(t('lightbox.tooLarge'))
    return false
  }
  if ((props.noteCount ?? 0) >= MAX_IMAGE_NOTES) {
    toast.danger(t('lightbox.tooMany', { max: MAX_IMAGE_NOTES }))
    return false
  }
  return true
}
function submit() {
  if (!selected.value || readonly.value || props.disabled) return
  if (!existing.value && !canAdd()) return
  emit('add', { ...selected.value, note: text.value.trim() }, existing.value)
  clear()
  open.value = false
}
function toggle() {
  if (props.disabled || failed.value) return
  const next = !marking.value
  if (next && !canAdd()) return
  if (next && (moving.value || settling.value)) cancelSwipe()
  clear()
  marking.value = next
}
function resize() {
  viewportWidth.value = innerWidth
  compact.value = innerWidth <= 640
  viewport.reclamp()
  if (visible.value)
    requestAnimationFrame(() => {
      if (image.value && selected.value) outline.value = project(selected.value, false)
    })
}
window.addEventListener('resize', resize)
onBeforeUnmount(() => window.removeEventListener('resize', resize))
const direction = ref(1),
  shift = ref(0),
  moving = ref(false),
  settling = ref(false),
  neighbor = computed(() => props.images[index.value + direction.value])
let timer = 0,
  first: PointerEvent | undefined,
  latest: PointerEvent | undefined,
  pan = false,
  multi = false,
  far = false,
  mask = false
const fingers = new Set<number>()
onBeforeUnmount(() => clearTimeout(timer))
const pagingLocked = computed(() => marking.value || visible.value)
function cancelSwipe() {
  clearTimeout(timer)
  shift.value = 0
  settling.value = moving.value = false
  pan = multi = far = mask = false
  fingers.clear()
  viewport.cancelGestures()
}
function clearAll() {
  failed.value = false
  cancelSwipe()
  clear()
  reset()
}
watch([open, index], () => {
  clearAll()
  nextTick(() => {
    if (open.value && image.value?.complete) loaded()
  })
})
function jump(delta: number) {
  if (!pagingLocked.value && props.images[index.value + delta]) index.value += delta
}
function down(e: PointerEvent) {
  if (e.button !== 0 || settling.value) return
  if (visible.value) {
    clear()
    return
  }
  if (marking.value && !image.value?.naturalWidth) return
  fingers.add(e.pointerId)
  if (e.isTrusted) stage.value?.setPointerCapture?.(e.pointerId)
  // A second contact always transfers ownership to the viewport, even mid-selection.
  if (fingers.size > 1) {
    multi = true
    shift.value = 0
    moving.value = false
    outline.value = undefined
    if (!pan && latest) viewport.stageListeners.onPointerdown(latest)
    pan = true
    first = undefined
    viewport.stageListeners.onPointerdown(e)
    return
  }
  mask = e.target === stage.value
  far = false
  first = latest = e
  pan = !marking.value
  if (pan) {
    viewport.stageListeners.onPointerdown(e)
    return
  }
  const b = image.value!.getBoundingClientRect()
  // Contacts in the margins can start a pinch, but never a selection.
  if (e.clientX < b.left || e.clientY < b.top || e.clientX > b.right || e.clientY > b.bottom)
    first = undefined
}
function move(e: PointerEvent) {
  if (latest?.pointerId === e.pointerId) latest = e
  const a = first
  if (!a || a.pointerId !== e.pointerId || multi) return
  const dx = e.clientX - a.clientX,
    dy = e.clientY - a.clientY
  if (!far && Math.hypot(dx, dy) < 6) return
  // Lock the axis once. Zoomed images belong to pan, never the gallery.
  if (!far)
    moving.value =
      !marking.value &&
      !single.value &&
      scale.value <= 1 &&
      (compact.value || e.pointerType === 'touch') &&
      Math.abs(dx) > Math.abs(dy) * 1.15
  far = true
  if (moving.value) {
    direction.value = dx < 0 ? 1 : -1
    shift.value = neighbor.value ? dx : dx * 0.22
    return
  }
  if (!marking.value) return
  const b = image.value!.getBoundingClientRect(),
    x = Math.max(b.x, Math.min(e.clientX, b.right)),
    y = Math.max(b.y, Math.min(e.clientY, b.bottom))
  outline.value = {
    x: Math.min(x, a.clientX),
    y: Math.min(y, a.clientY),
    w: Math.abs(x - a.clientX),
    h: Math.abs(y - a.clientY),
  }
}
function up(e: PointerEvent) {
  if (!fingers.delete(e.pointerId)) return
  if (multi) {
    if (!fingers.size) multi = pan = false
    return
  }
  const a = first
  if (!a) return
  move(e)
  first = undefined
  pan = false
  if (moving.value) {
    const dx = shift.value,
      d = direction.value,
      distance = Math.abs(dx),
      speed = distance / Math.max(1, e.timeStamp - a.timeStamp),
      change = neighbor.value && (distance > innerWidth * 0.29 || (distance > 32 && speed > 0.48))
    moving.value = false
    settling.value = true
    shift.value = change ? -d * (innerWidth + 12) : 0
    timer = window.setTimeout(() => {
      if (change) jump(d)
      shift.value = 0
      settling.value = false
    }, 205)
    return
  }
  if (marking.value) {
    if (!far) outline.value = { x: a.clientX, y: a.clientY, w: 0, h: 0 }
    const rect = outline.value
    if (rect && (!far || (rect.w >= 5 && rect.h >= 5))) {
      selected.value = project(rect, true)
      visible.value = true
    } else outline.value = undefined
    return
  }
  if (!far && mask && !compact.value) open.value = false
}
function abort(e: PointerEvent) {
  if (!fingers.has(e.pointerId)) return
  fingers.clear()
  first = undefined
  moving.value = multi = pan = false
  shift.value = 0
  outline.value = undefined
  viewport.cancelGestures()
}
function action(fn: () => void) {
  if (visible.value) clear()
  fn()
}
const tools = computed(
  () =>
    [
      [t('lightbox.out'), ZoomOutIcon, () => zoomBy(-1)],
      [t('lightbox.in'), ZoomInIcon, () => zoomBy(1)],
      [t('lightbox.annotate'), MessagePlusIcon, toggle],
      [t('lightbox.left'), RotateCcwIcon, () => turn(-90)],
      [t('lightbox.right'), RotateCwIcon, () => turn(90)],
      [t('lightbox.horizontal'), FlipHorizontalIcon, () => mirror('x')],
      [t('lightbox.vertical'), FlipVerticalIcon, () => mirror('y')],
      [t('lightbox.reset'), MaximizeIcon, reset],
    ] as const,
)
function keys(e: KeyboardEvent) {
  if (e.key === 'Escape' && (marking.value || visible.value)) {
    e.preventDefault()
    e.stopPropagation()
    clear()
    return
  }
  if (
    e.altKey ||
    e.metaKey ||
    e.ctrlKey ||
    e.target instanceof HTMLTextAreaElement ||
    visible.value
  )
    return
  const key = e.key
  if (key === 'ArrowRight') jump(1)
  else if (key === 'ArrowLeft') jump(-1)
  else {
    const i = ['-', '+', null, 'R', 'r', 'h', 'v', '0'].indexOf(key)
    if (i < 0) return
    tools.value[i]![2]()
  }
  e.preventDefault()
  e.stopPropagation()
}
</script>
<template>
  <DouDialog
    v-model:open="open"
    @closed="emit('closed')"
    fullscreen
    :closable="false"
    destroy-on-close
    class="image-lightbox"
    :aria-label="t('lightbox.preview')"
    :close-on-escape="!visible && !marking"
    @opened="opened"
  >
    <div v-if="active" class="canvas" @keydown="keys">
      <div
        ref="stage"
        class="surface"
        :class="{ marking, settling }"
        @pointerdown="down"
        @pointermove="move"
        @pointerup="up"
        @pointercancel="abort"
        @lostpointercapture="abort"
        @dblclick="!marking && !visible && viewport.imageListeners.onDblclick($event)"
        @wheel="!visible && !first && viewport.stageListeners.onWheel($event)"
      >
        <img
          ref="image"
          :key="index"
          v-show="!failed"
          @error="failed = true"
          :alt="active.name"
          draggable="false"
          :src="active.url"
          @load="loaded"
          :style="{ transform: `translateX(${shift}px) ` + transformStyle }"
        />
        <span v-if="failed" class="error">{{ t('lightbox.error') }}</span>
        <img
          v-if="!single && neighbor && (moving || settling)"
          :src="neighbor.url"
          draggable="false"
          alt=""
          aria-hidden="true"
          class="next"
          :style="{
            transform: `translateX(calc(${direction * 100}vw + ${direction * 12 + shift}px))`,
          }"
        />
      </div>
      <div class="chrome">
        <DouButton
          variant="ghost"
          class="exit"
          :aria-label="t('lightbox.close')"
          @click="open = false"
          ><CloseIcon
        /></DouButton>
        <div v-if="!single" class="counter">{{ index + 1 }} / {{ images.length }}</div>
        <template v-if="!single && !compact"
          ><DouButton
            v-for="d in [-1, 1]"
            :key="d"
            variant="ghost"
            :class="d < 0 ? 'prev' : 'after'"
            :disabled="pagingLocked || !images[index + d]"
            :aria-label="d < 0 ? t('lightbox.prev') : t('lightbox.next')"
            @click="jump(d)"
            ><component :is="d < 0 ? ChevronLeftIcon : ChevronRightIcon" /></DouButton
        ></template>
        <div class="bar" role="toolbar" :aria-label="t('lightbox.toolbar')">
          <template v-for="([label, icon, fn], i) in tools" :key="label">
            <span v-if="i === 1" class="percent">{{ Math.round(scale * 100) }}%</span
            ><span v-if="[2, 3, 7].includes(i)" class="sep" />
            <DouTooltip
              :content="label"
              placement="top"
              :show-delay="550"
              :disabled="compact || visible"
              ><DouButton
                variant="ghost"
                :aria-label="label"
                :disabled="failed || (i === 2 && disabled)"
                :aria-pressed="i === 2 ? marking : undefined"
                :class="{ selected: i === 2 && marking }"
                @click="i === 2 ? toggle() : action(fn)"
                ><component :is="icon" /></DouButton
            ></DouTooltip>
          </template>
        </div>
      </div>
      <template v-if="outline"
        ><div
          class="picked"
          :class="{ dot: !outline.w && !outline.h }"
          :style="rectStyle"
          aria-hidden="true"
        />
        <DouPopover
          v-if="visible"
          trigger="manual"
          :open="true"
          :teleport="false"
          :width="Math.min(322, viewportWidth - 24)"
          :placement="place"
          :offset="16"
          @update:open="(show) => !show && clear()"
        >
          <div class="anchor" :style="rectStyle" tabindex="-1" />
          <template #content
            ><div class="region-pop" @keydown.stop @keydown.esc.stop.prevent="clear" @wheel.stop>
              <ExcerptForm
                v-model="text"
                :compact="compact"
                :readonly="readonly"
                :save-label="existing ? t('lightbox.update') : t('lightbox.add')"
                @save="submit"
                @cancel="clear"
                ><template #source
                  ><div class="which">
                    <MessagePlusIcon /><DouText weight="medium" size="sm">{{
                      existing && !readonly ? t('lightbox.edit') : t('lightbox.quote')
                    }}</DouText>
                  </div>
                  <div v-if="readonly && text" class="saved-note">{{ text }}</div></template
                ></ExcerptForm
              >
            </div></template
          >
        </DouPopover></template
      >
    </div>
  </DouDialog>
</template>
<style scoped>
:global(.image-lightbox .dou-dialog__body) {
  padding: 0;
  overflow: hidden;
}
.error {
  color: white;
}
.saved-note {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  max-height: 35vh;
  overflow: auto;
}
.canvas {
  height: 100dvh;
  width: 100%;
  background: #101113;
  position: relative;
  overflow: hidden;
}
.surface {
  position: absolute;
  inset: 0;
  display: grid;
  place-items: center;
  touch-action: none;
  user-select: none;
  -webkit-user-select: none;
  cursor: grab;
  overflow: hidden;
}
.surface.marking {
  cursor: crosshair;
}
.surface img {
  max-width: calc(100% - 100px);
  max-height: calc(100% - 166px);
  position: absolute;
  user-select: none;
  -webkit-touch-callout: none;
}
.surface .next {
  pointer-events: none;
}
.surface.settling img {
  transition: transform 0.2s cubic-bezier(0.21, 0.77, 0.25, 1);
}
.chrome {
  color: #fff;
  color-scheme: dark;
}
.chrome button {
  color: #f5f5f7;
  padding: 0;
  height: 38px;
  width: 38px;
  min-width: 0;
  flex: none;
  border-radius: 9px;
}
.chrome button:hover {
  background: #ffffff20;
}
.chrome svg {
  font-size: 21px;
}
.chrome .selected,
.chrome .selected:hover {
  background: var(--dou-color-primary, #4168ff);
  color: #fff;
}
.bar,
.chrome .exit,
.chrome .prev,
.chrome .after {
  position: absolute;
  background: #303135ed;
  border: 1px solid #ffffff14;
  box-shadow: 0 4px 20px #0002;
}
.chrome .exit {
  right: max(18px, env(safe-area-inset-right));
  top: max(16px, env(safe-area-inset-top));
  border-radius: 50%;
}
.counter {
  position: absolute;
  top: max(25px, env(safe-area-inset-top));
  left: 50%;
  transform: translateX(-50%);
  font-size: 14px;
  font-variant-numeric: tabular-nums;
  color: #f2f2f2;
  padding: 3px 10px;
  border-radius: 16px;
  background: #10111399;
  pointer-events: none;
}
.chrome .prev,
.chrome .after {
  top: 50%;
  transform: translateY(-50%);
  border-radius: 50%;
}
.chrome .prev {
  left: 12px;
}
.chrome .after {
  right: 12px;
}
.bar {
  padding: 5px;
  display: flex;
  align-items: center;
  justify-content: center;
  left: 50%;
  bottom: max(24px, env(safe-area-inset-bottom));
  transform: translateX(-50%);
  border-radius: 14px;
}
.percent {
  font-size: 13px;
  width: 52px;
  text-align: center;
  font-variant-numeric: tabular-nums;
}
.sep {
  width: 1px;
  height: 17px;
  background: #ffffff30;
  margin: 0 6px;
}
.picked,
.anchor {
  position: fixed;
  pointer-events: none;
  outline: none;
}
.picked {
  outline: 2px solid var(--dou-color-primary, #4168ff);
  background: color-mix(in srgb, var(--dou-color-primary, #4168ff) 9%, transparent);
  box-shadow: 0 0 0 3px #ffffffc9;
  border-radius: 3px;
}
.dot {
  outline: none;
  box-shadow: none;
}
.dot:after {
  content: '';
  position: absolute;
  transform: translate(-50%, -50%);
  width: 13px;
  height: 13px;
  background: var(--dou-color-primary, #4168ff);
  border: 2px solid white;
  border-radius: 50%;
  box-shadow:
    0 1px 5px #0005,
    0 0 0 5px color-mix(in srgb, var(--dou-color-primary, #4168ff) 22%, transparent);
}
.which {
  display: flex;
  align-items: center;
  gap: 7px;
  color: var(--dou-color-text-secondary);
}
.which svg {
  font-size: 17px;
}
.region-pop {
  color: var(--dou-color-text);
}
.region-pop :deep(textarea) {
  resize: none;
}
@media (max-width: 640px) {
  .surface img {
    max-width: 100%;
    max-height: calc(100% - 130px);
  }
  .bar {
    padding: 4px;
    bottom: max(18px, env(safe-area-inset-bottom));
  }
  .bar button {
    width: min(calc((88vw - 48px) / 8), 44px);
    height: 44px;
  }
  .sep {
    margin: 0 2px;
  }
  .percent {
    width: 12vw;
    font-size: 12px;
  }
  .region-pop :deep(textarea) {
    font-size: 16px;
  }
  .region-pop :deep(.actions button) {
    min-height: 44px;
  }
  .chrome .exit {
    width: 40px;
    height: 40px;
  }
}
</style>
