<script setup lang="ts">
import {
  ActivityIcon,
  BarChartIncreasingIcon,
  CheckIcon,
  ChevronDownIcon,
  ChevronLeftIcon,
  FolderCogIcon,
  LayersIcon,
  LayoutGridIcon,
  MenuIcon,
  PanelLeftIcon,
  PanelRightIcon,
  SearchIcon,
  SettingsIcon,
} from '@dou-ui/icons'
import {
  DouBadge,
  DouButton,
  DouDivider,
  DouDropdown,
  DouDropdownItem,
  DouLayoutHeader,
  DouPopover,
  DouText,
  DouTooltip,
} from 'dou-ui'
import { computed, ref, watch } from 'vue'
import { knowledgeOpen } from '../knowledge'
import { BookOpenIcon } from '@dou-ui/icons'
import { t } from '../i18n'
import { useSourceStatus } from '../source-status'
import {
  backMain,
  openGallery,
  openProjectSettings,
  openPulse,
  openUsage,
  showWorkspace,
  state,
} from '../store'
import { hasUpdateIndicator, updateIndicatorLabel, updateIndicatorTone } from '../update-restart'
import type { WorkspaceLayoutMode } from '../workspace-layout'
import AriadneLogo from './AriadneLogo.vue'
import AttentionBar from './AttentionBar.vue'
import AutopilotSwitch from './AutopilotSwitch.vue'
import { useHeaderScroll } from './header-scroll'
import type { SettingsTab } from './ModelSettings.vue'
import ProjectList from './ProjectList.vue'
import UpdateStatusIndicator from './UpdateStatusIndicator.vue'

const props = defineProps<{
  layoutMode: WorkspaceLayoutMode
  compactActions?: boolean
  projectsCollapsed: boolean
  sideCollapsed?: boolean
  unauthorized?: boolean
  duoRailVisible?: boolean
  floating?: boolean
  viewport?: HTMLElement | null
  pinned?: boolean
}>()
const emit = defineEmits<{
  toggleProjects: []
  toggleSide: []
  openSettings: [tab?: SettingsTab]
}>()
const projectsPopoverOpen = defineModel<boolean>('projectsPopoverOpen', { default: false })
const logoMenuOpen = ref(false)
const hidden = defineModel<boolean>('hidden', { default: false })
const keyboardFocus = ref(false)
useHeaderScroll(
  () => (props.floating ? props.viewport : null),
  () =>
    !!props.pinned ||
    keyboardFocus.value ||
    logoMenuOpen.value ||
    projectsPopoverOpen.value ||
    state.attentionOpen ||
    state.searchOpen,
  hidden,
)

const { summary } = useSourceStatus()
const isNarrow = computed(() => props.layoutMode === 'narrow')
const isMedium = computed(() => props.layoutMode === 'medium')
const isWide = computed(() => props.layoutMode === 'wide')
const actionsCompact = computed(() => props.floating || (props.compactActions ?? isNarrow.value))
const railActions = computed(() => props.floating && props.duoRailVisible)

