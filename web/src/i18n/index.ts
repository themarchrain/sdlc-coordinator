import i18next, { type TOptions } from 'i18next'
import { useSyncExternalStore } from 'react'
import { initReactI18next } from 'react-i18next'

import enCommon from './locales/en/common.json'
import enConfiguration from './locales/en/configuration.json'
import enIntegrations from './locales/en/integrations.json'
import enObservability from './locales/en/observability.json'
import enOperations from './locales/en/operations.json'
import enPortal from './locales/en/portal.json'
import enReviewTemplates from './locales/en/reviewTemplates.json'
import enShell from './locales/en/shell.json'
import enSuperadmin from './locales/en/superadmin.json'
import enTasks from './locales/en/tasks.json'
import zhCommon from './locales/zh-CN/common.json'
import zhConfiguration from './locales/zh-CN/configuration.json'
import zhIntegrations from './locales/zh-CN/integrations.json'
import zhObservability from './locales/zh-CN/observability.json'
import zhOperations from './locales/zh-CN/operations.json'
import zhPortal from './locales/zh-CN/portal.json'
import zhReviewTemplates from './locales/zh-CN/reviewTemplates.json'
import zhShell from './locales/zh-CN/shell.json'
import zhSuperadmin from './locales/zh-CN/superadmin.json'
import zhTasks from './locales/zh-CN/tasks.json'

export type AppLocale = 'zh-CN' | 'en'

export type LocaleSnapshot = Readonly<{ locale: AppLocale; revision: number }>

export const LOCALE_STORAGE_KEY = 'coordinator-locale'

const DEFAULT_LOCALE: AppLocale = 'zh-CN'

const MISSING_FALLBACK: Record<AppLocale, string> = {
  'zh-CN': zhCommon.messageUnavailable,
  en: enCommon.messageUnavailable,
}

function normalizeLocale(value: string | undefined | null): AppLocale {
  return value === 'en' ? 'en' : DEFAULT_LOCALE
}

export function readStoredLocale(): AppLocale {
  try {
    return normalizeLocale(window.localStorage.getItem(LOCALE_STORAGE_KEY))
  } catch {
    return DEFAULT_LOCALE
  }
}

let snapshot: LocaleSnapshot = { locale: DEFAULT_LOCALE, revision: 0 }
const listeners = new Set<() => void>()

function applyLocale(locale: AppLocale) {
  document.documentElement.lang = locale
  if (snapshot.locale === locale) return
  snapshot = { locale, revision: snapshot.revision + 1 }
  listeners.forEach((listener) => listener())
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}

export function getLocaleSnapshot(): LocaleSnapshot {
  return snapshot
}

export function useAppLocale(): LocaleSnapshot {
  return useSyncExternalStore(subscribe, getLocaleSnapshot, getLocaleSnapshot)
}

let initPromise: Promise<void> | null = null

export function initWebI18n(): Promise<void> {
  if (!initPromise) initPromise = initialize()
  return initPromise
}

async function initialize() {
  const locale = readStoredLocale()
  i18next.use(initReactI18next)
  await i18next.init({
    resources: {
      'zh-CN': { common: zhCommon, shell: zhShell, portal: zhPortal, superadmin: zhSuperadmin, configuration: zhConfiguration, integrations: zhIntegrations, operations: zhOperations, reviewTemplates: zhReviewTemplates, tasks: zhTasks, observability: zhObservability },
      en: { common: enCommon, shell: enShell, portal: enPortal, superadmin: enSuperadmin, configuration: enConfiguration, integrations: enIntegrations, operations: enOperations, reviewTemplates: enReviewTemplates, tasks: enTasks, observability: enObservability },
    },
    lng: locale,
    fallbackLng: DEFAULT_LOCALE,
    defaultNS: 'common',
    ns: ['common', 'shell', 'portal', 'superadmin', 'configuration', 'integrations', 'operations', 'reviewTemplates', 'tasks', 'observability'],
    interpolation: { escapeValue: false },
    parseMissingKeyHandler: missingText,
  })
  snapshot = { locale, revision: 0 }
  document.documentElement.lang = locale
  i18next.on('languageChanged', (language) => applyLocale(normalizeLocale(language)))
}

function missingText(): string {
  const locale = normalizeLocale(i18next.language)
  const resource = i18next.getResource(locale, 'common', 'messageUnavailable')
  return typeof resource === 'string' && resource !== '' ? resource : MISSING_FALLBACK[locale]
}

export async function setLocale(locale: AppLocale): Promise<void> {
  const target = normalizeLocale(locale)
  try {
    window.localStorage.setItem(LOCALE_STORAGE_KEY, target)
  } catch {
    // 存储不可用时仍切换当前页。
  }
  if (i18next.language === target && snapshot.locale === target) return
  await i18next.changeLanguage(target)
  applyLocale(target)
}

export function uiText(key: string, options?: TOptions): string {
  if (options === undefined) return i18next.t(key) as string
  return i18next.t(key, options) as string
}

export function uiTextOr(key: string, fallback: string): string {
  return i18next.exists(key) ? i18next.t(key) as string : fallback
}
