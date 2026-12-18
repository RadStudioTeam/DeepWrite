import { describe, expect, it } from 'vitest'
import {
  clampText,
  formatBytes,
  formatCompact,
  formatCost,
  formatCostExact,
  formatLatency,
  formatPercent,
  formatTokens,
  formatWordCount,
  roleLabel,
  safeRedirectPath,
  stripMarkdown,
  planLabel,
} from '../app/utils/format'

describe('format helpers', () => {
  it('formats token counts compactly and exactly', () => {
    expect(formatTokens(0)).toBe('0')
    expect(formatTokens(9999)).toBe('9,999')
    expect(formatTokens(10000)).toBe('1 万')
    expect(formatCompact(12480)).toBe('1.25 万')
    expect(formatCompact(120000)).toBe('12 万')
    expect(formatCompact(1200000000)).toBe('12 亿')
  })

  it('formats USD micros with an appropriate precision', () => {
    expect(formatCost(0)).toBe('$0.00')
    expect(formatCost(150000)).toBe('$0.15')
    expect(formatCost(1200)).toBe('$0.0012')
    expect(formatCost(NaN)).toBe('$0.00')
    expect(formatCostExact(1200)).toBe('$0.001200')
  })

  it('formats quota percentages with clamps', () => {
    expect(formatPercent(100, 1000)).toBe(10)
    expect(formatPercent(0, 0)).toBe(0)
    expect(formatPercent(noop(), 10)).toBe(0)
    expect(formatPercent(200, 100)).toBe(100)
    // @ts-expect-error - the helper is defensive at runtime
    expect(formatPercent(null, undefined)).toBe(0)
  })

  it('formats word counts, latency and byte sizes', () => {
    expect(formatWordCount(1234)).toBe('1,234 字')
    expect(formatLatency(0)).toBe('—')
    expect(formatLatency(842)).toBe('842 ms')
    expect(formatLatency(1500)).toBe('1.50 s')
    expect(formatBytes(20971520)).toBe('20 MB')
    expect(formatBytes(1536)).toBe('1.5 KB')
    expect(formatBytes(0)).toBe('0 B')
  })

  it('clamps text and strips Markdown for previews', () => {
    expect(clampText('  hello   world ', 20)).toBe('hello world')
    expect(clampText('abcdefghij', 5)).toBe('abcd…')
    expect(stripMarkdown('# 标题\n\n**加粗** 与 [链接](https://example.com)')).toBe('标题 加粗 与 链接')
  })

  it('only accepts safe internal redirect targets', () => {
    expect(safeRedirectPath('/app/docs')).toBe('/app/docs')
    expect(safeRedirectPath(['/app/usage'])).toBe('/app/usage')
    expect(safeRedirectPath('https://evil.example')).toBe('/app')
    expect(safeRedirectPath('//evil.example/path')).toBe('/app')
    expect(safeRedirectPath('/login')).toBe('/app')
    expect(safeRedirectPath('/api/v1/me')).toBe('/app')
    expect(safeRedirectPath(42, '/app')).toBe('/app')
    expect(safeRedirectPath('javascript:alert(1)')).toBe('/app')
  })

  it('maps roles and plans to Chinese labels', () => {
    expect(roleLabel('owner')).toBe('所有者')
    expect(roleLabel('admin')).toBe('管理员')
    expect(roleLabel('member')).toBe('成员')
    expect(planLabel('free')).toBe('免费版')
  })
})

// Reads a deliberately undefined property through the helper's runtime guard.
// @ts-expect-error intentionally passing an invalid value
const noop = () => undefined
