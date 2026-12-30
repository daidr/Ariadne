<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, useTemplateRef, watch } from 'vue'
import type { PluginDraft, PluginDraftModel } from '@ariadne/proto'
import {
  DouButton,
  DouDialog,
  DouSplitter,
  DouChatInput,
  DouChatMessage,
  DouChatSuggestions,
  DouSlider,
  DouSegmentedControl,
  DouTag,
  DouText,
  DouDropdown,
  DouDropdownItem,
  DouDropdownRadioGroup,
  toast,
} from 'dou-ui'
import {
  CloseIcon,
  CloudCheckIcon,
  FileCodeIcon,
  EyeIcon,
  SparklesIcon,
  RefreshIcon,
  RotateCcwIcon,
  PaperclipIcon,
  CpuIcon,
  ChevronDownIcon,
  GlobeIcon,
  AlertCircleIcon,
} from '@dou-ui/icons'
import { DouCodeEditor, DouCodeDiff } from '@dou-ui/code'
import '@dou-ui/code/style.css'
import { t } from '../i18n'
import { useCodeLanguage } from '../highlighting/code-language'
import { codeEditorWorker } from '../highlighting/code-worker-pool'
import ConversationStatusBar from './ConversationStatusBar.vue'
import { usePluginDraft } from './use-plugin-draft'

