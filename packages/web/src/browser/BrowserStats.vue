<script setup lang="ts">
import { computed, onMounted, onBeforeUnmount, shallowRef, watch } from 'vue'
import { DouButton, toast, useClipboard } from 'dou-ui'
import { CloseIcon } from '@dou-ui/icons'
import { t } from '../i18n'
import type { tabMedia } from './media'
import { rates, type Sample } from './meter'

const props = defineProps<{
  media: ReturnType<typeof tabMedia>
  width: number
  height: number
  compact?: boolean
}>()
const expanded = shallowRef(false)
defineEmits<{ close: [] }>()
const sample = computed(() => props.media.stats.value)
const history = shallowRef<NonNullable<ReturnType<typeof rates>>[]>([])
let timer: ReturnType<typeof setInterval>
let previous: Sample | undefined
watch(sample, (next) => {
  const delta = next && previous && rates(next, previous)
  history.value = delta ? [...history.value.slice(-29), delta] : []
  previous = next
})
onMounted(() => {
  props.media.sampleStats()
  timer = setInterval(() => props.media.sampleStats(), 1000)
})
onBeforeUnmount(() => clearInterval(timer))
const protocol = computed(() => {
  const transport = props.media.active.value
  if (transport) return transport === 'webtransport' ? 'WebTransport' : 'WebSocket'
  return props.media.fallback.value ? 'WebSocket · JPEG' : t('browser.connecting')
})
const host = location.hostname
const dimensions = (w: number, h: number) => (w && h ? w + ' × ' + h : '—')
const rows = computed(() => {
  const s = sample.value
  const codec = s?.codec || (s?.png ? 'PNG' : '—')
  return [
    [t('browser.statsTransport'), protocol.value],
    [t('browser.statsHost'), host],
    [t('browser.statsViewport'), dimensions(props.width, props.height)],
    [t('browser.statsResolution'), s ? dimensions(s.width, s.height) : '—'],
    [t('browser.statsCodecs'), codec + (s?.audio ? ' / Opus' : '')],
    [t('browser.statsSkipped'), s?.sequence ? s.sequence - s.shown + ' / ' + s.sequence : '—'],
    [t('browser.statsBytes'), s ? ((s.video + s.audio) / 1048576).toFixed(2) + ' MiB' : '—'],
  ]
})
function bitrate(n: number) {
  return n >= 1e6 ? (n / 1e6).toFixed(2) + ' Mbps' : (n / 1000).toFixed(1) + ' Kbps'
}
const charts = computed(() =>
  (['fps', 'video', 'audio'] as const).map((key) => {
    const values = history.value.map((v) => v[key])
    const last = values.at(-1)
    const peak = Math.max(1, ...values)
    const points = values
      .map((v, i) => `${(30 - values.length + i) * 5},${(21 - (v * 19) / peak).toFixed(1)}`)
      .join(' ')
    return {
      key,
      label: t(
        (
          {
            fps: 'browser.statsFps',
            video: 'browser.statsVideo',
            audio: 'browser.statsAudio',
          } as const
        )[key],
      ),
      value: last === undefined ? '—' : key === 'fps' ? last.toFixed(1) + ' FPS' : bitrate(last),
      points,
    }
  }),
)
const clipboard = useClipboard()
function report() {
  return JSON.stringify(
    {
      host,
      protocol: protocol.value,
      viewport: [props.width, props.height],
      totals: sample.value,
      ratesPerSecond: history.value,
    },
    null,
    2,
  )
}
async function copy() {
  try {
    await clipboard.copy(report())
    toast.success(t('statusBar.copied'))
  } catch {
    toast.danger(t('thread.copyFailed'))
  }
}
function download() {
  const link = document.createElement('a')
  link.download = 'ariadne-stream.json'
  link.href = URL.createObjectURL(new Blob([report()], { type: 'application/json' }))
  link.click()
  setTimeout(() => URL.revokeObjectURL(link.href), 1000)
}
</script>
<template>
  <aside v-if="compact && !expanded" class="stats summary" @contextmenu.stop @wheel.stop>
    <button :aria-label="t('browser.stats')" @click="expanded = true">
      {{ charts[0]?.value }} · {{ charts[1]?.value }}
    </button>
    <DouButton variant="ghost" size="sm" :aria-label="t('view.close')" @click="$emit('close')"
      ><CloseIcon
    /></DouButton>
  </aside>
  <aside v-else class="stats" :aria-label="t('browser.stats')" @contextmenu.stop @wheel.stop>
    <header>
      <button v-if="compact" class="collapse" @click="expanded = false">
        {{ t('browser.stats') }}
      </button>
      <strong v-else>{{ t('browser.stats') }}</strong>
      <DouButton variant="ghost" size="sm" :aria-label="t('view.close')" @click="$emit('close')"
        ><CloseIcon
      /></DouButton>
    </header>
    <dl>
      <template v-for="[label, value] in rows" :key="label">
        <dt>{{ label }}</dt>
        <dd :title="value">{{ value }}</dd>
      </template>
      <template v-for="chart in charts" :key="chart.key">
        <dt>{{ chart.label }}</dt>
        <dd class="metric">
          <svg viewBox="0 0 145 23" preserveAspectRatio="none" aria-hidden="true">
            <path d="M0 21H145" stroke="currentColor" opacity=".18" />
            <polyline
              :points="chart.points"
              stroke="currentColor"
              stroke-width="1.5"
              fill="none"
              stroke-linejoin="round"
              vector-effect="non-scaling-stroke"
            />
          </svg>
          <span>{{ chart.value }}</span>
        </dd>
      </template>
    </dl>
    <footer>
      <span>{{ t('browser.statsHistory') }}</span>
      <DouButton size="xs" variant="ghost" @click="copy">{{ t('browser.copy') }}</DouButton>
      <DouButton size="xs" variant="ghost" @click="download">{{
        t('filePreview.download')
      }}</DouButton>
    </footer>
  </aside>
