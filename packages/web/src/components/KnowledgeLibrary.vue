<script setup lang="ts">
import { computed, ref, shallowRef, watch, nextTick, onUnmounted } from 'vue'
import {
  DouButton,
  DouDialog,
  DouCollapse,
  DouCollapseItem,
  DouEmpty,
  DouInput,
  DouListbox,
  DouCard,
  DouPopconfirm,
  DouSegmentedControl,
  DouSelect,
  DouSpinner,
  DouSplitter,
  DouSwitch,
  DouTag,
  DouText,
  DouTextarea,
  toast,
  useBreakpoints,
} from 'dou-ui'
import { PlusIcon, CloseIcon } from '@dou-ui/icons'
import { DouMindMap, type MindMapExpose } from '@dou-ui/mindmap'
import '@dou-ui/mindmap/style.css'
import { api } from '../api'
import { t } from '../i18n'
import {
  entryKey,
  knowledgeOpen,
  knowledgeArtifactTarget,
  knowledgeVersion,
  knowledgeTree,
  sourceName,
  topicName,
  type Entry,
} from '../knowledge'
import {
  state,
  report,
  onLiveEvent,
  openProjectArtifact,
  openProjectMessage,
  openProjectThread,
} from '../store'

const bp = useBreakpoints()
const project = ref('all')
const projects = computed(() => state.projects.map((p) => ({ value: p.id, label: p.name })))
const options = computed(() => [
  { value: 'all', label: t('knowledge.all') },
  { value: 'personal', label: t('knowledge.personal') },
  ...projects.value,
])
const owner = (id: string) =>
  projects.value.find((p) => p.value === id)?.label ?? t('knowledge.personal')
