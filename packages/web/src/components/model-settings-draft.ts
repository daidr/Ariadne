import type { Currency, Effort, ModelKind, ModelProblem } from '../api'
import type { DraftHeader } from './ProviderHeaders.vue'
import type { DraftPair } from './SecretPairs.vue'

export interface DraftProvider {
  id: string
  kind: string
  name: string
  settings: Record<string, unknown>
  secretsSet: string[]
  headers: DraftHeader[]
  env: DraftPair[]
  /** The extra body fields as JSON text, checked on save. */
  extraBody: string
  timeoutSeconds: number | null
  /** The request options or environment variables are shown; starts open when any is set. */
  advanced: boolean
}

export interface DraftModel {
  id: string
  provider: string
  model: string
  /** In thousands of tokens; empty uses the default. */
  contextK: number | null
  /** Whether it looks at images; off for text-only models. */
  images: boolean
  note: string
  maxTokens: number | null
  /** Per million tokens; a price needs input and output, the cache ones default to input. */
  currency: Currency
  priceInput: number | null
  priceOutput: number | null
  priceCacheRead: number | null
  priceCacheWrite: number | null
  /** Everything past its name is shown: filled in from the catalog, there to be corrected. */
  open: boolean
  looking: boolean
  /** Why the catalog could not fill it in, when the user asked it to. */
  lookError: string | null
  /** The name its settings were last filled in for; another name gets them filled anew. */
  described: string
  /** What the catalog last filled in, untouched since; `null` for the user's own values. */
  filled: string | null
  /** The efforts it accepts, as its service or the catalog said; `null` when unknown. */
  efforts: Effort[] | null
}

export type ModelWorkbenchSelection = 'roles' | string

export interface ModelOverviewItem {
  id: string
  model: string
  providerId: string
  providerName: string
  hasProblem: boolean
}

export interface ListModelsDraftRequest {
  key: string
  payload: {
    id: string
    kind: string
    settings: Record<string, unknown>
    env?: { name: string; value: string }[]
    headers?: { name: string; value: string; secret: boolean }[]
  }
}

export function buildListModelsRequest(
  provider: DraftProvider,
  kind: ModelKind | undefined,
): ListModelsDraftRequest {
  const draftEnv = kind?.supportsEnv
    ? provider.env
        .filter((pair) => pair.name.trim() && (pair.stored || pair.value !== ''))
        .map((pair) => ({ name: pair.name.trim(), value: pair.value }))
    : undefined
  const draftHeaders =
    kind && !kind.program
      ? provider.headers
          .filter(
            (pair) => pair.name.trim() && ((pair.storedSecret && pair.secret) || pair.value !== ''),
          )
          .map((pair) => ({ name: pair.name.trim(), value: pair.value, secret: pair.secret }))
      : undefined
  const key = JSON.stringify([
    provider.kind,
    provider.settings,
    provider.secretsSet,
    draftEnv,
    draftHeaders,
  ])
  return {
    key,
    payload: {
      id: provider.id,
      kind: provider.kind,
      settings: provider.settings,
      ...(draftEnv !== undefined ? { env: draftEnv } : {}),
      ...(draftHeaders !== undefined ? { headers: draftHeaders } : {}),
    },
  }
}

export function filterDraftProviders(
  providers: readonly DraftProvider[],
  models: readonly DraftModel[],
  titleOf: (kind: string) => string,
  query: string,
): DraftProvider[] {
  const text = query.trim().toLowerCase()
  if (!text) return [...providers]
  return providers.filter((provider) => {
    if (provider.name.toLowerCase().includes(text)) return true
    if (provider.kind.toLowerCase().includes(text)) return true
    if (titleOf(provider.kind).toLowerCase().includes(text)) return true
    return models.some(
      (model) => model.provider === provider.id && model.model.toLowerCase().includes(text),
    )
  })
}

export function providerModelProblemCount(
  providerId: string,
  models: readonly DraftModel[],
  problems: readonly ModelProblem[],
): number {
  if (!problems.length) return 0
  const problemIds = new Set(problems.map((item) => item.model))
  let count = 0
  for (const model of models) {
    if (model.provider === providerId && problemIds.has(model.id)) count += 1
  }
  return count
}

export function advancedSettingCount(provider: DraftProvider, kind: ModelKind | undefined): number {
  if (!kind) return 0
  if (kind.program) {
    if (!kind.supportsEnv) return 0
    return provider.env.filter((pair) => pair.name.trim() || pair.stored).length
  }
  const headerCount = provider.headers.filter(
    (pair) => pair.name.trim() || pair.storedSecret,
  ).length
  return headerCount + (provider.extraBody.trim() ? 1 : 0) + (provider.timeoutSeconds ? 1 : 0)
}

export function formatModelBrief(
  model: DraftModel,
  labels: { images: string; textOnly: string },
): string {
  if (!model.model.trim()) return ''
  const parts: string[] = []
  const hasPrice = model.priceInput !== null && model.priceOutput !== null
  if (model.contextK) parts.push(`${model.contextK}K`)
  if (!model.images) parts.push(labels.textOnly)
  else if (model.contextK || hasPrice) parts.push(labels.images)
  if (hasPrice) {
    const symbol = model.currency === 'CNY' ? '¥' : '$'
    parts.push(`${symbol}${model.priceInput}/${model.priceOutput}`)
  }
  return parts.join(' · ')
}
