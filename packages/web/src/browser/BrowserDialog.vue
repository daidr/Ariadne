<script setup lang="ts">
import { shallowRef } from 'vue'
import { DouButton, DouDialog, DouInput } from 'dou-ui'
import { t } from '../i18n'
import type { PageDialog } from './live'
import BrowserPicker from './BrowserPicker.vue'

const props = defineProps<{ dialog: PageDialog }>()
const emit = defineEmits<{ answer: [id: number, accept: boolean, text: string] }>()
const text = shallowRef(props.dialog.default)
function answer(accept: boolean) {
  emit(
    'answer',
    props.dialog.id,
    accept,
    accept && props.dialog.type === 'prompt' ? text.value : '',
  )
}
</script>

<template>
  <BrowserPicker
    v-if="dialog.picker"
    :picker="dialog.picker"
    :origin="dialog.origin"
    @answer="(accept, value) => emit('answer', dialog.id, accept, value)"
  />
  <DouDialog
    v-else
    :open="true"
    :title="t(dialog.type === 'beforeunload' ? 'browser.leavePage' : 'browser.pageDialog')"
    :width="420"
    :close-on-mask="false"
    centered
    @update:open="(open) => !open && answer(dialog.type === 'alert')"
  >
    <form class="page-dialog" @submit.prevent="answer(true)">
      <bdi v-if="dialog.origin" class="origin">{{ dialog.origin }}</bdi>
      <div class="message" dir="auto">{{ dialog.message }}</div>
      <DouInput
        v-if="dialog.type === 'prompt'"
        v-model="text"
        :maxlength="8192"
        :aria-label="t('browser.reply')"
        autocomplete="off"
        autofocus
        @focus="($event.target as HTMLInputElement).select()"
      />
    </form>
    <template #footer>
      <DouButton v-if="dialog.type !== 'alert'" variant="outline" @click="answer(false)">{{
        t('settings.cancel')
      }}</DouButton>
      <DouButton :autofocus="dialog.type !== 'prompt'" @click="answer(true)">{{
        t(dialog.type === 'beforeunload' ? 'browser.leave' : 'browser.ok')
      }}</DouButton>
    </template>
  </DouDialog>
</template>
<style scoped>
.page-dialog {
  display: grid;
  gap: 14px;
  min-width: 0;
  overflow-wrap: anywhere;
}
.origin {
  color: var(--dou-color-text-secondary);
  font-size: 13px;
}
.message {
  white-space: pre-wrap;
  max-height: 40dvh;
  overflow: auto;
  user-select: text;
}
</style>
