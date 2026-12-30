<script setup lang="ts">
import {
  ActivityIcon,
  BarChartIncreasingIcon,
  CheckIcon,
  ChevronLeftIcon,
  FolderCogIcon,
  FolderIcon,
  LayersIcon,
  LayoutGridIcon,
  MenuIcon,
  PanelLeftIcon,
  PanelRightIcon,
  PlusIcon,
  SearchIcon,
  SettingsIcon,
} from '@dou-ui/icons'
import { DouBadge, DouButton, DouDivider } from 'dou-ui'
import { computed, useTemplateRef, watch } from 'vue'
import { knowledgeOpen } from '../knowledge'
import { BookOpenIcon } from '@dou-ui/icons'
import { t } from '../i18n'
import { resolveDuoBackAction } from '../pwa'
import {
  backMain,
  openGallery,
  openProjectSettings,
  openPulse,
  openUsage,
  showWorkspace,
  startNewProject,
  state,
} from '../store'
import type { WorkspaceLayoutMode } from '../workspace-layout'
import { hasUpdateIndicator, updateIndicatorTone } from '../update-restart'
import DuoRailMenu from './DuoRailMenu.vue'
import { provideRailGlass } from './duo-rail-glass'
import { useRailMotion } from './duo-rail-motion'

const props = defineProps<{
  layoutMode: WorkspaceLayoutMode
  projectsCollapsed: boolean
  sideCollapsed: boolean
  compactHeight?: boolean
  unfoldedLandscape?: boolean
  headerVisible?: boolean
}>()

const emit = defineEmits<{
  openProjects: []
  toggleProjects: []
  toggleSide: []
  openSettings: []
}>()

const menuOpen = defineModel<boolean>('menuOpen', { default: false })
const showUpdate = computed(() => hasUpdateIndicator(state.updateStatus))

const isNarrow = computed(() => props.layoutMode === 'narrow')
const isMedium = computed(() => props.layoutMode === 'medium')
const isWide = computed(() => props.layoutMode === 'wide')
const atProjects = computed(() => state.workspaceLevel === 'projects')
const atSide = computed(() => state.workspaceLevel === 'side')
const isGalleryActive = computed(
  () => state.main.kind === 'gallery' && !state.starting && (!isNarrow.value || !atProjects.value),
)
const isPulseActive = computed(
  () => state.main.kind === 'pulse' && !state.starting && (!isNarrow.value || !atProjects.value),
)
const canOpenPulse = computed(() => Boolean(state.currentId || state.projects.length))

const hasSidePane = computed(
  () =>
    !!state.currentId &&
    !state.starting &&
    state.main.kind !== 'gallery' &&
    state.main.kind !== 'trace' &&
    state.main.kind !== 'pulse' &&
    !(state.main.kind === 'plan' && state.planWide),
)

const canToggleSide = computed(
  () => hasSidePane.value && ((isNarrow.value && !atProjects.value) || isMedium.value),
)

const sideActive = computed(() =>
  isNarrow.value ? atSide.value : isMedium.value && !props.sideCollapsed,
)

const sideIcon = computed(() => (isNarrow.value ? LayersIcon : PanelRightIcon))
const sideLabel = computed(() => {
  if (isNarrow.value) return t(atSide.value ? 'nav.backToCoordinator' : 'nav.openProjectPanel')
  return t(props.sideCollapsed ? 'nav.expandProjectPanel' : 'nav.collapseProjectPanel')
})

const backAction = computed(() =>
  resolveDuoBackAction({
    mainKind: state.main.kind,
    starting: state.starting,
    hasCurrentProject: !!state.currentId,
    layoutMode: props.layoutMode,
    workspaceLevel: state.workspaceLevel,
  }),
)

const backLabel = computed(() => {
  if (backAction.value === 'to-coordinator') return t('nav.backToCoordinator')
  if (backAction.value === 'to-projects') return t('nav.backToProjects')
  return t('view.back')
})

const totalNeedsMe = computed(() =>
  state.projects.reduce((sum, project) => sum + project.needsMe, 0),
)

const canActOnProjects = computed(() => isNarrow.value || state.main.kind !== 'trace')

