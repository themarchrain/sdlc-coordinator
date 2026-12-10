import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import * as ts from 'typescript'
import i18next from 'i18next'
import { describe, expect, it } from 'vitest'

import taskStateMachine from '../content/task-state-machine.json'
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

type Catalog = Record<string, unknown>

const catalogs: Record<string, { 'zh-CN': Catalog; en: Catalog }> = {
  common: { 'zh-CN': zhCommon, en: enCommon },
  shell: { 'zh-CN': zhShell, en: enShell },
  portal: { 'zh-CN': zhPortal, en: enPortal },
  superadmin: { 'zh-CN': zhSuperadmin, en: enSuperadmin },
  configuration: { 'zh-CN': zhConfiguration, en: enConfiguration },
  integrations: { 'zh-CN': zhIntegrations, en: enIntegrations },
  operations: { 'zh-CN': zhOperations, en: enOperations },
  reviewTemplates: { 'zh-CN': zhReviewTemplates, en: enReviewTemplates },
  tasks: { 'zh-CN': zhTasks, en: enTasks },
  observability: { 'zh-CN': zhObservability, en: enObservability },
}

function flatten(catalog: Catalog, prefix = '', into = new Map<string, string>()): Map<string, string> {
  for (const [key, value] of Object.entries(catalog)) {
    const path = prefix ? `${prefix}.${key}` : key
    if (value !== null && typeof value === 'object') {
      flatten(value as Catalog, path, into)
    } else {
      into.set(path, String(value))
    }
  }
  return into
}

