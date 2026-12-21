<script setup lang="ts">
import {
  ActivityIcon,
  CheckIcon,
  ChevronLeftIcon,
  FolderCogIcon,
  FolderIcon,
  LayoutGridIcon,
  MenuIcon,
  PanelLeftIcon,
  PanelRightIcon,
  PlusIcon,
  SearchIcon,
  SettingsIcon,
} from '@dou-ui/icons'
import { DouBadge, DouButton, DouDivider, DouPopover } from 'dou-ui'
import { computed, ref, watch } from 'vue'
import { t } from '../i18n'
import { resolveDuoBackAction } from '../pwa'
import {
  backMain,
  openGallery,
  openProjectSettings,
  openPulse,
  showWorkspace,
  startNewProject,
  state,
} from '../store'
import type { WorkspaceLayoutMode } from '../workspace-layout'

const props = defineProps<{
  layoutMode: WorkspaceLayoutMode
  projectsCollapsed: boolean
  sideCollapsed: boolean
  compactHeight?: boolean
  unfoldedLandscape?: boolean
}>()

const emit = defineEmits<{
  openProjects: []
  toggleProjects: []
  toggleSide: []
  openSettings: []
}>()

const menuOpen = ref(false)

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

// Touch browsers can delay :active until release. Track contact without capturing
// the pointer or changing the button's native click / scroll behaviour.
let contact: { id: number; button: HTMLElement; x: number; y: number } | undefined

function aimRailLight(event: PointerEvent) {
  if (!contact || contact.id !== event.pointerId) return
  const x = event.clientX - contact.x
  const y = event.clientY - contact.y
  // Keep the resting diagonal near the centre, where the angle is unstable.
  const angle = Math.hypot(x, y) < 3 ? '-45deg' : `${Math.atan2(x, -y)}rad`
  contact.button.style.setProperty('--rail-light', angle)
}

function releaseRailLight(event?: PointerEvent) {
  if (!contact || (event && contact.id !== event.pointerId)) return
  contact.button.removeAttribute('data-rail-contact')
  contact.button.style.removeProperty('--rail-light')
  contact = undefined
}

const railPress = {
  pointerdown(event: PointerEvent) {
    const button = event.currentTarget
    if (!event.isPrimary || event.button !== 0 || !(button instanceof HTMLElement)) return
    releaseRailLight()
    const rect = button.getBoundingClientRect()
    contact = {
      id: event.pointerId,
      button,
      x: rect.left + rect.width / 2,
      y: rect.top + rect.height / 2,
    }
    button.setAttribute('data-rail-contact', '')
    aimRailLight(event)
  },
  pointermove: aimRailLight,
  pointerup: releaseRailLight,
  pointercancel: releaseRailLight,
  pointerleave: releaseRailLight,
}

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

function handleProjectSettings() {
  menuOpen.value = false
  openProjectSettings()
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
    class="duo-safe-rail"
    :class="{
      'is-compact-height': compactHeight,
      'is-unfolded-landscape': unfoldedLandscape,
    }"
    :aria-label="t('nav.duoRail')"
    data-duo-safe-rail
  >
    <nav class="duo-rail-actions" :aria-label="t('nav.duoRail')">
      <DouPopover
        v-model:open="menuOpen"
        trigger="click"
        placement="left-end"
        :width="216"
        :aria-label="t('nav.menu')"
      >
        <div class="duo-rail-slot">
          <DouButton
            variant="ghost"
            class="duo-rail-button"
            :class="{ 'is-active': menuOpen }"
            :aria-label="t('nav.menu')"
            :title="t('nav.menu')"
            :aria-expanded="menuOpen"
            data-duo-rail-menu
            v-on="railPress"
          >
            <MenuIcon aria-hidden="true" />
          </DouButton>
          <DouBadge
            v-if="totalNeedsMe > 0"
            class="duo-rail-badge"
            :value="totalNeedsMe"
            tone="warning"
          />
        </div>
        <template #content>
          <div class="duo-rail-menu" role="menu">
            <DouButton
              v-if="canActOnProjects"
              variant="ghost"
              size="sm"
              class="duo-rail-menu-item"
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
              @click="handleToggleSide"
            >
              <template #leading>
                <PanelRightIcon aria-hidden="true" />
              </template>
              <span class="duo-rail-menu-label">{{ sideLabel }}</span>
            </DouButton>
            <DouButton variant="ghost" size="sm" class="duo-rail-menu-item" @click="handleSearch">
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
            <DouDivider />
            <DouButton
              v-if="state.detail && state.main.kind !== 'gallery'"
              variant="ghost"
              size="sm"
              class="duo-rail-menu-item"
              @click="handleProjectSettings"
            >
              <template #leading>
                <FolderCogIcon aria-hidden="true" />
              </template>
              <span class="duo-rail-menu-label">{{ t('projectSettings.open') }}</span>
            </DouButton>
            <DouButton variant="ghost" size="sm" class="duo-rail-menu-item" @click="handleSettings">
              <template #leading>
                <SettingsIcon aria-hidden="true" />
              </template>
              <span class="duo-rail-menu-label">{{ t('settings.open') }}</span>
            </DouButton>
          </div>
        </template>
      </DouPopover>

      <DouButton
        v-if="canToggleSide"
        variant="ghost"
        class="duo-rail-button"
        :class="{ 'is-active': sideActive }"
        :aria-label="sideLabel"
        :title="sideLabel"
        :aria-pressed="sideActive"
        data-duo-rail-side
        v-on="railPress"
        @click="handleToggleSide"
      >
        <PanelRightIcon aria-hidden="true" />
      </DouButton>

      <DouButton
        v-if="backAction"
        variant="ghost"
        class="duo-rail-button"
        :aria-label="backLabel"
        :title="backLabel"
        data-duo-rail-back
        v-on="railPress"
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
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 12px;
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
  gap: 2px;
}

.duo-rail-menu > :deep(.dou-divider) {
  --dou-divider-spacing: 2px;
}

.duo-rail-menu-item {
  justify-content: flex-start;
  width: 100%;
  min-height: 36px;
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
