<script setup lang="ts">
import type { BackgroundView } from '@ariadne/core'
import { DouButton, DouCodeBlock, DouLink, DouText } from 'dou-ui'
import { StopIcon } from '@dou-ui/icons'
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { api } from '../api'
import { t } from '../i18n'
import { report, state, stopBackground } from '../store'
import { elapsedText } from './command-text'

/**
 * A command the thread left running in the background (a dev server, a watcher), in its
 * task popover: what it is and for how long, and the address it serves at when it named one
 * (a dev server), to open the thread's work in the browser. Opened, it streams the end of its
 * output over ConnectRPC while open, and can be stopped.
 */
const props = defineProps<{ threadId: string; command: BackgroundView }>()

const now = ref(Date.now())
const clock = setInterval(() => (now.value = Date.now()), 1000)
const elapsed = computed(() => elapsedText(now.value - props.command.startedAt))

// The address without its scheme and a bare trailing slash: `localhost:5173`.
const served = computed(() => props.command.url?.replace(/^https?:\/\//, '').replace(/\/$/, ''))

const tail = ref('')
const stopping = ref(false)
let activeController: AbortController | null = null
let unmounted = false
let finished = props.command.result !== null

async function follow() {
  if (unmounted) return
  activeController?.abort()
  const controller = new AbortController()
  activeController = controller
  try {
    for await (const snapshot of api.streamCommandOutput(
      props.threadId,
      props.command.id,
      controller.signal,
    )) {
      if (unmounted || activeController !== controller) return
      tail.value = snapshot.tail
      if (snapshot.command.result !== null) {
        finished = true
      }
    }
  } catch (error) {
    if (!unmounted && activeController === controller && !controller.signal.aborted) {
      report(error)
    }
  } finally {
    if (activeController === controller) {
      activeController = null
    }
  }
}
void follow()
watch(
  () => state?.stream,
  (status, previous) => {
    // The old output RPC can still be unwinding when the event stream reconnects.
    if (status === 'open' && previous === 'lost' && !finished) {
      void follow()
    }
  },
)
onBeforeUnmount(() => {
  unmounted = true
  clearInterval(clock)
  activeController?.abort()
  activeController = null
})

async function stop() {
  stopping.value = true
  try {
    await stopBackground(props.threadId, props.command.id)
  } finally {
    stopping.value = false
  }
}
</script>

<template>
  <div class="background">
    <div class="background-head">
      <DouText size="sm" class="background-command" :title="command.command"
        >$ {{ command.command }}</DouText
      >
      <span class="background-time">{{ elapsed }}</span>
      <DouButton
        variant="ghost"
        tone="danger"
        size="sm"
        :aria-label="t('command.stop')"
        :title="t('command.stop')"
        :loading="stopping"
        @click="stop"
      >
        <StopIcon />
      </DouButton>
    </div>
    <DouLink v-if="command.url" :href="command.url" external class="background-url">{{
      served
    }}</DouLink>
    <div class="background-output">
      <DouCodeBlock v-if="tail" :code="tail" wrap streaming :max-height="240" />
      <DouText v-else variant="tertiary" size="sm" class="background-empty">{{
        t('command.noOutput')
      }}</DouText>
    </div>
  </div>
</template>

<style scoped>
.background {
  display: flex;
  flex-direction: column;
  gap: 8px;
  min-width: 0;
  min-height: 0;
}

.background-url {
  flex: none;
  font-size: var(--dou-font-size-sm);
}

.background-time {
  flex: none;
  color: var(--dou-color-text-tertiary);
  font-variant-numeric: tabular-nums;
}

.background-head {
  display: flex;
  flex: none;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.background-command {
  min-width: 0;
  flex: 1;
  overflow: hidden;
  font-family: var(--dou-font-family-mono);
  text-overflow: ellipsis;
  white-space: nowrap;
  user-select: text;
  -webkit-user-select: text;
}

.background-output {
  min-width: 0;
}

.background-empty {
  display: block;
  padding: 12px 0;
}
</style>
