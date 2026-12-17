import { defaultTheme } from './default'
import { DEFAULT_THEME_ID, getThemeMeta, THEME_STORAGE_KEY } from './metadata'
import type { ThemeDefinition } from './types'

export type { ThemeDefinition, ThemeMetadata } from './types'
export { DEFAULT_THEME_ID, THEME_FAMILIES, THEME_LIST, THEMES, THEME_STORAGE_KEY, getThemeMeta, groupedThemes } from './metadata'
export type { ThemeFamily, ThemeLightFilter, ThemeSection } from './metadata'

/** 默认主题完整定义；无 Provider 回退与加载失败回退共用。 */
export const DEFAULT_THEME: ThemeDefinition = defaultTheme

type ThemeModule = Record<string, ThemeDefinition>

const themeModules = import.meta.glob<ThemeModule>(['./*/index.ts', '!./default/index.ts'])
const themeStyles = import.meta.glob('./css/*.css')

const loadedThemes = new Map<string, Promise<ThemeDefinition>>()

async function loadThemeDefinition(themeId: string): Promise<ThemeDefinition> {
  if (themeId === DEFAULT_THEME_ID) return defaultTheme
  const loadModule = themeModules[`./${themeId}/index.ts`]
  if (!loadModule) throw new Error(`Theme module not found: ${themeId}`)
  const module = await loadModule()
  const definition = Object.values(module)[0]
  if (!definition) throw new Error(`Theme definition missing: ${themeId}`)
  return definition
}

export async function loadTheme(id: string | null | undefined): Promise<ThemeDefinition> {
  const themeId = getThemeMeta(id).id
  const existing = loadedThemes.get(themeId)
  if (existing) return existing
  const promise = (async () => {
    const loadStyle = themeStyles[`./css/${themeId}.css`]
    if (!loadStyle) throw new Error(`Theme stylesheet not found: ${themeId}`)
    const [definition] = await Promise.all([loadThemeDefinition(themeId), loadStyle()])
    return definition
  })()
  loadedThemes.set(themeId, promise)
  try {
    return await promise
  } catch (error) {
    if (loadedThemes.get(themeId) === promise) loadedThemes.delete(themeId)
    throw error
  }
}

/** 读 localStorage 中的主题 id；非法/缺失值回退 default（与 index.html 首屏脚本同逻辑）。 */
export function readStoredThemeId(): string {
  try {
    const stored = localStorage.getItem(THEME_STORAGE_KEY)
    return stored ? getThemeMeta(stored).id : DEFAULT_THEME_ID
  } catch {
    return DEFAULT_THEME_ID
  }
}

/** 首屏挂载前加载当前主题的配置与 CSS；失败回退默认主题。 */
export async function loadInitialTheme(): Promise<ThemeDefinition> {
  try {
    return await loadTheme(readStoredThemeId())
  } catch {
    try {
      return await loadTheme(DEFAULT_THEME_ID)
    } catch {
      return DEFAULT_THEME
    }
  }
}
