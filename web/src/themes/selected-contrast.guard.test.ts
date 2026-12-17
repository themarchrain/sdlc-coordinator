/// <reference types="vite/client" />
import { theme } from 'antd'
import { describe, expect, it } from 'vitest'

import indexCss from '../styles/index.css?raw'
import { THEME_LIST } from './registry'
import type { ThemeDefinition } from './types'

const cssFiles = import.meta.glob<string>('./css/*.css', { query: '?raw', import: 'default', eager: true })
const themeModules = import.meta.glob<Record<string, ThemeDefinition>>('./*/index.ts', { eager: true })

function antdFor(id: string) {
  const module = themeModules[`./${id}/index.ts`]
  return (Object.values(module)[0] as ThemeDefinition).antd
}

/** 相对亮度（WCAG 2.1），输入 #rgb/#rrggbb。 */
function relativeLuminance(hex: string): number {
  const raw = hex.replace('#', '')
  const full = raw.length === 3 ? raw.split('').map((ch) => ch + ch).join('') : raw
  const channels = [0, 2, 4].map((offset) => parseInt(full.slice(offset, offset + 2), 16) / 255)
  const [r, g, b] = channels.map((v) => (v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4))
  return 0.2126 * r + 0.7152 * g + 0.0722 * b
}

function contrastRatio(a: string, b: string): number {
  const la = relativeLuminance(a)
  const lb = relativeLuminance(b)
  const [hi, lo] = la >= lb ? [la, lb] : [lb, la]
  return (hi + 0.05) / (lo + 0.05)
}

/** 把 #rrggbb / #rgb / rgba(r,g,b,a) 颜色按不透明底色合成，返回 #rrggbb。 */
function compositeOver(fg: string, bgHex: string): string {
  if (!fg.startsWith('rgba(')) {
    const raw = fg.replace('#', '')
    return `#${(raw.length === 3 ? raw.split('').map((ch) => ch + ch).join('') : raw).toLowerCase()}`
  }
  const [r, g, b, a] = fg.replace(/^rgba\(|\)$/g, '').split(',').map((part) => Number(part.trim()))
  const raw = bgHex.replace('#', '')
  const full = raw.length === 3 ? raw.split('').map((ch) => ch + ch).join('') : raw
  const blended = [r, g, b].map((fgChannel, index) => {
    const bgChannel = parseInt(full.slice(index * 2, index * 2 + 2), 16)
    return Math.round(bgChannel * (1 - a) + fgChannel * a)
  })
  return `#${blended.map((v) => v.toString(16).padStart(2, '0')).join('')}`
}

function mixOver(inkHex: string, cardHex: string, alpha: number): string {
  const channels = (hex: string) => {
    const raw = hex.replace('#', '')
    return [0, 2, 4].map((offset) => parseInt(raw.slice(offset, offset + 2), 16))
  }
  const ink = channels(inkHex)
  const card = channels(cardHex)
  return `#${ink.map((value, index) => Math.round(card[index] * (1 - alpha) + value * alpha)).map((v) => v.toString(16).padStart(2, '0')).join('')}`
}

function cssVariable(css: string, name: string): string | undefined {
  const match = new RegExp(`${name}\\s*:\\s*([^;]+);`).exec(css)
  return match?.[1].trim()
}

function ruleBodiesFor(css: string, selectorFragment: string): string[] {
  const bodies: string[] = []
  const rule = /([^{}]+)\{([^{}]*)\}/g
  let match: RegExpExecArray | null
  while ((match = rule.exec(css)) !== null) {
    if (match[1].includes(selectorFragment)) bodies.push(match[2])
  }
  return bodies
}

function declaresProperty(bodies: string[], property: string): boolean {
  return bodies.some((body) => new RegExp(`(?:^|;)\\s*${property}\\s*:`, 'm').test(body))
}

type CssRule = { selectors: string[]; declarations: Record<string, string> }