const props = defineProps<{ draft: PluginDraft; models: PluginDraftModel[] }>()
const emit = defineEmits<{ close: []; published: [] }>()
const {
  draft,
  source,
  dirty,
  changed,
  busy,
  saveFailed,
  conflict,
  oldCode,
  prompt,
  sending,
  diagnostic,
  speed,
  view,
  name,
  items,
  ready,
  checking,
  retry,
  flush,
  resolve,
  edit,
  publish,
  send,
  stop,
} = usePluginDraft(props.draft, () => emit('published'))
const { language } = useCodeLanguage(() => 'plugin.lua')
const media = window.matchMedia('(max-width: 839px)')
const mobile = ref(media.matches)
const resize = () => {
  mobile.value = media.matches
}
media.addEventListener('change', resize)
onBeforeUnmount(() => media.removeEventListener('change', resize))
const pane = ref('preview')
const width = ref(56)
const editor = useTemplateRef('editor')
const messages = useTemplateRef('messages')
const model = ref((props.models.find((m) => m.preferred) ?? props.models[0])?.id ?? '')
const label = computed(() => props.models.find((m) => m.id === model.value)?.label)
const comparison = computed(() => conflict.value?.source ?? draft.value.active)
const showDiff = computed(
  () => !!conflict.value || (!!comparison.value && comparison.value !== source.value),
)
const tabs = computed(() => [
  ...(mobile.value ? [{ label: t('plugins.both'), value: 'preview' }] : []),
  { label: t('plugins.code'), value: 'code' },
  ...(showDiff.value ? [{ label: t('plugins.diff'), value: 'diff' }] : []),
])
const previewOptions = computed(() => [
  { label: t('plugins.active'), value: 'active' },
  { label: t('plugins.draft'), value: 'draft' },
])
const tab = computed({
  get: () => (!mobile.value && pane.value === 'preview' ? 'code' : pane.value),
  set: (v) => {
    pane.value = v
  },
})
const suggestions = computed(() =>
  diagnostic.value
    ? [t('plugins.fix')]
    : [t('plugins.threshold'), t('plugins.precision'), t('plugins.icon')],
)
const detail = computed(() => {
  const line = Number(diagnostic.value.match(/(?:plugin\.lua:|line:?\s*)(\d+)/)?.[1])
  if (!line) return null
  const lines = source.value.split('\n')
  if (line > lines.length) return null
  const from = lines.slice(0, line - 1).reduce((n, l) => n + l.length + 1, 0)
  return { line, from, to: from + lines[line - 1]!.length }
})
const markers = computed(() =>
  detail.value
    ? [
        {
          from: detail.value.from,
          to: detail.value.to,
          severity: 'error' as const,
          message: diagnostic.value,
        },
      ]
    : [],
)
const status = computed(() => {
  if (saveFailed.value) return t('plugins.unsaved')
  if (dirty.value) return t('plugins.saving')
  if (checking.value) return t('plugins.checking')
  if (!changed.value && draft.value.active) return t('plugins.hidden')
  return ready.value ? t('plugins.savedTested') : t('plugins.saved')
})
const sample = computed(() =>
  [
    { id: 'builtin.ttft', providerId: 'builtin.ttft', text: 'TTFT 0.8s', icon: 'bolt' },
    { id: 'builtin.context', providerId: 'builtin.context', text: 'Ctx 42%', icon: 'layers' },
    { id: 'builtin.branch', providerId: 'builtin.branch', text: 'main', icon: 'git-branch' },
  ].map((item) => ({
    ...item,
    tone: 'neutral' as const,
    align: 'left' as const,
    dot: false,
    streaming: false,
  })),
)
watch(conflict, (v) => {
  if (v) pane.value = 'diff'
})
watch(showDiff, (v) => {
  if (!v && pane.value === 'diff') pane.value = 'code'
})
watch(
  [draft, sending],
  async () => {
    await nextTick()
    if (messages.value) messages.value.scrollTop = messages.value.scrollHeight
  },
  { immediate: true },
)
if (draft.value.failure) toast.danger(t('plugins.rolledBack', { reason: draft.value.failure }))
function resetSpeed() {
  speed.value = 16.4
  retry.value++
}
async function locate() {
  pane.value = 'code'
  await nextTick()
  if (detail.value) editor.value?.select(detail.value.from, detail.value.to)
  editor.value?.focus()
}
async function close() {
  if (busy.value) return
  if (await flush()) emit('close')
}
async function submit(text: string) {
  await send(text, model.value)
}
</script>
<template>
  <DouDialog
    open
    fullscreen
    :closable="false"
    :close-on-mask="false"
    :aria-label="name"
    class="studio-dialog"
    @update:open="(v) => !v && close()"
  >
    <div class="studio" data-plugin-studio>
      <header class="row header">
        <DouText weight="medium" truncate>{{ name }}</DouText
        ><DouTag v-if="!mobile" size="sm" variant="outline">{{
          t('plugins.capability.statusBars')
        }}</DouTag>
        <div class="space" />
        <DouText
          v-if="!mobile && (changed || !draft.visible)"
          class="row state"
          size="sm"
          variant="secondary"
          ><CloudCheckIcon v-if="!dirty && !saveFailed" />{{ status }}</DouText
        >
        <DouButton
          v-if="draft.canRestore"
          variant="ghost"
          size="sm"
          :aria-label="draft.hasPrevious ? t('plugins.restore') : t('plugins.undo')"
          :title="draft.hasPrevious ? t('plugins.restore') : t('plugins.undo')"
          :disabled="busy || !!conflict"
          @click="publish('restore')"
          ><RotateCcwIcon
        /></DouButton>
        <DouButton size="sm" :disabled="!ready || !changed || busy" @click="publish('apply')">{{
          !changed && draft.active
            ? draft.visible
              ? t('plugins.applied')
              : t('plugins.loaded')
            : t('plugins.apply')
        }}</DouButton>
        <DouButton
          size="sm"
          variant="ghost"
          :disabled="busy"
          :aria-label="t('view.close')"
          @click="close"
          ><CloseIcon
        /></DouButton>
      </header>
      <div v-if="conflict" class="row problem">
        <DouText size="sm">{{ t('plugins.conflict') }}</DouText>
        <div class="space" />
        <DouButton size="sm" variant="outline" @click="resolve(false)">{{
          t('plugins.theirs')
        }}</DouButton
        ><DouButton size="sm" @click="resolve(true)">{{ t('plugins.mine') }}</DouButton>
      </div>
      <div v-else-if="saveFailed" class="row problem">
        <DouButton size="sm" variant="ghost" tone="danger" @click="emit('close')">{{
          t('plugins.discard')
        }}</DouButton>
        <DouText size="sm">{{ t('plugins.unsaved') }}</DouText
        ><DouButton size="sm" variant="outline" @click="flush()">{{
          t('conversation.retry')
        }}</DouButton>
      </div>
      <DouSegmentedControl v-if="mobile" v-model="tab" class="tabs" :options="tabs" size="sm" />
      <DouSplitter
        v-model="width"
        class="work"
        min="390px"
        min-end="370px"
        :single-pane="mobile ? (tab === 'preview' ? 'end' : 'start') : null"
      >
        <template #start>
          <div class="col pane">
            <div v-if="!mobile" class="row filebar">
              <FileCodeIcon class="accent" /><DouText weight="medium">plugin.lua</DouText>
              <div class="space" />
              <DouSegmentedControl v-if="showDiff" v-model="tab" :options="tabs" size="sm" />
            </div>
            <DouCodeDiff
              v-if="tab === 'diff' && showDiff"
              mode="inline"
              class="code"
              :original="comparison"
              :model-value="source"
              :language="language"
              :worker="codeEditorWorker()"
              :sync-highlight-lines="200"
              :bordered="false"
              wrap
            />
            <DouCodeEditor
              v-else
              ref="editor"
              class="code"
              :model-value="source"
              :readonly="busy || !!conflict"
              :language="language"
              :worker="codeEditorWorker()"
              :diagnostics="markers"
              :sync-highlight-lines="200"
              :bordered="false"
              aria-label="plugin.lua"
              wrap
              line-numbers
              @update:model-value="edit"
            />
            <div v-if="diagnostic && (mobile || view === 'active')" class="row problem">
              <DouButton tone="danger" variant="ghost" size="sm" @click="locate"
                ><template #leading><AlertCircleIcon /></template
                >{{
                  detail ? t('plugins.line', { line: detail.line }) : t('plugins.testFailed')
                }}</DouButton
              ><DouText size="sm" truncate :title="diagnostic">{{ diagnostic }}</DouText>
            </div>
          </div>
        </template>
        <template #end>
          <div class="col pane">
            <section class="col preview">
              <div class="row">
                <EyeIcon /><DouText weight="medium">{{ t('plugins.preview') }}</DouText>
                <div class="space" />
                <DouSegmentedControl
                  v-if="changed && draft.active"
                  v-model="view"
                  size="sm"
                  :options="previewOptions"
                />
              </div>
              <div v-if="diagnostic && view === 'draft'" class="col diagnostic">
                <DouButton size="sm" tone="danger" variant="ghost" @click="locate"
                  ><template #leading><AlertCircleIcon /></template
                  >{{
                    detail ? t('plugins.line', { line: detail.line }) : t('plugins.testFailed')
                  }}</DouButton
                ><DouText size="sm">{{ diagnostic }}</DouText>
              </div>
              <div v-else class="conversation-input" inert>
                <DouChatInput model-value="" :placeholder="t('thread.placeholder')"
                  ><template #actions
                    ><DouButton size="sm" variant="ghost"><PaperclipIcon /></DouButton
                    ><DouButton size="sm" variant="ghost"><GlobeIcon /></DouButton
                    ><DouButton size="sm" variant="ghost"
                      ><template #leading><CpuIcon /></template
                      >{{ label?.split(' / ').at(-1) ?? t('thread.model')
                      }}<template #trailing><ChevronDownIcon /></template></DouButton></template
                ></DouChatInput>
                <ConversationStatusBar
                  conversation-id="preview"
                  thread-id="preview"
                  :preview-items="[...sample, ...items]"
                />
              </div>
              <div v-if="!diagnostic || view === 'active'" class="row speed">
                <DouText size="sm" variant="secondary">{{ t('plugins.sample') }}</DouText
                ><DouSlider
                  v-model="speed"
                  class="space"
                  :min="0"
                  :max="60"
                  :step="0.1"
                  :aria-label="t('plugins.sample')"
                  :format="(v) => `${v.toFixed(1)} t/s`"
                  size="sm"
                /><DouButton
                  size="sm"
                  variant="ghost"
                  :aria-label="t('plugins.reset')"
                  @click="resetSpeed"
                  ><RefreshIcon
                /></DouButton>
              </div>
            </section>
            <section class="col chat">
              <div class="row">
                <SparklesIcon class="accent" /><DouText weight="medium">{{
                  t('plugins.chat')
                }}</DouText>
                <div class="space" />
                <DouButton
                  v-if="oldCode !== undefined"
                  size="sm"
                  variant="ghost"
                  :disabled="busy"
                  @click="edit(oldCode!)"
                  >{{ t('plugins.revert') }}</DouButton
                >
              </div>
              <div ref="messages" class="col messages" aria-live="polite">
                <DouChatMessage
                  v-for="(m, i) in draft.messages"
                  :key="i"
                  :sender="m.role === 'user' ? 'user' : 'assistant'"
                  :parts="[{ type: 'text', text: m.text }]"
                />
                <template v-if="sending"
                  ><DouChatMessage
                    sender="user"
                    :parts="[{ type: 'text', text: sending }]"
                  /><DouText variant="secondary" size="sm">{{
                    t('plugins.pending')
                  }}</DouText></template
                >
              </div>
              <div class="col composer">
                <DouChatSuggestions
                  v-if="model && !busy && !conflict"
                  :items="suggestions"
                  @select="submit"
                />
                <DouChatInput
                  v-model="prompt"
                  :placeholder="model ? t('plugins.ask') : t('plugins.noModel')"
                  :min-rows="2"
                  :max-rows="4"
                  :loading="!!sending"
                  :disabled="!model || !!conflict"
                  :can-submit="!!prompt.trim() && !busy"
                  @submit="submit"
                  @stop="stop"
                >
                  <template #actions>
                    <DouDropdown v-if="model" placement="top-start"
                      ><DouButton size="sm" variant="ghost" :title="label"
                        ><template #leading><CpuIcon /></template
                        ><DouText size="sm" class="model" truncate>{{ label }}</DouText
                        ><template #trailing><ChevronDownIcon /></template></DouButton
                      ><template #menu
                        ><DouDropdownRadioGroup v-model="model"
                          ><DouDropdownItem v-for="m in models" :key="m.id" :value="m.id">{{
                            m.label
                          }}</DouDropdownItem></DouDropdownRadioGroup
                        ></template
                      ></DouDropdown
                    >
                  </template>
                </DouChatInput>
              </div>
            </section>
          </div>
        </template>
      </DouSplitter>
    </div>
  </DouDialog>
