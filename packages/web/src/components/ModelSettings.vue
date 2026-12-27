<script setup lang="ts">
import {
  DouBadge,
  DouButton,
  DouDialog,
  DouDivider,
  DouEmpty,
  DouInput,
  DouMenu,
  DouScrollbar,
  DouSpace,
  DouSplitter,
  DouStatusDot,
  DouTabPanel,
  DouTabs,
  DouTag,
  DouText,
  toast,
  useBreakpoints,
  type AutocompleteOption,
  type CascaderOption,
  type CascaderValue,
  type MenuKey,
  type MenuOption,
  type Tone,
} from 'dou-ui'
import {
  BellIcon,
  ChevronRightIcon,
  CpuIcon,
  DatabaseIcon,
  GlobeIcon,
  McpServerIcon,
  PanelBottomIcon,
  PlugIcon,
  PlusIcon,
  RefreshIcon,
  ScrollTextIcon,
  SearchIcon,
  SlidersIcon,
  TerminalIcon,
} from '@dou-ui/icons'
import { computed, ref, watch, type Component, type ComputedRef, type Ref } from 'vue'
import {
  api,
  ApiError,
  type Concurrency,
  type CoordinatorEffort,
  type Effort,
  type ListedModel,
  type ModelInfo,
  type ModelKind,
  type ModelProblem,
  type ModelSettings,
} from '../api'
import {
  applyModelSettings,
  refreshConversationModels,
  refreshStatusBarSettings,
  state,
} from '../store'
import { hasUpdateIndicator, updateIndicatorLabel, updateIndicatorTone } from '../update-restart'
import { coordinatorDefaultEffort, EFFORTS, effortsOf, effortWithin } from '../effort'
import { lt, t, tm } from '../i18n'
import InputSettings from './InputSettings.vue'
import McpSettings from './McpSettings.vue'
import ModelProviderEditor from './ModelProviderEditor.vue'
import ModelRolesPanel from './ModelRolesPanel.vue'
import NotificationSettings from './NotificationSettings.vue'
import StatusBarSettings from './StatusBarSettings.vue'
import WorkSettings from './WorkSettings.vue'
import DataTab from './DataTab.vue'
import PluginSettings from './PluginSettings.vue'
import SearchSettings from './SearchSettings.vue'
import UpdatesSettings from './UpdatesSettings.vue'
import { pairsInput, storedPairs } from './SecretPairs.vue'
import { headersInput, storedHeaders } from './ProviderHeaders.vue'
import {
  buildListModelsRequest,
  filterDraftProviders,
  providerModelProblemCount,
  type DraftModel,
  type DraftProvider,
  type ModelOverviewItem,
  type ModelWorkbenchSelection,
} from './model-settings-draft'
import { modelLabels } from '../model-label'
import { resolveWorkspaceLayout, type WorkspaceLayoutMode } from '../workspace-layout'

const props = defineProps<{ layoutMode?: WorkspaceLayoutMode; duoRailVisible?: boolean }>()
const open = defineModel<boolean>('open', { default: false })
const breakpoints = useBreakpoints()
const mode = computed<WorkspaceLayoutMode>(
  () => props.layoutMode ?? resolveWorkspaceLayout(breakpoints),
)
const isNarrow = computed(() => mode.value === 'narrow')
const fullscreen = computed(() => mode.value !== 'wide')
const tabsPlacement = computed(() => (isNarrow.value ? 'top' : 'start'))
const tabsHeight = computed(() => (fullscreen.value ? '100%' : 560))

const kinds = ref<ModelKind[]>([])
const providers = ref<DraftProvider[]>([])
const models = ref<DraftModel[]>([])
// Threads come first: they do the work. The coordinator may use another model, and think less.
const threadModel = ref('')
const threadEffort = ref<Effort | ''>('')
const coordinatorEffort = ref<CoordinatorEffort | ''>('')
// An empty value means the coordinator inherits the discussion thread's model.
const coordinatorModel = ref('')
// Questions a thread hands to a sub-research; `''` is the asking thread's own model.
const researchModel = ref<string>('')
const researchEffort = ref<Effort | ''>('')
// What the page no longer shows is saved back as it was: the triage role.
const hiddenRoles = ref<Pick<ModelSettings['roles'], 'triage'> | null>(null)
// Usage also shows the estimated cost.
const showCost = ref(false)
// What the scheduler may run at once; null until loaded, then saved with the models.
const concurrency = ref<Concurrency | null>(null)
const saving = ref(false)
// The models just saved that did not answer when asked, shown where each is set up.
const problems = ref<ModelProblem[]>([])
const savedModelDraft = ref('')
/** Keeps child settings mounted across accidental close/reopen while unsaved edits remain. */
const mounted = ref(false)

/** Master-detail navigation state for the models workbench (UI-only, excluded from dirty check). */
const selectedSection = ref<ModelWorkbenchSelection>('')
const narrowDetailOpen = ref(false)
const providerSearch = ref('')
const masterWidth = ref(224)

// Per-provider async listing state and epoch/sequence guards so stale fetches cannot overwrite state.
const listings = new Map<string, { key: string; models: Promise<ListedModel[]> }>()
// Why a provider's models could not be listed, scoped to the request key that failed.
const listProblems = ref<Record<string, { key: string; message: string }>>({})
const fetchingKeys = ref<Record<string, string>>({})
const fetchSeq = new Map<string, number>()
let fetchEpoch = 0
const globalListingVersion = ref(0)
const providerListingVersions = ref<Record<string, number>>({})

function reportError(message: string) {
  toast.danger(message, { duration: 7000, closable: true })
}

function listingVersionOf(providerId: string): number {
  return globalListingVersion.value + (providerListingVersions.value[providerId] ?? 0)
}

function listingKeyOf(provider: DraftProvider): string {
  return `${listingVersionOf(provider.id)}:${buildListModelsRequest(provider, kindOf(provider.kind)).key}`
}

function listProblemOf(provider: DraftProvider): string | null {
  const entry = listProblems.value[provider.id]
  if (!entry) return null
  const currentKey = buildListModelsRequest(provider, kindOf(provider.kind)).key
  return entry.key === currentKey ? entry.message : null
}

function isFetchingProvider(provider: DraftProvider): boolean {
  const currentKind = kindOf(provider.kind)
  if (!currentKind) return false
  return fetchingKeys.value[provider.id] === buildListModelsRequest(provider, currentKind).key
}

function invalidateProviderListings(providerId?: string) {
  if (providerId) {
    listings.delete(providerId)
    delete listProblems.value[providerId]
    fetchSeq.set(providerId, (fetchSeq.get(providerId) ?? 0) + 1)
    if (fetchingKeys.value[providerId] !== undefined) {
      const next = { ...fetchingKeys.value }
      delete next[providerId]
      fetchingKeys.value = next
    }
    providerListingVersions.value = {
      ...providerListingVersions.value,
      [providerId]: (providerListingVersions.value[providerId] ?? 0) + 1,
    }
    return
  }
  fetchEpoch += 1
  listings.clear()
  listProblems.value = {}
  fetchSeq.clear()
  fetchingKeys.value = {}
  globalListingVersion.value += 1
}

