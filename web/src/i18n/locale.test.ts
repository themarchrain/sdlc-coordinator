/// <reference types="vite/client" />
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import indexHtml from '../../index.html?raw'

const firstScreenScript = /<script>([\s\S]*?)<\/script>/.exec(indexHtml)?.[1] ?? ''

async function freshWebI18n() {
  vi.resetModules()
  const module = await import('./index')
  await module.initWebI18n()
  return module
}

function resetFirstScreenDOM() {
  document.documentElement.lang = 'zh-CN'
  delete document.documentElement.dataset.theme
  document.documentElement.style.background = ''
  localStorage.clear()
}

afterEach(() => {
  vi.restoreAllMocks()
  localStorage.clear()
})

describe('web i18n bootstrap', () => {
  it('defaults to Chinese without reading the browser language', async () => {
    resetFirstScreenDOM()
    const language = vi.spyOn(window.navigator, 'language', 'get').mockReturnValue('en-US')
    const module = await freshWebI18n()
    expect(module.getLocaleSnapshot().locale).toBe('zh-CN')
    expect(document.documentElement.lang).toBe('zh-CN')
    expect(language).not.toHaveBeenCalled()
  })

  it('keeps the current switch when writing local storage fails', async () => {
    resetFirstScreenDOM()
    const module = await freshWebI18n()
    const revisionBefore = module.getLocaleSnapshot().revision
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('storage unavailable')
    })
    await module.setLocale('en')
    expect(module.getLocaleSnapshot().locale).toBe('en')
    expect(module.getLocaleSnapshot().revision).toBe(revisionBefore + 1)
    expect(document.documentElement.lang).toBe('en')
    expect(window.localStorage.getItem('coordinator-locale')).toBeNull()
  })

  it('increments the revision only on a real locale change', async () => {
    resetFirstScreenDOM()
    const module = await freshWebI18n()
    const revisionBefore = module.getLocaleSnapshot().revision
    await module.setLocale('en')
    expect(module.getLocaleSnapshot().revision).toBe(revisionBefore + 1)
    await module.setLocale('en')
    expect(module.getLocaleSnapshot().revision).toBe(revisionBefore + 1)
    await module.setLocale('zh-CN')
    expect(module.getLocaleSnapshot().revision).toBe(revisionBefore + 2)
    expect(module.getLocaleSnapshot().locale).toBe('zh-CN')
    expect(document.documentElement.lang).toBe('zh-CN')
  })
})

describe('first screen locale bootstrap', () => {
  beforeEach(resetFirstScreenDOM)

  it('applies a stored English locale before React renders', () => {
    localStorage.setItem('coordinator-locale', 'en')
    localStorage.setItem('coordinator-theme', 'supabase')
    new Function(firstScreenScript)()
    expect(document.documentElement.lang).toBe('en')
    expect(document.documentElement.dataset.theme).toBe('supabase')
  })

  it('falls back to Chinese when no locale is stored', () => {
    new Function(firstScreenScript)()
    expect(document.documentElement.lang).toBe('zh-CN')
    expect(document.documentElement.dataset.theme).toBe('default')
  })

  it('falls back to Chinese for an unsupported locale value', () => {
    localStorage.setItem('coordinator-locale', 'fr')
    new Function(firstScreenScript)()
    expect(document.documentElement.lang).toBe('zh-CN')
  })

  it('does not let a storage failure block theme initialization', () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new Error('storage unavailable')
    })
    new Function(firstScreenScript)()
    expect(document.documentElement.lang).toBe('zh-CN')
    expect(document.documentElement.dataset.theme).toBe('default')
  })
})
