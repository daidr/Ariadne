<script setup lang="ts">
import { BracesIcon } from '@dou-ui/icons'
import { DouButton, DouPopover } from 'dou-ui'
import { ref } from 'vue'
import { t } from '../i18n'

const emit = defineEmits<{ select: [token: string] }>()

const open = ref(false)

const REQUEST_VARIABLES = [
  { key: 'session_id', token: '{{session_id}}', labelKey: 'settings.var.session_id' },
  {
    key: 'conversation_id',
    token: '{{conversation_id}}',
    labelKey: 'settings.var.conversation_id',
  },
  { key: 'project_id', token: '{{project_id}}', labelKey: 'settings.var.project_id' },
  { key: 'turn_id', token: '{{turn_id}}', labelKey: 'settings.var.turn_id' },
  { key: 'role', token: '{{role}}', labelKey: 'settings.var.role' },
  { key: 'model', token: '{{model}}', labelKey: 'settings.var.model' },
] as const

function pick(token: string, close: () => void) {
  emit('select', token)
  close()
}
</script>

<template>
  <DouPopover v-model:open="open" trigger="click" placement="bottom-end" :width="264">
    <DouButton size="xs" variant="ghost" class="req-vars-trigger" @mousedown.prevent @click.stop>
      <template #leading><BracesIcon /></template>
      {{ t('settings.variables') }}
    </DouButton>
    <template #content="{ close }">
      <div class="req-vars-list" role="menu" :aria-label="t('settings.variables')">
        <button
          v-for="item in REQUEST_VARIABLES"
          :key="item.key"
          type="button"
          class="req-vars-item"
          role="menuitem"
          @mousedown.prevent
          @click="pick(item.token, close)"
        >
          <code class="req-vars-token">{{ item.token }}</code>
          <span class="req-vars-label">{{ t(item.labelKey) }}</span>
        </button>
      </div>
    </template>
  </DouPopover>
</template>

<style scoped>
.req-vars-trigger {
  flex: none;
  color: var(--dou-color-text-secondary);
  font-weight: var(--dou-font-weight-regular);
}

.req-vars-list {
  display: flex;
  flex-direction: column;
  gap: 2px;
  margin: -6px -8px;
}

.req-vars-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  width: 100%;
  padding: 6px 8px;
  border: 0;
  border-radius: var(--dou-radius-control);
  background: transparent;
  color: var(--dou-color-text);
  font: inherit;
  font-size: var(--dou-font-size-sm);
  line-height: 1.4;
  text-align: left;
  cursor: pointer;
  transition: background-color var(--dou-motion-duration-fast) var(--dou-motion-easing);
}

.req-vars-item:hover,
.req-vars-item:focus-visible {
  background: var(--dou-color-bg-muted);
  outline: none;
}

.req-vars-token {
  font-family: var(--dou-font-family-mono);
  font-size: 12px;
  color: var(--dou-color-text);
  white-space: nowrap;
}

.req-vars-label {
  color: var(--dou-color-text-secondary);
  font-size: 12px;
  white-space: nowrap;
}
</style>
