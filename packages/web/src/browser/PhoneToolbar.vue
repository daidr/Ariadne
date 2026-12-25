<script setup lang="ts">
import { shallowRef, useTemplateRef, watch, nextTick } from 'vue'
import { DouButton, DouPopover } from 'dou-ui'
import {
  ArrowLeftIcon,
  ArrowRightIcon,
  PlusIcon,
  RotateCwIcon,
  GlobeIcon,
  CloseIcon,
  VolumeIcon,
  VolumeXIcon,
} from '@dou-ui/icons'
import { t } from '../i18n'
import { tabTitle, type browserSession } from './live'
import { addressHost } from './phone'

const props = defineProps<{
  session?: ReturnType<typeof browserSession>
  audioLabel: string
  operating: boolean
}>()
defineEmits<{ history: [name: string] }>()
const open = shallowRef(false)
const bar = useTemplateRef<HTMLElement>('bar')
const list = useTemplateRef<HTMLElement>('list')
watch(list, async (el) => {
  if (el) {
    await nextTick()
    el.querySelector('[aria-current="true"]')?.scrollIntoView({ block: 'nearest' })
  }
})
function select(id: string) {
  props.session?.select(id)
  open.value = false
}
function close(id: string) {
  if (props.session?.tabs.value.length === 1) open.value = false
  props.session?.command('close', { tabId: id })
}
</script>

<template>
  <nav ref="bar" :aria-label="t('browser.title')">
    <DouButton
      v-for="action in ['back', 'forward'] as const"
      :key="action"
      variant="ghost"
      :disabled="!session?.selected.value || session.busy.value || operating"
      :aria-label="t(`browser.${action}`)"
      @click="$emit('history', action)"
    >
      <ArrowLeftIcon v-if="action === 'back'" /><ArrowRightIcon v-else />
    </DouButton>
    <DouButton
      variant="ghost"
      :disabled="!session?.connected.value || session.busy.value"
      :aria-label="t('browser.new')"
      @click="session?.command('new')"
      ><PlusIcon
    /></DouButton>
    <DouPopover
      v-model:open="open"
      trigger="click"
      placement="top-end"
      :width="336"
      :teleport="bar?.closest<HTMLElement>('[role=dialog]') ?? 'body'"
    >
      <DouButton
        class="tabs-button"
        variant="ghost"
        :aria-label="t('browser.tabs')"
        :aria-expanded="open"
        :disabled="!session?.tabs.value.length"
      >
        <span class="count">{{ session?.tabs.value.length ?? 0 }}</span>
      </DouButton>
      <template #content>
        <div v-if="session" ref="list" class="list">
          <div
            v-for="item in session.tabs.value"
            :key="item.id"
            :data-browser-tab="item.id"
            :class="{ selected: item.id === session.selected.value }"
          >
            <button
              class="choice"
              :aria-current="item.id === session.selected.value"
              @click="select(item.id)"
            >
              <GlobeIcon />
              <span
                >{{ tabTitle(item, t('browser.new')) }}
                <small v-if="item.url !== 'about:blank'">{{ addressHost(item.url) }}</small>
              </span>
            </button>
            <DouButton
              v-if="item.id === session.selected.value && item.url !== 'about:blank'"
              variant="ghost"
              :disabled="!session.media.playing.value && !session.media.fallback.value"
              :aria-label="audioLabel"
              @click="session.toggleSound()"
            >
              <VolumeXIcon
                v-if="!session.media.playing.value || session.media.muted.value"
              /><VolumeIcon v-else />
            </DouButton>
            <DouButton
              variant="ghost"
              :aria-label="t('browser.close')"
              :disabled="session.busy.value"
              @click="close(item.id)"
              ><CloseIcon
            /></DouButton>
          </div>
        </div>
      </template>
    </DouPopover>
    <DouButton
      variant="ghost"
      :aria-label="t('browser.reload')"
      :disabled="!session?.selected.value || session.busy.value || operating"
      @click="$emit('history', 'reload')"
      ><RotateCwIcon
    /></DouButton>
  </nav>
</template>

<style scoped>
nav,
.list > div,
.choice {
  display: flex;
  align-items: center;
}
nav {
  flex: none;
  border-top: 1px solid var(--dou-color-border);
  padding: 2px 8px;
  justify-content: space-around;
}
nav button,
.list button:not(.choice) {
  width: 44px;
  height: 44px;
  flex: none;
}
nav button::after,
.list button::after {
  inset: 0;
}
/* Leave room for the entire count inside DouButton's clipped label. */
.tabs-button {
  padding-inline: 0;
}
.count {
  display: grid;
  place-items: center;
  font: 600 12px/1 system-ui;
  box-sizing: border-box;
  width: 20px;
  height: 20px;
  border: 1.7px solid currentColor;
  border-radius: 6px;
}
.list {
  overflow: auto;
  max-height: min(55dvh, 420px);
  overscroll-behavior: contain;
}
.list > div {
  border-radius: 10px;
}
.selected {
  background: var(--dou-color-bg-muted);
  color: var(--dou-color-primary);
}
.choice {
  text-align: left;
  min-width: 0;
  min-height: 52px;
  flex: 1;
  gap: 10px;
  padding: 6px 8px;
  border: 0;
  background: none;
  color: inherit;
  font: inherit;
}
.choice svg {
  flex: none;
}
.choice span,
small {
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}
small {
  display: block;
  color: var(--dou-color-text-secondary);
}
</style>