function modelDraft() {
  return JSON.stringify([
    providers.value.map((provider) => [
      provider.id,
      provider.kind,
      provider.name,
      provider.settings,
      provider.headers,
      provider.env,
      provider.extraBody,
      provider.timeoutSeconds,
    ]),
    models.value.map((model) => [
      model.id,
      model.provider,
      model.model,
      model.note,
      model.images,
      model.efforts,
      filledOf(model),
    ]),
    threadModel.value,
    threadEffort.value,
    coordinatorModel.value,
    coordinatorEffort.value,
    researchModel.value,
    researchEffort.value,
    hiddenRoles.value,
    showCost.value,
    concurrency.value,
  ])
}

const problemOf = (model: DraftModel) =>
  problems.value.find((problem) => problem.model === model.id)?.problem ?? null

const kindOf = (kind: string) => kinds.value.find((k) => k.kind === kind)
const supportsEnv = (kind: string) => !!kindOf(kind)?.supportsEnv
const kindOptions = computed(() =>
  kinds.value.map((kind) => ({ value: kind.kind, label: lt(kind.title) ?? kind.kind })),
)
const kindOptionsFor = (current: string) =>
  kindOf(current)
    ? kindOptions.value
    : [{ value: current, label: current, disabled: true }, ...kindOptions.value]
const titleOf = (kind: string) => {
  const known = kindOf(kind)
  return known ? (lt(known.title) ?? known.kind) : kind
}
const providerDisplayName = (provider: DraftProvider) =>
  provider.name.trim() || titleOf(provider.kind)
const modelsOf = (provider: DraftProvider) =>
  models.value.filter((model) => model.provider === provider.id)

const providerById = computed(
  () => new Map(providers.value.map((provider) => [provider.id, provider])),
)
const showProviderSearch = computed(() => providers.value.length >= 5)
const filteredProviders = computed(() =>
  showProviderSearch.value
    ? filterDraftProviders(providers.value, models.value, titleOf, providerSearch.value)
    : providers.value,
)
watch(showProviderSearch, (visible) => {
  if (!visible) providerSearch.value = ''
})

const selectedProvider = computed<DraftProvider | null>(() => {
  if (selectedSection.value === 'roles') return null
  return providers.value.find((provider) => provider.id === selectedSection.value) ?? null
})
const showingRoles = computed(() => selectedSection.value === 'roles' || !selectedProvider.value)
const masterMenuValue = computed<MenuKey | undefined>({
  get: () => (isNarrow.value ? undefined : showingRoles.value ? 'roles' : selectedSection.value),
  set: (value) => {
    if (value !== undefined) selectSection(String(value))
  },
})

const rolesMenuItems = computed<MenuOption[]>(() => [
  {
    key: 'roles',
    label: t('settings.rolesEntry'),
    description: rolesSummary.value,
    icon: SlidersIcon,
  },
])
const providerMenuItems = computed<MenuOption[]>(() =>
  filteredProviders.value.map((provider) => ({
    key: provider.id,
    label: providerDisplayName(provider),
    description: providerMetaText(provider),
  })),
)

watch(isNarrow, (narrow) => {
  if (narrow) narrowDetailOpen.value = false
})

function selectSection(section: ModelWorkbenchSelection) {
  if (
    section !== 'roles' &&
    providerSearch.value.trim() &&
    !filteredProviders.value.some((provider) => provider.id === section)
  ) {
    providerSearch.value = ''
  }
  selectedSection.value = section
  if (isNarrow.value) narrowDetailOpen.value = true
}

const modelOptions = computed(() =>
  modelLabels(
    models.value.filter((model) => model.model.trim()),
    providers.value,
  ).map(({ id, label }) => ({ value: id, label })),
)
const several = computed(() => modelOptions.value.length > 1)

const overviewModels = computed<ModelOverviewItem[]>(() => {
  const byId = providerById.value
  const problemIds = new Set(problems.value.map((problem) => problem.model))
  const list: ModelOverviewItem[] = []
  for (const model of models.value) {
    const name = model.model.trim()
    if (!name) continue
    const provider = byId.get(model.provider)
    if (!provider || !kindOf(provider.kind)) continue
    list.push({
      id: model.id,
      model: name,
      providerId: provider.id,
      providerName: providerDisplayName(provider),
      hasProblem: problemIds.has(model.id),
    })
  }
  return list
})

const rolesSummary = computed(() => {
  const current =
    modelOptions.value.find((option) => option.value === threadModel.value) ?? modelOptions.value[0]
  if (!current) return t('settings.notSet')
  if (!threadEffort.value) return current.label
  return `${current.label} · ${t(`settings.effort.${threadEffort.value}`)}`
})

/** The efforts the model `id` accepts, as its service or the catalog said; `null` unknown. */
const toldOf = (id: string | undefined): readonly Effort[] | null =>
  models.value.find((model) => model.id === id)?.efforts ?? null
// The coordinator's model is the threads' unless it has its own.
const threadTold = computed(() =>
  toldOf(
    (modelOptions.value.find((model) => model.value === threadModel.value) ?? modelOptions.value[0])
      ?.value,
  ),
)
const coordinatorTold = computed(() =>
  modelOptions.value.some((model) => model.value === coordinatorModel.value)
    ? toldOf(coordinatorModel.value)
    : threadTold.value,
)
// When research inherits the asking thread's model, any effort accepted by a configured model
// can be asked for; the server clamps to the nearest effort the asking model supports.
const askingTold = computed<readonly Effort[]>(() => {
  const accepted = new Set<Effort>()
  for (const model of models.value) {
    if (!model.model.trim()) continue
    for (const effort of effortsOf(model.efforts)) accepted.add(effort)
  }
  return EFFORTS.filter((effort) => accepted.has(effort))
})
const researchTold = computed<readonly Effort[] | null>(() =>
  modelOptions.value.some((model) => model.value === researchModel.value)
    ? toldOf(researchModel.value)
    : askingTold.value,
)

function modelBranch(option: CascaderOption, told: readonly Effort[] | null): CascaderOption {
  const efforts = effortsOf(told)
  if (!efforts.length) return option
  return {
    ...option,
    children: [
      { value: '', label: t('settings.effort.default') },
      ...efforts.map((effort) => ({ value: effort, label: t(`settings.effort.${effort}`) })),
    ],
  }
}

const threadOptions = computed(() =>
  modelOptions.value.map((model) => modelBranch(model, toldOf(model.value))),
)
const coordinatorOptions = computed(() => [
  modelBranch({ value: '', label: t('settings.sameAsThreads') }, threadTold.value),
  ...threadOptions.value,
])
const researchOptions = computed(() => [
  modelBranch({ value: '', label: t('settings.sameAsAsking') }, askingTold.value),
  ...threadOptions.value,
])

