<script setup lang="ts">
import { computed, shallowRef } from 'vue'
import { DouButton, DouChatAttachments, DouDialog, DouTextarea, type ChatAttachment } from 'dou-ui'
import { CloseIcon } from '@dou-ui/icons'
import { t } from '../i18n'
import type { Draft } from '../components/attachments'
import ImageNoteThumbnail from '../components/ImageNoteThumbnail.vue'

const files = defineModel<Draft[]>({ required: true })
const props = defineProps<{ readonly?: boolean }>()
const emit = defineEmits<{ remove: [file: ChatAttachment]; open: [file: Draft, index?: number] }>()
const ordinary = computed({
  get: () => files.value.filter((f) => !f.browserNote),
  set: (value: Draft[]) => {
    files.value = files.value.filter((f) => f.browserNote || value.some((v) => v.uid === f.uid))
  },
})
const picks = computed(() =>
  files.value.flatMap((file): { file: Draft; index?: number }[] =>
    file.browserNote ? [{ file }] : (file.imageNotes?.map((_, index) => ({ file, index })) ?? []),
  ),
)
const editing = shallowRef<Draft>()
const note = shallowRef('')
function preview(f: Draft) {
  editing.value = f
  note.value = f.browserNote?.note ?? ''
}
function save() {
  if (editing.value?.browserNote) editing.value.browserNote.note = note.value
  editing.value = undefined
}
function remove(f: Draft, index?: number) {
  if (index !== undefined) {
    f.imageNotes?.splice(index, 1)
    return
  }
  files.value = files.value.filter((item) => item !== f)
  emit('remove', f)
}
</script>
<template>
  <DouChatAttachments
    v-if="ordinary.length"
    v-model="ordinary"
    :removable="!props.readonly"
    @open="emit('open', $event)"
    @remove="emit('remove', $event)"
  />
  <div v-if="picks.length" class="web-picks">
    <div
      v-for="({ file, index }, i) in picks"
      :key="props.readonly ? i : `${file.uid}:${index}`"
      class="web-pick"
    >
      <DouButton
        variant="outline"
        :aria-label="file.browserNote ? t('browser.preview') : undefined"
        :title="file.browserNote?.url ?? file.name"
        @click="index === undefined ? preview(file) : emit('open', file, index)"
      >
        <template #leading
          ><ImageNoteThumbnail
            v-if="index !== undefined && file.url && file.imageNotes?.[index]"
            :src="file.url"
            :note="file.imageNotes[index]!" /><img v-else :src="file.url" alt=""
        /></template>
        <span v-if="index !== undefined" class="lines"
          ><strong>{{
            file.imageNotes?.[index]?.note ||
            t(file.imageNotes?.[index]?.w ? 'lightbox.rect' : 'lightbox.point')
          }}</strong
          ><small>{{ file.name }}</small></span
        >
        <span v-else class="lines"
          ><strong>{{ file.browserNote?.note || t('browser.note') }}</strong
          ><small>{{ file.browserNote?.url }}</small></span
        >
      </DouButton>
      <DouButton
        v-if="!props.readonly"
        size="xs"
        variant="ghost"
        :aria-label="t('excerpt.remove')"
        @click="remove(file, index)"
        ><CloseIcon
      /></DouButton>
    </div>
  </div>
  <DouDialog
    v-if="editing"
    :open="true"
    :title="t('browser.note')"
    @update:open="editing = undefined"
  >
    <button
      v-if="props.readonly"
      class="zoom"
      :aria-label="t('browser.preview')"
      @click="emit('open', editing)"
    >
      <img class="preview" :src="editing.url" alt="" />
    </button>
    <img v-else class="preview" :src="editing.url" :alt="editing.name" />
    <p class="source">{{ editing.browserNote?.url }}</p>
    <p v-if="props.readonly" class="note">{{ note }}</p>
    <DouTextarea
      v-else
      v-model="note"
      :maxlength="4000"
      :placeholder="t('excerpt.optional')"
      :aria-label="t('excerpt.note')"
    />
    <template v-if="!props.readonly" #footer
      ><DouButton @click="save">{{ t('settings.save') }}</DouButton></template
    >
  </DouDialog>
</template>
<style scoped>
.web-picks {
  display: flex;
  gap: 8px;
  flex: none;
}
.web-pick {
  position: relative;
  flex: none;
  max-width: 100%;
}
.web-pick > button:first-child {
  width: 204px;
  max-width: 100%;
  border-radius: var(--dou-radius-container);
  justify-content: flex-start;
  height: var(--dou-chat-attachments-size, 56px);
  padding: 5px 28px 5px 6px;
  gap: 8px;
}
.web-pick > button + button {
  position: absolute;
  top: 2px;
  right: 2px;
}
.web-pick img,
.web-pick canvas {
  width: 52px;
  height: 38px;
  object-fit: contain;
  border: 1px solid var(--dou-color-border);
  border-radius: 5px;
}
.lines {
  display: grid;
  min-width: 0;
  gap: 1px;
  text-align: start;
  max-width: 110px;
}
.zoom {
  display: block;
  padding: 0;
  border: 0;
  background: none;
  width: 100%;
  cursor: zoom-in;
}
.note {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  user-select: text;
}
.lines > * {
  line-height: 20px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 13px;
  font-weight: 500;
}
.lines small {
  line-height: 17px;
}
.lines small,
.source {
  color: var(--dou-color-text-secondary);
  font-size: 12px;
  font-weight: 400;
  overflow-wrap: anywhere;
}
.preview {
  width: 100%;
  max-height: 50vh;
  object-fit: contain;
}
</style>
