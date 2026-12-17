import { describe, expect, it } from 'vitest'

import indexHtml from '../../index.html?raw'
import { DEFAULT_THEME, getThemeMeta, groupedThemes, loadTheme, THEMES, THEME_FAMILIES, THEME_LIST } from './registry'

function inlineScript(fragment: string): string {
  return [...indexHtml.matchAll(/<script>([\s\S]*?)<\/script>/g)]
    .map((match) => match[1])
    .find((script) => script.includes(fragment)) ?? ''
}

describe('themes registry', () => {
  it('registers a unique, default-first ordered theme list', () => {
    const ids = THEME_LIST.map((theme) => theme.id)
    // 有序清单即外观面板渲染顺序契约；新增主题时同步追加。
    expect(ids).toEqual(['default', 'apple', 'claude', 'minimax', 'supabase', 'vercel', 'xai', 'cursor', 'ollama', 'voltagent', 'nintendo-2001', 'dell-1996', 'tesla', 'nike', 'theverge', 'bmw-m', 'discord', 'spotify', 'framer', 'elevenlabs', 'raycast', 'stripe', 'lamborghini', 'resend', 'revolut', 'sentry', 'shopify', 'kraken', 'warp', 'composio', 'clickhouse', 'sanity', 'bugatti', 'binance', 'ferrari', 'hashicorp', 'linear', 'renault', 'slack', 'mintlify', 'together', 'mistral', 'expo', 'lovable', 'mastercard', 'starbucks', 'meta', 'vodafone', 'wired', 'notion', 'airbnb', 'clay', 'figma', 'playstation', 'posthog', 'spacex', 'hp', 'ibm', 'superhuman', 'runway', 'pinterest', 'coinbase', 'cal', 'airtable', 'mongodb', 'miro', 'replicate', 'webflow', 'wise', 'mobbin', 'opencode', 'bmw', 'uber', 'intercom', 'zapier', 'cohere', 'nvidia'])
    expect(new Set(ids).size).toBe(ids.length)
  })

  it('gives every theme complete static metadata and swatches', () => {
    for (const theme of THEME_LIST) {
      expect(theme.id, `${theme.id}: id`).toBeTruthy()
      expect(theme.label, `${theme.id}: label`).toBeTruthy()
      expect(theme.family, `${theme.id}: family`).toBeTruthy()
      expect(typeof theme.isDark, `${theme.id}: isDark`).toBe('boolean')
      expect(theme.chromeColor, `${theme.id}: chromeColor`).toMatch(/^#/)
      expect(theme.swatches, `${theme.id}: swatches`).toMatchObject({
        canvas: expect.stringMatching(/^#/),
        surface: expect.stringMatching(/^#/),
        ink: expect.stringMatching(/^#/),
        primary: expect.stringMatching(/^#/),
        accent: expect.stringMatching(/^#/),
      })
    }
  })

  it('loads every theme definition with matching metadata, antd config and slots', async () => {
    const definitions = await Promise.all(THEME_LIST.map(async (theme) => [theme, await loadTheme(theme.id)] as const))
    for (const [metadata, definition] of definitions) {
      const { antd, slots, ...definitionMetadata } = definition
      expect(definitionMetadata, `${metadata.id}: static metadata`).toEqual(metadata)
      expect(antd.token, `${metadata.id}: antd token`).toMatchObject({
        colorPrimary: expect.stringMatching(/^#/),
        colorText: expect.stringMatching(/^#/),
        borderRadius: expect.any(Number),
        fontFamily: expect.any(String),
      })
      expect(slots.chart.trends, `${metadata.id}: chart.trends`).toMatchObject({
        mr: expect.any(String), crDone: expect.any(String), crStart: expect.any(String), avgDuration: expect.any(String),
      })
      expect(slots.chart.ratios, `${metadata.id}: chart.ratios`).toMatchObject({
        success: expect.any(String), firstRun: expect.any(String), intervention: expect.any(String), recovery: expect.any(String),
      })
      expect(slots.timeline, `${metadata.id}: timeline`).toMatchObject({
        error: expect.any(String), warning: expect.any(String), success: expect.any(String), info: expect.any(String),
      })
      expect(slots.eventType, `${metadata.id}: eventType`).toMatchObject({
        error: expect.any(String), usage: expect.any(String), info: expect.any(String),
      })
      expect(slots.sparkline, `${metadata.id}: sparkline`).toMatchObject({
        default: expect.any(String), hoverGrid: expect.any(String),
      })
    }
  }, 30_000)

  it('caches loaded theme definitions by id', async () => {
    const first = await loadTheme('apple')
    const second = await loadTheme('apple')
    expect(second).toBe(first)
  })

  it('marks only the curated dark themes (tier-1 six + tier-2 fifteen + spacex) as dark', () => {
    expect(THEME_LIST.filter((theme) => theme.isDark).map((theme) => theme.id)).toEqual(['xai', 'voltagent', 'theverge', 'bmw-m', 'discord', 'spotify', 'framer', 'raycast', 'lamborghini', 'resend', 'revolut', 'sentry', 'warp', 'composio', 'clickhouse', 'sanity', 'bugatti', 'binance', 'ferrari', 'hashicorp', 'linear', 'spacex'])
  })

  it('assigns every theme to a defined, non-empty curated family', () => {
    const familyIds = new Set(THEME_FAMILIES.map((family) => family.id))
    for (const theme of THEME_LIST) {
      expect(familyIds.has(theme.family), `${theme.id}: family "${theme.family}" must be defined in THEME_FAMILIES`).toBe(true)
    }
    for (const family of THEME_FAMILIES) {
      expect(THEME_LIST.some((theme) => theme.family === family.id), `${family.id}: family must hold at least one theme`).toBe(true)
    }
  })

  it('groups themes into family sections and applies the light/dark filter', () => {
    const all = groupedThemes()
    expect(all.reduce((total, section) => total + section.themes.length, 0)).toBe(THEME_LIST.length)
    expect(all.every((section) => section.themes.length > 0)).toBe(true)

    const dark = groupedThemes('dark')
    expect(dark.flatMap((section) => section.themes)).toHaveLength(THEME_LIST.filter((theme) => theme.isDark).length)
    expect(dark.flatMap((section) => section.themes).every((theme) => theme.isDark)).toBe(true)

    const light = groupedThemes('light')
    expect(light.flatMap((section) => section.themes).every((theme) => !theme.isDark)).toBe(true)
  })

  it('narrows sections by keyword matching label or id, case-insensitive, composing with the light filter', () => {
    expect(groupedThemes('all', '  ').reduce((total, section) => total + section.themes.length, 0)).toBe(THEME_LIST.length)

    const framer = groupedThemes('all', 'FRAMER')
    expect(framer.flatMap((section) => section.themes.map((theme) => theme.id))).toEqual(['framer'])

    const byId = groupedThemes('all', 'bmw-m')
    expect(byId.flatMap((section) => section.themes.map((theme) => theme.id))).toEqual(['bmw-m'])

    const composed = groupedThemes('light', 'framer')
    expect(composed).toHaveLength(0)

    expect(groupedThemes('all', '不存在的主题')).toHaveLength(0)
  })

  it('falls back to default for unknown or missing ids', async () => {
    expect(DEFAULT_THEME.id).toBe('default')
    expect(THEMES.default.id).toBe('default')
    expect(getThemeMeta('default').id).toBe('default')
    expect(getThemeMeta('not-a-theme').id).toBe('default')
    expect(getThemeMeta('').id).toBe('default')
    expect(getThemeMeta(undefined).id).toBe('default')
    expect(getThemeMeta(null).id).toBe('default')
    expect((await loadTheme('not-a-theme')).id).toBe('default')
  })

  it('keeps the inline bootstrap theme ids and dark backgrounds in sync', () => {
    const script = inlineScript('VALID_THEMES')
    const validThemes = /var VALID_THEMES = (\[[^\n]+\])/.exec(script)?.[1]
    const darkBackgrounds = /var DARK_BACKGROUNDS = (\{[^\n]+\})/.exec(script)?.[1]
    expect(validThemes, 'VALID_THEMES in index.html').toBeTruthy()
    expect(darkBackgrounds, 'DARK_BACKGROUNDS in index.html').toBeTruthy()

    const inlineIds = new Function(`return ${validThemes}`)() as string[]
    expect(inlineIds).toEqual(THEME_LIST.map((theme) => theme.id))

    const inlineBackgrounds = new Function(`return ${darkBackgrounds}`)() as Record<string, string>
    const darkThemes = THEME_LIST.filter((theme) => theme.isDark)
    expect(Object.keys(inlineBackgrounds).sort()).toEqual(darkThemes.map((theme) => theme.id).sort())
    for (const theme of darkThemes) {
      expect(inlineBackgrounds[theme.id], `${theme.id}: dark background`).toBe(theme.chromeColor)
    }
  })
})