// Keep the cascader's path in sync with the separate fields stored in settings.
function rolePath(
  options: ComputedRef<CascaderOption[]>,
  model: Ref<string>,
  effort: Ref<Effort | ''>,
) {
  return computed({
    get() {
      const current =
        options.value.find((option) => option.value === model.value) ?? options.value[0]
      if (!current) return null
      const depth =
        current.children?.find((child) => child.value === effort.value) ?? current.children?.[0]
      return depth ? [current.value, depth.value] : [current.value]
    },
    set(path: CascaderValue[] | CascaderValue[][] | null) {
      const [id, depth] = path ?? []
      if (typeof id !== 'string') return
      model.value = id
      effort.value = EFFORTS.find((value) => value === depth) ?? ''
    },
  })
}

const threadPath = rolePath(threadOptions, threadModel, threadEffort)
const coordinatorPath = computed({
  get() {
    const current =
      coordinatorOptions.value.find((option) => option.value === coordinatorModel.value) ??
      coordinatorOptions.value[0]
    if (!current) return null
    const wanted =
      current.value === ''
        ? coordinatorEffort.value === 'default'
          ? ''
          : coordinatorEffort.value || (coordinatorDefaultEffort(threadTold.value) ?? '')
        : coordinatorEffort.value === 'default'
          ? ''
          : coordinatorEffort.value
    const depth = current.children?.find((child) => child.value === wanted) ?? current.children?.[0]
    return depth ? [current.value, depth.value] : [current.value]
  },
  set(path: CascaderValue[] | CascaderValue[][] | null) {
    const [id, depth] = path ?? []
    if (typeof id !== 'string') return
    coordinatorModel.value = id
    const explicit = EFFORTS.find((value) => value === depth)
    if (explicit) {
      coordinatorEffort.value = explicit
    } else if (id === '' && depth === '') {
      coordinatorEffort.value = 'default'
    } else {
      coordinatorEffort.value = ''
    }
  },
})
const researchPath = rolePath(researchOptions, researchModel, researchEffort)

// A model that does not take what was picked: the nearest it does, as the server asks.
watch([threadTold, threadEffort], ([told, effort]) => {
  const accepted = effortsOf(told)
  if (effort && !accepted.includes(effort))
    threadEffort.value = effortWithin(effort, accepted) ?? ''
})
watch([coordinatorTold, coordinatorEffort], ([told, effort]) => {
  const accepted = effortsOf(told)
  if (effort && effort !== 'default' && !accepted.includes(effort)) {
    coordinatorEffort.value = effortWithin(effort, accepted) ?? ''
  }
})
watch([researchTold, researchEffort], ([told, effort]) => {
  const accepted = effortsOf(told)
  if (effort && !accepted.includes(effort)) {
    researchEffort.value = effortWithin(effort, accepted) ?? ''
  }
})

function load(settings: ModelSettings) {
  applyModelSettings(settings)
  kinds.value = settings.kinds
  invalidateProviderListings()
  providers.value = settings.providers.map((provider) => {
    const extra = Object.keys(provider.extraBody).length > 0
    const kind = kindOf(provider.kind)
    return {
      id: provider.id,
      kind: provider.kind,
      name: provider.name,
      secretsSet: provider.secretsSet,
      settings: { ...provider.settings },
      headers: storedHeaders(provider.headerItems, provider.headers),
      env: storedPairs(provider.env ?? []),
      extraBody: extra ? JSON.stringify(provider.extraBody, null, 2) : '',
      timeoutSeconds: provider.timeoutSeconds,
      advanced: kind?.program
        ? !!(kind.supportsEnv && (provider.env?.length ?? 0))
        : !!(
            extra ||
            (provider.headerItems?.length ?? 0) ||
            provider.headers.length ||
            provider.timeoutSeconds
          ),
    }
  })
  models.value = settings.models.map((model) => ({
    id: model.id,
    provider: model.provider,
    model: model.model,
    contextK: model.contextTokens ? Math.round(model.contextTokens / 1000) : null,
    images: model.images !== false,
    note: model.note ?? '',
    maxTokens: model.maxTokens ?? null,
    currency: model.price?.currency ?? 'USD',
    priceInput: model.price?.input ?? null,
    priceOutput: model.price?.output ?? null,
    priceCacheRead: model.price?.cacheRead ?? null,
    priceCacheWrite: model.price?.cacheWrite ?? null,
    open: false,
    looking: false,
    described: model.model,
    filled: null,
    efforts: model.efforts ?? null,
  }))
  showCost.value = settings.showCost
  threadModel.value = settings.roles.thread.model ?? ''
  threadEffort.value = settings.roles.thread.effort ?? ''
  coordinatorModel.value = settings.roles.coordinator.model ?? ''
  coordinatorEffort.value = settings.roles.coordinator.effort ?? ''
  researchModel.value = settings.roles.research.model ?? ''
  researchEffort.value = settings.roles.research.effort ?? ''
  hiddenRoles.value = { triage: settings.roles.triage }

  if (
    selectedSection.value !== 'roles' &&
    !providers.value.some((provider) => provider.id === selectedSection.value)
  ) {
    selectedSection.value = providers.value[0]?.id ?? 'roles'
  }
}

/** Some model has a price, so usage can show what it cost. */
const priced = computed(() =>
  models.value.some((model) => model.priceInput !== null && model.priceOutput !== null),
)

export type SettingsTab =
  | 'models'
  | 'search'
  | 'instructions'
  | 'commands'
  | 'input'
  | 'notifications'
  | 'statusBar'
  | 'mcp'
  | 'plugins'
  | 'data'
  | 'updates'
type WorkPart = 'instructions' | 'commands'
const tab = defineModel<SettingsTab>('tab', { default: 'models' })
const mcp = ref<InstanceType<typeof McpSettings> | null>(null)
const input = ref<InstanceType<typeof InputSettings> | null>(null)
const notificationsTab = ref<InstanceType<typeof NotificationSettings> | null>(null)
const statusBarTab = ref<InstanceType<typeof StatusBarSettings> | null>(null)
const search = ref<InstanceType<typeof SearchSettings> | null>(null)
const work = ref<Partial<Record<WorkPart, InstanceType<typeof WorkSettings> | null>>>({})
const WORK_PARTS: WorkPart[] = ['instructions', 'commands']
const WORK_PART_ICONS: Record<WorkPart, Component> = {
  instructions: ScrollTextIcon,
  commands: TerminalIcon,
}

