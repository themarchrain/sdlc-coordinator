import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { DEFAULT_THEME, loadTheme, THEME_STORAGE_KEY } from '../themes/registry'
import type { ThemeDefinition } from '../themes/registry'
import { ThemeProvider, useThemeContext } from './ThemeProvider'

vi.mock('../themes/registry', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../themes/registry')>()
  return { ...actual, loadTheme: vi.fn() }
})

const mockedLoadTheme = vi.mocked(loadTheme)

function fakeTheme(id: string): ThemeDefinition {
  return { ...DEFAULT_THEME, id, chromeColor: '#123456' }
}

function Probe() {
  const context = useThemeContext()
  if (!context) throw new Error('Probe must render inside ThemeProvider')
  return (
    <div>
      <span data-testid="theme-id">{context.themeId}</span>
      <span data-testid="theme-loading">{context.themeLoading ? 'loading' : 'idle'}</span>
      <button type="button" onClick={() => void context.setTheme('apple')}>switch-apple</button>
      <button type="button" onClick={() => void context.setTheme('supabase')}>switch-supabase</button>
    </div>
  )
}

describe('ThemeProvider async loading', () => {
  beforeEach(() => {
    mockedLoadTheme.mockReset()
    localStorage.clear()
    delete document.documentElement.dataset.theme
  })

  it('falls back to the default theme when loading the requested theme fails', async () => {
    mockedLoadTheme.mockRejectedValueOnce(new Error('chunk failed'))
    render(<ThemeProvider initialTheme={fakeTheme('apple')}><Probe /></ThemeProvider>)

    fireEvent.click(screen.getByText('switch-supabase'))

    await waitFor(() => expect(screen.getByTestId('theme-id').textContent).toBe('default'))
    expect(screen.getByTestId('theme-loading').textContent).toBe('idle')
    expect(document.documentElement.dataset.theme).toBe('default')
    expect(localStorage.getItem(THEME_STORAGE_KEY)).toBe('default')
  })

  it('keeps the latest theme when an earlier load resolves later', async () => {
    let resolveFirst: ((theme: ThemeDefinition) => void) | undefined
    let resolveSecond: ((theme: ThemeDefinition) => void) | undefined
    mockedLoadTheme
      .mockImplementationOnce(() => new Promise((resolve) => { resolveFirst = resolve }))
      .mockImplementationOnce(() => new Promise((resolve) => { resolveSecond = resolve }))
    render(<ThemeProvider><Probe /></ThemeProvider>)

    fireEvent.click(screen.getByText('switch-apple'))
    fireEvent.click(screen.getByText('switch-supabase'))
    await waitFor(() => expect(screen.getByTestId('theme-loading').textContent).toBe('loading'))

    await act(async () => {
      resolveSecond?.(fakeTheme('supabase'))
    })
    await waitFor(() => expect(screen.getByTestId('theme-id').textContent).toBe('supabase'))
    await act(async () => {
      resolveFirst?.(fakeTheme('apple'))
    })

    expect(screen.getByTestId('theme-id').textContent).toBe('supabase')
    expect(document.documentElement.dataset.theme).toBe('supabase')
    expect(localStorage.getItem(THEME_STORAGE_KEY)).toBe('supabase')
  })
})