</template>
<style scoped>
.stats {
  position: absolute;
  z-index: 1;
  top: 10px;
  right: 10px;
  width: min(364px, 100% - 20px);
  max-height: calc(100% - 20px);
  overflow: auto;
  overscroll-behavior: contain;
  box-sizing: border-box;
  background: rgba(25, 26, 29, 0.92);
  border: 1px solid #ffffff28;
  box-shadow: 0 5px 24px #0002;
  border-radius: 12px;
  color: #fafafa;
  font-size: 12px;
  font-variant-numeric: tabular-nums;
  scrollbar-width: thin;
  user-select: text;
}
header {
  display: grid;
  grid-template-columns: 1fr auto 1fr;
  align-items: center;
  position: sticky;
  top: 0;
  background: #212225;
  border-bottom: 1px solid #ffffff20;
  padding: 6px 8px;
  font-size: 13px;
}
.summary {
  display: flex;
  align-items: center;
  width: auto;
  padding: 2px 5px;
}
.summary button:first-child,
.collapse {
  border: 0;
  background: none;
  color: inherit;
  font: inherit;
  min-height: 34px;
  padding: 0 10px;
}
.summary button::after {
  inset: 0;
}
header strong,
.collapse {
  grid-column: 2;
  font-weight: 600;
}
header button {
  justify-self: end;
}
.stats button {
  color: inherit;
}
.stats button:hover,
footer button {
  background: #ffffff16;
}
dl {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr);
  align-items: center;
  gap: 5px 16px;
  padding: 12px 16px;
  margin: 0;
}
dt {
  color: #c0c1c6;
}
dd {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  margin: 0;
}
.metric {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 7em;
  align-items: center;
  gap: 8px;
  text-align: right;
}
.metric svg {
  width: 100%;
  height: 23px;
  color: #bccbff;
}
.metric:nth-last-child(3) svg {
  color: #82dcc4;
}
.metric:last-child svg {
  color: #fbca84;
}
footer {
  display: flex;
  align-items: center;
  gap: 8px;
  border-top: 1px solid #ffffff20;
  padding: 8px 12px;
  font-size: 12px;
}
footer span {
  margin-right: auto;
  color: #c0c1c6;
}
</style>