const modelsDirty = computed(
  () =>
    hiddenRoles.value !== null &&
    savedModelDraft.value !== '' &&
    modelDraft() !== savedModelDraft.value,
)
const hasUnsavedChanges = computed(
  () =>
    modelsDirty.value ||
    !!search.value?.dirty ||
    !!work.value.instructions?.dirty ||
    !!work.value.commands?.dirty ||
    !!input.value?.dirty ||
    !!notificationsTab.value?.dirty ||
    !!statusBarTab.value?.dirty ||
    !!mcp.value?.dirty,
)
const isReadOnlyTab = computed(
  () => tab.value === 'updates' || tab.value === 'plugins' || tab.value === 'data',
)
const showSaveFooter = computed(() => !isReadOnlyTab.value || hasUnsavedChanges.value)
const showUpdatesTabBadge = computed(() => hasUpdateIndicator(state.updateStatus))
const updatesTabBadgeTone = computed(() => updateIndicatorTone(state.updateStatus))
const updatesTabBadgeLabel = computed(() => updateIndicatorLabel(state.updateStatus))

function resetTransientUi() {
  selectedSection.value = ''
  narrowDetailOpen.value = false
  providerSearch.value = ''
  invalidateProviderListings()
}

function discardAndClose() {
  mounted.value = false
  savedModelDraft.value = ''
  problems.value = []
  resetTransientUi()
  open.value = false
}

/** Reload protocols and hydrate settings for providers whose plugin was just re-enabled. */
async function reloadKinds() {
  try {
    const cleanBefore = hiddenRoles.value !== null && modelDraft() === savedModelDraft.value
    const previousKinds = new Set(kinds.value.map((k) => k.kind))
    const latest = await api.getModelSettings()
    applyModelSettings(latest)
    void refreshStatusBarSettings()
    kinds.value = latest.kinds
    invalidateProviderListings()
    const latestById = new Map(latest.providers.map((p) => [p.id, p]))
    for (const provider of providers.value) {
      if (previousKinds.has(provider.kind)) continue
      if (!kindOf(provider.kind)) continue
      const saved = latestById.get(provider.id)
      if (!saved || saved.kind !== provider.kind) continue
      provider.settings = { ...saved.settings }
      provider.secretsSet = [...saved.secretsSet]
      provider.headers = storedHeaders(saved.headerItems, saved.headers)
      provider.env = storedPairs(saved.env ?? [])
    }
    if (cleanBefore) {
      savedModelDraft.value = modelDraft()
    }
  } catch {
    // The models tab shows the protocols it had.
  }
}

watch(
  open,
  async (isOpen) => {
    if (!isOpen) {
      if (!hasUnsavedChanges.value) {
        mounted.value = false
        savedModelDraft.value = ''
        problems.value = []
        resetTransientUi()
      } else {
        invalidateProviderListings()
      }
      return
    }
    if (mounted.value && hasUnsavedChanges.value) return
    mounted.value = true
    problems.value = []
    narrowDetailOpen.value = false
    // Not loaded yet: saving now would send an empty list over the saved one.
    hiddenRoles.value = null
    try {
      const [saved, slots] = await Promise.all([api.getModelSettings(), api.getConcurrency()])
      load(saved)
      concurrency.value = slots
      savedModelDraft.value = modelDraft()
    } catch (cause) {
      reportError(cause instanceof ApiError ? tm(cause.localized) : String(cause))
    }
  },
  { immediate: true },
)

let idSeq = 0
const newId = (prefix: string) => `${prefix}_${Date.now().toString(36)}_${(++idSeq).toString(36)}`

function addProvider() {
  const kind = kinds.value[0]
  if (!kind) return
  const id = newId('p')
  providers.value.push({
    id,
    kind: kind.kind,
    name: lt(kind.title) ?? kind.kind,
    settings: {},
    secretsSet: [],
    headers: [],
    env: [],
    extraBody: '',
    timeoutSeconds: null,
    advanced: false,
  })
  addModel(id)
  providerSearch.value = ''
  selectSection(id)
}

/** A new type brings its own settings; a name still the old type's follows the new one. */
function setKind(provider: DraftProvider, kind: string) {
  if (provider.kind === kind) return
  const before = kindOf(provider.kind)
  const after = kindOf(kind)
  const oldName = before ? (lt(before.title) ?? before.kind) : provider.kind
  if (!provider.name.trim() || provider.name === oldName) {
    provider.name = after ? (lt(after.title) ?? after.kind) : kind
  }
  provider.kind = kind
  provider.secretsSet = []
  provider.env = []
  provider.headers = after?.program
    ? []
    : provider.headers
        .filter((pair) => !pair.storedSecret || pair.value !== '')
        .map((pair) => ({
          name: pair.name,
          value: pair.value,
          stored: false,
          storedSecret: false,
          secret: pair.secret,
        }))
  provider.advanced = after?.program
    ? false
    : !!(provider.extraBody.trim() || provider.headers.length || provider.timeoutSeconds)
  invalidateProviderListings(provider.id)
  for (const model of modelsOf(provider)) presetModel(model)
}

/** An agent program runs the model it is itself set to, unless told another. */
function presetModel(model: DraftModel) {
  const provider = providers.value.find((p) => p.id === model.provider)
  if (provider && kindOf(provider.kind)?.program && !model.model.trim()) model.model = 'default'
}

function removeProvider(id: string) {
  const index = providers.value.findIndex((provider) => provider.id === id)
  const filteredIndex = filteredProviders.value.findIndex((provider) => provider.id === id)
  providers.value = providers.value.filter((provider) => provider.id !== id)
  invalidateProviderListings(id)
  // Its models go with it.
  for (const model of models.value.filter((m) => m.provider === id)) removeModel(model.id)
  if (!showProviderSearch.value) providerSearch.value = ''
  if (selectedSection.value === id) {
    if (showProviderSearch.value && providerSearch.value.trim()) {
      const remaining = filteredProviders.value
      if (remaining.length) {
        selectedSection.value =
          (filteredIndex >= 0
            ? (remaining[filteredIndex]?.id ?? remaining[filteredIndex - 1]?.id)
            : undefined) ?? remaining[0]!.id
      } else {
        providerSearch.value = ''
        selectedSection.value =
          providers.value[index]?.id ?? providers.value[index - 1]?.id ?? 'roles'
      }
    } else {
      selectedSection.value =
        providers.value[index]?.id ?? providers.value[index - 1]?.id ?? 'roles'
    }
    if (isNarrow.value) narrowDetailOpen.value = false
  }
}

function addModel(provider: string) {
  const id = newId('m')
  models.value.push({
    id,
    provider,
    model: '',
    contextK: null,
    images: true,
    note: '',
    maxTokens: null,
    currency: 'USD',
    priceInput: null,
    priceOutput: null,
    priceCacheRead: null,
    priceCacheWrite: null,
    open: false,
    looking: false,
    described: '',
    filled: null,
    efforts: null,
  })
  presetModel(models.value.at(-1)!)
  if (!threadModel.value) threadModel.value = id
}

function removeModel(id: string) {
  models.value = models.value.filter((model) => model.id !== id)
  if (threadModel.value === id) threadModel.value = models.value[0]?.id ?? ''
  if (coordinatorModel.value === id) coordinatorModel.value = ''
  if (researchModel.value === id) researchModel.value = ''
}

