<script setup lang="ts">
import {
  DouConfigProvider,
  DouLayout,
  DouLayoutAside,
  DouLayoutMain,
  DouSplitter,
  DouToastViewport,
  useBreakpoints,
  useColorMode,
  type ComponentDefaults,
} from 'dou-ui'
import {
  computed,
  defineAsyncComponent,
  onScopeDispose,
  provide,
  ref,
  useTemplateRef,
  watch,
  watchEffect,
} from 'vue'
import { defineAsyncView } from './components/async-view'
import ConversationPanel from './components/ConversationPanel.vue'
import type { SettingsTab } from './components/ModelSettings.vue'
import ProjectList from './components/ProjectList.vue'
import ProjectSearch from './components/ProjectSearch.vue'
import StartScreen from './components/StartScreen.vue'
import UnauthorizedScreen from './components/UnauthorizedScreen.vue'
import WorkspaceHeader from './components/WorkspaceHeader.vue'
import FullView from './full/FullView.vue'
import SideLayout from './side/SideLayout.vue'
import { activePlugin } from './plugin-config'
import { previewFile } from './files/preview'
import { douLocale, t } from './i18n'
import { highlightCodeBlock } from './highlighting/code-block'
import { closeFull, onLiveEvent, openMain, openProject, openThread, state } from './store'
import { notifyAbout } from './notify'
import {
  navigateToNotificationTarget,
  refreshPushActiveFromServer,
  syncAppBadge,
  watchServiceWorkerNavigation,
} from './push'
import { COLOR_MODE_KEY, watchThemeColor } from './color-mode'
import { sheetOpen, useShortcuts } from './shortcuts'
import { knowledgeOpen } from './knowledge'
import { openSettingsKey } from './open-settings'
import { useSidebarLayout } from './sidebar-layout'
import { foldLayoutKey, usePwaEnvironment } from './pwa'
import { useStreamStatusToast } from './stream-toast'
import { resolveWorkspaceLayout, resolveWorkspacePanes } from './workspace-layout'
import { useWorkspaceRouting } from './workspace-routing'

// Puts data-dou-theme on <html>, so the theme's background, text colour and font cover the page.
useColorMode({ storageKey: COLOR_MODE_KEY })
onScopeDispose(watchThemeColor())
onLiveEvent(notifyAbout)
useWorkspaceRouting()
useShortcuts()
useStreamStatusToast()
const { duoRail, fold, insets, standalone } = usePwaEnvironment()
const mountedDuoRail = useTemplateRef<InstanceType<typeof DuoSafeAreaRail>>('mountedDuoRail')
const duoRailVisible = computed(() => !!mountedDuoRail.value)
provide(foldLayoutKey, fold)
// The DouUI useFloating patch uses these live insets even for panels teleported to body.
provide('dou-floating-insets', insets)

const douDefaults: ComponentDefaults = {
  DouCodeBlock: {
    highlight: highlightCodeBlock,
  },
}

const settingsOpen = ref(false)
const settingsTab = ref<SettingsTab>('models')
function openSettings(tab: SettingsTab = 'models') {
  settingsTab.value = tab
  settingsOpen.value = true
}
provide(openSettingsKey, openSettings)

const breakpoints = useBreakpoints()
const layoutMode = computed(() => resolveWorkspaceLayout(breakpoints))
const isNarrow = computed(() => layoutMode.value === 'narrow')
const isMedium = computed(() => layoutMode.value === 'medium')
const isWide = computed(() => layoutMode.value === 'wide')
const compactActions = computed(() => !breakpoints.lg)
const unauthorized = computed(() => state.stream === 'unauthorized')

const {
  size: projectSize,
  min: projectMin,
  max: projectMax,
  collapsed: projectsCollapsed,
  save: saveProjectSidebar,
} = useSidebarLayout('projects')

const projectsPopoverOpen = ref(false)
const mediumSideCollapsed = ref(false)
const panes = computed(() =>
  resolveWorkspacePanes({
    mode: layoutMode.value,
    workspaceLevel: state.workspaceLevel,
    projectsCollapsed: projectsCollapsed.value,
    mediumSideCollapsed: mediumSideCollapsed.value,
  }),
)

function toggleProjectSidebar(collapsed: boolean) {
  if (isWide.value) projectsCollapsed.value = collapsed
}

