<script setup lang="ts">
import {
  DouAlert,
  DouBadge,
  DouButton,
  DouDialog,
  DouInput,
  DouStatusDot,
  DouTabPanel,
  DouTabs,
  toast,
  useBreakpoints,
  type AutocompleteOption,
  type CascaderOption,
  type CascaderValue,
  type Tone,
} from 'dou-ui'
import {
  BellIcon,
  ChevronLeftIcon,
  ChevronRightIcon,
  CpuIcon,
  DatabaseIcon,
  GlobeIcon,
  McpServerIcon,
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
import { applyModelSettings, refreshConversationModels, state } from '../store'
import { hasUpdateIndicator, updateIndicatorLabel, updateIndicatorTone } from '../update-restart'
import { coordinatorDefaultEffort, EFFORTS, effortsOf, effortWithin } from '../effort'
import { lt, t, tm } from '../i18n'
import InputSettings from './InputSettings.vue'
import McpSettings from './McpSettings.vue'
import ModelProviderEditor from './ModelProviderEditor.vue'
import ModelRolesPanel from './ModelRolesPanel.vue'
import NotificationSettings from './NotificationSettings.vue'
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

const props = defineProps<{ layoutMode?: WorkspaceLayoutMode }>()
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
const error = ref<string | null>(null)
// The models just saved that did not answer when asked, shown where each is set up.
const problems = ref<ModelProblem[]>([])
const savedModelDraft = ref('')
/** Keeps child settings mounted across accidental close/reopen while unsaved edits remain. */
const mounted = ref(false)

/** Master-detail navigation state for the models workbench (UI-only, excluded from dirty check). */
const selectedSection = ref<ModelWorkbenchSelection>('')
const narrowDetailOpen = ref(false)
const providerSearch = ref('')
const fetchingProviderId = ref<string | null>(null)
// What each provider lists, asked once for what is typed into it: its address and key.
const listings = new Map<string, { key: string; models: Promise<ListedModel[]> }>()
// Why a provider's models could not be listed, shown inline in the provider editor and autocomplete.
const listProblems = ref<Record<string, string>>({})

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
const currentDetailTitle = computed(() =>
  showingRoles.value || !selectedProvider.value
    ? t('settings.rolesEntry')
    : providerDisplayName(selectedProvider.value),
)

watch(isNarrow, (narrow) => {
  if (narrow) narrowDetailOpen.value = false
})

function selectSection(section: ModelWorkbenchSelection) {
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
  const providerById = new Map(providers.value.map((provider) => [provider.id, provider]))
  const problemIds = new Set(problems.value.map((problem) => problem.model))
  const list: ModelOverviewItem[] = []
  for (const model of models.value) {
    const name = model.model.trim()
    if (!name) continue
    const provider = providerById.get(model.provider)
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
  listings.clear()
  listProblems.value = {}
  fetchingProviderId.value = null
  providers.value = settings.providers.map((provider) => {
    const extra = Object.keys(provider.extraBody).length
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
    lookError: null,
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
  | 'mcp'
  | 'plugins'
  | 'data'
  | 'updates'
type WorkPart = 'instructions' | 'commands'
const tab = defineModel<SettingsTab>('tab', { default: 'models' })
const mcp = ref<InstanceType<typeof McpSettings> | null>(null)
const input = ref<InstanceType<typeof InputSettings> | null>(null)
const notificationsTab = ref<InstanceType<typeof NotificationSettings> | null>(null)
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
  listings.clear()
  listProblems.value = {}
  fetchingProviderId.value = null
}

function discardAndClose() {
  mounted.value = false
  savedModelDraft.value = ''
  error.value = null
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
    kinds.value = latest.kinds
    listings.clear()
    listProblems.value = {}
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
        error.value = null
        problems.value = []
        resetTransientUi()
      }
      return
    }
    if (mounted.value && hasUnsavedChanges.value) return
    mounted.value = true
    error.value = null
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
      error.value = cause instanceof ApiError ? tm(cause.localized) : String(cause)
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
  selectedSection.value = id
  if (isNarrow.value) narrowDetailOpen.value = true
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
  listings.delete(provider.id)
  delete listProblems.value[provider.id]
  for (const model of modelsOf(provider)) presetModel(model)
}

/** An agent program runs the model it is itself set to, unless told another. */
function presetModel(model: DraftModel) {
  const provider = providers.value.find((p) => p.id === model.provider)
  if (provider && kindOf(provider.kind)?.program && !model.model.trim()) model.model = 'default'
}

function removeProvider(id: string) {
  const index = providers.value.findIndex((provider) => provider.id === id)
  providers.value = providers.value.filter((provider) => provider.id !== id)
  listings.delete(id)
  delete listProblems.value[id]
  if (fetchingProviderId.value === id) fetchingProviderId.value = null
  // Its models go with it.
  for (const model of models.value.filter((m) => m.provider === id)) removeModel(model.id)
  if (selectedSection.value === id) {
    selectedSection.value = providers.value[index]?.id ?? providers.value[index - 1]?.id ?? 'roles'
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
    lookError: null,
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
  const { key, payload } = buildListModelsRequest(provider, kindOf(provider.kind))
  const known = listings.get(provider.id)
  if (known?.key === key) return known.models
  const asked = api.listModels(payload).then(
    (result) => {
      delete listProblems.value[provider.id]
      return result.models ?? []
    },
    (cause) => {
      // Not filled in far enough to ask (no address, no key) is no problem to show.
      if (
        cause instanceof ApiError &&
        (cause.localized.key === 'error.modelCheck' ||
          cause.localized.key === 'error.modelCheckTimeout' ||
          cause.status === 502 ||
          cause.status === 503)
      ) {
        listProblems.value[provider.id] = tm(cause.localized)
      } else delete listProblems.value[provider.id]
      // Asked again once the form changes, or the name is focused again.
      if (listings.get(provider.id)?.models === asked) listings.delete(provider.id)
      return []
    },
  )
  listings.set(provider.id, { key, models: asked })
  return asked
}

async function fetchProviderModels(provider: DraftProvider) {
  if (!kindOf(provider.kind)) return
  const providerId = provider.id
  const { key, payload } = buildListModelsRequest(provider, kindOf(provider.kind))
  listings.delete(providerId)
  delete listProblems.value[providerId]
  fetchingProviderId.value = providerId
  try {
    const result = await api.listModels(payload)
    if (!providers.value.some((item) => item.id === providerId)) return
    const items = result.models ?? []
    listings.set(providerId, { key, models: Promise.resolve(items) })
    if (items.length) {
      toast.success(t('settings.fetchModelsOk', { count: items.length }))
    } else {
      toast(t('settings.fetchModelsEmpty'))
    }
  } catch (cause) {
    if (!providers.value.some((item) => item.id === providerId)) return
    listProblems.value[providerId] =
      cause instanceof ApiError
        ? tm(cause.localized)
        : cause instanceof Error
          ? cause.message
          : String(cause)
  } finally {
    if (fetchingProviderId.value === providerId) fetchingProviderId.value = null
  }
}

function providerErrorCount(provider: DraftProvider): number {
  return providerModelProblemCount(provider.id, models.value, problems.value)
}

function providerHasError(provider: DraftProvider): boolean {
  return providerErrorCount(provider) > 0 || !!listProblems.value[provider.id]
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
  if (listProblems.value[provider.id]) return t('settings.fetchModelsFailed')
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
  model.lookError = null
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
      if (again) model.lookError = cause instanceof ApiError ? tm(cause.localized) : String(cause)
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
      ['mcp', mcp.value?.save],
    ]
    for (const [part, save] of parts) {
      if (save && !(await save())) {
        tab.value = part
        return
      }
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
  error.value = null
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
        selectedSection.value = provider.id
        if (isNarrow.value) narrowDetailOpen.value = true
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
      const activeHasProblem =
        selectedProvider.value !== null && providerErrorCount(selectedProvider.value) > 0
      if (!activeHasProblem) {
        const firstProblem = saved.problems[0]
        const problemModel = models.value.find((model) => model.id === firstProblem?.model)
        const problemProviderId = problemModel?.provider ?? firstProblem?.provider
        if (problemProviderId && providers.value.some((p) => p.id === problemProviderId)) {
          selectedSection.value = problemProviderId
        }
      }
      if (isNarrow.value) narrowDetailOpen.value = true
    }
    if (concurrency.value) concurrency.value = await api.saveConcurrency(concurrency.value)
    savedModelDraft.value = modelDraft()
    return true
  } catch (cause) {
    error.value =
      cause instanceof ApiError
        ? tm(cause.localized)
        : cause instanceof Error
          ? cause.message
          : String(cause)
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
        <div
          class="model-workbench"
          :class="{ 'is-narrow': isNarrow, 'is-narrow-detail': isNarrow && narrowDetailOpen }"
        >
          <DouAlert v-if="error" tone="danger" class="model-workbench-error">
            {{ error }}
          </DouAlert>

          <div class="model-workbench-body">
            <aside v-show="!isNarrow || !narrowDetailOpen" class="model-master">
              <button
                type="button"
                class="model-roles-entry"
                :class="{ 'is-active': !isNarrow && showingRoles }"
                :aria-current="showingRoles ? 'true' : undefined"
                data-testid="roles-nav-item"
                @click="selectSection('roles')"
              >
                <div class="model-roles-entry-main">
                  <div class="model-roles-entry-title">
                    <SlidersIcon class="model-roles-entry-icon" />
                    <span>{{ t('settings.rolesEntry') }}</span>
                  </div>
                  <div class="model-roles-entry-sub">{{ rolesSummary }}</div>
                </div>
                <ChevronRightIcon class="model-roles-entry-chevron" />
              </button>

              <div class="model-master-head">
                <div class="model-master-title">
                  <span>{{ t('settings.providers') }}</span>
                  <span class="model-master-count">{{ providers.length }}</span>
                </div>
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
              </div>

              <div v-if="showProviderSearch" class="model-master-search">
                <DouInput
                  v-model="providerSearch"
                  size="sm"
                  clearable
                  :placeholder="t('settings.searchProviders')"
                  :aria-label="t('settings.searchProviders')"
                  data-testid="provider-search-input"
                >
                  <template #prefix><SearchIcon /></template>
                </DouInput>
              </div>

              <div class="model-provider-list">
                <div v-if="!providers.length" class="model-provider-empty">
                  {{ t('settings.noProviders') }}
                </div>
                <div v-else-if="!filteredProviders.length" class="model-provider-empty">
                  {{ t('settings.noMatchingProviders') }}
                </div>
                <button
                  v-for="provider in filteredProviders"
                  :key="provider.id"
                  type="button"
                  class="model-provider-item"
                  :class="{
                    'is-active': !isNarrow && selectedSection === provider.id,
                    'is-disabled': !kindOf(provider.kind),
                  }"
                  :aria-current="selectedSection === provider.id ? 'true' : undefined"
                  :data-provider-id="provider.id"
                  @click="selectSection(provider.id)"
                >
                  <DouStatusDot size="sm" :tone="providerStatusTone(provider)" />
                  <div class="model-provider-item-body">
                    <div class="model-provider-item-top">
                      <span class="model-provider-item-name">
                        {{ providerDisplayName(provider) }}
                      </span>
                      <span class="model-provider-item-count">
                        {{ configuredModelCount(provider) }}
                      </span>
                    </div>
                    <div
                      class="model-provider-item-meta"
                      :class="{ 'is-error': providerHasError(provider) }"
                    >
                      {{ providerMetaText(provider) }}
                    </div>
                  </div>
                  <ChevronRightIcon v-if="isNarrow" class="model-provider-item-chevron" />
                </button>
              </div>
            </aside>

            <section v-show="!isNarrow || narrowDetailOpen" class="model-detail">
              <div v-if="isNarrow" class="model-narrow-bar">
                <DouButton
                  size="sm"
                  variant="ghost"
                  data-testid="narrow-back-button"
                  @click="narrowDetailOpen = false"
                >
                  <template #leading><ChevronLeftIcon /></template>
                  {{ t('settings.tab.models') }}
                </DouButton>
                <span class="model-narrow-title">{{ currentDetailTitle }}</span>
              </div>

              <div class="model-detail-scroll">
                <ModelRolesPanel
                  v-if="showingRoles || !selectedProvider"
                  v-model:thread-path="threadPath"
                  v-model:coordinator-path="coordinatorPath"
                  v-model:research-path="researchPath"
                  v-model:show-cost="showCost"
                  :has-providers="providers.length > 0"
                  :can-add-provider="kinds.length > 0"
                  :thread-options="threadOptions"
                  :coordinator-options="coordinatorOptions"
                  :research-options="researchOptions"
                  :concurrency="concurrency"
                  :priced="priced"
                  :overview-models="overviewModels"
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
                  :problem-of="problemOf"
                  :list-problem="listProblems[selectedProvider.id] ?? null"
                  :fetching="fetchingProviderId === selectedProvider.id"
                  :status-tone="providerStatusTone(selectedProvider)"
                  :suggest="(typed) => suggest(selectedProvider!, typed)"
                  :describe="describe"
                  @change-kind="(kind) => setKind(selectedProvider!, kind)"
                  @clear-secret="(key) => clearSecret(selectedProvider!, key)"
                  @fetch-models="fetchProviderModels(selectedProvider!)"
                  @remove-provider="removeProvider(selectedProvider!.id)"
                  @add-model="addModel(selectedProvider!.id)"
                  @remove-model="removeModel"
                />
              </div>
            </section>
          </div>
        </div>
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
    <template #footer="{ close }">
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
.settings-dialog-fullscreen {
  padding-top: var(--ariadne-safe-top);
  padding-right: var(--ariadne-safe-right);
  padding-bottom: var(--ariadne-safe-bottom);
  padding-left: var(--ariadne-safe-left);
}

.settings-dialog-fullscreen :deep(.dou-dialog__body) {
  display: flex;
  flex-direction: column;
  overflow: hidden;
}

.settings-dialog-narrow {
  --dou-dialog-padding: 16px;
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
  display: flex;
  flex-direction: column;
  gap: 12px;
  height: 100%;
  min-height: 0;
  overflow: hidden;
}

.model-workbench-error {
  flex: none;
}

.model-workbench-body {
  display: flex;
  flex: 1;
  min-width: 0;
  min-height: 0;
  overflow: hidden;
}

.model-master {
  display: flex;
  flex: none;
  flex-direction: column;
  gap: 10px;
  width: clamp(192px, 31%, 224px);
  min-height: 0;
  padding-inline-end: 14px;
  border-inline-end: 1px solid var(--dou-color-border);
}

.model-workbench.is-narrow .model-master {
  flex: 1;
  width: 100%;
  padding-inline-end: 0;
  border-inline-end: 0;
}

.model-roles-entry {
  display: flex;
  flex: none;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  width: 100%;
  padding: 8px 10px;
  border: 1px solid var(--dou-color-border);
  border-radius: var(--dou-radius-control);
  background: color-mix(in oklab, var(--dou-color-text) 2%, var(--dou-color-bg-surface));
  color: var(--dou-color-text);
  font: inherit;
  text-align: left;
  cursor: pointer;
  transition:
    background-color var(--dou-motion-duration-fast) var(--dou-motion-easing),
    border-color var(--dou-motion-duration-fast) var(--dou-motion-easing),
    color var(--dou-motion-duration-fast) var(--dou-motion-easing);
}

.model-roles-entry:hover {
  border-color: var(--dou-color-border-strong);
  background: var(--dou-color-bg-muted);
}

.model-roles-entry.is-active {
  border-color: color-mix(in oklab, var(--dou-color-primary) 28%, transparent);
  background: var(--dou-color-primary-soft);
  color: var(--dou-color-primary-text);
}

.model-roles-entry:focus-visible {
  outline: 2px solid var(--dou-color-focus);
  outline-offset: 1px;
}

.model-roles-entry-main {
  display: flex;
  flex: 1;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.model-roles-entry-title {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: var(--dou-font-size-sm);
  font-weight: var(--dou-font-weight-medium);
  line-height: 1.3;
}

.model-roles-entry-icon {
  flex: none;
  width: 14px;
  height: 14px;
}

.model-roles-entry-sub {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--dou-color-text-tertiary);
  font-size: 11.5px;
  line-height: 1.35;
}

.model-roles-entry.is-active .model-roles-entry-sub {
  color: color-mix(in oklab, var(--dou-color-primary-text) 78%, var(--dou-color-text-secondary));
}

.model-roles-entry-chevron {
  flex: none;
  width: 14px;
  height: 14px;
  color: var(--dou-color-text-tertiary);
}

.model-master-head {
  display: flex;
  flex: none;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  padding-top: 2px;
}

.model-master-title {
  display: flex;
  align-items: center;
  gap: 6px;
  color: var(--dou-color-text-tertiary);
  font-size: 12px;
  font-weight: var(--dou-font-weight-medium);
}

.model-master-count {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 18px;
  height: 18px;
  padding: 0 5px;
  border-radius: var(--dou-radius-full);
  background: var(--dou-color-bg-muted);
  color: var(--dou-color-text-secondary);
  font-size: 11px;
  font-variant-numeric: tabular-nums;
}

.model-master-search {
  flex: none;
}

.model-provider-list {
  display: flex;
  flex: 1;
  flex-direction: column;
  gap: 3px;
  min-height: 0;
  overflow-y: auto;
  overscroll-behavior: contain;
  padding: 2px 2px 4px 0;
}

.model-provider-empty {
  padding: 20px 8px;
  color: var(--dou-color-text-tertiary);
  font-size: 12px;
  text-align: center;
}

.model-provider-item {
  display: flex;
  flex: none;
  align-items: center;
  gap: 8px;
  width: 100%;
  padding: 7px 9px;
  border: 1px solid transparent;
  border-radius: var(--dou-radius-control);
  background: transparent;
  color: var(--dou-color-text);
  font: inherit;
  text-align: left;
  cursor: pointer;
  transition:
    background-color var(--dou-motion-duration-fast) var(--dou-motion-easing),
    border-color var(--dou-motion-duration-fast) var(--dou-motion-easing),
    color var(--dou-motion-duration-fast) var(--dou-motion-easing);
}

.model-provider-item:hover {
  background: var(--dou-color-bg-muted);
}

.model-provider-item.is-active {
  border-color: color-mix(in oklab, var(--dou-color-primary) 28%, transparent);
  background: var(--dou-color-primary-soft);
}

.model-provider-item.is-disabled {
  opacity: 0.72;
}

.model-provider-item:focus-visible {
  outline: 2px solid var(--dou-color-focus);
  outline-offset: 1px;
}

.model-provider-item-body {
  display: flex;
  flex: 1;
  flex-direction: column;
  gap: 1px;
  min-width: 0;
}

.model-provider-item-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
}

.model-provider-item-name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--dou-font-size-sm);
  font-weight: var(--dou-font-weight-medium);
  line-height: 1.35;
}