const desktopSidebarLabel = computed(() =>
  t(props.projectsCollapsed ? 'nav.expandProjects' : 'nav.collapseProjects'),
)
const mediumSideLabel = computed(() =>
  t(props.sideCollapsed ? 'nav.expandProjectPanel' : 'nav.collapseProjectPanel'),
)
const atProjects = computed(() => state.workspaceLevel === 'projects')
const atSide = computed(() => state.workspaceLevel === 'side')
const isGallery = computed(() => state.main.kind === 'gallery')
const isUsage = computed(() => state.main.kind === 'usage')
const isPulse = computed(() => state.main.kind === 'pulse')
const isGalleryActive = computed(
  () => isGallery.value && !state.starting && (!isNarrow.value || !atProjects.value),
)
const isPulseActive = computed(
  () => isPulse.value && !state.starting && (!isNarrow.value || !atProjects.value),
)
const canOpenPulse = computed(() => Boolean(state.currentId || state.projects.length))
const backLabel = computed(() => t(atSide.value ? 'nav.backToCoordinator' : 'nav.backToProjects'))
const currentProjectName = computed(
  () =>
    state.projects.find((project) => project.id === state.currentId)?.name ??
    (state.detail?.project.id === state.currentId ? state.detail?.project.name : null),
)
const title = computed(() => {
  if (props.unauthorized || !isNarrow.value || atProjects.value) return t('app.name')
  if (isGallery.value) return t('gallery.title')
  if (isUsage.value) return t('insights.title')
  if (state.starting) return t('nav.newProject')
  return currentProjectName.value ?? t('app.name')
})
const mediumProjectTitle = computed(() => {
  if (isGallery.value) return t('gallery.title')
  if (state.starting) return t('nav.newProject')
  return currentProjectName.value ?? t('nav.projects')
})
const projectTriggerLabel = computed(
  () => `${t('nav.switchProject')} · ${mediumProjectTitle.value}`,
)
const otherNeedsMe = computed(() =>
  state.projects.reduce(
    (sum, project) => sum + (project.id === state.currentId ? 0 : project.needsMe),
    0,
  ),
)
const showMediumProjectPopover = computed(
  () => !props.unauthorized && isMedium.value && state.main.kind !== 'trace' && !isUsage.value,
)
const showLogoBrandLabel = computed(
  () => !showMediumProjectPopover.value && (!isNarrow.value || atProjects.value),
)
const hasSidePane = computed(
  () =>
    !!state.currentId &&
    !state.starting &&
    !isGallery.value &&
    !isUsage.value &&
    state.main.kind !== 'trace' &&
    state.main.kind !== 'pulse' &&
    !(state.main.kind === 'plan' && state.planWide),
)
const mergeUpdateIntoSettings = computed(
  () => props.floating || (isNarrow.value && !atProjects.value),
)
const showSettingsUpdateBadge = computed(
  () => mergeUpdateIntoSettings.value && hasUpdateIndicator(state.updateStatus),
)
const settingsUpdateTone = computed(() => updateIndicatorTone(state.updateStatus))
const settingsButtonLabel = computed(() =>
  showSettingsUpdateBadge.value
    ? `${t('settings.open')} · ${updateIndicatorLabel(state.updateStatus)}`
    : t('settings.open'),
)
const updateIndicatorCompact = computed(
  () => actionsCompact.value && !(isNarrow.value && atProjects.value),
)

watch(showMediumProjectPopover, (allowed) => {
  if (!allowed) projectsPopoverOpen.value = false
})

watch(logoMenuOpen, (open) => {
  if (open) projectsPopoverOpen.value = false
})

watch(projectsPopoverOpen, (open) => {
  if (open) logoMenuOpen.value = false
})

watch(
  () => [
    props.layoutMode,
    props.unauthorized,
    railActions.value,
    state.currentId,
    state.workspaceLevel,
    state.main.kind,
    state.starting,
  ],
  () => {
    logoMenuOpen.value = false
  },
)

function handleOpenGallery() {
  openGallery()
}

function handleOpenPulse() {
  if (!canOpenPulse.value) return
  void openPulse()
}
</script>