function toggleMediumSide() {
  if (isMedium.value) mediumSideCollapsed.value = !mediumSideCollapsed.value
}

const coordinator = useTemplateRef<InstanceType<typeof ConversationPanel>>('coordinator')
const railMenuOpen = ref(false)
watch(duoRailVisible, (visible) => {
  if (!visible) railMenuOpen.value = false
})
const headerHidden = ref(false)
// Mount inside the left pane only for mobile conversations. Its containing
// block then follows splitter drags and hinge offsets without measuring either.
const floatingHeader = computed(
  () =>
    !unauthorized.value &&
    !!state.currentId &&
    !state.starting &&
    state.main.kind === 'conversation' &&
    panes.value.coordinatorVisible &&
    (isNarrow.value || (isMedium.value && (standalone.value || duoRailVisible.value))),
)
watch([layoutMode, floatingHeader], () => {
  projectsPopoverOpen.value = false
  headerHidden.value = false
})
const headerProps = computed(() => ({
  layoutMode: layoutMode.value,
  compactActions: compactActions.value,
  projectsCollapsed: projectsCollapsed.value,
  sideCollapsed: mediumSideCollapsed.value,
  unauthorized: unauthorized.value,
  duoRailVisible: duoRailVisible.value,
  onToggleProjects: () => toggleProjectSidebar(!projectsCollapsed.value),
  onToggleSide: toggleMediumSide,
  onOpenSettings: openSettings,
}))

watch(
  () => state.sideRevealNonce,
  () => {
    if (isMedium.value) mediumSideCollapsed.value = false
  },
)

// How much of the room the left pane takes; the right one holds the project or a thread.
const SPLIT_KEY = 'ariadne.split'
const split = ref(readSplit())
function readSplit() {
  try {
    const value = Number(localStorage.getItem(SPLIT_KEY))
    return value >= 30 && value <= 80 ? value : 62
  } catch {
    return 62
  }
}
watch(split, (value) => {
  try {
    localStorage.setItem(SPLIT_KEY, String(Math.round(value)))
  } catch {
    // Not remembered; the default comes back next time.
  }
})

// Align the coordinator/side divider with the physical hinge when half-folded like a book
// and the inner splitter spans the full safe width (no wide project sidebar beside it),
// without overwriting the user's saved flat-screen split preference.
const isHorizontalFold = computed(
  () =>
    !isNarrow.value &&
    !(isMedium.value && mediumSideCollapsed.value) &&
    !(isWide.value && !projectsCollapsed.value) &&
    fold.value.mode === 'horizontal' &&
    fold.value.horizontalSplitPercent !== null,
)
const contentSplit = computed({
  get: () => (isHorizontalFold.value ? fold.value.horizontalSplitPercent! : split.value),
  set: (value) => {
    if (!isHorizontalFold.value) split.value = value
  },
})

// The flow and document editors are large; load them when first opened.
const PlanMain = defineAsyncView(() => import('./plan/PlanMain.vue'))
const ArtifactsOverview = defineAsyncView(() => import('./artifacts/ArtifactsOverview.vue'))
const PulseView = defineAsyncView(() => import('./pulse/PulseView.vue'))
const ArtifactGallery = defineAsyncView(() => import('./artifacts/ArtifactGallery.vue'))
const TraceView = defineAsyncView(() => import('./trace/TraceView.vue'))
const UsageView = defineAsyncView(() => import('./usage/UsageView.vue'))

// Modal dialogs and secondary overlays are loaded lazily on first use.
const DuoSafeAreaRail = defineAsyncComponent(() => import('./components/DuoSafeAreaRail.vue'))
const KnowledgeLibrary = defineAsyncComponent(() => import('./components/KnowledgeLibrary.vue'))
const ModelSettings = defineAsyncComponent(() => import('./components/ModelSettings.vue'))
const ProjectSettings = defineAsyncComponent(() => import('./components/ProjectSettings.vue'))
const PluginConfigDialog = defineAsyncComponent(() => import('./components/PluginConfigDialog.vue'))
const ShortcutSheet = defineAsyncComponent(() => import('./components/ShortcutSheet.vue'))
const FilePreview = defineAsyncComponent(() => import('./files/FilePreview.vue'))

// Latch each overlay once opened so close animations finish cleanly and subsequent opens are instant.
const settingsMounted = ref(false)
const projectSettingsMounted = ref(false)
const pluginConfigMounted = ref(false)
const shortcutSheetMounted = ref(false)
const filePreviewMounted = ref(false)