function cssRules(css: string): CssRule[] {
  const rules: CssRule[] = []
  const rule = /([^{}]+)\{([^{}]*)\}/g
  let match: RegExpExecArray | null
  while ((match = rule.exec(css)) !== null) {
    const declarations: Record<string, string> = {}
    for (const part of match[2].split(';')) {
      const index = part.indexOf(':')
      if (index === -1) continue
      declarations[part.slice(0, index).trim()] = part.slice(index + 1).trim()
    }
    rules.push({
      selectors: match[1].split(',').map((selector) => selector.trim()).filter(Boolean),
      declarations,
    })
  }
  return rules
}

function resolveCssValue(value: string | undefined, variables: Record<string, string | undefined>): string | undefined {
  if (value === undefined) return undefined
  const variable = /^var\((--[a-z0-9-]+)\)$/i.exec(value.trim())
  return variable ? variables[variable[1]] : value.trim()
}

function isHexColor(value: string | undefined): value is string {
  return value !== undefined && /^#(?:[0-9a-f]{3}|[0-9a-f]{6})$/i.test(value)
}

function isCssColor(value: string | undefined): value is string {
  return value !== undefined && (isHexColor(value) || /^rgba?\(/i.test(value))
}

describe('selected-item contrast guard', () => {
  it('keeps every theme selected-option background readable against its option text', () => {
    const failures: string[] = []
    for (const themeDef of THEME_LIST) {
      const antdTheme = antdFor(themeDef.id)
      const override = antdTheme.components?.Select?.optionSelectedBg
      const derived = theme.getDesignToken({ token: antdTheme.token ?? {} })
      const elevated = antdTheme.token?.colorBgElevated ?? derived.colorBgElevated
      const selectedBg = compositeOver(String(override ?? derived.colorPrimaryBg), elevated)
      const optionText = compositeOver(String(derived.colorText), elevated)
      const ratio = contrastRatio(selectedBg, optionText)
      if (ratio < 3) {
        failures.push(`${themeDef.id}: selected bg ${selectedBg} vs text ${optionText} contrast ${ratio.toFixed(2)} (< 3)`)
      }
    }
    expect(failures).toEqual([])
  })

  it('requires a css override for dropdown selected items below 3:1', () => {
    const failures: string[] = []
    for (const themeDef of THEME_LIST) {
      const antdTheme = antdFor(themeDef.id)
      const derived = theme.getDesignToken({ token: antdTheme.token ?? {}, algorithm: antdTheme.algorithm })
      const elevated = String(antdTheme.token?.colorBgElevated ?? derived.colorBgElevated)
      const selectedBg = compositeOver(String(derived.colorPrimaryBg), elevated)
      const itemText = compositeOver(String(derived.colorPrimary), selectedBg)
      const ratio = contrastRatio(selectedBg, itemText)
      if (ratio >= 3) continue
      const css = cssFiles[`./css/${themeDef.id}.css`] ?? ''
      const bodies = ruleBodiesFor(css, 'ant-dropdown-menu-item-selected')
      const painted = declaresProperty(bodies, 'background-color') && declaresProperty(bodies, 'color')
      if (!painted) {
        failures.push(`${themeDef.id}: dropdown selected bg ${selectedBg} vs text ${itemText} contrast ${ratio.toFixed(2)} but no css override paints the selected item`)
      }
    }
    expect(failures).toEqual([])
  })

  it('declares the ink pair on every override and keeps it readable on the real menu background', () => {
    const expectedFill = 'color-mix(in srgb, var(--ink) 8%, transparent)'
    const failures: string[] = []
    for (const themeDef of THEME_LIST) {
      const css = cssFiles[`./css/${themeDef.id}.css`]
      if (!css) continue
      const bodies = ruleBodiesFor(css, 'ant-dropdown-menu-item-selected')
      if (bodies.length === 0) continue
      const fillValues = bodies
        .map((body) => /(?:^|;)\s*background-color\s*:\s*([^;]+);/.exec(body)?.[1].trim())
        .filter((value): value is string => value !== undefined)
      const colorValues = bodies
        .map((body) => /(?:^|;)\s*color\s*:\s*([^;]+);/.exec(body)?.[1].trim())
        .filter((value): value is string => value !== undefined)
      if (fillValues.length < 2) {
        failures.push(`${themeDef.id}: override is missing the hover background rule`)
        continue
      }
      if (fillValues.some((value) => value !== expectedFill) || colorValues.some((value) => value !== 'var(--ink)')) {
        failures.push(`${themeDef.id}: override declarations do not use ${expectedFill} / var(--ink)`)
        continue
      }
      const antdTheme = antdFor(themeDef.id)
      const derived = theme.getDesignToken({ token: antdTheme.token ?? {}, algorithm: antdTheme.algorithm })
      const elevated = compositeOver(String(antdTheme.token?.colorBgElevated ?? derived.colorBgElevated), '#ffffff')
      const ink = compositeOver(cssVariable(css, '--ink') ?? '#000000', elevated)
      const selectedBg = mixOver(ink, elevated, 0.08)
      const ratio = contrastRatio(selectedBg, ink)
      if (ratio < 3) {
        failures.push(`${themeDef.id}: dropdown override pair ${selectedBg} vs ink ${ink} contrast ${ratio.toFixed(2)} (< 3)`)
      }
    }
    expect(failures).toEqual([])
  })

  it('does not target classes that rc-menu never emits', () => {
    const failures = Object.entries(cssFiles)
      .filter(([, css]) => css.includes('ant-dropdown-menu-item-selected-active'))
      .map(([path]) => `${path}: dead selector ant-dropdown-menu-item-selected-active`)
    expect(failures).toEqual([])
  })
})

const appearanceChipRule = cssRules(indexCss).find((rule) =>
  rule.selectors.some((selector) => selector.includes('.appearance-chip--on') && !selector.includes(':hover')),
)
const appearanceChipBase = appearanceChipRule?.declarations ?? {}

function appearanceChipDeclarations(css: string, state: 'rest' | 'hover'): Record<string, string> {
  const declarations = { ...appearanceChipBase }
  for (const rule of cssRules(css)) {
    const applies = rule.selectors.some((selector) => {
      if (!selector.includes('.appearance-chip')) return false
      if (state === 'rest') return selector.includes('.appearance-chip--on') && !selector.includes(':hover')
      if (selector.includes(':not(.appearance-chip--on)')) return false
      return selector.includes(':hover')
    })
    if (!applies) continue
    if (rule.declarations.color) declarations.color = rule.declarations.color
    if (rule.declarations.background) declarations.background = rule.declarations.background
  }
  return declarations
}

describe('appearance filter chip contrast guard', () => {
  it('keeps the selected filter chip readable at rest and on hover', () => {
    const failures: string[] = []
    if (!appearanceChipBase.background || !appearanceChipBase.color) {
      failures.push('base stylesheet: .appearance-chip--on rule is missing background or color')
    }
    for (const themeDef of THEME_LIST) {
      const css = cssFiles[`./css/${themeDef.id}.css`]
      if (!css) {
        failures.push(`${themeDef.id}: missing theme css`)
        continue
      }
      const variables = {
        '--ink': cssVariable(css, '--ink'),
        '--canvas-card': cssVariable(css, '--canvas-card'),
        '--primary': cssVariable(css, '--primary'),
        '--on-primary': cssVariable(css, '--on-primary'),
      }
      for (const state of ['rest', 'hover'] as const) {
        const declarations = appearanceChipDeclarations(css, state)
        const rawFill = resolveCssValue(declarations.background, variables)
        const rawText = resolveCssValue(declarations.color, variables)
        const surface = variables['--canvas-card']
        if (!isCssColor(rawFill) || !isCssColor(rawText) || !isHexColor(surface)) {
          failures.push(`${themeDef.id}: ${state} chip fill ${rawFill ?? 'missing'} or text ${rawText ?? 'missing'} is not a css color`)
          continue
        }
        const fill = compositeOver(rawFill, surface)
        const text = compositeOver(rawText, fill)
        const ratio = contrastRatio(fill, text)
        if (ratio < 4.5) {
          failures.push(`${themeDef.id}: ${state} chip text ${rawText} on ${rawFill} contrast ${ratio.toFixed(2)} (< 4.5)`)
        }
      }
    }
    expect(failures).toEqual([])
  })
})