<template>
  <DouLayoutHeader
    :height="48"
    :bordered="!floating"
    :class="{
      'workspace-header-compact': isNarrow || floating,
      'workspace-header-rail': duoRailVisible,
      'is-floating': floating,
      'is-folded': hidden,
    }"
    :inert="hidden"
    :aria-hidden="hidden || undefined"
    @focusin="keyboardFocus = ($event.target as Element).matches(':focus-visible')"
    @focusout="keyboardFocus = false"
  >
    <div class="workspace-header">
      <div class="header-brand">
        <DouButton
          v-if="!unauthorized && isNarrow && !atProjects && !duoRailVisible"
          variant="ghost"
          size="sm"
          class="header-navigation"
          :aria-label="isUsage ? t('view.back') : backLabel"
          :title="isUsage ? t('view.back') : backLabel"
          @click="isUsage ? backMain() : showWorkspace(atSide ? 'coordinator' : 'projects')"
        >
          <ChevronLeftIcon aria-hidden="true" />
        </DouButton>
        <DouButton
          v-else-if="!unauthorized && isWide && state.main.kind !== 'trace' && !isUsage"
          variant="ghost"
          size="sm"
          :aria-label="desktopSidebarLabel"
          :title="desktopSidebarLabel"
          :aria-expanded="!projectsCollapsed"
          @click="emit('toggleProjects')"
        >
          <PanelLeftIcon aria-hidden="true" />
        </DouButton>
        <DouDropdown
          v-if="!unauthorized && !railActions"
          v-model:open="logoMenuOpen"
          :placement="floating ? 'bottom-end' : 'bottom-start'"
          :aria-label="t('nav.appMenu')"
        >
          <DouButton
            variant="ghost"
            size="sm"
            class="header-logo-trigger"
            :class="{
              'header-logo-trigger-branded': showLogoBrandLabel,
              'is-open': logoMenuOpen,
            }"
            data-logo-menu-trigger
            :aria-label="
              floating && showSettingsUpdateBadge
                ? `${t('nav.menu')} · ${settingsButtonLabel}`
                : t('nav.appMenu')
            "
            :title="t('nav.appMenu')"
          >
            <template v-if="showLogoBrandLabel" #leading>
              <AriadneLogo class="header-logo" />
            </template>
            <span v-if="showLogoBrandLabel" class="header-logo-name">{{ t('app.name') }}</span>
            <AriadneLogo v-else-if="!isNarrow && !floating" class="header-logo" />
            <DouBadge
              v-else
              dot
              :tone="settingsUpdateTone"
              :hidden="!floating || !showSettingsUpdateBadge"
            >
              <MenuIcon aria-hidden="true" />
            </DouBadge>
            <template v-if="showLogoBrandLabel" #trailing>
              <ChevronDownIcon class="header-logo-chevron" aria-hidden="true" />
            </template>
          </DouButton>
          <template #menu>
            <DouDropdownItem
              value="gallery"
              :class="{ 'logo-menu-item-active': isGalleryActive }"
              :aria-current="isGalleryActive ? 'page' : undefined"
              data-logo-menu-item="gallery"
              @click="handleOpenGallery"
            >
              <template #prefix>
                <LayoutGridIcon aria-hidden="true" />
              </template>
              {{ t('gallery.title') }}
              <template v-if="isGalleryActive" #suffix>
                <CheckIcon class="logo-menu-check" aria-hidden="true" />
              </template>
            </DouDropdownItem>
            <DouDropdownItem
              value="pulse"
              :disabled="!canOpenPulse"
              :class="{ 'logo-menu-item-active': isPulseActive }"
              :aria-current="isPulseActive ? 'page' : undefined"
              data-logo-menu-item="pulse"
              @click="handleOpenPulse"
            >
              <template #prefix>
                <ActivityIcon aria-hidden="true" />
              </template>
              {{ t('pulse.title') }}
              <template v-if="isPulseActive" #suffix>
                <CheckIcon class="logo-menu-check" aria-hidden="true" />
              </template>
            </DouDropdownItem>
            <DouDropdownItem value="knowledge" @click="knowledgeOpen = true">
              <template #prefix><BookOpenIcon aria-hidden="true" /></template
              >{{ t('knowledge.title') }}
            </DouDropdownItem>
            <DouDropdownItem
              value="usage"
              :class="{ 'logo-menu-item-active': isUsage }"
              :aria-current="isUsage ? 'page' : undefined"
              data-logo-menu-item="usage"
              @click="openUsage()"
            >
              <template #prefix><BarChartIncreasingIcon aria-hidden="true" /></template>
              {{ t('insights.title') }}
              <template v-if="isUsage" #suffix
                ><CheckIcon class="logo-menu-check" aria-hidden="true"
              /></template>
            </DouDropdownItem>
            <AutopilotSwitch v-if="floating" menu-item />
            <DouDropdownItem
              v-if="floating && state.detail"
              value="project-settings"
              :title="summary ?? undefined"
              @click="openProjectSettings()"
            >
              <template #prefix><FolderCogIcon aria-hidden="true" /></template>
              {{ t('projectSettings.open') }}
            </DouDropdownItem>
            <DouDropdownItem v-if="floating" value="settings" @click="emit('openSettings')">
              <template #prefix><SettingsIcon aria-hidden="true" /></template>
              {{ t('settings.open') }}
              <template v-if="showSettingsUpdateBadge" #suffix
                ><DouBadge dot :tone="settingsUpdateTone"
              /></template>
            </DouDropdownItem>
          </template>
        </DouDropdown>
        <div v-else-if="unauthorized" class="header-brand-static">
          <AriadneLogo class="header-logo" />
          <DouText weight="medium" truncate>{{ t('app.name') }}</DouText>
        </div>
        <DouPopover
          v-if="showMediumProjectPopover"
          v-model:open="projectsPopoverOpen"
          trigger="click"
          placement="bottom-start"
          :width="280"
          :aria-label="t('nav.projects')"
        >
          <DouButton
            variant="ghost"
            size="sm"
            class="header-project-trigger"
            :aria-label="projectTriggerLabel"
            :title="projectTriggerLabel"
            :aria-expanded="projectsPopoverOpen"
          >
            <template v-if="!floating" #leading>
              <PanelLeftIcon aria-hidden="true" />
            </template>
            <span class="header-project-content">
              <span class="header-project-name">{{ mediumProjectTitle }}</span>
              <DouBadge
                v-if="otherNeedsMe"
                class="header-project-badge"
                :value="otherNeedsMe"
                tone="warning"
              />
            </span>
            <template #trailing>
              <ChevronDownIcon class="header-project-chevron" aria-hidden="true" />
            </template>
          </DouButton>
          <template #content>
            <ProjectList
              surface="popover"
              :active="projectsPopoverOpen"
              @select="projectsPopoverOpen = false"
            />
          </template>
        </DouPopover>
        <DouText
          v-else-if="!unauthorized && !showLogoBrandLabel"
          class="header-title"
          :title="title"
          weight="medium"
          truncate
          >{{ title }}</DouText
        >
      </div>
      <div v-if="!unauthorized" class="header-actions">
        <DouTooltip :content="t('search.open')" placement="bottom">
          <DouButton
            variant="ghost"
            size="sm"
            :aria-label="t('search.open')"
            @click="state.searchOpen = true"
          >
            <SearchIcon />
          </DouButton>
        </DouTooltip>
        <AttentionBar :compact="actionsCompact" :overlay-count="floating" />
        <template v-if="state.detail && !isGallery && !isUsage && (!isNarrow || !atProjects)">
          <AutopilotSwitch v-if="!floating || railActions" :compact="actionsCompact" />
          <DouButton
            v-if="!floating"
            variant="ghost"
            size="sm"
            :aria-label="t('projectSettings.open')"
            :title="
              summary ? `${t('projectSettings.open')} · ${summary}` : t('projectSettings.open')
            "
            @click="openProjectSettings()"
          >
            <FolderCogIcon aria-hidden="true" />
          </DouButton>
          <DouDivider v-if="!isNarrow && !floating" direction="vertical" />
        </template>
        <UpdateStatusIndicator
          v-if="!mergeUpdateIntoSettings"
          :compact="updateIndicatorCompact"
          @open-settings="emit('openSettings', 'updates')"
        />
        <DouButton
          v-if="!floating"
          variant="ghost"
          size="sm"
          :aria-label="settingsButtonLabel"
          :title="settingsButtonLabel"
          @click="emit('openSettings')"
        >
          <DouBadge dot :tone="settingsUpdateTone" :hidden="!showSettingsUpdateBadge">
            <SettingsIcon aria-hidden="true" />
          </DouBadge>
        </DouButton>
        <DouButton
          v-if="
            isNarrow &&
            !railActions &&
            !atProjects &&
            !atSide &&
            state.currentId &&
            !state.starting &&
            !isGallery &&
            !isUsage &&
            state.main.kind !== 'trace' &&
            state.main.kind !== 'pulse'
          "
          variant="ghost"
          size="sm"
          class="header-navigation"
          :aria-label="t('nav.openProjectPanel')"
          :title="t('nav.openProjectPanel')"
          @click="showWorkspace('side')"
        >
          <LayersIcon aria-hidden="true" />
        </DouButton>
        <DouButton
          v-else-if="isMedium && hasSidePane && !railActions"
          variant="ghost"
          size="sm"
          :class="{ 'header-navigation': floating }"
          :aria-label="mediumSideLabel"
          :title="mediumSideLabel"
          :aria-expanded="!sideCollapsed"
          @click="emit('toggleSide')"
        >
          <PanelRightIcon aria-hidden="true" />
        </DouButton>
      </div>
    </div>
  </DouLayoutHeader>
