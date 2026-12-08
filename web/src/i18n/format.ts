import type { AppLocale } from './index'

const EMPTY_VALUE = '—'

export function formatDateTime(value: unknown, locale: AppLocale, options?: Intl.DateTimeFormatOptions): string {
  if (value === null || value === undefined || value === '') return EMPTY_VALUE
  const date = value instanceof Date ? value : new Date(String(value))
  if (Number.isNaN(date.getTime())) return EMPTY_VALUE
  if (options === undefined) return date.toLocaleString(locale)
  return date.toLocaleString(locale, { hourCycle: 'h23', ...options })
}

export function formatNumber(value: number, locale: AppLocale, options?: Intl.NumberFormatOptions): string {
  return value.toLocaleString(locale, options)
}