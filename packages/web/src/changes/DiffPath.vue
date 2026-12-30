<script setup lang="ts">
import { DouText, useElementSize } from 'dou-ui'
import { computed, useTemplateRef } from 'vue'

const props = defineProps<{ path: string }>()
const directory = computed(() => props.path.slice(0, props.path.lastIndexOf('/') + 1))
const filename = computed(() => props.path.slice(directory.value.length))
// Keep compound extensions such as .mobile.test.ts together when the stem is clipped.
const suffix = computed(() => filename.value.match(/(?<=.)(?:\.[^.]{1,8}){1,3}$/u)?.[0] ?? '')
const stemEl = useTemplateRef<InstanceType<typeof DouText>>('stem')
const suffixEl = useTemplateRef<InstanceType<typeof DouText>>('suffix')
const { width: suffixWidth } = useElementSize(() => suffixEl.value?.$el)
const { width: stemWidth } = useElementSize(() => (directory.value ? stemEl.value?.$el : null))
const reserved = computed(() => (suffix.value ? suffixWidth.value : 0))
</script>

<template>
  <span class="diff-path">
    <DouText
      v-if="directory"
      truncate
      variant="secondary"
      class="directory"
      :style="{ maxWidth: `calc(100% - ${reserved + stemWidth}px)` }"
      >{{ directory }}</DouText
    >
    <DouText ref="stem" truncate class="stem" :style="{ maxWidth: `calc(100% - ${reserved}px)` }">{{
      filename.slice(0, filename.length - suffix.length)
    }}</DouText>
    <DouText v-if="suffix" ref="suffix" truncate class="suffix">{{ suffix }}</DouText>
  </span>
</template>

<style scoped>
/* Flex items introduce line breaks when copying a selection. Keep these
   inline, reserving the actual suffix width before clipping the stem. */
.diff-path {
  min-width: 0;
  overflow: hidden;
  white-space: nowrap;
}

.directory,
.stem,
.suffix {
  display: inline-block;
  vertical-align: bottom;
  white-space: pre;
  max-width: 100%;
}
</style>