</template>

<style scoped>
.workspace-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  width: 100%;
  min-width: 0;
}

.header-actions {
  display: flex;
  flex: none;
  align-items: center;
  gap: 4px;
}

.header-brand {
  display: flex;
  align-items: center;
  gap: 4px;
  min-width: 0;
}

.header-brand-static {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.header-logo {
  flex: none;
}

.header-logo-trigger {
  flex: none;
}

.header-logo-trigger.is-open {
  background-color: var(--dou-button-bg-active);
}

.header-logo-trigger-branded {
  --dou-button-font-size: var(--dou-font-size-md);
  --dou-button-gap: 6px;
  --dou-button-padding-icon: 6px;
}

.header-logo-chevron {
  flex: none;
  width: 14px;
  height: 14px;
  color: var(--dou-color-text-tertiary);
  transition: transform var(--dou-motion-duration-fast) var(--dou-motion-easing);
}

.header-logo-trigger.is-open .header-logo-chevron {
  transform: rotate(180deg);
}

.logo-menu-item-active {
  background-color: color-mix(in oklab, var(--dou-color-primary) 8%, transparent);
  color: var(--dou-color-primary-text);
  font-weight: var(--dou-font-weight-medium);
}

.logo-menu-item-active:focus {
  background-color: color-mix(in oklab, var(--dou-color-primary) 14%, transparent);
}

.logo-menu-item-active :deep(.dou-dropdown__prefix),
.logo-menu-item-active :deep(.dou-dropdown__suffix) {
  color: var(--dou-color-primary-text);
}

.logo-menu-check {
  width: 14px;
  height: 14px;
}

.header-project-trigger {
  max-width: min(280px, 44vw);
  min-width: 0;
}

.header-project-content {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
  max-width: 100%;
}

.header-project-name {
  min-width: 0;
  /* Ellipsize only this full line, not the button's cap-height label. */
  line-height: 1.5;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.header-project-badge,
.header-project-chevron {
  flex: none;
}

.workspace-header-compact {
  --dou-layout-padding-x: 8px;
}

.workspace-header-rail {
  position: relative;
}

.workspace-header-rail:not(.is-floating)::after {
  content: '';
  position: absolute;
  top: 100%;
  left: 100%;
  width: var(--ariadne-safe-right);
  border-bottom: inherit;
  pointer-events: none;
}

.workspace-header-compact .workspace-header {
  gap: 4px;
}

.workspace-header-compact .header-brand,
.workspace-header-compact .header-actions {
  gap: 2px;
}

.workspace-header-compact .header-logo-trigger {
  --dou-button-height: 36px;
}

.header-navigation {
  flex: none;
  min-width: 40px;
  min-height: 40px;
}

.is-floating {
  --header-solid-height: 34px;
  --dou-layout-padding-x: 4px;
  position: absolute;
  inset: 0 0 auto;
  z-index: 5;
  isolation: isolate;
  background: transparent;
  pointer-events: none;
  transition:
    transform 185ms cubic-bezier(0.2, 0.74, 0.21, 1),
    opacity 145ms;
}

.is-floating::before {
  content: '';
  position: absolute;
  inset: 0 0 auto;
  height: 66px;
  z-index: -1;
  background: linear-gradient(
    var(--dou-color-bg-canvas) var(--header-solid-height),
    color-mix(in srgb, var(--dou-color-bg-canvas) 93%, transparent) 40px,
    color-mix(in srgb, var(--dou-color-bg-canvas) 7%, transparent) 60px,
    transparent
  );
}

/* Block taps on obscured messages, but let the fading tail pass them through. */
.is-floating:not(.is-folded)::after {
  content: '';
  position: absolute;
  inset: 0 0 auto;
  height: var(--header-solid-height);
  z-index: -1;
  pointer-events: auto;
}

.is-floating.is-folded {
  opacity: 0;
  transform: translateY(-70px);
}

.is-floating .header-brand,
.is-floating .header-actions {
  display: contents;
}

.is-floating .workspace-header {
  justify-content: flex-start;
  gap: 0;
}

.is-floating .header-title,
.is-floating .header-project-trigger {
  margin-right: auto;
  min-width: 0;
  font-size: 16px;
  font-weight: 600;
}

.is-floating .header-title {
  padding-inline: 8px;
}

.is-floating.workspace-header-rail .header-title {
  padding-inline-start: 12px;
}

.is-floating :deep(.attention-trigger) {
  order: 1;
}

.is-floating :deep(button) {
  pointer-events: auto;
  min-height: 44px;
}

.is-floating :deep(button:not(.header-project-trigger)) {
  flex: none;
  min-width: 44px;
}

.is-floating :deep(button:not(.header-project-trigger) svg) {
  width: 19px;
  height: 19px;
}

.is-floating .header-logo-trigger {
  order: 2;
}

.is-floating .header-actions .header-navigation {
  order: 3;
}

@media (prefers-reduced-motion: reduce) {
  .is-floating {
    transition: none;
  }
}

@media (prefers-reduced-transparency: reduce) {
  .is-floating {
    --header-solid-height: 48px;
  }

  .is-floating::before {
    height: var(--header-solid-height);
    background: var(--dou-color-bg-canvas);
  }
}
</style>