const projectsActionLabel = computed(() => {
  if (isNarrow.value) return t(atProjects.value ? 'nav.newProject' : 'nav.projects')
  if (isMedium.value) return t('nav.switchProject')
  return t(props.projectsCollapsed ? 'nav.expandProjects' : 'nav.collapseProjects')
})

const { covered, sceneOf } = provideRailGlass()
const { mountSide, mountBack } = useRailMotion(
  useTemplateRef('actions'),
  sceneOf,
  canToggleSide,
  computed(() => !!backAction.value),
  menuOpen,
  sideActive,
)

function handleBack() {
  menuOpen.value = false
  if (backAction.value === 'main') backMain()
  else if (backAction.value === 'cancel-new') state.starting = false
  else if (backAction.value === 'to-coordinator') showWorkspace('coordinator')
  else if (backAction.value === 'to-projects') showWorkspace('projects')
}

function handleToggleSide() {
  menuOpen.value = false
  if (isNarrow.value) showWorkspace(atSide.value ? 'coordinator' : 'side')
  else if (isMedium.value) emit('toggleSide')
}

function handleProjectsAction() {
  menuOpen.value = false
  if (isNarrow.value) {
    if (atProjects.value) startNewProject()
    else showWorkspace('projects')
    return
  }
  if (isMedium.value) emit('openProjects')
  else emit('toggleProjects')
}

function handleSearch() {
  menuOpen.value = false
  state.searchOpen = true
}

function handleGallery() {
  menuOpen.value = false
  openGallery()
}

function handlePulse() {
  if (!canOpenPulse.value) return
  menuOpen.value = false
  void openPulse()
}

function handleUsage() {
  menuOpen.value = false
  openUsage()
}

function handleProjectSettings() {
  menuOpen.value = false
  openProjectSettings()
}

function openLibrary() {
  menuOpen.value = false
  knowledgeOpen.value = true
}
function handleSettings() {
  menuOpen.value = false
  emit('openSettings')
}

watch(
  () => [props.layoutMode, state.currentId, state.workspaceLevel, state.main.kind],
  () => {
    menuOpen.value = false
  },
)
</script>

