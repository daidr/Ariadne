<script setup lang="ts">
import { computed, nextTick, shallowRef, toRef, useTemplateRef, watch } from 'vue'
import {
  ArrowLeftIcon,
  ActivityIcon,
  ArrowRightIcon,
  ArrowUpIcon,
  CloseIcon,
  GlobeIcon,
  SmartphoneIcon,
  KeyboardIcon,
  MousePointerClickIcon,
  PlusIcon,
  RotateCwIcon,
  SquareDashedIcon,
  ZoomInIcon,
  VolumeIcon,
  VolumeXIcon,
  MonitorSmartphoneIcon,
  TerminalIcon,
  MoreHorizontalIcon,
  CopyIcon,
} from '@dou-ui/icons'
import {
  DouButton,
  DouText,
  DouContextMenu,
  DouDropdown,
  toast,
  useClipboard,
  useColorMode,
  type ContextMenuItem,
} from 'dou-ui'
import ViewActions from '../full/ViewActions.vue'
import { locale, t } from '../i18n'
import { COLOR_MODE_KEY } from '../color-mode'
import { closeFull, closePane, state } from '../store'
import AgentStatus from './AgentStatus.vue'
import PhoneToolbar from './PhoneToolbar.vue'
import { addressHost, phoneViewport, usePhoneLayout } from './phone'
import { groupWith } from '../side/layout'
import { useTabReveal } from '../side/tab-reveal'
import { tabTitle, useBrowser, type BrowserTab } from './live'
import BrowserSurface from './BrowserSurface.vue'
import BrowserStats from './BrowserStats.vue'
import BrowserDialog from './BrowserDialog.vue'
import DeviceToolbar from './DeviceToolbar.vue'
import DevTools from './DevTools.vue'

