import { GetUsageResponseSchema, UsageStatsSchema } from '@ariadne/proto'
import { create } from '@bufbuild/protobuf'
import { describe, expect, test, vi } from 'vitest'
import {
  cache,
  compactText,
  cost,
  display,
  formatValue,
  originals,
  tokens,
  tokenText,
  metricText,
  turnWarning,
  validRate,
  valueOf,
  type Display,
} from './format'
import { usageBounds, usageReport, usageState } from './report'

const sample = create(UsageStatsSchema, {
  count: 3n,
  input: 3000n,
  output: 1000n,
  reasoning: 300n,
  cached: 500n,
  cacheWrite: 200n,
  usdCount: 2n,
  cnyCount: 1n,
  usd: 2.011,
  cny: 3.433,
  compactTokens: 1000n,
  compactUsd: 1,
  compactCny: 1,
})
const stats = usageReport(create(GetUsageResponseSchema, { summary: sample })).summary
const dollars: Display = { metric: 'cost', currency: 'USD', rate: null, fees: true }

describe('usage analysis', () => {
  test('includes today through the query instant, with local calendar starts', () => {
    const at = +new Date(2026, 11, 17, 14, 39)
    const week = usageBounds(7, at)
    expect(week).toHaveLength(8)
    expect(week[0]).toBe(+new Date(2026, 11, 11))
    expect(week[6]).toBe(+new Date(2026, 11, 17))
    expect(week[7]).toBe(at + 1)
    expect(usageBounds(30, at)).toHaveLength(31)
    expect(usageBounds(1, at).slice(-2)).toEqual([+new Date(2026, 11, 17, 14), at + 1])
    const midnight = +new Date(2026, 11, 18)
    expect(usageBounds(1, midnight)).toEqual([midnight, midnight + 1])
  })
  test('a midnight DST gap only affects the date on which it occurs', () => {
    vi.stubEnv('TZ', 'America/Santiago')
    try {
      const starts = usageBounds(7, +new Date(2025, 8, 7, 10))
      expect(starts[0]).toBe(Date.parse('2025-09-01T04:00Z'))
      expect(starts.slice(0, 7).map((at) => new Date(at).getHours())).toEqual([0, 0, 0, 0, 0, 0, 1])
    } finally {
      vi.unstubAllEnvs()
    }
  })
  test('partial input contributes to the total and is marked in the trend, table and drawer', () => {
    const incomplete = { ...stats, count: 1, partialUsage: 1, input: 42, output: 0 }
    const full = { ...stats, count: 1, input: 40, output: 10 }
    const total = { ...incomplete, count: 2, input: 82, output: 10 }
    const d = { ...dollars, metric: 'tokens' as const }
    expect(metricText(incomplete, d)).toBe('≥ 42')
    expect(tokenText(incomplete, true)).toBe('≥ 42')
    expect(tokenText({ ...incomplete, input: 1239 })).toBe('≥ 1.23k')
    expect(metricText(full, d)).toBe('50')
    expect(metricText(total, d)).toBe('≥ 92')
    const combined = { ...incomplete, input: 100, output: 25, cached: 40, missingCache: 1 }
    expect(metricText(combined, d)).toBe('≥ 125')
    expect(cache(combined)).toBe('—')
    expect(tokenText({ ...incomplete, input: 0, output: 7 })).toBe('≥ 7')
    expect(compactText(total, d)).toBe('—')
  })
  test('converts only the accumulated raw amounts and respects the display switch', () => {
    const view = { ...usageState(), metric: 'cost' as const }
    expect(valueOf(stats, dollars)).toBe(stats.usd)
    expect(valueOf(stats, { ...dollars, currency: 'CNY' })).toBe(stats.cny)
    expect(valueOf(stats, { ...dollars, rate: 7.18 })).toBeCloseTo(2.011 + 3.433 / 7.18, 10)
    const conversion = display(view, { rate: 7.18, unit: 'CNY' }, true, [stats])
    expect(valueOf(stats, conversion)).toBeCloseTo(2.011 * 7.18 + 3.433, 10)
    expect(cost(stats, conversion)).toContain('≈')
    expect(originals(stats)).toContain(' · ')
    for (const rate of [0, -1, null, Number.NaN, Infinity]) {
      expect(validRate(rate)).toBe(false)
      expect(display(view, { unit: 'CNY', rate }, true, [stats]).rate).toBeNull()
    }
    expect(display(view, { unit: 'USD', rate: 7.1 }, false, [stats]).metric).toBe('tokens')
    expect(
      display(view, { unit: 'original', rate: null }, true, [{ ...stats, usdCount: 0 }]).currency,
    ).toBe('CNY')
  })
  test('does not count missing cache, cost or timing measurements as zero', () => {
    expect(tokens(stats)).toBe(4000)
    expect(tokens({ ...stats, missingUsage: 3 })).toBeNull()
    expect(cache(stats)).toContain('16.7')
    expect(cache({ ...stats, missingCache: 1 })).toBe('—')
    const mixed = { ...stats, count: 1, input: 15, missingCache: 1 }
    expect(cache({ ...mixed, cached: 7 })).toBe('—')
    expect(cache({ ...mixed, cached: 0 })).toBe('—')
    const empty = { ...stats, count: 1, input: 0, output: 0 }
    expect(tokenText({ ...empty, missingUsage: 1 })).toBe('—')
    expect(tokenText(empty)).toBe('0')
    expect(cache({ ...stats, input: 0 })).toBe('—')
    expect(formatValue(valueOf({ ...stats, usdCount: 0 }, dollars), dollars)).toBe('—')
    expect(valueOf({ ...stats, usd: 0 }, dollars)).toBe(0)
    expect(valueOf(stats, { ...dollars, metric: 'tools' })).toBeNull()
    expect(valueOf({ ...stats, samples: 1 }, { ...dollars, metric: 'latency' })).toBe(0)
    expect(compactText({ ...stats, compactUnpriced: 1 }, dollars)).toBe('—')
    expect(compactText({ ...stats, missingUsage: 1 }, { ...dollars, metric: 'tokens' })).toBe('—')
  })
  test('only warns for three events in one known turn, preferring the matching trace', () => {
    const mixed = { ...stats, retries: 4, compactions: 1 }
    expect(turnWarning({ turn: 0, stats: mixed })).toBe('')
    expect(turnWarning({ turn: 1, stats: { ...mixed, retries: 2 } })).toBe('')
    expect(turnWarning({ turn: 1, stats: mixed })).toContain('4')
    expect(turnWarning({ turn: 1, stats: { ...mixed, compactions: 3 } })).toContain('3')
  })
  test('converts bounded trace IDs to serializable history without losing the selected call', () => {
    const response = create(GetUsageResponseSchema, {
      through: 5000000021n,
      summary: {
        trace: {
          from: 5000000000n,
          before: 5000000022n,
          key: '5000000001:read',
          conversationId: 'c',
          projectId: 'p',
        },
      },
    })
    const report = usageReport(response)
    expect(report.through).toBe(5000000021)
    expect(JSON.parse(JSON.stringify(report.summary.trace))).toMatchObject({
      from: 5000000000,
      before: 5000000022,
      key: '5000000001:read',
    })
  })
})