/** A provider's kind and what is typed for it, to tell services apart in the catalog. */
const hintOf = (provider: DraftProvider | undefined) =>
  [provider?.kind, ...Object.values(provider?.settings ?? {})]
    .filter((value) => typeof value === 'string')
    .join(' ')

function listed(provider: DraftProvider): Promise<ListedModel[]> {
  const providerId = provider.id
  const { key, payload } = buildListModelsRequest(provider, kindOf(provider.kind))
  const known = listings.get(providerId)
  if (known?.key === key) return known.models
  const epoch = fetchEpoch
  const asked = api.listModels(payload).then(
    (result) => {
      if (epoch === fetchEpoch && listings.get(providerId)?.models === asked) {
        delete listProblems.value[providerId]
      }
      return result.models ?? []
    },
    (cause) => {
      const stillActive =
        open.value &&
        mounted.value &&
        epoch === fetchEpoch &&
        listings.get(providerId)?.models === asked
      if (stillActive) {
        const live = providers.value.find((item) => item.id === providerId)
        const sameDraft = !!live && buildListModelsRequest(live, kindOf(live.kind)).key === key
        if (
          sameDraft &&
          cause instanceof ApiError &&
          (cause.localized.key === 'error.modelCheck' ||
            cause.localized.key === 'error.modelCheckTimeout' ||
            cause.status === 502 ||
            cause.status === 503)
        ) {
          listProblems.value[providerId] = { key, message: tm(cause.localized) }
        } else {
          delete listProblems.value[providerId]
        }
      }
      // Asked again once the form changes, or the name is focused again.
      if (listings.get(providerId)?.models === asked) listings.delete(providerId)
      return []
    },
  )
  listings.set(providerId, { key, models: asked })
  return asked
}

function bumpProviderListingVersion(providerId: string) {
  providerListingVersions.value = {
    ...providerListingVersions.value,
    [providerId]: (providerListingVersions.value[providerId] ?? 0) + 1,
  }
}

async function fetchProviderModels(provider: DraftProvider) {
  const currentKind = kindOf(provider.kind)
  if (!currentKind) return
  const providerId = provider.id
  const { key, payload } = buildListModelsRequest(provider, currentKind)
  const epoch = fetchEpoch
  const seq = (fetchSeq.get(providerId) ?? 0) + 1
  fetchSeq.set(providerId, seq)
  delete listProblems.value[providerId]
  fetchingKeys.value = { ...fetchingKeys.value, [providerId]: key }

  const isCurrent = () => {
    if (!open.value || !mounted.value || epoch !== fetchEpoch) return false
    if (fetchSeq.get(providerId) !== seq) return false
    const live = providers.value.find((item) => item.id === providerId)
    if (!live) return false
    const liveKind = kindOf(live.kind)
    if (!liveKind) return false
    return buildListModelsRequest(live, liveKind).key === key
  }

  try {
    const rawRequest = api.listModels(payload)
    const inFlight: Promise<ListedModel[]> = rawRequest.then(
      (result) => {
        if (!isCurrent()) {
          if (listings.get(providerId)?.models === inFlight) listings.delete(providerId)
          return []
        }
        return result.models ?? []
      },
      () => {
        if (listings.get(providerId)?.models === inFlight) listings.delete(providerId)
        return []
      },
    )
    listings.set(providerId, { key, models: inFlight })
    bumpProviderListingVersion(providerId)

    const result = await rawRequest
    if (!isCurrent()) return
    const items = result.models ?? []
    listings.set(providerId, { key, models: Promise.resolve(items) })
    bumpProviderListingVersion(providerId)
    if (items.length) {
      toast.success(t('settings.fetchModelsOk', { count: items.length }))
    } else {
      toast(t('settings.fetchModelsEmpty'))
    }
  } catch (cause) {
    if (!isCurrent()) return
    const message =
      cause instanceof ApiError
        ? tm(cause.localized)
        : cause instanceof Error
          ? cause.message
          : String(cause)
    listProblems.value[providerId] = { key, message }
    bumpProviderListingVersion(providerId)
    reportError(message)
  } finally {
    if (
      epoch === fetchEpoch &&
      fetchSeq.get(providerId) === seq &&
      fetchingKeys.value[providerId] !== undefined
    ) {
      const next = { ...fetchingKeys.value }
      delete next[providerId]
      fetchingKeys.value = next
    }
  }
}

function providerErrorCount(provider: DraftProvider): number {
  return providerModelProblemCount(provider.id, models.value, problems.value)
}

function providerHasError(provider: DraftProvider): boolean {
  return providerErrorCount(provider) > 0 || !!listProblemOf(provider)
}

function configuredModelCount(provider: DraftProvider): number {
  return models.value.filter((model) => model.provider === provider.id && model.model.trim()).length
}

function providerStatusTone(provider: DraftProvider): Tone {
  if (!kindOf(provider.kind)) return 'neutral'
  if (providerHasError(provider)) return 'danger'
  if (configuredModelCount(provider) === 0) return 'neutral'
  return 'success'
}

function providerMetaText(provider: DraftProvider): string {
  if (!kindOf(provider.kind)) return t('settings.providerDisabledShort')
  const count = providerErrorCount(provider)
  if (count === 1) return t('settings.providerProblemOne')
  if (count > 1) return t('settings.providerProblems', { count })
  if (listProblemOf(provider)) return t('settings.fetchModelsFailed')
  return titleOf(provider.kind)
}

/**
 * The provider's models for what is typed, by name or by what the service calls them; all
 * of them once a whole name stands there.
 */
async function suggest(provider: DraftProvider, typed: string): Promise<AutocompleteOption[]> {
  const all = await listed(provider)
  const text = typed.trim().toLowerCase()
  const whole = all.some((model) => model.id.toLowerCase() === text)
  const matches = (model: ListedModel) =>
    model.id.toLowerCase().includes(text) || !!model.title?.toLowerCase().includes(text)
  return all
    .filter((model) => whole || !text || matches(model))
    .map((model) => ({ value: model.id, ...(model.title ? { description: model.title } : {}) }))
}

/** The settings a catalog entry fills in, to tell later whether the user changed them. */
const filledOf = (model: DraftModel) =>
  JSON.stringify([
    model.contextK,
    model.images,
    model.maxTokens,
    model.currency,
    model.priceInput,
    model.priceOutput,
    model.priceCacheRead,
    model.priceCacheWrite,
  ])

function fill(model: DraftModel, info: ModelInfo | null) {
  model.efforts = info?.efforts ?? null
  model.contextK = info?.contextTokens ? Math.floor(info.contextTokens / 1000) : null
  model.images = info?.images !== false
  model.maxTokens = info?.maxTokens ?? null
  model.currency = info?.price?.currency ?? 'USD'
  model.priceInput = info?.price?.input ?? null
  model.priceOutput = info?.price?.output ?? null
  model.priceCacheRead = info?.price?.cacheRead ?? null
  model.priceCacheWrite = info?.price?.cacheWrite ?? null
  model.filled = filledOf(model)
}