const scope = computed(() => projects.value.find((p) => p.value === project.value)?.value ?? '')
const view = ref('list')
const views = computed(() => [
  { value: 'list', label: t('knowledge.list') },
  { value: 'map', label: t('knowledge.map') },
  { value: 'preview', label: t('knowledge.preview') },
])
const preview = computed(() => view.value === 'preview')
const query = ref('')
const selected = ref('')
const busy = ref(false)
const saving = ref(false)
const creating = ref(false)
const draft = ref('')
const target = ref('')
const entries = shallowRef<Entry[]>([])
const enabled = shallowRef<string[]>([])
const active = computed(() => entries.value.find((k) => entryKey(k) === selected.value))
const sections = ref<string[]>(['evidence'])
watch(selected, () => {
  sections.value = ['evidence']
})
const menu = computed(() =>
  entries.value.map((k) => ({
    value: entryKey(k),
    label: k.body,
    description: [
      !scope.value && owner(k.projectId),
      topicName(k.topic),
      k.evidence.length
        ? t('knowledge.evidence', { count: k.evidence.length })
        : sourceName(k.source),
    ]
      .filter(Boolean)
      .join(' / '),
  })),
)
const map = shallowRef<MindMapExpose>()
const collapsed = ref<string[]>([])
const tree = computed(() =>
  knowledgeTree(
    entries.value,
    project.value === 'all'
      ? t('knowledge.title')
      : (options.value.find((p) => p.value === project.value)?.label ?? t('knowledge.title')),
  ),
)
const width = ref(56)
const slide = computed(() => (!creating.value && !active.value ? 'start' : !bp.md ? 'end' : null))
const recipients = computed(() => projects.value.filter((p) => p.value !== active.value?.projectId))
function external(url: string) {
  return /^https?:\/\//i.test(url) ? url : undefined
}
let request = 0
let timer: ReturnType<typeof setTimeout> | undefined
async function load() {
  const current = ++request
  clearTimeout(timer)
  busy.value = true
  try {
    const items: Entry[] = []
    let before = 0
    do {
      const result = await api.listKnowledge({
        projectId: project.value === 'personal' ? 'personal' : scope.value,
        query: preview.value ? '' : query.value.trim(),
        preview: preview.value,
        before,
      })
      if (current !== request) return
      enabled.value = result.enabledProjects
      const rows = result.items.filter((k) => k.projectId)
      items.push(...result.items)
      if (preview.value || project.value === 'personal' || rows.length < 100) break
      before = rows.at(-1)!.revision
    } while (before > 0)
    entries.value = items.filter(
      (k) =>
        (project.value !== 'personal' || !k.projectId) &&
        (!preview.value || k.body.toLowerCase().includes(query.value.trim().toLowerCase())),
    )
    if (!active.value) selected.value = ''
    if (!bp.md && !query.value.trim() && !selected.value)
      collapsed.value = tree.value.children.map((group) => group.id)
  } catch (error) {
    if (current === request) {
      entries.value = []
      report(error)
    }
  } finally {
    if (current === request) busy.value = false
  }
}
watch(
  [project, preview, query],
  ([, , q], previous) => {
    request++
    clearTimeout(timer)
    selected.value = ''
    creating.value = false
    collapsed.value = []
    entries.value = []
    busy.value = true
    if (previous && q !== previous[2]) timer = setTimeout(load, 180)
    else void load()
  },
  { immediate: true },
)
const unsubscribe = onLiveEvent((event) => {
  if (
    preview.value ||
    project.value === 'personal' ||
    (scope.value && scope.value !== event.projectId)
  )
    return
  if (
    event.type === 'knowledge.extracted' ||
    event.type === 'artifact.feedback_withdrawn' ||
    event.type === 'plan.issue_unlinked'
  ) {
    clearTimeout(timer)
    timer = setTimeout(load, 120)
  }
})
onUnmounted(() => {
  unsubscribe()
  request++
  clearTimeout(timer)
})
watch([tree, map, selected, slide], async (_, __, onCleanup) => {
  const id = selected.value
  if (!map.value || (!bp.md && id)) return
  let current = true
  onCleanup(() => {
    current = false
  })
  await nextTick()
  await new Promise(requestAnimationFrame)
  if (!current || !map.value) return
  if (id) await map.value.focusNode(id)
  if (current) map.value?.fitView()
})
// Keep the newly opened branch in view on phones without shrinking every
// label to fit the width of a fully expanded tree.
watch(collapsed, async (keys, previous) => {
  if (bp.md || !map.value) return
  const opened = previous.find((id) => !keys.includes(id))
  const first = tree.value.children.find((group) => group.id === opened)?.children[0]
  await nextTick()
  if (first) await map.value?.focusNode(first.id)
  else if (keys.length === tree.value.children.length) map.value?.fitView()
})
function choose(key: string | number) {
  if (!entries.value.some((k) => entryKey(k) === key)) return
  creating.value = false
  selected.value = String(key)
}
function closeEntry() {
  creating.value = false
  selected.value = ''
}
function create() {
  draft.value = ''
  target.value = scope.value || state.currentId || projects.value[0]?.value || ''
  creating.value = true
  selected.value = ''
}
async function change(input: Parameters<typeof api.changeKnowledge>[0]) {
  if (saving.value) return
  saving.value = true
  try {
    await api.changeKnowledge(input)
    if (input.action === 'create') {
      creating.value = false
      query.value = ''
      project.value = input.projectId
    }
    if (input.action === 'convert' || input.action === 'restore') {
      selected.value = ''
      toast.success(t(input.action === 'convert' ? 'knowledge.converted' : 'knowledge.restored'))
      if (input.projectId && input.projectId === state.currentId) {
        const result = await api.listMemories(input.projectId)
        if (input.projectId === state.currentId) state.memories = result.memories
      }
    }
    await load()
  } catch (error) {
    report(error)
  } finally {
    saving.value = false
  }
}
function update(
  action: 'share' | 'convert' | 'restore' | 'forget',
  recipient?: string,
  on?: boolean,
) {
  const k = active.value
  if (!k) return
  void change({
    action,
    projectId: k.projectId,
    id: k.id,
    revision: k.revision,
    body: action === 'convert' ? k.body : undefined,
    recipient,
    enabled: on,
  })
}
async function source(projectId: string, e: Entry['evidence'][number]) {
  knowledgeOpen.value = false
  try {
    if (e.source === 'comment' || e.version) {
      knowledgeVersion.value = knowledgeArtifactTarget(e)
      await openProjectArtifact(projectId, e.sourceId)
    } else if (e.source === 'review') await openProjectThread(projectId, e.sourceId)
    else await openProjectMessage(projectId, e.conversation, e.sourceId)
  } catch (error) {
    knowledgeVersion.value = null
    report(error)
  }
}
</script>
<template>
  <DouDialog
    v-model:open="knowledgeOpen"
    :title="t('knowledge.title')"
    :width="1060"
    :fullscreen="!bp.md"
  >
    <div class="library">
      <div class="tools">
        <DouSelect
          v-model="project"
          :options="options"
          :aria-label="t('knowledge.all')"
          class="scope"
        />
        <DouInput
          v-model="query"
          clearable
          :maxlength="200"
          :placeholder="t('knowledge.search')"
          :aria-label="t('knowledge.search')"
          class="query"
        />
        <DouSegmentedControl v-model="view" :options="views" />
        <DouButton
          v-if="!preview && projects.length && project !== 'personal'"
          :disabled="saving"
          @click="create"
          ><template #leading><PlusIcon /></template>{{ t('knowledge.add') }}</DouButton
        >
      </div>
      <div v-if="scope" class="tools">
        <DouSwitch
          :model-value="enabled.includes(scope)"
          :aria-label="t('knowledge.automatic')"
          :disabled="busy || saving"
          @update:model-value="change({ action: 'configure', projectId: scope, enabled: $event })"
        />
        <DouText size="sm">{{ t('knowledge.automatic') }}</DouText>
      </div>
      <DouSplitter v-model="width" :min="32" :max="68" :single-pane="slide" class="panes">
        <template #start>
          <DouSpinner v-if="busy" />
          <DouEmpty
            v-else-if="!entries.length"
            :description="
              t(query ? 'knowledge.noResults' : preview ? 'knowledge.noPreview' : 'knowledge.empty')
            "
          />
          <DouMindMap
            v-else-if="view === 'map'"
            ref="map"
            v-model:collapsed-keys="collapsed"
            :layout="bp.md && !active && !creating ? 'both' : 'right'"
            :data="tree"
            :toolbar="{ search: false }"
            class="map"
            @node-click="choose($event.id)"
          />
          <DouListbox
            v-else
            class="entries"
            :aria-label="t('knowledge.list')"
            :options="menu"
            :model-value="selected"
            :virtual="false"
            max-height="100%"
            @change="choose(String($event))"
          >
            <template #option="{ option }"
              ><span class="statement"
                ><DouText>{{ option.label }}</DouText
                ><DouText size="sm" variant="secondary">{{ option.description }}</DouText></span
              ></template
            >
          </DouListbox>
        </template>
        <template #end>
          <section v-if="creating || active" class="detail">
            <div class="tools detail-head">
              <DouText as="h2" size="lg" weight="medium" class="query">{{
                creating
                  ? t('knowledge.add')
                  : active?.evidence.length
                    ? active.title
                    : sourceName(active?.source ?? '')
              }}</DouText>
              <DouButton
                size="sm"
                variant="ghost"
                :aria-label="t('knowledge.close')"
                @click="closeEntry"
                ><CloseIcon
              /></DouButton>
            </div>
            <template v-if="creating">
              <DouSelect
                v-model="target"
                :options="projects"
                :aria-label="t('knowledge.project')"
              />
              <DouTextarea
                v-model="draft"
                :maxlength="4000"
                :autosize="{ minRows: 5, maxRows: 12 }"
                :placeholder="t('knowledge.body')"
              />
              <DouButton
                tone="primary"
                :disabled="!draft.trim() || !target"
                :loading="saving"
                @click="change({ action: 'create', projectId: target, body: draft })"
                >{{ t('memory.save') }}</DouButton
              >
            </template>
            <template v-else-if="active">
              <div class="entry-content">{{ active.body }}</div>
              <div class="tools metadata">
                <DouText size="sm" variant="secondary">{{ owner(active.projectId) }}</DouText>
                <DouTag size="sm">{{ topicName(active.topic) }}</DouTag>
                <DouText v-if="active.updatedAt" size="sm" variant="secondary">{{
                  new Date(active.updatedAt).toLocaleDateString()
                }}</DouText>
              </div>
              <DouButton
                v-if="preview"
                :loading="saving"
                tone="primary"
                @click="update('convert')"
                >{{ t('knowledge.convert') }}</DouButton
              >
              <template v-else>
                <DouCollapse v-model="sections">
                  <DouCollapseItem
                    v-if="active.evidence.length"
                    value="evidence"
                    :title="t('knowledge.evidence', { count: active.evidence.length })"
                  >
                    <DouCard
                      v-for="(e, index) in active.evidence"
                      :key="index"
                      padding="sm"
                      class="evidence"
                    >
                      <DouText as="p">{{ e.quote }}</DouText>
                      <div class="tools">
                        <DouText size="sm" variant="secondary">{{ sourceName(e.source) }}</DouText>
                        <a
                          v-if="external(e.url)"
                          :href="external(e.url)"
                          target="_blank"
                          rel="noopener noreferrer"
                          >{{ e.title }}</a
                        >
                        <DouButton
                          v-else-if="!e.url"
                          size="sm"
                          variant="ghost"
                          tone="primary"
                          @click="source(active.projectId, e)"
                          >{{
                            e.source === 'comment'
                              ? t('knowledge.openComment')
                              : e.version
                                ? t('knowledge.version', { version: e.version })
                                : e.title || t('knowledge.open')
                          }}</DouButton
                        >
                      </div>
                    </DouCard>
                  </DouCollapseItem>
                  <DouCollapseItem
                    v-if="recipients.length"
                    value="share"
                    :title="t('knowledge.share')"
                  >
                    <div v-for="p in recipients" :key="p.value" class="tools recipient">
                      <DouText size="sm">{{ p.label }}</DouText>
                      <DouSwitch
                        :model-value="active.recipients.includes(p.value)"
                        :disabled="saving"
                        :aria-label="p.label"
                        @update:model-value="update('share', p.value, $event)"
                      />
                    </div>
                  </DouCollapseItem>
                </DouCollapse>
                <div class="tools actions">
                  <DouButton
                    v-if="active.source === 'memory' || active.source === 'instruction'"
                    size="sm"
                    variant="outline"
                    :disabled="saving"
                    @click="update('restore')"
                    >{{
                      t(active.projectId ? 'knowledge.restore' : 'knowledge.restoreGlobal')
                    }}</DouButton
                  >
                  <DouPopconfirm
                    :title="t('knowledge.forgetTitle')"
                    tone="danger"
                    :confirm-text="t('knowledge.forget')"
                    @confirm="update('forget')"
                  >
                    <DouButton size="sm" variant="ghost" tone="danger" :disabled="saving">{{
                      t('knowledge.forget')
                    }}</DouButton>
                  </DouPopconfirm>
                </div>
              </template>
            </template>
          </section>
        </template>
      </DouSplitter>
    </div>
  </DouDialog>
