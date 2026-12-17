import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'

import { DEFAULT_THEME, DEFAULT_THEME_ID, getThemeMeta, loadTheme, THEME_STORAGE_KEY, type ThemeDefinition } from '../themes/registry'

interface ThemeContextValue {
  themeId: string
  theme: ThemeDefinition
  themeLoading: boolean
  setTheme: (id: string) => Promise<void>
}

const ThemeContext = createContext<ThemeContextValue | undefined>(undefined)

/** 把主题应用到 DOM：data-theme 属性 + meta theme-color 浏览器 chrome 预设色。 */
export function applyThemeToDocument(theme: ThemeDefinition) {
  document.documentElement.dataset.theme = theme.id
  const meta = document.querySelector('meta[name="theme-color"]')
  if (meta) meta.setAttribute('content', theme.chromeColor)
}

function persistThemeId(themeId: string) {
  try {
    localStorage.setItem(THEME_STORAGE_KEY, themeId)
  } catch {
    // localStorage 不可用（隐私模式等）时仅影响持久化，不影响本次会话切换。
  }
}

export function ThemeProvider({ children, initialTheme = DEFAULT_THEME }: { children: ReactNode; initialTheme?: ThemeDefinition }) {
  const [theme, setThemeState] = useState(initialTheme)
  const [themeLoading, setThemeLoading] = useState(false)
  const requestRef = useRef(0)

  // 首屏内联脚本已设置过 data-theme；这里在 React 侧兜底同步（测试环境无该脚本）。
  useEffect(() => {
    applyThemeToDocument(theme)
  }, [theme])

  const setTheme = useCallback(async (id: string) => {
    const request = ++requestRef.current
    const meta = getThemeMeta(id)
    if (meta.id === DEFAULT_THEME_ID) {
      persistThemeId(DEFAULT_THEME_ID)
      applyThemeToDocument(DEFAULT_THEME)
      setThemeState(DEFAULT_THEME)
      setThemeLoading(false)
      return
    }
    if (meta.id === theme.id) {
      setThemeLoading(false)
      return
    }
    setThemeLoading(true)
    try {
      const loaded = await loadTheme(meta.id)
      if (request !== requestRef.current) return
      persistThemeId(loaded.id)
      applyThemeToDocument(loaded)
      setThemeState(loaded)
    } catch {
      if (request !== requestRef.current) return
      persistThemeId(DEFAULT_THEME_ID)
      applyThemeToDocument(DEFAULT_THEME)
      setThemeState(DEFAULT_THEME)
    } finally {
      if (request === requestRef.current) setThemeLoading(false)
    }
  }, [theme.id])

  const value = useMemo(() => ({ themeId: theme.id, theme, themeLoading, setTheme }), [theme, themeLoading, setTheme])

  return <ThemeContext.Provider value={value}>{children}</ThemeContext.Provider>
}

export function useThemeContext() {
  return useContext(ThemeContext)
}
