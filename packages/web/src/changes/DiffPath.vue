<script setup lang="ts">
import { DouText } from 'dou-ui'
import { computed } from 'vue'

const props = defineProps<{ path: string }>()
const directory = computed(() => props.path.slice(0, props.path.lastIndexOf('/') + 1))
const filename = computed(() => props.path.slice(directory.value.length))
// Keep compound extensions such as .mobile.test.ts together when the stem is clipped.
const suffix = computed(() => filename.value.match(/(?<=.)(?:\.[^.]{1,8}){1,3}$/u)?.[0] ?? '')
</script>

<template>
  <span class="diff-path">
    <DouText v-if="directory" truncate variant="secondary" class="directory">{{
      directory
    }}</DouText>
    <DouText truncate>{{ filename.slice(0, filename.length - suffix.length) }}</DouText>
    <DouText v-if="suffix" truncate class="suffix">{{ suffix }}</DouText>
  </span>
</template>

<style scoped>
.diff-path {
  display: flex;
  min-width: 0;
  white-space: nowrap;
}

.directory {
  flex-shrink: 100;
}

.suffix {
  flex: none;
  max-width: 70%;
}
</style>
