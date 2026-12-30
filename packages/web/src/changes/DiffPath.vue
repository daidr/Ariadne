<script setup lang="ts">
import { DouText, useElementSize } from 'dou-ui'
import { computed, ref, useTemplateRef, watch } from 'vue'

const props = defineProps<{ path: string }>()
const directory = computed(() => props.path.slice(0, props.path.lastIndexOf('/') + 1))
const filename = computed(() => props.path.slice(directory.value.length))
// Keep compound extensions such as .mobile.test.ts together when the stem is clipped.
const suffix = computed(() => filename.value.match(/(?<=.)(?:\.[^.]{1,8}){1,3}$/u)?.[0] ?? '')
const stem = computed(() => filename.value.slice(0, filename.value.length - suffix.value.length))

const root = useTemplateRef<HTMLElement>('root')
const stemEl = useTemplateRef<HTMLElement>('stem')
const suffixEl = useTemplateRef<HTMLElement>('suffix')
const stemWidth = ref(0)
const suffixWidth = ref(0)

// Measure the inline text independently of the clipped boxes. The file tree
// can be inside a scaling popover, so convert its bounds back to layout pixels.
const { width } = useElementSize(root)
watch(
  [width, () => props.path],
  () => {
    const bounds = root.value?.getBoundingClientRect().width
    if (!bounds || !width.value) return
    const toLayout = width.value / bounds
    stemWidth.value = (stemEl.value?.getBoundingClientRect().width ?? 0) * toLayout
    suffixWidth.value = (suffixEl.value?.getBoundingClientRect().width ?? 0) * toLayout
  },
  { flush: 'post' },
)
</script>

<template>
  <span
    ref="root"
    class="diff-path"
    :style="{
      '--stem-width': `${stemWidth}px`,
      '--suffix-width': `${suffixWidth}px`,
    }"
  >
    <DouText v-if="directory" truncate variant="secondary" class="directory">{{
      directory
    }}</DouText>
    <DouText truncate class="stem"
      ><span ref="stem">{{ stem }}</span></DouText
    >
    <DouText v-if="suffix" truncate class="suffix"
      ><span ref="suffix">{{ suffix }}</span></DouText
    >
  </span>
</template>

<style scoped>
/* Flex items introduce line breaks when copying a selection. Keep these inline. */
.diff-path {
  --stem-reserve: min(50%, 3em);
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
}

.directory {
  max-width: calc(100% - var(--stem-width) - var(--suffix-width));
}

/* Leave room for the start of the name even when the extension alone could
   fill the row. Short stems such as the 'a' in a.test.ts need only their own width. */
.stem {
  max-width: max(var(--stem-reserve), 100% - var(--suffix-width));
}

.suffix {
  max-width: calc(100% - min(var(--stem-reserve), var(--stem-width)));
}
</style>