watch(
  settingsOpen,
  (open) => {
    if (open) settingsMounted.value = true
  },
  { immediate: true },
)
watch(
  () => state.projectSettingsOpen,
  (open) => {
    if (open) projectSettingsMounted.value = true
  },
  { immediate: true },
)
watch(
  activePlugin,
  (id) => {
    if (id) pluginConfigMounted.value = true
  },
  { immediate: true },
)
watch(
  sheetOpen,
  (open) => {
    if (open) shortcutSheetMounted.value = true
  },
  { immediate: true },
)
watch(
  previewFile,
  (file) => {
    if (file) filePreviewMounted.value = true
  },
  { immediate: true },
)

// The tab says how many things wait on the user, across projects.
watchEffect(() => {
  const waiting = state.projects.reduce((sum, project) => sum + project.needsMe, 0)
  document.title = waiting ? `(${waiting}) ${t('app.name')}` : t('app.name')
  syncAppBadge(waiting)
})

watch(
  () => state.stream,
  (stream) => {
    if (stream === 'open') void refreshPushActiveFromServer()
  },
  { immediate: true },
)

onScopeDispose(
  watchServiceWorkerNavigation((target) => {
    if (target.projectId || target.threadId) {
      projectsPopoverOpen.value = false
    }
    void navigateToNotificationTarget(target, {
      currentProjectId: () => state.currentId,
      hasFullView: () => state.full !== null,
      openProject,
      openThread,
      closeFull,
      openCoordinator: () => openMain({ kind: 'conversation' }),
    })
  }),
)
</script>

