import { describe, expect, it } from 'vitest'

import { formatDateTime, formatNumber } from './format'

describe('formatDateTime', () => {
  it('returns an em dash for missing or invalid values', () => {
    expect(formatDateTime(null, 'zh-CN')).toBe('—')
    expect(formatDateTime(undefined, 'en')).toBe('—')
    expect(formatDateTime('', 'en')).toBe('—')
    expect(formatDateTime('not-a-date', 'en')).toBe('—')
  })

  it('keeps the same 24-hour clock in both locales', () => {
    const utc = { timeZone: 'UTC', hour: '2-digit', minute: '2-digit' } as const
    expect(formatDateTime('2026-08-08T15:04:00Z', 'en', utc)).toBe('15:04')
    expect(formatDateTime('2026-08-08T15:04:00Z', 'zh-CN', utc)).toBe('15:04')
  })

  it('does not add a time to date-only views', () => {
    const utc = { timeZone: 'UTC', year: 'numeric', month: '2-digit', day: '2-digit' } as const
    expect(formatDateTime('2026-08-08T15:04:00Z', 'en', utc)).toBe('08/08/2026')
    expect(formatDateTime('2026-08-08T15:04:00Z', 'zh-CN', utc)).toBe('2026/08/08')
  })

  it('keeps a 24-hour clock in the default fallback', () => {
    const value = '2026-08-08T15:04:00Z'
    for (const locale of ['en', 'zh-CN'] as const) {
      expect(formatDateTime(value, locale)).toBe(new Date(value).toLocaleString(locale, { hourCycle: 'h23' }))
    }
    expect(formatDateTime(value, 'en')).not.toMatch(/\b(AM|PM)\b/)
  })
})

describe('formatNumber', () => {
  it('uses regional grouping', () => {
    expect(formatNumber(1234.5, 'en')).toBe('1,234.5')
    expect(formatNumber(1234.5, 'zh-CN')).toBe('1,234.5')
    expect(formatNumber(1234.5, 'en', { minimumFractionDigits: 2, maximumFractionDigits: 2 })).toBe('1,234.50')
  })
})