<template>
  <aside
    v-show="!covered"
    class="duo-safe-rail"
    :class="{
      'is-compact-height': compactHeight,
      'is-unfolded-landscape': unfoldedLandscape,
    }"
    :aria-label="t('nav.duoRail')"
    data-duo-safe-rail
  >
    <!-- Rail controls paint above the backdrop. Never bake their icons into another lens. -->
    <nav ref="actions" class="duo-rail-actions" data-lg-ignore :aria-label="t('nav.duoRail')">
      <span class="duo-rail-morph" aria-hidden="true" />
      <DuoRailMenu v-model:open="menuOpen">
        <div class="duo-rail-slot">
          <DouButton
            variant="ghost"
            class="duo-rail-button"
            :aria-label="t('nav.menu')"
            :title="t('nav.menu')"
            :aria-expanded="menuOpen"
            data-duo-rail-menu
            aria-haspopup="menu"
            @click="menuOpen = !menuOpen"
          >
            <MenuIcon aria-hidden="true" />
          </DouButton>
          <DouBadge
            v-if="totalNeedsMe > 0 && !headerVisible"
            class="duo-rail-badge"
            :value="totalNeedsMe"
            tone="warning"
          />
          <DouBadge
            v-else-if="showUpdate"
            class="duo-rail-badge"
            dot
            :tone="updateIndicatorTone(state.updateStatus)"
          />
        </div>
        <template #content>
          <div class="duo-rail-menu">
            <DouButton
              v-if="canActOnProjects"
              variant="ghost"
              size="sm"
              class="duo-rail-menu-item"
              role="menuitem"
              tabindex="-1"
              @click="handleProjectsAction"
            >
              <template #leading>
                <PlusIcon v-if="isNarrow && atProjects" aria-hidden="true" />
                <PanelLeftIcon v-else-if="isWide" aria-hidden="true" />
                <FolderIcon v-else aria-hidden="true" />
              </template>
              <span class="duo-rail-menu-label">{{ projectsActionLabel }}</span>
              <DouBadge
                v-if="totalNeedsMe > 0 && !(isNarrow && atProjects)"
                class="duo-rail-menu-badge"
                :value="totalNeedsMe"
                tone="warning"
              />
            </DouButton>
            <DouButton
              v-if="canToggleSide"
              variant="ghost"
              size="sm"
              class="duo-rail-menu-item"
              role="menuitem"
              tabindex="-1"
              @click="handleToggleSide"
            >
              <template #leading>
                <component :is="sideIcon" aria-hidden="true" />
              </template>
              <span class="duo-rail-menu-label">{{ sideLabel }}</span>
            </DouButton>
            <DouButton
              variant="ghost"
              size="sm"
              class="duo-rail-menu-item"
              role="menuitem"
              tabindex="-1"
              @click="handleSearch"
            >
              <template #leading>
                <SearchIcon aria-hidden="true" />
              </template>
              <span class="duo-rail-menu-label">{{ t('search.open') }}</span>
            </DouButton>
            <DouDivider />
            <DouButton
              variant="ghost"
              size="sm"
              class="duo-rail-menu-item"
              role="menuitem"
              tabindex="-1"
              :class="{ 'is-active': isGalleryActive }"
              :aria-current="isGalleryActive ? 'page' : undefined"
              data-duo-rail-gallery
              @click="handleGallery"
            >
              <template #leading>
                <LayoutGridIcon aria-hidden="true" />
              </template>
              <span class="duo-rail-menu-label">{{ t('gallery.title') }}</span>
              <template v-if="isGalleryActive" #trailing>
                <CheckIcon class="duo-rail-menu-check" aria-hidden="true" />
              </template>
            </DouButton>
            <DouButton
              variant="ghost"
              size="sm"
              class="duo-rail-menu-item"
              role="menuitem"
              tabindex="-1"
              :class="{ 'is-active': isPulseActive }"
              :disabled="!canOpenPulse"
              :aria-current="isPulseActive ? 'page' : undefined"
              data-duo-rail-pulse
              @click="handlePulse"
            >
              <template #leading>
                <ActivityIcon aria-hidden="true" />
              </template>
              <span class="duo-rail-menu-label">{{ t('pulse.title') }}</span>
              <template v-if="isPulseActive" #trailing>
                <CheckIcon class="duo-rail-menu-check" aria-hidden="true" />
              </template>
            </DouButton>
            <DouButton
              variant="ghost"
              size="sm"
              class="duo-rail-menu-item"
              role="menuitem"
              tabindex="-1"
              @click="handleUsage"
            >
              <template #leading><BarChartIncreasingIcon aria-hidden="true" /></template>
              <span class="duo-rail-menu-label">{{ t('insights.title') }}</span>
            </DouButton>
            <DouDivider />
            <DouButton
              v-if="state.detail && state.main.kind !== 'gallery'"
              variant="ghost"
              size="sm"
              class="duo-rail-menu-item"
              role="menuitem"
              tabindex="-1"
              @click="handleProjectSettings"
            >
              <template #leading>
                <FolderCogIcon aria-hidden="true" />
              </template>
              <span class="duo-rail-menu-label">{{ t('projectSettings.open') }}</span>
            </DouButton>
            <DouButton
              variant="ghost"
              size="sm"
              class="duo-rail-menu-item"
              role="menuitem"
              tabindex="-1"
              @click="openLibrary"
            >
              <template #leading><BookOpenIcon aria-hidden="true" /></template
              ><span class="duo-rail-menu-label">{{ t('knowledge.title') }}</span>
            </DouButton>
            <DouButton
              variant="ghost"
              size="sm"
              class="duo-rail-menu-item"
              role="menuitem"
              tabindex="-1"
              @click="handleSettings"
            >
              <template #leading>
                <SettingsIcon aria-hidden="true" />
              </template>
              <span class="duo-rail-menu-label">{{ t('settings.open') }}</span>
              <template v-if="showUpdate" #trailing
                ><DouBadge dot :tone="updateIndicatorTone(state.updateStatus)"
              /></template>
            </DouButton>
          </div>
        </template>
      </DuoRailMenu>

      <DouButton
        v-if="mountSide"
        :inert="!canToggleSide"
        variant="ghost"
        class="duo-rail-button"
        :class="{ 'is-active': sideActive }"
        :aria-label="sideLabel"
        :title="sideLabel"
        :aria-pressed="sideActive"
        data-duo-rail-side
        @click="handleToggleSide"
      >
        <component :is="sideIcon" aria-hidden="true" />
      </DouButton>

      <DouButton
        v-if="mountBack"
        :inert="!backAction"
        variant="ghost"
        class="duo-rail-button"
        :aria-label="backLabel"
        :title="backLabel"
        data-duo-rail-back
        @click="handleBack"
      >
        <ChevronLeftIcon aria-hidden="true" />
      </DouButton>
    </nav>
  </aside>
