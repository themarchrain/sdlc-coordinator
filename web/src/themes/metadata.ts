import type { ThemeFamilyId, ThemeMetadata } from './types'

/** localStorage 持久化 key（与 web/index.html 首屏脚本、ThemeProvider 同 key）。 */
export const THEME_STORAGE_KEY = 'coordinator-theme'

/** 回退主题 id。 */
export const DEFAULT_THEME_ID = 'default'

const themeIds = [
  'default',
  'apple',
  'claude',
  'minimax',
  'supabase',
  'vercel',
  'xai',
  'cursor',
  'ollama',
  'voltagent',
  'nintendo-2001',
  'dell-1996',
  'tesla',
  'nike',
  'theverge',
  'bmw-m',
  'discord',
  'spotify',
  'framer',
  'elevenlabs',
  'raycast',
  'stripe',
  'lamborghini',
  'resend',
  'revolut',
  'sentry',
  'shopify',
  'kraken',
  'warp',
  'composio',
  'clickhouse',
  'sanity',
  'bugatti',
  'binance',
  'ferrari',
  'hashicorp',
  'linear',
  'renault',
  'slack',
  'mintlify',
  'together',
  'mistral',
  'expo',
  'lovable',
  'mastercard',
  'starbucks',
  'meta',
  'vodafone',
  'wired',
  'notion',
  'airbnb',
  'clay',
  'figma',
  'playstation',
  'posthog',
  'spacex',
  'hp',
  'ibm',
  'superhuman',
  'runway',
  'pinterest',
  'coinbase',
  'cal',
  'airtable',
  'mongodb',
  'miro',
  'replicate',
  'webflow',
  'wise',
  'mobbin',
  'opencode',
  'bmw',
  'uber',
  'intercom',
  'zapier',
  'cohere',
  'nvidia',
]

const themeMetaModules = import.meta.glob('./*/meta.ts', { eager: true, import: 'meta' }) as Record<string, ThemeMetadata>

/** 有序主题清单：外观面板按此顺序渲染主题卡。 */
export const THEME_LIST: ThemeMetadata[] = themeIds.map((id) => themeMetaModules[`./${id}/meta.ts`])

/** id → ThemeMetadata 索引。 */
export const THEMES: Record<string, ThemeMetadata> = Object.fromEntries(THEME_LIST.map((theme) => [theme.id, theme]))

/** 策展家族（多维度分类之一：按设计语言相似度收纳；顺序即面板分节顺序）。 */
export interface ThemeFamily {
  id: ThemeFamilyId
}

export const THEME_FAMILIES: ThemeFamily[] = [
  { id: 'system' },
  { id: 'minimal' },
  { id: 'dark' },
  { id: 'warm' },
  { id: 'retro' },
  { id: 'brand' },
]

/** 明暗筛选（多维度分类之二，与家族正交）。 */
export type ThemeLightFilter = 'all' | 'light' | 'dark'

export interface ThemeSection {
  family: ThemeFamily
  themes: ThemeMetadata[]
}

/** 按家族分节 + 明暗过滤 + 关键词过滤（匹配 label 或 id，大小写不敏感）；空节自动剔除，供外观面板直接渲染。 */
export function groupedThemes(
  filter: ThemeLightFilter = 'all',
  query = '',
  labelForTheme: (theme: ThemeMetadata) => string = (theme) => theme.label,
): ThemeSection[] {
  const keyword = query.trim().toLowerCase()
  return THEME_FAMILIES.flatMap((family) => {
    const themes = THEME_LIST.filter(
      (theme) =>
        theme.family === family.id &&
        (filter === 'all' || (filter === 'dark') === theme.isDark) &&
        (!keyword || labelForTheme(theme).toLowerCase().includes(keyword) || theme.id.toLowerCase().includes(keyword)),
    )
    return themes.length ? [{ family, themes }] : []
  })
}

/** 取主题元数据；非法/缺失 id 一律回退 default（与 index.html 首屏脚本同一逻辑）。 */
export function getThemeMeta(id: string | null | undefined): ThemeMetadata {
  return (id && THEMES[id]) || THEMES[DEFAULT_THEME_ID]
}
