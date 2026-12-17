import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it } from 'vitest'

import { getThemeMeta, loadInitialTheme, loadTheme, readStoredThemeId, THEME_STORAGE_KEY } from '../themes/registry'
import { ThemeProvider, useThemeContext } from './ThemeProvider'

function Probe() {
  const context = useThemeContext()
  if (!context) throw new Error('Probe must render inside ThemeProvider')
  return (
    <div>
      <span data-testid="theme-id">{context.themeId}</span>
      <span data-testid="theme-loading">{context.themeLoading ? 'loading' : 'idle'}</span>
      <button type="button" onClick={() => void context.setTheme('apple')}>switch-apple</button>
      <button type="button" onClick={() => void context.setTheme('bogus-theme')}>switch-bogus</button>
    </div>
  )
}

describe('ThemeProvider', () => {
  beforeEach(() => {
    localStorage.clear()
    delete document.documentElement.dataset.theme
    document.documentElement.style.background = ''
  })

  it('initializes to default and applies data-theme when no initial theme is supplied', () => {
    render(<ThemeProvider><Probe /></ThemeProvider>)

    expect(screen.getByTestId('theme-id').textContent).toBe('default')
    expect(document.documentElement.dataset.theme).toBe('default')
  })

  it('applies the initial theme loaded by bootstrap on mount', async () => {
    const theme = await loadTheme('apple')

    render(<ThemeProvider initialTheme={theme}><Probe /></ThemeProvider>)

    expect(screen.getByTestId('theme-id').textContent).toBe('apple')
    expect(document.documentElement.dataset.theme).toBe('apple')
  })

  it('falls back to default when storage holds an invalid theme id', async () => {
    localStorage.setItem(THEME_STORAGE_KEY, 'not-a-theme')

    expect(readStoredThemeId()).toBe('default')
    expect((await loadInitialTheme()).id).toBe('default')
  })

  it('restores a valid stored theme before rendering the app', async () => {
    localStorage.setItem(THEME_STORAGE_KEY, 'vercel')

    expect(readStoredThemeId()).toBe('vercel')
    const initial = await loadInitialTheme()
    expect(initial.id).toBe('vercel')
    expect(initial.antd.token?.colorPrimary).toMatch(/^#/)
  })

  it('setTheme loads and applies the theme, meta theme-color and storage together', async () => {
    const meta = document.createElement('meta')
    meta.setAttribute('name', 'theme-color')
    meta.setAttribute('content', getThemeMeta('default').chromeColor)
    document.head.appendChild(meta)

    render(<ThemeProvider><Probe /></ThemeProvider>)
    fireEvent.click(screen.getByText('switch-apple'))

    expect(screen.getByTestId('theme-loading').textContent).toBe('loading')
    await waitFor(() => expect(screen.getByTestId('theme-id').textContent).toBe('apple'))
    expect(screen.getByTestId('theme-loading').textContent).toBe('idle')
    expect(document.documentElement.dataset.theme).toBe('apple')
    expect(localStorage.getItem(THEME_STORAGE_KEY)).toBe('apple')
    expect(meta.getAttribute('content')).toBe(getThemeMeta('apple').chromeColor)
    meta.remove()
  })

  it('setTheme with an invalid id falls back to default instead of crashing', async () => {
    const initial = await loadTheme('apple')
    render(<ThemeProvider initialTheme={initial}><Probe /></ThemeProvider>)
    expect(document.documentElement.dataset.theme).toBe('apple')

    fireEvent.click(screen.getByText('switch-bogus'))

    await waitFor(() => expect(screen.getByTestId('theme-id').textContent).toBe('default'))
    expect(document.documentElement.dataset.theme).toBe('default')
    expect(localStorage.getItem(THEME_STORAGE_KEY)).toBe('default')
  })
})