</template>
<style scoped>
.studio-dialog {
  --dou-dialog-padding: 0;
}
.studio,
.col {
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
}
.studio,
.pane {
  height: 100%;
  overflow: hidden;
}
.studio {
  box-sizing: border-box;
  padding: var(--ariadne-safe-top) var(--ariadne-safe-right) var(--ariadne-safe-bottom)
    var(--ariadne-safe-left);
}
.row {
  display: flex;
  align-items: center;
  gap: 9px;
  min-width: 0;
}
.row > svg {
  width: 18px;
  height: 18px;
  flex: none;
}
.space,
.work,
.code,
.messages,
.chat {
  flex: 1;
  min-width: 0;
  min-height: 0;
}
.header,
.filebar,
.preview,
.problem {
  border-bottom: 1px solid var(--dou-color-border-subtle);
}
.header {
  box-sizing: border-box;
  height: 48px;
  padding-inline: 20px 12px;
  flex: none;
}
.state {
  gap: 6px;
  margin-inline-end: 6px;
}
.accent {
  color: var(--dou-color-primary-text);
}
.filebar {
  padding-inline: 22px;
  height: 52px;
  margin-bottom: 12px;
  flex: none;
}
.code {
  --dou-code-editor-font-size: 14px;
  --dou-code-editor-line-height: 24px;
}
.tabs {
  margin: 10px auto;
  flex: none;
}
.preview {
  background: var(--dou-color-bg-canvas);
  padding: 16px;
  gap: 14px;
  flex: none;
}
.preview > .row {
  padding-inline: 8px;
}
.conversation-input {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}
.speed {
  gap: 16px;
}
.chat {
  padding: 20px;
  gap: 16px;
}
.messages {
  gap: 16px;
  overflow: auto;
}
.composer {
  gap: 12px;
  margin-inline: -4px;
}
.model {
  max-width: min(204px, 52vw);
}
.problem {
  padding: 8px 14px;
  flex-wrap: wrap;
}
.diagnostic {
  gap: 8px;
  align-items: flex-start;
  min-height: 94px;
  max-height: 140px;
  overflow: auto;
  overflow-wrap: anywhere;
}
@media (max-width: 839px) {
  .header {
    height: 46px;
    padding-inline: 12px 6px;
    gap: 6px;
  }
  .preview,
  .chat {
    padding: 14px 16px;
    gap: 10px;
  }
  .preview > .row {
    padding: 0;
  }
  .code {
    --dou-code-editor-font-size: 13px;
    --dou-code-editor-line-height: 22px;
  }
  .problem {
    gap: 4px;
  }
}
@media (max-height: 620px) {
  .pane {
    overflow: auto;
  }
  .chat {
    min-height: 280px;
  }
  .preview,
  .chat {
    padding-block: 10px;
    gap: 10px;
  }
}
</style>