const props = defineProps<{ conversationId: string; place: 'side' | 'full'; active: boolean }>()
const phone = usePhoneLayout()
const split = useTemplateRef<HTMLElement>('split')
function localViewport() {
  const el = split.value
  if (phone.value && el?.clientWidth && el.clientHeight)
    return phoneViewport(el.clientWidth, el.clientHeight, window.devicePixelRatio)
}
const active = computed(() => {
  if (
    !props.active ||
    !split.value ||
    !state.detail ||
    props.conversationId === state.detail.project.coordinatorId ||
    state.detail.project.settings?.tools?.includes('browser')
  )
    return false
  if (props.place === 'full') return true
  const key = `browser:${props.conversationId}` as const
  return !state.full && groupWith(state.side, key)?.active === key
})
const session = useBrowser(toRef(props, 'conversationId'), active, true, localViewport)
const tab = computed(() =>
  session.value?.tabs.value.find((item) => item.id === session.value?.selected.value),
)
const blank = computed(() => !tab.value || tab.value.url === 'about:blank')
const agentOperating = computed(
  () => !!tab.value && session.value?.agentActivity.value === tab.value.id,
)
const address = shallowRef('')
const editing = shallowRef(false)
const shownAddress = computed({
  get: () => (phone.value && !editing.value ? addressHost(address.value) : address.value),
  set: (value: string) => {
    address.value = value
  },
})
const field = useTemplateRef<HTMLInputElement>('address')
const surface = useTemplateRef<InstanceType<typeof BrowserSurface>>('surface')
const touchViewer = navigator.maxTouchPoints > 0
const strip = useTemplateRef<HTMLElement>('strip')
useTabReveal(
  () => strip.value,
  () => tab.value?.id,
  () => session.value?.tabs.value.length,
  '.tab.selected',
)
function scrollTabs(event: WheelEvent) {
  const el = strip.value
  if (
    !el ||
    el.scrollWidth <= el.clientWidth ||
    event.ctrlKey ||
    Math.abs(event.deltaX) >= Math.abs(event.deltaY)
  )
    return
  event.preventDefault()
  const unit = event.deltaMode === 1 ? 16 : event.deltaMode === 2 ? el.clientWidth : 1
  el.scrollLeft += event.deltaY * unit
}
const mode = shallowRef<'element' | 'area' | null>(null)
const actualSize = shallowRef(false)
// Only reattach emulation to the tab where it was explicitly requested.
// In particular, opening a link from DevTools must not resize another tab.
const deviceTab = shallowRef('')
const devices = computed({
  get: () => !!deviceTab.value && deviceTab.value === tab.value?.id,
  set: (on: boolean) => {
    deviceTab.value = on ? (tab.value?.id ?? '') : ''
  },
})
const fallbackDevices = shallowRef(false)
const bounds = shallowRef<{ x: number; y: number; width: number; height: number }>()
const dragging = shallowRef(false)
const previewStyle = computed(() => {
  if (!debugging.value || !tab.value) return undefined
  const rect = bounds.value
  if (!rect) return { height: '60%' }
  return {
    left: rect.x + 'px',
    top: rect.y + 'px',
    width: rect.width + 'px',
    height: rect.height + 'px',
    pointerEvents: dragging.value ? ('none' as const) : undefined,
  }
})
const inspector = useTemplateRef<InstanceType<typeof DevTools>>('inspector')
const picker = shallowRef(false)
const debugging = shallowRef(false)
const statistics = shallowRef(false)
watch(debugging, (open) => {
  if (!open) devices.value = false
  fallbackDevices.value = false
})
watch(devices, (enabled) => {
  if (enabled) {
    actualSize.value = false
    mode.value = null
  }
})
function pick(enabled: boolean) {
  if (enabled) mode.value = null
  picker.value = enabled
}
const menuOpen = shallowRef(false)
const { isDark } = useColorMode({ storageKey: COLOR_MODE_KEY })
const dockKey = 'ariadne.browser.dock'
function readDock() {
  try {
    return localStorage.getItem(dockKey) === 'right'
  } catch {
    return false
  }
}
const right = shallowRef(readDock())
function dock(toRight: boolean) {
  if (right.value === toRight) return
  right.value = toRight
  try {
    localStorage.setItem(dockKey, toRight ? 'right' : 'bottom')
  } catch {
    /* ephemeral storage */
  }
}
const media = computed(() => session.value?.media)
const audioLabel = computed(() =>
  t(
    media.value?.fallback.value
      ? 'browser.fallback'
      : media.value?.muted.value
        ? 'browser.unmute'
        : 'browser.mute',
  ),
)
function toggleDevices() {
  mode.value = null
  debugging.value = true
  devices.value = !devices.value
}
function resize(options: {
  width: number
  height: number
  touch: boolean
  mobile: boolean
  dpr?: number
}) {
  mode.value = null
  actualSize.value = false
  surface.value?.resetZoom()
  session.value?.command('viewport', options)
}
// Observe width only. Keyboard and mobile browser chrome change the height
// temporarily, and opening a preview must never take ownership of a shared tab.
watch(split, (el, _, cleanup) => {
  if (!el) return
  let width = el.clientWidth
  const observer = new ResizeObserver(() => {
    if (width === el.clientWidth) return
    width = el.clientWidth
    const current = tab.value
    if (
      !current ||
      !session.value?.phoneTabs.has(current.id) ||
      !active.value ||
      debugging.value ||
      mode.value ||
      agentOperating.value ||
      document.hidden
    )
      return
    const viewport = localViewport()
    if (viewport && current.width !== viewport.width) resize(viewport)
  })
  observer.observe(el)
  cleanup(() => observer.disconnect())
})
function updateAddress() {
  address.value = blank.value ? '' : tab.value!.url
}
watch(
  () => tab.value?.url,
  () => {
    if (!editing.value) updateAddress()
  },
  { immediate: true },
)
watch(
  () => tab.value?.id,
  () => {
    fallbackDevices.value = false
    picker.value = false
    mode.value = null
    actualSize.value = false
    editing.value = false
    updateAddress()
    void nextTick(() => {
      if (blank.value && session.value?.connected.value) field.value?.focus({ preventScroll: true })
    })
  },
  { immediate: true },
)
function navigate() {
  let url = address.value.trim()
  if (!url || !session.value) return
  if (!/^[a-z]+:\/\//i.test(url) && url !== 'about:blank')
    url = (/^(localhost|127\.|\[::1\])/.test(url) ? 'http://' : 'https://') + url
  try {
    const parsed = new URL(url)
    if (
      url !== 'about:blank' &&
      (!parsed.hostname || !['http:', 'https:', 'chrome:'].includes(parsed.protocol))
    )
      throw new Error()
  } catch {
    session.value.error.value = t('browser.invalid')
    return
  }
  editing.value = false
  mode.value = null
  field.value?.blur()
  session.value.command(tab.value ? 'open' : 'new', { url })
}
function toggle(next: 'element' | 'area') {
  field.value?.blur()
  mode.value = mode.value === next ? null : next
}
function historyAction(name: string) {
  mode.value = null
  session.value?.command(name)
}
function focusAddress() {
  mode.value = null
  editing.value = true
  void nextTick(() => field.value?.select())
}
function cancelAddress() {
  updateAddress()
  field.value?.blur()
}
function blurAddress() {
  editing.value = false
  if (phone.value) updateAddress()
}
watch(agentOperating, (operating) => {
  if (operating && phone.value) blurAddress()
})
const navigation = [
  { name: 'back', icon: ArrowLeftIcon },
  { name: 'forward', icon: ArrowRightIcon },
  { name: 'reload', icon: RotateCwIcon },
] as const
const clipboard = useClipboard()
async function copy(url: string) {
  try {
    await clipboard.copy(url)
    toast.success(t('statusBar.copied'))
  } catch {
    toast.danger(t('thread.copyFailed'))
  }
}
const target = shallowRef<BrowserTab>()
function tabMenu(event: MouseEvent) {
  const id =
    event.target instanceof Element
      ? event.target.closest<HTMLElement>('[data-browser-tab]')?.dataset.browserTab
      : undefined
  target.value = session.value?.tabs.value.find((item) => item.id === id)
  return !!target.value
}
const tabItems = computed<ContextMenuItem[]>(() => {
  const item = target.value
  if (!item) return []
  return [
    {
      key: 'new',
      label: t('browser.new'),
      icon: PlusIcon,
      run: () => session.value?.command('new'),
    },
    {
      key: 'reload',
      label: t('browser.reload'),
      icon: RotateCwIcon,
      run: () => session.value?.command('reload', { tabId: item.id }),
    },
    {
      key: 'duplicate',
      label: t('browser.duplicate'),
      icon: CopyIcon,
      run: () =>
        session.value?.command('new', {
          url: item.url,
          width: item.width,
          height: item.height,
          dpr: item.mobile ? item.dpr : undefined,
          mobile: item.mobile,
          touch: item.touch,
        }),
    },
    { key: 'url', label: t('browser.copyURL'), run: () => copy(item.url) },
    {
      key: 'close',
      label: t('browser.close'),
      icon: CloseIcon,
      divided: true,
      run: () => session.value?.command('close', { tabId: item.id }),
    },
  ]
})
const transportNames = {
  webtransport: 'WebTransport',
  websocket: 'WebSocket',
}
const transportStatus = computed(() => {
  const stream = media.value
  if (!stream || blank.value) return undefined
  const name = stream.active.value
  if (!name) return stream.fallback.value ? 'JPEG' : t('browser.connecting')
  return t('browser.streaming') + ' ' + transportNames[name]
})
const marks = computed(
  () =>
    [
      { key: 'element', label: t('browser.element'), icon: MousePointerClickIcon },
      { key: 'area', label: t('browser.area'), icon: SquareDashedIcon },
    ] as const,
)
const actions = computed<ContextMenuItem[]>(() => [
  {
    key: 'url',
    label: t('browser.copyURL'),
    icon: CopyIcon,
    disabled: blank.value,
    run: () => copy(tab.value!.url),
  },
  ...marks.value.map((tool) => ({
    ...tool,
    disabled: blank.value,
    divided: tool.key === 'element',
    checked: mode.value === tool.key,
    run: () => toggle(tool.key),
  })),
  {
    key: 'size',
    label: t(actualSize.value || surface.value?.zoomed ? 'browser.fit' : 'browser.actual'),
    icon: ZoomInIcon,
    disabled: blank.value || devices.value,
    divided: true,
    run: () => {
      if (surface.value?.zoomed) surface.value.resetZoom()
      else if (phone.value && tab.value && !actualSize.value)
        surface.value?.nativeSize(tab.value.width)
      else actualSize.value = !actualSize.value
    },
  },
  {
    key: 'devices',
    label: t('browser.devices'),
    icon: MonitorSmartphoneIcon,
    disabled: !tab.value,
    checked: devices.value,
    run: toggleDevices,
  },
  {
    key: 'debug',
    label: t('browser.devtools'),
    icon: TerminalIcon,
    disabled: !tab.value,
    divided: true,
    checked: debugging.value,
    run: () => {
      debugging.value = !debugging.value
    },
  },
  {
    key: 'stats',
    label: t('browser.stats'),
    icon: ActivityIcon,
    disabled: blank.value,
    checked: statistics.value,
    run: () => {
      statistics.value = !statistics.value
    },
  },
  ...(['auto', 'webtransport', 'websocket'] as const).map((key) => ({
    key,
    label: key === 'auto' ? t('browser.autoTransport') : transportNames[key],
    description: key === 'auto' ? transportStatus.value : undefined,
    divided: key === 'auto',
    checked: media.value?.preferred.value === key,
    run: () => session.value?.setTransport(key),
  })),
])
const moreActions = computed<ContextMenuItem[]>(() => {
  const items = actions.value.filter((item) => item.key !== 'area' && item.key !== 'element')
  if (phone.value) {
    items.splice(
      1,
      0,
      {
        key: 'keyboard',
        label: t('browser.keyboard'),
        icon: KeyboardIcon,
        disabled: blank.value || !!mode.value || agentOperating.value,
        run: () => surface.value?.focusKeyboard(),
      },
      {
        key: 'phone',
        label: t('browser.fitPhone'),
        icon: SmartphoneIcon,
        disabled:
          !tab.value || devices.value || agentOperating.value || !!session.value?.busy.value,
        run: () => {
          const viewport = localViewport()
          if (viewport && tab.value) {
            session.value?.phoneTabs.add(tab.value.id)
            resize(viewport)
          }
        },
      },
    )
  }
  return items
})
</script>

<template>
  <section class="browser" :class="{ phone }" :aria-label="t('browser.title')" data-browser-pane>
    <header v-if="!phone">
      <DouContextMenu :items="tabItems" :before-open="tabMenu">
        <div
          ref="strip"
          class="strip"
          role="tablist"
          :aria-label="t('browser.title')"
          @wheel="scrollTabs"
        >
          <div
            v-for="item in session?.tabs.value"
            :key="item.id"
            class="tab"
            :data-browser-tab="item.id"
            :class="{ selected: tab?.id === item.id }"
          >
            <button
              role="tab"
              :aria-selected="tab?.id === item.id"
              :title="item.url"
              @click="session?.select(item.id)"
            >
              <GlobeIcon aria-hidden="true" />
              <span>{{ tabTitle(item, t('browser.new')) }}</span>
            </button>
            <DouButton
              v-if="media && tab?.id === item.id && !blank"
              size="xs"
              variant="ghost"
              :disabled="!media.playing.value && !media.fallback.value"
              :aria-label="audioLabel"
              :title="audioLabel"
              @click="session?.toggleSound()"
            >
              <VolumeXIcon v-if="!media.playing.value || media.muted.value" /><VolumeIcon v-else />
            </DouButton>

            <DouButton
              size="xs"
              variant="ghost"
              :title="t('browser.close')"
              :aria-label="t('browser.close')"
              @click="session?.command('close', { tabId: item.id })"
              ><CloseIcon
            /></DouButton>
          </div>
        </div>
      </DouContextMenu>
      <DouButton
        size="sm"
        variant="ghost"
        :disabled="!session?.connected.value || session.busy.value"
        :title="t('browser.new')"
        :aria-label="t('browser.new')"
        @click="session?.command('new')"
        ><PlusIcon
      /></DouButton>
      <ViewActions :view="{ kind: 'browser', threadId: conversationId }" :place="place" />
    </header>
    <form class="nav" @submit.prevent="navigate">
      <DouButton
        v-if="phone"
        class="duo-dialog-close"
        variant="ghost"
        :aria-label="t('view.close')"
        @click="place === 'full' ? closeFull() : closePane(`browser:${conversationId}`)"
        ><CloseIcon
      /></DouButton>
      <DouButton
        v-for="action in phone ? [] : navigation"
        :key="action.name"
        size="sm"
        variant="ghost"
        :disabled="!tab || session?.busy.value"
        :aria-label="t(`browser.${action.name}`)"
        :title="t(`browser.${action.name}`)"
        @click="historyAction(action.name)"
        ><component :is="action.icon"
      /></DouButton>
      <AgentStatus v-if="phone && agentOperating" phone @take="session?.send('take')" />
      <div v-else class="address">
        <GlobeIcon /><input
          ref="address"
          v-model="shownAddress"
          spellcheck="false"
          autocomplete="off"
          inputmode="url"
          :placeholder="t('browser.url')"
          :aria-label="t('browser.url')"
          @focus="focusAddress"
          @blur="blurAddress"
          @keydown.esc.stop="cancelAddress"
        />
        <DouButton
          v-if="address && editing"
          native-type="submit"
          variant="ghost"
          size="xs"
          :aria-label="t('browser.go')"
          @pointerdown.prevent
          ><ArrowUpIcon
        /></DouButton>
        <div v-if="!blank && !editing" class="mark-tools">
          <DouButton
            v-for="tool in marks"
            :key="tool.key"
            size="xs"
            variant="ghost"
            :aria-pressed="mode === tool.key"
            :title="tool.label"
            :aria-label="tool.label"
            @click="toggle(tool.key)"
          >
            <component :is="tool.icon" />
          </DouButton>
        </div>
      </div>
      <div class="tools">
        <DouButton
          v-if="!phone && touchViewer && !blank"
          size="sm"
          variant="ghost"
          :disabled="!!mode"
          :title="t('browser.keyboard')"
          :aria-label="t('browser.keyboard')"
          @mousedown.prevent
          @click="surface?.focusKeyboard()"
          ><KeyboardIcon
        /></DouButton>
        <DouDropdown
          v-model:open="menuOpen"
          :items="moreActions"
          placement="bottom-end"
          @select="menuOpen = false"
        >
          <DouButton
            variant="ghost"
            size="sm"
            :title="t('browser.more')"
            :aria-label="t('browser.more')"
            ><MoreHorizontalIcon
          /></DouButton>
        </DouDropdown>
      </div>
    </form>
    <DeviceToolbar
      v-if="tab && devices && fallbackDevices"
      :tab="tab"
      :busy="!!session?.busy.value"
      @resize="resize"
    />
    <div ref="split" class="debug-split">
      <div v-if="session?.error.value" class="error" role="alert">
        {{ session.error.value
        }}<DouButton
          variant="ghost"
          size="xs"
          :aria-label="t('view.close')"
          @click="session.error.value = ''"
          ><CloseIcon
        /></DouButton>
      </div>
      <div class="preview" :style="previewStyle">
        <BrowserSurface
          v-if="tab && session && !blank"
          ref="surface"
          :inert="agentOperating"
          :key="tab.id"
          v-model:mode="mode"
          :tab="tab"
          :actual-size="actualSize"
          :phone="phone"
          :picker="picker"
          @color="inspector?.color($event)"
          :conversation-id="conversationId"
          :session="session"
          :actions="actions"
        />
        <div v-else class="blank">
          <GlobeIcon />
          <DouText variant="secondary">{{
            t(
              !session?.connected.value
                ? 'browser.connecting'
                : session.busy.value
                  ? 'browser.loading'
                  : 'browser.url',
            )
          }}</DouText>
        </div>
        <div v-if="agentOperating" class="agent-activity">
          <AgentStatus v-if="!phone" @take="session?.send('take')" />
        </div>
        <BrowserStats
          v-if="statistics && active && tab && media && !blank"
          v-show="!mode"
          :key="tab.id"
          :media="media"
          :compact="phone"
          :width="tab.width"
          :height="tab.height"
          @close="statistics = false"
        />
      </div>
      <DevTools
        ref="inspector"
        v-if="debugging && tab && session?.connected.value"
        :key="[tab.id, locale, isDark].join(':')"
        :dark="isDark"
        :right="right"
        :devices="devices"
        @bounds="bounds = $event"
        @drag="dragging = $event"
        @picker="pick"
        @devices="devices = $event"
        @fallback="fallbackDevices = $event"
        @open="session?.command('new', { url: $event })"
        @dock="dock"
        @close="debugging = false"
        :conversation-id="conversationId"
        :tab-id="tab.id"
      />
    </div>
    <PhoneToolbar
      v-if="phone"
      :session="session"
      :operating="agentOperating"
      :audio-label="audioLabel"
      @history="historyAction"
    />
    <BrowserDialog
      v-if="session?.dialog.value"
      :key="session.dialog.value.id"
      :dialog="session.dialog.value"
      @answer="session.answerDialog"
    />
  </section>
</template>
<style scoped>
.debug-split {
  position: relative;
  overflow: hidden;
  flex: 1;
  min-height: 0;
}
.preview {
  position: absolute;
  inset: 0;
  z-index: 1;
  overflow: hidden;
  display: flex;
  flex-direction: column;
}
.agent-activity {
  position: absolute;
  inset: 0;
  z-index: 2;
  display: flex;
  justify-content: center;
  align-items: flex-start;
  padding: 12px;
  box-shadow: inset 0 0 0 2px var(--dou-color-primary);
  pointer-events: none;
}
.browser {
  height: 100%;
  min-width: 0;
  display: flex;
  flex-direction: column;
  color: var(--dou-color-text);
  background: var(--dou-color-bg-surface);
  container-type: inline-size;
}
header,
.nav,
.tools,
.strip,
.tab,
.tab > button,
.address,
.error {
  display: flex;
  align-items: center;
  min-width: 0;
  gap: 3px;
}
header,
.nav {
  flex: none;
  padding: 6px 10px;
  border-bottom: 1px solid var(--dou-color-border);
}
header {
  background: var(--dou-color-bg-muted);
  gap: 10px;
  padding-block: 0;
  min-height: 42px;
}
header > button {
  flex: none;
}
.strip {
  flex: 0 1 auto;
  padding-block: 5px;
  overflow: auto hidden;
  overscroll-behavior-x: contain;
  scrollbar-width: none;
}
.strip::-webkit-scrollbar {
  display: none;
}
header :deep(.view-actions) {
  margin-left: auto;
}
.tab {
  box-sizing: border-box;
  flex: 0 1 210px;
  width: 210px;
  min-width: min(110px, 100%);
  padding: 2px 4px 2px 9px;
  border: 1px solid transparent;
  border-radius: var(--dou-radius-container, 8px);
  color: var(--dou-color-text-secondary);
}
.tab:hover,
.selected {
  background: var(--dou-color-bg-surface);
  color: var(--dou-color-text);
}
.selected {
  border-color: var(--dou-color-border);
  box-shadow: 0 1px 2px #00000008;
}
.tab > button:first-child {
  flex: 1;
  font: inherit;
  font-size: 13px;
  background: none;
  padding: 0;
  gap: 7px;
  color: inherit;
  cursor: pointer;
  border: 0;
  height: 26px;
}
.tab > button:not(:first-child) {
  flex: none;
}
@media (pointer: coarse) {
  /* Keep the enlarged touch target inside its own tab horizontally. */
  .tab > button:not(:first-child)::after,
  .mark-tools button::after {
    inset-inline: -1px;
  }
}
.tab span {
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}
.tab svg,
.address svg {
  flex: none;
  font-size: 16px;
}
.tab.selected > button:first-child svg,
.mark-tools button[aria-pressed='true'] {
  color: var(--dou-color-primary);
}
.tools {
  gap: 4px;
}
.mark-tools {
  display: flex;
  gap: 3px;
  flex: none;
}
.mark-tools button {
  border-radius: 50%;
}
.mark-tools button[aria-pressed='true'] {
  background: var(--dou-color-bg-surface);
  box-shadow: 0 1px 4px #0002;
}
.address {
  flex: 1;
  min-width: 75px;
  gap: 7px;
  padding: 0 4px 0 10px;
  height: 32px;
  border-radius: 18px;
  background: var(--dou-color-bg-muted);
  color: var(--dou-color-text-secondary);
  margin: 0 6px;
}
.address:focus-within {
  box-shadow: inset 0 0 0 1px var(--dou-color-primary);
}
.address input {
  background: none;
  flex: 1;
  min-width: 0;
  font: inherit;
  font-size: 13px;
  outline: none;
  border: none;
  color: var(--dou-color-text);
  user-select: text;
}
.blank {
  display: flex;
  flex: 1;
  align-items: center;
  justify-content: center;
  gap: 12px;
  flex-direction: column;
}
.blank svg {
  font-size: 36px;
  color: var(--dou-color-text-tertiary);
}
.error {
  position: absolute;
  z-index: 2;
  top: 8px;
  left: 50%;
  transform: translateX(-50%);
  width: max-content;
  max-width: calc(100% - 16px);
  max-height: calc(100% - 16px);
  overflow: auto;
  box-sizing: border-box;
  border: 1px solid var(--dou-color-border);
  border-radius: 10px;
  background: var(--dou-color-bg-surface);
  box-shadow: 0 3px 12px #0002;
  padding: 6px 12px;
  justify-content: space-between;
  color: var(--dou-color-danger);
  font-size: 13px;
  overflow-wrap: anywhere;
}
@container (max-width:580px) {
  .nav {
    flex-wrap: wrap;
    gap: 1px;
    padding: 5px;
  }
  .tools {
    gap: 1px;
  }
  .address {
    margin: 0 3px;
  }
  .tab {
    min-width: min(105px, 100%);
  }
}
@container (max-width:455px) {
  .address {
    gap: 4px;
    padding-left: 6px;
  }
  .address input {
    font-size: 16px;
  }
}
@container (max-width:375px) {
  .address > svg,
  .nav > button:nth-child(2) {
    display: none;
  }
}
.phone .nav {
  flex-wrap: nowrap;
  box-sizing: border-box;
  height: 52px;
  padding: 3px 4px;
  gap: 2px;
}
.phone .nav > button,
.phone .tools button {
  width: 44px;
  height: 44px;
  flex: none;
}
.phone .nav button::after {
  inset: 0;
}
.phone .address {
  margin: 0;
  padding: 0 2px 0 12px;
  gap: 0;
  height: 40px;
  border-radius: 20px;
}
.phone .address > svg {
  display: none;
}
.phone .address input {
  font-size: 16px;
  height: 100%;
  text-overflow: ellipsis;
}
.phone .address button {
  width: 40px;
  height: 40px;
}
.phone .mark-tools {
  gap: 0;
}
.phone .nav button :deep(svg) {
  font-size: 18px;
}
</style>
