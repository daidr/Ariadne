<script setup lang="ts">
import { DouAlert, DouDescriptions, DouDescriptionsItem, DouSpinner, DouText } from 'dou-ui'
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { api, ApiError, type DataUsage, type StorageSnapshot } from '../api'
import { formatBytes } from '../bytes'
import { locale, t, tm } from '../i18n'

const usage = ref<DataUsage | null>(null)
defineProps<{ storage: StorageSnapshot | null; measuring: boolean }>()
const error = ref<string | null>(null)
const controller = new AbortController()
const { signal } = controller
onBeforeUnmount(() => controller.abort())

const message = (cause: unknown) =>
  cause instanceof ApiError ? tm(cause.localized) : String(cause)

onMounted(async () => {
  try {
    const data = await api.getDataUsage(false, signal)
    if (!signal.aborted) usage.value = data
  } catch (cause) {
    if (!signal.aborted) error.value = message(cause)
  }
})

const time = (at: number) =>
  new Date(at).toLocaleString(locale.value, {
    year: 'numeric',
    month: 'numeric',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  })
</script>

<template>
  <div class="data">
    <DouAlert v-if="error" tone="danger" closable @close="error = null">{{ error }}</DouAlert>
    <div v-if="!usage" class="data-loading"><DouSpinner /></div>
    <template v-else>
      <DouDescriptions :columns="1" layout="horizontal" label-width="120px">
        <DouDescriptionsItem :label="t('data.home')">
          <DouText size="sm" class="data-path">{{ usage.home }}</DouText>
        </DouDescriptionsItem>
        <DouDescriptionsItem :label="t('data.database')">
          {{ formatBytes(usage.database) }}
        </DouDescriptionsItem>
        <DouDescriptionsItem :label="t('data.plugins')">
          <span
            v-if="storage?.managed != null"
            :title="
              storage.logical
                ? time(storage.measuredAt)
                : `${t('data.allocatedHint')}\n${time(storage.measuredAt)}`
            "
          >
            {{
              t(storage.logical ? 'data.logicalSize' : 'data.allocatedSize', {
                size: formatBytes(storage.managed),
              })
            }}
          </span>
          <DouSpinner v-else-if="measuring" size="sm" />
          <template v-else>{{ t('data.sizeUnknown') }}</template>
        </DouDescriptionsItem>
      </DouDescriptions>
    </template>
  </div>
</template>

<style scoped>
.data {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.data-loading {
  display: grid;
  place-items: center;
  padding: 24px 0;
}

.data-path {
  overflow-wrap: anywhere;
  font-family: var(--dou-font-family-mono);
  user-select: text;
  -webkit-user-select: text;
}
</style>
