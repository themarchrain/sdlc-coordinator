import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useTheme } from '../theme/useTheme'
import { DEFAULT_THEME_ID, groupedThemes, THEME_LIST, type ThemeLightFilter, type ThemeMetadata } from '../themes/registry'

/**
 * 外观主题面板：本地浏览器偏好（localStorage），与 6 步配置向导/
 * restartConfiguration 完全正交，不写入服务端配置。
 * 折叠交互：刷新/首载默认收起为一行摘要；展开后选中主题仅换肤、
 * 保持展开（便于连续比对），不再主动折叠。
 * 分类管理（多维度）：明暗筛选 chips（全部/亮色/暗色）× 策展家族分节
 * （groupedThemes，空节自动隐藏）× 关键词搜索（label/id，77 主题
 * 触发的 README 后置项）。
 */
const LIGHT_FILTERS: { id: ThemeLightFilter; labelKey: string }[] = [
  { id: 'all', labelKey: 'shell:appearance.filterAll' },
  { id: 'light', labelKey: 'shell:appearance.filterLight' },
  { id: 'dark', labelKey: 'shell:appearance.filterDark' },
]

export function AppearancePanel() {
  const { themeId, theme, themeLoading, setTheme } = useTheme()
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const [filter, setFilter] = useState<ThemeLightFilter>('all')
  const [query, setQuery] = useState('')
  const labelForTheme = (candidate: ThemeMetadata) =>
    candidate.id === DEFAULT_THEME_ID ? t('shell:appearance.defaultTheme') : candidate.label

  const counts = {
    all: THEME_LIST.length,
    light: THEME_LIST.filter((candidate) => !candidate.isDark).length,
    dark: THEME_LIST.filter((candidate) => candidate.isDark).length,
  }
  const sections = groupedThemes(filter, query, labelForTheme)
  const matchCount = sections.reduce((total, section) => total + section.themes.length, 0)

  return (
    <section className="surface-panel appearance-panel" aria-label={t('shell:appearance.title')} aria-busy={themeLoading}>
      <button
        type="button"
        className={`appearance-summary${open ? ' appearance-summary--open' : ''}`}
        aria-expanded={open}
        aria-controls="appearance-theme-grid"
        onClick={() => setOpen((v) => !v)}
      >
        <span className="appearance-summary__chevron" aria-hidden="true">▸</span>
        <strong>{t('shell:appearance.summary', { label: labelForTheme(theme) })}</strong>
        <span className="appearance-summary__swatches" aria-hidden="true">
          <i style={{ background: theme.swatches.canvas }} />
          <i style={{ background: theme.swatches.surface }} />
          <i style={{ background: theme.swatches.ink }} />
          <i style={{ background: theme.swatches.primary }} />
          <i style={{ background: theme.swatches.accent }} />
        </span>
        <span className="appearance-summary__hint">{open ? t('shell:appearance.collapseList') : t('shell:appearance.expandList')}</span>
      </button>
      {open ? (
        <>
          <p className="appearance-panel__note">{t('shell:appearance.localPreference')}</p>
          <input
            className="appearance-search"
            type="text"
            value={query}
            placeholder={t('shell:appearance.searchPlaceholder')}
            aria-label={t('shell:appearance.searchAria')}
            onChange={(event) => setQuery(event.target.value)}
          />
          <div className="appearance-chips" role="group" aria-label={t('shell:appearance.filterAria')}>
            {LIGHT_FILTERS.map(({ id, labelKey }) => (
              <button
                key={id}
                type="button"
                className={`appearance-chip${filter === id ? ' appearance-chip--on' : ''}`}
                aria-pressed={filter === id}
                onClick={() => setFilter(id)}
              >
                {t(labelKey)} <b>{counts[id]}</b>
              </button>
            ))}
          </div>
          {matchCount === 0 ? (
            <p className="appearance-panel__empty">{t('shell:appearance.noMatch', { query: query.trim() })}</p>
          ) : (
            <div id="appearance-theme-grid">
              {sections.map(({ family, themes }) => (
              <div key={family.id} className="theme-family">
                <div className="theme-family__head">
                  <h3 className="theme-family__title">{t(`shell:themeFamily.${family.id}.label`)}</h3>
                  <span className="theme-family__count">{themes.length}</span>
                  <span className="theme-family__desc">{t(`shell:themeFamily.${family.id}.description`)}</span>
                </div>
                <div className="theme-card-grid">
                  {themes.map((candidate) => {
                    const active = candidate.id === themeId
                    return (
                      <button
                        key={candidate.id}
                        type="button"
                        className={`theme-card${active ? ' theme-card--active' : ''}`}
                        aria-pressed={active}
                        onClick={() => { void setTheme(candidate.id) }}
                      >
                        <span className="theme-card__head">
                          <strong>{labelForTheme(candidate)}</strong>
                          <span className={`theme-card__mode${candidate.isDark ? ' theme-card__mode--dark' : ''}`}>{candidate.isDark ? t('shell:appearance.dark') : t('shell:appearance.light')}</span>
                        </span>
                        <span className="theme-card__swatches" aria-hidden="true">
                          <i style={{ background: candidate.swatches.canvas }} />
                          <i style={{ background: candidate.swatches.surface }} />
                          <i style={{ background: candidate.swatches.ink }} />
                          <i style={{ background: candidate.swatches.primary }} />
                          <i style={{ background: candidate.swatches.accent }} />
                        </span>
                        {active ? <span className="theme-card__current">{t('shell:appearance.current')}</span> : null}
                      </button>
                    )
                  })}
                </div>
              </div>
            ))}
            </div>
          )}
        </>
      ) : null}
    </section>
  )
}