/**
 * A name nobody knows: what the catalog filled in for the name before goes, since it was
 * another model's; what the user typed in themselves stays.
 */
function unknown(model: DraftModel) {
  model.efforts = null
  if (model.filled !== null && model.filled === filledOf(model)) fill(model, null)
  model.filled = null
}

// Models being filled in from the catalog; saving waits for them.
const describing = new Set<Promise<void>>()

/**
 * Fill a model's settings in for its name, once per name: how much it reads and writes,
 * whether it looks at images, what it costs. From what its provider listed, else from the
 * catalog by the name alone; a name nobody knows keeps what the user typed in. `again` asks
 * anew for the same name, and says why when nothing comes back.
 */
function describe(model: DraftModel, again = false): Promise<void> {
  const name = model.model.trim()
  if (!again && name === model.described) return Promise.resolve()
  model.described = name
  if (!name) {
    unknown(model)
    return Promise.resolve()
  }
  const provider = providers.value.find((p) => p.id === model.provider)
  model.looking = true
  const filling = (async () => {
    let info: ModelInfo | null = null
    try {
      const known = provider
        ? (await listed(provider)).find((entry) => entry.id === name)?.info
        : undefined
      info = known ?? (await api.modelInfo(name, hintOf(provider))).info
    } catch (cause) {
      if (again && open.value && mounted.value) {
        reportError(cause instanceof ApiError ? tm(cause.localized) : String(cause))
      }
    }
    // Typed on meanwhile: the newer name is described by its own call.
    if (model.described !== name) return
    if (info) fill(model, info)
    else if (!again) unknown(model)
  })().finally(() => {
    model.looking = false
    describing.delete(filling)
  })
  describing.add(filling)
  return filling
}

/** Forget a stored secret: saving sends `null`, which the server treats as "clear". */
function clearSecret(provider: DraftProvider, key: string) {
  provider.settings[key] = null
  provider.secretsSet = provider.secretsSet.filter((name) => name !== key)
  invalidateProviderListings(provider.id)
}

/**
 * Save every tab at once; a tab never opened has nothing changed. A tab that turns its part
 * down keeps the dialog open, on that tab. Saved MCP servers then connect, so the dialog
 * stays open on MCP too: their tools show up to be marked.
 */
async function saveAll() {
  saving.value = true
  try {
    const parts: [SettingsTab, (() => Promise<boolean>) | undefined][] = [
      ['models', saveModels],
      ['search', search.value?.save],
      ['instructions', work.value.instructions?.save],
      ['commands', work.value.commands?.save],
      ['input', input.value?.save],
      ['notifications', notificationsTab.value?.save],
      ['statusBar', statusBarTab.value?.save],
      ['mcp', mcp.value?.save],
    ]
    for (const [part, save] of parts) {
      if (save && !(await save())) {
        tab.value = part
        return
      }
    }
    // A status bar edit can also arrive while the last tab is saving.
    if (statusBarTab.value?.dirty) {
      tab.value = 'statusBar'
      return
    }
    // A model that did not answer is saved all the same, and shown to be put right.
    if (problems.value.length) tab.value = 'models'
    else if (tab.value !== 'mcp') {
      mounted.value = false
      resetTransientUi()
      open.value = false
    }
  } finally {
    saving.value = false
  }
}

async function saveModels(): Promise<boolean> {
  if (!hiddenRoles.value) return true
  // Saving another tab must not contact every model again when none was edited.
  if (tab.value !== 'models' && modelDraft() === savedModelDraft.value) return true
  try {
    // A name typed and saved at once has its settings filled in first.
    for (const model of models.value) void describe(model)
    await Promise.all(describing)
    // A model without a name is left out, and so is a role that pointed at it.
    const kept = models.value.filter((model) => model.model.trim())
    const keep = (id: string | null) => (id && kept.some((m) => m.id === id) ? id : null)
    const hidden = hiddenRoles.value
    const bodies = providers.value.map((provider) => {
      const text = provider.extraBody.trim()
      if (!text) return {}
      let body: unknown
      try {
        body = JSON.parse(text)
      } catch {
        body = null
      }
      if (!body || typeof body !== 'object' || Array.isArray(body)) {
        provider.advanced = true
        selectSection(provider.id)
        throw new Error(t('settings.extraBodyInvalid', { name: provider.name || provider.id }))
      }
      return body as Record<string, unknown>
    })
    const keptCoordinatorModel = keep(coordinatorModel.value || null)
    const saved = await api.saveModelSettings({
      providers: providers.value.map((provider, at) => ({
        id: provider.id,
        kind: provider.kind,
        name: provider.name,
        settings: provider.settings,
        headers:
          !kindOf(provider.kind) || !kindOf(provider.kind)?.program
            ? headersInput(provider.headers)
            : [],
        env: !kindOf(provider.kind) || supportsEnv(provider.kind) ? pairsInput(provider.env) : [],
        extraBody: bodies[at]!,
        timeoutSeconds: provider.timeoutSeconds || null,
      })),
      models: kept.map((model) => ({
        id: model.id,
        provider: model.provider,
        model: model.model.trim(),
        ...(model.contextK ? { contextTokens: model.contextK * 1000 } : {}),
        ...(model.images ? {} : { images: false as const }),
        ...(model.note.trim() ? { note: model.note.trim() } : {}),
        ...(model.maxTokens ? { maxTokens: model.maxTokens } : {}),
        ...(model.efforts ? { efforts: model.efforts } : {}),
        ...(model.priceInput !== null && model.priceOutput !== null
          ? {
              price: {
                currency: model.currency,
                input: model.priceInput,
                output: model.priceOutput,
                ...(model.priceCacheRead !== null ? { cacheRead: model.priceCacheRead } : {}),
                ...(model.priceCacheWrite !== null ? { cacheWrite: model.priceCacheWrite } : {}),
              },
            }
          : {}),
      })),
      showCost: showCost.value,
      roles: {
        thread: {
          model: keep(threadModel.value) ?? kept[0]?.id ?? null,
          effort: threadEffort.value || null,
        },
        coordinator: {
          model: keptCoordinatorModel,
          effort:
            coordinatorEffort.value === 'default'
              ? keptCoordinatorModel
                ? null
                : 'default'
              : coordinatorEffort.value || null,
        },
        triage: {
          model: keep(hidden?.triage.model ?? null),
          effort: hidden?.triage.effort ?? null,
        },
        research: {
          model: keep(researchModel.value || null),
          effort: researchEffort.value || null,
        },
      },
    })
    load(saved)
    void refreshConversationModels()
    problems.value = saved.problems
    if (saved.problems.length) {
      const targetProviderId =
        selectedProvider.value !== null && providerErrorCount(selectedProvider.value) > 0
          ? selectedProvider.value.id
          : (() => {
              const firstProblem = saved.problems[0]
              const problemModel = models.value.find((model) => model.id === firstProblem?.model)
              return problemModel?.provider ?? firstProblem?.provider
            })()
      if (targetProviderId && providers.value.some((p) => p.id === targetProviderId)) {
        selectSection(targetProviderId)
      } else if (isNarrow.value) {
        narrowDetailOpen.value = true
      }
      const first = saved.problems[0]!
      const firstModel = models.value.find((model) => model.id === first.model)?.model
      const firstText = tm(first.problem)
      reportError(
        saved.problems.length === 1
          ? firstModel
            ? `${firstModel} · ${firstText}`
            : firstText
          : `${t('settings.providerProblems', { count: saved.problems.length })} · ${firstText}`,
      )
    }
    if (concurrency.value) concurrency.value = await api.saveConcurrency(concurrency.value)
    savedModelDraft.value = modelDraft()
    return true
  } catch (cause) {
    reportError(
      cause instanceof ApiError
        ? tm(cause.localized)
        : cause instanceof Error
          ? cause.message
          : String(cause),
    )
    tab.value = 'models'
    return false
  }
}
</script>

