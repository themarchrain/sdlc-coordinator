import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'

const cssPath = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../styles/index.css')

function blockFor(css: string, media: string | null) {
  if (media === null) return css.split('@media')[0]
  const start = css.indexOf(`@media (max-width: ${media}px)`)
  if (start < 0) return ''
  return css.slice(start).split('\n}')[0]
}

function gridColumns(block: string) {
  const match = block.match(/\.business-outcomes__grid\s*\{[^}]*grid-template-columns:\s*([^;]+);/)
  return match?.[1].trim()
}

describe('overview business outcome grid', () => {
  it('uses five columns on desktop and steps down to three and two columns', () => {
    const css = fs.readFileSync(cssPath, 'utf8')
    expect(gridColumns(blockFor(css, null))).toBe('repeat(5, minmax(0, 1fr))')
    expect(gridColumns(blockFor(css, '1120'))).toBe('repeat(3, minmax(0, 1fr))')
    expect(gridColumns(blockFor(css, '760'))).toBe('repeat(2, minmax(0, 1fr))')
  })
})
