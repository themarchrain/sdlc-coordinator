import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'

const stylesRoot = path.dirname(fileURLToPath(import.meta.url))
const themeCssRoot = path.resolve(stylesRoot, '../themes/css')

describe('legacy login styles guard', () => {
  it('keeps removed login selectors and tokens out of stylesheets', () => {
    const files = [
      path.join(stylesRoot, 'index.css'),
      ...fs.readdirSync(themeCssRoot).filter((name) => name.endsWith('.css')).map((name) => path.join(themeCssRoot, name)),
    ]
    const findings = files.flatMap((file) => {
      const css = fs.readFileSync(file, 'utf8')
      return /--login-|\.login-page/.test(css) ? [path.relative(stylesRoot, file)] : []
    })
    expect(findings).toEqual([])
  })

  it('keeps the removed vercel mesh gradient token out of theme stylesheets', () => {
    const css = fs.readFileSync(path.join(themeCssRoot, 'vercel.css'), 'utf8')
    expect(css).not.toContain('--mesh-gradient')
  })

  it('keeps removed login token names out of theme antd configs', () => {
    const themeRoot = path.resolve(stylesRoot, '../themes')
    const files = fs.readdirSync(themeRoot, { withFileTypes: true })
      .filter((entry) => entry.isDirectory())
      .map((entry) => path.join(themeRoot, entry.name, 'antd.ts'))
      .filter((file) => fs.existsSync(file))
    const findings = files.flatMap((file) => {
      const source = fs.readFileSync(file, 'utf8')
      return /--login-|\blogin-primary-(?:active|hover)\b/.test(source) ? [path.relative(themeRoot, file)] : []
    })
    expect(findings).toEqual([])
  })
})
