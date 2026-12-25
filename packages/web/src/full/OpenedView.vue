<script setup lang="ts">
import { defineAsyncView } from '../components/async-view'
import type { OpenedView } from '../store'

// Each brings a large editor of its own: loaded once one is opened.
const ArtifactEditor = defineAsyncView(() => import('../artifacts/ArtifactEditor.vue'))
const ChangesView = defineAsyncView(() => import('../changes/ChangesView.vue'))
const BrowserPane = defineAsyncView(() => import('../browser/BrowserPane.vue'))

/** An artifact or changes, in a tab on the right side or full screen. */
withDefaults(defineProps<{ view: OpenedView; place: 'side' | 'full'; active?: boolean }>(), {
  active: true,
})
</script>

<template>
  <ArtifactEditor v-if="view.kind === 'artifact'" :id="view.id" :place="place" />
  <BrowserPane
    v-else-if="view.kind === 'browser'"
    :key="view.threadId"
    :conversation-id="view.threadId"
    :active="active"
    :place="place"
  />
  <ChangesView
    v-else
    :thread-id="view.threadId"
    :turn="view.turn"
    :path="view.path"
    :place="place"
  />
</template>
