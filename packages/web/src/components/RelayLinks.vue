<script setup lang="ts">
import type { MessageRelay } from '@ariadne/core'
import { ChevronRightIcon } from '@dou-ui/icons'
import { DouLink, DouPopover } from 'dou-ui'
import { computed, ref } from 'vue'
import { t } from '../i18n'
import type { ShownMessage } from '../relays'
import { openMessage, threadsById } from '../store'
import StageIcon from './StageIcon.vue'

/** Link the original to its destination threads and each copy back to its original. */
const props = defineProps<{ message: ShownMessage }>()

const targets = computed(() =>
  props.message.relayedTo.flatMap((relay) => {
    const thread = threadsById.value.get(relay.threadId)
    return thread ? [{ relay, thread }] : []
  }),
)
const listing = ref(false)

function open(relay: MessageRelay) {
  listing.value = false
  void openMessage(relay.threadId, relay.messageId)
}
</script>

<template>
  <div v-if="message.relayedFrom || targets.length" class="relay-links">
    <DouLink
      v-if="message.relayedFrom"
      underline="hover"
      @click="openMessage(message.relayedFrom.conversationId, message.relayedFrom.messageId)"
    >
      {{ t('message.relayedFrom') }}
      <template #trailing><ChevronRightIcon /></template>
    </DouLink>
    <DouLink v-else-if="targets.length === 1" underline="hover" @click="open(targets[0]!.relay)">
      {{ t('message.relayedTo') }}
      <template #trailing><ChevronRightIcon /></template>
    </DouLink>
    <DouPopover v-else v-model:open="listing" trigger="click" placement="bottom-end">
      <DouLink underline="hover">
        {{ t('message.relayedToMany', { count: targets.length }) }}
        <template #trailing><ChevronRightIcon /></template>
      </DouLink>
      <template #content>
        <div class="relayed-list">
          <DouLink
            v-for="{ relay, thread } in targets"
            :key="relay.messageId"
            underline="hover"
            @click="open(relay)"
          >
            <template #leading>
              <StageIcon :stage="thread.stage" :pull-request-state="thread.pullRequest?.state" />
            </template>
            {{ thread.title }}
          </DouLink>
        </div>
      </template>
    </DouPopover>
  </div>
</template>

<style scoped>
.relay-links {
  font-size: var(--dou-font-size-sm);
}
.relayed-list {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 8px;
}
</style>
