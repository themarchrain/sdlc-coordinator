/// <reference types="vite/client" />
import { afterEach, beforeEach, describe, expect, it } from 'vitest'

import indexHtml from '../../index.html?raw'

const scripts = [...indexHtml.matchAll(/<script>([\s\S]*?)<\/script>/g)].map((match) => match[1])
const faviconScript = scripts.find((script) => script.includes('prefers-color-scheme')) ?? ''
const faviconHref = /<link[^>]+rel="icon"[^>]*href="([^"]+)"/.exec(indexHtml)?.[1] ?? ''
const originalMatchMedia = window.matchMedia

let faviconLink: HTMLLinkElement
let darkMatches = false
let changeListener: ((event: MediaQueryListEvent) => void) | undefined

function mockColorScheme(matches: boolean) {
  darkMatches = matches
  changeListener = undefined
  window.matchMedia = ((query: string) => ({
    get matches() { return darkMatches },
    media: query,
    onchange: null,
    addListener: () => undefined,
    removeListener: () => undefined,
    addEventListener: (_type: string, listener: (event: MediaQueryListEvent) => void) => {
      changeListener = listener
    },
    removeEventListener: () => undefined,
    dispatchEvent: () => false,
  })) as typeof window.matchMedia
}

function setColorScheme(matches: boolean) {
  darkMatches = matches
  changeListener?.({ matches } as MediaQueryListEvent)
}

describe('favicon bootstrap', () => {
  beforeEach(() => {
    document.querySelectorAll('link[rel="icon"]').forEach((node) => node.remove())
    faviconLink = document.createElement('link')
    faviconLink.rel = 'icon'
    faviconLink.type = 'image/svg+xml'
    faviconLink.setAttribute('href', '/admin/brand/coordinator-mark-on-light.svg')
    document.head.appendChild(faviconLink)
    mockColorScheme(false)
  })

  afterEach(() => {
    window.matchMedia = originalMatchMedia
    faviconLink.remove()
  })

  it('uses the light brand mark as the default favicon link', () => {
    expect(faviconHref).toBe('/brand/coordinator-mark-on-light.svg')
  })

  it('keeps the light mark when the browser prefers a light color scheme', () => {
    new Function(faviconScript)()

    expect(faviconLink.getAttribute('href')).toBe('/admin/brand/coordinator-mark-on-light.svg')
  })

  it('uses the dark mark when the browser prefers a dark color scheme', () => {
    mockColorScheme(true)

    new Function(faviconScript)()

    expect(faviconLink.getAttribute('href')).toBe('/admin/brand/coordinator-mark-on-dark.svg')
  })

  it('switches the favicon when the browser color scheme changes', () => {
    new Function(faviconScript)()

    setColorScheme(true)
    expect(faviconLink.getAttribute('href')).toBe('/admin/brand/coordinator-mark-on-dark.svg')

    setColorScheme(false)
    expect(faviconLink.getAttribute('href')).toBe('/admin/brand/coordinator-mark-on-light.svg')
  })
})
