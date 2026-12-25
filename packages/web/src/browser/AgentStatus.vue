<script setup lang="ts">
import { DouButton, DouShimmer } from 'dou-ui'
import { HandIcon } from '@dou-ui/icons'
import { t } from '../i18n'
defineEmits<{ take: [] }>()
defineProps<{ phone?: boolean }>()
</script>
<template>
  <div class="agent-status" :class="{ phone }">
    <DouShimmer role="status">{{ t('browser.operating') }}</DouShimmer>
    <DouButton :size="phone ? 'md' : 'sm'" variant="solid" @click="$emit('take')">
      <template #leading><HandIcon /></template>{{ t('browser.take') }}
    </DouButton>
  </div>
</template>
<style scoped>
.agent-status {
  display: flex;
  align-items: center;
  gap: 12px;
  --status-padding: 4px;
  padding: var(--status-padding);
  padding-left: 14px;
  font-size: 13px;
  background: var(--dou-color-bg-surface);
  border: 1px solid var(--dou-color-border);
  border-radius: calc(var(--dou-radius-control) + var(--status-padding) + 1px);
  box-shadow: 0 2px 12px #0002;
  pointer-events: auto;
}
.phone {
  flex: 1;
  justify-content: space-between;
  padding: 0 4px;
  min-width: 0;
  gap: 4px;
  border: 0;
  border-radius: 14px;
  box-shadow: none;
}
.phone [role='status'] {
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.phone button {
  flex: none;
}
</style>