<template>
  <DouConfigProvider :locale="douLocale" :defaults="douDefaults">
    <DouLayout class="app">
      <WorkspaceHeader
        v-if="!floatingHeader"
        v-bind="headerProps"
        v-model:projects-popover-open="projectsPopoverOpen"
      />
      <DouLayoutMain v-if="unauthorized" class="body main">
        <UnauthorizedScreen />
      </DouLayoutMain>
      <UsageView
        v-else-if="state.main.kind === 'usage' && panes.coordinatorVisible"
        class="body"
        :view="state.main.usage"
        :narrow="isNarrow"
      />
      <!-- The trace is a wide table with its details beside it: it takes the whole page. -->
      <TraceView
        v-else-if="state.main.kind === 'trace' && panes.coordinatorVisible"
        :conversation-id="state.main.conversationId"
        class="body"
      />
      <div v-else class="body">
        <DouSplitter
          v-model="projectSize"
          unit="px"
          :collapsed="isWide && projectsCollapsed"
          :min="projectMin"
          :max="projectMax"
          :single-pane="panes.projectSplitSinglePane"
          :aria-label="t('nav.resizeProjects')"
          class="project-split workspace-split"
          :disabled="!isWide"
          collapsible
          @update:collapsed="toggleProjectSidebar"
          @change="saveProjectSidebar"
        >
          <template #start>
            <DouLayoutAside width="100%" :bordered="false" class="project-sidebar">
              <ProjectList :compact="isNarrow" :active="panes.projectsSidebarVisible" />
            </DouLayoutAside>
          </template>
          <template #end>
            <DouLayoutMain class="main">
              <div v-if="state.main.kind === 'gallery'" class="pane">
                <ArtifactGallery :layout-mode="layoutMode" />
              </div>
              <div v-else-if="!state.currentId || state.starting" class="pane">
                <StartScreen class="start-panel" />
              </div>
              <div v-else-if="state.main.kind === 'plan' && state.planWide" class="pane">
                <PlanMain />
              </div>
              <div v-else-if="state.main.kind === 'pulse'" class="pane">
                <PulseView :layout-mode="layoutMode" />
              </div>
              <DouSplitter
                v-else
                v-model="contentSplit"
                :min="isMedium ? '320px' : 30"
                :max="80"
                :min-end="isMedium ? '280px' : undefined"
                :single-pane="panes.contentSplitSinglePane"
                :data-fold-seam="isHorizontalFold ? 'horizontal' : undefined"
                :disabled="isNarrow || (isMedium && mediumSideCollapsed) || isHorizontalFold"
                class="split workspace-split"
              >
                <template #start>
                  <div class="pane coordinator-pane">
                    <WorkspaceHeader
                      v-if="floatingHeader"
                      v-bind="headerProps"
                      v-model:projects-popover-open="projectsPopoverOpen"
                      v-model:hidden="headerHidden"
                      floating
                      :viewport="coordinator?.viewport"
                      :pinned="
                        railMenuOpen || settingsOpen || !!state.full || state.projectSettingsOpen
                      "
                    />
                    <PlanMain v-if="state.main.kind === 'plan'" />
                    <ArtifactsOverview v-else-if="state.main.kind === 'artifacts'" />
                    <ConversationPanel
                      v-else
                      ref="coordinator"
                      :floating-header="floatingHeader"
                      :key="state.currentId ?? undefined"
                      :active="panes.coordinatorVisible && !state.full"
                      :flush-right="duoRailVisible && !panes.sideVisible"
                    />
                  </div>
                </template>
                <template #end>
                  <div class="pane">
                    <SideLayout
                      :compact="isNarrow"
                      :active="panes.sideVisible && !state.full"
                      :duo-rail-visible="duoRailVisible"
                    />
                  </div>
                </template>
              </DouSplitter>
            </DouLayoutMain>
          </template>
        </DouSplitter>
      </div>
    </DouLayout>
    <DuoSafeAreaRail
      v-if="duoRail.active && !unauthorized"
      ref="mountedDuoRail"
      v-model:menu-open="railMenuOpen"
      :header-visible="floatingHeader && !headerHidden"
      :layout-mode="layoutMode"
      :projects-collapsed="projectsCollapsed"
      :side-collapsed="mediumSideCollapsed"
      :compact-height="duoRail.compactHeight"
      :unfolded-landscape="fold.mode === 'horizontal'"
      @open-projects="projectsPopoverOpen = true"
      @toggle-projects="toggleProjectSidebar(!projectsCollapsed)"
      @toggle-side="toggleMediumSide()"
      @open-settings="openSettings()"
    />
    <template v-if="!unauthorized">
      <ProjectSearch />
      <KnowledgeLibrary v-if="knowledgeOpen" />
      <ModelSettings
        v-if="settingsMounted"
        v-model:open="settingsOpen"
        v-model:tab="settingsTab"
        :layout-mode="layoutMode"
        :duo-rail-visible="duoRailVisible"
      />
      <PluginConfigDialog v-if="pluginConfigMounted" />
      <ShortcutSheet v-if="shortcutSheetMounted" />
      <ProjectSettings
        v-if="projectSettingsMounted"
        :layout-mode="layoutMode"
        :duo-rail-visible="duoRailVisible"
      />
      <FullView :compact="isNarrow" :duo-rail-visible="duoRailVisible" />
      <FilePreview v-if="filePreviewMounted" />
    </template>
    <DouToastViewport />
  </DouConfigProvider>
</template>

<style>
html,
body,
#app {
  height: 100%;
  margin: 0;
}

.app {
  height: 100%;
  box-sizing: border-box;
  padding-top: var(--ariadne-safe-top);
  padding-left: var(--ariadne-safe-left);
  padding-right: var(--ariadne-safe-right);
  background-color: var(--dou-color-bg-canvas);
}

.body {
  flex: 1;
  min-height: 0;
}

.project-split {
  --dou-splitter-line: var(--dou-color-border-subtle);
}

.project-sidebar {
  height: 100%;
}

.main {
  --dou-layout-main-padding: 0;
  display: flex;
  flex-direction: column;
  height: 100%;
  min-width: 0;
}

.split {
  flex: 1;
  min-height: 0;
}

/* Keep both panes clear of the physical fold crease in book posture. */
.split[data-fold-seam='horizontal'] > .dou-splitter__pane.is-start {
  box-sizing: border-box;
  padding-right: calc(var(--ariadne-fold-gap, 0px) / 2);
}

.split[data-fold-seam='horizontal'] > .dou-splitter__pane.is-end {
  box-sizing: border-box;
  padding-left: calc(var(--ariadne-fold-gap, 0px) / 2);
}

.pane {
  display: flex;
  flex-direction: column;
  height: 100%;
  min-width: 0;
}

.coordinator-pane {
  position: relative;
}

.workspace-split.is-single-pane .start-panel {
  overflow: auto;
  align-items: safe center;
  padding-top: 24px;
  padding-bottom: max(24px, var(--ariadne-safe-bottom));
}
</style>