.model-provider-item.is-active .model-provider-item-name {
  color: var(--dou-color-primary-text);
}

.model-provider-item-count {
  flex: none;
  color: var(--dou-color-text-tertiary);
  font-size: 11.5px;
  font-variant-numeric: tabular-nums;
}

.model-provider-item-meta {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--dou-color-text-tertiary);
  font-size: 11.5px;
  line-height: 1.35;
}

.model-provider-item-meta.is-error {
  color: var(--dou-color-danger-text);
}

.model-provider-item-chevron {
  flex: none;
  width: 14px;
  height: 14px;
  color: var(--dou-color-text-tertiary);
}

.model-detail {
  display: flex;
  flex: 1;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  overflow: hidden;
}

.model-narrow-bar {
  display: flex;
  flex: none;
  align-items: center;
  gap: 8px;
  padding-bottom: 10px;
  margin-bottom: 12px;
  border-bottom: 1px solid var(--dou-color-border-subtle);
}

.model-narrow-title {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--dou-color-text);
  font-size: var(--dou-font-size-sm);
  font-weight: var(--dou-font-weight-bold);
}

.model-detail-scroll {
  flex: 1;
  min-width: 0;
  min-height: 0;
  overflow-y: auto;
  overscroll-behavior: contain;
  padding: 2px 4px 12px 16px;
}

.model-workbench.is-narrow .model-detail-scroll {
  padding: 2px 2px 12px 0;
}
</style>
