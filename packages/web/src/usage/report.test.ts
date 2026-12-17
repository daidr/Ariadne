import { GetUsageResponseSchema, UsageStatsSchema } from '@ariadne/proto'
import { create } from '@bufbuild/protobuf'
import { describe, expect, test } from 'vitest'
import {
  cache,
  compactText,
  cost,
  display,
  formatValue,
  originals,
  tokens,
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