<template>
  <DouDialog
    v-model:open="open"
    :title="t('settings.title')"
    :width="920"
    :fullscreen="fullscreen"
    :class="{ 'settings-dialog-fullscreen': fullscreen, 'settings-dialog-narrow': isNarrow }"
  >
    <DouTabs
      v-model="tab"
      :placement="tabsPlacement"
      :height="tabsHeight"
      class="settings-tabs"
      :class="{ 'is-models-tab': tab === 'models' }"
    >
      <DouTabPanel value="models" :label="t('settings.tab.models')" :icon="CpuIcon">
        <DouSplitter
          v-model="masterWidth"
          unit="px"
          :min="196"
          :max="300"
          :min-end="320"
          :single-pane="isNarrow ? (narrowDetailOpen ? 'end' : 'start') : null"
          class="model-workbench"
          :class="{ 'is-narrow': isNarrow }"
        >
          <template #start>
            <aside class="model-master">
              <DouMenu v-model="masterMenuValue" :items="rolesMenuItems" class="model-nav-menu">
                <template #label="{ item }">
                  <span class="model-menu-label" data-testid="roles-nav-item">
                    <span class="model-menu-title">{{ item.label }}</span>
                    <ChevronRightIcon
                      v-if="isNarrow"
                      class="model-menu-chevron"
                      aria-hidden="true"
                    />
                  </span>
                </template>
                <template #description="{ item }">
                  <DouText size="sm" variant="tertiary" truncate>{{ item.description }}</DouText>
                </template>
              </DouMenu>

              <DouDivider class="model-master-divider" />

              <DouSpace justify="between" align="center" block class="model-master-head">
                <DouSpace :size="6" align="center">
                  <DouText size="sm" variant="tertiary" weight="medium">
                    {{ t('settings.providers') }}
                  </DouText>
                  <DouTag size="sm" variant="soft" round>{{ providers.length }}</DouTag>
                </DouSpace>
                <DouButton
                  size="xs"
                  variant="ghost"
                  :disabled="!kinds.length"
                  :aria-label="t('settings.add')"
                  :title="t('settings.add')"
                  data-testid="add-provider-button"
                  @click="addProvider"
                >
                  <template #leading><PlusIcon /></template>
                  {{ t('settings.addPair') }}
                </DouButton>
              </DouSpace>

              <DouInput
                v-if="showProviderSearch"
                v-model="providerSearch"
                size="sm"
                clearable
                :placeholder="t('settings.searchProviders')"
                :aria-label="t('settings.searchProviders')"
                data-testid="provider-search-input"
              >
                <template #prefix><SearchIcon /></template>
              </DouInput>

              <div class="model-provider-scroll">
                <DouScrollbar height="100%">
                  <DouEmpty
                    v-if="!providers.length"
                    size="sm"
                    :description="t('settings.noProviders')"
                  />
                  <DouEmpty
                    v-else-if="!filteredProviders.length"
                    size="sm"
                    :description="t('settings.noMatchingProviders')"
                  />
                  <DouMenu
                    v-else
                    v-model="masterMenuValue"
                    :items="providerMenuItems"
                    class="model-nav-menu"
                  >
                    <template #label="{ item }">
                      <span
                        v-if="providerById.get(String(item.key))"
                        class="model-menu-label"
                        :class="{
                          'is-disabled': !kindOf(providerById.get(String(item.key))!.kind),
                        }"
                        :data-provider-id="String(item.key)"
                      >
                        <DouStatusDot
                          size="sm"
                          :tone="providerStatusTone(providerById.get(String(item.key))!)"
                          class="model-menu-status"
                        >
                          {{ providerDisplayName(providerById.get(String(item.key))!) }}
                        </DouStatusDot>
                        <DouText
                          size="sm"
                          variant="tertiary"
                          weight="regular"
                          class="model-menu-count"
                        >
                          {{ configuredModelCount(providerById.get(String(item.key))!) }}
                        </DouText>
                        <ChevronRightIcon
                          v-if="isNarrow"
                          class="model-menu-chevron"
                          aria-hidden="true"
                        />
                      </span>
                    </template>
                    <template #description="{ item }">
                      <DouText
                        v-if="providerById.get(String(item.key))"
                        size="sm"
                        :variant="
                          providerHasError(providerById.get(String(item.key))!)
                            ? 'default'
                            : 'tertiary'
                        "
                        :tone="
                          providerHasError(providerById.get(String(item.key))!)
                            ? 'danger'
                            : undefined
                        "
                        truncate
                      >
                        {{ item.description }}
                      </DouText>
                    </template>
                  </DouMenu>
                </DouScrollbar>
              </div>
            </aside>
          </template>

          <template #end>
            <section class="model-detail">
              <DouScrollbar height="100%">
                <div class="model-detail-content">
                  <ModelRolesPanel
                    v-if="showingRoles || !selectedProvider"
                    v-model:thread-path="threadPath"
                    v-model:coordinator-path="coordinatorPath"
                    v-model:research-path="researchPath"
                    v-model:show-cost="showCost"
                    :show-back="isNarrow"
                    :has-providers="providers.length > 0"
                    :can-add-provider="kinds.length > 0"
                    :thread-options="threadOptions"
                    :coordinator-options="coordinatorOptions"
                    :research-options="researchOptions"
                    :concurrency="concurrency"
                    :priced="priced"
                    :overview-models="overviewModels"
                    @back="narrowDetailOpen = false"
                    @select-provider="selectSection"
                    @add-provider="addProvider"
                  />
                  <ModelProviderEditor
                    v-else
                    :key="selectedProvider.id"
                    :provider="selectedProvider"
                    :models="modelsOf(selectedProvider)"
                    :kind="kindOf(selectedProvider.kind)"
                    :kind-title="titleOf(selectedProvider.kind)"
                    :kind-options="kindOptionsFor(selectedProvider.kind)"
                    :several="several"
                    :show-back="isNarrow"
                    :listing-key="listingKeyOf(selectedProvider)"
                    :problem-of="problemOf"
                    :list-problem="listProblemOf(selectedProvider)"
                    :fetching="isFetchingProvider(selectedProvider)"
                    :status-tone="providerStatusTone(selectedProvider)"
                    :suggest="suggest"
                    :describe="describe"
                    @back="narrowDetailOpen = false"
                    @change-kind="(kind) => setKind(selectedProvider!, kind)"
                    @clear-secret="(key) => clearSecret(selectedProvider!, key)"
                    @fetch-models="fetchProviderModels(selectedProvider!)"
                    @remove-provider="removeProvider(selectedProvider!.id)"
                    @add-model="addModel(selectedProvider!.id)"
                    @remove-model="removeModel"
                  />
                </div>
              </DouScrollbar>
            </section>
          </template>
        </DouSplitter>
      </DouTabPanel>
      <DouTabPanel value="search" :label="t('settings.tab.search')" :icon="GlobeIcon">
        <SearchSettings v-if="mounted" ref="search" />
      </DouTabPanel>
      <DouTabPanel
        v-for="part in WORK_PARTS"
        :key="part"
        :value="part"
        :label="t(`settings.tab.${part}`)"
        :icon="WORK_PART_ICONS[part]"
      >
        <WorkSettings
          v-if="mounted"
          :ref="(el) => (work[part] = el as InstanceType<typeof WorkSettings> | null)"
          :part="part"
        />
      </DouTabPanel>
      <DouTabPanel value="input" :label="t('settings.tab.input')" :icon="SlidersIcon">
        <InputSettings v-if="mounted" ref="input" />
      </DouTabPanel>
      <DouTabPanel value="notifications" :label="t('settings.tab.notifications')" :icon="BellIcon">
        <NotificationSettings
          v-if="mounted"
          ref="notificationsTab"
          @open-plugins="tab = 'plugins'"
        />
      </DouTabPanel>
      <DouTabPanel value="statusBar" :label="t('settings.tab.statusBar')" :icon="PanelBottomIcon">
        <StatusBarSettings v-if="mounted" ref="statusBarTab" @open-plugins="tab = 'plugins'" />
      </DouTabPanel>
      <DouTabPanel value="mcp" :label="t('settings.tab.mcp')" :icon="McpServerIcon">
        <McpSettings v-if="mounted" ref="mcp" />
      </DouTabPanel>
      <DouTabPanel value="plugins" :label="t('settings.tab.plugins')" :icon="PlugIcon">
        <PluginSettings v-if="open && tab === 'plugins'" @changed="reloadKinds" />
      </DouTabPanel>
      <DouTabPanel value="data" :label="t('settings.tab.data')" :icon="DatabaseIcon">
        <DataTab v-if="open" />
      </DouTabPanel>
      <DouTabPanel value="updates" :label="t('settings.tab.updates')" :icon="RefreshIcon">
        <template #label>
          <span class="settings-tab-label">
            <span>{{ t('settings.tab.updates') }}</span>
            <DouBadge
              v-if="showUpdatesTabBadge"
              dot
              :tone="updatesTabBadgeTone"
              :label="updatesTabBadgeLabel"
            />
          </span>
        </template>
        <UpdatesSettings v-if="open && tab === 'updates'" />
      </DouTabPanel>
    </DouTabs>
    <template v-if="showSaveFooter || !fullscreen || !duoRailVisible" #footer="{ close }">
      <DouButton v-if="!showSaveFooter" @click="close">{{ t('view.close') }}</DouButton>
      <template v-else>
        <DouButton variant="ghost" @click="discardAndClose">{{ t('settings.cancel') }}</DouButton>
        <DouButton tone="primary" :loading="saving" :disabled="search?.checking" @click="saveAll">
          {{ t('settings.save') }}
        </DouButton>
      </template>
    </template>
  </DouDialog>