</template>

<style scoped>
.duo-safe-rail {
  position: fixed;
  top: 0;
  right: 0;
  bottom: 0;
  z-index: 30;
  box-sizing: border-box;
  width: var(--ariadne-safe-right);
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: flex-end;
  /* Clear iPhone Duo's top-right 84x170 status + camera strip and bottom home indicator. */
  padding: max(180px, calc(16px + var(--ariadne-safe-top))) 8px
    max(20px, var(--ariadne-safe-bottom));
  user-select: none;
  -webkit-user-select: none;
}

/* Unfolded landscape (951x669): top-right status strip is 84x120 without the outer camera. */
.duo-safe-rail.is-unfolded-landscape:not(.is-compact-height) {
  padding-top: max(128px, calc(16px + var(--ariadne-safe-top)));
}

/* Folded landscape-left (678x466): status + Dynamic Island sit in the bottom-right corner and may grow upward. */
.duo-safe-rail.is-compact-height {
  justify-content: flex-start;
  padding-top: max(20px, var(--ariadne-safe-top));
  padding-bottom: max(120px, var(--ariadne-safe-bottom));
}

.duo-rail-actions {
  --rail-gap: 12px;
  position: relative;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: var(--rail-gap);
}

.duo-rail-morph {
  position: absolute;
  inset: auto 0 0;
  /* Keep one backing store even when the flex column shrinks to the menu. */
  height: calc(3 * var(--ariadne-rail-button-size) + 2 * var(--rail-gap));
  pointer-events: none;
}

.is-compact-height .duo-rail-morph {
  inset: 0 0 auto;
}

.duo-rail-slot {
  position: relative;
  display: inline-flex;
}

.duo-rail-badge {
  position: absolute;
  top: -4px;
  right: -4px;
  pointer-events: none;
}

.duo-rail-menu {
  display: flex;
  flex-direction: column;
  box-sizing: border-box;
  max-height: inherit;
  padding: 7px;
  gap: 0;
}

.duo-rail-menu > :deep(.dou-divider) {
  --dou-divider-spacing: 5px;
  --dou-divider-color: color-mix(in srgb, var(--dou-color-text) 14%, transparent);
  width: auto;
  margin-inline: 12px;
}

.duo-rail-menu-item {
  justify-content: flex-start;
  width: 100%;
  flex: 0 1 44px;
  min-height: 40px;
  padding-inline: 14px;
  border-radius: 22px;
  font-size: 16px;
  gap: 12px;
  color: inherit;
  --dou-button-bg-hover: color-mix(in srgb, currentColor 8%, transparent);
  --dou-button-bg-active: color-mix(in srgb, currentColor 13%, transparent);
}

.duo-rail-menu-item :deep(.dou-button__leading svg) {
  width: 19px;
  height: 19px;
}

.duo-rail-menu-item :deep(.dou-button__label) {
  display: flex;
  align-items: center;
  gap: 8px;
  flex: 1;
  min-width: 0;
  text-align: start;
}

.duo-rail-menu-item.is-active {
  background-color: color-mix(in oklab, var(--dou-color-primary) 8%, transparent);
  color: var(--dou-color-primary-text);
}

/* The downward panel occupies the other rail slots in short landscape. */
.duo-rail-actions:has(.duo-menu-anchor.is-open.opens-down) > .duo-rail-button {
  visibility: hidden;
}

.duo-rail-menu-check {
  width: 14px;
  height: 14px;
}

.duo-rail-menu-label {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  text-align: start;
  white-space: nowrap;
}

.duo-rail-menu-badge {
  flex: none;
  margin-inline-start: auto;
}
</style>