</template>
<style scoped>
.library,
.detail {
  display: flex;
  flex-direction: column;
  gap: 14px;
  min-width: 0;
}
.library {
  height: min(65dvh, 660px);
}
.tools {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}
.query {
  flex: 1 1 160px;
  min-width: 0;
}
.scope {
  width: 160px;
  max-width: 100%;
}
.panes {
  flex: 1;
  min-height: 0;
}
.map,
.entries,
.detail {
  height: 100%;
  width: 100%;
  min-height: 0;
}
.entries,
.detail {
  overflow: auto;
  box-sizing: border-box;
}
.detail {
  padding: 4px 4px 4px 20px;
  overflow-wrap: anywhere;
}
.detail-head {
  align-items: flex-start;
  flex-wrap: nowrap;
}
.detail h2,
.detail h3 {
  margin: 0;
}
.metadata {
  margin-top: -2px;
  gap: 8px;
}
.statement {
  display: grid;
  flex: 1;
  min-width: 0;
  gap: 4px;
  white-space: normal;
  overflow-wrap: anywhere;
  line-height: 1.55;
  padding: 4px 0 2px;
}
.evidence + .evidence {
  margin-top: 10px;
}
.evidence p {
  margin: 0 0 6px;
  white-space: pre-wrap;
  line-height: 1.65;
}
.evidence .tools {
  gap: 4px;
}
.recipient {
  padding: 6px 0;
  justify-content: space-between;
  flex-wrap: nowrap;
}
.actions {
  margin-top: auto;
  justify-content: flex-end;
}
.entry-content {
  color: var(--dou-color-text);
  display: grid;
  gap: 6px;
  white-space: pre-wrap;
  line-height: 1.7;
  font-size: 14px;
}
@media (max-width: 767px) {
  .library {
    height: calc(100dvh - 130px);
  }
  .scope {
    width: 100%;
  }
  .detail {
    padding: 0;
  }
  .tools {
    gap: 6px;
  }
}
</style>