</template>

<style scoped>
.settings-dialog-fullscreen :deep(.dou-dialog__body) {
  display: flex;
  flex-direction: column;
  overflow: hidden;
}

.settings-dialog-narrow {
  --dou-dialog-padding: 16px;
}

/* Scroll to the footer and leave room for enlarged touch targets on the right.
   Keep the dialog padding and DouTabs' 4px focus ring space inside the scrollable area. */
.settings-tabs:not(.is-models-tab) > :deep(.dou-tabs__panel) {
  margin-right: calc(-1 * var(--dou-dialog-padding));
  margin-bottom: calc(-1 * var(--dou-dialog-padding));
  padding-right: calc(var(--dou-dialog-padding) + 4px);
  padding-bottom: calc(var(--dou-dialog-padding) + 4px);
  overscroll-behavior-x: none;
}

.settings-tabs.is-models-tab :deep(.dou-tabs__panel:not([hidden])) {
  display: flex;
  flex-direction: column;
  overflow: hidden;
  padding-bottom: 0;
}

.settings-tab-label {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.model-workbench {
  flex: 1;
  height: 100%;
  min-height: 0;
}

.model-workbench :deep(.dou-splitter__pane) {
  overflow: hidden;
}

.model-master {
  display: flex;
  flex-direction: column;
  gap: 8px;
  height: 100%;
  min-height: 0;
  padding: 2px 12px 0 2px;
}

.model-workbench.is-narrow .model-master {
  padding: 2px 2px 0;
}

.model-master-head {
  flex: none;
  padding-inline: 2px;
}

.model-master-divider {
  --dou-divider-spacing: 0px;
}

.model-provider-scroll {
  flex: 1;
  min-height: 0;
}

.model-provider-scroll :deep(.dou-scrollbar__view),
.model-detail :deep(.dou-scrollbar__view) {
  width: 100%;
}

.model-nav-menu {
  flex: none;
  --dou-menu-title-height: 20px;
  --dou-menu-padding-y: 8px;
  --dou-menu-padding-x: 10px;
  --dou-menu-description-gap: 4px;
}

/* DouMenu trims the description to cap height. Match it so the title adds no extra space above. */
@supports (text-box: trim-both cap alphabetic) {
  .model-nav-menu {
    --dou-menu-title-height: 1cap;
    --dou-menu-padding-y: 10px;
    --dou-menu-description-gap: 8px;
  }
}

.model-menu-label {
  display: flex;
  flex: 1;
  align-items: center;
  gap: 6px;
  width: 100%;
  min-width: 0;
}

.model-menu-label.is-disabled {
  opacity: 0.72;
}

.model-menu-title {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.model-menu-status {
  flex: 1;
  min-width: 0;
}

.model-menu-count {
  flex: none;
  line-height: 1;
  font-variant-numeric: tabular-nums;
  text-box: trim-both cap alphabetic;
}

.model-menu-chevron {
  flex: none;
  width: 14px;
  height: 14px;
  color: var(--dou-color-text-tertiary);
}

.model-detail {
  height: 100%;
  min-width: 0;
  min-height: 0;
  overflow: hidden;
}

.model-detail-content {
  padding: 2px 6px 12px 16px;
}

.model-workbench.is-narrow .model-detail-content {
  padding: 2px 8px 12px;
}
</style>