function placeholders(value: string): string[] {
  return [...value.matchAll(/\{\{\s*(\w+)/g)].map((match) => match[1]).sort()
}

const pluralFamilies = [
  { namespace: 'configuration', key: 'batchLookup.savedCount' },
  { namespace: 'observability', key: 'metrics.sampleCount' },
  { namespace: 'observability', key: 'metrics.durationSample' },
  { namespace: 'observability', key: 'agent.summary.turns' },
  { namespace: 'observability', key: 'agent.summary.cachedTokens' },
  { namespace: 'observability', key: 'agent.summary.timeouts' },
  { namespace: 'operations', key: 'metric' },
  { namespace: 'reviewTemplates', key: 'mountedActive' },
  { namespace: 'reviewTemplates', key: 'mountedCount' },
  { namespace: 'reviewTemplates', key: 'archiveMounted' },
  { namespace: 'reviewTemplates', key: 'imported' },
  { namespace: 'reviewTemplates', key: 'fileCount' },
  { namespace: 'reviewTemplates', key: 'import.fileCountLimit' },
  { namespace: 'reviewTemplates', key: 'usage' },
] as const

const countWithoutPlural = new Set([
  'common:total',
  'observability:business.todayAdded',
  'observability:agent.summary.successCount',
  'reviewTemplates:skipped',
])

const pluralSuffix = /_(one|other)$/

function baseEntries(entries: Map<string, string>): [string, string][] {
  return [...entries].filter(([key]) => !pluralSuffix.test(key))
}

const sourceRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
const qualifiedKey = /^(common|shell|portal|superadmin|configuration|integrations|operations|reviewTemplates|tasks|observability):([A-Za-z0-9_-]+(?:\.[A-Za-z0-9_-]+)*)$/

function sourceFiles(dir: string, files: string[] = []): string[] {
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    if (entry.name === 'locales' || entry.name === 'test' || entry.name === 'node_modules') continue
    const full = path.join(dir, entry.name)
    if (entry.isDirectory()) {
      sourceFiles(full, files)
    } else if (!/\.(test|spec)\.(ts|tsx)$/.test(entry.name) && /\.(ts|tsx)$/.test(entry.name)) {
      files.push(full)
    }
  }
  return files
}

function literalKeys(file: string): string[] {
  const text = fs.readFileSync(file, 'utf8')
  const source = ts.createSourceFile(file, text, ts.ScriptTarget.Latest, true, file.endsWith('.tsx') ? ts.ScriptKind.TSX : ts.ScriptKind.TS)
  const keys: string[] = []
  const visit = (node: ts.Node) => {
    if (ts.isStringLiteral(node) || ts.isNoSubstitutionTemplateLiteral(node)) {
      if (qualifiedKey.test(node.text)) keys.push(node.text)
    }
    ts.forEachChild(node, visit)
  }
  visit(source)
  return keys
}

function hasKey(namespace: string, key: string): boolean {
  return [flatten(catalogs[namespace]['zh-CN']), flatten(catalogs[namespace].en)].every(
    (entries) => entries.has(key) || entries.has(`${key}_one`) || entries.has(`${key}_other`),
  )
}

describe('translation catalog', () => {
  it.each(Object.keys(catalogs))('keeps the same entries in both languages for %s', (namespace) => {
    const chinese = flatten(catalogs[namespace]['zh-CN'])
    const english = flatten(catalogs[namespace].en)

    expect(baseEntries(chinese).map(([key]) => key).sort()).toEqual(baseEntries(english).map(([key]) => key).sort())
    for (const [key, value] of baseEntries(chinese)) {
      expect(value.trim(), `${namespace}:${key} (zh-CN)`).not.toBe('')
      expect(english.get(key)?.trim(), `${namespace}:${key} (en)`).not.toBe('')
      expect(placeholders(english.get(key) ?? ''), `${namespace}:${key} placeholders`).toEqual(placeholders(value))
    }
  })

  it('keeps pluralized entries to the categories each language needs', () => {
    for (const { namespace, key } of pluralFamilies) {
      const chinese = flatten(catalogs[namespace]['zh-CN'])
      const english = flatten(catalogs[namespace].en)
      expect(chinese.has(key), `${namespace}:${key} must not keep a bare count entry`).toBe(false)
      expect(english.has(key), `${namespace}:${key} must not keep a bare count entry`).toBe(false)
      for (const [language, entries, categories] of [
        ['zh-CN', chinese, ['other']],
        ['en', english, ['one', 'other']],
      ] as const) {
        const expectedPlaceholders = placeholders(entries.get(`${key}_other`) ?? '')
        expect(entries.get(`${key}_other`)?.trim(), `${namespace}:${key}_other (${language})`).not.toBe('')
        expect(expectedPlaceholders, `${namespace}:${key}_other (${language})`).toContain('count')
        for (const category of categories) {
          const value = entries.get(`${key}_${category}`)
          expect(value?.trim(), `${namespace}:${key}_${category} (${language})`).not.toBe('')
          expect(placeholders(value ?? ''), `${namespace}:${key}_${category} (${language})`).toEqual(expectedPlaceholders)
        }
      }
    }
  })

  it('requires plural forms for every count entry outside the explicit exception list', () => {
    const families = new Set(pluralFamilies.map(({ namespace, key }) => `${namespace}:${key}`))
    for (const [namespace, languages] of Object.entries(catalogs)) {
      for (const language of ['zh-CN', 'en'] as const) {
        for (const [key, value] of baseEntries(flatten(languages[language]))) {
          const qualified = `${namespace}:${key}`
          if (!value.includes('{{count}}') || countWithoutPlural.has(qualified)) continue
          expect(families.has(qualified), `${qualified} contains {{count}} but has no plural family`).toBe(true)
        }
      }
    }
  })

  it('references only keys that exist in both languages', () => {
    const missing: string[] = []
    for (const file of sourceFiles(sourceRoot)) {
      for (const qualified of literalKeys(file)) {
        const match = qualified.match(qualifiedKey)
        if (!match) continue
        if (!hasKey(match[1], match[2])) missing.push(`${path.relative(sourceRoot, file)}: ${qualified}`)
      }
    }
    expect(missing).toEqual([])
  })

  it('resolves plural entries only for numeric counts', () => {
    expect(i18next.t('observability:agent.summary.cachedTokens', { count: 2 })).toBe('2 个缓存 Token')
    expect(i18next.t('observability:agent.summary.cachedTokens', { count: 1234 })).toBe('1,234 个缓存 Token')
    expect(i18next.t('observability:agent.summary.cachedTokens', { count: '2' })).not.toContain('缓存 Token')
  })

  it('has a task state label for every graph node', () => {
    for (const language of ['zh-CN', 'en'] as const) {
      const entries = flatten(catalogs.tasks[language])
      for (const node of taskStateMachine.nodes) {
        expect(entries.get(`stateMachine.nodes.${node.id}`), `${language}:${node.id}`).toBeTruthy()
      }
    }
  })
})
