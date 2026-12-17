import { money } from '../cost'
import { count, duration, locale, t } from '../i18n'
import type { Metric, Stats, Unit, UsageRow, UsageState } from './report'

export interface Exchange {
  unit: Unit | 'original'
  rate: number | null
}
export interface Display {
  metric: Metric
  currency: Unit
  rate: number | null
  fees: boolean
}
export const exchangeKey = 'ariadne.usage.exchange'
export function readExchange(): Exchange {
  try {
    const item = JSON.parse(localStorage.getItem(exchangeKey) ?? 'null')
    if (item && (item.unit === 'USD' || item.unit === 'CNY') && validRate(item.rate)) return item
  } catch {
    /* Browser storage is optional. */
  }
  return { unit: 'original', rate: null }
}
export function validRate(value: unknown): value is number {
  return typeof value === 'number' && Number.isFinite(value) && value > 0
}
export function display(
  view: UsageState,
  exchange: Exchange,
  fees: boolean,
  totals: Stats[],
): Display {
  const convert = exchange.unit !== 'original' && validRate(exchange.rate)
  const currency =
    exchange.unit !== 'original' && convert
      ? exchange.unit
      : !totals.some((v) => v.usdCount)
        ? 'CNY'
        : !totals.some((v) => v.cnyCount)
          ? 'USD'
          : view.currency
  return {
    metric: !fees && view.metric === 'cost' ? 'tokens' : view.metric,
    currency,
    rate: convert ? exchange.rate : null,
    fees,
  }
}
export function timing(metric: Metric) {
  return metric === 'latency' || metric === 'tools'
}
export const tokens = (s: Stats) =>
  s.count === s.missingUsage && s.count > 0 ? null : s.input + s.output
export const incomplete = (s: Stats) => s.missingUsage + s.partialUsage
export function tokenText(s: Stats, exact = false) {
  const value = tokens(s)
  if (value === null) return '—'
  const partial = incomplete(s) > 0
  const text = exact ? value.toLocaleString(locale.value) : usageCount(value, partial)
  return partial ? '≥ ' + text : text
}
export function metricText(s: Stats, d: Display) {
  return d.metric === 'tokens' ? tokenText(s) : formatValue(valueOf(s, d), d)
}
export const priced = (s: Stats) => s.usdCount + s.cnyCount
export function valueOf(s: Stats, d: Display): number | null {
  if (timing(d.metric)) return s.samples ? s.medianMs : null
  if (d.metric === 'tokens') return tokens(s)
  if (!s.count) return s.failedAttempts || s.failedTurns || s.retries ? null : 0
  if (d.rate) {
    if (!priced(s)) return null
    return d.currency === 'USD' ? s.usd + s.cny / d.rate : s.cny + s.usd * d.rate
  }
  return d.currency === 'USD' ? (s.usdCount ? s.usd : null) : s.cnyCount ? s.cny : null
}
// Preserve subsecond precision on the longer timed calls, too.
export function elapsed(ms: number) {
  return ms >= 60000 && ms < 600000 ? t('time.s', { value: (ms / 1000).toFixed(1) }) : duration(ms)
}
const compactOptions = { notation: 'compact', maximumFractionDigits: 2 } as const
const compactNumber = new Intl.NumberFormat('en', compactOptions)
// A displayed lower bound must not round up past the known token count.
const lowerBound = new Intl.NumberFormat('en', { ...compactOptions, roundingMode: 'floor' })
function usageCount(value: number, partial = false) {
  return (partial ? lowerBound : compactNumber).format(value).replace('K', 'k')
}
export function lifetimeTokens(value: number, partial = false) {
  if (!partial) return count(value)
  return value ? '≥ ' + usageCount(value, true) : '—'
}
export function originals(s: Stats) {
  return (
    [s.usdCount ? money(s.usd, 'USD') : '', s.cnyCount ? money(s.cny, 'CNY') : '']
      .filter(Boolean)
      .join(' · ') || '—'
  )
}
export function formatValue(v: number | null, d: Display) {
  if (v === null) return '—'
  if (timing(d.metric)) return elapsed(v)
  return d.metric === 'cost' ? (d.rate ? '≈ ' : '') + money(v, d.currency) : usageCount(v)
}
export function cost(s: Stats, d: Display) {
  return d.rate || d.metric === 'cost'
    ? formatValue(valueOf(s, { ...d, metric: 'cost' }), { ...d, metric: 'cost' })
    : originals(s)
}
export function cache(s: Stats) {
  return !s.input || s.missingCache ? '—' : share(s.cached, s.input)
}
export function share(part: number, whole: number) {
  return new Intl.NumberFormat(locale.value, {
    style: 'percent',
    minimumFractionDigits: 1,
    maximumFractionDigits: 1,
  }).format(part / whole)
}
export function turnWarning({ turn, stats }: Pick<UsageRow, 'turn' | 'stats'>) {
  // Records without a turn share one catch-all row. They may be unrelated.
  if (!turn) return ''
  if (stats.compactions >= 3) return t('insights.compactCount', { n: stats.compactions })
  if (stats.retries >= 3) return t('insights.retryCount', { n: stats.retries })
  return ''
}
export function compactText(s: Stats, d: Display) {
  const fees = d.metric === 'cost'
  const numerator = fees
    ? d.currency === 'USD'
      ? s.compactUsd + (d.rate ? s.compactCny / d.rate : 0)
      : s.compactCny + (d.rate ? s.compactUsd * d.rate : 0)
    : s.compactTokens
  const denominator = fees ? valueOf(s, d) : tokens(s)
  if (
    (fees && (denominator === null || s.compactUnpriced || priced(s) < s.count)) ||
    (!fees && incomplete(s))
  )
    return '—'
  const text = fees ? formatValue(numerator, d) : `${count(numerator)} Token`
  return denominator
    ? `${text} · ${t('insights.share', { percent: share(numerator, denominator) })}`
    : text
}
export const metricName = (m: Metric) => t(`insights.${m}`)
export const groupName = (g: UsageState['group']) => t(`insights.${g}`)
export const rangeOptions = () =>
  [1, 7, 30].map((value) => ({
    value,
    label: value === 1 ? t('insights.today') : t('insights.days', { days: value }),
  }))
export function periodLabel(at: number, hourly: boolean) {
  return new Intl.DateTimeFormat(
    locale.value,
    hourly
      ? { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' }
      : { month: 'numeric', day: 'numeric' },
  ).format(at)
}
export function timeLabel(view: UsageState, bounds: number[]) {
  const hourly = view.days === 1
  if (view.selected !== undefined) return periodLabel(bounds[view.selected]!, hourly)
  const today = periodLabel(view.asOf, false)
  return `${hourly ? '' : periodLabel(bounds[0]!, false) + ' – '}${today} ${periodLabel(view.asOf, true)}`
}
